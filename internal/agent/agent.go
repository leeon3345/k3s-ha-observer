// Package agent implements the Agent send path: the fixed-rate batch clock,
// the ring buffer that holds batches until the Hub acks them, the single
// sender with its retry rules, the Hub authentication header, the probe
// target list the Hub hands back, and the Hub connection state shown on
// GET /diag.
//
// The batch contents come from outside: Options.Round, Options.Metrics and
// Options.Business are plain function fields filled in by TASK-005, TASK-006
// and TASK-012. This package only decides when a batch is made, what goes in
// the envelope and when it is considered delivered (ADR-001 D3).
//
// The fixed-rate 5 second timer here is the only batch clock in the Agent
// (TASK-002 Scope 1). Metric collection and the business call run on their
// own schedules inside their packages and only hand over their latest value;
// they do not decide when a batch is sent. A second timer would make a probe
// result wait up to one more interval and break the ADR-006 D1 detection
// delay calculation.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Connection states reported as hub.state on GET /diag. The TASK-001 meanings
// are unchanged (Scope 6); StateAuthFailed is new because ADR-008 D5 counts
// an authentication failure separately from a known input error, and unlike
// StateRejected it does not mean the batch was discarded.
const (
	StateUnknown      = "unknown"      // nothing sent yet
	StateConnected    = "connected"    // last response was 200 applied
	StateNotApplied   = "not_applied"  // 200, but the Hub did not apply it
	StateDisconnected = "disconnected" // retryable failure: connect, timeout, 5xx
	StateRejected     = "rejected"     // known input error: 400, 413, 415
	StateAuthFailed   = "auth_failed"  // 401 or 403; the batch is kept and retried
)

// Error kinds reported as hub.last_error_kind. DNS gets its own kind because
// ADR-001 D3 requires DNS-caused send failures to be recorded separately.
// ErrorKindToken is the Agent's own side of the authentication path: the
// token file could not be read, so no request was made at all.
const (
	ErrorKindDNS        = "dns"
	ErrorKindConnect    = "connect"
	ErrorKindTimeout    = "timeout"
	ErrorKindHTTPStatus = "http_status"
	ErrorKindToken      = "token"
	ErrorKindOther      = "other"
)

// defaultInterval mirrors config.DefaultInterval. It is repeated rather than
// imported because the Agent-side packages may not import config
// (ADR-001 D1·D2, enforced by internal/archtest).
const defaultInterval = 5 * time.Second

// DefaultMaxBodyBytes mirrors config.DefaultMaxBodyBytes, the Hub's body
// limit. The Agent checks a batch against it before queueing, because
// ADR-001 D3 forbids splitting a batch across requests.
const DefaultMaxBodyBytes = int64(65536)

// DefaultRoundTimeout bounds one probe lap. ADR-002 D4 gives connect and
// health two seconds and runs the targets concurrently, so three seconds
// leaves the prober margin while staying under the five second interval.
//
// The bound exists to keep a probe fault from becoming a node fault: without
// it a Round that never returns would stop the batch loop, no heartbeat would
// be sent, and the Hub would declare this node Unreachable (ADR-005 D1) over
// what is really a prober bug. The timer owner is this Task, so the limit
// belongs here rather than in TASK-006.
const DefaultRoundTimeout = 3 * time.Second

// Backoff bounds from ADR-001 D3 ("제한된 backoff"): 1s, 2s, 4s, capped at
// 5s, with jitter so three Agents retrying after the same Hub outage do not
// line up.
const (
	backoffBase = time.Second
	backoffMax  = 5 * time.Second
)

