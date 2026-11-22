package hub

import (
	"sync/atomic"

	"github.com/leeon3345/k3s-ha-observer/internal/collector"
)

// DefaultFeedCapacity bounds the queue between the receive path and the
// detection engine. Three Agents send one batch per five seconds, and after a
// Hub outage each of them replays at most its 12-batch ring at once, so a
// thousand entries is far more than the working set; the bound is there so a
// stuck engine can never grow the Hub's memory (ADR-001 D1).
const DefaultFeedCapacity = 1024

// feed carries accepted batches from the collector to the engine loop. The
// receive path calls offer from every request goroutine and must never wait
// for the engine, so offer does not block: a full queue drops the batch and
// counts it (TASK-012 Scope 3, AC4).
//
// A dropped batch is a heartbeat the engine never sees. It is the receive
// path that matters more than one heartbeat: the Agent got its 200 and the
// samples are in the store already. The counter is on /diag and the
// dashboard says so, which is the "visible failure" ADR-001 D1 asks for.
type feed struct {
	ch      chan collector.BatchEvent
	dropped atomic.Uint64
	offered atomic.Uint64
}

func newFeed(capacity int) *feed {
	if capacity <= 0 {
		capacity = DefaultFeedCapacity
	}
	return &feed{ch: make(chan collector.BatchEvent, capacity)}
}

// offer queues one event without blocking.
func (f *feed) offer(e collector.BatchEvent) {
	select {
	case f.ch <- e:
		f.offered.Add(1)
	default:
		f.dropped.Add(1)
	}
}

// drain returns everything queued right now, in arrival order, without
// waiting for more.
func (f *feed) drain() []collector.BatchEvent {
	var out []collector.BatchEvent
	for {
		select {
		case e := <-f.ch:
			out = append(out, e)
		default:
			return out
		}
	}
}

// feedStats is the queue state shown on /diag.
type feedStats struct {
	Capacity     int    `json:"capacity"`
	Queued       int    `json:"queued"`
	OfferedTotal uint64 `json:"offered_total"`
	DroppedTotal uint64 `json:"dropped_total"`
}

func (f *feed) stats() feedStats {
	return feedStats{
		Capacity:     cap(f.ch),
		Queued:       len(f.ch),
		OfferedTotal: f.offered.Load(),
		DroppedTotal: f.dropped.Load(),
	}
}
