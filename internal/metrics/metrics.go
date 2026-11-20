// Package metrics collects this node's metrics on the mixed path of ADR-003
// D1: Pod and container values, the node's network counters and the node's
// filesystem use come from this node's own kubelet Summary API, while node CPU
// and memory are read straight from /proc. metrics-server is not involved and
// `metrics.k8s.io` is never called (ADR-003 D1, Playbook §2).
//
// Collector.Run collects on its own interval and keeps the latest result;
// Collector.Latest hands it out. The two are split because the kubelet call
// may take up to its timeout, and the send interval must not wait for it: the
// batch timer is TASK-002's alone, and this interval does not decide when a
// batch goes out (INDEX "병렬 진행 규칙" 5).
//
// A failed collection is returned as a wire.MetricsError rather than as an
// error. ADR-003 D5 keeps the batch, and with it the heartbeat, flowing when
// collection fails, so the Hub records an observer error instead of reading a
// missing value as a healthy node.
//
// Not produced here: Pod-level `cpu_usage_cores`. ADR-003 D1 lists Pod CPU,
// but the TASK-004 wire vocabulary defines `cpu_usage_cores` on the container
// target only, so such a sample would fail validation and cost the whole
// batch. The container values are sent and the Hub can add them up. Changing
// that needs a wire change, which is a separate PR
// (INDEX "병렬 진행 규칙" 2).
package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Collection defaults. The interval is the ADR-001 D3 batch interval, and the
// kubelet timeout is below it so one slow call cannot outlive its round
// (ADR-003 D5, Task Scope 1).
const (
	DefaultInterval = 5 * time.Second
	DefaultTimeout  = 3 * time.Second
	// DefaultInterface is this cluster's node NIC. The node has no total
	// counters, only an interface list, so the choice is a setting
	// (review-log DR-9).
	DefaultInterface = "enp0s1"
)

// Options configures a Collector. Everything with a default may be left zero.
type Options struct {
	// KubeletHost is this node's address, which the manifest supplies from
	// the downward API as status.hostIP (ADR-003 D1, TASK-011). Required.
	KubeletHost string
	// KubeletPort defaults to DefaultKubeletPort.
	KubeletPort int
	// TokenPath is the ServiceAccount token file, re-read on every request.
	// Defaults to DefaultTokenPath.
	TokenPath string
	// CAPath is the CA bundle the kubelet's serving certificate is verified
	// against. Defaults to DefaultCAPath, the Pod's own ca.crt, which
	// review-log §6.2 V3 confirmed signs the kubelet certificate on this
	// cluster. There is deliberately no option to skip verification
	// (ADR-003 D2).
	CAPath string
	// Interface is the node network interface whose counters are sent.
	// Defaults to DefaultInterface.
	Interface string
	// ProcRoot is where procfs is mounted. Defaults to DefaultProcRoot, which
	// is empty off Linux. A test may point it at a fixture directory.
	ProcRoot string
	// Interval is this collector's own collection period. It does not decide
	// when a batch is sent. Defaults to DefaultInterval.
	Interval time.Duration
	// Timeout bounds one kubelet call. Defaults to DefaultTimeout and must be
	// below Interval.
	Timeout time.Duration
	// Now defaults to time.Now. It is the observed_at of a /proc value
	// (ADR-003 D3).
	Now func() time.Time
	// Logger defaults to a discarding logger.
	Logger *slog.Logger
}

// Collector collects metrics on its own interval and keeps the latest result.
//
// The fields below the mutex are touched only by the Run goroutine; the mutex
// covers just the published result that Latest reads.
type Collector struct {
	opts       Options
	summaryURL string
	log        *slog.Logger

	// Run goroutine only.
	client   *http.Client
	state    *summaryState
	procPrev *procCPU

	mu     sync.Mutex
	latest []wire.MetricSample
	err    *wire.MetricsError
}

