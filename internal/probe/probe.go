// Package probe sends the ADR-002 D1 probes to the targets the Hub last gave
// the Agent: a TCP connect, a health check on that same connection, and, on
// the one target marked for it, the read-only business call.
//
// There is no timer here. Round runs one lap and returns; the five second
// interval and the lap deadline belong to TASK-002, which owns the only probe
// timer (INDEX "병렬 진행 규칙" 5). The business call is the exception: it has
// its own goroutine because its four second limit must not hold up the lap
// whose results carry the heartbeat (ADR-006 D1 전제 3). RunBusiness keeps
// what it finishes and TakeBusiness hands it over.
//
// Round probes every target concurrently, so one lap costs about one connect
// and health timeout rather than the sum over the targets (ADR-006 D1 전제 2).
// It returns as soon as its context is done, with the results it already has:
// a Round that hung would stop the batch loop, the heartbeat would stop with
// it, and the Hub would declare this live node Unreachable (ADR-005 D1) over
// a prober bug.
//
// Connect and health are measured on one connection and reported as two
// results (ADR-002 D1, TASK-004). The connection is never reused, because a
// reused connection has no connect time to measure.
package probe

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Limits from ADR-002 D4. The connect and health limit covers both halves of
// one target's probe, since they share a connection; the business call gets
// its own, longer one on its own goroutine.
const (
	DefaultTimeout          = 2 * time.Second
	DefaultBusinessTimeout  = 4 * time.Second
	DefaultBusinessInterval = 5 * time.Second
)

// DefaultSessionCookie is the fixed session cookie of the business call
// (ADR-002 D1 "고정 세션 쿠키"). It is fixed, and shaped like the UUID the
// frontend mints itself, so every business call looks like the same returning
// visitor instead of creating a cart per call. A read call must not grow the
// target's state (ADR-002 D7, V6).
const DefaultSessionCookie = "shop_session-id=00000000-0000-4000-8000-000000000001"

// BusinessPath is the business call's path: the home screen only
// (ADR-002 D8).
const BusinessPath = "/"

// maxBusinessPending bounds the results RunBusiness holds for TakeBusiness.
// TASK-002 drains them on every batch, five seconds apart, so the only way to
// reach the bound is a batch loop that has stopped; the Agent has a 64Mi limit
// (ADR-002 V7) and an unbounded list would spend it. The oldest are dropped,
// because the newest results are the ones a verdict is made on.
const maxBusinessPending = 64

// Options configures a Prober. Everything has a usable default.
type Options struct {
	// Timeout bounds one target's connect and health together
	// (ADR-002 D4). Defaults to DefaultTimeout.
	Timeout time.Duration
	// BusinessTimeout bounds one business call. Defaults to
	// DefaultBusinessTimeout.
	BusinessTimeout time.Duration
	// BusinessInterval is how often RunBusiness calls. It is a fixed rate and
	// does not decide when a batch is sent. Defaults to
	// DefaultBusinessInterval.
	BusinessInterval time.Duration
	// SessionCookie is the Cookie header value of the business call. Defaults
	// to DefaultSessionCookie.
	SessionCookie string
	// Targets is the probe target list for RunBusiness, which reads it on
	// every tick because the Hub can replace it at any time (ADR-002 D5). In
	// the Agent it is Sender.Targets. The version it returns is not used
	// here: TASK-002 puts that on the batch. A nil Targets makes RunBusiness
	// return at once; Round does not use it.
	Targets func() (version string, list []wire.Target)
	// Now is the clock for a result's observed_at. Durations are never
	// measured with it: they come from the monotonic clock (ADR-002 D4).
	// Defaults to time.Now.
	Now func() time.Time
	// Logger defaults to a discarding logger.
	Logger *slog.Logger
}

// Prober probes the targets it is handed. Round is safe to call from any
// goroutine and so is TakeBusiness; RunBusiness must be called at most once.
type Prober struct {
	opts Options
	log  *slog.Logger

	mu       sync.Mutex
	business []wire.ProbeResult
	dropped  uint64
}

// New validates the options and returns a Prober. It opens no connection and
// reads no file.
func New(opts Options) (*Prober, error) {
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.BusinessTimeout == 0 {
		opts.BusinessTimeout = DefaultBusinessTimeout
	}
	if opts.BusinessInterval == 0 {
		opts.BusinessInterval = DefaultBusinessInterval
	}
	if opts.SessionCookie == "" {
		opts.SessionCookie = DefaultSessionCookie
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}

	var problems []string
	if opts.Timeout <= 0 {
		problems = append(problems, "Timeout must be positive")
	}
	if opts.BusinessTimeout <= 0 {
		problems = append(problems, "BusinessTimeout must be positive")
	}
	if opts.BusinessInterval <= 0 {
		problems = append(problems, "BusinessInterval must be positive")
	}
	// The header value goes out on a request, so a newline or a control
	// character in it must not get that far.
	if !headerSafe(opts.SessionCookie) {
		problems = append(problems, "SessionCookie must be printable ASCII without control characters")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("probe: %s", strings.Join(problems, "; "))
	}

	return &Prober{
		opts: opts,
		log:  opts.Logger.With("component", "probe"),
	}, nil
}

