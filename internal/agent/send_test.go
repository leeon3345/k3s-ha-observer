package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/quick"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// testBackoff keeps the ADR-001 D3 retry schedule, whose first wait is a
// second, from dominating the test run time. The schedule itself is checked
// in TestDefaultBackoff.
func testBackoff(int) time.Duration { return time.Millisecond }

// stepClock is a clock that moves a fixed step on every reading. It makes
// queue_wait_ms deterministic without any sleeping: every call to Now is one
// step later than the last.
type stepClock struct {
	mu   sync.Mutex
	now  time.Time
	step time.Duration
}

func newStepClock(step time.Duration) *stepClock {
	return &stepClock{now: time.Now().UTC().Truncate(time.Second), step: step}
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(c.step)
	return c.now
}

// --- AC1: ring buffer invariants under arbitrary operation orders ---

// AC1: for any order of push, ack, retry and reject, (a) the held seq numbers
// are strictly increasing with no duplicates, (b) the number held never
// exceeds the capacity and the overwrite counter matches the model, and
// (c) nothing at or below an acked seq is ever held again.
func TestBufferInvariantsUnderArbitraryOperations(t *testing.T) {
	check := func(ops []uint8, capSeed uint8) bool {
		capacity := 1 + int(capSeed%8)
		b := newBuffer(capacity)
		wantOverwritten := uint64(0)
		acked := map[uint64]bool{}
		held := 0

		for _, op := range ops {
			switch op % 4 {
			case 0: // push
				seq := b.nextSeqValue()
				if held == capacity {
					wantOverwritten++
				} else {
					held++
				}
				b.push(entry{batch: wire.Batch{Seq: seq}})
			case 1: // ack the front
				if e, ok := b.front(); ok {
					b.remove(e.batch.Seq, true)
					acked[e.batch.Seq] = true
					held--
				}
			case 2: // retryable failure: nothing leaves the buffer
				b.front()
			case 3: // known input error: the front is discarded, not acked
				if e, ok := b.front(); ok {
					b.remove(e.batch.Seq, false)
					held--
				}
			}

			seqs := b.seqs()
			// (b)
			if len(seqs) > capacity {
				t.Errorf("holding %d entries, capacity %d", len(seqs), capacity)
				return false
			}
			if got := b.stats().overwritten; got != wantOverwritten {
				t.Errorf("overwritten = %d, want %d", got, wantOverwritten)
				return false
			}
			// (a)
			for i := 1; i < len(seqs); i++ {
				if seqs[i] <= seqs[i-1] {
					t.Errorf("seqs not strictly increasing: %v", seqs)
					return false
				}
			}
			// (c)
			ackedSeq := b.stats().ackedSeq
			for _, seq := range seqs {
				if seq <= ackedSeq {
					t.Errorf("seq %d is held although %d was acked", seq, ackedSeq)
					return false
				}
				if acked[seq] {
					t.Errorf("seq %d came back after it was acked", seq)
					return false
				}
			}
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 2000}); err != nil {
		t.Fatal(err)
	}
}

// A full ring overwrites the oldest entry, not the newest: the newest batch
// is the one the detection engine needs.
func TestFullBufferOverwritesTheOldest(t *testing.T) {
	b := newBuffer(3)
	for i := 0; i < 5; i++ {
		b.push(entry{batch: wire.Batch{Seq: b.nextSeqValue()}})
	}
	got := b.seqs()
	want := []uint64{3, 4, 5}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("seqs = %v, want %v", got, want)
	}
	if n := b.stats().overwritten; n != 2 {
		t.Fatalf("overwritten = %d, want 2", n)
	}
}

// remove only drops the entry it names. push may overwrite the entry the
// sender has in flight (ADR-001 D3), and the outcome of that abandoned batch
// must not drop the batch that took its place.
func TestRemoveIgnoresAnOverwrittenInFlightEntry(t *testing.T) {
	b := newBuffer(1)
	first := b.nextSeqValue()
	b.push(entry{batch: wire.Batch{Seq: first}})
	second := b.nextSeqValue()
	b.push(entry{batch: wire.Batch{Seq: second}})

	if b.remove(first, true) {
		t.Fatal("remove dropped an entry that was already overwritten")
	}
	if got := b.seqs(); len(got) != 1 || got[0] != second {
		t.Fatalf("seqs = %v, want [%d]", got, second)
	}
	if got := b.stats().ackedSeq; got != 0 {
		t.Fatalf("ackedSeq = %d, want 0: nothing was acked", got)
	}
}

// --- AC2: a Hub that answers 503 for a while and then recovers ---

