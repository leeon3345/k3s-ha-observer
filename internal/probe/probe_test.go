package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// newProber builds a Prober for a test, failing the test if the options are
// rejected.
func newProber(t *testing.T, opts Options) *Prober {
	t.Helper()
	p, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

// target builds a target pointing at addr.
func target(t *testing.T, id, addr, method string) wire.Target {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("port %q: %v", portStr, err)
	}
	return wire.Target{
		ID:        id,
		Namespace: "default",
		Service:   id,
		ClusterIP: host,
		Port:      port,
		Method:    method,
	}
}

// hangingListener accepts connections and then does nothing with them, which
// is what a process stopped with SIGSTOP looks like from outside: the kernel
// completes the handshake and nothing answers (ADR-002 V4). It keeps every
// accepted connection open until the test ends.
func hangingListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		var held []net.Conn
		defer func() {
			for _, c := range held {
				c.Close()
			}
			close(done)
		}()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, conn)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
	})
	return ln.Addr().String()
}

// closedAddr returns an address with nothing listening on it, so a connect to
// it is refused at once.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

// httpServer starts an HTTP/1.1 server for the health and business probes.
func httpServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// addrOf is the host:port of a test server.
func addrOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	host, err := hostPort(srv.URL)
	if err != nil {
		t.Fatalf("server URL %q: %v", srv.URL, err)
	}
	return host
}

func hostPort(rawURL string) (string, error) {
	const prefix = "http://"
	if len(rawURL) <= len(prefix) || rawURL[:len(prefix)] != prefix {
		return "", fmt.Errorf("not an http URL")
	}
	return rawURL[len(prefix):], nil
}

// byKind indexes results by (target id, kind) so a test can assert on one
// without depending on the order two kinds come back in.
func byKind(results []wire.ProbeResult) map[string]wire.ProbeResult {
	out := make(map[string]wire.ProbeResult, len(results))
	for _, r := range results {
		out[r.TargetID+"/"+r.Kind] = r
	}
	return out
}

