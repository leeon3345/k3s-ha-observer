package engine

import (
	"sort"
	"time"
)

// TargetKey names a target whose last state a database holds: Kind is
// KindAgent or KindService, Target the agent_id or the service name.
type TargetKey struct {
	Kind   string
	Target string
}

// Restore returns the state a restarted Hub starts from (TASK-015 Scope 4,
// ADR-007 D5): the incidents that were open and the last known state of each
// Agent. Everything else the engine remembers — probe windows, samples, Pod
// restart counts — comes back from fresh input within a few seconds, so none
// of it is stored.
//
// open are the incidents the database held as open. They keep their IDs, so
// an outage that spans the restart stays one incident. last maps a target to
// the state string of its last stored transition (an AgentPhase for KindAgent).
//
// Two things are deliberately left out:
//
//   - A service's last state is not restored. With no fresh probe result the
//     engine computes "up", so a restored "down" would be reported as a
//     recovery in the first Step. The open incident carries the outage, and
//     it stays open until fresh results show recovery (the close rule needs
//     them).
//   - An Agent's FirstSeenAt is left zero. The engine then measures silence
//     from the Hub's start, and the restart grace holds back any new
//     Suspected or Unreachable until it is over (ADR-005 D1).
//
// An open node incident with no stored Agent state restores the Agent as
// Unreachable, so the recovery path that closes the incident can run. The
// result depends on the arguments only (TASK-009 AC2 (e)).
func Restore(cfg Config, open []Incident, last map[TargetKey]string) State {
	st := New(cfg)

	ids := make([]string, 0, len(last))
	byID := map[string]string{}
	for k, v := range last {
		if k.Kind != KindAgent || k.Target == "" {
			continue
		}
		switch p := AgentPhase(v); p {
		case AgentHealthy, AgentSuspected, AgentUnreachable:
			ids = append(ids, k.Target)
			byID[k.Target] = string(p)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		st.agents[id] = agentState{Phase: AgentPhase(byID[id])}
	}

	sorted := append([]Incident(nil), open...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, inc := range sorted {
		if inc.Closed || inc.ID == "" || inc.Key.Target == "" {
			continue
		}
		inc = inc.clone()
		// A close streak is a count of evaluations this Hub has made; the new
		// Hub has made none.
		inc.closeStreak = 0
		inc.RecoveredAt = time.Time{}
		st.incidents[inc.Key] = inc
		if inc.Key.Kind == KindNode {
			st.nodeServices[inc.ID] = append([]string(nil), inc.AffectedServices...)
			if ag, ok := st.agents[inc.Key.Target]; !ok || ag.Phase == AgentHealthy {
				st.agents[inc.Key.Target] = agentState{Phase: AgentUnreachable}
			}
		}
	}
	return st
}
