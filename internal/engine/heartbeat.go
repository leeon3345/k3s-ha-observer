package engine

import (
	"fmt"
	"sort"
	"time"
)

// Heartbeat and node judgment: ADR-005 D1 (two-step judgment), D2 (cross
// evidence and classification) and D4 (recovery).

// agentState is one Agent's heartbeat state. The key is the agent_id, which
// is the node name (ADR-005 D1).
type agentState struct {
	Phase AgentPhase
	// BootID is the boot the engine currently applies results from, and
	// PrevBootID the one before it. A batch from an older boot is history
	// only (ADR-001 D3, ADR-006 D1).
	BootID      string
	LastSeq     uint64
	PrevBootID  string
	PrevLastSeq uint64
	// FirstSeenAt is when the engine first learned this Agent exists, from a
	// batch or from the node list. A node that has never reported is judged
	// from here, so a Hub that restarted onto a dead node still reaches
	// Unreachable (ADR-007 D5).
	FirstSeenAt     time.Time
	LastHeartbeatAt time.Time
	SeenHeartbeat   bool
	// RecoveryStreak counts consecutive receipts while not Healthy, and
	// RecoveryFirstAt is the first of them: ADR-005 D4 records the recovery
	// time as the first receipt and the confirmation as the second.
	RecoveryStreak  int
	RecoveryFirstAt time.Time
	// FirstSignalAt is the first Suspected of the current run, the "첫 이상
	// 신호 시각" ADR-006 Context asks to record.
	FirstSignalAt time.Time
	// MetricsFailing is whether the last batch carried a collection failure,
	// so the observer event is emitted on change rather than every batch.
	MetricsFailing bool
}

// AgentView is the per-Agent state for the dashboard and for TASK-012.
type AgentView struct {
	AgentID         string
	Phase           AgentPhase
	BootID          string
	LastHeartbeatAt time.Time
	FirstSignalAt   time.Time
	RecoveryStreak  int
	MetricsFailing  bool
}

// Agents returns the per-Agent state, sorted by agent_id.
func (s State) Agents() []AgentView {
	ids := make([]string, 0, len(s.agents))
	for id := range s.agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]AgentView, 0, len(ids))
	for _, id := range ids {
		v, _ := s.Agent(id)
		out = append(out, v)
	}
	return out
}

// Agent returns one Agent's state.
func (s State) Agent(id string) (AgentView, bool) {
	ag, ok := s.agents[id]
	if !ok {
		return AgentView{}, false
	}
	return AgentView{
		AgentID:         id,
		Phase:           ag.Phase,
		BootID:          ag.BootID,
		LastHeartbeatAt: ag.LastHeartbeatAt,
		FirstSignalAt:   ag.FirstSignalAt,
		RecoveryStreak:  ag.RecoveryStreak,
		MetricsFailing:  ag.MetricsFailing,
	}, true
}

// AuthFailures returns how many 401 and 403 arrivals this Hub has counted.
func (s State) AuthFailures() int { return s.authFailures }

// applyBatches takes in the batches that arrived since the last Step, in
// arrival order.
func (ec *evalCtx) applyBatches() {
	ec.st.authFailures += ec.in.AuthFailures
	for _, b := range ec.in.Batches {
		ec.applyBatch(b)
	}
}