// TestRoundFinishesWithinTimeoutWithHangingTargets is AC1: a lap over eleven
// targets where some never answer finishes in about one timeout, not in the
// sum of them, and a failed connect yields one result while a connect that
// succeeds and a health that does not yields two.
func TestRoundFinishesWithinTimeoutWithHangingTargets(t *testing.T) {
	healthy := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	healthyAddr := addrOf(t, healthy)
	hanging := hangingListener(t)
	refused := closedAddr(t)

	// Eleven targets, the count of ADR-002 D3: four answer, four hang at the
	// health check and three refuse the connection.
	var targets []wire.Target
	for i := 0; i < 4; i++ {
		targets = append(targets, target(t, fmt.Sprintf("ok-%d", i), healthyAddr, wire.ProbeMethodHTTP))
	}
	for i := 0; i < 4; i++ {
		targets = append(targets, target(t, fmt.Sprintf("hang-%d", i), hanging, wire.ProbeMethodHTTP))
	}
	for i := 0; i < 3; i++ {
		targets = append(targets, target(t, fmt.Sprintf("refused-%d", i), refused, wire.ProbeMethodHTTP))
	}
	if len(targets) != 11 {
		t.Fatalf("want 11 targets, got %d", len(targets))
	}

	const timeout = 500 * time.Millisecond
	p := newProber(t, Options{Timeout: timeout})

	start := time.Now()
	results := p.Round(context.Background(), targets)
	elapsed := time.Since(start)

	// Concurrent: one timeout plus slack, not four of them. Serial execution
	// would need at least 4 x 500ms.
	if limit := 3 * timeout; elapsed > limit {
		t.Errorf("Round took %v, want at most %v (targets must be probed concurrently)", elapsed, limit)
	}
	t.Logf("Round over %d targets took %v with a %v timeout, %d results", len(targets), elapsed, timeout, len(results))

	// 4 ok x 2 + 4 hanging x 2 + 3 refused x 1 = 19.
	if len(results) != 19 {
		t.Errorf("got %d results, want 19", len(results))
		for _, r := range results {
			t.Logf("  %s %s %s", r.TargetID, r.Kind, r.Outcome)
		}
	}

	idx := byKind(results)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("ok-%d", i)
		connect, ok := idx[id+"/connect"]
		if !ok {
			t.Fatalf("%s: no connect result", id)
		}
		if connect.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("%s connect: outcome %q, want ok", id, connect.Outcome)
		}
		if connect.ResponseMS != 0 {
			t.Errorf("%s connect: response_ms %v, want 0 (a connect result carries only connect_ms)", id, connect.ResponseMS)
		}
		health, ok := idx[id+"/health"]
		if !ok {
			t.Fatalf("%s: no health result", id)
		}
		if health.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("%s health: outcome %q, want ok", id, health.Outcome)
		}
		if health.HTTPStatus != http.StatusOK {
			t.Errorf("%s health: http_status %d, want 200", id, health.HTTPStatus)
		}
		if health.ConnectMS != 0 {
			t.Errorf("%s health: connect_ms %v, want 0", id, health.ConnectMS)
		}
	}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("hang-%d", i)
		connect, ok := idx[id+"/connect"]
		if !ok {
			t.Fatalf("%s: no connect result", id)
		}
		if connect.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("%s connect: outcome %q, want ok (the kernel completes the handshake)", id, connect.Outcome)
		}
		health, ok := idx[id+"/health"]
		if !ok {
			t.Fatalf("%s: no health result", id)
		}
		if health.Outcome != wire.ProbeOutcomeTimeout {
			t.Errorf("%s health: outcome %q, want timeout", id, health.Outcome)
		}
	}
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("refused-%d", i)
		connect, ok := idx[id+"/connect"]
		if !ok {
			t.Fatalf("%s: no connect result", id)
		}
		if connect.Outcome != wire.ProbeOutcomeRefused {
			t.Errorf("%s connect: outcome %q, want refused", id, connect.Outcome)
		}
		if _, ok := idx[id+"/health"]; ok {
			t.Errorf("%s: a failed connect must not produce a health result", id)
		}
	}

	// Every result has to pass the transport contract, or the whole batch is
	// rejected and the heartbeat with it.
	assertValid(t, results)
}

// assertValid runs the wire validation every result has to pass once it is on
// a batch.
func assertValid(t *testing.T, results []wire.ProbeResult) {
	t.Helper()
	now := time.Now().UTC()
	batch := wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       "master-1",
		BootID:        "0123456789abcdef0123456789abcdef",
		Seq:           1,
		BootStartedAt: now.Add(-time.Minute),
		AgentTime:     now,
		Probes:        results,
		ProbeStatus:   wire.ProbeStatusOK,
	}
	if err := batch.Validate(now, time.Hour); err != nil {
		t.Errorf("a batch carrying these results is invalid: %v", err)
	}
}

// TestRoundTCPTargetProbesConnectOnly covers a target whose readinessProbe is
// a TCP check or absent, such as redis-cart: there is nothing to call, so
// connect is the whole probe (ADR-002 D1·D2).
func TestRoundTCPTargetProbesConnectOnly(t *testing.T) {
	addr := hangingListener(t)
	p := newProber(t, Options{Timeout: 300 * time.Millisecond})

	start := time.Now()
	results := p.Round(context.Background(), []wire.Target{
		target(t, "redis-cart", addr, wire.ProbeMethodTCP),
	})
	elapsed := time.Since(start)

	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if results[0].Kind != wire.ProbeKindConnect || results[0].Outcome != wire.ProbeOutcomeOK {
		t.Errorf("got %s/%s, want connect/ok", results[0].Kind, results[0].Outcome)
	}
	// A TCP target must not wait for a health check it never makes.
	if elapsed > 150*time.Millisecond {
		t.Errorf("a TCP-only probe took %v, want well under the timeout", elapsed)
	}
	t.Logf("TCP-only probe took %v, connect_ms=%v", elapsed, results[0].ConnectMS)
	assertValid(t, results)
}