// AC2: every buffered batch arrives in seq order once the Hub recovers, and
// the retried one carries a higher attempt and a longer queue_wait_ms on each
// try (ADR-006 D1).
func TestBufferedBatchesSurviveServiceUnavailable(t *testing.T) {
	const failFirst = 3

	var mu sync.Mutex
	type delivery struct {
		seq      uint64
		attempt  int
		waitMS   int64
		accepted bool
	}
	var got []delivery
	acked := map[uint64]bool{}
	var afterAck []uint64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b wire.Batch
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Errorf("decode: %v", err)
		}
		mu.Lock()
		if acked[b.Seq] {
			afterAck = append(afterAck, b.Seq)
		}
		accept := len(got) >= failFirst
		got = append(got, delivery{seq: b.Seq, attempt: b.Attempt, waitMS: b.QueueWaitMS, accepted: accept})
		if accept {
			acked[b.Seq] = true
		}
		mu.Unlock()

		if !accept {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("{\"error\":\"not ready\"}"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
	}))
	defer srv.Close()

	clock := newStepClock(100 * time.Millisecond)
	s := newSender(t, srv.URL, func(o *Options) {
		o.Now = clock.Now
		o.Backoff = testBackoff
		o.Timeout = 2 * time.Second
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Three batches are queued first, so the whole buffer has to drain in
	// order once the Hub comes back.
	for i := 0; i < 3; i++ {
		s.collectOnce(ctx)
	}
	done := make(chan struct{})
	go func() { defer close(done); s.runSender(ctx) }()

	// The wait is on the Agent's own ack, not on the Hub having replied: the
	// Hub writes its 200 before the sender has applied it, so stopping on the
	// reply would cut the last entry off mid-flight.
	waitFor(t, 5*time.Second, "all three batches acked", func() bool {
		return s.Status().AckedSeq == 3
	})
	cancel()
	s.buf.close()
	<-done

	mu.Lock()
	defer mu.Unlock()

	if len(afterAck) != 0 {
		t.Errorf("seqs %v were sent again after they were acked", afterAck)
	}
	// Accepted batches arrive in seq order: FIFO, one sender (ADR-001 D3).
	var order []uint64
	for _, d := range got {
		if d.accepted {
			order = append(order, d.seq)
		}
	}
	if fmt.Sprint(order) != fmt.Sprint([]uint64{1, 2, 3}) {
		t.Errorf("accepted seq order = %v, want [1 2 3]", order)
	}

	// The first batch was tried failFirst+1 times, with attempt and
	// queue_wait_ms rising on every try.
	var first []delivery
	for _, d := range got {
		if d.seq == 1 {
			first = append(first, d)
		}
	}
	if len(first) != failFirst+1 {
		t.Fatalf("seq 1 was delivered %d times, want %d", len(first), failFirst+1)
	}
	for i, d := range first {
		if d.attempt != i+1 {
			t.Errorf("seq 1 delivery %d: attempt = %d, want %d", i, d.attempt, i+1)
		}
		if i > 0 && d.waitMS <= first[i-1].waitMS {
			t.Errorf("seq 1 delivery %d: queue_wait_ms = %d, want more than %d",
				i, d.waitMS, first[i-1].waitMS)
		}
	}
	if first[0].waitMS <= 0 {
		t.Errorf("seq 1 first attempt: queue_wait_ms = %d, want a positive wait", first[0].waitMS)
	}

	st := s.Status()
	if st.State != StateConnected {
		t.Errorf("State = %q, want %q", st.State, StateConnected)
	}
	if st.AckedSeq != 3 {
		t.Errorf("AckedSeq = %d, want 3", st.AckedSeq)
	}
	if st.BufferLen != 0 {
		t.Errorf("BufferLen = %d, want 0", st.BufferLen)
	}
	if st.RejectedTotal != 0 {
		t.Errorf("RejectedTotal = %d, want 0: 503 is not a rejection", st.RejectedTotal)
	}
}

// --- AC3: 401 keeps the batch, 400 discards it ---

// AC3: a 401 does not discard the batch. The token file is read again on the
// next attempt, so replacing it makes the same seq go through
// (ADR-008 D5, ADR-001 변경 이력).
func TestAuthFailureKeepsTheBatchAndRereadsTheToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	writeFile(t, path, "stale-token")

	var mu sync.Mutex
	var seenSeq []uint64
	accepted := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b wire.Batch
		_ = json.NewDecoder(r.Body).Decode(&b)
		ok := r.Header.Get("Authorization") == "Bearer fresh-token"
		mu.Lock()
		seenSeq = append(seenSeq, b.Seq)
		if ok {
			accepted++
		}
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("{\"error\":\"unauthenticated\"}"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) {
		o.TokenPath = path
		o.Backoff = testBackoff
		o.Timeout = 2 * time.Second
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.collectOnce(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.runSender(ctx) }()

	waitFor(t, 5*time.Second, "the first 401", func() bool {
		return s.Status().AuthFailedTotal >= 1
	})
	if got := s.Status().State; got != StateAuthFailed {
		t.Errorf("State = %q, want %q", got, StateAuthFailed)
	}
	if got := s.Status().BufferLen; got != 1 {
		t.Fatalf("BufferLen = %d, want 1: a 401 must not discard the batch", got)
	}

	// kubelet rotates the projected token in place; this is that rotation.
	writeFile(t, path, "fresh-token")

	waitFor(t, 5*time.Second, "the batch to be accepted", func() bool {
		return s.Status().State == StateConnected
	})
	cancel()
	s.buf.close()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if accepted != 1 {
		t.Errorf("the Hub accepted %d batches, want 1", accepted)
	}
	for i, seq := range seenSeq {
		if seq != 1 {
			t.Errorf("delivery %d carried seq %d, want 1: the same batch is retried", i, seq)
		}
	}
	st := s.Status()
	if st.RejectedTotal != 0 {
		t.Errorf("RejectedTotal = %d, want 0: a 401 is not a known input error", st.RejectedTotal)
	}
	if st.AckedSeq != 1 {
		t.Errorf("AckedSeq = %d, want 1", st.AckedSeq)
	}
}

// AC3: a 400 discards the batch, records the counter and the seq, and does
// not block the next batch (ADR-001 D3).
func TestKnownInputErrorIsDiscardedAndFIFOKeepsMoving(t *testing.T) {
	for _, status := range []int{
		http.StatusBadRequest,            // 400
		http.StatusRequestEntityTooLarge, // 413
		http.StatusUnsupportedMediaType,  // 415
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var mu sync.Mutex
			var seen []uint64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b wire.Batch
				_ = json.NewDecoder(r.Body).Decode(&b)
				mu.Lock()
				seen = append(seen, b.Seq)
				first := len(seen) == 1
				mu.Unlock()
				if first {
					w.WriteHeader(status)
					_, _ = w.Write([]byte("{\"error\":\"invalid_seq\"}"))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
			}))
			defer srv.Close()

			s := newSender(t, srv.URL, func(o *Options) {
				o.Backoff = testBackoff
				o.Timeout = 2 * time.Second
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.collectOnce(ctx)
			s.collectOnce(ctx)
			done := make(chan struct{})
			go func() { defer close(done); s.runSender(ctx) }()

			waitFor(t, 5*time.Second, "the second batch to be acked", func() bool {
				return s.Status().AckedSeq == 2
			})
			cancel()
			s.buf.close()
			<-done

			mu.Lock()
			defer mu.Unlock()
			if fmt.Sprint(seen) != fmt.Sprint([]uint64{1, 2}) {
				t.Errorf("deliveries = %v, want [1 2]: seq 1 is discarded, not retried", seen)
			}
			st := s.Status()
			if st.RejectedTotal != 1 {
				t.Errorf("RejectedTotal = %d, want 1", st.RejectedTotal)
			}
			if st.LastRejectedSeq != 1 {
				t.Errorf("LastRejectedSeq = %d, want 1", st.LastRejectedSeq)
			}
			if st.BufferLen != 0 {
				t.Errorf("BufferLen = %d, want 0", st.BufferLen)
			}
		})
	}
}

