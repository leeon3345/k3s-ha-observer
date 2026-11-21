// Package store is the Hub's first-tier memory store: the last 15 minutes of
// metric samples and probe results, the batch keys that make a resend a
// duplicate, and the caps that keep all of it inside the Hub's memory budget
// (ADR-007 D1·D2·D3-1).
//
// It is the authority for real-time state. It is not history: the second tier
// is the external database, which TASK-012 and the third stage add. Nothing
// here is written to disk, so a Hub restart starts from an empty store —
// which is exactly what ADR-001 D3 means when it says a 200 from the memory
// store is "the current Hub process accepted this".
//
// One batch goes through the store in three steps, in the order ADR-007 D3-1
// lays out, each of them atomic on its own:
//
//  1. Claim registers (agent_id, boot_id, seq). A key that is already there
//     is a duplicate and the batch stops here.
//  2. the receive path decides the current boot and the order of the batch
//     (internal/collector).
//  3. Add stores the samples, marking them history-only when step 2 said the
//     batch does not describe the present.
//
// Release undoes step 1 for a batch that step 2 refused, so an Agent that
// retries after a 503 is not met with a duplicate for a batch that was never
// stored.
//
// Every exported method takes the store's one lock for its whole decision and
// makes no outbound call while holding it (ADR-001 D1).
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Defaults from ADR-007 D1·D2. The retention and the caps are initial
// estimates there; a person fixes them after the V-M measurement.
const (
	// DefaultRetention is the "last 15 minutes" of the first tier.
	DefaultRetention = 15 * time.Minute
	// DefaultMaxSeries is the 2,000 time-series cap. Past it the samples of a
	// *new* series are excluded and reported back; existing series and
	// detection carry on (ADR-007 D2).
	DefaultMaxSeries = 2000
	// DefaultMaxBytes is the 64Mi memory budget of the whole cache. It is
	// enforced against an estimate, not against the Go heap: see
	// EstimatedBytes.
	DefaultMaxBytes = 64 << 20
	// DefaultMaxSamplesPerSeries bounds one series. 15 minutes at the 5s
	// Agent interval is 180 samples, so this is an order of magnitude of
	// headroom and only caps a sender that reports far faster than it
	// should. The oldest samples of that series go first, which is the
	// ADR-007 D2 rule for the cache as a whole.
	DefaultMaxSamplesPerSeries = 2048
	// DefaultMaxProbesPerKey bounds one (agent, target, kind) probe history,
	// on the same reasoning.
	DefaultMaxProbesPerKey = 2048
	// DefaultMaxBatchKeys bounds the duplicate-key set (K5). 16 agents at one
	// batch per 5 seconds fill about 2,900 keys in 15 minutes.
	DefaultMaxBatchKeys = 50000
)

// LateQueueWait is the ADR-006 D1 threshold: a batch that waited a whole
// Agent interval or more in the ring buffer is a late burst, so its samples
// are kept but are not allowed to describe the present.
const LateQueueWait = 5 * time.Second

// Estimated sizes, used for the memory budget. They are deliberately
// generous: the point is to refuse growth before the container's own limit
// does, not to measure the heap.
const (
	sampleBytes   = 64
	probeBytes    = 160
	seriesBytes   = 256
	probeKeyBytes = 256
	batchKeyBytes = 128
)

// Claimed is what Claim decided about a batch key.
type Claimed int

const (
	// ClaimNew means the key was not there and is now registered.
	ClaimNew Claimed = iota
	// ClaimDuplicate means the key is already in the 15-minute set, so this
	// batch has been accepted once already (ADR-007 D3-1 "Duplicate").
	ClaimDuplicate
	// ClaimFull means the key set is at its cap and nothing could be freed.
	// ADR-007 D2 answers 503 in that case rather than accepting a batch
	// whose duplicate key cannot be held.
	ClaimFull
)

// Sample is one stored metric value.
//
// Current is false for a sample that arrived on a batch which does not
// describe the present: a late burst, a seq below the last applied one, or a
// batch from a boot that is not the current one. Such samples stay readable
// as history, and the detection engine must not judge on them
// (ADR-006 D1, ADR-001 D3).
type Sample struct {
	ObservedAt time.Time `json:"observed_at"`
	Value      float64   `json:"value"`
	Current    bool      `json:"current"`
}