// applyBatch records one accepted batch: the heartbeat always, the
// observations only if the batch is the current one.
//
// ADR-005 D1 counts every accepted batch as a heartbeat, duplicates and
// retransmissions included, because arrival is itself proof the node is alive.
// ADR-006 D1 keeps those same batches out of the current judgment: only the
// newest seq of the current boot, and only if the ring buffer did not hold it
// for a period or more. The two rules disagree on purpose, so they are applied
// separately here.
func (ec *evalCtx) applyBatch(b Batch) {
	if b.AgentID == "" {
		return
	}
	ag, ok := ec.st.agents[b.AgentID]
	if !ok {
		ag = agentState{Phase: AgentHealthy, FirstSeenAt: ec.now}
		ec.agentIDs = append(ec.agentIDs, b.AgentID)
		sort.Strings(ec.agentIDs)
	}

	bootRank := 0 // 0 current, 1 previous, 2 older
	switch {
	case ag.BootID == "":
		ag.BootID = b.BootID
		ag.LastSeq = 0
	case b.BootID == ag.BootID:
	case b.BootID == ag.PrevBootID:
		bootRank = 1
	default:
		// A boot_id nobody has seen: the Agent process restarted. ADR-005 D2
		// makes this an observer event, never an incident — if the node had
		// already gone Unreachable, the open incident stays and the ADR-005 D4
		// recovery closes it.
		ag.PrevBootID, ag.PrevLastSeq = ag.BootID, ag.LastSeq
		ag.BootID, ag.LastSeq = b.BootID, 0
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindAgent,
			Target: b.AgentID,
			Reason: ObserverAgentRestart,
			Detail: fmt.Sprintf("new boot_id %s (phase %s)", b.BootID, ag.Phase),
		})
	}

	// The heartbeat, first and unconditionally (ADR-005 D1).
	prev := ag.LastHeartbeatAt
	if ag.Phase != AgentHealthy {
		if ag.RecoveryStreak > 0 && ag.SeenHeartbeat &&
			ec.now.Sub(prev) < ec.cfg.HeartbeatSuspected {
			ag.RecoveryStreak++
		} else {
			// ADR-005 D4: "연속" means the gap between two receipts is under
			// the Suspected threshold. A lone receipt ten seconds ago starts
			// the count again rather than adding to it.
			ag.RecoveryStreak = 1
			ag.RecoveryFirstAt = ec.now
		}
	}
	ag.LastHeartbeatAt = ec.now
	ag.SeenHeartbeat = true
	if ag.FirstSeenAt.IsZero() {
		ag.FirstSeenAt = ec.now
	}

	// Metric collection failures are an observer event, not a target verdict
	// (ADR-003 D5). Emit on change so a persistent failure is one event.
	if b.MetricsError != ag.MetricsFailing {
		ag.MetricsFailing = b.MetricsError
		reason := ObserverMetricsRecovered
		if b.MetricsError {
			reason = ObserverMetricsUnavailable
		}
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindAgent,
			Target: b.AgentID,
			Reason: reason,
		})
	}

	ec.st.agents[b.AgentID] = ag

	// Which batches reach the judgment (ADR-006 D1).
	if bootRank > 0 {
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindAgent,
			Target: b.AgentID,
			Reason: ObserverStaleBatch,
			Detail: fmt.Sprintf("boot_id %s is not the current boot; history only", b.BootID),
		})
		return
	}
	if ec.cfg.LateQueueWait > 0 && b.QueueWaitMS >= ec.cfg.LateQueueWait.Milliseconds() {
		// Held in the ring buffer for a whole period or more: a late arrival
		// from a Hub outage or an isolated node. History only, so an old
		// observation cannot change the present state. The attempt count is
		// recorded but never judged on (ADR-006 D1, 검토 [13]).
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindAgent,
			Target: b.AgentID,
			Reason: ObserverLateBatch,
			Detail: fmt.Sprintf("queue_wait_ms=%d attempt=%d; history only", b.QueueWaitMS, b.Attempt),
		})
		return
	}
	if b.Seq <= ag.LastSeq {
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindAgent,
			Target: b.AgentID,
			Reason: ObserverStaleBatch,
			Detail: fmt.Sprintf("seq %d is not newer than %d; history only", b.Seq, ag.LastSeq),
		})
		return
	}
	ag.LastSeq = b.Seq
	ec.st.agents[b.AgentID] = ag

	ec.applyProbes(b.AgentID, b.Probes)
	ec.applyMetrics(b.AgentID, b.Samples)
}

// evaluateAgents runs the ADR-005 D1 two-step judgment and the D4 recovery
// once, for every Agent, in agent_id order.
func (ec *evalCtx) evaluateAgents() {
	for _, id := range ec.agentIDs {
		ec.evaluateAgent(id)
	}
}