// Options configures a Sender.
type Options struct {
	HubURL        string
	AgentID       string
	BootID        string
	BootStartedAt time.Time
	AgentVersion  string
	Interval      time.Duration
	Timeout       time.Duration
	Now           func() time.Time
	Logger        *slog.Logger
	// Client is optional. New takes ownership of it and installs its own
	// redirect policy, so do not share it with other callers.
	Client *http.Client

	// BufferCapacity is how many batches wait for an Ack. Zero means
	// DefaultBufferCapacity (ADR-001 승인 항목 3).
	BufferCapacity int
	// MaxBodyBytes is the largest batch body this Agent will queue. Zero
	// means DefaultMaxBodyBytes. A batch over the limit has metrics removed
	// before it is queued, never split across requests (ADR-001 D3).
	MaxBodyBytes int64
	// TokenPath is the projected ServiceAccount token file with the Hub
	// audience. It is re-read on every request because kubelet rotates it in
	// place. Empty means no Authorization header, which is the development
	// case of a Hub running without authentication (ADR-008 D4·D5).
	TokenPath string

	// Round runs one probe lap over the targets the Hub last sent: connect
	// and health, concurrently (ADR-002 D4). TASK-006 supplies it. The batch
	// is queued as soon as it returns, so a probe result never waits for
	// another interval (ADR-006 D1).
	//
	// Round is called with a context carrying RoundTimeout and must return
	// promptly once that context is done, with whatever results it already
	// has. The deadline cannot interrupt a call that ignores it, so TASK-006
	// tests that Round returns as soon as its context is cancelled.
	Round func(ctx context.Context, targets []wire.Target) []wire.ProbeResult
	// RoundTimeout bounds one lap. Zero means DefaultRoundTimeout.
	RoundTimeout time.Duration
	// Metrics returns the latest metric samples, or the reason there are
	// none (ADR-003 D5). TASK-005 supplies it.
	Metrics func() ([]wire.MetricSample, *wire.MetricsError)
	// Business returns the business call results finished since the last
	// batch (ADR-002 D1·D8). TASK-006 supplies it.
	Business func() []wire.ProbeResult
	// A nil function leaves its part of the batch empty; with all three nil
	// the batch is the TASK-001 heartbeat.

	// Backoff is optional and returns how long to wait before retry number
	// attempt, counted from 1. The default is the ADR-001 D3 schedule.
	Backoff func(attempt int) time.Duration
	// NewTicker is optional and defaults to a fixed-rate time.Ticker. It
	// returns the tick channel and a stop function. Only the fixed-rate test
	// replaces it, with a virtual clock (AC6).
	NewTicker func(d time.Duration) (<-chan time.Time, func())
	// After is optional and defaults to time.After. The start offset uses it.
	After func(d time.Duration) <-chan time.Time
}

// Status is the Hub connection state and the send-path counters GET /diag
// reports (Scope 6).
type Status struct {
	State               string
	LastAttemptAt       time.Time
	LastSuccessAt       time.Time
	LastSeq             uint64
	LastResult          string
	NotAppliedTotal     uint64
	ConsecutiveFailures uint64
	LastErrorKind       string
	LastError           string

	BufferLen          int
	BufferCapacity     int
	OverwrittenTotal   uint64
	RejectedTotal      uint64
	AuthFailedTotal    uint64
	LastRejectedSeq    uint64
	Retrying           bool
	LastAttempt        int
	LastQueueWaitMS    int64
	AckedSeq           uint64
	TargetsVersion     string
	TargetCount        int
	DroppedMetricTotal uint64
	DroppedProbeTotal  uint64
}

// StatusView is Status as rendered on GET /diag. Times are RFC 3339 strings
// and a time that has not happened yet renders as "". No field here carries
// the Hub token or the token file content (AC5).
type StatusView struct {
	State               string `json:"state"`
	LastAttemptAt       string `json:"last_attempt_at"`
	LastSuccessAt       string `json:"last_success_at"`
	LastSeq             uint64 `json:"last_seq"`
	LastResult          string `json:"last_result"`
	NotAppliedTotal     uint64 `json:"not_applied_total"`
	ConsecutiveFailures uint64 `json:"consecutive_failures"`
	LastErrorKind       string `json:"last_error_kind"`
	LastError           string `json:"last_error"`

	BufferLen          int    `json:"buffer_len"`
	BufferCapacity     int    `json:"buffer_capacity"`
	OverwrittenTotal   uint64 `json:"overwritten_total"`
	RejectedTotal      uint64 `json:"rejected_total"`
	AuthFailedTotal    uint64 `json:"auth_failed_total"`
	LastRejectedSeq    uint64 `json:"last_rejected_seq"`
	Retrying           bool   `json:"retrying"`
	LastAttempt        int    `json:"last_attempt"`
	LastQueueWaitMS    int64  `json:"last_queue_wait_ms"`
	AckedSeq           uint64 `json:"acked_seq"`
	TargetsVersion     string `json:"targets_version"`
	TargetCount        int    `json:"target_count"`
	DroppedMetricTotal uint64 `json:"dropped_metrics_total"`
	DroppedProbeTotal  uint64 `json:"dropped_probes_total"`
}