// Probe is one stored probe result, with the same Current meaning as Sample.
type Probe struct {
	Result  wire.ProbeResult `json:"result"`
	Current bool             `json:"current"`
}

// SeriesKey is the time-series key of ADR-007 D1: who measured it, what it
// measured, and which metric. wire.MetricTarget holds only strings, so the
// whole key is comparable and is used as a map key directly.
type SeriesKey struct {
	AgentID string
	Target  wire.MetricTarget
	Name    string
}

// ProbeKey is the probe-result key of ADR-007 D1: (agent_id, target_id,
// kind).
type ProbeKey struct {
	AgentID  string
	TargetID string
	Kind     string
}

// Options configures a Store. Every field may be left zero.
type Options struct {
	Retention           time.Duration
	MaxSeries           int
	MaxBytes            int64
	MaxSamplesPerSeries int
	MaxProbesPerKey     int
	MaxBatchKeys        int
	// Now defaults to time.Now. It is injected so retention and the caps can
	// be exercised on a fake clock (Task AC2).
	Now func() time.Time
}

// Counters are the store counters shown on GET /diag.
type Counters struct {
	// ExcludedTotal counts samples left out because the series cap was
	// reached. It is the only exclusion reported back to the Agent
	// (wire.ExcludedReasonSeriesLimit).
	ExcludedTotal uint64 `json:"excluded_total"`
	// DroppedOldTotal counts samples and results removed by retention, by a
	// per-series cap or by the memory budget.
	DroppedOldTotal uint64 `json:"dropped_old_total"`
	// OutOfOrderTotal counts samples dropped because their observed_at was
	// not newer than the newest sample of their series. That is how the same
	// measurement carried by two batches is stored once (Task AC7).
	OutOfOrderTotal uint64 `json:"out_of_order_total"`
	// DuplicateProbeTotal counts probe results dropped because the same
	// (agent, target, kind) already held a result with that observed_at.
	DuplicateProbeTotal uint64 `json:"duplicate_probe_total"`
	// DuplicateBatchTotal and HistoryOnlyTotal count batches, not samples.
	// HistoryOnlyTotal includes the late bursts; the receive path counts
	// those separately, because it also sees the late batches this store
	// never hears about (a duplicate stops at Claim).
	DuplicateBatchTotal uint64 `json:"duplicate_batch_total"`
	HistoryOnlyTotal    uint64 `json:"history_only_total"`
	// BatchKeysFullTotal counts batches refused because the duplicate-key set
	// was saturated.
	BatchKeysFullTotal uint64 `json:"batch_keys_full_total"`
}

// Stats is what the store looks like from outside.
type Stats struct {
	Series       int `json:"series"`
	Samples      int `json:"samples"`
	ProbeKeys    int `json:"probe_keys"`
	ProbeResults int `json:"probe_results"`
	BatchKeys    int `json:"batch_keys"`
	// EstimatedBytes is the ADR-007 D2 memory budget as this store measures
	// it: a fixed estimate per sample, result and key, not the Go heap. It is
	// what MaxBytes is compared against.
	EstimatedBytes int64    `json:"estimated_bytes"`
	MaxBytes       int64    `json:"max_bytes"`
	MaxSeries      int      `json:"max_series"`
	Retention      string   `json:"retention"`
	Counters       Counters `json:"counters"`
}

// series is one time series: samples in strictly increasing observed_at
// order, so a read is a binary search and the newest sample is the last one.
type series struct {
	samples []Sample
}

// probeSeries is one probe-result history, also sorted by observed_at.
//
// latest is kept apart from the history because only a batch that describes
// the present may move it: a late burst appends to the history and leaves the
// current result alone (ADR-006 D1).
type probeSeries struct {
	results   []Probe
	latest    wire.ProbeResult
	hasLatest bool
}

// batchKey is the (agent_id, boot_id, seq) key of ADR-001 D3.
type batchKey struct {
	AgentID string
	BootID  string
	Seq     uint64
}

