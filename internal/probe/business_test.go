package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// businessTarget builds the one target marked for the business call.
func businessTarget(t *testing.T, srv *httptest.Server) wire.Target {
	t.Helper()
	tgt := target(t, "frontend", addrOf(t, srv), wire.ProbeMethodHTTP)
	tgt.HTTPPath = "/_healthz"
	tgt.HTTPHeaders = []wire.HTTPHeader{{Name: "Cookie", Value: "shop_session-id=x-readiness-probe"}}
	tgt.Business = true
	return tgt
}

// fixedTargets is a Targets function returning one list, as Sender.Targets
// does in the Agent.
func fixedTargets(list ...wire.Target) func() (string, []wire.Target) {
	return func() (string, []wire.Target) { return "v1", list }
}

// runBusiness starts RunBusiness and stops it when the test ends.
func runBusiness(t *testing.T, p *Prober) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.RunBusiness(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("RunBusiness did not stop")
		}
	})
}

// waitForBusiness polls TakeBusiness until it hands something over.
func waitForBusiness(t *testing.T, p *Prober, within time.Duration) []wire.ProbeResult {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if got := p.TakeBusiness(); len(got) > 0 {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no business result within %v", within)
	return nil
}

// TestBusinessDoesNotBlockRound is the first half of AC2: a business call
// that takes as long as its whole limit does not hold up a lap. ADR-006 D1
// 전제 3 requires it: the lap's results carry the heartbeat, and they must go
// out as soon as the lap ends.
func TestBusinessDoesNotBlockRound(t *testing.T) {
	// A frontend that accepts the connection and never answers, so the
	// business call runs for its full limit.
	stuck := hangingListener(t)
	stuckTarget := target(t, "frontend", stuck, wire.ProbeMethodHTTP)
	stuckTarget.Business = true

	fast := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	p := newProber(t, Options{
		Timeout:          2 * time.Second,
		BusinessTimeout:  4 * time.Second,
		BusinessInterval: 50 * time.Millisecond,
		Targets:          fixedTargets(stuckTarget),
	})
	runBusiness(t, p)

	// Let a business call get under way before the lap starts.
	time.Sleep(150 * time.Millisecond)

	start := time.Now()
	results := p.Round(context.Background(), []wire.Target{
		target(t, "productcatalogservice", addrOf(t, fast), wire.ProbeMethodHTTP),
	})
	elapsed := time.Since(start)

	if elapsed > 500*time.Millisecond {
		t.Errorf("Round took %v while a 4s business call was in flight, want it unaffected", elapsed)
	}
	t.Logf("Round took %v with a business call in flight (business limit 4s)", elapsed)
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	for _, r := range results {
		if r.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("%s %s: outcome %q, want ok", r.TargetID, r.Kind, r.Outcome)
		}
	}
}

// TestBusinessSkipsWhileRunning is the second half of AC2: a tick arriving
// while the previous call is still running is skipped rather than queued, and
// TakeBusiness is empty once it has handed the results over.
func TestBusinessSkipsWhileRunning(t *testing.T) {
	const (
		call     = 200 * time.Millisecond
		interval = 20 * time.Millisecond
		runFor   = 600 * time.Millisecond
	)
	var calls atomic.Int64
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(call)
		w.WriteHeader(http.StatusOK)
	})

	p := newProber(t, Options{
		BusinessTimeout:  2 * time.Second,
		BusinessInterval: interval,
		Targets:          fixedTargets(businessTarget(t, srv)),
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.RunBusiness(ctx)
	}()
	time.Sleep(runFor)
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("RunBusiness did not stop")
	}

	ticks := int64(runFor / interval)
	made := calls.Load()
	// Without skipping there would be one call per tick. With it there is at
	// most one per call duration.
	upper := int64(runFor/call) + 2
	if made < 1 {
		t.Fatalf("no business call was made in %v", runFor)
	}
	if made > upper {
		t.Errorf("%d calls in %v, want at most %d: a tick arriving during a call must be skipped (ticks offered: %d)",
			made, runFor, upper, ticks)
	}
	t.Logf("%d ticks offered over %v, %d calls made (each %v)", ticks, runFor, made, call)

	results := p.TakeBusiness()
	if len(results) == 0 {
		t.Fatal("TakeBusiness returned nothing after calls were made")
	}
	// The call still in flight when RunBusiness was stopped reports nothing:
	// a failure the shutdown caused is not the target's, the same rule Round
	// follows. So one result may be missing, and no more than one.
	if got := int64(len(results)); got != made && got != made-1 {
		t.Errorf("TakeBusiness returned %d results for %d calls, want %d or %d", got, made, made-1, made)
	}
	for _, r := range results {
		if r.Kind != wire.ProbeKindBusiness {
			t.Errorf("kind %q, want business", r.Kind)
		}
		if r.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("outcome %q, want ok", r.Outcome)
		}
		if r.ResponseMS <= 0 {
			t.Errorf("response_ms %v, want a measured time", r.ResponseMS)
		}
		if r.ConnectMS != 0 {
			t.Errorf("connect_ms %v, want 0: a business result carries only response_ms", r.ConnectMS)
		}
	}
	assertValid(t, results)

	// Taken means gone: the next batch must not carry them again.
	if again := p.TakeBusiness(); again != nil {
		t.Errorf("TakeBusiness returned %d results a second time, want none", len(again))
	}
}