// TestRoundNoTargets checks that an empty list is nothing to do here: the
// no_targets status on the batch is TASK-002's (Task Scope 3).
func TestRoundNoTargets(t *testing.T) {
	p := newProber(t, Options{})
	if got := p.Round(context.Background(), nil); got != nil {
		t.Errorf("Round with no targets returned %d results, want none", len(got))
	}
}

// TestRoundReturnsOnCancel is AC7: a cancelled context ends the lap at once,
// with the results it already had and no failure invented from the
// cancellation. TASK-002 relies on this, because a Round that hangs stops the
// heartbeat and makes the Hub call this live node Unreachable (ADR-005 D1).
func TestRoundReturnsOnCancel(t *testing.T) {
	addr := hangingListener(t)
	var targets []wire.Target
	for i := 0; i < 11; i++ {
		targets = append(targets, target(t, fmt.Sprintf("hang-%d", i), addr, wire.ProbeMethodHTTP))
	}
	// A timeout far longer than the test's patience, so what ends the lap can
	// only be the cancellation.
	p := newProber(t, Options{Timeout: 30 * time.Second})

	t.Run("cancelled while in flight", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		results := p.Round(ctx, targets)
		elapsed := time.Since(start)
		if elapsed > 2*time.Second {
			t.Errorf("Round took %v after its context was cancelled, want it to return at once", elapsed)
		}
		t.Logf("Round returned %v after cancellation with %d results", elapsed, len(results))
		assertNoFailures(t, results)
	})

	t.Run("already cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		results := p.Round(ctx, targets)
		elapsed := time.Since(start)
		if elapsed > 2*time.Second {
			t.Errorf("Round took %v on an already cancelled context", elapsed)
		}
		t.Logf("Round on an already cancelled context returned %v with %d results", elapsed, len(results))
		assertNoFailures(t, results)
	})
}

// assertNoFailures checks that no result reports a failure. After a
// cancellation the only honest answers are the probes that finished, so a
// failure here would be the lap's own deadline reported as the target's.
func assertNoFailures(t *testing.T, results []wire.ProbeResult) {
	t.Helper()
	for _, r := range results {
		if r.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("%s %s: outcome %q after cancellation, want only ok results", r.TargetID, r.Kind, r.Outcome)
		}
	}
	assertValid(t, results)
}

// TestHTTPHealthUsesReadinessPathAndHeaders checks that the health call is
// the readinessProbe's own path and headers, which is what makes it an
// observation of what kubelet already calls rather than a new endpoint
// (ADR-002 D1, Playbook §2). frontend is the HTTP case: /_healthz with a
// Cookie header (baseline §2.3).
func TestHTTPHealthUsesReadinessPathAndHeaders(t *testing.T) {
	type seen struct {
		path   string
		cookie string
		host   string
		proto  string
	}
	got := make(chan seen, 1)
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		got <- seen{path: r.URL.Path, cookie: r.Header.Get("Cookie"), host: r.Host, proto: r.Proto}
		w.WriteHeader(http.StatusOK)
	})
	tgt := target(t, "frontend", addrOf(t, srv), wire.ProbeMethodHTTP)
	tgt.HTTPPath = "/_healthz"
	tgt.HTTPHeaders = []wire.HTTPHeader{
		{Name: "Cookie", Value: "shop_session-id=x-readiness-probe"},
		{Name: "Host", Value: "frontend.example"},
	}

	p := newProber(t, Options{Timeout: 2 * time.Second})
	results := p.Round(context.Background(), []wire.Target{tgt})

	select {
	case s := <-got:
		if s.path != "/_healthz" {
			t.Errorf("path %q, want /_healthz", s.path)
		}
		if s.cookie != "shop_session-id=x-readiness-probe" {
			t.Errorf("Cookie %q, want the readinessProbe value", s.cookie)
		}
		if s.host != "frontend.example" {
			t.Errorf("Host %q, want the Host header to reach Request.Host", s.host)
		}
		t.Logf("health call: %s %s Host=%s Cookie=%s", s.proto, s.path, s.host, s.cookie)
	case <-time.After(2 * time.Second):
		t.Fatal("the health call never arrived")
	}

	idx := byKind(results)
	if h := idx["frontend/health"]; h.Outcome != wire.ProbeOutcomeOK || h.HTTPStatus != 200 {
		t.Errorf("health: %q/%d, want ok/200", h.Outcome, h.HTTPStatus)
	}
	assertValid(t, results)
}

