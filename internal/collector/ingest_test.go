package collector

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// testToken is the bearer token every request in these tests carries. It is
// not a credential: the verifier under test is either the fake below or a
// fake API server that answers for whatever token it is given.
const testToken = "test.agent.token"

// fakeAuth stands in for internal/auth where the test is about the receive
// path rather than about TokenReview. The end-to-end rows of AC3 use the real
// Verifier against a fake API server (TestTokenReviewEndToEnd).
type fakeAuth struct {
	mu       sync.Mutex
	identity auth.Identity
	err      error
	calls    int
}

func (f *fakeAuth) Verify(_ context.Context, authorization string) (auth.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return auth.Identity{}, f.err
	}
	if authorization == "" {
		return auth.Identity{}, auth.ErrNoToken
	}
	return f.identity, nil
}

func (f *fakeAuth) Snapshot() auth.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return auth.Snapshot{
		Audience: auth.DefaultAudience,
		Counters: auth.Counters{VerifiedTotal: uint64(f.calls)},
	}
}

func (f *fakeAuth) set(id auth.Identity, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identity, f.err = id, err
}

// sample builds one node CPU sample.
func sample(at time.Time, value float64) wire.MetricSample {
	return wire.MetricSample{
		Target:     wire.MetricTarget{Kind: wire.MetricTargetNode},
		Name:       wire.MetricCPUUsageRatio,
		Value:      value,
		ObservedAt: at,
	}
}

func nodeSeries(agentID string) store.SeriesKey {
	return store.SeriesKey{
		AgentID: agentID,
		Target:  wire.MetricTarget{Kind: wire.MetricTargetNode},
		Name:    wire.MetricCPUUsageRatio,
	}
}

func healthProbe(targetID string, at time.Time, ms float64) wire.ProbeResult {
	return wire.ProbeResult{
		TargetID:   targetID,
		Kind:       wire.ProbeKindHealth,
		ObservedAt: at,
		ResponseMS: ms,
		Outcome:    wire.ProbeOutcomeOK,
	}
}

// postNoAuth sends a batch without the Authorization header.
func (f *fixture) postNoAuth(b wire.Batch) (int, map[string]string) {
	f.t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		f.t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(string(body)))
	if err != nil {
		f.t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	var decoded map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	return resp.StatusCode, decoded
}

// postRawBody returns the undecoded 200 body, which is how the null/[]
// difference of AC8 is checked.
func (f *fixture) postRawBody(b wire.Batch) (int, string) {
	f.t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		f.t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(string(body)))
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
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("ReadAll() = %v", err)
	}
	return resp.StatusCode, string(raw)
}

// --- AC1: duplicates, order and late bursts ---

// The same key twice is accepted once. The resend is still proof the sender
// is alive, so the heartbeat moves and the state does not (ADR-005 D1).
func TestDuplicateBatchStoredOnce(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 3, base, base)
	b.Metrics = []wire.MetricSample{sample(base, 0.4)}

	f.expect(b, http.StatusOK, "result", string(wire.ResultApplied))

	f.clk.advance(5 * time.Second)
	b.AgentTime = f.clk.Now()
	f.expect(b, http.StatusOK, "result", string(wire.ResultDuplicate))

	st := f.c.Store()
	if got := st.Range(nodeSeries("master-1"), time.Time{}, time.Time{}); len(got) != 1 {
		t.Fatalf("the series holds %d samples, want 1", len(got))
	}
	s := f.c.Snapshot()
	if s.Counters.DuplicateTotal != 1 || s.Counters.AppliedTotal != 1 {
		t.Fatalf("counters = %+v", s.Counters)
	}
	// The duplicate counts as a heartbeat.
	hb := f.c.Heartbeats()
	if len(hb) != 1 || !hb[0].RecvTime.Equal(f.clk.Now()) {
		t.Fatalf("heartbeats = %+v, want recv_time %v", hb, f.clk.Now())
	}
	if hb[0].LastSeq != 3 {
		t.Fatalf("LastSeq = %d, want 3: a duplicate must not move the state", hb[0].LastSeq)
	}
}

// AC1: the same key sent many times at once is applied exactly once, and the
// sample it carries is stored once.
func TestConcurrentSameKeyAppliedOnce(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.Metrics = []wire.MetricSample{sample(base, 0.5)}

	const n = 32
	results := make(chan wire.Result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, resp := f.postResponse(b)
			if status != http.StatusOK {
				t.Errorf("status = %d, want 200", status)
				return
			}
			results <- resp.Result
		}()
	}
	wg.Wait()
	close(results)

	applied, duplicate := 0, 0
	for r := range results {
		switch r {
		case wire.ResultApplied:
			applied++
		case wire.ResultDuplicate:
			duplicate++
		default:
			t.Fatalf("result = %q, want applied or duplicate", r)
		}
	}
	if applied != 1 || duplicate != n-1 {
		t.Fatalf("applied = %d, duplicate = %d, want 1 and %d", applied, duplicate, n-1)
	}
	if got := f.c.Store().Range(nodeSeries("master-1"), time.Time{}, time.Time{}); len(got) != 1 {
		t.Fatalf("the series holds %d samples, want 1", len(got))
	}
}