// TestBusinessCallShape checks what the business call sends: GET / with the
// one fixed session cookie, and not the readinessProbe's path or headers
// (ADR-002 D1·D8).
func TestBusinessCallShape(t *testing.T) {
	type seen struct {
		method string
		path   string
		cookie string
		agent  string
	}
	var mu sync.Mutex
	var all []seen
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		all = append(all, seen{
			method: r.Method,
			path:   r.URL.Path,
			cookie: r.Header.Get("Cookie"),
			agent:  r.Header.Get("User-Agent"),
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})

	p := newProber(t, Options{
		BusinessInterval: 20 * time.Millisecond,
		Targets:          fixedTargets(businessTarget(t, srv)),
	})
	runBusiness(t, p)
	waitForBusiness(t, p, 5*time.Second)

	mu.Lock()
	defer mu.Unlock()
	if len(all) == 0 {
		t.Fatal("no call arrived")
	}
	first := all[0]
	if first.method != http.MethodGet {
		t.Errorf("method %q, want GET", first.method)
	}
	if first.path != BusinessPath {
		t.Errorf("path %q, want %q: the business call is the home screen only (ADR-002 D8)", first.path, BusinessPath)
	}
	if first.cookie != DefaultSessionCookie {
		t.Errorf("Cookie %q, want the fixed session cookie %q", first.cookie, DefaultSessionCookie)
	}
	if first.agent != userAgent {
		t.Errorf("User-Agent %q, want %q", first.agent, userAgent)
	}
	// Every call uses the same session, so the target does not grow a cart
	// per call (ADR-002 V6).
	for i, s := range all {
		if s.cookie != first.cookie {
			t.Errorf("call %d used cookie %q, want the same session every time", i, s.cookie)
		}
	}
	t.Logf("%d business calls, all %s %s with Cookie=%s", len(all), first.method, first.path, first.cookie)
}

// TestBusinessOnlyMarkedTargets checks that only the target the Hub marked is
// called. The Hub decides which one that is (ADR-002 D1), not this package.
func TestBusinessOnlyMarkedTargets(t *testing.T) {
	var marked, unmarked atomic.Int64
	markedSrv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		marked.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	unmarkedSrv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		unmarked.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	other := target(t, "cartservice", addrOf(t, unmarkedSrv), wire.ProbeMethodHTTP)

	p := newProber(t, Options{
		BusinessInterval: 20 * time.Millisecond,
		Targets:          fixedTargets(other, businessTarget(t, markedSrv)),
	})
	runBusiness(t, p)
	results := waitForBusiness(t, p, 5*time.Second)

	for _, r := range results {
		if r.TargetID != "frontend" {
			t.Errorf("business result for %q, want frontend only", r.TargetID)
		}
	}
	if unmarked.Load() != 0 {
		t.Errorf("the unmarked target got %d business calls, want 0", unmarked.Load())
	}
	if marked.Load() == 0 {
		t.Error("the marked target got no business call")
	}
}