// Store holds the first tier. It is safe to use from many goroutines.
type Store struct {
	opts Options

	mu        sync.Mutex
	series    map[SeriesKey]*series
	probes    map[ProbeKey]*probeSeries
	batchKeys map[batchKey]time.Time
	counters  Counters
	lastPrune time.Time
}

// New returns a Store. Options left zero get the ADR-007 defaults.
func New(opts Options) *Store {
	if opts.Retention <= 0 {
		opts.Retention = DefaultRetention
	}
	if opts.MaxSeries <= 0 {
		opts.MaxSeries = DefaultMaxSeries
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.MaxSamplesPerSeries <= 0 {
		opts.MaxSamplesPerSeries = DefaultMaxSamplesPerSeries
	}
	if opts.MaxProbesPerKey <= 0 {
		opts.MaxProbesPerKey = DefaultMaxProbesPerKey
	}
	if opts.MaxBatchKeys <= 0 {
		opts.MaxBatchKeys = DefaultMaxBatchKeys
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Store{
		opts:      opts,
		series:    make(map[SeriesKey]*series),
		probes:    make(map[ProbeKey]*probeSeries),
		batchKeys: make(map[batchKey]time.Time),
	}
}

// Retention returns the window the store keeps.
func (s *Store) Retention() time.Duration { return s.opts.Retention }

// Late reports whether a batch is one of ADR-006 D1's late bursts, judged on
// the Agent's own queue wait alone. No clock of one node is compared with the
// clock of another here.
func Late(b *wire.Batch) bool {
	return time.Duration(b.QueueWaitMS)*time.Millisecond >= LateQueueWait
}

// Claim registers a batch key and reports what was already known about it.
// recvTime is the Hub clock at receipt, which is also what the key is aged
// by (ADR-007 D1 "received_at").
//
// This is the duplicate decision of ADR-001 D3, kept apart from the ordering
// decision on purpose: a seq below the last applied one is a late batch whose
// samples are still wanted, while a key that is already here is a resend of a
// batch that was accepted once.
func (s *Store) Claim(agentID, bootID string, seq uint64, recvTime time.Time) Claimed {
	key := batchKey{AgentID: agentID, BootID: bootID, Seq: seq}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(recvTime)

	if _, ok := s.batchKeys[key]; ok {
		s.counters.DuplicateBatchTotal++
		return ClaimDuplicate
	}
	if len(s.batchKeys) >= s.opts.MaxBatchKeys {
		s.counters.BatchKeysFullTotal++
		return ClaimFull
	}
	s.batchKeys[key] = recvTime
	return ClaimNew
}

// Release removes a key claimed by Claim. The receive path calls it when it
// refuses the batch after the claim, so the Agent's retry is judged afresh
// rather than answered as a duplicate of something that was never stored.
func (s *Store) Release(agentID, bootID string, seq uint64) {
	key := batchKey{AgentID: agentID, BootID: bootID, Seq: seq}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.batchKeys, key)
}

// Add stores a batch's samples and probe results and returns what it had to
// leave out.
//
// current says whether this batch describes the present. Pass false for a
// late burst, a stale seq or a stale boot: the data is still stored and
// readable as history, but it is marked so the detection engine does not
// judge on it (ADR-006 D1, ADR-001 D3).
//
// The returned Excluded is the ADR-007 D3-1 "excluded count and reason" that
// travels back to the Agent in the 200 body. Samples dropped because the same
// measurement is already stored are not an exclusion and are not reported
// (Task Scope 2, 2026-11-21).
func (s *Store) Add(b *wire.Batch, recvTime time.Time, current bool) wire.Excluded {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !current {
		s.counters.HistoryOnlyTotal++
	}

	excluded := 0
	for i := range b.Metrics {
		if s.addSampleLocked(b.AgentID, &b.Metrics[i], current) {
			continue
		}
		excluded++
	}
	for i := range b.Probes {
		s.addProbeLocked(b.AgentID, &b.Probes[i], current)
	}

	s.enforceBytesLocked(recvTime)

	if excluded == 0 {
		return wire.Excluded{}
	}
	s.counters.ExcludedTotal += uint64(excluded)
	return wire.Excluded{Count: excluded, Reason: wire.ExcludedReasonSeriesLimit}
}

// addSampleLocked stores one sample and reports whether it was kept or
// dropped for a reason that is *not* an exclusion. It returns false only when
// the series cap left no room for a new series, which is the one case the
// Agent is told about.
func (s *Store) addSampleLocked(agentID string, m *wire.MetricSample, current bool) bool {
	key := SeriesKey{AgentID: agentID, Target: m.Target, Name: m.Name}
	ser, known := s.series[key]
	if !known {
		if len(s.series) >= s.opts.MaxSeries {
			// ADR-007 D2: only the new series' samples are excluded.
			return false
		}
		ser = &series{}
		s.series[key] = ser
	}

	// Task AC7: the Agent's collection interval and its batch timer run
	// apart, and TASK-005's Latest() does not clear what it hands out, so one
	// measurement can ride two batches with different seq. The batch-key
	// check cannot see that, because the two batches differ. Storing a sample
	// only when it is strictly newer than the series' newest one keeps the
	// measurement stored once, whichever batch carried it
	// (2026-11-21, Human).
	if n := len(ser.samples); n > 0 && !m.ObservedAt.After(ser.samples[n-1].ObservedAt) {
		s.counters.OutOfOrderTotal++
		return true
	}

	ser.samples = append(ser.samples, Sample{
		ObservedAt: m.ObservedAt,
		Value:      m.Value,
		Current:    current,
	})
	if len(ser.samples) > s.opts.MaxSamplesPerSeries {
		drop := len(ser.samples) - s.opts.MaxSamplesPerSeries
		ser.samples = append(ser.samples[:0], ser.samples[drop:]...)
		s.counters.DroppedOldTotal += uint64(drop)
	}
	return true
}

// addProbeLocked stores one probe result. Probe history, unlike a time
// series, accepts an older result: a late burst's results are kept in their
// place in time. A result whose observed_at is already there is dropped, so a
// resend under a different seq does not store the same probe twice.
func (s *Store) addProbeLocked(agentID string, p *wire.ProbeResult, current bool) {
	key := ProbeKey{AgentID: agentID, TargetID: p.TargetID, Kind: p.Kind}
	ps, known := s.probes[key]
	if !known {
		ps = &probeSeries{}
		s.probes[key] = ps
	}

	at := sort.Search(len(ps.results), func(i int) bool {
		return !ps.results[i].Result.ObservedAt.Before(p.ObservedAt)
	})
	if at < len(ps.results) && ps.results[at].Result.ObservedAt.Equal(p.ObservedAt) {
		s.counters.DuplicateProbeTotal++
		return
	}
	ps.results = append(ps.results, Probe{})
	copy(ps.results[at+1:], ps.results[at:])
	ps.results[at] = Probe{Result: *p, Current: current}

	if len(ps.results) > s.opts.MaxProbesPerKey {
		drop := len(ps.results) - s.opts.MaxProbesPerKey
		ps.results = append(ps.results[:0], ps.results[drop:]...)
		s.counters.DroppedOldTotal += uint64(drop)
	}

	// Only a batch describing the present may move the current result, and
	// then only forwards in time: two requests may be in flight at once, so
	// the later observation wins rather than the later arrival.
	if current && (!ps.hasLatest || p.ObservedAt.After(ps.latest.ObservedAt)) {
		ps.latest = *p
		ps.hasLatest = true
	}
}

// Range returns the samples of one series with from <= observed_at <= to, in
// observed_at order. A zero to means "up to the newest sample". Samples older
// than the retention window are left out even if the store has not pruned
// them yet.
//
// The returned slice is a copy, so a caller may hold it while the store keeps
// taking batches.
func (s *Store) Range(key SeriesKey, from, to time.Time) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	ser, ok := s.series[key]
	if !ok {
		return nil
	}
	if cutoff := s.cutoffLocked(); from.Before(cutoff) {
		from = cutoff
	}
	lo := sort.Search(len(ser.samples), func(i int) bool {
		return !ser.samples[i].ObservedAt.Before(from)
	})
	hi := len(ser.samples)
	if !to.IsZero() {
		hi = sort.Search(len(ser.samples), func(i int) bool {
			return ser.samples[i].ObservedAt.After(to)
		})
	}
	if lo >= hi {
		return nil
	}
	out := make([]Sample, hi-lo)
	copy(out, ser.samples[lo:hi])
	return out
}