// AC1: a mixed-up arrival order does not move the state backwards, and each
// batch is stored once.
func TestShuffledSeqAppliedOnce(t *testing.T) {
	f := newFixture(t, Options{})
	for _, seq := range []uint64{3, 1, 4, 2, 4, 5} {
		b := batch("master-1", 1, seq, base, f.clk.Now())
		b.Metrics = []wire.MetricSample{sample(base.Add(time.Duration(seq)*time.Second), float64(seq))}
		status, resp := f.postResponse(b)
		if status != http.StatusOK {
			t.Fatalf("seq %d: status = %d", seq, status)
		}
		switch seq {
		case 3, 4, 5:
			if seq == 4 && resp.Result == wire.ResultDuplicate {
				continue // the second seq 4
			}
			if resp.Result != wire.ResultApplied {
				t.Fatalf("seq %d: result = %q, want applied", seq, resp.Result)
			}
		default:
			if resp.Result != wire.ResultStaleSeq {
				t.Fatalf("seq %d: result = %q, want stale_seq", seq, resp.Result)
			}
		}
	}
	if got := f.c.Snapshot().Agents[0].LastSeq; got != 5 {
		t.Fatalf("LastSeq = %d, want 5", got)
	}
	// Each batch carried one sample whose observed_at follows its seq, so the
	// series keeps the increasing run 3, 4, 5: the two samples that arrived
	// out of order are older than what the series already held, and the AC7
	// rule drops those. The repeat of seq 4 added nothing either.
	got := f.c.Store().Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 3 {
		t.Fatalf("the series holds %d samples, want 3", len(got))
	}
	for i, want := range []float64{3, 4, 5} {
		if got[i].Value != want {
			t.Fatalf("sample %d = %v, want %v", i, got[i].Value, want)
		}
	}
	if n := f.c.Snapshot().Store.Counters.OutOfOrderTotal; n != 2 {
		t.Fatalf("OutOfOrderTotal = %d, want 2", n)
	}
}

// AC1: a batch whose seq is below the last applied one is stored as history
// and is not allowed to describe the present (ADR-001 D3).
func TestStaleSeqIsHistoryOnly(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	stale := batch("master-1", 1, 2, base, f.clk.Now())
	stale.Metrics = []wire.MetricSample{sample(base.Add(time.Second), 0.1)}
	stale.Probes = []wire.ProbeResult{healthProbe("ns/svc:80", base.Add(time.Second), 7)}
	f.expect(stale, http.StatusOK, "result", string(wire.ResultStaleSeq))

	st := f.c.Store()
	got := st.Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 || got[0].Current {
		t.Fatalf("samples = %+v, want one history-only sample", got)
	}
	key := store.ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}
	if _, ok := st.LatestProbe(key); ok {
		t.Fatalf("a stale batch moved the current probe result")
	}
	if n := len(st.ProbeRange(key, time.Time{}, time.Time{})); n != 1 {
		t.Fatalf("probe history = %d results, want 1", n)
	}
}

// AC1: a late burst (queue_wait_ms at or above one Agent interval) is
// accepted and stored, and marked so the engine does not judge on it
// (ADR-006 D1). attempt is recorded and never judged on.
func TestLateBatchIsHistoryOnly(t *testing.T) {
	f := newFixture(t, Options{})

	late := batch("master-1", 1, 1, base, base)
	late.QueueWaitMS = 5000
	late.Attempt = 4
	late.Metrics = []wire.MetricSample{sample(base, 0.9)}
	late.Probes = []wire.ProbeResult{healthProbe("ns/svc:80", base, 12)}
	f.expect(late, http.StatusOK, "result", string(wire.ResultApplied))

	st := f.c.Store()
	got := st.Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 || got[0].Current {
		t.Fatalf("samples = %+v, want one history-only sample", got)
	}
	if _, ok := st.LatestProbe(store.ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}); ok {
		t.Fatalf("a late burst moved the current probe result")
	}

	s := f.c.Snapshot()
	if s.Counters.LateTotal != 1 || s.Counters.ResentTotal != 1 {
		t.Fatalf("counters = %+v, want one late and one resent batch", s.Counters)
	}
	if s.Agents[0].LastAttempt != 4 {
		t.Fatalf("LastAttempt = %d, want 4", s.Agents[0].LastAttempt)
	}

	// A batch one millisecond under the threshold is on time.
	onTime := batch("master-1", 1, 2, base, f.clk.Now())
	onTime.QueueWaitMS = 4999
	onTime.Metrics = []wire.MetricSample{sample(base.Add(time.Second), 0.8)}
	f.expect(onTime, http.StatusOK, "result", string(wire.ResultApplied))
	got = st.Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 2 || !got[1].Current {
		t.Fatalf("samples = %+v, want the second one current", got)
	}
}

