package engine

import "time"

// Event is one thing the engine reports from a Step. TASK-012 writes these to
// the database (ADR-007 D3-3) and the dashboard reads the state (ADR-009);
// the engine itself only returns them.
//
// Four types cover TASK-009 Scope 6: a state transition, an incident opened,
// updated or closed, and an observer event — something about the observer or
// about an observation that is not a target verdict.
type Event struct {
	// At is the Step time that produced the event (Hub clock, UTC).
	At time.Time
	// Type is one of the Event* constants.
	Type string
	// Kind is what the event is about: KindObserver, KindAgent, KindService,
	// or the incident kind for an incident event.
	Kind string
	// Target is the agent_id, service name, container or node the event is
	// about. Empty for a Hub-wide observer event.
	Target string
	// From and To are the previous and new state of a transition.
	From string
	To   string
	// IncidentID is set on an incident event.
	IncidentID string
	// Reason is the classification or the observer reason: a Cause*,
	// NodeCause* or Observer* constant.
	Reason string
	// Detail is a short human-readable line for the log (ADR-007 D4).
	Detail string
	// Evidence is the judgment evidence of ADR-006 D6, set on incident
	// events. Nil elsewhere. On an opened event it is the opening evidence; on
	// an updated event it is the evidence at that step (a transition record,
	// the incident's own Evidence does not change); on a closed event it is the
	// incident's opening evidence, unchanged.
	Evidence *Evidence
	// RecoveryEvidence is the evidence for the recovery judgment, set on
	// EventIncidentClosed when the close rule gave one (TASK-017). It is kept
	// apart from Evidence so the reason an incident was opened is not lost.
	RecoveryEvidence *Evidence
	// RecoveredAt is the first normal result's time, set on
	// EventIncidentClosed only. The close rule may fill it in the very Step
	// that closes the incident (a short restart, a node with its second
	// receipt), so the state before the Step does not have it and the
	// event is the only place it leaves the engine.
	RecoveredAt time.Time
}

// Event types.
const (
	EventStateTransition = "state_transition"
	EventIncidentOpened  = "incident_opened"
	EventIncidentUpdated = "incident_updated"
	EventIncidentClosed  = "incident_closed"
	EventObserver        = "observer"
)

// Event kinds that are not incident kinds.
const (
	KindObserver = "observer"
	KindAgent    = "agent"
	KindService  = "service"
)

// Observer event reasons. These say something about the observer or about an
// observation, never about a target's health, so none of them opens an
// incident.
const (
	// ObserverAgentRestart is a new boot_id from an Agent (ADR-005 D2
	// "Agent 재시작"): no incident, an event.
	ObserverAgentRestart = "agent_restart"
	// ObserverRestartObserved is a container restart with no failing probe
	// anywhere near it (ADR-006 D2 "재시작 관측(가용성 영향 미확인)").
	ObserverRestartObserved = "restart_observed"
	// ObserverAuthUnverifiable and ObserverAuthVerifiable bracket the
	// ADR-005 D1 guard.
	ObserverAuthUnverifiable = "auth_unverifiable"
	ObserverAuthVerifiable   = "auth_verifiable"
	// ObserverLateBatch is a batch the ring buffer held for a period or more,
	// kept out of the current judgment (ADR-006 D1).
	ObserverLateBatch = "late_batch"
	// ObserverStaleBatch is a duplicate or out-of-order batch: history only.
	ObserverStaleBatch = "stale_batch"
	// ObserverMetricsUnavailable and ObserverMetricsRecovered bracket a run of
	// batches carrying a collection failure (ADR-003 D5).
	ObserverMetricsUnavailable = "metrics_unavailable"
	ObserverMetricsRecovered   = "metrics_recovered"
	// ObserverNoLimit marks a container the ratio rules cannot judge
	// (ADR-006 D5 "limit 없음").
	ObserverNoLimit = "no_limit"
)
