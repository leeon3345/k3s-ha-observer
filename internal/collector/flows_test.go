package collector

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// flowFixture is a Flows on the fake clock with a fake verifier, plus the main
// Agent's Collector on the same clock and the same verifier, so a test can send
// the collector's token to one path and the Agent's to the other (AC4).
type flowFixture struct {
	t    *testing.T
	f    *Flows
	col  *Collector
	clk  *clock
	auth *fakeAuth

	mu      sync.Mutex
	applied []FlowEvent
	srv     *httptest.Server
	agents  *httptest.Server
}

func newFlowFixture(t *testing.T, mut func(*FlowOptions)) *flowFixture {
	t.Helper()
	clk := newClock(base)
	fake := &fakeAuth{identity: auth.Identity{ServiceAccount: CollectorServiceAccount}}
	ff := &flowFixture{t: t, clk: clk, auth: fake}
	o := FlowOptions{
		MaxClockSkew:      30 * time.Second,
		MaxCollectors:     16,
		BootTakeoverAfter: 15 * time.Second,
		StaleAfter:        30 * time.Second,
		Now:               clk.Now,
		Auth:              fake,
		OnFlows: func(e FlowEvent) {
			ff.mu.Lock()
			defer ff.mu.Unlock()
			ff.applied = append(ff.applied, e)
		},
	}
	if mut != nil {
		mut(&o)
	}
	ff.f = NewFlows(o)
	ff.col = New(Options{
		MaxBodyBytes: 65536, MaxClockSkew: 30 * time.Second, MaxAgents: 16,
		BootTakeoverAfter: 15 * time.Second, AgentExpiry: 60 * time.Second,
		Now: clk.Now, Auth: fake,
	})
	ff.srv = httptest.NewServer(ff.f.Handler())
	ff.agents = httptest.NewServer(ff.col.Handler())
	t.Cleanup(ff.srv.Close)
	t.Cleanup(ff.agents.Close)
	return ff
}

func (ff *flowFixture) events() []FlowEvent {
	ff.mu.Lock()
	defer ff.mu.Unlock()
	return append([]FlowEvent(nil), ff.applied...)
}

func aFlow(id uint32) wire.Flow {
	return wire.Flow{
		ID:      id,
		OrigSrc: netip.MustParseAddr("10.42.1.26"), OrigSport: uint16(40000 + id), OrigDst: netip.MustParseAddr("10.43.74.79"), OrigDport: 7000,
		ReplySrc: netip.MustParseAddr("10.42.0.26"), ReplySport: 7000, ReplyDst: netip.MustParseAddr("10.42.1.26"), ReplyDport: uint16(40000 + id),
		State: 3, Status: wire.FlowSeenReply | wire.FlowDstNAT, TimeoutS: 86000,
	}
}

func flowBatch(node string, boot int, seq uint64, bootStarted, at time.Time, flows ...wire.Flow) wire.FlowBatch {
	return wire.FlowBatch{
		SchemaVersion: wire.SchemaVersion, AgentID: node, BootID: bootID(boot), Seq: seq,
		BootStartedAt: bootStarted, AgentTime: at, AgentVersion: "sha-test",
		Flows: flows,
	}
}

func (ff *flowFixture) postFlows(b wire.FlowBatch) (int, map[string]string) {
	ff.t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		ff.t.Fatal(err)
	}
	return ff.postRaw(ff.srv.URL, "application/json", string(raw))
}

