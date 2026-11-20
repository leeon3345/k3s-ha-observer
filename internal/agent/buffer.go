package agent

import (
	"context"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// DefaultBufferCapacity is the ring buffer size from ADR-001 (승인 항목 3):
// twelve batches, one minute of five second intervals.
const DefaultBufferCapacity = 12

// entry is one buffered batch. The batch is kept as a value rather than as
// encoded bytes because attempt and queue_wait_ms are filled in just before
// every attempt, so the body differs between attempts (ADR-006 D1).
type entry struct {
	batch wire.Batch
	// enqueuedAt is a reading of the Agent monotonic clock taken when the
	// batch entered the buffer. queue_wait_ms is the difference between this
	// and the send time, so no cross-node clock comparison enters the late
	// batch decision (ADR-006 D1).
	enqueuedAt time.Time
	// attempt counts the sends made of this batch, 1 after the first.
	attempt int
}

// buffer is the Agent ring buffer: a fixed-capacity FIFO queue of batches
// waiting for an Ack. One producer (the batch loop) pushes and one consumer
// (the sender) acks or drops the front, so ADR-001 D3's single sender and
// FIFO order are properties of this type.
//
// When it is full, push overwrites the oldest entry and counts it. That may
// be the entry the sender currently has in flight: ADR-001 D3 allows exactly
// that ("전송 중 덮어써진 뒤 성공한 항목 때문에 카운터는 실제 유실보다 클 수
// 있다"), and it is what keeps the queue moving when the front entry can
// neither be delivered nor be discarded as a known input error.
type buffer struct {
	mu   sync.Mutex
	cond *sync.Cond

	items []entry
	head  int // index of the oldest entry
	n     int // number of entries held

	// nextSeq is the seq the next batch gets. seq increases within the boot
	// and is handed out in push order, so the order in the buffer is the
	// order of the seq numbers (ADR-001 D3).
	nextSeq uint64
	// ackedSeq is the highest seq the Hub has acked. Nothing at or below it
	// is ever in the buffer again (AC1 c).
	ackedSeq uint64

	overwritten uint64
	closed      bool
}

func newBuffer(capacity int) *buffer {
	if capacity <= 0 {
		capacity = DefaultBufferCapacity
	}
	b := &buffer{items: make([]entry, capacity)}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// capacity returns the configured ring size.
func (b *buffer) capacity() int { return len(b.items) }

// nextSeqValue reserves and returns the seq for the batch being built. The
// batch loop is the only producer, so the numbers are pushed in the order
// they were handed out.
func (b *buffer) nextSeqValue() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSeq++
	return b.nextSeq
}

// push appends e, overwriting the oldest entry when the ring is full, and
// wakes the sender. It reports how many entries this call overwrote (0 or 1).
func (b *buffer) push(e entry) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	dropped := 0
	if b.n == len(b.items) {
		b.items[b.head] = entry{}
		b.head = (b.head + 1) % len(b.items)
		b.n--
		b.overwritten++
		dropped = 1
	}
	b.items[(b.head+b.n)%len(b.items)] = e
	b.n++
	b.cond.Broadcast()
	return dropped
}

// front returns a copy of the oldest entry without counting an attempt.
func (b *buffer) front() (entry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frontLocked()
}

func (b *buffer) frontLocked() (entry, bool) {
	if b.n == 0 {
		return entry{}, false
	}
	return b.items[b.head], true
}

// takeFront blocks until the buffer holds an entry, the buffer is closed or
// ctx is cancelled, then returns a copy of the oldest one. It bumps that
// entry's attempt count first, so the number the caller sends is the one the
// buffer holds and a retry of the same batch reports a higher one
// (ADR-006 D1).
func (b *buffer) takeFront(ctx context.Context) (entry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.n == 0 && !b.closed {
		b.cond.Wait()
	}
	if b.n == 0 || ctx.Err() != nil {
		return entry{}, false
	}
	b.items[b.head].attempt++
	return b.items[b.head], true
}

// close wakes every waiter so Run can return on cancellation.
func (b *buffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.cond.Broadcast()
}

// remove drops the front entry if it is still the one carrying seq, and
// reports whether it did. The guard matters because push may have overwritten
// the in-flight entry while it was being sent; without it, the outcome of an
// abandoned batch would drop somebody else's.
func (b *buffer) remove(seq uint64, acked bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.frontLocked()
	if !ok || e.batch.Seq != seq {
		return false
	}
	b.items[b.head] = entry{}
	b.head = (b.head + 1) % len(b.items)
	b.n--
	if acked && seq > b.ackedSeq {
		b.ackedSeq = seq
	}
	return true
}

// bufferStats is what GET /diag reports about the buffer (Scope 6).
type bufferStats struct {
	len         int
	capacity    int
	overwritten uint64
	ackedSeq    uint64
}

func (b *buffer) stats() bufferStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bufferStats{
		len:         b.n,
		capacity:    len(b.items),
		overwritten: b.overwritten,
		ackedSeq:    b.ackedSeq,
	}
}

// seqs returns the held seq numbers from oldest to newest. Only the property
// test uses it, to check the AC1 invariants.
func (b *buffer) seqs() []uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]uint64, 0, b.n)
	for i := 0; i < b.n; i++ {
		out = append(out, b.items[(b.head+i)%len(b.items)].batch.Seq)
	}
	return out
}