// A stale boot is history too: a late batch from a previous process must not
// describe the present (ADR-001 D3).
func TestStaleBootIsHistoryOnly(t *testing.T) {
	f := newFixture(t, Options{})
	newerStart := base.Add(time.Second)
	f.expect(batch("master-1", 2, 3, newerStart, newerStart), http.StatusOK, "result", string(wire.ResultApplied))

	f.clk.advance(5 * time.Second)
	old := batch("master-1", 1, 100, base, f.clk.Now())
	old.Metrics = []wire.MetricSample{sample(base, 0.2)}
	f.expect(old, http.StatusOK, "result", string(wire.ResultStaleBoot))

	got := f.c.Store().Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 || got[0].Current {
		t.Fatalf("samples = %+v, want one history-only sample", got)
	}
}

// --- AC2: retention and the series cap ---

// AC2: samples older than the window are gone, on the injected clock.
func TestRetentionThroughReceivePath(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.Metrics = []wire.MetricSample{sample(base, 0.3)}
	b.Probes = []wire.ProbeResult{healthProbe("ns/svc:80", base, 9)}
	f.expect(b, http.StatusOK, "result", string(wire.ResultApplied))

	if s := f.c.Snapshot().Store; s.Samples != 1 || s.ProbeResults != 1 {
		t.Fatalf("store = %+v, want one sample and one result", s)
	}

	f.clk.advance(16 * time.Minute)
	s := f.c.Snapshot().Store
	if s.Samples != 0 || s.Series != 0 || s.ProbeResults != 0 || s.BatchKeys != 0 {
		t.Fatalf("store = %+v, want everything past the window dropped", s)
	}
}

// AC2: past the series cap the response carries the excluded count and
// reason (ADR-007 D2, D3-1).
func TestExcludedReachesTheResponse(t *testing.T) {
	f := newFixture(t, Options{Store: store.New(store.Options{MaxSeries: 1})})

	b := batch("master-1", 1, 1, base, base)
	b.Metrics = []wire.MetricSample{
		{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: wire.MetricCPUUsageRatio, Value: 1, ObservedAt: base},
		{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: wire.MetricMemTotalBytes, Value: 2, ObservedAt: base},
		{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: wire.MetricSwapUsedBytes, Value: 3, ObservedAt: base},
	}
	status, resp := f.postResponse(b)
	if status != http.StatusOK || resp.Result != wire.ResultApplied {
		t.Fatalf("status = %d, result = %q", status, resp.Result)
	}
	if resp.Excluded.Count != 2 || resp.Excluded.Reason != wire.ExcludedReasonSeriesLimit {
		t.Fatalf("excluded = %+v, want 2 series_limit", resp.Excluded)
	}
	if n := f.c.Snapshot().Store.Counters.ExcludedTotal; n != 2 {
		t.Fatalf("ExcludedTotal = %d, want 2", n)
	}
}