// TestHTTPHealthNonSuccessStatus checks that a non-2xx is reported as the
// status it was, which is what ADR-006 D2 reads as a health failure.
func TestHTTPHealthNonSuccessStatus(t *testing.T) {
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	p := newProber(t, Options{Timeout: 2 * time.Second})
	results := p.Round(context.Background(), []wire.Target{
		target(t, "svc", addrOf(t, srv), wire.ProbeMethodHTTP),
	})
	h := byKind(results)["svc/health"]
	if h.Outcome != wire.ProbeOutcomeHTTPStatus {
		t.Errorf("outcome %q, want http_status", h.Outcome)
	}
	if h.HTTPStatus != http.StatusServiceUnavailable {
		t.Errorf("http_status %d, want 503", h.HTTPStatus)
	}
	if h.ResponseMS <= 0 {
		t.Errorf("response_ms %v, want a measured time", h.ResponseMS)
	}
	t.Logf("503 health: outcome=%s status=%d response_ms=%v", h.Outcome, h.HTTPStatus, h.ResponseMS)
	assertValid(t, results)
}

// TestClassifyConnect covers AC3's classification of the connect failures.
// The integration tests above produce refused and timeout against real
// sockets; a reset at connect time cannot be produced portably, so the
// mapping itself is checked here on the errors the net package returns.
func TestClassifyConnect(t *testing.T) {
	opErr := func(err error) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, wire.ProbeOutcomeOK},
		{"refused", opErr(syscall.ECONNREFUSED), wire.ProbeOutcomeRefused},
		{"reset", opErr(syscall.ECONNRESET), wire.ProbeOutcomeReset},
		{"context deadline", context.DeadlineExceeded, wire.ProbeOutcomeTimeout},
		{"socket deadline", opErr(os.ErrDeadlineExceeded), wire.ProbeOutcomeTimeout},
		{"net timeout", opErr(&timeoutError{}), wire.ProbeOutcomeTimeout},
		{"unreachable", opErr(syscall.EHOSTUNREACH), wire.ProbeOutcomeError},
		{"other", errors.New("boom"), wire.ProbeOutcomeError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifyConnect(c.err); got != c.want {
				t.Errorf("classifyConnect(%v) = %q, want %q", c.err, got, c.want)
			}
			// Every outcome a connect result can report has to be one wire
			// accepts for that kind.
			r := wire.ProbeResult{
				TargetID:   "svc",
				Kind:       wire.ProbeKindConnect,
				ObservedAt: time.Now().UTC(),
				Outcome:    classifyConnect(c.err),
			}
			assertValid(t, []wire.ProbeResult{r})
		})
	}
}

