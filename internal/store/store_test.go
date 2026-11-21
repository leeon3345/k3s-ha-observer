package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

var base = time.Date(2026, 11, 21, 3, 0, 0, 0, time.UTC)

// clock is the injected store clock, so retention and the caps are exercised
// without waiting (Task AC2 "가짜 시계").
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

func newStore(t *testing.T, opts Options) (*Store, *clock) {
	t.Helper()
	clk := newClock(base)
	opts.Now = clk.Now
	return New(opts), clk
}

func nodeTarget() wire.MetricTarget {
	return wire.MetricTarget{Kind: wire.MetricTargetNode}
}

func nodeKey(agentID string) SeriesKey {
	return SeriesKey{AgentID: agentID, Target: nodeTarget(), Name: wire.MetricCPUUsageRatio}
}

// sample builds one node CPU sample.
func sample(at time.Time, value float64) wire.MetricSample {
	return wire.MetricSample{
		Target:     nodeTarget(),
		Name:       wire.MetricCPUUsageRatio,
		Value:      value,
		ObservedAt: at,
	}
}

// batch builds a batch carrying the given samples.
func batch(agentID string, seq uint64, samples ...wire.MetricSample) *wire.Batch {
	return &wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       agentID,
		BootID:        "0123456789abcdef0123456789abcdef",
		Seq:           seq,
		Metrics:       samples,
	}
}

func probe(targetID, kind string, at time.Time, ms float64) wire.ProbeResult {
	p := wire.ProbeResult{
		TargetID:   targetID,
		Kind:       kind,
		ObservedAt: at,
		Outcome:    wire.ProbeOutcomeOK,
	}
	if kind == wire.ProbeKindConnect {
		p.ConnectMS = ms
	} else {
		p.ResponseMS = ms
	}
	return p
}

// --- duplicate keys (ADR-001 D3, ADR-007 D3-1) ---

func TestClaimRegistersOnce(t *testing.T) {
	s, _ := newStore(t, Options{})

	if got := s.Claim("master-1", "boot-a", 1, base); got != ClaimNew {
		t.Fatalf("first Claim() = %v, want ClaimNew", got)
	}
	if got := s.Claim("master-1", "boot-a", 1, base); got != ClaimDuplicate {
		t.Fatalf("second Claim() = %v, want ClaimDuplicate", got)
	}
	// Another seq, another boot and another agent are all different keys.
	for _, c := range []Claimed{
		s.Claim("master-1", "boot-a", 2, base),
		s.Claim("master-1", "boot-b", 1, base),
		s.Claim("master-2", "boot-a", 1, base),
	} {
		if c != ClaimNew {
			t.Fatalf("Claim() = %v, want ClaimNew", c)
		}
	}
	if n := s.Stats().BatchKeys; n != 4 {
		t.Fatalf("BatchKeys = %d, want 4", n)
	}
}

// Release puts a key back, so a batch the receive path refused after claiming
// is judged afresh when the Agent retries it.
func TestReleaseAllowsRetry(t *testing.T) {
	s, _ := newStore(t, Options{})
	if got := s.Claim("master-1", "boot-a", 7, base); got != ClaimNew {
		t.Fatalf("Claim() = %v", got)
	}
	s.Release("master-1", "boot-a", 7)
	if got := s.Claim("master-1", "boot-a", 7, base); got != ClaimNew {
		t.Fatalf("Claim() after Release = %v, want ClaimNew", got)
	}
}

// A key leaves the set once it is older than the retention window, which is
// what bounds K5 (ADR-007 D1).
func TestClaimKeysExpire(t *testing.T) {
	s, clk := newStore(t, Options{Retention: 15 * time.Minute})
	if got := s.Claim("master-1", "boot-a", 1, clk.Now()); got != ClaimNew {
		t.Fatalf("Claim() = %v", got)
	}
	clk.advance(15*time.Minute + time.Second)
	if got := s.Claim("master-1", "boot-a", 2, clk.Now()); got != ClaimNew {
		t.Fatalf("Claim() = %v", got)
	}
	if n := s.Stats().BatchKeys; n != 1 {
		t.Fatalf("BatchKeys = %d, want 1: the old key must have expired", n)
	}
}