// --- AC4: the size limit is applied before queueing ---

// AC4: an oversized batch is reduced before it enters the buffer, and the
// number of samples left out is written to dropped_metrics (TASK-004).
func TestOversizedBatchDropsMetricsBeforeQueueing(t *testing.T) {
	const samples = 200
	const limit = int64(4096)
	at := time.Now().UTC().Add(-time.Second)

	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.MaxBodyBytes = limit
		o.Metrics = func() ([]wire.MetricSample, *wire.MetricsError) {
			return nodeSamples(samples, at), nil
		}
	})
	s.collectOnce(context.Background())

	e, ok := s.buf.front()
	if !ok {
		t.Fatal("nothing was queued")
	}
	b := e.batch
	if len(b.Metrics) == 0 {
		t.Fatal("every metric was dropped, want as many as fit")
	}
	if len(b.Metrics) >= samples {
		t.Fatalf("Metrics = %d, want fewer than %d", len(b.Metrics), samples)
	}
	if want := samples - len(b.Metrics); b.DroppedMetrics != want {
		t.Errorf("DroppedMetrics = %d, want %d", b.DroppedMetrics, want)
	}
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if int64(len(body)) > limit {
		t.Errorf("queued body is %d bytes, over the %d byte limit", len(body), limit)
	}
	// One more sample would not have fitted, so the reduction is as small as
	// it can be.
	oversized := b
	oversized.Metrics = nodeSamples(samples, at)[:len(b.Metrics)+1]
	oversized.DroppedMetrics = b.DroppedMetrics - 1
	if fits(oversized, limit) {
		t.Error("one more sample would still have fitted: too much was dropped")
	}
	if err := b.Validate(time.Now(), time.Hour); err != nil {
		t.Errorf("the Hub would reject the reduced batch: %v", err)
	}
	if got := s.Status().DroppedMetricTotal; got != uint64(b.DroppedMetrics) {
		t.Errorf("DroppedMetricTotal = %d, want %d", got, b.DroppedMetrics)
	}
}

// Probes outrank metrics: they are only dropped when removing every metric
// is still not enough, and the envelope is queued either way because the
// transmission itself is the heartbeat (ADR-001 D3).
func TestProbesAreDroppedOnlyAfterEveryMetric(t *testing.T) {
	at := time.Now().UTC().Add(-time.Second)
	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.MaxBodyBytes = 700
		o.Metrics = func() ([]wire.MetricSample, *wire.MetricsError) {
			return nodeSamples(50, at), nil
		}
		o.Business = func() []wire.ProbeResult { return businessResults(50, at) }
	})
	s.collectOnce(context.Background())

	e, ok := s.buf.front()
	if !ok {
		t.Fatal("nothing was queued")
	}
	if len(e.batch.Metrics) != 0 {
		t.Errorf("Metrics = %d, want 0 before any probe is dropped", len(e.batch.Metrics))
	}
	if e.batch.DroppedMetrics != 50 {
		t.Errorf("DroppedMetrics = %d, want 50", e.batch.DroppedMetrics)
	}
	if len(e.batch.Probes) == 0 || len(e.batch.Probes) >= 50 {
		t.Errorf("Probes = %d, want some but not all 50", len(e.batch.Probes))
	}
	st := s.Status()
	if st.DroppedProbeTotal == 0 {
		t.Error("DroppedProbeTotal = 0, want the dropped probes counted")
	}
}

// A batch that already fits is left exactly as it was.
func TestFittingBatchIsNotTouched(t *testing.T) {
	at := time.Now().UTC().Add(-time.Second)
	b := wire.Batch{SchemaVersion: wire.SchemaVersion, Seq: 1, Metrics: nodeSamples(3, at)}
	got, cut := fitBatch(b, DefaultMaxBodyBytes)
	if cut != (trim{}) {
		t.Errorf("trim = %+v, want nothing dropped", cut)
	}
	if len(got.Metrics) != 3 || got.DroppedMetrics != 0 {
		t.Errorf("batch changed: Metrics = %d, DroppedMetrics = %d", len(got.Metrics), got.DroppedMetrics)
	}
}