// View renders the status for the diagnostic API.
func (s Status) View() StatusView {
	return StatusView{
		State:               s.State,
		LastAttemptAt:       formatTime(s.LastAttemptAt),
		LastSuccessAt:       formatTime(s.LastSuccessAt),
		LastSeq:             s.LastSeq,
		LastResult:          s.LastResult,
		NotAppliedTotal:     s.NotAppliedTotal,
		ConsecutiveFailures: s.ConsecutiveFailures,
		LastErrorKind:       s.LastErrorKind,
		LastError:           s.LastError,
		BufferLen:           s.BufferLen,
		BufferCapacity:      s.BufferCapacity,
		OverwrittenTotal:    s.OverwrittenTotal,
		RejectedTotal:       s.RejectedTotal,
		AuthFailedTotal:     s.AuthFailedTotal,
		LastRejectedSeq:     s.LastRejectedSeq,
		Retrying:            s.Retrying,
		LastAttempt:         s.LastAttempt,
		LastQueueWaitMS:     s.LastQueueWaitMS,
		AckedSeq:            s.AckedSeq,
		TargetsVersion:      s.TargetsVersion,
		TargetCount:         s.TargetCount,
		DroppedMetricTotal:  s.DroppedMetricTotal,
		DroppedProbeTotal:   s.DroppedProbeTotal,
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// Sender runs the Agent send path. Run starts two goroutines' worth of work:
// a fixed-rate batch loop that fills the ring buffer, and a single sender
// that empties it in FIFO order. Requests never overlap, because the one
// sender starts an attempt only after the previous one finished or timed out.
type Sender struct {
	endpoint      string
	agentID       string
	bootID        string
	bootStartedAt time.Time
	agentVersion  string
	interval      time.Duration
	timeout       time.Duration
	maxBodyBytes  int64
	tokenPath     string
	now           func() time.Time
	log           *slog.Logger
	client        *http.Client

	round        func(ctx context.Context, targets []wire.Target) []wire.ProbeResult
	roundTimeout time.Duration
	metrics      func() ([]wire.MetricSample, *wire.MetricsError)
	business     func() []wire.ProbeResult

	backoff   func(attempt int) time.Duration
	newTicker func(d time.Duration) (<-chan time.Time, func())
	after     func(d time.Duration) <-chan time.Time

	buf     *buffer
	targets targetStore

	// secrets are substrings that must never reach the diagnostic API or the
	// log: the Hub URL query and its userinfo. The Hub token is not listed
	// here because it is never put into a message in the first place.
	secrets []string

	mu     sync.Mutex
	status Status
}

// New returns a Sender. It fails only if the Hub URL cannot be joined with
// the receive path.
func New(opts Options) (*Sender, error) {
	endpoint, err := url.JoinPath(opts.HubURL, wire.Path)
	if err != nil {
		// The message must not contain the URL.
		return nil, errors.New("hub url cannot be joined with the batch path")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	// A batch must never be redirected to another address. Go follows
	// redirects by default, and 307/308 preserve the POST body, so a
	// misconfigured or hostile Hub could steer batches, and their Hub token,
	// elsewhere. ErrUseLastResponse hands the 3xx response back instead of
	// following it; sendEntry then records it as a retryable failure.
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		// config requires a positive hub timeout below the interval, so this
		// only catches a Sender built directly, where a zero value would make
		// context.WithTimeout expire before the request left the process.
		timeout = interval / 2
	}
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}
	roundTimeout := opts.RoundTimeout
	if roundTimeout <= 0 {
		roundTimeout = DefaultRoundTimeout
	}
	backoff := opts.Backoff
	if backoff == nil {
		backoff = defaultBackoff
	}
	newTicker := opts.NewTicker
	if newTicker == nil {
		newTicker = realTicker
	}
	after := opts.After
	if after == nil {
		after = time.After
	}
	buf := newBuffer(opts.BufferCapacity)
	return &Sender{
		endpoint:      endpoint,
		agentID:       opts.AgentID,
		bootID:        opts.BootID,
		bootStartedAt: opts.BootStartedAt,
		agentVersion:  opts.AgentVersion,
		interval:      interval,
		timeout:       timeout,
		maxBodyBytes:  maxBody,
		tokenPath:     opts.TokenPath,
		now:           now,
		log:           log,
		client:        client,
		round:         opts.Round,
		roundTimeout:  roundTimeout,
		metrics:       opts.Metrics,
		business:      opts.Business,
		backoff:       backoff,
		newTicker:     newTicker,
		after:         after,
		buf:           buf,
		secrets:       secretsOf(opts.HubURL),
		status: Status{
			State:          StateUnknown,
			BufferCapacity: buf.capacity(),
		},
	}, nil
}

func realTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// defaultBackoff is the ADR-001 D3 schedule: 1s, 2s, 4s, capped at 5s, with
// up to 25% jitter subtracted.
func defaultBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := backoffBase
	for i := 1; i < attempt && d < backoffMax; i++ {
		d *= 2
	}
	if d > backoffMax {
		d = backoffMax
	}
	jitter := time.Duration(rand.Int64N(int64(d / 4)))
	return d - jitter
}