// A saturated key set refuses rather than accepting a batch whose duplicate
// key cannot be held (ADR-007 D2).
func TestClaimFullWhenSaturated(t *testing.T) {
	s, clk := newStore(t, Options{MaxBatchKeys: 2})
	for seq := uint64(1); seq <= 2; seq++ {
		if got := s.Claim("master-1", "boot-a", seq, clk.Now()); got != ClaimNew {
			t.Fatalf("Claim(%d) = %v", seq, got)
		}
	}
	if got := s.Claim("master-1", "boot-a", 3, clk.Now()); got != ClaimFull {
		t.Fatalf("Claim() = %v, want ClaimFull", got)
	}
	if n := s.Stats().Counters.BatchKeysFullTotal; n != 1 {
		t.Fatalf("BatchKeysFullTotal = %d, want 1", n)
	}
	// Room appears again once the window moves.
	clk.advance(16 * time.Minute)
	if got := s.Claim("master-1", "boot-a", 3, clk.Now()); got != ClaimNew {
		t.Fatalf("Claim() after expiry = %v, want ClaimNew", got)
	}
}

// Many goroutines claiming the same key: exactly one may be told it is new.
// This is the atomic duplicate decision of ADR-001 D3 (Task AC1).
func TestClaimConcurrentSameKey(t *testing.T) {
	s, _ := newStore(t, Options{})
	const n = 64
	results := make(chan Claimed, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.Claim("master-1", "boot-a", 9, base)
		}()
	}
	wg.Wait()
	close(results)

	newCount, dupCount := 0, 0
	for r := range results {
		switch r {
		case ClaimNew:
			newCount++
		case ClaimDuplicate:
			dupCount++
		default:
			t.Fatalf("unexpected claim result %v", r)
		}
	}
	if newCount != 1 || dupCount != n-1 {
		t.Fatalf("new = %d, duplicate = %d, want 1 and %d", newCount, dupCount, n-1)
	}
}

// --- time series (ADR-007 D1·D2) ---

func TestAddAndRange(t *testing.T) {
	s, clk := newStore(t, Options{})
	for i := 0; i < 3; i++ {
		at := base.Add(time.Duration(i) * 5 * time.Second)
		if ex := s.Add(batch("master-1", uint64(i+1), sample(at, float64(i))), clk.Now(), true); ex.Count != 0 {
			t.Fatalf("Add() excluded %+v, want none", ex)
		}
	}

	got := s.Range(nodeKey("master-1"), base, time.Time{})
	if len(got) != 3 {
		t.Fatalf("Range() = %d samples, want 3", len(got))
	}
	for i, sm := range got {
		if sm.Value != float64(i) || !sm.Current {
			t.Fatalf("sample %d = %+v", i, sm)
		}
	}

	// A bounded range takes both ends inclusively.
	got = s.Range(nodeKey("master-1"), base.Add(5*time.Second), base.Add(5*time.Second))
	if len(got) != 1 || got[0].Value != 1 {
		t.Fatalf("Range() = %+v, want only the middle sample", got)
	}

	// A key nothing was stored under answers with nothing.
	if got := s.Range(nodeKey("master-2"), base, time.Time{}); got != nil {
		t.Fatalf("Range() = %+v, want nil", got)
	}

	last, ok := s.LatestSample(nodeKey("master-1"))
	if !ok || last.Value != 2 {
		t.Fatalf("LatestSample() = %+v, %v", last, ok)
	}

	if keys := s.SeriesKeys(); len(keys) != 1 || keys[0] != nodeKey("master-1") {
		t.Fatalf("SeriesKeys() = %+v", keys)
	}
}