// A batch that cannot be encoded is discarded rather than retried forever:
// no later attempt would encode it either, and holding the queue until the
// ring overwrote it would cost eleven good batches.
func TestUnencodableBatchIsDiscarded(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		requests++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) {
		o.Metrics = func() ([]wire.MetricSample, *wire.MetricsError) {
			bad := nodeSamples(1, time.Now().UTC().Add(-time.Second))
			bad[0].Value = math.Inf(1) // JSON has no representation for this
			return bad, nil
		}
	})
	drive(t, s)

	mu.Lock()
	got := requests
	mu.Unlock()
	if got != 0 {
		t.Errorf("the Hub received %d requests, want 0", got)
	}
	st := s.Status()
	if st.State != StateRejected {
		t.Errorf("State = %q, want %q", st.State, StateRejected)
	}
	if st.RejectedTotal != 1 || st.LastRejectedSeq != 1 {
		t.Errorf("RejectedTotal = %d, LastRejectedSeq = %d, want 1 and 1",
			st.RejectedTotal, st.LastRejectedSeq)
	}
	if st.BufferLen != 0 {
		t.Errorf("BufferLen = %d, want 0: FIFO must not be blocked", st.BufferLen)
	}
}

// AC1 (b) at the sender level: while the Hub is unreachable the buffer holds
// at most its capacity and counts what it overwrote (ADR-001 D3).
func TestBufferCapsAndCountsOverwritesDuringAnOutage(t *testing.T) {
	const capacity = 4
	const batches = 10
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) { o.BufferCapacity = capacity })
	for i := 0; i < batches; i++ {
		s.collectOnce(context.Background())
	}

	st := s.Status()
	if st.BufferLen != capacity {
		t.Errorf("BufferLen = %d, want %d", st.BufferLen, capacity)
	}
	if st.BufferCapacity != capacity {
		t.Errorf("BufferCapacity = %d, want %d", st.BufferCapacity, capacity)
	}
	if want := uint64(batches - capacity); st.OverwrittenTotal != want {
		t.Errorf("OverwrittenTotal = %d, want %d", st.OverwrittenTotal, want)
	}
	// The newest batches are the ones kept: they are what the detection
	// engine needs when the Hub comes back.
	seqs := s.buf.seqs()
	if fmt.Sprint(seqs) != fmt.Sprint([]uint64{7, 8, 9, 10}) {
		t.Errorf("held seqs = %v, want [7 8 9 10]", seqs)
	}
}

// --- AC6: the fixed-rate batch clock ---

// AC6: on a test clock the tick interval is exactly the configured one, a lap
// that takes 2 seconds does not push the next tick back, and the batch enters
// the buffer as soon as the lap returns (ADR-006 D1 판정 전제 1·3).
func TestFixedRateClockKeepsItsPhase(t *testing.T) {
	const interval = 5 * time.Second
	const agentID = "master-1"
	offset := offsetFor(agentID, interval)

	vc := newVClock()
	base := vc.Now()
	roundStart := make(chan time.Time, 4)
	release := make(chan struct{})

	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.AgentID = agentID
		o.Interval = interval
		o.Now = vc.Now
		o.After = vc.After
		o.NewTicker = vc.NewTicker
		o.Round = func(context.Context, []wire.Target) []wire.ProbeResult {
			roundStart <- vc.Now()
			<-release
			return nil
		}
	})
	// Round only runs with a target list, which normally arrives on a Hub
	// response (ADR-002 D5).
	s.targets.apply("t-1", []wire.Target{{
		ID: "online-boutique/frontend:80", Namespace: "online-boutique",
		Service: "frontend", ClusterIP: "10.43.12.7", Port: 80, Method: wire.ProbeMethodHTTP,
	}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.runBatches(ctx) }()

	if offset <= 0 {
		t.Fatalf("offset for %q is %v, want a positive start offset", agentID, offset)
	}
	vc.waitAfters(t, 1)
	vc.advance(offset)
	vc.waitTickers(t, 1)

	var starts []time.Time
	for lap := 0; lap < 3; lap++ {
		if lap > 0 {
			// The previous lap ended 2s into the interval; 3s more reaches
			// the next tick of a clock that never drifted.
			vc.advance(3 * time.Second)
		}
		start := receiveTime(t, roundStart, "a probe lap to start")
		starts = append(starts, start)

		// The lap takes two seconds (ADR-002 D4 연결·헬스 제한 시간).
		vc.advance(2 * time.Second)
		release <- struct{}{}

		wantSeq := uint64(lap + 1)
		waitFor(t, 2*time.Second, fmt.Sprintf("seq %d to be queued", wantSeq), func() bool {
			return s.buf.stats().len == lap+1
		})
		queued := lastQueued(t, s.buf)
		if want := start.Add(2 * time.Second); !queued.enqueuedAt.Equal(want) {
			t.Errorf("lap %d: queued at %v, want %v: the batch goes in right after the lap",
				lap, queued.enqueuedAt, want)
		}
		if queued.batch.Seq != wantSeq {
			t.Errorf("lap %d: Seq = %d, want %d", lap, queued.batch.Seq, wantSeq)
		}
		if queued.batch.ProbeStatus != wire.ProbeStatusOK {
			t.Errorf("lap %d: ProbeStatus = %q, want %q", lap, queued.batch.ProbeStatus, wire.ProbeStatusOK)
		}
	}
	cancel()
	<-done

	for i, got := range starts {
		want := base.Add(offset + time.Duration(i)*interval)
		if !got.Equal(want) {
			t.Errorf("lap %d started at %v, want %v", i, got, want)
		}
	}
	if n := vc.tickerCount(); n != 1 {
		t.Errorf("%d tickers were created, want 1: the schedule must not be re-armed per lap", n)
	}
}