// secretsOf lists the parts of the Hub URL that must not be printed.
func secretsOf(raw string) []string {
	var out []string
	u, err := url.Parse(raw)
	if err != nil {
		if raw != "" {
			out = append(out, raw)
		}
		return out
	}
	if u.RawQuery != "" {
		out = append(out, u.RawQuery)
	}
	if u.User != nil {
		out = append(out, u.User.String())
		if pw, ok := u.User.Password(); ok && pw != "" {
			out = append(out, pw)
		}
	}
	return out
}

// Status returns a copy of the current connection state and counters.
func (s *Sender) Status() Status {
	s.mu.Lock()
	st := s.status
	s.mu.Unlock()
	bs := s.buf.stats()
	st.BufferLen = bs.len
	st.BufferCapacity = bs.capacity
	st.OverwrittenTotal = bs.overwritten
	st.AckedSeq = bs.ackedSeq
	version, list := s.targets.get()
	st.TargetsVersion = version
	st.TargetCount = len(list)
	return st
}

// offsetFor returns this node's start offset within the interval. ADR-002 D4
// wants the three Agents' probe laps spread out rather than firing at the
// same instant, and the node name is the only value an Agent has that is
// stable across restarts and different from its peers'.
func offsetFor(agentID string, interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(agentID))
	return time.Duration(h.Sum64() % uint64(interval))
}

// Run fills and drains the ring buffer until ctx is cancelled. The batch loop
// and the sender run concurrently so a retry with backoff cannot delay the
// next batch; the fixed-rate clock stays on phase either way.
func (s *Sender) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.runBatches(ctx)
		// Waking the sender is what lets Run return: it may be parked in
		// takeFront waiting for an entry that will never come.
		s.buf.close()
	}()
	s.runSender(ctx)
	wg.Wait()
}

// runBatches is the fixed-rate batch clock: the only one in the Agent
// (Scope 1). The ticker is created once, before the first lap, so its phase
// is set by the start offset alone. A lap that overruns costs ticks, which
// time.Ticker drops, and never shifts the schedule (ADR-006 D1 판정 전제 1).
func (s *Sender) runBatches(ctx context.Context) {
	if off := offsetFor(s.agentID, s.interval); off > 0 {
		select {
		case <-ctx.Done():
			return
		case <-s.after(off):
		}
	}
	ticks, stop := s.newTicker(s.interval)
	defer stop()
	s.collectOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			if ctx.Err() != nil {
				return
			}
			s.collectOnce(ctx)
		}
	}
}