// AC7: one measurement carried by two batches with different seq is stored
// once. The batch-key check cannot see this, because the two batches differ.
func TestSameSampleOnTwoBatchesStoredOnce(t *testing.T) {
	f := newFixture(t, Options{})
	const at = 0

	first := batch("master-1", 1, 1, base, base)
	first.Metrics = []wire.MetricSample{sample(base.Add(at), 0.42)}
	status, resp := f.postResponse(first)
	if status != http.StatusOK || resp.Result != wire.ResultApplied {
		t.Fatalf("status = %d, result = %q", status, resp.Result)
	}

	f.clk.advance(5 * time.Second)
	second := batch("master-1", 1, 2, base, f.clk.Now())
	second.Metrics = []wire.MetricSample{sample(base.Add(at), 0.42)}
	status, resp = f.postResponse(second)
	if status != http.StatusOK || resp.Result != wire.ResultApplied {
		t.Fatalf("status = %d, result = %q", status, resp.Result)
	}
	// A repeat is not an exclusion: the Agent is not told about it.
	if resp.Excluded != (wire.Excluded{}) {
		t.Fatalf("excluded = %+v, want none", resp.Excluded)
	}

	got := f.c.Store().Range(nodeSeries("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 {
		t.Fatalf("the series holds %d samples, want 1", len(got))
	}
	if n := f.c.Snapshot().Store.Counters.OutOfOrderTotal; n != 1 {
		t.Fatalf("OutOfOrderTotal = %d, want 1", n)
	}
}

// --- AC8: the target list ---

// AC8: the list travels only when the version differs, an empty list is an
// empty array, and a matching version is null.
func TestTargetsOnlyWhenVersionDiffers(t *testing.T) {
	var version string
	var list []wire.Target
	f := newFixture(t, Options{Targets: func() (string, []wire.Target) { return version, list }})

	// The Hub holds a list and the Agent has none: the list travels.
	version = "v1-abc"
	list = []wire.Target{{ID: "online-boutique/frontend:80", Service: "frontend", ClusterIP: "10.43.0.9", Port: 80, Method: wire.ProbeMethodHTTP}}
	b := batch("master-1", 1, 1, base, base)
	status, resp := f.postResponse(b)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if resp.TargetsVersion != "v1-abc" || len(resp.Targets) != 1 {
		t.Fatalf("response = %+v, want the list", resp)
	}

	// The Agent reports the version it now holds: nothing travels, and the
	// member is null rather than an empty array.
	f.clk.advance(5 * time.Second)
	b = batch("master-1", 1, 2, base, f.clk.Now())
	b.TargetsVersion = "v1-abc"
	status, raw := f.postRawBody(b)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(raw, `"targets":null`) {
		t.Fatalf("body = %s, want \"targets\":null", raw)
	}

	// The Hub's list becomes empty. The version differs, so the member is an
	// empty array: TASK-002's Agent reads that as "there are no targets",
	// while null would leave it probing the list it holds.
	version = "v1-empty"
	list = nil
	f.clk.advance(5 * time.Second)
	b = batch("master-1", 1, 3, base, f.clk.Now())
	b.TargetsVersion = "v1-abc"
	status, raw = f.postRawBody(b)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(raw, `"targets":[]`) {
		t.Fatalf("body = %s, want \"targets\":[]", raw)
	}
	if !strings.Contains(raw, `"targets_version":"v1-empty"`) {
		t.Fatalf("body = %s, want the new version", raw)
	}
}

// Without a target list function nothing ever travels, which is what the
// build before TASK-012 does.
func TestNoTargetsFunction(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.TargetsVersion = "v1-held"
	status, raw := f.postRawBody(b)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(raw, `"targets":null`) || !strings.Contains(raw, `"targets_version":""`) {
		t.Fatalf("body = %s, want an empty version and null targets", raw)
	}
}

// --- AC3: the token checks on the receive path ---

// A request with no token never reaches the decoder.
func TestMissingTokenIsUnauthorized(t *testing.T) {
	f := newFixture(t, Options{})
	status, body := f.postNoAuth(batch("master-1", 1, 1, base, base))
	if status != http.StatusUnauthorized || body["error"] != ErrUnauthenticated {
		t.Fatalf("status = %d, body = %v, want 401 %s", status, body, ErrUnauthenticated)
	}
	if n := len(f.c.Snapshot().Agents); n != 0 {
		t.Fatalf("the table holds %d entries, want 0", n)
	}
	s := f.c.Snapshot()
	if s.Counters.UnauthenticatedTotal != 1 || s.Counters.ReceivedTotal != 1 {
		t.Fatalf("counters = %+v", s.Counters)
	}
}

// A token the verifier refuses is 401; one for another account is 403; one
// bound to another node is 403; one that cannot be verified is 503.
func TestTokenRefusals(t *testing.T) {
	tests := map[string]struct {
		identity   auth.Identity
		verifyErr  error
		wantStatus int
		wantCode   string
	}{
		"invalid token": {
			verifyErr:  auth.ErrInvalidToken,
			wantStatus: http.StatusUnauthorized,
			wantCode:   ErrUnauthenticated,
		},
		"other account": {
			identity:   auth.Identity{ServiceAccount: "system:serviceaccount:default:someone", NodeName: "master-1"},
			wantStatus: http.StatusForbidden,
			wantCode:   ErrAccountMismatch,
		},
		"other node": {
			identity:   auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-2"},
			wantStatus: http.StatusForbidden,
			wantCode:   ErrNodeMismatch,
		},
		"unverifiable": {
			verifyErr:  auth.ErrUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   ErrAuthUnavailable,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, Options{})
			f.auth.set(tc.identity, tc.verifyErr)
			f.expect(batch("master-1", 1, 1, base, base), tc.wantStatus, "error", tc.wantCode)
			if n := len(f.c.Snapshot().Agents); n != 0 {
				t.Fatalf("a refused batch created %d table entries", n)
			}
			if f.c.Snapshot().Store.BatchKeys != 0 {
				t.Fatalf("a refused batch claimed a duplicate key")
			}
		})
	}
}

// A verified token whose answer carried no node name skips the check and is
// counted instead (ADR-008 D5 check 3, V3).
func TestNodeCheckSkippedWhenAnswerHasNoNodeName(t *testing.T) {
	f := newFixture(t, Options{})
	f.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount}, nil)
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	if n := f.c.Snapshot().Counters.NodeCheckSkippedTotal; n != 1 {
		t.Fatalf("NodeCheckSkippedTotal = %d, want 1", n)
	}
}