// The returned slice is a copy: a reader may hold it while batches keep
// arriving.
func TestRangeIsACopy(t *testing.T) {
	s, clk := newStore(t, Options{})
	s.Add(batch("master-1", 1, sample(base, 1)), clk.Now(), true)
	got := s.Range(nodeKey("master-1"), base, time.Time{})
	got[0].Value = 99
	again := s.Range(nodeKey("master-1"), base, time.Time{})
	if again[0].Value != 1 {
		t.Fatalf("the store handed out its own slice: %+v", again)
	}
}

// AC2: a sample older than the retention window is gone, and the series with
// it once it is empty.
func TestRetentionDropsOldSamples(t *testing.T) {
	s, clk := newStore(t, Options{Retention: 15 * time.Minute})
	s.Add(batch("master-1", 1, sample(base, 1)), clk.Now(), true)

	clk.advance(14 * time.Minute)
	if got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{}); len(got) != 1 {
		t.Fatalf("Range() = %d samples, want 1 while inside the window", len(got))
	}

	clk.advance(2 * time.Minute)
	if got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{}); got != nil {
		t.Fatalf("Range() = %+v, want nothing past the window", got)
	}
	if _, ok := s.LatestSample(nodeKey("master-1")); ok {
		t.Fatalf("LatestSample() still answers past the window")
	}

	st := s.Stats()
	if st.Series != 0 || st.Samples != 0 {
		t.Fatalf("stats = %+v, want an empty store", st)
	}
	if st.Counters.DroppedOldTotal != 1 {
		t.Fatalf("DroppedOldTotal = %d, want 1", st.Counters.DroppedOldTotal)
	}
}

// AC2: past the series cap only the new series' samples are excluded, and the
// count and reason travel back in the response (ADR-007 D2).
func TestSeriesLimitExcludesNewSeriesOnly(t *testing.T) {
	s, clk := newStore(t, Options{MaxSeries: 2})

	first := []wire.MetricSample{
		{Target: nodeTarget(), Name: wire.MetricCPUUsageRatio, Value: 1, ObservedAt: base},
		{Target: nodeTarget(), Name: wire.MetricMemTotalBytes, Value: 2, ObservedAt: base},
	}
	if ex := s.Add(batch("master-1", 1, first...), clk.Now(), true); ex.Count != 0 {
		t.Fatalf("Add() excluded %+v, want none", ex)
	}

	// A third series does not fit; the two that exist keep taking samples.
	second := []wire.MetricSample{
		{Target: nodeTarget(), Name: wire.MetricCPUUsageRatio, Value: 3, ObservedAt: base.Add(5 * time.Second)},
		{Target: nodeTarget(), Name: wire.MetricSwapUsedBytes, Value: 4, ObservedAt: base.Add(5 * time.Second)},
		{Target: nodeTarget(), Name: wire.MetricFSUsedBytes, Value: 5, ObservedAt: base.Add(5 * time.Second)},
	}
	ex := s.Add(batch("master-1", 2, second...), clk.Now(), true)
	if ex.Count != 2 || ex.Reason != wire.ExcludedReasonSeriesLimit {
		t.Fatalf("Add() excluded %+v, want 2 series_limit", ex)
	}
	if n := len(s.Range(nodeKey("master-1"), base, time.Time{})); n != 2 {
		t.Fatalf("the existing series took %d samples, want 2", n)
	}
	st := s.Stats()
	if st.Series != 2 {
		t.Fatalf("Series = %d, want 2", st.Series)
	}
	if st.Counters.ExcludedTotal != 2 {
		t.Fatalf("ExcludedTotal = %d, want 2", st.Counters.ExcludedTotal)
	}
}