// LatestSample returns the newest sample of one series that is inside the
// retention window.
func (s *Store) LatestSample(key SeriesKey) (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ser, ok := s.series[key]
	if !ok || len(ser.samples) == 0 {
		return Sample{}, false
	}
	last := ser.samples[len(ser.samples)-1]
	if last.ObservedAt.Before(s.cutoffLocked()) {
		return Sample{}, false
	}
	return last, true
}

// SeriesKeys returns the keys of every series the store holds, sorted so the
// order does not change between calls.
func (s *Store) SeriesKeys() []SeriesKey {
	s.mu.Lock()
	keys := make([]SeriesKey, 0, len(s.series))
	for k := range s.series {
		keys = append(keys, k)
	}
	s.mu.Unlock()

	sort.Slice(keys, func(i, j int) bool { return lessSeries(keys[i], keys[j]) })
	return keys
}

// LatestProbe returns the current result for one (agent, target, kind): the
// newest result that arrived on a batch describing the present and is still
// inside the retention window. A late burst or a stale batch does not change
// it (ADR-006 D1).
func (s *Store) LatestProbe(key ProbeKey) (wire.ProbeResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ps, ok := s.probes[key]
	if !ok || !ps.hasLatest {
		return wire.ProbeResult{}, false
	}
	if ps.latest.ObservedAt.Before(s.cutoffLocked()) {
		return wire.ProbeResult{}, false
	}
	return ps.latest, true
}