// The matching node name passes the check.
func TestMatchingNodeNameAccepted(t *testing.T) {
	f := newFixture(t, Options{})
	f.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-1"}, nil)
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	if n := f.c.Snapshot().Counters.NodeCheckSkippedTotal; n != 0 {
		t.Fatalf("NodeCheckSkippedTotal = %d, want 0", n)
	}
}

// A refusal that carries a verified node name is attributed to that node's
// row, and the global counter moves either way. No row is created from a
// refusal (ADR-005 D1 DR-5).
func TestAuthFailuresAreAttributedToVerifiedNode(t *testing.T) {
	f := newFixture(t, Options{})
	f.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-1"}, nil)
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	// The same node's token now claims to be another agent.
	f.expect(batch("master-2", 1, 1, base, f.clk.Now()), http.StatusForbidden, "error", ErrNodeMismatch)

	s := f.c.Snapshot()
	if len(s.Agents) != 1 || s.Agents[0].AgentID != "master-1" {
		t.Fatalf("agents = %+v, want only master-1", s.Agents)
	}
	if s.Agents[0].AuthFailures != 1 {
		t.Fatalf("AuthFailures = %d, want 1", s.Agents[0].AuthFailures)
	}
	if s.Counters.ForbiddenTotal != 1 {
		t.Fatalf("ForbiddenTotal = %d, want 1", s.Counters.ForbiddenTotal)
	}
	hb := f.c.Heartbeats()
	if len(hb) != 1 || hb[0].AuthFailures != 1 {
		t.Fatalf("heartbeats = %+v", hb)
	}

	// A failure naming a node with no row only moves the global counter.
	f.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-3"}, nil)
	f.expect(batch("master-2", 1, 2, base, f.clk.Now()), http.StatusForbidden, "error", ErrNodeMismatch)
	if n := len(f.c.Snapshot().Agents); n != 1 {
		t.Fatalf("a refusal created a table entry: %+v", f.c.Snapshot().Agents)
	}
	if n := f.c.Snapshot().Counters.ForbiddenTotal; n != 2 {
		t.Fatalf("ForbiddenTotal = %d, want 2", n)
	}
}

// The failures seen for a node survive a boot change: they belong to the
// node, not to the process.
func TestAuthFailuresSurviveBootChange(t *testing.T) {
	f := newFixture(t, Options{})
	f.auth.set(auth.Identity{ServiceAccount: AgentServiceAccount, NodeName: "master-1"}, nil)
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.expect(batch("master-2", 1, 1, base, f.clk.Now()), http.StatusForbidden, "error", ErrNodeMismatch)

	f.clk.advance(5 * time.Second)
	f.expect(batch("master-1", 2, 1, base.Add(time.Second), f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	s := f.c.Snapshot()
	if s.Agents[0].BootID != bootID(2) {
		t.Fatalf("the boot did not change: %+v", s.Agents[0])
	}
	if s.Agents[0].AuthFailures != 1 {
		t.Fatalf("AuthFailures = %d, want 1 after the boot change", s.Agents[0].AuthFailures)
	}
}

// With the token check on and no verifier wired in, nothing is accepted:
// ADR-008 D5 does not allow taking a batch unverified.
func TestNoVerifierRefusesEverything(t *testing.T) {
	c := New(Options{MaxBodyBytes: 65536, MaxAgents: 4, BootTakeoverAfter: time.Second, AgentExpiry: time.Minute, Now: func() time.Time { return base }})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	body, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("Do() = %v", err)
	}
	defer resp.Body.Close()
	var decoded map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	if resp.StatusCode != http.StatusServiceUnavailable || decoded["error"] != ErrAuthUnconfigured {
		t.Fatalf("status = %d, body = %v, want 503 %s", resp.StatusCode, decoded, ErrAuthUnconfigured)
	}
}

// The development switch turns the check off and says so on /diag.
func TestAuthDisabledIsReported(t *testing.T) {
	f := newFixture(t, Options{AuthDisabled: true})
	status, body := f.postNoAuth(batch("master-1", 1, 1, base, base))
	if status != http.StatusOK || body["result"] != string(wire.ResultApplied) {
		t.Fatalf("status = %d, body = %v, want 200 applied", status, body)
	}
	view := f.c.Snapshot().Auth
	if view.Enabled {
		t.Fatalf("auth view = %+v, want enabled false", view)
	}
	if view.Verifier != nil {
		t.Fatalf("auth view = %+v, want no verifier state", view)
	}
	raw, err := json.Marshal(f.c.DiagExtra())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if !strings.Contains(string(raw), `"enabled":false`) {
		t.Fatalf("/diag = %s, want enabled false", raw)
	}
}

// A saturated duplicate-key set answers 503 rather than taking a batch whose
// key cannot be held (ADR-007 D2).
func TestStoreFullRefuses(t *testing.T) {
	f := newFixture(t, Options{Store: store.New(store.Options{MaxBatchKeys: 1})})
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrStoreFull)
	if n := f.c.Snapshot().Counters.StoreFullTotal; n != 1 {
		t.Fatalf("StoreFullTotal = %d, want 1", n)
	}
}