// AC7: the Agent's collection interval and its batch timer run apart, so the
// same measurement can ride two batches with different seq. It is stored
// once, and that is not an exclusion.
func TestSameObservedAtStoredOnce(t *testing.T) {
	s, clk := newStore(t, Options{})

	if ex := s.Add(batch("master-1", 1, sample(base, 1)), clk.Now(), true); ex.Count != 0 {
		t.Fatalf("Add() excluded %+v", ex)
	}
	// Same observed_at on a later batch, and an older one too.
	ex := s.Add(batch("master-1", 2, sample(base, 1), sample(base.Add(-time.Second), 0)), clk.Now(), true)
	if ex.Count != 0 {
		t.Fatalf("Add() excluded %+v, want none: a repeat is not an exclusion", ex)
	}

	got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 || !got[0].ObservedAt.Equal(base) {
		t.Fatalf("Range() = %+v, want the one sample", got)
	}
	if n := s.Stats().Counters.OutOfOrderTotal; n != 2 {
		t.Fatalf("OutOfOrderTotal = %d, want 2", n)
	}

	// A newer measurement still goes in.
	s.Add(batch("master-1", 3, sample(base.Add(5*time.Second), 2)), clk.Now(), true)
	if n := len(s.Range(nodeKey("master-1"), time.Time{}, time.Time{})); n != 2 {
		t.Fatalf("Range() = %d samples, want 2", n)
	}
}

// A batch that does not describe the present is stored as history and marked,
// so the detection engine can leave it out (ADR-006 D1, ADR-001 D3).
func TestHistoryOnlySamplesAreMarked(t *testing.T) {
	s, clk := newStore(t, Options{})
	s.Add(batch("master-1", 1, sample(base, 1)), clk.Now(), false)

	got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{})
	if len(got) != 1 || got[0].Current {
		t.Fatalf("Range() = %+v, want one history-only sample", got)
	}
	if n := s.Stats().Counters.HistoryOnlyTotal; n != 1 {
		t.Fatalf("HistoryOnlyTotal = %d, want 1", n)
	}
}

// One series is bounded on its own, so a sender reporting far faster than it
// should cannot grow it without end. The oldest samples go first.
func TestSeriesSampleCap(t *testing.T) {
	s, clk := newStore(t, Options{MaxSamplesPerSeries: 4})
	for i := 0; i < 10; i++ {
		s.Add(batch("master-1", uint64(i+1), sample(base.Add(time.Duration(i)*time.Second), float64(i))), clk.Now(), true)
	}
	got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{})
	if len(got) != 4 {
		t.Fatalf("Range() = %d samples, want 4", len(got))
	}
	if got[0].Value != 6 || got[3].Value != 9 {
		t.Fatalf("kept %+v, want the four newest", got)
	}
}

// The memory budget drops the oldest data first (ADR-007 D2) and /diag shows
// what the store thinks it is holding.
func TestMemoryBudgetDropsOldestFirst(t *testing.T) {
	s, clk := newStore(t, Options{Retention: 16 * time.Minute, MaxBytes: 4096})
	// The samples arrive one a second, so the window really does hold them
	// all and only the budget can push the oldest out.
	for i := 0; i < 200; i++ {
		s.Add(batch("master-1", uint64(i+1), sample(clk.Now(), float64(i))), clk.Now(), true)
		clk.advance(time.Second)
	}
	st := s.Stats()
	if st.EstimatedBytes > st.MaxBytes {
		t.Fatalf("EstimatedBytes = %d, want at most %d", st.EstimatedBytes, st.MaxBytes)
	}
	if st.Counters.DroppedOldTotal == 0 {
		t.Fatalf("nothing was dropped, so the budget was not enforced: %+v", st)
	}
	got := s.Range(nodeKey("master-1"), time.Time{}, time.Time{})
	if len(got) == 0 {
		t.Fatalf("everything was dropped")
	}
	if last := got[len(got)-1]; last.Value != 199 {
		t.Fatalf("newest sample = %+v, want the last one stored", last)
	}
}

// --- probe results (ADR-007 D1) ---