// Round runs one probe lap: connect and health on every target, concurrently.
// It returns the results in target order, with no timer of its own
// (TASK-002 owns that).
//
// A failed connection yields the connect result alone; a successful one
// yields connect plus health, unless the target is probed by TCP only
// (ADR-002 D1). Each target is bounded by Options.Timeout, so a lap over any
// number of targets takes about that long.
//
// Round returns as soon as ctx is done, with the results collected so far.
// Results that only record ctx ending are left out: a probe cut short by the
// caller's deadline says nothing about the target, and reporting it as a
// failure would be read as one (ADR-006 D2).
func (p *Prober) Round(ctx context.Context, targets []wire.Target) []wire.ProbeResult {
	if len(targets) == 0 {
		return nil
	}
	observedAt := p.opts.Now().UTC()

	type laneResult struct {
		index   int
		results []wire.ProbeResult
	}
	// Buffered for every target, so a lane never blocks on a send after
	// Round has stopped collecting and no goroutine is left behind.
	done := make(chan laneResult, len(targets))

	for i := range targets {
		go func(i int, t wire.Target) {
			results := p.probeTarget(ctx, t, observedAt)
			if ctx.Err() != nil {
				results = keepSucceeded(results)
			}
			done <- laneResult{index: i, results: results}
		}(i, targets[i])
	}

	collected := make([][]wire.ProbeResult, len(targets))
	total := 0
collect:
	for n := 0; n < len(targets); n++ {
		select {
		case lane := <-done:
			collected[lane.index] = lane.results
			total += len(lane.results)
		case <-ctx.Done():
			// Whatever is still in flight is abandoned, not waited for.
			// Returning late is the one failure mode this must not have.
			p.log.Warn("probe lap cut short", "targets", len(targets), "reported", n)
			break collect
		}
	}

	out := make([]wire.ProbeResult, 0, total)
	for _, results := range collected {
		out = append(out, results...)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// probeTarget probes one target on one connection: connect first, then health
// on that same connection. Both share one deadline, because they share the
// connection (ADR-002 D4).
func (p *Prober) probeTarget(ctx context.Context, t wire.Target, observedAt time.Time) []wire.ProbeResult {
	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()

	addr := targetAddr(t)
	conn, connectMS, connectErr := dialTCP(ctx, addr)
	connect := wire.ProbeResult{
		TargetID:   t.ID,
		Kind:       wire.ProbeKindConnect,
		ObservedAt: observedAt,
		ConnectMS:  connectMS,
		Outcome:    classifyConnect(connectErr),
	}
	if connectErr != nil {
		p.log.Debug("connect failed", "target", t.ID, "addr", addr, "outcome", connect.Outcome, "err", connectErr)
		return []wire.ProbeResult{connect}
	}
	// The connection is handed to the health check, which gives it to its own
	// transport. Closing here as well is what guarantees the socket is
	// released even when the transport never takes it.
	defer conn.Close()

	// A TCP target has no health endpoint to call: readinessProbe is a TCP
	// check or there is none at all, so connect is the whole probe
	// (ADR-002 D2).
	if t.Method != wire.ProbeMethodGRPC && t.Method != wire.ProbeMethodHTTP {
		return []wire.ProbeResult{connect}
	}

	health := p.healthResult(ctx, t, conn, observedAt)
	return []wire.ProbeResult{connect, health}
}

// healthResult runs the health check for one target on the connection already
// opened for it and builds the result.
func (p *Prober) healthResult(ctx context.Context, t wire.Target, conn net.Conn, observedAt time.Time) wire.ProbeResult {
	var out health
	switch t.Method {
	case wire.ProbeMethodGRPC:
		out = p.grpcHealth(ctx, t, conn)
	default:
		out = p.httpHealth(ctx, t, conn)
	}
	if out.err != nil {
		p.log.Debug("health check failed",
			"target", t.ID, "method", t.Method, "outcome", out.outcome, "err", out.err)
	}
	return wire.ProbeResult{
		TargetID:   t.ID,
		Kind:       wire.ProbeKindHealth,
		ObservedAt: observedAt,
		ResponseMS: out.responseMS,
		Outcome:    out.outcome,
		HTTPStatus: out.httpStatus,
	}
}

// health is what one health or business call observed. err is kept for the
// log line only: the reported value is outcome.
type health struct {
	responseMS float64
	outcome    string
	httpStatus int
	err        error
}

// keepSucceeded drops every result that is not an ok. Round uses it once its
// context is done, so a failure caused by that cancellation is not reported
// as the target's.
func keepSucceeded(results []wire.ProbeResult) []wire.ProbeResult {
	out := results[:0]
	for _, r := range results {
		if r.Outcome == wire.ProbeOutcomeOK {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// targetAddr is the target's probe address. ADR-002 D2 probes the Service
// ClusterIP and never a DNS name, so a CoreDNS failure stays separable from a
// target failure; this is where that holds, and no name is resolved here.
func targetAddr(t wire.Target) string {
	return net.JoinHostPort(t.ClusterIP, strconv.Itoa(t.Port))
}

// millis is a duration in milliseconds, bounded by what wire accepts so a
// clock oddity cannot cost the batch its validation.
func millis(d time.Duration) float64 {
	ms := float64(d) / float64(time.Millisecond)
	if ms < 0 {
		return 0
	}
	if ms > wire.MaxProbeMS {
		return wire.MaxProbeMS
	}
	return ms
}

// headerSafe reports whether s can go out as a header value: printable ASCII
// only, so no newline can split the request.
func headerSafe(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
