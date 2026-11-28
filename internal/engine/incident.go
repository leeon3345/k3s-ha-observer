package engine

import (
	"fmt"
	"sort"
	"time"
)

// Incident kinds (ADR-006 D6). The key of an incident is (target, kind), and
// at most one incident per key is open at a time — that is the whole of
// duplicate suppression. CPU and memory are separate kinds because their open
// and close thresholds differ (ADR-006 D6, 2026-11-20 decision).
const (
	KindAvailability = "availability"
	KindLatency      = "latency"
	KindDependency   = "dependency"
	KindResourceCPU  = "resource_cpu"
	KindResourceMem  = "resource_mem"
	KindNode         = "node"
)

// Severity is an incident's current step. Availability has three
// (ADR-006 D4-1: WARN·오류율 < Suspected < DOWN); latency, dependency and
// resource incidents only ever reach warn; a node incident is unreachable.
type Severity string

const (
	SeverityWarn        Severity = "warn"
	SeveritySuspected   Severity = "suspected"
	SeverityDown        Severity = "down"
	SeverityUnreachable Severity = "unreachable"
)

// rank orders severities so promotion and demotion can be compared.
// Unreachable sits with down: both are "the target is not usable".
func (s Severity) rank() int {
	switch s {
	case SeverityWarn:
		return 1
	case SeveritySuspected:
		return 2
	case SeverityDown, SeverityUnreachable:
		return 3
	}
	return 0
}

// IncidentKey is (대상, 종류) of ADR-006 D6. The target is a service name for
// availability, latency and dependency; a container or node for resources;
// a node for a node incident.
type IncidentKey struct {
	Target string
	Kind   string
}

// SeverityChange is one step of the severity history (ADR-006 D6).
type SeverityChange struct {
	At   time.Time
	From Severity
	To   Severity
}

// Incident is one open or just-closed incident.
type Incident struct {
	ID  string
	Key IncidentKey
	// Severity is the current step, MaxSeverity the worst it has reached.
	// Demotion lowers Severity and leaves MaxSeverity (ADR-006 D6).
	Severity    Severity
	MaxSeverity Severity
	// Class is the cause classification: a Cause* value for a service, a
	// NodeCause* value for a node.
	Class string
	// OpenedAt is when the rule first fired; FirstSignalAt is the first
	// abnormal observation behind it (first failing probe, first Suspected),
	// which ADR-006 Context asks to record next to the confirmation time.
	OpenedAt      time.Time
	FirstSignalAt time.Time
	// RecoveredAt is the first normal result, ConfirmedAt the moment the
	// incident closed (ADR-006 D6, ADR-005 D4).
	RecoveredAt time.Time
	ConfirmedAt time.Time
	Closed      bool
	// SeverityChanges is the promotion and demotion history.
	SeverityChanges []SeverityChange
	// Recurrence is set when this key reopened within RecurrenceWindow of the
	// previous incident closing; PreviousID names that one (ADR-006 D6).
	Recurrence bool
	PreviousID string
	// NodeIncidentID links a service availability incident to the node
	// incident offered as its cause (ADR-006 D7 "원인 후보: 노드 장애").
	NodeIncidentID string
	// AffectedServices is, on a node incident, the services linked to it.
	AffectedServices []string
	// DependencyOf is, on a service availability incident, the services whose
	// dependency incident this one absorbed ("영향: frontend", ADR-006 D7).
	DependencyOf []string
	// AbsorbedBy is, on a dependency incident closed by D7, the availability
	// incident that absorbed it.
	AbsorbedBy string
	// Evidence is the judgment evidence at the moment the incident opened,
	// bounded to Config.MaxEvidenceBytes. It is never replaced afterwards
	// (TASK-017): not by a severity step, not by recovery. A transition has its
	// own record (SeverityChanges and the event's evidence).
	Evidence Evidence
	// RecoveryEvidence is the evidence for the recovery judgment, set when the
	// close rule held and gave one. Nil while the incident is open.
	RecoveryEvidence *Evidence

	// closeStreak counts consecutive evaluations (or samples, for resources)
	// in which the close rule held.
	closeStreak int
}