// The start offset is inside the interval, stable for a node name and
// different for different nodes (ADR-002 D4).
func TestStartOffsetIsSpreadByNodeName(t *testing.T) {
	const interval = 5 * time.Second
	seen := map[time.Duration]string{}
	for _, name := range []string{"master-1", "master-2", "master-3"} {
		got := offsetFor(name, interval)
		if got < 0 || got >= interval {
			t.Errorf("offsetFor(%q) = %v, want inside [0, %v)", name, got, interval)
		}
		if again := offsetFor(name, interval); again != got {
			t.Errorf("offsetFor(%q) is not stable: %v then %v", name, got, again)
		}
		if other, ok := seen[got]; ok {
			t.Errorf("offsetFor(%q) collides with %q at %v", name, other, got)
		}
		seen[got] = name
	}
	if got := offsetFor("master-1", 0); got != 0 {
		t.Errorf("offsetFor with a zero interval = %v, want 0", got)
	}
}

// The default retry schedule is the bounded backoff of ADR-001 D3.
func TestDefaultBackoff(t *testing.T) {
	for attempt := 1; attempt <= 10; attempt++ {
		got := defaultBackoff(attempt)
		if got <= 0 || got > backoffMax {
			t.Errorf("defaultBackoff(%d) = %v, want inside (0, %v]", attempt, got, backoffMax)
		}
	}
	// Jitter is subtracted from the step, so each wait stays in the quarter
	// below its nominal value.
	for _, tc := range []struct {
		attempt int
		nominal time.Duration
	}{
		{1, time.Second}, {2, 2 * time.Second}, {3, 4 * time.Second}, {4, backoffMax},
	} {
		got := defaultBackoff(tc.attempt)
		if got > tc.nominal || got < tc.nominal-tc.nominal/4 {
			t.Errorf("defaultBackoff(%d) = %v, want within 25%% below %v", tc.attempt, got, tc.nominal)
		}
	}
}

// --- batch contents and the probe target list ---

// With a Round function but no target list the Agent probes nothing and says
// so, rather than reporting a healthy or an empty result (ADR-002 D5).
func TestNoTargetListReportsNoTargets(t *testing.T) {
	called := false
	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.Round = func(context.Context, []wire.Target) []wire.ProbeResult {
			called = true
			return nil
		}
	})
	s.collectOnce(context.Background())

	e, _ := s.buf.front()
	if called {
		t.Error("Round was called without a target list")
	}
	if e.batch.ProbeStatus != wire.ProbeStatusNoTargets {
		t.Errorf("ProbeStatus = %q, want %q", e.batch.ProbeStatus, wire.ProbeStatusNoTargets)
	}
}

// With none of the three functions set the batch is the TASK-001 heartbeat.
func TestHeartbeatOnlyWhenNoFunctionsAreSet(t *testing.T) {
	s := newSender(t, "http://hub:8080")
	s.collectOnce(context.Background())
	e, _ := s.buf.front()
	if len(e.batch.Metrics) != 0 || len(e.batch.Probes) != 0 ||
		e.batch.MetricsError != nil || e.batch.ProbeStatus != "" {
		t.Errorf("batch is not a bare heartbeat: %+v", e.batch)
	}
	if err := e.batch.Validate(time.Now(), time.Hour); err != nil {
		t.Errorf("the Hub would reject the heartbeat: %v", err)
	}
}

// The batch folds the probe lap, the business call and the metric snapshot
// into one envelope (Scope 1).
func TestBatchFoldsRoundMetricsAndBusiness(t *testing.T) {
	at := time.Now().UTC().Add(-time.Second)
	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.Round = func(_ context.Context, targets []wire.Target) []wire.ProbeResult {
			if len(targets) != 1 {
				t.Errorf("Round got %d targets, want 1", len(targets))
			}
			return probeResults(2, at)
		}
		o.Business = func() []wire.ProbeResult { return businessResults(1, at) }
		o.Metrics = func() ([]wire.MetricSample, *wire.MetricsError) {
			return nodeSamples(3, at), nil
		}
	})
	s.targets.apply("t-9", []wire.Target{{ID: "online-boutique/frontend:80", Port: 80}})
	s.collectOnce(context.Background())

	e, _ := s.buf.front()
	if len(e.batch.Probes) != 3 {
		t.Errorf("Probes = %d, want 3 (2 from the lap, 1 business)", len(e.batch.Probes))
	}
	if len(e.batch.Metrics) != 3 {
		t.Errorf("Metrics = %d, want 3", len(e.batch.Metrics))
	}
	if e.batch.ProbeStatus != wire.ProbeStatusOK {
		t.Errorf("ProbeStatus = %q, want %q", e.batch.ProbeStatus, wire.ProbeStatusOK)
	}
	if err := e.batch.Validate(time.Now(), time.Hour); err != nil {
		t.Errorf("the Hub would reject the batch: %v", err)
	}
}