func (ff *flowFixture) postRaw(url, contentType, body string) (int, map[string]string) {
	ff.t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		ff.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		ff.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]string{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (ff *flowFixture) expectFlows(b wire.FlowBatch, status int, key, value string) {
	ff.t.Helper()
	got, body := ff.postFlows(b)
	if got != status || (key != "" && body[key] != value) {
		ff.t.Fatalf("status = %d body = %v, want %d with %s=%q", got, body, status, key, value)
	}
}

func (ff *flowFixture) postAgentBatch(b wire.Batch) int {
	ff.t.Helper()
	raw, _ := json.Marshal(b)
	req, _ := http.NewRequest(http.MethodPost, ff.agents.URL, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		ff.t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestFlowsAppliedAndDeliveredToTheHook(t *testing.T) {
	ff := newFlowFixture(t, nil)
	b := flowBatch("master-2", 1, 1, base, base, aFlow(1), aFlow(2))
	ff.expectFlows(b, http.StatusOK, "result", "applied")
	ev := ff.events()
	if len(ev) != 1 || ev[0].Batch.AgentID != "master-2" || len(ev[0].Batch.Flows) != 2 || !ev[0].RecvTime.Equal(base) {
		t.Fatalf("events = %+v", ev)
	}
	rows := ff.f.Collectors()
	if len(rows) != 1 || rows[0].Node != "master-2" || rows[0].LastSeq != 1 || rows[0].LastFlows != 2 || rows[0].Stopped {
		t.Fatalf("collectors = %+v", rows)
	}
	if c := ff.f.Counters(); c.AppliedTotal != 1 || c.FlowsTotal != 2 || c.ReceivedTotal != 1 {
		t.Fatalf("counters = %+v", c)
	}
}

// AC4 (a): the collector's token on /v1/batches is refused 403, and the main
// Agent's token on /v1/flows is refused 403.
func TestEachPathTakesOnlyItsOwnAccount(t *testing.T) {
	ff := newFlowFixture(t, nil)

	// The collector's account, on the Agent batch path.
	ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: "master-2"}, nil)
	ab := batch("master-2", 1, 1, base, base)
	if got := ff.postAgentBatch(ab); got != http.StatusForbidden {
		t.Fatalf("collector token on /v1/batches = %d, want 403", got)
	}
	// The Agent's account, on the flow path.
	ff.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-2"}, nil)
	ff.expectFlows(flowBatch("master-2", 1, 1, base, base, aFlow(1)), http.StatusForbidden, "error", ErrAccountMismatch)

	// And each account passes on its own path.
	if got := ff.postAgentBatch(ab); got != http.StatusOK {
		t.Fatalf("agent token on /v1/batches = %d, want 200", got)
	}
	ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: "master-2"}, nil)
	ff.expectFlows(flowBatch("master-2", 1, 1, base, base, aFlow(1)), http.StatusOK, "result", "applied")

	if len(ff.events()) != 1 {
		t.Fatalf("hook events = %d, want only the one applied batch", len(ff.events()))
	}
	if c := ff.f.Counters(); c.ForbiddenTotal != 1 {
		t.Errorf("flow forbidden total = %d, want 1", c.ForbiddenTotal)
	}
}

// AC4 (b): the collector's state and the Agent's heartbeat do not mix, with the
// same node name.
func TestCollectorStateAndAgentHeartbeatDoNotMix(t *testing.T) {
	ff := newFlowFixture(t, nil)
	node := "master-2"

	// Only flow batches: the Agent's heartbeat table stays empty, so the
	// engine would still see this node as silent.
	ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: node}, nil)
	ff.expectFlows(flowBatch(node, 7, 1, base, base, aFlow(1)), http.StatusOK, "result", "applied")
	if hb := ff.col.Heartbeats(); len(hb) != 0 {
		t.Fatalf("a flow batch made a heartbeat: %+v", hb)
	}

	// Only an Agent batch: the collector table is untouched.
	ff.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: node}, nil)
	if got := ff.postAgentBatch(batch(node, 3, 10, base, base)); got != http.StatusOK {
		t.Fatalf("agent batch = %d", got)
	}
	hb := ff.col.Heartbeats()
	if len(hb) != 1 || hb[0].BootID != bootID(3) || hb[0].LastSeq != 10 {
		t.Fatalf("heartbeats = %+v", hb)
	}
	rows := ff.f.Collectors()
	if len(rows) != 1 || rows[0].BootID != bootID(7) || rows[0].LastSeq != 1 {
		t.Fatalf("collectors = %+v", rows)
	}

	// A new boot of the Agent replaces the Agent's entry and not the
	// collector's, and the other way round.
	ff.clk.advance(time.Second)
	later := base.Add(time.Second)
	if got := ff.postAgentBatch(batch(node, 4, 1, later, later)); got != http.StatusOK {
		t.Fatalf("agent new boot = %d", got)
	}
	if rows := ff.f.Collectors(); rows[0].BootID != bootID(7) {
		t.Fatalf("an Agent boot moved the collector: %+v", rows)
	}
	ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: node}, nil)
	ff.expectFlows(flowBatch(node, 8, 1, later, later, aFlow(1)), http.StatusOK, "result", "applied")
	if hb := ff.col.Heartbeats(); hb[0].BootID != bootID(4) {
		t.Fatalf("a collector boot moved the Agent: %+v", hb)
	}

	// The Agent's silence is not the collector's, and vice versa: only the
	// collector keeps reporting, and its row is not stopped.
	ff.clk.advance(20 * time.Second)
	if rows := ff.f.Collectors(); rows[0].Stopped {
		t.Fatal("collector stopped after 20s")
	}
}