// A batch refused after its key was claimed releases the key, so the Agent's
// retry is judged afresh instead of being answered as a duplicate of a batch
// that was never stored.
func TestTableFullReleasesTheKey(t *testing.T) {
	f := newFixture(t, Options{MaxAgents: 1, AgentExpiry: 60 * time.Second})
	f.expect(batch("node-a", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	f.clk.advance(time.Second)
	refused := batch("node-b", 2, 1, base, f.clk.Now())
	refused.Metrics = []wire.MetricSample{sample(base, 0.5)}
	f.expect(refused, http.StatusServiceUnavailable, "error", ErrAgentTableFull)
	if got := f.c.Store().Range(nodeSeries("node-b"), time.Time{}, time.Time{}); got != nil {
		t.Fatalf("a refused batch stored %+v", got)
	}

	// node-a goes quiet, so node-b's retry of the very same batch fits.
	f.clk.advance(61 * time.Second)
	f.expect(refused, http.StatusOK, "result", string(wire.ResultApplied))
	if got := f.c.Store().Range(nodeSeries("node-b"), time.Time{}, time.Time{}); len(got) != 1 {
		t.Fatalf("the retry stored %d samples, want 1", len(got))
	}
}

// --- AC4: the verification-unavailable state ---

// AC4: only a failed TokenReview records the unavailable state. The 503s from
// shutdown and from a saturated table must not, or ADR-005 D1's guard would
// hold heartbeat verdicts for reasons that have nothing to do with
// authentication.
func TestUnavailableStateOnlyFromTokenReview(t *testing.T) {
	api := newReviewAPI(t)
	// The answers carry no node name here, so the table-full row below can
	// use a second agent_id without tripping the node check.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{auth.DefaultAudience},
			"user":          map[string]any{"username": AgentServiceAccount},
		}
	})
	clk := newClock(base)
	v := api.verifier(t, clk)
	f := newFixtureWith(t, clk, Options{Auth: v, MaxAgents: 1, AgentExpiry: 60 * time.Second})

	// A first success starts the restart grace clock (ADR-005 D1).
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))
	if at := f.c.Snapshot().Auth.Verifier.FirstSuccessAt; at == nil || !at.Equal(base) {
		t.Fatalf("FirstSuccessAt = %v, want %v", at, base)
	}
	if f.c.Snapshot().Auth.Verifier.LastUnavailableAt != nil {
		t.Fatalf("LastUnavailableAt is set after a success")
	}

	// Shutdown 503: not an authentication state.
	f.c.SetShuttingDown(true)
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrShuttingDown)
	if at := f.c.Snapshot().Auth.Verifier.LastUnavailableAt; at != nil {
		t.Fatalf("shutdown recorded an unavailable answer: %v", at)
	}
	f.c.SetShuttingDown(false)

	// Table-full 503: not an authentication state either.
	f.clk.advance(time.Second)
	f.expect(batch("node-b", 2, 1, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrAgentTableFull)
	if at := f.c.Snapshot().Auth.Verifier.LastUnavailableAt; at != nil {
		t.Fatalf("a full table recorded an unavailable answer: %v", at)
	}

	// The API server goes away and the cache runs out: now it is one.
	api.srv.Close()
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 3, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrAuthUnavailable)
	at := f.c.Snapshot().Auth.Verifier.LastUnavailableAt
	if at == nil || !at.Equal(f.clk.Now()) {
		t.Fatalf("LastUnavailableAt = %v, want %v", at, f.clk.Now())
	}
	if n := f.c.Snapshot().Counters.AuthUnavailableTotal; n != 1 {
		t.Fatalf("AuthUnavailableTotal = %d, want 1", n)
	}
}

// --- AC3 end to end: the receive path against a fake API server ---

// reviewAPI is a fake Kubernetes API server answering TokenReview calls over
// TLS, so the rows of AC3 run through the real internal/auth client.
type reviewAPI struct {
	srv  *httptest.Server
	host string
	port string
	ca   string

	mu     sync.Mutex
	answer func(token string, audiences []string) map[string]any
}