// collectOnce runs one probe lap, folds in the latest metric and business
// values and queues the result. Order matters: the lap finishes first and the
// batch is queued immediately afterwards, so a probe result is never held
// back to the next interval (Scope 1, ADR-006 D1 판정 전제 3).
func (s *Sender) collectOnce(ctx context.Context) {
	seq := s.buf.nextSeqValue()
	batch := wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       s.agentID,
		BootID:        s.bootID,
		Seq:           seq,
		BootStartedAt: s.bootStartedAt,
		AgentVersion:  s.agentVersion,
	}

	// Probes. With no target list the Agent probes nothing and says so
	// (ADR-002 D5); with no Round function this part of the batch stays empty.
	_, targets := s.targets.get()
	switch {
	case s.round == nil:
	case len(targets) == 0:
		batch.ProbeStatus = wire.ProbeStatusNoTargets
	default:
		// The lap gets its own deadline so a stuck prober costs this tick's
		// probe results, not the heartbeat (see DefaultRoundTimeout).
		roundCtx, cancelRound := context.WithTimeout(ctx, s.roundTimeout)
		batch.Probes = s.round(roundCtx, targets)
		cancelRound()
		batch.ProbeStatus = wire.ProbeStatusOK
	}
	if s.business != nil {
		if business := s.business(); len(business) > 0 {
			// A fresh slice rather than append: appending to what Round
			// returned would write into the prober's own backing array when
			// it has spare capacity.
			probes := make([]wire.ProbeResult, 0, len(batch.Probes)+len(business))
			probes = append(probes, batch.Probes...)
			probes = append(probes, business...)
			batch.Probes = probes
		}
	}
	if s.metrics != nil {
		samples, mErr := s.metrics()
		batch.Metrics = samples
		batch.MetricsError = mErr
	}
	// agent_time is stamped after the lap, so it says when the batch was
	// made rather than when the lap started.
	batch.AgentTime = s.now()

	batch, cut := fitBatch(batch, s.maxBodyBytes)
	enqueuedAt := s.now()
	overwritten := s.buf.push(entry{batch: batch, enqueuedAt: enqueuedAt})

	if cut.metrics > 0 || cut.probes > 0 || overwritten > 0 {
		s.mu.Lock()
		s.status.DroppedMetricTotal += uint64(cut.metrics)
		s.status.DroppedProbeTotal += uint64(cut.probes)
		s.mu.Unlock()
	}
	if cut.metrics > 0 || cut.probes > 0 {
		s.log.Warn("batch trimmed to fit the body limit",
			"seq", seq, "dropped_metrics", cut.metrics, "dropped_probes", cut.probes,
			"max_body_bytes", s.maxBodyBytes)
	}
	if overwritten > 0 {
		s.log.Warn("ring buffer overwrote the oldest batch", "seq", seq)
	}
}

// trim counts what fitBatch removed from one batch.
type trim struct {
	metrics int
	probes  int
}

// fitBatch brings a batch under the body limit before it is queued. ADR-001
// D3 forbids splitting a batch across requests, so the only option is to
// carry less: metrics go first and the count goes into dropped_metrics, which
// TASK-004 added for exactly this (AC4).
//
// Probes are only touched when dropping every metric is still not enough.
// They are the detection engine's input (ADR-006), so they outrank metrics,
// and the heartbeat outranks both: an envelope with nothing in it is still
// queued, because ADR-001 D3 makes the transmission itself the heartbeat.
func fitBatch(b wire.Batch, limit int64) (wire.Batch, trim) {
	if fits(b, limit) {
		return b, trim{}
	}
	nm := len(b.Metrics)
	if nm > 0 {
		keep := largestFitting(b, limit, nm, withMetrics)
		if keep >= 0 {
			return withMetrics(b, keep), trim{metrics: nm - keep}
		}
		b = withMetrics(b, 0)
	}
	np := len(b.Probes)
	if np > 0 {
		keep := largestFitting(b, limit, np, withProbes)
		if keep >= 0 {
			return withProbes(b, keep), trim{metrics: nm, probes: np - keep}
		}
		b = withProbes(b, 0)
	}
	// Even the bare envelope is over the limit, which means the limit is
	// misconfigured. It is queued anyway so the Hub, not the Agent, decides.
	return b, trim{metrics: nm, probes: np}
}