func TestFlowsOrderingDuplicateAndStale(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.expectFlows(flowBatch("master-1", 1, 5, base, base, aFlow(1)), 200, "result", "applied")
	ff.expectFlows(flowBatch("master-1", 1, 6, base, base, aFlow(1)), 200, "result", "applied")
	ff.expectFlows(flowBatch("master-1", 1, 6, base, base, aFlow(1)), 200, "result", "duplicate")
	ff.expectFlows(flowBatch("master-1", 1, 4, base, base, aFlow(1)), 200, "result", "stale_seq")
	// Only the two applied batches reached the hook.
	if n := len(ff.events()); n != 2 {
		t.Fatalf("hook events = %d, want 2", n)
	}
	c := ff.f.Counters()
	if c.AppliedTotal != 2 || c.DuplicateTotal != 1 || c.StaleSeqTotal != 1 {
		t.Fatalf("counters = %+v", c)
	}
	// A duplicate and a stale batch still move the row's receipt time: the
	// collector is alive.
	ff.clk.advance(10 * time.Second)
	ff.expectFlows(flowBatch("master-1", 1, 4, base, base, aFlow(1)), 200, "result", "stale_seq")
	if rows := ff.f.Collectors(); rows[0].AgeSeconds != 0 {
		t.Fatalf("age after a stale batch = %v, want 0", rows[0].AgeSeconds)
	}
}

func TestFlowsBootReplacement(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.expectFlows(flowBatch("master-1", 1, 9, base, base, aFlow(1)), 200, "result", "applied")

	// A later boot replaces the current one at once.
	t1 := base.Add(5 * time.Second)
	ff.clk.advance(5 * time.Second)
	ff.expectFlows(flowBatch("master-1", 2, 1, t1, t1, aFlow(1)), 200, "result", "applied")
	if rows := ff.f.Collectors(); rows[0].BootID != bootID(2) || rows[0].LastSeq != 1 {
		t.Fatalf("collectors = %+v", rows)
	}
	// A late batch of the old boot, while the new one is active, is stale.
	ff.expectFlows(flowBatch("master-1", 1, 10, base, t1, aFlow(1)), 200, "result", "stale_boot")
	// After the current boot has been quiet for BootTakeoverAfter an earlier
	// boot may take the slot.
	ff.clk.advance(20 * time.Second)
	t2 := t1.Add(20 * time.Second)
	ff.expectFlows(flowBatch("master-1", 1, 11, base, t2, aFlow(1)), 200, "result", "applied")
	if c := ff.f.Counters(); c.TakeoverTotal != 1 || c.StaleBootTotal != 1 {
		t.Fatalf("counters = %+v", c)
	}
}

// Q3: a collector is stopped after StaleAfter without a batch, and shown as
// running again by the next one.
func TestCollectorStoppedAfterThirtySeconds(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.expectFlows(flowBatch("master-3", 1, 1, base, base, aFlow(1)), 200, "result", "applied")
	ff.clk.advance(30 * time.Second)
	if rows := ff.f.Collectors(); rows[0].Stopped {
		t.Fatal("stopped at exactly 30s; the rule is longer than StaleAfter")
	}
	ff.clk.advance(time.Second)
	if rows := ff.f.Collectors(); !rows[0].Stopped {
		t.Fatalf("not stopped after 31s: %+v", rows[0])
	}
	at := base.Add(31 * time.Second)
	ff.expectFlows(flowBatch("master-3", 1, 2, base, at, aFlow(1)), 200, "result", "applied")
	if rows := ff.f.Collectors(); rows[0].Stopped {
		t.Fatal("still stopped after a new batch")
	}
}