func (i Incident) clone() Incident {
	i.SeverityChanges = append([]SeverityChange(nil), i.SeverityChanges...)
	i.AffectedServices = append([]string(nil), i.AffectedServices...)
	i.DependencyOf = append([]string(nil), i.DependencyOf...)
	i.Evidence = i.Evidence.clone()
	i.RecoveryEvidence = evidencePtrOrNil(i.RecoveryEvidence)
	return i
}

// closedRecord remembers a closed incident just long enough to mark a
// recurrence (ADR-006 D6: 60s).
type closedRecord struct {
	ID       string
	ClosedAt time.Time
}

// Incidents returns the open incidents, sorted by key. The slices inside are
// copies, so a caller cannot reach into the state.
func (s State) Incidents() []Incident {
	keys := make([]IncidentKey, 0, len(s.incidents))
	for k := range s.incidents {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].Target != keys[b].Target {
			return keys[a].Target < keys[b].Target
		}
		return keys[a].Kind < keys[b].Kind
	})
	out := make([]Incident, 0, len(keys))
	for _, k := range keys {
		out = append(out, s.incidents[k].clone())
	}
	return out
}

// Incident returns the open incident for a key.
func (s State) Incident(key IncidentKey) (Incident, bool) {
	inc, ok := s.incidents[key]
	if !ok {
		return Incident{}, false
	}
	return inc.clone(), true
}

// nextIncidentID returns a deterministic ID. A counter rather than a random
// value or a timestamp, so the same inputs produce the same IDs and a table
// test can name them (TASK-009 AC2 (e)). With Config.IDPrefix the prefix comes
// from the Hub instance, so IDs of two instances cannot meet (TASK-015 Scope 5).
func (ec *evalCtx) nextIncidentID() string {
	ec.st.nextID++
	if p := ec.cfg.IDPrefix; p != "" {
		return fmt.Sprintf("inc-%s-%06d", p, ec.st.nextID)
	}
	return fmt.Sprintf("inc-%06d", ec.st.nextID)
}

// openOrUpdate opens the incident for key, or updates the open one. It never
// opens a second incident for the same key: that is the ADR-006 D6 duplicate
// suppression, and TASK-009 AC2 (d) is exactly this function having no other
// branch.
func (ec *evalCtx) openOrUpdate(key IncidentKey, sev Severity, class string, firstSignal time.Time, ev Evidence) *Incident {
	ev = ev.fit(ec.cfg.MaxEvidenceBytes)
	if inc, ok := ec.st.incidents[key]; ok {
		// An open incident that meets its open rule again is no longer
		// recovering, whatever it was doing before.
		inc.closeStreak = 0
		inc.RecoveredAt = time.Time{}
		changed := false
		if inc.Severity != sev {
			inc.SeverityChanges = append(inc.SeverityChanges, SeverityChange{At: ec.now, From: inc.Severity, To: sev})
			inc.Severity = sev
			if sev.rank() > inc.MaxSeverity.rank() {
				inc.MaxSeverity = sev
			}
			changed = true
		}
		if class != "" && inc.Class != class {
			inc.Class = class
			changed = true
		}
		// The opening evidence stays as it was (TASK-017); the event below carries
		// this step's own evidence as the record of the transition.
		ec.st.incidents[key] = inc
		if changed {
			ec.emit(Event{
				Type:       EventIncidentUpdated,
				Kind:       key.Kind,
				Target:     key.Target,
				IncidentID: inc.ID,
				To:         string(sev),
				Reason:     inc.Class,
				Detail:     ev.Actual,
				Evidence:   evidencePtr(ev),
			})
		}
		out := ec.st.incidents[key]
		return &out
	}

	inc := Incident{
		ID:            ec.nextIncidentID(),
		Key:           key,
		Severity:      sev,
		MaxSeverity:   sev,
		Class:         class,
		OpenedAt:      ec.now,
		FirstSignalAt: firstSignal,
		Evidence:      ev,
	}
	if inc.FirstSignalAt.IsZero() {
		inc.FirstSignalAt = ec.now
	}
	if prev, ok := ec.st.closed[key]; ok && !ec.now.After(prev.ClosedAt.Add(ec.cfg.RecurrenceWindow)) {
		inc.Recurrence = true
		inc.PreviousID = prev.ID
	}
	ec.st.incidents[key] = inc
	ec.emit(Event{
		Type:       EventIncidentOpened,
		Kind:       key.Kind,
		Target:     key.Target,
		IncidentID: inc.ID,
		To:         string(sev),
		Reason:     class,
		Detail:     ev.Actual,
		Evidence:   evidencePtr(ev),
	})
	out := ec.st.incidents[key]
	return &out
}