func TestProbeResultsAndLatest(t *testing.T) {
	s, clk := newStore(t, Options{})
	key := ProbeKey{AgentID: "master-1", TargetID: "online-boutique/frontend:80", Kind: wire.ProbeKindHealth}

	b := batch("master-1", 1)
	b.Probes = []wire.ProbeResult{
		probe(key.TargetID, wire.ProbeKindHealth, base, 11),
		probe(key.TargetID, wire.ProbeKindConnect, base, 2),
	}
	s.Add(b, clk.Now(), true)

	b2 := batch("master-1", 2)
	b2.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base.Add(5*time.Second), 12)}
	s.Add(b2, clk.Now(), true)

	latest, ok := s.LatestProbe(key)
	if !ok || latest.ResponseMS != 12 {
		t.Fatalf("LatestProbe() = %+v, %v", latest, ok)
	}
	if got := s.ProbeRange(key, time.Time{}, time.Time{}); len(got) != 2 {
		t.Fatalf("ProbeRange() = %d results, want 2", len(got))
	}
	if keys := s.ProbeKeys(); len(keys) != 2 {
		t.Fatalf("ProbeKeys() = %+v, want connect and health", keys)
	}
	if _, ok := s.LatestProbe(ProbeKey{AgentID: "master-9"}); ok {
		t.Fatalf("LatestProbe() answered for an unknown key")
	}
}

// A late burst's results are kept in their place in time but must not become
// the current result (ADR-006 D1).
func TestLateProbeDoesNotMoveLatest(t *testing.T) {
	s, clk := newStore(t, Options{})
	key := ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}

	current := batch("master-1", 10)
	current.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base, 10)}
	s.Add(current, clk.Now(), true)

	// A newer observation, but on a batch that does not describe the present.
	late := batch("master-1", 11)
	late.QueueWaitMS = 9000
	late.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base.Add(time.Second), 999)}
	s.Add(late, clk.Now(), false)

	latest, ok := s.LatestProbe(key)
	if !ok || latest.ResponseMS != 10 {
		t.Fatalf("LatestProbe() = %+v, want the result from the current batch", latest)
	}
	got := s.ProbeRange(key, time.Time{}, time.Time{})
	if len(got) != 2 || got[1].Current {
		t.Fatalf("ProbeRange() = %+v, want the late result stored and marked", got)
	}
}

// Two requests may be in flight at once, so the later observation wins rather
// than the later arrival.
func TestLatestProbeTakesTheNewerObservation(t *testing.T) {
	s, clk := newStore(t, Options{})
	key := ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}

	newer := batch("master-1", 2)
	newer.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base.Add(5*time.Second), 20)}
	s.Add(newer, clk.Now(), true)

	older := batch("master-1", 1)
	older.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base, 10)}
	s.Add(older, clk.Now(), true)

	latest, _ := s.LatestProbe(key)
	if latest.ResponseMS != 20 {
		t.Fatalf("LatestProbe() = %+v, want the newer observation", latest)
	}
	// History keeps both, in observed_at order.
	got := s.ProbeRange(key, time.Time{}, time.Time{})
	if len(got) != 2 || got[0].Result.ResponseMS != 10 {
		t.Fatalf("ProbeRange() = %+v, want both in time order", got)
	}
}

// The same probe carried by two batches is stored once.
func TestDuplicateProbeDropped(t *testing.T) {
	s, clk := newStore(t, Options{})
	key := ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}

	for seq := uint64(1); seq <= 2; seq++ {
		b := batch("master-1", seq)
		b.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base, 10)}
		s.Add(b, clk.Now(), true)
	}
	if got := s.ProbeRange(key, time.Time{}, time.Time{}); len(got) != 1 {
		t.Fatalf("ProbeRange() = %d results, want 1", len(got))
	}
	if n := s.Stats().Counters.DuplicateProbeTotal; n != 1 {
		t.Fatalf("DuplicateProbeTotal = %d, want 1", n)
	}
}