func (ec *evalCtx) evaluateAgent(id string) {
	ag, ok := ec.st.agents[id]
	if !ok {
		return
	}
	cfg := ec.cfg
	key := IncidentKey{Target: id, Kind: KindNode}

	// Recovery first (ADR-005 D4): consecutive receipts outrank the gap, and
	// the grace and the guard do not hold a recovery back — they only hold
	// back a new failure judgment.
	if ag.Phase != AgentHealthy && ag.RecoveryStreak >= cfg.RecoveryReceipts {
		from := ag.Phase
		ag.Phase = AgentHealthy
		recovered := ag.RecoveryFirstAt
		ag.RecoveryStreak = 0
		ag.FirstSignalAt = time.Time{}
		ec.st.agents[id] = ag
		ec.emit(Event{
			Type:   EventStateTransition,
			Kind:   KindAgent,
			Target: id,
			From:   string(from),
			To:     string(AgentHealthy),
			Detail: fmt.Sprintf("%d consecutive receipts, first at %s",
				cfg.RecoveryReceipts, recovered.Format(time.RFC3339)),
		})
		if _, open := ec.st.incidents[key]; open {
			ev := ec.nodeEvidence(id, ag, "ADR-005 D4 recovery",
				fmt.Sprintf("%d consecutive receipts under %s apart", cfg.RecoveryReceipts, cfg.HeartbeatSuspected))
			// Node recovery is confirmed by the second receipt, so the close
			// rule is already satisfied once: close in this evaluation.
			ec.closing(key, 1, recovered, ev)
		}
		return
	}

	// The gap is measured from the last receipt, or from when the Agent was
	// first seen if it has never reported.
	since := ag.LastHeartbeatAt
	if !ag.SeenHeartbeat {
		since = ag.FirstSeenAt
		if since.Before(ec.in.Hub.StartedAt) {
			since = ec.in.Hub.StartedAt
		}
	}
	gap := ec.now.Sub(since)

	if ec.graceActive || ec.guardActive {
		// ADR-005 D1 and ADR-007 D5: no new Suspected or Unreachable from
		// absence while the restart grace runs or token review is down.
		// Already-open incidents are left alone.
		return
	}

	if gap >= cfg.HeartbeatSuspected && ag.Phase == AgentHealthy {
		ag.Phase = AgentSuspected
		ag.FirstSignalAt = ec.now
		ec.st.agents[id] = ag
		ec.emit(Event{
			Type:   EventStateTransition,
			Kind:   KindAgent,
			Target: id,
			From:   string(AgentHealthy),
			To:     string(AgentSuspected),
			Detail: fmt.Sprintf("no receipt for %s (threshold %s)", gap.Round(time.Millisecond), cfg.HeartbeatSuspected),
		})
	}
	if gap >= cfg.HeartbeatUnreachable && ag.Phase == AgentSuspected {
		// Suspected is always passed through, even when one evaluation sees a
		// gap past both thresholds: the Suspected transition above is emitted
		// first, in the same Step (TASK-009 AC2 (b)).
		ag.Phase = AgentUnreachable
		ec.st.agents[id] = ag
		ec.emit(Event{
			Type:   EventStateTransition,
			Kind:   KindAgent,
			Target: id,
			From:   string(AgentSuspected),
			To:     string(AgentUnreachable),
			Detail: fmt.Sprintf("no receipt for %s (threshold %s)", gap.Round(time.Millisecond), cfg.HeartbeatUnreachable),
		})
	}

	if ag.Phase != AgentUnreachable {
		// Suspected alone collects evidence but opens no incident
		// (ADR-006 D6: the node incident opens at Unreachable).
		return
	}

	class, affected := ec.classifyNode(id, ag)
	ev := ec.nodeEvidence(id, ag, "ADR-005 D1 Unreachable",
		fmt.Sprintf("no receipt for %s (threshold %s)", gap.Round(time.Millisecond), cfg.HeartbeatUnreachable))
	_, wasOpen := ec.st.incidents[key]
	inc := ec.openOrUpdate(key, SeverityUnreachable, class, ag.FirstSignalAt, ev)
	if !wasOpen {
		// ADR-006 D7 links by the Pod placement at the moment the node
		// incident opened, not by the current one.
		ec.st.nodeServices[inc.ID] = ec.servicesOnNode(id)
	}
	ec.setAffected(key, affected)
}

// servicesOnNode lists the observed services with a Pod on this node, sorted.
func (ec *evalCtx) servicesOnNode(node string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range ec.podsByNode[node] {
		if p.Service == "" || seen[p.Service] {
			continue
		}
		seen[p.Service] = true
		out = append(out, p.Service)
	}
	sort.Strings(out)
	return out
}

// classifyNode is the ADR-005 D2 classification table. It reads H (the
// heartbeat gap), P (how the node's services look from the other Agents),
// K (the Node Ready condition) and B (a new boot_id, handled on arrival).
func (ec *evalCtx) classifyNode(node string, ag agentState) (string, []string) {
	if !ec.in.K8s.Ready || ec.in.K8s.Stale {
		// ADR-005 D2: a stale Pod cache cannot say which services are on the
		// node, so the cause is not decided.
		return NodeCauseUnknown, nil
	}
	services := ec.servicesOnNode(node)
	if len(services) == 0 {
		// No observed service on the node: nothing can tell an Agent fault
		// from a node fault (ADR-005 D2 "판단 보류").
		return NodeCauseUnknown, nil
	}

	var failing []string
	healthy := 0
	for _, svc := range services {
		others, bad := ec.otherPointVerdicts(node, svc)
		switch {
		case others >= ec.cfg.DownPoints && bad == others:
			failing = append(failing, svc)
		case others >= 1 && bad == 0:
			healthy++
		}
	}
	switch {
	case len(failing) > 0:
		return NodeCauseNodeFailureSuspected, failing
	case healthy > 0 && ec.nodeReady(node) == "True":
		return NodeCauseAgentFault, nil
	default:
		return NodeCauseUnknown, nil
	}
}

