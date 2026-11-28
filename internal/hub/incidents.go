package hub

import (
	"sort"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// Incident is the Hub's in-memory incident record. It is the query API's own
// type so the list /incidents returns, the memory the Hub keeps and the rows
// TASK-015 restores from the database are one shape.
type Incident = api.Incident

// Memory bounds (ADR-007 K3): every open incident, and the most recent
// thousand closed ones. The event log has its own cap; it feeds the evidence
// bundle for the range memory still holds.
const (
	maxClosedIncidents = 1000
	maxEventLog        = 2000
)

// book keeps the incidents and the event log the Step results produced. The
// open list is replaced whole on every Step from the engine's own state; the
// closed list and the event log only grow, within their caps. Readers get
// copies, so a request never holds the engine's data or the lock.
type book struct {
	mu     sync.RWMutex
	open   []Incident
	closed []Incident // oldest first
	events []api.Event
}

// restoreClosed seeds the closed list, for a Hub that starts from stored
// incidents (TASK-015's Restore). Open incidents are not restored here: they
// belong to the engine state that Restore returns next to them.
func (b *book) restoreClosed(list []Incident) {
	b.mu.Lock()
	defer b.mu.Unlock()
	closed := make([]Incident, 0, len(list))
	for _, inc := range list {
		if !inc.Open {
			closed = append(closed, inc)
		}
	}
	sort.SliceStable(closed, func(i, j int) bool { return closed[i].ClosedAt.Before(closed[j].ClosedAt) })
	if over := len(closed) - maxClosedIncidents; over > 0 {
		closed = closed[over:]
	}
	b.closed = closed
}

// update applies one Step: the open list from next, the incidents that closed
// in this Step (their details come from prev, because a closed incident has
// already left the engine state), and the events.
func (b *book) update(prev, next engine.State, events []engine.Event) {
	open := make([]Incident, 0, 8)
	for _, inc := range next.Incidents() {
		open = append(open, toAPIIncident(inc))
	}

	var closed []Incident
	var log []api.Event
	for _, e := range events {
		log = append(log, toAPIEvent(e))
		if e.Type != engine.EventIncidentClosed {
			continue
		}
		key := engine.IncidentKey{Target: e.Target, Kind: e.Kind}
		inc, ok := prev.Incident(key)
		if !ok {
			// Not in the previous state: the incident opened and closed
			// within one Step, or came from outside. The event is all there
			// is, so the record carries what the event carries.
			closed = append(closed, closedFromEvent(e))
			continue
		}
		closed = append(closed, closedFromState(inc, e))
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.open = open
	b.closed = append(b.closed, closed...)
	if over := len(b.closed) - maxClosedIncidents; over > 0 {
		b.closed = append([]Incident(nil), b.closed[over:]...)
	}
	b.events = append(b.events, log...)
	if over := len(b.events) - maxEventLog; over > 0 {
		b.events = append([]api.Event(nil), b.events[over:]...)
	}
}

// openIncidents returns a copy of the open list.
func (b *book) openIncidents() []Incident {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]Incident(nil), b.open...)
}

// since returns every open incident and the closed ones that closed at or
// after the given time.
func (b *book) since(t time.Time) []Incident {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := append([]Incident(nil), b.open...)
	for _, inc := range b.closed {
		if !inc.ClosedAt.Before(t) {
			out = append(out, inc)
		}
	}
	return out
}

// between returns the incidents that were open at any time in [since, until):
// opened before until and not closed before since.
func (b *book) between(since, until time.Time) []Incident {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []Incident
	for _, inc := range b.open {
		if inc.OpenedAt.Before(until) {
			out = append(out, inc)
		}
	}
	for _, inc := range b.closed {
		if inc.OpenedAt.Before(until) && !inc.ClosedAt.Before(since) {
			out = append(out, inc)
		}
	}
	return out
}

// eventsBetween returns the logged events with since <= at < until, and the
// time of the oldest event still held (zero when there are none), which is
// where the memory log's coverage begins.
func (b *book) eventsBetween(since, until time.Time) ([]api.Event, time.Time) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []api.Event
	for _, e := range b.events {
		if !e.At.Before(since) && e.At.Before(until) {
			out = append(out, e)
		}
	}
	var oldest time.Time
	if len(b.events) > 0 {
		oldest = b.events[0].At
	}
	return out, oldest
}

func (b *book) counts() (open, closed int) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.open), len(b.closed)
}