// TestBusinessHTTPStatus checks that a failing home screen is reported as its
// status. ADR-006 D2 reads this as evidence about a dependency, not as the
// frontend being down, so the status has to survive to the Hub.
func TestBusinessHTTPStatus(t *testing.T) {
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	p := newProber(t, Options{
		BusinessInterval: 20 * time.Millisecond,
		Targets:          fixedTargets(businessTarget(t, srv)),
	})
	runBusiness(t, p)
	results := waitForBusiness(t, p, 5*time.Second)

	for _, r := range results {
		if r.Outcome != wire.ProbeOutcomeHTTPStatus {
			t.Errorf("outcome %q, want http_status", r.Outcome)
		}
		if r.HTTPStatus != http.StatusInternalServerError {
			t.Errorf("http_status %d, want 500", r.HTTPStatus)
		}
	}
	assertValid(t, results)
	t.Logf("a 500 home screen -> %s/%d", results[0].Outcome, results[0].HTTPStatus)
}

// TestBusinessTimeout checks that a frontend that never answers is a timeout
// bounded by BusinessTimeout.
func TestBusinessTimeout(t *testing.T) {
	stuck := target(t, "frontend", hangingListener(t), wire.ProbeMethodHTTP)
	stuck.Business = true
	const limit = 300 * time.Millisecond
	p := newProber(t, Options{
		BusinessTimeout:  limit,
		BusinessInterval: 20 * time.Millisecond,
		Targets:          fixedTargets(stuck),
	})
	runBusiness(t, p)
	start := time.Now()
	results := waitForBusiness(t, p, 5*time.Second)
	elapsed := time.Since(start)

	if results[0].Outcome != wire.ProbeOutcomeTimeout {
		t.Errorf("outcome %q, want timeout", results[0].Outcome)
	}
	if elapsed > 10*limit {
		t.Errorf("the first result took %v, want about the %v limit", elapsed, limit)
	}
	t.Logf("a stuck frontend -> %s after about %v (limit %v)", results[0].Outcome, elapsed, limit)
	assertValid(t, results)
}

// TestRunBusinessWithoutTargets checks that RunBusiness returns at once when
// there is no target list function, which is the Round-only use of a Prober.
func TestRunBusinessWithoutTargets(t *testing.T) {
	p := newProber(t, Options{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.RunBusiness(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunBusiness did not return without a Targets function")
	}
}

// TestRunBusinessWithNoMarkedTarget checks that a list with nothing marked is
// simply no work, not an error: the Hub may send a list before it knows which
// target carries the business call.
func TestRunBusinessWithNoMarkedTarget(t *testing.T) {
	srv := httpServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a target that is not marked for the business call was called")
		w.WriteHeader(http.StatusOK)
	})
	p := newProber(t, Options{
		BusinessInterval: 10 * time.Millisecond,
		Targets:          fixedTargets(target(t, "cartservice", addrOf(t, srv), wire.ProbeMethodHTTP)),
	})
	runBusiness(t, p)
	time.Sleep(100 * time.Millisecond)
	if got := p.TakeBusiness(); got != nil {
		t.Errorf("TakeBusiness returned %d results, want none", len(got))
	}
}

// TestKeepBusinessDropsOldest checks the bound on held results. TASK-002
// drains them every five seconds, so reaching it means the batch loop has
// stopped; the Agent has a 64Mi limit (ADR-002 V7) and the newest results are
// the ones a verdict is made on.
func TestKeepBusinessDropsOldest(t *testing.T) {
	p := newProber(t, Options{})
	now := time.Now().UTC()
	for i := 0; i < maxBusinessPending+10; i++ {
		p.keepBusiness([]wire.ProbeResult{{
			TargetID:   "frontend",
			Kind:       wire.ProbeKindBusiness,
			ObservedAt: now.Add(time.Duration(i) * time.Millisecond),
			Outcome:    wire.ProbeOutcomeOK,
		}})
	}
	if got := p.DroppedBusiness(); got != 10 {
		t.Errorf("DroppedBusiness = %d, want 10", got)
	}
	held := p.TakeBusiness()
	if len(held) != maxBusinessPending {
		t.Fatalf("held %d results, want %d", len(held), maxBusinessPending)
	}
	// The ones kept are the newest.
	want := now.Add(10 * time.Millisecond)
	if !held[0].ObservedAt.Equal(want) {
		t.Errorf("the oldest held result is from %v, want %v", held[0].ObservedAt, want)
	}
}

// TestTakeBusinessBeforeAnyCall checks that a batch built before the first
// business call simply carries none.
func TestTakeBusinessBeforeAnyCall(t *testing.T) {
	p := newProber(t, Options{})
	if got := p.TakeBusiness(); got != nil {
		t.Errorf("TakeBusiness returned %d results before any call, want none", len(got))
	}
}