// largestFitting returns the largest keep count in [0, n-1] whose batch fits,
// or -1 if not even zero fits. Encoded size grows with the number of samples
// kept, so a binary search is enough and costs log(n) encodings rather than n.
func largestFitting(b wire.Batch, limit int64, n int, keepFn func(wire.Batch, int) wire.Batch) int {
	if !fits(keepFn(b, 0), limit) {
		return -1
	}
	lo, hi := 0, n-1 // n itself is known not to fit
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(keepFn(b, mid), limit) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

func withMetrics(b wire.Batch, keep int) wire.Batch {
	out := b
	out.DroppedMetrics = b.DroppedMetrics + len(b.Metrics) - keep
	if keep == 0 {
		out.Metrics = nil
		return out
	}
	out.Metrics = b.Metrics[:keep]
	return out
}

func withProbes(b wire.Batch, keep int) wire.Batch {
	out := b
	if keep == 0 {
		out.Probes = nil
		return out
	}
	out.Probes = b.Probes[:keep]
	return out
}

func fits(b wire.Batch, limit int64) bool {
	body, err := json.Marshal(b)
	if err != nil {
		// An unencodable batch is not made smaller by carrying fewer
		// samples, so report it as fitting and let the send record the
		// encode failure once.
		return true
	}
	return int64(len(body)) <= limit
}

// outcome is what one send attempt means for the queue.
type outcome int

const (
	// outcomeSettled: the entry left the buffer, acked or discarded.
	outcomeSettled outcome = iota
	// outcomeRetry: the entry stays and is sent again after a backoff.
	outcomeRetry
)

// runSender is the single sender of ADR-001 D3: FIFO, one request at a time,
// an entry leaves the buffer only on a 200 or on a known input error.
func (s *Sender) runSender(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		e, ok := s.buf.takeFront(ctx)
		if !ok {
			return
		}
		if s.sendEntry(ctx, e) == outcomeSettled {
			s.setRetrying(false)
			continue
		}
		s.setRetrying(true)
		if !s.sleep(ctx, s.backoff(e.attempt)) {
			return
		}
	}
}

func (s *Sender) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (s *Sender) setRetrying(v bool) {
	s.mu.Lock()
	s.status.Retrying = v
	s.mu.Unlock()
}

// sendEntry makes one attempt at the front entry and applies the result to
// the queue and the status.
func (s *Sender) sendEntry(ctx context.Context, e entry) outcome {
	if ctx.Err() != nil {
		return outcomeRetry
	}
	attemptAt := s.now()
	seq := e.batch.Seq

	// attempt and queue_wait_ms describe this attempt, so they are stamped
	// now and the body is re-encoded for every attempt (ADR-006 D1). The wait
	// is a difference of two readings of the Agent clock, which with the
	// default time.Now is monotonic, so no cross-node comparison enters it.
	batch := e.batch
	batch.Attempt = e.attempt
	batch.QueueWaitMS = queueWaitMS(attemptAt, e.enqueuedAt)
	// The targets version is stamped now rather than at queue time: the Hub
	// sends the full list only when the version it gets differs from its own
	// (ADR-002 D5), so reporting what the Agent holds right now keeps it from
	// resending the whole list once per buffered batch after an outage.
	batch.TargetsVersion, _ = s.targets.get()

	s.recordAttempt(attemptAt, seq, e.attempt, batch.QueueWaitMS)

	body, err := json.Marshal(batch)
	if err != nil {
		// Nothing about this batch will encode on a later attempt, so it is
		// discarded like a known input error rather than retried until the
		// ring overwrites it. The only way to get here is a non-finite metric
		// value, which the Hub would reject with 400 anyway.
		s.buf.remove(seq, false)
		s.rejectedLocal(seq, "encode batch")
		s.log.Warn("batch cannot be encoded, discarding it", "seq", seq)
		return outcomeSettled
	}

	token, err := s.readToken()
	if err != nil && !errors.Is(err, errNoToken) {
		// No request is made: a batch must not be sent unauthenticated when a
		// token path is configured. The entry stays queued (ADR-008 D5).
		s.fail(StateDisconnected, ErrorKindToken, err.Error())
		s.log.Warn("hub token unavailable", "seq", seq, "error", err.Error())
		return outcomeRetry
	}

	reqCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		s.fail(StateDisconnected, ErrorKindOther, "build request")
		return outcomeRetry
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		kind, msg := s.classify(err)
		s.fail(StateDisconnected, kind, msg)
		// The URL is deliberately absent from this log line: *url.Error keeps
		// the request URL, and its query survives redaction of the password.
		s.log.Warn("batch send failed", "seq", seq, "attempt", e.attempt,
			"error_kind", kind, "error", msg)
		return outcomeRetry
	}
	defer resp.Body.Close()
	return s.applyResponse(resp, e, seq)
}