func toAPIIncident(inc engine.Incident) Incident {
	out := Incident{
		ID:               inc.ID,
		Kind:             inc.Key.Kind,
		Target:           inc.Key.Target,
		Open:             !inc.Closed,
		Severity:         string(inc.Severity),
		MaxSeverity:      string(inc.MaxSeverity),
		Class:            inc.Class,
		OpenedAt:         inc.OpenedAt.UTC(),
		FirstSignalAt:    inc.FirstSignalAt.UTC(),
		RecoveredAt:      inc.RecoveredAt.UTC(),
		Recurrence:       inc.Recurrence,
		NodeIncidentID:   inc.NodeIncidentID,
		AffectedServices: append([]string(nil), inc.AffectedServices...),
		DependencyOf:     append([]string(nil), inc.DependencyOf...),
		Evidence:         toAPIEvidence(inc.Evidence),
		RecoveryEvidence: toAPIEvidencePtr(inc.RecoveryEvidence),
	}
	if inc.Closed {
		out.ClosedAt = inc.ConfirmedAt.UTC()
	}
	return out
}

// closedFromState builds the record of an incident that closed in this Step.
// The previous state has the incident as it was just before: its severity,
// its first signal and the links to the node incident. The close itself is
// the event's: its time, and the evidence at the moment of closing.
//
// RecoveredAt is the first normal result's time, taken from the close event.
// The previous state is not enough: an incident that keeps being updated
// while it recovers (a short restart) or a node that closes on its second
// receipt gets its recovery time in the closing Step itself, after prev was
// taken. Using the close time instead put recovered_at up to the whole close
// window late (TASK-013 E2-a dry run: 51 seconds). The close time is only a
// last resort for an event without one.
func closedFromState(prev engine.Incident, e engine.Event) Incident {
	out := toAPIIncident(prev)
	out.Open = false
	out.ClosedAt = e.At.UTC()
	out.RecoveredAt = recoveredAt(e, out.RecoveredAt)
	// The opening evidence stays the previous state's (TASK-017). The close
	// event carries the recovery judgment apart.
	if e.RecoveryEvidence != nil {
		out.RecoveryEvidence = toAPIEvidencePtr(e.RecoveryEvidence)
	}
	return out
}

func closedFromEvent(e engine.Event) Incident {
	out := Incident{
		ID:          e.IncidentID,
		Kind:        e.Kind,
		Target:      e.Target,
		Open:        false,
		Severity:    e.From,
		Class:       e.Reason,
		OpenedAt:    e.At.UTC(),
		RecoveredAt: recoveredAt(e, time.Time{}),
		ClosedAt:    e.At.UTC(),
	}
	// With no previous state the event is all there is: its evidence is the
	// incident's opening evidence, its recovery evidence the recovery's.
	if e.Evidence != nil {
		out.Evidence = toAPIEvidence(*e.Evidence)
	}
	out.RecoveryEvidence = toAPIEvidencePtr(e.RecoveryEvidence)
	return out
}

// recoveredAt picks the recovery time of a closed incident: the event's,
// then what the previous state had, then the close time.
func recoveredAt(e engine.Event, fromState time.Time) time.Time {
	switch {
	case !e.RecoveredAt.IsZero():
		return e.RecoveredAt.UTC()
	case !fromState.IsZero():
		return fromState.UTC()
	default:
		return e.At.UTC()
	}
}

// toAPIEvidence is a field copy: api.Evidence mirrors the engine's JSON
// members on purpose.
func toAPIEvidence(ev engine.Evidence) api.Evidence {
	out := api.Evidence{
		Rule:      ev.Rule,
		Threshold: ev.Threshold,
		Actual:    ev.Actual,
		ResultAt:  ev.ResultAt.UTC(),
		K8s:       append([]string(nil), ev.K8s...),
		Note:      ev.Note,
		Truncated: ev.Truncated,
	}
	for _, p := range ev.Points {
		out.Points = append(out.Points, api.PointResult{
			Agent:   p.Agent,
			Outcome: p.Outcome,
			Streak:  p.Streak,
			ValueMS: p.ValueMS,
			At:      p.At.UTC(),
		})
	}
	return out
}

// toAPIEvidencePtr is toAPIEvidence for an evidence that may be absent.
func toAPIEvidencePtr(ev *engine.Evidence) *api.Evidence {
	if ev == nil {
		return nil
	}
	out := toAPIEvidence(*ev)
	return &out
}

func toAPIEvent(e engine.Event) api.Event {
	return api.Event{
		At:         e.At.UTC(),
		Type:       e.Type,
		Kind:       e.Kind,
		Target:     e.Target,
		From:       e.From,
		To:         e.To,
		IncidentID: e.IncidentID,
		Reason:     e.Reason,
		Detail:     e.Detail,
	}
}