func TestCollectorTableFullAndEviction(t *testing.T) {
	ff := newFlowFixture(t, func(o *FlowOptions) { o.MaxCollectors = 2; o.CollectorExpiry = 60 * time.Second })
	ff.expectFlows(flowBatch("master-1", 1, 1, base, base), 200, "result", "applied")
	ff.expectFlows(flowBatch("master-2", 1, 1, base, base), 200, "result", "applied")
	ff.expectFlows(flowBatch("master-3", 1, 1, base, base), http.StatusServiceUnavailable, "error", ErrCollectorTableFull)
	// A collector silent for longer than the expiry makes room.
	ff.clk.advance(61 * time.Second)
	at := base.Add(61 * time.Second)
	ff.expectFlows(flowBatch("master-3", 1, 1, at, at), 200, "result", "applied")
	if c := ff.f.Counters(); c.EvictedTotal != 1 || c.TableFullTotal != 1 {
		t.Fatalf("counters = %+v", c)
	}
}

func TestFlowsAuthentication(t *testing.T) {
	t.Run("no token", func(t *testing.T) {
		ff := newFlowFixture(t, nil)
		req, _ := http.NewRequest(http.MethodPost, ff.srv.URL, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", resp.StatusCode)
		}
		if ff.f.Counters().UnauthenticatedTotal != 1 {
			t.Fatal("the refusal was not counted")
		}
	})
	t.Run("verifier unavailable", func(t *testing.T) {
		ff := newFlowFixture(t, nil)
		ff.auth.set(auth.Identity{}, auth.ErrUnavailable)
		ff.expectFlows(flowBatch("master-1", 1, 1, base, base), http.StatusServiceUnavailable, "error", ErrAuthUnavailable)
	})
	t.Run("no verifier wired", func(t *testing.T) {
		ff := newFlowFixture(t, func(o *FlowOptions) { o.Auth = nil })
		ff.expectFlows(flowBatch("master-1", 1, 1, base, base), http.StatusServiceUnavailable, "error", ErrAuthUnconfigured)
	})
	t.Run("authentication off", func(t *testing.T) {
		ff := newFlowFixture(t, func(o *FlowOptions) { o.Auth = nil; o.AuthDisabled = true })
		ff.expectFlows(flowBatch("master-1", 1, 1, base, base), 200, "result", "applied")
	})
	t.Run("node mismatch", func(t *testing.T) {
		ff := newFlowFixture(t, nil)
		ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: "master-1"}, nil)
		ff.expectFlows(flowBatch("master-2", 1, 1, base, base), http.StatusForbidden, "error", ErrNodeMismatch)
		if len(ff.f.Collectors()) != 0 {
			t.Fatal("a refused batch created a collector row")
		}
	})
	t.Run("node matches", func(t *testing.T) {
		ff := newFlowFixture(t, nil)
		ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: "master-2"}, nil)
		ff.expectFlows(flowBatch("master-2", 1, 1, base, base), 200, "result", "applied")
	})
	t.Run("no node name in the answer", func(t *testing.T) {
		ff := newFlowFixture(t, nil)
		ff.expectFlows(flowBatch("master-2", 1, 1, base, base), 200, "result", "applied")
		if ff.f.Counters().NodeCheckSkippedTotal != 1 {
			t.Fatal("the skipped node check was not counted")
		}
	})
}

// A refusal is attributed to the node's row when it has one and never creates
// one.
func TestAuthFailureIsAttributedToAnExistingRow(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.auth.set(auth.Identity{ServiceAccount: CollectorServiceAccount, NodeName: "master-2"}, nil)
	ff.expectFlows(flowBatch("master-2", 1, 1, base, base), 200, "result", "applied")
	ff.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-2"}, nil)
	ff.expectFlows(flowBatch("master-2", 1, 2, base, base), http.StatusForbidden, "error", ErrAccountMismatch)
	if rows := ff.f.Collectors(); rows[0].AuthFailures != 1 {
		t.Fatalf("collectors = %+v", rows)
	}
}