// TestClassifyResponse covers the health and business outcomes. A refusal
// cannot happen once the connection is up, and wire does not accept it for
// those kinds, so no error may map to it.
func TestClassifyResponse(t *testing.T) {
	opErr := func(err error) error {
		return &net.OpError{Op: "read", Net: "tcp", Err: err}
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, wire.ProbeOutcomeOK},
		{"context deadline", context.DeadlineExceeded, wire.ProbeOutcomeTimeout},
		{"net timeout", opErr(&timeoutError{}), wire.ProbeOutcomeTimeout},
		{"reset", opErr(syscall.ECONNRESET), wire.ProbeOutcomeReset},
		{"closed", net.ErrClosed, wire.ProbeOutcomeReset},
		{"refused is not a response outcome", opErr(syscall.ECONNREFUSED), wire.ProbeOutcomeError},
		{"other", errors.New("boom"), wire.ProbeOutcomeError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifyResponse(c.err)
			if got != c.want {
				t.Errorf("classifyResponse(%v) = %q, want %q", c.err, got, c.want)
			}
			for _, kind := range []string{wire.ProbeKindHealth, wire.ProbeKindBusiness} {
				assertValid(t, []wire.ProbeResult{{
					TargetID:   "svc",
					Kind:       kind,
					ObservedAt: time.Now().UTC(),
					Outcome:    got,
				}})
			}
		})
	}
}

// timeoutError is a net.Error that timed out, which is what a socket deadline
// surfaces as.
type timeoutError struct{}

func (*timeoutError) Error() string   { return "i/o timeout" }
func (*timeoutError) Timeout() bool   { return true }
func (*timeoutError) Temporary() bool { return true }

// TestNewRejectsBadOptions checks the validation, including a session cookie
// that would split the request.
func TestNewRejectsBadOptions(t *testing.T) {
	cases := []struct {
		name string
		opts Options
	}{
		{"negative timeout", Options{Timeout: -time.Second}},
		{"negative business timeout", Options{BusinessTimeout: -time.Second}},
		{"negative business interval", Options{BusinessInterval: -time.Second}},
		{"cookie with a newline", Options{SessionCookie: "a=b\r\nX-Evil: 1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := New(c.opts); err == nil {
				t.Error("New accepted the options, want an error")
			}
		})
	}
}

// TestNewDefaults checks the ADR-002 D4 limits are the defaults.
func TestNewDefaults(t *testing.T) {
	p := newProber(t, Options{})
	if p.opts.Timeout != 2*time.Second {
		t.Errorf("Timeout %v, want 2s (ADR-002 D4)", p.opts.Timeout)
	}
	if p.opts.BusinessTimeout != 4*time.Second {
		t.Errorf("BusinessTimeout %v, want 4s (ADR-002 D4)", p.opts.BusinessTimeout)
	}
	if p.opts.BusinessInterval != 5*time.Second {
		t.Errorf("BusinessInterval %v, want 5s (ADR-002 D4)", p.opts.BusinessInterval)
	}
	if p.opts.SessionCookie != DefaultSessionCookie {
		t.Errorf("SessionCookie %q, want the fixed default", p.opts.SessionCookie)
	}
}

// TestMillisBounds checks the duration clamp, which keeps a clock oddity from
// producing a value wire rejects and costing the batch its validation.
func TestMillisBounds(t *testing.T) {
	if got := millis(-time.Second); got != 0 {
		t.Errorf("millis(-1s) = %v, want 0", got)
	}
	if got := millis(2 * time.Hour); got != wire.MaxProbeMS {
		t.Errorf("millis(2h) = %v, want %v", got, float64(wire.MaxProbeMS))
	}
	if got := millis(1500 * time.Microsecond); got != 1.5 {
		t.Errorf("millis(1.5ms) = %v, want 1.5", got)
	}
}

// TestTargetAddrUsesClusterIP checks that the probe address is the ClusterIP
// and never a name, which is what keeps a CoreDNS failure separable from a
// target failure (ADR-002 D2).
func TestTargetAddrUsesClusterIP(t *testing.T) {
	got := targetAddr(wire.Target{ClusterIP: "10.43.0.10", Port: 8080})
	if got != "10.43.0.10:8080" {
		t.Errorf("targetAddr = %q, want 10.43.0.10:8080", got)
	}
}

