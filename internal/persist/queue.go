package persist

import (
	"fmt"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// Event reasons and types the Store makes itself. They are K4 observer events
// (ADR-007 D1) and need no change to the engine.
const (
	// ReasonObserverStart is the OBSERVER_START event of ADR-007 D5, with the
	// previous instance and its last committed_at in the detail.
	ReasonObserverStart = "observer_start"
	// ReasonObserverRestart names the step an incident that was open across a
	// restart gets (ADR-007 D5): the observation gap, in the detail.
	ReasonObserverRestart = "observer_restart"
	// ReasonStorageDegraded records a stretch in which writes failed.
	ReasonStorageDegraded = "storage_degraded"
	// ReasonQueueOverflow records events dropped from the write queue.
	ReasonQueueOverflow = "persist_queue_overflow"

	// typeObserverRestart is the Event.Type of an observer_restart step, used
	// only inside the Store.
	typeObserverRestart = "incident_observer_restart"
)

type recKind int

const (
	recTransition recKind = iota // an incident step: incidents + incident_transitions
	recState                     // a target state transition: targets_state + observer_events
	recObserver                  // an observer event: observer_events
)

// rec is one event with the number it is stored under. The number is given
// before the first attempt and never changes, which is what makes a repeated
// write a no-op (ADR-007 D3-3).
type rec struct {
	kind recKind
	ev   engine.Event
	seq  int64 // transition_seq for recTransition, event_seq otherwise
}

// item is what one Enqueue call made: the events of one Step, written in one
// transaction.
type item struct {
	recs     []rec
	snaps    map[string]engine.Incident
	attempts int
}

func (it *item) events() int { return len(it.recs) }

// Enqueue queues the events of one Step for writing and returns at once; it
// never waits for the database (TASK-015 Scope 2). Wire it to the Hub's
// OnEvents. Over QueueLimit the oldest queued events are dropped, noted in K4
// and the log.
//
// snaps are the incidents the events concern, as the engine holds them (the
// state after the Step for an open incident, before it for one that closed).
// The events say what changed but not the whole incident (the first signal,
// the links to a node incident, the severity history); a snapshot supplies
// that, and Restore needs it to give the engine back what it had. Without a
// snapshot the row is built from the events alone.
func (s *Store) Enqueue(events []engine.Event, snaps ...engine.Incident) {
	if s == nil || s.disabled || len(events) == 0 {
		return
	}
	it := &item{snaps: make(map[string]engine.Incident, len(snaps))}
	for _, sn := range snaps {
		it.snaps[sn.ID] = sn
	}
	s.mu.Lock()
	for _, ev := range events {
		s.addRecLocked(it, ev)
	}
	if len(it.recs) > 0 {
		s.pushLocked(it)
	}
	s.mu.Unlock()
	s.signal()
}

// enqueueInternal queues events the Store made itself.
func (s *Store) enqueueInternal(events ...engine.Event) {
	if s.disabled {
		return
	}
	s.mu.Lock()
	it := &item{}
	for _, ev := range events {
		s.addRecLocked(it, ev)
	}
	if len(it.recs) > 0 {
		s.pushLocked(it)
	}
	s.mu.Unlock()
	s.signal()
}

func (s *Store) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// addRecLocked numbers one event and adds it to it. s.mu is held.
func (s *Store) addRecLocked(it *item, ev engine.Event) {
	switch ev.Type {
	case engine.EventIncidentOpened, engine.EventIncidentUpdated, engine.EventIncidentClosed, typeObserverRestart:
		if ev.IncidentID == "" {
			return
		}
		s.transSeq[ev.IncidentID]++
		it.recs = append(it.recs, rec{kind: recTransition, ev: ev, seq: int64(s.transSeq[ev.IncidentID])})
	case engine.EventStateTransition:
		s.eventSeq++
		it.recs = append(it.recs, rec{kind: recState, ev: ev, seq: s.eventSeq})
	case engine.EventObserver:
		s.eventSeq++
		it.recs = append(it.recs, rec{kind: recObserver, ev: ev, seq: s.eventSeq})
	}
}

// pushLocked appends an item and enforces the queue limit. s.mu is held.
func (s *Store) pushLocked(it *item) {
	s.queue = append(s.queue, it)
	s.queued += it.events()

	// The item being written stays at the head and is not dropped under it.
	first := 0
	if s.inflight != nil && len(s.queue) > 0 && s.queue[0] == s.inflight {
		first = 1
	}
	var dropped int
	var oldest time.Time
	for s.queued > s.opts.QueueLimit && len(s.queue) > first+1 {
		d := s.queue[first]
		if oldest.IsZero() && len(d.recs) > 0 {
			oldest = d.recs[0].ev.At
		}
		s.queue = append(s.queue[:first], s.queue[first+1:]...)
		s.queued -= d.events()
		dropped += d.events()
	}
	if dropped == 0 {
		return
	}
	s.st.Dropped += uint64(dropped)
	s.log.Warn("write queue over its limit: oldest events dropped",
		"dropped", dropped, "limit", s.opts.QueueLimit, "queued", s.queued)
	notice := &item{}
	s.addRecLocked(notice, engine.Event{
		At:     s.opts.Now().UTC(),
		Type:   engine.EventObserver,
		Kind:   engine.KindObserver,
		Reason: ReasonQueueOverflow,
		Detail: fmt.Sprintf("dropped %d queued events (oldest received %s): the database was not keeping up (limit %d)",
			dropped, oldest.UTC().Format(time.RFC3339), s.opts.QueueLimit),
	})
	s.queue = append(s.queue, notice)
	s.queued += notice.events()
}

// head returns the next item to write and marks it in flight.
func (s *Store) head() *item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) == 0 {
		s.inflight = nil
		return nil
	}
	s.inflight = s.queue[0]
	return s.inflight
}

// finish removes a written (or given up) item from the queue.
func (s *Store) finish(it *item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) > 0 && s.queue[0] == it {
		s.queue = s.queue[1:]
		s.queued -= it.events()
	} else {
		// It was dropped while in flight; take it out wherever it is.
		for i, q := range s.queue {
			if q == it {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				s.queued -= it.events()
				break
			}
		}
	}
	s.inflight = nil
}

// describe is a one-line summary of an item for logs. It names counts and
// incident IDs, never evidence text.
func (it *item) describe() string {
	var ids []string
	seen := map[string]bool{}
	for _, r := range it.recs {
		if r.kind == recTransition && !seen[r.ev.IncidentID] {
			seen[r.ev.IncidentID] = true
			ids = append(ids, r.ev.IncidentID)
		}
	}
	return fmt.Sprintf("%d events, incidents [%s]", it.events(), strings.Join(ids, " "))
}