// closing advances the close streak of the incident for key, and closes it
// once the rule has held for closeAfter evaluations (ADR-006 D6
// hysteresis). recovered is the first normal result's time; a zero value
// means "now".
func (ec *evalCtx) closing(key IncidentKey, closeAfter int, recovered time.Time, ev Evidence) {
	inc, ok := ec.st.incidents[key]
	if !ok {
		return
	}
	inc.closeStreak++
	if inc.RecoveredAt.IsZero() {
		if recovered.IsZero() {
			recovered = ec.now
		}
		inc.RecoveredAt = recovered
	}
	if ev.Rule != "" {
		// What justified the recovery is kept apart from what opened the
		// incident (TASK-017): the opening evidence is not touched.
		fitted := ev.fit(ec.cfg.MaxEvidenceBytes)
		inc.RecoveryEvidence = &fitted
	}
	if closeAfter < 1 {
		closeAfter = 1
	}
	if inc.closeStreak < closeAfter {
		ec.st.incidents[key] = inc
		return
	}
	inc.ConfirmedAt = ec.now
	inc.Closed = true
	delete(ec.st.incidents, key)
	ec.st.closed[key] = closedRecord{ID: inc.ID, ClosedAt: ec.now}
	if key.Kind == KindNode {
		// No more linking once the node incident is closed. The links already
		// made stay on the service incidents: "원인 후보: 노드 장애" is
		// recorded evidence (ADR-006 D6), and a service that is still DOWN
		// after its node came back went down during that node failure
		// whether or not the node incident is still open.
		delete(ec.st.nodeServices, inc.ID)
	}
	ec.emit(Event{
		Type:       EventIncidentClosed,
		Kind:       key.Kind,
		Target:     key.Target,
		IncidentID: inc.ID,
		From:       string(inc.Severity),
		To:         "closed",
		Reason:     inc.Class,
		Detail: fmt.Sprintf("recovered at %s, confirmed at %s",
			inc.RecoveredAt.Format(time.RFC3339), inc.ConfirmedAt.Format(time.RFC3339)),
		Evidence:         evidencePtr(inc.Evidence),
		RecoveryEvidence: evidencePtrOrNil(inc.RecoveryEvidence),
		RecoveredAt:      inc.RecoveredAt,
	})
}

// holdOpen cancels a close streak: the close rule does not hold right now,
// but the open rule has not fired either (for instance a service with no
// fresh results at all). The incident stays as it is.
func (ec *evalCtx) holdOpen(key IncidentKey) {
	inc, ok := ec.st.incidents[key]
	if !ok {
		return
	}
	if inc.closeStreak == 0 && inc.RecoveredAt.IsZero() {
		return
	}
	inc.closeStreak = 0
	inc.RecoveredAt = time.Time{}
	ec.st.incidents[key] = inc
}

// pruneClosed drops closed records that can no longer mark a recurrence.
func (ec *evalCtx) pruneClosed() {
	for k, rec := range ec.st.closed {
		if ec.now.After(rec.ClosedAt.Add(ec.cfg.RecurrenceWindow)) {
			delete(ec.st.closed, k)
		}
	}
}
