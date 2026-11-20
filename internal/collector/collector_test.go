package collector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// clock is the injected Hub clock, so the takeover and expiry rules can be
// exercised without waiting (TASK-001 A3 "시각은 주입한 시계로").
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(t time.Time) *clock { return &clock{now: t} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var base = time.Date(2026, 11, 11, 3, 0, 0, 0, time.UTC)

func bootID(n int) string { return strings.Repeat(fmt.Sprintf("%08x", n), 4) }

// later returns the later of two times. A batch must satisfy
// boot_started_at <= agent_time, so a sender claiming a future boot start must
// report an agent_time at least as late.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type fixture struct {
	t   *testing.T
	c   *Collector
	clk *clock
	srv *httptest.Server
}

func newFixture(t *testing.T, opts Options) *fixture {
	t.Helper()
	clk := newClock(base)
	if opts.MaxBodyBytes == 0 {
		opts.MaxBodyBytes = 65536
	}
	if opts.MaxClockSkew == 0 {
		opts.MaxClockSkew = 30 * time.Second
	}
	if opts.MaxAgents == 0 {
		opts.MaxAgents = 16
	}
	if opts.BootTakeoverAfter == 0 {
		opts.BootTakeoverAfter = 15 * time.Second
	}
	if opts.AgentExpiry == 0 {
		opts.AgentExpiry = 60 * time.Second
	}
	opts.Now = clk.Now
	c := New(opts)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &fixture{t: t, c: c, clk: clk, srv: srv}
}

func batch(agentID string, boot int, seq uint64, bootStarted, agentTime time.Time) wire.Batch {
	return wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       agentID,
		BootID:        bootID(boot),
		Seq:           seq,
		BootStartedAt: bootStarted,
		AgentTime:     agentTime,
		AgentVersion:  "sha-02ce441",
	}
}

// post sends a batch and returns the status and the decoded body.
func (f *fixture) post(b wire.Batch) (int, map[string]string) {
	f.t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		f.t.Fatalf("Marshal() = %v", err)
	}
	return f.postRaw("application/json", string(body))
}