// ProbeRange returns the stored results for one (agent, target, kind) with
// from <= observed_at <= to, in observed_at order. A zero to means "up to the
// newest result". The returned slice is a copy.
func (s *Store) ProbeRange(key ProbeKey, from, to time.Time) []Probe {
	s.mu.Lock()
	defer s.mu.Unlock()

	ps, ok := s.probes[key]
	if !ok {
		return nil
	}
	if cutoff := s.cutoffLocked(); from.Before(cutoff) {
		from = cutoff
	}
	lo := sort.Search(len(ps.results), func(i int) bool {
		return !ps.results[i].Result.ObservedAt.Before(from)
	})
	hi := len(ps.results)
	if !to.IsZero() {
		hi = sort.Search(len(ps.results), func(i int) bool {
			return ps.results[i].Result.ObservedAt.After(to)
		})
	}
	if lo >= hi {
		return nil
	}
	out := make([]Probe, hi-lo)
	copy(out, ps.results[lo:hi])
	return out
}

// ProbeKeys returns every (agent, target, kind) the store holds, in a stable
// order.
func (s *Store) ProbeKeys() []ProbeKey {
	s.mu.Lock()
	keys := make([]ProbeKey, 0, len(s.probes))
	for k := range s.probes {
		keys = append(keys, k)
	}
	s.mu.Unlock()

	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.AgentID != b.AgentID {
			return a.AgentID < b.AgentID
		}
		if a.TargetID != b.TargetID {
			return a.TargetID < b.TargetID
		}
		return a.Kind < b.Kind
	})
	return keys
}

// Stats returns the store's size and counters. It prunes first, so the
// numbers describe what is inside the retention window rather than what has
// not been cleaned up yet.
func (s *Store) Stats() Stats {
	now := s.opts.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forcePruneLocked(now)

	st := Stats{
		Series:         len(s.series),
		ProbeKeys:      len(s.probes),
		BatchKeys:      len(s.batchKeys),
		EstimatedBytes: s.estimatedBytesLocked(),
		MaxBytes:       s.opts.MaxBytes,
		MaxSeries:      s.opts.MaxSeries,
		Retention:      s.opts.Retention.String(),
		Counters:       s.counters,
	}
	for _, ser := range s.series {
		st.Samples += len(ser.samples)
	}
	for _, ps := range s.probes {
		st.ProbeResults += len(ps.results)
	}
	return st
}

// cutoffLocked is the oldest observed_at the store still answers with.
func (s *Store) cutoffLocked() time.Time {
	return s.opts.Now().Add(-s.opts.Retention)
}