// A metric collection failure travels with the batch instead of stopping it
// (ADR-003 D5).
func TestMetricsErrorTravelsWithTheBatch(t *testing.T) {
	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.Metrics = func() ([]wire.MetricSample, *wire.MetricsError) {
			return nil, &wire.MetricsError{Kind: wire.MetricsErrorKubeletTimeout, Detail: "deadline"}
		}
	})
	s.collectOnce(context.Background())
	e, _ := s.buf.front()
	if e.batch.MetricsError == nil || e.batch.MetricsError.Kind != wire.MetricsErrorKubeletTimeout {
		t.Fatalf("MetricsError = %+v", e.batch.MetricsError)
	}
	if err := e.batch.Validate(time.Now(), time.Hour); err != nil {
		t.Errorf("the Hub would reject the batch: %v", err)
	}
}

// Scope 5: the list from a 200 response is kept, exported through Targets,
// and reported on the next batch. A response that carries only a version
// means the Agent already has the current list and must not clear it
// (ADR-002 D5).
func TestTargetListIsKeptAndReportedBack(t *testing.T) {
	list := []wire.Target{{
		ID: "online-boutique/frontend:80", Namespace: "online-boutique",
		Service: "frontend", ClusterIP: "10.43.12.7", Port: 80, Method: wire.ProbeMethodHTTP,
	}}
	var mu sync.Mutex
	var reported []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b wire.Batch
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		n := len(reported)
		reported = append(reported, b.TargetsVersion)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		resp := wire.Response{Result: wire.ResultApplied, TargetsVersion: "t-7"}
		if n == 0 {
			resp.Targets = list
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	s := newSender(t, srv.URL)
	drive(t, s)

	version, got := s.Targets()
	if version != "t-7" || len(got) != 1 || got[0].ID != list[0].ID {
		t.Fatalf("Targets() = %q, %+v", version, got)
	}

	// The second batch reports the version, and the Hub answers without the
	// list; the Agent keeps it.
	drive(t, s)
	version, got = s.Targets()
	if version != "t-7" || len(got) != 1 {
		t.Fatalf("after a version-only response Targets() = %q, %+v", version, got)
	}
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(reported) != fmt.Sprint([]string{"", "t-7"}) {
		t.Errorf("reported versions = %v, want [\"\" \"t-7\"]", reported)
	}
	if st := s.Status(); st.TargetsVersion != "t-7" || st.TargetCount != 1 {
		t.Errorf("/diag shows version %q and %d targets", st.TargetsVersion, st.TargetCount)
	}
}

// A response that carries a new version but no list must change nothing. The
// Agent would otherwise report a version it has no list for, and the Hub,
// seeing its own version echoed back, would never send the list again
// (ADR-002 D5).
func TestVersionWithoutAListChangesNothing(t *testing.T) {
	list := []wire.Target{{ID: "online-boutique/frontend:80", Port: 80}}
	st := &targetStore{}
	st.apply("v1", list)

	st.apply("v2", nil)

	version, got := st.get()
	if version != "v1" {
		t.Errorf("version = %q, want it to stay v1: v2 arrived without a list", version)
	}
	if len(got) != 1 || got[0].ID != list[0].ID {
		t.Errorf("list = %+v, want the v1 list kept", got)
	}

	// An empty (not nil) list is a real answer: the Hub has no targets.
	st.apply("v3", []wire.Target{})
	version, got = st.get()
	if version != "v3" || len(got) != 0 {
		t.Errorf("version = %q, list = %+v, want v3 and no targets", version, got)
	}
}

// An unusable targets_version is dropped along with the list that came with
// it: the Agent would otherwise echo it on /diag and send it back, where the
// Hub would reject the batch.
func TestUnusableTargetsVersionIsIgnored(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{
			Result:         wire.ResultApplied,
			TargetsVersion: "t 7\n<script>",
			Targets:        []wire.Target{{ID: "x", Port: 1}},
		})
	}))
	defer srv.Close()

	s := newSender(t, srv.URL)
	drive(t, s)

	version, got := s.Targets()
	if version != "" || got != nil {
		t.Fatalf("Targets() = %q, %+v, want nothing kept", version, got)
	}
}

// A probe lap that overruns must not stop the heartbeat: the lap is cut off
// at RoundTimeout and the batch is queued with whatever the lap produced.
// Without the bound, a prober that never returns would make the Hub declare
// this node Unreachable over what is really a probe fault (ADR-005 D1).
func TestStuckProbeLapDoesNotStopTheHeartbeat(t *testing.T) {
	var mu sync.Mutex
	var deadlineSet bool
	partial := probeResults(1, time.Now().UTC().Add(-time.Second))

	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.RoundTimeout = 20 * time.Millisecond
		o.Round = func(ctx context.Context, _ []wire.Target) []wire.ProbeResult {
			_, ok := ctx.Deadline()
			mu.Lock()
			deadlineSet = ok
			mu.Unlock()
			// A prober that honours its context: it waits, then hands back
			// what it has (the TASK-006 contract on Options.Round).
			<-ctx.Done()
			return partial
		}
	})
	s.targets.apply("t-1", []wire.Target{{ID: "online-boutique/frontend:80", Port: 80}})

	done := make(chan struct{})
	go func() { defer close(done); s.collectOnce(context.Background()) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collectOnce did not return: the lap was not bounded")
	}

	mu.Lock()
	gotDeadline := deadlineSet
	mu.Unlock()
	if !gotDeadline {
		t.Error("Round was called without a deadline")
	}
	e, ok := s.buf.front()
	if !ok {
		t.Fatal("no batch was queued after the lap was cut off")
	}
	if len(e.batch.Probes) != 1 {
		t.Errorf("Probes = %d, want the 1 partial result the lap returned", len(e.batch.Probes))
	}
	if e.batch.ProbeStatus != wire.ProbeStatusOK {
		t.Errorf("ProbeStatus = %q, want %q", e.batch.ProbeStatus, wire.ProbeStatusOK)
	}
	if err := e.batch.Validate(time.Now(), time.Hour); err != nil {
		t.Errorf("the Hub would reject the batch: %v", err)
	}
}

