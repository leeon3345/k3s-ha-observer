package collector

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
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
	t    *testing.T
	c    *Collector
	clk  *clock
	srv  *httptest.Server
	auth *fakeAuth
}

// newFixture builds a Collector on a fake clock.
//
// Unless the caller supplies its own, the Pod token check runs with a fake
// verifier that accepts testToken as the Agent ServiceAccount and reports no
// node name. That is one of the two shapes a real TokenReview answer may
// have (ADR-008 D5 check 3, V3), and it keeps the receive-path tests below
// running with authentication on rather than switched off.
func newFixture(t *testing.T, opts Options) *fixture {
	t.Helper()
	clk := newClock(base)
	fake, _ := opts.Auth.(*fakeAuth)
	if opts.Auth == nil && !opts.AuthDisabled {
		fake = &fakeAuth{identity: auth.Identity{ServiceAccount: AgentServiceAccount}}
		opts.Auth = fake
	}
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
	return &fixture{t: t, c: c, clk: clk, srv: srv, auth: fake}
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
	req.Header.Set("Authorization", "Bearer "+testToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	// Since TASK-004 the 200 body also holds an object and an array, so it is
	// decoded loosely here and the string-valued members ("result" on 200,
	// "error" on a rejection) are handed back. The full 200 shape is checked
	// by TestResponseShape.
	var raw map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	decoded := make(map[string]string, len(raw))
	for k, v := range raw {
		if s, ok := v.(string); ok {
			decoded[k] = s
		}
	}
	return resp.StatusCode, decoded
}

// postResponse sends a batch and decodes the whole 200 body.
func (f *fixture) postResponse(b wire.Batch) (int, wire.Response) {
	f.t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		f.t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, bytes.NewReader(body))
	if err != nil {
		f.t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	var decoded wire.Response
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		f.t.Fatalf("Decode() = %v", err)
	}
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

// Row 5: the same boot with a seq at or below the last one does not change
// state.
//
// Since TASK-008 the two cases are told apart, which is the point of keeping
// the duplicate key and the ordering watermark separate (ADR-001 D3): seq 5
// again is the *same batch* and answers duplicate, while 4 and 1 are batches
// the store has never seen and answer stale_seq.
func TestSameBootStaleSeqNotApplied(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	f.expect(batch("master-1", 1, 5, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultDuplicate))
	for _, seq := range []uint64{4, 1} {
		f.expect(batch("master-1", 1, seq, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleSeq))
	}
	s := f.c.Snapshot()
	if got := s.Agents[0].LastSeq; got != 5 {
		t.Fatalf("LastSeq = %d, want 5 (state must not move backwards)", got)
	}
	if s.Counters.StaleSeqTotal != 2 {
		t.Errorf("StaleSeqTotal = %d, want 2", s.Counters.StaleSeqTotal)
	}
	if s.Counters.DuplicateTotal != 1 {
		t.Errorf("DuplicateTotal = %d, want 1", s.Counters.DuplicateTotal)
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

	// agent_time inside the window but boot_started_at beyond it. Since
	// ADR-005 D5 the order of the two is no longer a rejection, so this is
	// rejected for the boot time alone (TASK-004 Scope 4).
	b := batch("master-1", 2, 1, f.clk.Now().Add(31*time.Second), f.clk.Now())
	f.expect(b, http.StatusBadRequest, "error", wire.ReasonBootStartedAtInFuture)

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
				req.Header.Set("Authorization", "Bearer "+testToken)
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

// --- TASK-004: the unified 200 response and the relaxed time rules ---

// AC4: every 200 carries the same four members. targets_version is empty and
// targets null until TASK-007 builds a list, and excluded is zero because this
// build excludes no samples (ADR-002 D5, ADR-007 D3-1).
func TestResponseShape(t *testing.T) {
	f := newFixture(t, Options{})

	status, got := f.postResponse(batch("master-1", 1, 5, base, base))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	want := wire.Response{Result: wire.ResultApplied}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("response = %+v, want %+v", got, want)
	}

	// A stale batch gets the same shape with a different result.
	status, got = f.postResponse(batch("master-1", 1, 1, base, f.clk.Now()))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if got.Result != wire.ResultStaleSeq {
		t.Fatalf("result = %q, want %q", got.Result, wire.ResultStaleSeq)
	}
	if got.Excluded != (wire.Excluded{}) || got.TargetsVersion != "" || got.Targets != nil {
		t.Fatalf("response = %+v, want zero excluded and no targets", got)
	}
}

// Every member is written out, including the empty ones: the Agent reads a
// fixed shape (TASK-004 Scope 3).
func TestResponseKeysAlwaysPresent(t *testing.T) {
	f := newFixture(t, Options{})
	body, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll() = %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("Unmarshal() = %v (%s)", err, raw)
	}
	for _, key := range []string{"result", "excluded", "targets_version", "targets"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("200 body has no %q member: %s", key, raw)
		}
	}
	if got := string(keys["targets"]); got != "null" {
		t.Errorf("targets = %s, want null", got)
	}
}