// pruneLocked drops everything outside the retention window, at most once a
// second. There is no cleanup goroutine: pruning happens on the path that
// adds data, so an idle Hub runs nothing (the same choice the receive path's
// agent table makes).
func (s *Store) pruneLocked(now time.Time) {
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < time.Second {
		return
	}
	s.forcePruneLocked(now)
}

func (s *Store) forcePruneLocked(now time.Time) {
	s.lastPrune = now
	s.dropBeforeLocked(now.Add(-s.opts.Retention))

	keyCutoff := now.Add(-s.opts.Retention)
	for k, at := range s.batchKeys {
		if at.Before(keyCutoff) {
			delete(s.batchKeys, k)
		}
	}
}

// dropBeforeLocked removes every sample and result older than cutoff and
// deletes the series that are left empty.
func (s *Store) dropBeforeLocked(cutoff time.Time) {
	for k, ser := range s.series {
		n := sort.Search(len(ser.samples), func(i int) bool {
			return !ser.samples[i].ObservedAt.Before(cutoff)
		})
		if n > 0 {
			ser.samples = append(ser.samples[:0], ser.samples[n:]...)
			s.counters.DroppedOldTotal += uint64(n)
		}
		if len(ser.samples) == 0 {
			delete(s.series, k)
		}
	}
	for k, ps := range s.probes {
		n := sort.Search(len(ps.results), func(i int) bool {
			return !ps.results[i].Result.ObservedAt.Before(cutoff)
		})
		if n > 0 {
			ps.results = append(ps.results[:0], ps.results[n:]...)
			s.counters.DroppedOldTotal += uint64(n)
		}
		if len(ps.results) == 0 && (!ps.hasLatest || ps.latest.ObservedAt.Before(cutoff)) {
			delete(s.probes, k)
		}
	}
}

// enforceBytesLocked keeps the store inside the memory budget by dropping the
// oldest data first, which is the ADR-007 D2 rule for the cache. It shortens
// the window in steps rather than evicting sample by sample, so the work is
// bounded however much has to go.
func (s *Store) enforceBytesLocked(now time.Time) {
	if s.estimatedBytesLocked() <= s.opts.MaxBytes {
		return
	}
	window := s.opts.Retention
	for i := 0; i < 16; i++ {
		window /= 2
		s.dropBeforeLocked(now.Add(-window))
		if s.estimatedBytesLocked() <= s.opts.MaxBytes || window <= time.Second {
			return
		}
	}
	// Still over budget with a one-second window: every series is at its cap
	// of same-second samples. Nothing older is left to drop, so the store
	// stays over the estimate until retention catches up; /diag shows it.
}

// estimatedBytesLocked is the memory estimate the budget is compared against.
func (s *Store) estimatedBytesLocked() int64 {
	var total int64
	for k, ser := range s.series {
		total += seriesBytes + int64(seriesKeyLen(k)) + int64(len(ser.samples))*sampleBytes
	}
	for k, ps := range s.probes {
		total += probeKeyBytes + int64(len(k.AgentID)+len(k.TargetID)+len(k.Kind))
		total += int64(len(ps.results)) * probeBytes
	}
	for k := range s.batchKeys {
		total += batchKeyBytes + int64(len(k.AgentID)+len(k.BootID))
	}
	return total
}

func seriesKeyLen(k SeriesKey) int {
	t := k.Target
	return len(k.AgentID) + len(k.Name) + len(t.Kind) + len(t.Namespace) +
		len(t.Pod) + len(t.PodUID) + len(t.Container) + len(t.Interface)
}

// lessSeries orders series keys by every field, so SeriesKeys is stable.
func lessSeries(a, b SeriesKey) bool {
	if a.AgentID != b.AgentID {
		return a.AgentID < b.AgentID
	}
	at, bt := a.Target, b.Target
	for _, p := range [][2]string{
		{at.Kind, bt.Kind},
		{at.Namespace, bt.Namespace},
		{at.Pod, bt.Pod},
		{at.PodUID, bt.PodUID},
		{at.Container, bt.Container},
		{at.Interface, bt.Interface},
		{a.Name, b.Name},
	} {
		if p[0] != p[1] {
			return p[0] < p[1]
		}
	}
	return false
}