func newReviewAPI(t *testing.T) *reviewAPI {
	t.Helper()
	a := &reviewAPI{}
	a.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{auth.DefaultAudience},
			"user": map[string]any{
				"username": AgentServiceAccount,
				"extra":    map[string][]string{auth.NodeNameExtraKey: {"master-1"}},
			},
		}
	})
	a.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Spec struct {
				Token     string   `json:"token"`
				Audiences []string `json:"audiences"`
			} `json:"spec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		a.mu.Lock()
		answer := a.answer
		a.mu.Unlock()

		body, err := json.Marshal(map[string]any{
			"apiVersion": "authentication.k8s.io/v1",
			"kind":       "TokenReview",
			"status":     answer(in.Spec.Token, in.Spec.Audiences),
		})
		if err != nil {
			http.Error(w, "marshal", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	}))
	t.Cleanup(a.srv.Close)

	host, port, err := net.SplitHostPort(a.srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort() = %v", err)
	}
	a.host, a.port = host, port
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.srv.Certificate().Raw})
	a.ca = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(a.ca, certPEM, 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	return a
}

func (a *reviewAPI) setAnswer(f func(token string, audiences []string) map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answer = f
}

// verifier builds a real Verifier pointed at this fake API server.
func (a *reviewAPI) verifier(t *testing.T, clk *clock) *auth.Verifier {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "hub-token")
	if err := os.WriteFile(tokenPath, []byte("hub-token-value"), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	v, err := auth.New(auth.Options{
		Host:      a.host,
		Port:      a.port,
		CAPath:    a.ca,
		TokenPath: tokenPath,
		Now:       clk.Now,
	})
	if err != nil {
		t.Fatalf("auth.New() = %v", err)
	}
	return v
}

// newFixtureWith builds a fixture on a clock the caller already holds, which
// the verifier shares.
func newFixtureWith(t *testing.T, clk *clock, opts Options) *fixture {
	t.Helper()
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
	if opts.Store == nil {
		opts.Store = store.New(store.Options{Now: clk.Now})
	}
	c := New(opts)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &fixture{t: t, c: c, clk: clk, srv: srv}
}

// AC3: the six rows, run through the real TokenReview client.
func TestTokenReviewEndToEnd(t *testing.T) {
	api := newReviewAPI(t)
	clk := newClock(base)
	f := newFixtureWith(t, clk, Options{Auth: api.verifier(t, clk)})

	// Row 1: the right token is accepted.
	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	// Row 2: a token the API server validated for another audience.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{"https://kubernetes.default.svc"},
			"user":          map[string]any{"username": AgentServiceAccount},
		}
	})
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusUnauthorized, "error", ErrUnauthenticated)

	// Row 3: a valid token for another ServiceAccount.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{auth.DefaultAudience},
			"user":          map[string]any{"username": "system:serviceaccount:observer-net:collector"},
		}
	})
	f.expect(batch("master-1", 1, 3, base, f.clk.Now()), http.StatusForbidden, "error", ErrAccountMismatch)

	// Row 4: the Agent account, bound to another node.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{auth.DefaultAudience},
			"user": map[string]any{
				"username": AgentServiceAccount,
				"extra":    map[string][]string{auth.NodeNameExtraKey: {"master-3"}},
			},
		}
	})
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 4, base, f.clk.Now()), http.StatusForbidden, "error", ErrNodeMismatch)

	// Row 6 before row 5: a cached entry carries the request even with the
	// API server gone.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{
			"authenticated": true,
			"audiences":     []string{auth.DefaultAudience},
			"user": map[string]any{
				"username": AgentServiceAccount,
				"extra":    map[string][]string{auth.NodeNameExtraKey: {"master-1"}},
			},
		}
	})
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 5, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	api.srv.Close()
	f.clk.advance(time.Second)
	f.expect(batch("master-1", 1, 6, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))

	// Row 5: no answer and no cache entry left.
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 7, base, f.clk.Now()), http.StatusServiceUnavailable, "error", ErrAuthUnavailable)
}

// --- AC5: the token stays out of the logs and out of /diag ---

func TestTokenIsNotInLogsOrDiag(t *testing.T) {
	api := newReviewAPI(t)
	clk := newClock(base)
	logs := &syncBuffer{}
	v := api.verifier(t, clk)
	f := newFixtureWith(t, clk, Options{
		Auth:   v,
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})

	f.expect(batch("master-1", 1, 1, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	// A refusal takes the logging path too.
	api.setAnswer(func(string, []string) map[string]any {
		return map[string]any{"authenticated": false}
	})
	f.clk.advance(auth.DefaultCacheTTL + time.Second)
	f.expect(batch("master-1", 1, 2, base, f.clk.Now()), http.StatusUnauthorized, "error", ErrUnauthenticated)

	if strings.Contains(logs.String(), testToken) {
		t.Fatalf("the log holds the token: %s", logs.String())
	}
	raw, err := json.Marshal(f.c.DiagExtra())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if strings.Contains(string(raw), testToken) {
		t.Fatalf("/diag holds the token: %s", raw)
	}
	snap, err := json.Marshal(f.c.Snapshot())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if strings.Contains(string(snap), testToken) {
		t.Fatalf("the snapshot holds the token: %s", snap)
	}
}

// syncBuffer is a log sink that may be written from a request goroutine and
// read from the test goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// --- the diagnostic document (Task Scope 4) ---

// /diag carries the store's size and the authentication counters next to the
// receive counters.
func TestDiagExtraShape(t *testing.T) {
	f := newFixture(t, Options{})
	b := batch("master-1", 1, 1, base, base)
	b.Metrics = []wire.MetricSample{sample(base, 0.5)}
	b.Probes = []wire.ProbeResult{healthProbe("ns/svc:80", base, 3)}
	f.expect(b, http.StatusOK, "result", string(wire.ResultApplied))

	raw, err := json.Marshal(f.c.DiagExtra())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	for _, key := range []string{"agents", "counters", "store", "auth", "heartbeats"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("/diag has no %q member: %s", key, raw)
		}
	}

	var st struct {
		Series         int   `json:"series"`
		Samples        int   `json:"samples"`
		ProbeResults   int   `json:"probe_results"`
		BatchKeys      int   `json:"batch_keys"`
		EstimatedBytes int64 `json:"estimated_bytes"`
		MaxBytes       int64 `json:"max_bytes"`
		MaxSeries      int   `json:"max_series"`
		Counters       struct {
			ExcludedTotal uint64 `json:"excluded_total"`
		} `json:"counters"`
	}
	if err := json.Unmarshal(doc["store"], &st); err != nil {
		t.Fatalf("Unmarshal(store) = %v", err)
	}
	if st.Series != 1 || st.Samples != 1 || st.ProbeResults != 1 || st.BatchKeys != 1 {
		t.Errorf("store = %+v", st)
	}
	if st.EstimatedBytes <= 0 || st.MaxBytes != store.DefaultMaxBytes || st.MaxSeries != store.DefaultMaxSeries {
		t.Errorf("store limits = %+v", st)
	}

	var view struct {
		Enabled        bool   `json:"enabled"`
		ServiceAccount string `json:"service_account"`
		Verifier       *struct {
			Audience string `json:"audience"`
			Counters struct {
				VerifiedTotal uint64 `json:"verified_total"`
			} `json:"counters"`
		} `json:"verifier"`
	}
	if err := json.Unmarshal(doc["auth"], &view); err != nil {
		t.Fatalf("Unmarshal(auth) = %v", err)
	}
	if !view.Enabled || view.ServiceAccount != AgentServiceAccount {
		t.Errorf("auth view = %+v", view)
	}
	if view.Verifier == nil || view.Verifier.Audience != auth.DefaultAudience {
		t.Errorf("verifier state = %+v", view.Verifier)
	}
	if view.Verifier.Counters.VerifiedTotal != 1 {
		t.Errorf("VerifiedTotal = %d, want 1", view.Verifier.Counters.VerifiedTotal)
	}
}

// Heartbeats is one row per agent, and the rows are independent.
func TestHeartbeatTable(t *testing.T) {
	f := newFixture(t, Options{})
	for i, id := range []string{"master-1", "master-2", "master-3"} {
		f.clk.advance(time.Second)
		f.expect(batch(id, i+1, 1, base, f.clk.Now()), http.StatusOK, "result", string(wire.ResultApplied))
	}
	hb := f.c.Heartbeats()
	if len(hb) != 3 {
		t.Fatalf("heartbeats = %d rows, want 3", len(hb))
	}
	seen := map[string]Heartbeat{}
	for _, h := range hb {
		seen[h.AgentID] = h
	}
	if got := seen["master-1"].RecvTime; !got.Equal(base.Add(time.Second)) {
		t.Errorf("master-1 recv_time = %v, want %v", got, base.Add(time.Second))
	}
	if got := seen["master-3"].RecvTime; !got.Equal(base.Add(3 * time.Second)) {
		t.Errorf("master-3 recv_time = %v, want %v", got, base.Add(3*time.Second))
	}
	for id, h := range seen {
		if h.BootID == "" || h.LastSeq != 1 || h.AuthFailures != 0 {
			t.Errorf("%s = %+v", id, h)
		}
	}
}

// An unknown result value would mean the response shape changed under the
// Agent, so every answer is one of the four.
func TestEveryResultIsKnown(t *testing.T) {
	f := newFixture(t, Options{})
	f.expect(batch("master-1", 1, 5, base, base), http.StatusOK, "result", string(wire.ResultApplied))

	for _, b := range []wire.Batch{
		batch("master-1", 1, 5, base, base), // duplicate
		batch("master-1", 1, 2, base, base), // stale seq
		batch("master-1", 1, 6, base, base), // applied
	} {
		status, resp := f.postResponse(b)
		if status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}
		if !resp.Result.Known() {
			t.Fatalf("result = %q is not one of the four", resp.Result)
		}
	}
	// Both of ADR-007 D3-1's answers have now been returned at least once.
	s := f.c.Snapshot()
	if s.Counters.DuplicateTotal == 0 || s.Counters.StaleSeqTotal == 0 {
		t.Fatalf("counters = %+v", s.Counters)
	}
}