// A rejection keeps the TASK-001 error body: one string member, no response
// shape (TASK-004 Scope 3).
func TestRejectionBodyStaysErrorOnly(t *testing.T) {
	f := newFixture(t, Options{})
	status, raw := f.postRaw("application/json", `{"schema_version":2}`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if raw["error"] != wire.ReasonUnsupportedSchemaVersion {
		t.Fatalf("error = %q, want %q", raw["error"], wire.ReasonUnsupportedSchemaVersion)
	}
	if _, ok := raw["result"]; ok {
		t.Fatalf("rejection body carries a result: %v", raw)
	}
}

// AC3: an Agent clock two minutes ahead is accepted under the ADR-005 D5
// default, because a rejected batch is not a heartbeat.
func TestLargeSkewIsAccepted(t *testing.T) {
	f := newFixture(t, Options{MaxClockSkew: time.Hour})
	ahead := f.clk.Now().Add(2 * time.Minute)
	f.expect(batch("master-1", 1, 1, base, ahead), http.StatusOK, "result", string(wire.ResultApplied))
	if n := f.c.Snapshot().Counters.RejectedTotal; n != 0 {
		t.Fatalf("RejectedTotal = %d, want 0", n)
	}
	if n := f.c.Snapshot().Counters.ClockBackwardTotal; n != 0 {
		t.Fatalf("ClockBackwardTotal = %d, want 0", n)
	}
}

// AC3: boot_started_at after agent_time is accepted and counted as a clock
// jump instead of rejected (ADR-005 D5).
func TestClockBackwardIsCountedNotRejected(t *testing.T) {
	f := newFixture(t, Options{MaxClockSkew: time.Hour})
	// The process started at base, then the clock stepped back a minute.
	stepped := base.Add(-time.Minute)
	f.expect(batch("master-1", 1, 1, base, stepped), http.StatusOK, "result", string(wire.ResultApplied))

	s := f.c.Snapshot()
	if s.Counters.ClockBackwardTotal != 1 {
		t.Fatalf("ClockBackwardTotal = %d, want 1", s.Counters.ClockBackwardTotal)
	}
	if s.Counters.RejectedTotal != 0 {
		t.Fatalf("RejectedTotal = %d, want 0", s.Counters.RejectedTotal)
	}
	if s.Counters.AppliedTotal != 1 {
		t.Fatalf("AppliedTotal = %d, want 1", s.Counters.AppliedTotal)
	}

	// A normal batch does not raise the counter.
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
	if n := f.c.Snapshot().Counters.ClockBackwardTotal; n != 1 {
		t.Fatalf("ClockBackwardTotal = %d, want 1", n)
	}
}

// The counter is part of the /diag counters document (AC3).
func TestClockBackwardCounterIsInDiag(t *testing.T) {
	f := newFixture(t, Options{MaxClockSkew: time.Hour})
	f.expect(batch("master-1", 1, 1, base, base.Add(-time.Minute)), http.StatusOK, "result", string(wire.ResultApplied))
	raw, err := json.Marshal(f.c.Snapshot().Counters)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if !strings.Contains(string(raw), `"clock_backward_total":1`) {
		t.Fatalf("counters = %s, want clock_backward_total 1", raw)
	}
}

// A batch carrying metrics and probe results is accepted by the receive path
// unchanged: this build stores none of it (TASK-008), but it must not reject
// what the contract allows (TASK-004 Scope 1).
func TestBatchWithMetricsAndProbesAccepted(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.Attempt = 1
	b.QueueWaitMS = 20
	b.TargetsVersion = "t-7"
	b.ProbeStatus = wire.ProbeStatusOK
	b.Metrics = []wire.MetricSample{{
		Target:     wire.MetricTarget{Kind: wire.MetricTargetNode},
		Name:       wire.MetricCPUUsageRatio,
		Value:      0.5,
		ObservedAt: base,
	}}
	b.Probes = []wire.ProbeResult{{
		TargetID:   "online-boutique/frontend:80",
		Kind:       wire.ProbeKindConnect,
		ObservedAt: base,
		ConnectMS:  1.5,
		Outcome:    wire.ProbeOutcomeOK,
	}}
	f.expect(b, http.StatusOK, "result", string(wire.ResultApplied))
}

// A bad sample inside an otherwise valid batch is a 400 with the sample's own
// reason (AC2 through the receive path).
func TestBadSampleRejectedWithItsReason(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.Metrics = []wire.MetricSample{{
		Target:     wire.MetricTarget{Kind: wire.MetricTargetNode},
		Name:       "cpu_usage",
		Value:      0.5,
		ObservedAt: base,
	}}
	f.expect(b, http.StatusBadRequest, "error", wire.ReasonInvalidMetricName)
	if n := f.c.Snapshot().Counters.RejectedTotal; n != 1 {
		t.Fatalf("RejectedTotal = %d, want 1", n)
	}
}

// TASK-012 Scope 3: OnBatch sees every batch that was answered 200, whatever
// the result, because the detection engine counts a duplicate and a late batch
// as a heartbeat (ADR-005 D1). Rejected requests never reach it.
func TestOnBatchSeesEveryAcceptedResult(t *testing.T) {
	var mu sync.Mutex
	var got []BatchEvent
	f := newFixture(t, Options{OnBatch: func(e BatchEvent) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, e)
	}})

	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultDuplicate))
	f.expect(batch("master-1", 1, 3, base, base), http.StatusOK, "result", string(wire.ResultStaleSeq))
	late := batch("master-1", 1, 6, base, base)
	late.QueueWaitMS = 5000
	f.expect(late, http.StatusOK, "result", string(wire.ResultApplied))

	newer := base.Add(time.Second)
	f.clk.advance(2 * time.Second)
	f.expect(batch("master-1", 2, 1, newer, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
	f.expect(batch("master-1", 1, 7, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultStaleBoot))

	// A refused request is not an accepted batch.
	f.expect(batch("master-1", 2, 2, newer, f.clk.Now().Add(time.Hour)), http.StatusBadRequest, "error", wire.ReasonAgentTimeInFuture)
	f.postNoAuth(batch("master-1", 2, 3, newer, f.clk.Now()))

	mu.Lock()
	defer mu.Unlock()
	want := []struct {
		result  wire.Result
		seq     uint64
		current bool
	}{
		{wire.ResultApplied, 5, true},
		{wire.ResultDuplicate, 5, false},
		{wire.ResultStaleSeq, 3, false},
		{wire.ResultApplied, 6, false}, // applied, but a late burst: history only
		{wire.ResultApplied, 1, true},
		{wire.ResultStaleBoot, 7, false},
	}
	if len(got) != len(want) {
		t.Fatalf("OnBatch called %d times, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		e := got[i]
		if e.Result != w.result || e.Batch.Seq != w.seq || e.Current != w.current {
			t.Errorf("event %d = {%s seq=%d current=%v}, want {%s seq=%d current=%v}",
				i, e.Result, e.Batch.Seq, e.Current, w.result, w.seq, w.current)
		}
		if e.RecvTime.IsZero() {
			t.Errorf("event %d has no RecvTime", i)
		}
	}
}

// The hook runs outside the agent-table lock, so a hook that reads the
// collector back does not deadlock.
func TestOnBatchRunsOutsideTheLock(t *testing.T) {
	var c *Collector
	done := make(chan struct{}, 1)
	f := newFixture(t, Options{OnBatch: func(BatchEvent) {
		_ = c.Snapshot()
		_ = c.Heartbeats()
		select {
		case done <- struct{}{}:
		default:
		}
	}})
	c = f.c
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("OnBatch was not called, or deadlocked on the collector lock")
	}
}