// TestObservedAtIsRoundStart checks Task Scope 4: a result's observed_at is
// when the probe started, and every result of one lap shares it.
func TestObservedAtIsRoundStart(t *testing.T) {
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	fixed := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	p := newProber(t, Options{Timeout: 2 * time.Second, Now: func() time.Time { return fixed }})
	results := p.Round(context.Background(), []wire.Target{
		target(t, "a", addrOf(t, srv), wire.ProbeMethodHTTP),
		target(t, "b", addrOf(t, srv), wire.ProbeMethodHTTP),
	})
	if len(results) != 4 {
		t.Fatalf("got %d results, want 4", len(results))
	}
	for _, r := range results {
		if !r.ObservedAt.Equal(fixed) {
			t.Errorf("%s %s: observed_at %v, want the lap start %v", r.TargetID, r.Kind, r.ObservedAt, fixed)
		}
	}
}

// TestRoundKeepsTargetOrder checks that results come back in target order, so
// a batch is the same whatever order the concurrent probes finished in.
func TestRoundKeepsTargetOrder(t *testing.T) {
	fast := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	slow := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	})
	p := newProber(t, Options{Timeout: 2 * time.Second})
	results := p.Round(context.Background(), []wire.Target{
		target(t, "slow", addrOf(t, slow), wire.ProbeMethodHTTP),
		target(t, "fast", addrOf(t, fast), wire.ProbeMethodHTTP),
	})
	want := []string{"slow/connect", "slow/health", "fast/connect", "fast/health"}
	if len(results) != len(want) {
		t.Fatalf("got %d results, want %d", len(results), len(want))
	}
	for i, w := range want {
		if got := results[i].TargetID + "/" + results[i].Kind; got != w {
			t.Errorf("result %d is %s, want %s", i, got, w)
		}
	}
}

// TestRoundAtADRTimeout is AC1 at the limit ADR-002 D4 actually sets: eleven
// targets, four of which never answer, and a lap that still ends in about the
// two seconds one target is given. This is the detection delay ADR-006 D2
// counts on (5s + 5s + 2s + 1s, about 13s worst case).
func TestRoundAtADRTimeout(t *testing.T) {
	healthy := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	healthyAddr := addrOf(t, healthy)
	hanging := hangingListener(t)

	var targets []wire.Target
	for i := 0; i < 7; i++ {
		targets = append(targets, target(t, fmt.Sprintf("ok-%d", i), healthyAddr, wire.ProbeMethodHTTP))
	}
	for i := 0; i < 4; i++ {
		targets = append(targets, target(t, fmt.Sprintf("hang-%d", i), hanging, wire.ProbeMethodHTTP))
	}

	// The default, which is ADR-002 D4's two seconds.
	p := newProber(t, Options{})
	start := time.Now()
	results := p.Round(context.Background(), targets)
	elapsed := time.Since(start)

	if elapsed < DefaultTimeout {
		t.Errorf("Round took %v, less than the %v limit a hanging target must hit", elapsed, DefaultTimeout)
	}
	// Serial probing of four hanging targets would take at least eight
	// seconds, and TASK-002's three second lap deadline would cut the lap
	// short every time.
	if limit := DefaultTimeout + time.Second; elapsed > limit {
		t.Errorf("Round over %d targets took %v, want at most %v", len(targets), elapsed, limit)
	}
	t.Logf("11 targets, 4 hanging, %v limit: Round took %v and returned %d results",
		DefaultTimeout, elapsed, len(results))

	if len(results) != 22 {
		t.Errorf("got %d results, want 22", len(results))
	}
	idx := byKind(results)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("hang-%d", i)
		if got := idx[id+"/health"].Outcome; got != wire.ProbeOutcomeTimeout {
			t.Errorf("%s health: outcome %q, want timeout", id, got)
		}
	}
	assertValid(t, results)
}