func TestFlowsInputErrors(t *testing.T) {
	ff := newFlowFixture(t, nil)

	if got, body := ff.postRaw(ff.srv.URL, "text/plain", "{}"); got != http.StatusUnsupportedMediaType || body["error"] != ErrUnsupportedMedia {
		t.Errorf("wrong content type: %d %v", got, body)
	}
	if got, body := ff.postRaw(ff.srv.URL, "application/json", "{not json"); got != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
		t.Errorf("malformed: %d %v", got, body)
	}
	if got, body := ff.postRaw(ff.srv.URL, "application/json", `{"schema_version":1}{"schema_version":1}`); got != http.StatusBadRequest || body["error"] != ErrMalformedJSON {
		t.Errorf("two values: %d %v", got, body)
	}
	// A validation failure is a 400 with the wire reason, and is not stored.
	bad := flowBatch("master-1", 1, 1, base, base, aFlow(1))
	bad.Flows[0].ID = 0
	ff.expectFlows(bad, http.StatusBadRequest, "error", wire.ReasonInvalidFlowID)
	if len(ff.f.Collectors()) != 0 || len(ff.events()) != 0 {
		t.Fatal("a rejected batch left state or reached the hook")
	}
	c := ff.f.Counters()
	if c.UnsupportedMediaTotal != 1 || c.MalformedTotal != 2 || c.RejectedTotal != 1 {
		t.Fatalf("counters = %+v", c)
	}
}

// The flow path has its own, larger body limit: a table of a few hundred
// entries does not fit the Agent batch's 64 KiB (wire.MaxFlowBodyBytes).
func TestFlowBodyLimitIsItsOwn(t *testing.T) {
	var flows []wire.Flow
	for i := 1; i <= 700; i++ {
		flows = append(flows, aFlow(uint32(i)))
	}
	big := flowBatch("master-1", 1, 1, base, base, flows...)
	raw, _ := json.Marshal(big)
	if len(raw) < 65536 {
		t.Fatalf("test batch is only %d bytes; it must be over the Agent's 64 KiB limit", len(raw))
	}

	ff := newFlowFixture(t, nil) // default limit: wire.MaxFlowBodyBytes
	ff.expectFlows(big, 200, "result", "applied")

	small := newFlowFixture(t, func(o *FlowOptions) { o.MaxBodyBytes = 65536 })
	small.expectFlows(big, http.StatusRequestEntityTooLarge, "error", ErrRequestTooLarge)
	if small.f.Counters().TooLargeTotal != 1 {
		t.Fatal("the 413 was not counted")
	}
}

func TestFlowsShutdownAndMethod(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.f.SetShuttingDown(true)
	ff.expectFlows(flowBatch("master-1", 1, 1, base, base), http.StatusServiceUnavailable, "error", ErrShuttingDown)
	ff.f.SetShuttingDown(false)
	ff.expectFlows(flowBatch("master-1", 1, 1, base, base), 200, "result", "applied")

	resp, err := http.Get(ff.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != http.MethodPost {
		t.Fatalf("GET = %d Allow=%q", resp.StatusCode, resp.Header.Get("Allow"))
	}
}

func TestFlowsDiagExtraCarriesNoCredential(t *testing.T) {
	ff := newFlowFixture(t, nil)
	ff.expectFlows(flowBatch("master-1", 1, 1, base, base, aFlow(1)), 200, "result", "applied")
	raw, err := json.Marshal(ff.f.DiagExtra())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"collectors"`, `"counters"`, `"stale_after_s":30`, `"master-1"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("diag lacks %s: %s", want, raw)
		}
	}
	if strings.Contains(string(raw), testToken) {
		t.Fatal("the diag output holds the token")
	}
}

// The hook is called outside the lock: a hook that reads the table does not
// deadlock.
func TestFlowsHookMayReadTheTable(t *testing.T) {
	var ff *flowFixture
	ff = newFlowFixture(t, func(o *FlowOptions) {
		o.OnFlows = func(FlowEvent) { _ = ff.f.Collectors(); _ = ff.f.Counters() }
	})
	done := make(chan struct{})
	go func() {
		ff.expectFlows(flowBatch("master-1", 1, 1, base, base, aFlow(1)), 200, "result", "applied")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: the hook was called under the lock")
	}
}