func (s *Sender) applyResponse(resp *http.Response, e entry, seq uint64) outcome {
	switch {
	case resp.StatusCode == http.StatusOK:
		// ADR-001 D3: a 200 means the Hub stored the batch or recognised it as
		// a duplicate, so all four results are acked and the entry leaves the
		// buffer. Only "applied" means connected; the other three are received
		// but not reflected in the current state, which is the TASK-001
		// meaning of not_applied.
		result, targetsVersion, targets := s.readResponse(resp.Body)
		s.targets.apply(targetsVersion, targets)
		s.buf.remove(seq, true)
		if result == string(wire.ResultApplied) {
			s.succeed(result)
			s.log.Debug("batch applied", "seq", seq, "attempt", e.attempt)
			return outcomeSettled
		}
		s.notApplied(result)
		s.log.Warn("batch not applied", "seq", seq, "result", result)
		return outcomeSettled

	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// ADR-008 D5 and the ADR-001 변경 이력: an authentication failure is
		// not a known input error. The batch is kept and the token file is
		// read again on the next attempt, which is what survives a token
		// rotation.
		drain(resp.Body)
		s.authFailed(resp.StatusCode)
		s.log.Warn("hub rejected the credentials, keeping the batch",
			"seq", seq, "attempt", e.attempt, "status", resp.StatusCode)
		return outcomeRetry

	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		// Known input errors (400, 413, 415): ADR-001 D3 discards the batch
		// and records the counter and the seq so FIFO is not blocked.
		drain(resp.Body)
		s.buf.remove(seq, false)
		s.rejected(resp.StatusCode, seq)
		s.log.Warn("hub rejected the batch, discarding it",
			"seq", seq, "attempt", e.attempt, "status", resp.StatusCode)
		return outcomeSettled

	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		// Not followed, by the redirect policy set in New. A Hub answering
		// with a redirect is misconfigured, so this is a retryable failure
		// rather than a silent send to the new location.
		drain(resp.Body)
		s.fail(StateDisconnected, ErrorKindHTTPStatus, fmt.Sprintf("status %d", resp.StatusCode))
		s.log.Warn("batch redirected, not following",
			"seq", seq, "error_kind", ErrorKindHTTPStatus, "status", resp.StatusCode)
		return outcomeRetry

	default:
		// 5xx including 503: retryable (ADR-001 D3).
		drain(resp.Body)
		s.fail(StateDisconnected, ErrorKindHTTPStatus, fmt.Sprintf("status %d", resp.StatusCode))
		s.log.Warn("batch send failed", "seq", seq, "attempt", e.attempt,
			"error_kind", ErrorKindHTTPStatus, "status", resp.StatusCode)
		return outcomeRetry
	}
}

// queueWaitMS is how long the batch waited, never negative: a test clock may
// hand out non-monotonic readings.
func queueWaitMS(at, enqueuedAt time.Time) int64 {
	d := at.Sub(enqueuedAt)
	if d < 0 {
		return 0
	}
	return d.Milliseconds()
}

// readResponse reads the 200 body. Only known result values are kept, so an
// unexpected body cannot put an arbitrary string on the diagnostic API. The
// probe target list is read as-is: it comes from the Hub, over the connection
// the Agent itself opened, and the Hub built it from the Kubernetes API
// (wire.Target doc comment).
func (s *Sender) readResponse(r io.Reader) (result, targetsVersion string, targets []wire.Target) {
	var decoded wire.Response
	// The target list is the largest part of the body. 16 Services with their
	// Pods is a few kilobytes; the bound keeps a wrong endpoint from reading
	// an unbounded body into memory.
	if err := json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&decoded); err != nil {
		return "unknown", "", nil
	}
	result = "unknown"
	if decoded.Result.Known() {
		result = string(decoded.Result)
	}
	if !wire.ValidTargetsVersion(decoded.TargetsVersion) {
		// An unusable version would be echoed on /diag and sent back on the
		// next batch, where the Hub would reject it. Drop both it and the
		// list that came with it.
		return result, "", nil
	}
	return result, decoded.TargetsVersion, decoded.Targets
}