func (f *fixture) postRaw(contentType, body string) (int, map[string]string) {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(body))
	if err != nil {
		f.t.Fatalf("NewRequest() = %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	var decoded map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	return resp.StatusCode, decoded
}

// expect asserts the status and either the result or the error code.
func (f *fixture) expect(b wire.Batch, wantStatus int, wantKey, wantValue string) {
	f.t.Helper()
	status, body := f.post(b)
	if status != wantStatus {
		f.t.Fatalf("status = %d, want %d (body %v)", status, wantStatus, body)
	}
	if got := body[wantKey]; got != wantValue {
		f.t.Fatalf("%s = %q, want %q (body %v)", wantKey, got, wantValue, body)
	}
}

// --- current boot decision table (TASK-001 "현재 boot 판정") ---

// Row 1: an unknown agent_id with room in the table.
func TestNewAgentApplied(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	s := f.c.Snapshot()
	if len(s.Agents) != 1 {
		t.Fatalf("agents = %d, want 1", len(s.Agents))
	}
	a := s.Agents[0]
	if a.AgentID != "master-1" || a.BootID != bootID(1) || a.LastSeq != 1 {
		t.Fatalf("unexpected row: %+v", a)
	}
	if a.AgentVersion != "sha-02ce441" {
		t.Errorf("AgentVersion = %q", a.AgentVersion)
	}
	if s.Counters.AppliedTotal != 1 || s.Counters.ReceivedTotal != 1 {
		t.Errorf("counters = %+v", s.Counters)
	}
}

// Row 4: the same boot with a higher seq updates the state.
func TestSameBootHigherSeqApplied(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.clk.advance(5 * time.Second)
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	if got := f.c.Snapshot().Agents[0].LastSeq; got != 2 {
		t.Fatalf("LastSeq = %d, want 2", got)
	}
}

// Row 5: the same boot with a seq at or below the last one does not change state.
func TestSameBootStaleSeqNotApplied(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	for _, seq := range []uint64{5, 4, 1} {
		f.expect(batch("master-1", 1, seq, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleSeq))
	}
	s := f.c.Snapshot()
	if got := s.Agents[0].LastSeq; got != 5 {
		t.Fatalf("LastSeq = %d, want 5 (state must not move backwards)", got)
	}
	if s.Counters.StaleSeqTotal != 3 {
		t.Errorf("StaleSeqTotal = %d, want 3", s.Counters.StaleSeqTotal)
	}
}

// Row 6: a different boot that started later replaces the current boot.
func TestNewerBootReplaces(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 9, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	newerStart := base.Add(time.Second)
	f.clk.advance(2 * time.Second)
	f.expect(batch("master-1", 2, 1, newerStart, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	a := f.c.Snapshot().Agents[0]
	if a.BootID != bootID(2) || a.LastSeq != 1 {
		t.Fatalf("current boot not replaced: %+v", a)
	}
}

// Row 7: a late batch from a previous boot does not overwrite the new one
// while the current boot is still being applied.
func TestOlderBootStaleBootWhileCurrentIsActive(t *testing.T) {
	f := newFixture(t, Options{})
	newerStart := base.Add(time.Second)
	f.expect(batch("master-1", 2, 3, newerStart, newerStart), http.StatusOK, "result", string(wire.ResultApplied))

	// Normal Agent cadence: 5s < boot-takeover-after 15s.
	f.clk.advance(5 * time.Second)
	f.expect(batch("master-1", 1, 100, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleBoot))

	a := f.c.Snapshot().Agents[0]
	if a.BootID != bootID(2) || a.LastSeq != 3 {
		t.Fatalf("stale boot changed the state: %+v", a)
	}
	if f.c.Snapshot().Counters.StaleBootTotal != 1 {
		t.Errorf("StaleBootTotal = %d, want 1", f.c.Snapshot().Counters.StaleBootTotal)
	}
	// Equal start times behave the same way.
	f.expect(batch("master-1", 3, 1, newerStart, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleBoot))
}

// Row 8: once the current boot has been quiet for longer than
// boot-takeover-after, another boot takes over even with an earlier start.
func TestTakeoverAfterCurrentBootGoesQuiet(t *testing.T) {
	f := newFixture(t, Options{BootTakeoverAfter: 15 * time.Second})
	// Move the Hub clock well past both start times so neither is in the
	// future relative to recv_time.
	f.clk.advance(2 * time.Minute)
	newerStart := base.Add(time.Minute)
	f.expect(batch("master-1", 2, 7, newerStart, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	f.clk.advance(15*time.Second + time.Millisecond)
	f.expect(batch("master-1", 1, 1, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	s := f.c.Snapshot()
	if s.Agents[0].BootID != bootID(1) {
		t.Fatalf("takeover did not happen: %+v", s.Agents[0])
	}
	if s.Counters.TakeoverTotal != 1 {
		t.Errorf("TakeoverTotal = %d, want 1", s.Counters.TakeoverTotal)
	}
}

// The takeover rule must not fire at the normal 5s Agent cadence: a healthy
// Agent keeps getting applied, so a late previous-boot batch stays stale.
func TestNoTakeoverAtNormalCadence(t *testing.T) {
	f := newFixture(t, Options{})
	f.clk.advance(2 * time.Minute)
	newerStart := base.Add(time.Minute)
	f.expect(batch("master-1", 2, 1, newerStart, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	for seq := uint64(2); seq <= 10; seq++ {
		f.clk.advance(5 * time.Second)
		f.expect(batch("master-1", 2, seq, newerStart, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
		f.expect(batch("master-1", 1, seq, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleBoot))
	}
	s := f.c.Snapshot()
	if s.Agents[0].BootID != bootID(2) {
		t.Fatalf("current boot changed at normal cadence: %+v", s.Agents[0])
	}
	if s.Counters.TakeoverTotal != 0 {
		t.Errorf("TakeoverTotal = %d, want 0", s.Counters.TakeoverTotal)
	}
}

// The residual risk and its recovery: a batch with boot_started_at inside the
// allowed future window takes the current boot slot, the real Agent is then
// stale, and it only recovers after the impostor stops for the takeover
// window (TASK-001 "남는 위험", Q6).
func TestFutureBootPreemptsAndRecoversAfterSenderStops(t *testing.T) {
	f := newFixture(t, Options{MaxClockSkew: 30 * time.Second, BootTakeoverAfter: 15 * time.Second})

	// The real Agent holds the slot.
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	// A batch claiming a start time inside recv+30s wins the slot.
	preempt := f.clk.Now().Add(30 * time.Second)
	f.expect(batch("master-1", 2, 1, preempt, preempt), http.StatusOK, "result", string(wire.ResultApplied))
	if got := f.c.Snapshot().Agents[0].BootID; got != bootID(2) {
		t.Fatalf("BootID = %q, want the preempting boot", got)
	}

	// While it keeps sending, the real Agent stays stale.
	for i := 0; i < 3; i++ {
		f.clk.advance(5 * time.Second)
		f.expect(batch("master-1", 2, uint64(2+i), preempt, later(preempt, f.clk.Now())), http.StatusOK, "result", string(wire.ResultApplied))
		f.expect(batch("master-1", 1, uint64(2+i), base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleBoot))
	}

	// Once it stops for longer than boot-takeover-after, the real Agent wins.
	f.clk.advance(15*time.Second + time.Millisecond)
	f.expect(batch("master-1", 1, 99, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
	if got := f.c.Snapshot().Agents[0].BootID; got != bootID(1) {
		t.Fatalf("BootID = %q, want the real Agent to have recovered", got)
	}
}

// A future boot_started_at beyond recv+max-clock-skew is rejected outright,
// so it cannot preempt at all.
func TestFutureBeyondSkewCannotPreempt(t *testing.T) {
	f := newFixture(t, Options{MaxClockSkew: 30 * time.Second})
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	tooFar := f.clk.Now().Add(31 * time.Second)
	f.expect(batch("master-1", 2, 1, tooFar, tooFar), http.StatusBadRequest, "error", wire.ReasonAgentTimeInFuture)

	// agent_time inside the window but boot_started_at beyond it.
	b := batch("master-1", 2, 1, f.clk.Now().Add(31*time.Second), f.clk.Now())
	f.expect(b, http.StatusBadRequest, "error", wire.ReasonBootStartedAtAfterAgent)

	if got := f.c.Snapshot().Agents[0].BootID; got != bootID(1) {
		t.Fatalf("BootID = %q, want the original boot untouched", got)
	}
}

// Rows 2 and 3: the table is bounded by max-agents; only an entry silent for
// longer than agent-expiry is evicted to make room.
func TestMaxAgentsAndExpiry(t *testing.T) {
	f := newFixture(t, Options{MaxAgents: 2, AgentExpiry: 60 * time.Second})

	f.expect(batch("node-a", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.clk.advance(time.Second)
	f.expect(batch("node-b", 2, 1, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	// Row 3: full table, nothing expired yet.
	f.clk.advance(time.Second)
	f.expect(batch("node-c", 3, 1, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrAgentTableFull)
	if n := len(f.c.Snapshot().Agents); n != 2 {
		t.Fatalf("agents = %d, want 2", n)
	}
	if f.c.Snapshot().Counters.TableFullTotal != 1 {
		t.Errorf("TableFullTotal = %d, want 1", f.c.Snapshot().Counters.TableFullTotal)
	}

	// node-b keeps reporting; node-a goes quiet past agent-expiry.
	f.clk.advance(61 * time.Second)
	f.expect(batch("node-b", 2, 2, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	// Row 2: the oldest expired entry (node-a) is evicted for node-c.
	f.expect(batch("node-c", 3, 1, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	s := f.c.Snapshot()
	if s.Counters.EvictedTotal != 1 {
		t.Errorf("EvictedTotal = %d, want 1", s.Counters.EvictedTotal)
	}
	ids := map[string]bool{}
	for _, a := range s.Agents {
		ids[a.AgentID] = true
	}
	if ids["node-a"] || !ids["node-b"] || !ids["node-c"] {
		t.Fatalf("wrong survivors: %v", ids)
	}
}

// Only expired entries may be evicted: a full table of active agents refuses
// a new agent_id rather than dropping a live one.
func TestFullTableOfActiveAgentsRefuses(t *testing.T) {
	f := newFixture(t, Options{MaxAgents: 3, AgentExpiry: 60 * time.Second})
	for i, id := range []string{"node-a", "node-b", "node-c"} {
		f.expect(batch(id, i+1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	}
	// All three keep reporting well inside agent-expiry.
	for round := uint64(2); round < 5; round++ {
		f.clk.advance(5 * time.Second)
		for i, id := range []string{"node-a", "node-b", "node-c"} {
			f.expect(batch(id, i+1, round, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
		}
		f.expect(batch("node-d", 9, 1, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrAgentTableFull)
	}
	if n := len(f.c.Snapshot().Agents); n != 3 {
		t.Fatalf("agents = %d, want 3", n)
	}
}

// A stale batch still counts as receipt, so it keeps the entry from expiring.
func TestStaleBatchRefreshesLastRecvTime(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.clk.advance(10 * time.Second)
	f.expect(batch("master-1", 1, 1, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleSeq))

	a := f.c.Snapshot().Agents[0]
	if !a.LastRecvTime.Equal(f.clk.Now()) {
		t.Fatalf("LastRecvTime = %v, want %v", a.LastRecvTime, f.clk.Now())
	}
	if a.AgeSeconds != 0 {
		t.Errorf("AgeSeconds = %v, want 0", a.AgeSeconds)
	}
}

// --- HTTP contract (TASK-001 AC7) ---

func TestValidationRejections(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*wire.Batch)
		reason string
	}{
		{"schema version", func(b *wire.Batch) { b.SchemaVersion = 2 }, wire.ReasonUnsupportedSchemaVersion},
		{"agent id", func(b *wire.Batch) { b.AgentID = "Master_1" }, wire.ReasonInvalidAgentID},
		{"agent id too long", func(b *wire.Batch) { b.AgentID = strings.Repeat("a", 254) }, wire.ReasonInvalidAgentID},
		{"boot id", func(b *wire.Batch) { b.BootID = "zz" }, wire.ReasonInvalidBootID},
		{"seq zero", func(b *wire.Batch) { b.Seq = 0 }, wire.ReasonInvalidSeq},
		{"boot started missing", func(b *wire.Batch) { b.BootStartedAt = time.Time{} }, wire.ReasonMissingBootStartedAt},
		{"agent time missing", func(b *wire.Batch) { b.AgentTime = time.Time{} }, wire.ReasonMissingAgentTime},
		{
			"boot started after agent time",
			func(b *wire.Batch) { b.BootStartedAt = b.AgentTime.Add(time.Second) },
			wire.ReasonBootStartedAtAfterAgent,
		},
		{
			"agent version too long",
			func(b *wire.Batch) { b.AgentVersion = strings.Repeat("v", 65) },
			wire.ReasonInvalidAgentVersion,
		},
		{
			"agent version bad char",
			func(b *wire.Batch) { b.AgentVersion = "sha 1" },
			wire.ReasonInvalidAgentVersion,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, Options{})
			b := batch("master-1", 1, 1, base, base)
			tc.mutate(&b)
			f.expect(b, http.StatusBadRequest, "error", tc.reason)
			if n := len(f.c.Snapshot().Agents); n != 0 {
				t.Fatalf("a rejected batch created %d table entries", n)
			}
			if f.c.Snapshot().Counters.RejectedTotal != 1 {
				t.Errorf("RejectedTotal = %d, want 1", f.c.Snapshot().Counters.RejectedTotal)
			}
		})
	}
}

func TestMalformedJSON(t *testing.T) {
	f := newFixture(t, Options{})
	status, body := f.postRaw("application/json", "{not json")
	if status != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
		t.Fatalf("status = %d, body = %v", status, body)
	}
}

func TestRequestTooLarge(t *testing.T) {
	f := newFixture(t, Options{MaxBodyBytes: 128})
	big := `{"schema_version":1,"agent_id":"master-1","pad":"` + strings.Repeat("x", 500) + `"}`
	status, body := f.postRaw("application/json", big)
	if status != http.StatusRequestEntityTooLarge || body["error"] != ErrRequestTooLarge {
		t.Fatalf("status = %d, body = %v", status, body)
	}
	if f.c.Snapshot().Counters.TooLargeTotal != 1 {
		t.Errorf("TooLargeTotal = %d, want 1", f.c.Snapshot().Counters.TooLargeTotal)
	}
}

func TestUnsupportedMediaType(t *testing.T) {
	for _, ct := range []string{"", "text/plain", "application/xml", "application/jsonx"} {
		f := newFixture(t, Options{})
		status, body := f.postRaw(ct, `{"schema_version":1}`)
		if status != http.StatusUnsupportedMediaType || body["error"] != ErrUnsupportedMedia {
			t.Fatalf("Content-Type %q: status = %d, body = %v", ct, status, body)
		}
	}
}

func TestContentTypeWithCharsetAccepted(t *testing.T) {
	f := newFixture(t, Options{})
	b, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	status, body := f.postRaw("application/json; charset=utf-8", string(b))
	if status != http.StatusOK || body["result"] != string(wire.ResultApplied) {
		t.Fatalf("status = %d, body = %v", status, body)
	}
}

// AC6: while shutting down the receive API answers 503, which is retryable.
func TestShuttingDownReturns503(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	f.c.SetShuttingDown(true)
	status, body := f.post(batch("master-1", 1, 2, base, base))
	if status != http.StatusServiceUnavailable || body["error"] != ErrShuttingDown {
		t.Fatalf("status = %d, body = %v, want 503 shutting_down", status, body)
	}
	if got := f.c.Snapshot().Agents[0].LastSeq; got != 1 {
		t.Errorf("LastSeq = %d, want 1: a refused batch must not change state", got)
	}

	f.c.SetShuttingDown(false)
	f.expect(batch("master-1", 1, 2, base, base), http.StatusOK, "result", string(wire.ResultApplied))
}

func TestMethodNotAllowed(t *testing.T) {
	f := newFixture(t, Options{})
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		req, err := http.NewRequest(method, f.srv.URL, nil)
		if err != nil {
			t.Fatalf("NewRequest() = %v", err)
		}
		resp, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatalf("Do() = %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status = %d, want 405", method, resp.StatusCode)
		}
	}
}

// A TASK-002 Agent posting the same schema version with a samples field must
// be accepted by this Hub (ADR-001 D3 deployment order Hub then Agent).
func TestSamplesFieldAccepted(t *testing.T) {
	f := newFixture(t, Options{})
	body := `{"schema_version":1,"agent_id":"master-1","boot_id":"` + bootID(1) +
		`","seq":1,"boot_started_at":"2026-11-11T03:00:00Z","agent_time":"2026-11-11T03:00:00Z",` +
		`"samples":[{"name":"cpu","value":1}]}`
	status, decoded := f.postRaw("application/json", body)
	if status != http.StatusOK || decoded["result"] != string(wire.ResultApplied) {
		t.Fatalf("status = %d, body = %v", status, decoded)
	}
}

// Parallel posts exercise the shared table under -race.
func TestConcurrentPosts(t *testing.T) {
	f := newFixture(t, Options{MaxAgents: 16})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		for seq := uint64(1); seq <= 20; seq++ {
			wg.Add(1)
			go func(i int, seq uint64) {
				defer wg.Done()
				b := batch(fmt.Sprintf("node-%d", i), i+1, seq, base, base)
				body, err := json.Marshal(b)
				if err != nil {
					t.Error(err)
					return
				}
				req, err := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(string(body)))
				if err != nil {
					t.Error(err)
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := f.srv.Client().Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("status = %d, want 200", resp.StatusCode)
				}
			}(i, seq)
		}
	}
	wg.Wait()

	s := f.c.Snapshot()
	if len(s.Agents) != 8 {
		t.Fatalf("agents = %d, want 8", len(s.Agents))
	}
	for _, a := range s.Agents {
		if a.LastSeq != 20 {
			t.Errorf("%s LastSeq = %d, want the highest seq 20", a.AgentID, a.LastSeq)
		}
	}
	if total := s.Counters.AppliedTotal + s.Counters.StaleSeqTotal; total != 160 {
		t.Errorf("applied+stale = %d, want 160", total)
	}
}

// Snapshot must be a copy: mutating it must not reach the live table.
func TestSnapshotIsACopy(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 3, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	s := f.c.Snapshot()
	s.Agents[0].LastSeq = 999
	if got := f.c.Snapshot().Agents[0].LastSeq; got != 3 {
		t.Fatalf("LastSeq = %d, want 3", got)
	}
}

// --- one request carries exactly one batch ---

// A second JSON value after the first must be refused. Otherwise a sender
// could append data that is never decoded or checked.
func TestSecondJSONValueRejected(t *testing.T) {
	f := newFixture(t, Options{})
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	second, err := json.Marshal(batch("master-2", 2, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}

	status, body := f.postRaw("application/json", string(first)+string(second))
	if status != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
		t.Fatalf("status = %d, body = %v, want 400 %s", status, body, ErrMalformedJSON)
	}
	// Neither batch may reach the table.
	if n := len(f.c.Snapshot().Agents); n != 0 {
		t.Fatalf("the table holds %d entries, want 0", n)
	}
	if f.c.Snapshot().Counters.MalformedTotal != 1 {
		t.Errorf("MalformedTotal = %d, want 1", f.c.Snapshot().Counters.MalformedTotal)
	}
}

func TestTrailingGarbageRejected(t *testing.T) {
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	for _, trailer := range []string{
		"garbage",
		"[1,2,3]",
		`"a string"`,
		"null",
		"{",
		"\x00",
	} {
		t.Run(trailer, func(t *testing.T) {
			f := newFixture(t, Options{})
			status, body := f.postRaw("application/json", string(first)+trailer)
			if status != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
				t.Fatalf("status = %d, body = %v, want 400 %s", status, body, ErrMalformedJSON)
			}
			if n := len(f.c.Snapshot().Agents); n != 0 {
				t.Fatalf("the table holds %d entries, want 0", n)
			}
		})
	}
}

// Trailing whitespace is not data and must stay acceptable.
func TestTrailingWhitespaceAccepted(t *testing.T) {
	f := newFixture(t, Options{})
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	status, body := f.postRaw("application/json", string(first)+"\n\t  \r\n")
	if status != http.StatusOK || body["result"] != string(wire.ResultApplied) {
		t.Fatalf("status = %d, body = %v, want 200 applied", status, body)
	}
}

// Padding the body past the limit with whitespace must be caught as 413. This
// is the case that proves the size limit now covers the whole request and not
// just the first value: whitespace carries no token, so the reader runs into
// the limit while looking for the end of the body.
func TestTrailingWhitespaceBeyondLimitIsTooLarge(t *testing.T) {
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	// The limit sits just above the first value, so only the padding crosses it.
	limit := int64(len(first)) + 16
	f := newFixture(t, Options{MaxBodyBytes: limit})

	status, body := f.postRaw("application/json", string(first)+strings.Repeat(" ", 4096))
	if status != http.StatusRequestEntityTooLarge || body["error"] != ErrRequestTooLarge {
		t.Fatalf("status = %d, body = %v, want 413 %s", status, body, ErrRequestTooLarge)
	}
	if f.c.Snapshot().Counters.TooLargeTotal != 1 {
		t.Errorf("TooLargeTotal = %d, want 1", f.c.Snapshot().Counters.TooLargeTotal)
	}
	if n := len(f.c.Snapshot().Agents); n != 0 {
		t.Fatalf("the table holds %d entries, want 0", n)
	}
}

// Trailing data far beyond the limit is rejected as well. Which of the two
// codes applies depends on whether the decoder meets the junk or the size
// limit first, so the guarantee asserted here is that the batch is refused and
// never reaches the table.
func TestTrailingDataBeyondLimitRejected(t *testing.T) {
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	limit := int64(len(first)) + 16
	for _, trailer := range []string{
		strings.Repeat("x", 4096),
		`{"pad":"` + strings.Repeat("y", 4096) + `"}`,
		strings.Repeat("[1]", 2048),
	} {
		f := newFixture(t, Options{MaxBodyBytes: limit})
		status, body := f.postRaw("application/json", string(first)+trailer)
		if status != http.StatusBadRequest && status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 400 or 413 (body %v)", status, body)
		}
		if body["error"] != ErrMalformedJSON && body["error"] != ErrRequestTooLarge {
			t.Fatalf("error = %q, want %q or %q", body["error"], ErrMalformedJSON, ErrRequestTooLarge)
		}
		if n := len(f.c.Snapshot().Agents); n != 0 {
			t.Fatalf("the table holds %d entries, want 0", n)
		}
	}
}

// A valid batch exactly at the limit still passes, so the stricter reading did
// not shrink the usable body size.
func TestBodyExactlyAtLimitAccepted(t *testing.T) {
	first, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	f := newFixture(t, Options{MaxBodyBytes: int64(len(first))})
	status, body := f.postRaw("application/json", string(first))
	if status != http.StatusOK || body["result"] != string(wire.ResultApplied) {
		t.Fatalf("status = %d, body = %v, want 200 applied", status, body)
	}
}

func TestEmptyBodyRejected(t *testing.T) {
	f := newFixture(t, Options{})
	status, body := f.postRaw("application/json", "")
	if status != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
		t.Fatalf("status = %d, body = %v, want 400 %s", status, body, ErrMalformedJSON)
	}
}