// The lap deadline does not outlive the run context: cancelling the Agent
// cancels the lap too.
func TestRoundContextFollowsTheRunContext(t *testing.T) {
	s := newSender(t, "http://hub:8080", func(o *Options) {
		o.Round = func(ctx context.Context, _ []wire.Target) []wire.ProbeResult {
			<-ctx.Done()
			return nil
		}
	})
	s.targets.apply("t-1", []wire.Target{{ID: "online-boutique/frontend:80", Port: 80}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.collectOnce(ctx) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collectOnce ignored the cancelled run context")
	}
}

// The default lap bound is the ADR-002 D4 probe limit plus margin, and it
// stays under the batch interval so a stuck lap costs one tick at most.
func TestDefaultRoundTimeoutFitsInsideTheInterval(t *testing.T) {
	if DefaultRoundTimeout < 2*time.Second {
		t.Errorf("DefaultRoundTimeout = %v, want at least the 2s probe limit", DefaultRoundTimeout)
	}
	if DefaultRoundTimeout >= defaultInterval {
		t.Errorf("DefaultRoundTimeout = %v, want below the %v interval", DefaultRoundTimeout, defaultInterval)
	}
	s := newSender(t, "http://hub:8080")
	if s.roundTimeout != DefaultRoundTimeout {
		t.Errorf("roundTimeout = %v, want %v", s.roundTimeout, DefaultRoundTimeout)
	}
}

// --- AC5: the Hub token reaches the header and nothing else ---

// Scope 4: the token file is read on every request and sent as a Bearer
// header, and its value appears neither in the log nor on /diag.
func TestTokenIsSentPerRequestAndNeverLeaks(t *testing.T) {
	const secret = "eyJhbGciOiJSUzI1NiJ9.SECRETTOKENVALUE.sig"
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	writeFile(t, path, secret+"\n")

	var mu sync.Mutex
	var headers []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		headers = append(headers, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
	}))
	defer srv.Close()

	var logBuf syncWriter
	s := newSender(t, srv.URL, func(o *Options) {
		o.TokenPath = path
		o.Logger = slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	drive(t, s)
	// Rotating the file changes what the next request sends, which is what
	// "read it per request" means (ADR-008 D5).
	writeFile(t, path, "second-token")
	drive(t, s)

	mu.Lock()
	got := append([]string(nil), headers...)
	mu.Unlock()
	want := []string{"Bearer " + secret, "Bearer second-token"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Authorization headers = %v, want %v", got, want)
	}

	view, err := json.Marshal(s.Status().View())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	for _, leak := range []string{secret, "second-token", "SECRETTOKENVALUE"} {
		if strings.Contains(string(view), leak) {
			t.Errorf("/diag leaks %q: %s", leak, view)
		}
		if strings.Contains(logBuf.String(), leak) {
			t.Errorf("the log leaks %q: %s", leak, logBuf.String())
		}
	}
}

// With no token path configured no Authorization header is sent: that is the
// development case of a Hub running without authentication (Scope 4).
func TestNoTokenPathSendsNoAuthorizationHeader(t *testing.T) {
	var mu sync.Mutex
	header := "unset"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		header = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire.Response{Result: wire.ResultApplied})
	}))
	defer srv.Close()

	s := newSender(t, srv.URL)
	drive(t, s)

	mu.Lock()
	defer mu.Unlock()
	if header != "" {
		t.Errorf("Authorization = %q, want no header", header)
	}
}

// An unreadable token file does not send the batch unauthenticated and does
// not discard it. The recorded message says what went wrong without naming
// the token (Scope 4).
func TestUnreadableTokenFileKeepsTheBatchQueued(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) {
		o.TokenPath = filepath.Join(t.TempDir(), "missing")
	})
	drive(t, s)

	mu.Lock()
	got := requests
	mu.Unlock()
	if got != 0 {
		t.Errorf("the Hub received %d requests, want 0: no batch goes out unauthenticated", got)
	}
	st := s.Status()
	if st.State != StateDisconnected || st.LastErrorKind != ErrorKindToken {
		t.Errorf("State = %q, LastErrorKind = %q", st.State, st.LastErrorKind)
	}
	if st.BufferLen != 1 {
		t.Errorf("BufferLen = %d, want 1: the batch must stay queued", st.BufferLen)
	}
}

func TestReadTokenRejectsUnusableFiles(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, content string }{
		{"empty", ""},
		{"blank", "   \n"},
		{"two lines", "first\nsecond\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name)
			writeFile(t, path, tc.content)
			s := newSender(t, "http://hub:8080", func(o *Options) { o.TokenPath = path })
			if _, err := s.readToken(); err == nil {
				t.Fatal("readToken accepted the file")
			}
		})
	}
}

// --- /diag ---