func drain(r io.Reader) { _, _ = io.Copy(io.Discard, io.LimitReader(r, 4096)) }

// recordAttempt stores what this attempt is about to try.
func (s *Sender) recordAttempt(attemptAt time.Time, seq uint64, attempt int, queueWaitMS int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.LastAttemptAt = attemptAt
	s.status.LastSeq = seq
	s.status.LastAttempt = attempt
	s.status.LastQueueWaitMS = queueWaitMS
}

// succeed records an applied batch: the only outcome that advances
// last_success_at and clears the failure counter.
func (s *Sender) succeed(result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = StateConnected
	s.status.LastResult = result
	s.status.LastErrorKind = ""
	s.status.LastError = ""
	s.status.LastSuccessAt = s.status.LastAttemptAt
	s.status.ConsecutiveFailures = 0
}

// notApplied records a 200 whose result is not "applied". last_success_at is
// left alone so /diag cannot look healthy while the Hub is ignoring this
// Agent (TASK-001 "응답 의미").
func (s *Sender) notApplied(result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = StateNotApplied
	s.status.LastResult = result
	s.status.LastErrorKind = ""
	s.status.LastError = ""
	s.status.NotAppliedTotal++
	s.status.ConsecutiveFailures++
}

func (s *Sender) fail(state, errorKind, errorMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = state
	s.status.LastResult = ""
	s.status.LastErrorKind = errorKind
	s.status.LastError = errorMsg
	s.status.ConsecutiveFailures++
}

func (s *Sender) authFailed(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = StateAuthFailed
	s.status.LastResult = ""
	s.status.LastErrorKind = ErrorKindHTTPStatus
	s.status.LastError = fmt.Sprintf("status %d", status)
	s.status.AuthFailedTotal++
	s.status.ConsecutiveFailures++
}

// rejectedLocal records a batch the Agent itself discarded, counted with the
// Hub rejections because the effect on the queue is the same: the batch is
// gone and the seq is recorded so the gap has a cause (ADR-001 D3 유실 집계).
func (s *Sender) rejectedLocal(seq uint64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = StateRejected
	s.status.LastResult = ""
	s.status.LastErrorKind = ErrorKindOther
	s.status.LastError = reason
	s.status.RejectedTotal++
	s.status.LastRejectedSeq = seq
	s.status.ConsecutiveFailures++
}

func (s *Sender) rejected(status int, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = StateRejected
	s.status.LastResult = ""
	s.status.LastErrorKind = ErrorKindHTTPStatus
	s.status.LastError = fmt.Sprintf("status %d", status)
	s.status.RejectedTotal++
	s.status.LastRejectedSeq = seq
	s.status.ConsecutiveFailures++
}

// classify maps a transport error to a kind and a message with the URL
// stripped. http.Client wraps errors in *url.Error, whose text contains the
// request URL; the password is masked there but the query is not, so only the
// unwrapped inner error is reported (TASK-001 "/diag" notes, AC5).
func (s *Sender) classify(err error) (kind, msg string) {
	inner := err
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		inner = urlErr.Err
	}

	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		// Checked first: a DNS failure may also be a timeout, and ADR-001 D3
		// wants it recorded as DNS.
		kind, msg = ErrorKindDNS, dnsErr.Error()
	default:
		var netErr net.Error
		var opErr *net.OpError
		switch {
		case errors.As(err, &netErr) && netErr.Timeout():
			kind, msg = ErrorKindTimeout, inner.Error()
		case errors.As(err, &opErr):
			kind, msg = ErrorKindConnect, opErr.Error()
		default:
			kind, msg = ErrorKindOther, inner.Error()
		}
	}
	return kind, s.scrub(msg)
}

// scrub is the last line of defence: if any secret part of the Hub URL still
// appears in a message, it is replaced before the message is stored or logged.
func (s *Sender) scrub(msg string) string {
	for _, secret := range s.secrets {
		if secret == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "REDACTED")
	}
	return msg
}