// otherPointVerdicts counts, among the Agents other than node, how many have
// a fresh result for this service and how many of those are failing.
func (ec *evalCtx) otherPointVerdicts(node, service string) (others, failing int) {
	for _, target := range ec.targetsOfService(service) {
		for _, agent := range ec.agentIDs {
			if agent == node {
				continue
			}
			ps, ok := ec.freshPoint(agent, target)
			if !ok {
				continue
			}
			others++
			if ps.FailStreak >= ec.cfg.FailStreak {
				failing++
			}
		}
	}
	return others, failing
}

// targetsOfService lists the target IDs that probe a service.
func (ec *evalCtx) targetsOfService(service string) []string {
	var out []string
	for _, id := range ec.targetOrder {
		if ec.serviceName(id) == service {
			out = append(out, id)
		}
	}
	return out
}

func (ec *evalCtx) nodeReady(node string) string {
	if n, ok := ec.nodes[node]; ok {
		return n.Ready
	}
	return ""
}

// nodeEvidence builds the ADR-005 D2 evidence block: the heartbeat gap, the
// authentication-failure count, the per-point probe results of the node's
// services from the other Agents, and the Node Ready condition.
func (ec *evalCtx) nodeEvidence(node string, ag agentState, rule, actual string) Evidence {
	ev := Evidence{
		Rule:      rule,
		Threshold: fmt.Sprintf("suspected %s, unreachable %s, recovery %d receipts", ec.cfg.HeartbeatSuspected, ec.cfg.HeartbeatUnreachable, ec.cfg.RecoveryReceipts),
		Actual:    actual,
		ResultAt:  ag.LastHeartbeatAt,
	}
	notes := []string{fmt.Sprintf("last receipt %s", receiptTime(ag))}
	if ec.st.authFailures > 0 {
		notes = append(notes, fmt.Sprintf("auth failures seen hub-wide: %d (requests arrive but fail authentication)", ec.st.authFailures))
	}
	if ec.guardActive {
		notes = append(notes, "token review unavailable: new judgments held")
	}
	if ec.graceActive {
		notes = append(notes, "observer restart grace")
	}
	if !ec.in.K8s.Ready {
		notes = append(notes, "k8s cache not ready")
	} else if ec.in.K8s.Stale {
		notes = append(notes, fmt.Sprintf("k8s cache stale (age %s)", ec.in.K8s.Age))
	}
	ev.Note = joinNotes(notes)

	if n, ok := ec.nodes[node]; ok {
		line := fmt.Sprintf("node %s Ready=%s", node, orNone(n.Ready))
		if !n.ChangedAt.IsZero() {
			line += " changed_at=" + n.ChangedAt.Format(time.RFC3339)
		}
		ev.K8s = append(ev.K8s, line)
	}
	for _, svc := range ec.servicesOnNode(node) {
		ev.K8s = append(ev.K8s, fmt.Sprintf("service %s on node %s", svc, node))
		for _, target := range ec.targetsOfService(svc) {
			for _, agent := range ec.agentIDs {
				if agent == node {
					continue
				}
				ps, ok := ec.freshPoint(agent, target)
				if !ok {
					continue
				}
				ev.Points = append(ev.Points, PointResult{
					Agent:   agent,
					Outcome: ps.LastOutcome,
					Streak:  ps.FailStreak,
					At:      ps.LastAppliedAt,
				})
			}
		}
	}
	return ev
}

func receiptTime(ag agentState) string {
	if !ag.SeenHeartbeat {
		return "never"
	}
	return ag.LastHeartbeatAt.Format(time.RFC3339)
}

// setAffected records the services a node incident is linked to.
func (ec *evalCtx) setAffected(key IncidentKey, affected []string) {
	inc, ok := ec.st.incidents[key]
	if !ok {
		return
	}
	if equalStrings(inc.AffectedServices, affected) {
		return
	}
	inc.AffectedServices = append([]string(nil), affected...)
	ec.st.incidents[key] = inc
}

// Node classifications (ADR-005 D2).
const (
	NodeCauseNodeFailureSuspected = "node_failure_suspected"
	NodeCauseAgentFault           = "agent_fault"
	NodeCauseUnknown              = "unknown"
)

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func joinNotes(notes []string) string {
	out := ""
	for i, n := range notes {
		if i > 0 {
			out += "; "
		}
		out += n
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