// Scope 6: the buffer, the counters, the retry flag, the last attempt and the
// target list version are all on /diag, and the TASK-001 members are still
// there.
func TestStatusViewCarriesTheSendPathCounters(t *testing.T) {
	s := newSender(t, "http://hub:8080", func(o *Options) { o.BufferCapacity = 4 })
	s.collectOnce(context.Background())

	raw, err := json.Marshal(s.Status().View())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	for _, key := range []string{
		"state", "last_attempt_at", "last_success_at", "last_seq", "last_result",
		"not_applied_total", "consecutive_failures", "last_error_kind", "last_error",
		"buffer_len", "buffer_capacity", "overwritten_total", "rejected_total",
		"auth_failed_total", "last_rejected_seq", "retrying", "last_attempt",
		"last_queue_wait_ms", "acked_seq", "targets_version", "target_count",
		"dropped_metrics_total", "dropped_probes_total",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("/diag has no %q member: %s", key, raw)
		}
	}
	if got["buffer_capacity"] != float64(4) {
		t.Errorf("buffer_capacity = %v, want 4", got["buffer_capacity"])
	}
	if got["buffer_len"] != float64(1) {
		t.Errorf("buffer_len = %v, want 1", got["buffer_len"])
	}
}

// --- helpers ---

type syncWriter struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *syncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s) = %v", path, err)
	}
}

func waitFor(t *testing.T, within time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
		time.Sleep(time.Millisecond)
	}
}

func receiveTime(t *testing.T, ch <-chan time.Time, what string) time.Time {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return time.Time{}
	}
}

// lastQueued returns the newest entry in the buffer.
func lastQueued(t *testing.T, b *buffer) entry {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 {
		t.Fatal("the buffer is empty")
	}
	return b.items[(b.head+b.n-1)%len(b.items)]
}

func nodeSamples(n int, at time.Time) []wire.MetricSample {
	out := make([]wire.MetricSample, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, wire.MetricSample{
			Target:     wire.MetricTarget{Kind: wire.MetricTargetNode},
			Name:       wire.MetricCPUUsageRatio,
			Value:      float64(i%100) / 100,
			ObservedAt: at,
		})
	}
	return out
}

// businessResults are business call results. A kind other than connect
// reports response_ms and leaves connect_ms at zero, which is what keeps a
// connect time and a response time apart (ADR-006 D3, wire probe validation).
func businessResults(n int, at time.Time) []wire.ProbeResult {
	out := make([]wire.ProbeResult, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, wire.ProbeResult{
			TargetID:   "online-boutique/frontend:80",
			Kind:       wire.ProbeKindBusiness,
			ObservedAt: at,
			ResponseMS: float64(i%10) + 1,
			Outcome:    wire.ProbeOutcomeOK,
			HTTPStatus: http.StatusOK,
		})
	}
	return out
}

func probeResults(n int, at time.Time) []wire.ProbeResult {
	out := make([]wire.ProbeResult, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, wire.ProbeResult{
			TargetID:   "online-boutique/frontend:80",
			Kind:       wire.ProbeKindConnect,
			ObservedAt: at,
			ConnectMS:  float64(i%10) + 1,
			Outcome:    wire.ProbeOutcomeOK,
		})
	}
	return out
}

// --- virtual clock (AC6) ---

// vclock is a clock that only moves when the test says so. It supplies
// Options.Now, Options.After and Options.NewTicker, so the fixed-rate test
// needs no sleeping and sees exact tick times.
//
// NewTicker fires on absolute multiples of the period from the moment it was
// created, and delivers into a channel of capacity one: that is time.Ticker's
// behaviour, where a slow consumer loses ticks rather than moving the phase.
type vclock struct {
	mu      sync.Mutex
	now     time.Time
	tickers []*vticker
	afters  []*vafter
	created int
}

type vticker struct {
	period time.Duration
	next   time.Time
	ch     chan time.Time
}

type vafter struct {
	at time.Time
	ch chan time.Time
}

func newVClock() *vclock {
	return &vclock{now: time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)}
}

func (c *vclock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *vclock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := &vafter{at: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.afters = append(c.afters, a)
	return a.ch
}

func (c *vclock) NewTicker(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tk := &vticker{period: d, next: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.tickers = append(c.tickers, tk)
	c.created++
	return tk.ch, func() {}
}

// advance moves the clock forward and fires whatever falls due.
func (c *vclock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	target := c.now.Add(d)
	for {
		next, ok := c.nextDueLocked(target)
		if !ok {
			break
		}
		c.now = next
		c.fireDueLocked()
	}
	c.now = target
	c.fireDueLocked()
}

func (c *vclock) nextDueLocked(target time.Time) (time.Time, bool) {
	var best time.Time
	found := false
	consider := func(at time.Time) {
		if at.After(c.now) && !at.After(target) && (!found || at.Before(best)) {
			best, found = at, true
		}
	}
	for _, tk := range c.tickers {
		consider(tk.next)
	}
	for _, a := range c.afters {
		if a.ch != nil {
			consider(a.at)
		}
	}
	return best, found
}

func (c *vclock) fireDueLocked() {
	for _, tk := range c.tickers {
		for !tk.next.After(c.now) {
			select {
			case tk.ch <- tk.next:
			default: // a tick the consumer did not take, as time.Ticker drops it
			}
			tk.next = tk.next.Add(tk.period)
		}
	}
	for _, a := range c.afters {
		if a.ch != nil && !a.at.After(c.now) {
			a.ch <- a.at
			a.ch = nil
		}
	}
}

func (c *vclock) tickerCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.created
}

func (c *vclock) waitAfters(t *testing.T, n int) {
	t.Helper()
	waitFor(t, 5*time.Second, fmt.Sprintf("%d After registrations", n), func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.afters) >= n
	})
}

func (c *vclock) waitTickers(t *testing.T, n int) {
	t.Helper()
	waitFor(t, 5*time.Second, fmt.Sprintf("%d tickers", n), func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.created >= n
	})
}