func TestProbeRetention(t *testing.T) {
	s, clk := newStore(t, Options{Retention: 15 * time.Minute})
	key := ProbeKey{AgentID: "master-1", TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth}
	b := batch("master-1", 1)
	b.Probes = []wire.ProbeResult{probe(key.TargetID, wire.ProbeKindHealth, base, 10)}
	s.Add(b, clk.Now(), true)

	clk.advance(16 * time.Minute)
	if got := s.ProbeRange(key, time.Time{}, time.Time{}); got != nil {
		t.Fatalf("ProbeRange() = %+v, want nothing past the window", got)
	}
	if _, ok := s.LatestProbe(key); ok {
		t.Fatalf("LatestProbe() still answers past the window")
	}
	if st := s.Stats(); st.ProbeKeys != 0 || st.ProbeResults != 0 {
		t.Fatalf("stats = %+v, want no probe data", st)
	}
}

// --- late batches (ADR-006 D1) ---

func TestLate(t *testing.T) {
	tests := map[int64]bool{
		0:    false,
		1:    false,
		4999: false,
		5000: true,
		9000: true,
	}
	for ms, want := range tests {
		b := &wire.Batch{QueueWaitMS: ms}
		if got := Late(b); got != want {
			t.Errorf("Late(queue_wait_ms=%d) = %v, want %v", ms, got, want)
		}
	}
	// attempt is recorded and never judged on, so it does not make a batch
	// late by itself.
	if Late(&wire.Batch{Attempt: 9}) {
		t.Errorf("Late(attempt=9) = true, want false")
	}
}

// --- concurrency (AC1 under -race) ---

func TestConcurrentAdd(t *testing.T) {
	s, clk := newStore(t, Options{})
	var wg sync.WaitGroup
	for agent := 0; agent < 4; agent++ {
		for i := 0; i < 25; i++ {
			wg.Add(1)
			go func(agent, i int) {
				defer wg.Done()
				id := fmt.Sprintf("node-%d", agent)
				at := base.Add(time.Duration(i) * time.Second)
				b := batch(id, uint64(i+1), sample(at, float64(i)))
				b.Probes = []wire.ProbeResult{probe("ns/svc:80", wire.ProbeKindHealth, at, float64(i))}
				s.Add(b, clk.Now(), true)
				s.Range(nodeKey(id), time.Time{}, time.Time{})
				s.LatestProbe(ProbeKey{AgentID: id, TargetID: "ns/svc:80", Kind: wire.ProbeKindHealth})
				s.Stats()
			}(agent, i)
		}
	}
	wg.Wait()

	// Samples race each other into the series, and the monotonic rule keeps
	// only an increasing run, so the count is not fixed. What must hold is
	// that every series is sorted and holds no repeat.
	for _, key := range s.SeriesKeys() {
		got := s.Range(key, time.Time{}, time.Time{})
		for i := 1; i < len(got); i++ {
			if !got[i].ObservedAt.After(got[i-1].ObservedAt) {
				t.Fatalf("%v is not strictly increasing at %d: %+v", key, i, got)
			}
		}
	}
	for _, key := range s.ProbeKeys() {
		got := s.ProbeRange(key, time.Time{}, time.Time{})
		for i := 1; i < len(got); i++ {
			if !got[i].Result.ObservedAt.After(got[i-1].Result.ObservedAt) {
				t.Fatalf("%v is not strictly increasing at %d", key, i)
			}
		}
	}
}

func TestStatsReportsLimits(t *testing.T) {
	s, _ := newStore(t, Options{})
	st := s.Stats()
	if st.MaxSeries != DefaultMaxSeries || st.MaxBytes != DefaultMaxBytes {
		t.Fatalf("stats = %+v, want the ADR-007 D2 defaults", st)
	}
	if st.Retention != DefaultRetention.String() {
		t.Fatalf("Retention = %q, want %q", st.Retention, DefaultRetention.String())
	}
	if got := s.Retention(); got != DefaultRetention {
		t.Fatalf("Retention() = %v, want %v", got, DefaultRetention)
	}
}