// New validates the options and builds a Collector. It reads no file and
// opens no connection: the CA and the token are read when a collection is
// made, so a file that is not in place yet cannot stop the Agent from starting
// and sending heartbeats (ADR-003 D5).
func New(opts Options) (*Collector, error) {
	if opts.KubeletPort == 0 {
		opts.KubeletPort = DefaultKubeletPort
	}
	if opts.TokenPath == "" {
		opts.TokenPath = DefaultTokenPath
	}
	if opts.CAPath == "" {
		opts.CAPath = DefaultCAPath
	}
	if opts.Interface == "" {
		opts.Interface = DefaultInterface
	}
	if opts.ProcRoot == "" {
		opts.ProcRoot = DefaultProcRoot
	}
	if opts.Interval == 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}

	var problems []string
	if opts.KubeletHost == "" {
		problems = append(problems, "KubeletHost is required")
	} else if strings.ContainsAny(opts.KubeletHost, "/?# \t") {
		problems = append(problems, "KubeletHost must be a host, not a URL")
	}
	if opts.KubeletPort < 1 || opts.KubeletPort > 65535 {
		problems = append(problems, "KubeletPort must be between 1 and 65535")
	}
	if !wire.ValidInterfaceName(opts.Interface) {
		problems = append(problems, "Interface is not a valid interface name")
	}
	if opts.Interval <= 0 {
		problems = append(problems, "Interval must be positive")
	}
	if opts.Timeout <= 0 {
		problems = append(problems, "Timeout must be positive")
	}
	if opts.Interval > 0 && opts.Timeout > 0 && opts.Timeout >= opts.Interval {
		problems = append(problems, "Timeout must be below Interval")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("metrics: %s", strings.Join(problems, "; "))
	}

	// The URL is built once from validated parts rather than by joining
	// strings on every request.
	u := &url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(opts.KubeletHost, strconv.Itoa(opts.KubeletPort)),
		Path:   SummaryPath,
	}
	return &Collector{
		opts:       opts,
		summaryURL: u.String(),
		log:        opts.Logger.With("component", "metrics"),
		state:      newSummaryState(),
	}, nil
}

// Run collects until ctx is done. It collects once before waiting, so the
// first batch after start-up has values rather than an empty metrics list.
//
// Run must be called at most once per Collector.
func (c *Collector) Run(ctx context.Context) {
	c.collectOnce(ctx)
	ticker := time.NewTicker(c.opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collectOnce(ctx)
		}
	}
}

// Latest returns the most recent collection: the samples, or the reason there
// are none (ADR-003 D5). Both are copies, so the caller may hold them past the
// next collection.
//
// Before the first collection finishes it returns no samples and no error.
// Run collects immediately, so that window is one collection long.
func (c *Collector) Latest() ([]wire.MetricSample, *wire.MetricsError) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var samples []wire.MetricSample
	if len(c.latest) > 0 {
		samples = make([]wire.MetricSample, len(c.latest))
		copy(samples, c.latest)
	}
	var err *wire.MetricsError
	if c.err != nil {
		e := *c.err
		err = &e
	}
	return samples, err
}

// collectOnce performs one collection round: /proc first, because it is a
// local read that cannot block, then the kubelet call.
func (c *Collector) collectOnce(ctx context.Context) {
	now := c.opts.Now().UTC()

	samples, procErr := c.collectProc(now)

	sum, kubeletErr := c.fetchSummary(ctx)
	if kubeletErr == nil {
		var fromSummary []wire.MetricSample
		fromSummary, c.state = c.state.samples(sum, c.opts.Interface)
		samples = append(samples, fromSummary...)
	}

	if ctx.Err() != nil {
		// Shutting down. The published result stays as it was rather than
		// being replaced by the failure that the cancellation caused.
		return
	}

	// One batch carries one reason (wire.Batch.MetricsError), so when both
	// paths fail the kubelet one is reported: it is the one that loses every
	// Pod and container sample, while a /proc failure loses three node values.
	failure := kubeletErr
	if failure == nil {
		failure = procErr
	}
	if failure != nil {
		c.log.Warn("metric collection failed",
			"kind", failure.Kind,
			"detail", failure.Detail,
			"samples", len(samples),
		)
	}
	c.publish(samples, failure)
}

func (c *Collector) publish(samples []wire.MetricSample, err *wire.MetricsError) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = samples
	c.err = err
}

// sanitizeDetail makes a message fit wire.MetricsError.Detail: printable ASCII
// only and at most wire.MaxMetricsErrorDetailLen bytes. The Hub echoes the
// detail on /diag and writes it to a log, so a control character or an
// unbounded length must not get that far (TASK-004 Scope 2).
func sanitizeDetail(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s) && b.Len() < wire.MaxMetricsErrorDetailLen; i++ {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			c = ' '
		}
		b.WriteByte(c)
	}
	return strings.TrimSpace(b.String())
}
