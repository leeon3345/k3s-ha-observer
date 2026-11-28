package engine

import (
	"testing"
	"time"
)

// TestHeartbeatPhaseTable is the ADR-005 D1 state table, every row.
//
//	Healthy      | no receipt for under 10s
//	Suspected    | no receipt for 10s or more
//	Unreachable  | no receipt for 15s or more
func TestHeartbeatPhaseTable(t *testing.T) {
	tests := []struct {
		name string
		gap  time.Duration
		want AgentPhase
	}{
		{"healthy at 1s", time.Second, AgentHealthy},
		{"healthy just under the threshold", 9 * time.Second, AgentHealthy},
		{"suspected at 10s", 10 * time.Second, AgentSuspected},
		{"suspected just under unreachable", 14 * time.Second, AgentSuspected},
		{"unreachable at 15s", 15 * time.Second, AgentUnreachable},
		{"unreachable stays", 30 * time.Second, AgentUnreachable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.heartbeatAll()
			// One evaluation per second, as ADR-005 D1 and ADR-006 D1 do.
			for range int(tc.gap / time.Second) {
				r.tick()
			}
			if got := r.phase(node1); got != tc.want {
				t.Errorf("after %s with no receipt: phase %s, want %s", tc.gap, got, tc.want)
			}
		})
	}
}

// TestHeartbeatPassesThroughSuspected checks the order of the transitions,
// including the case where a single evaluation sees a gap past both
// thresholds: ADR-005 D1 has two steps so the dashboard never jumps
// (TASK-009 AC2 (b)).
func TestHeartbeatPassesThroughSuspected(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	// One long evaluation gap, as a busy or just-restarted Hub would have.
	r.advance(40 * time.Second)
	events := r.step()

	var seen []string
	for _, e := range events {
		if e.Type == EventStateTransition && e.Target == node1 {
			seen = append(seen, e.To)
		}
	}
	want := []string{string(AgentSuspected), string(AgentUnreachable)}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("transitions %v, want %v", seen, want)
	}
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("phase %s, want unreachable", got)
	}
}

// TestNodeIncidentOpensAtUnreachable checks ADR-006 D6: the node incident
// opens at Unreachable, not at Suspected.
func TestNodeIncidentOpensAtUnreachable(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	r.ticks(10)
	if r.phase(node1) != AgentSuspected {
		t.Fatalf("phase %s, want suspected", r.phase(node1))
	}
	if _, ok := r.incident(node1, KindNode); ok {
		t.Fatal("a node incident opened at Suspected; ADR-006 D6 opens it at Unreachable")
	}
	r.ticks(5)
	inc := r.mustIncident(node1, KindNode)
	if inc.Severity != SeverityUnreachable {
		t.Errorf("severity %s, want unreachable", inc.Severity)
	}
	// ADR-006 Context: the first abnormal signal is recorded next to the
	// confirmation time.
	if !inc.FirstSignalAt.Before(inc.OpenedAt) {
		t.Errorf("first signal %s is not before opened %s", inc.FirstSignalAt, inc.OpenedAt)
	}
	if got := inc.OpenedAt.Sub(inc.FirstSignalAt); got != 5*time.Second {
		t.Errorf("suspected to unreachable took %s, want 5s", got)
	}
}

// TestRecoveryNeedsTwoReceipts is the ADR-005 D4 recovery rule: two
// consecutive receipts, recovery time is the first one, confirmation the
// second.
func TestRecoveryNeedsTwoReceipts(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	r.ticks(15)
	if r.phase(node1) != AgentUnreachable {
		t.Fatalf("setup: phase %s, want unreachable", r.phase(node1))
	}
	nodeInc := r.mustIncident(node1, KindNode)

	// First receipt: still Unreachable, no recovery event (AC2 (c)).
	r.advance(time.Second)
	r.step(r.batch(node1, nil))
	firstReceipt := r.now
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("after one receipt: phase %s, want unreachable", got)
	}
	if _, ok := r.incident(node1, KindNode); !ok {
		t.Fatal("node incident closed on one receipt")
	}

	// Second receipt, under the Suspected threshold after the first.
	r.advance(2 * time.Second)
	r.step(r.batch(node1, nil))
	if got := r.phase(node1); got != AgentHealthy {
		t.Fatalf("after two receipts: phase %s, want healthy", got)
	}
	if _, ok := r.incident(node1, KindNode); ok {
		t.Fatal("node incident still open after recovery")
	}
	closed := r.eventsOf(EventIncidentClosed, node1)
	if len(closed) != 1 {
		t.Fatalf("%d close events, want 1", len(closed))
	}
	if closed[0].IncidentID != nodeInc.ID {
		t.Errorf("closed %s, want the open incident %s (ADR-005 D4 closes the same incident)", closed[0].IncidentID, nodeInc.ID)
	}
	// ADR-005 D4: the recovery time is the first receipt, the confirmation
	// time the second.
	wantDetail := "recovered at " + firstReceipt.Format(time.RFC3339) +
		", confirmed at " + r.now.Format(time.RFC3339)
	if closed[0].Detail != wantDetail {
		t.Errorf("close detail %q, want %q", closed[0].Detail, wantDetail)
	}
	if closed[0].At != r.now {
		t.Errorf("close event at %s, want the confirmation time %s", closed[0].At, r.now)
	}
}

// TestRecoveryStreakResetsOnLongGap checks the ADR-005 D4 definition of
// "consecutive": the gap between two receipts must be under the Suspected
// threshold.
func TestRecoveryStreakResetsOnLongGap(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	r.ticks(15)

	r.advance(time.Second)
	r.step(r.batch(node1, nil)) // one receipt
	r.advance(11 * time.Second) // longer than the 10s Suspected threshold
	r.step(r.batch(node1, nil)) // starts the count again, does not finish it
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("phase %s, want unreachable: two receipts 11s apart are not consecutive", got)
	}
	r.advance(2 * time.Second)
	r.step(r.batch(node1, nil))
	if got := r.phase(node1); got != AgentHealthy {
		t.Fatalf("phase %s, want healthy after two receipts 2s apart", got)
	}
}

// TestGraceHoldsJudgment is the ADR-007 D5 and ADR-005 D1 restart grace: no
// new Suspected or Unreachable from absence until both the Hub uptime and the
// first TokenReview success are 15s behind.
//
// Every row starts from the same observation — the last receipt from node-1
// was 16s ago, which on its own is Unreachable — and differs only in the
// observer's own timing. A Hub that started after that last receipt is the
// E5-H case: it restored the state from the database and has not had time to
// re-confirm it (ADR-007 D5).
func TestGraceHoldsJudgment(t *testing.T) {
	check := base.Add(16 * time.Second)
	tests := []struct {
		name      string
		hub       HubInfo
		wantPhase AgentPhase
	}{
		{
			name:      "hub started 6s before this evaluation",
			hub:       HubInfo{StartedAt: check.Add(-6 * time.Second), TokenReviewOKAt: check.Add(-6 * time.Second)},
			wantPhase: AgentHealthy,
		},
		{
			name:      "token review has never succeeded",
			hub:       HubInfo{StartedAt: base.Add(-time.Minute)},
			wantPhase: AgentHealthy,
		},
		{
			name:      "token review first succeeded 6s ago",
			hub:       HubInfo{StartedAt: base.Add(-time.Minute), TokenReviewOKAt: check.Add(-6 * time.Second)},
			wantPhase: AgentHealthy,
		},
		{
			name:      "both graces are over",
			hub:       HubInfo{StartedAt: base.Add(-time.Minute), TokenReviewOKAt: base.Add(-time.Minute)},
			wantPhase: AgentUnreachable,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.hub = tc.hub
			r.heartbeatAll()
			for r.now.Before(check) {
				r.tick()
			}
			if got := r.phase(node1); got != tc.wantPhase {
				t.Errorf("phase %s, want %s", got, tc.wantPhase)
			}
		})
	}
}

// TestGraceEndsAndThenJudges checks that the grace only delays the judgment:
// the same silence that is ignored during the grace is judged after it.
func TestGraceEndsAndThenJudges(t *testing.T) {
	r := newRig(t)
	r.hub = HubInfo{StartedAt: base, TokenReviewOKAt: base}
	r.heartbeatAll()
	r.ticks(12)
	if got := r.phase(node1); got != AgentHealthy {
		t.Fatalf("phase %s 12s into the 15s grace, want healthy", got)
	}
	r.ticks(4)
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("phase %s after the grace, want unreachable", got)
	}
}

// TestUnverifiableGuard is the ADR-005 D1 guard: while token review is down,
// absence opens nothing new and the observer says why. Already-open incidents
// are left alone.
func TestUnverifiableGuard(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	// The 503 arrives, then nothing is heard from node-1.
	r.advance(time.Second)
	r.stepInput(Input{AuthUnverifiable: true})
	if !r.st.Unverifiable() {
		t.Fatal("guard not armed after a verification-unavailable 503")
	}
	if !r.hasObserver(ObserverAuthUnverifiable, "") {
		t.Error("no auth_unverifiable observer event")
	}
	r.ticks(14)
	if got := r.phase(node1); got != AgentHealthy {
		t.Fatalf("phase %s while the guard is armed, want healthy (ADR-005 D1 holds new judgments)", got)
	}
	// 15s after the last 503 the guard lifts and the held judgment lands.
	r.ticks(2)
	if r.st.Unverifiable() {
		t.Error("guard still armed 16s after the last 503")
	}
	if !r.hasObserver(ObserverAuthVerifiable, "") {
		t.Error("no auth_verifiable observer event when the guard lifted")
	}
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("phase %s after the guard lifted, want unreachable", got)
	}
}

// TestGuardLeavesOpenIncidents checks the second half of the ADR-005 D1
// guard: "이미 열린 Incident는 그대로 둔다".
func TestGuardLeavesOpenIncidents(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	r.ticks(15)
	inc := r.mustIncident(node1, KindNode)
	r.advance(time.Second)
	r.stepInput(Input{AuthUnverifiable: true})
	got := r.mustIncident(node1, KindNode)
	if got.ID != inc.ID {
		t.Errorf("incident %s replaced by %s", inc.ID, got.ID)
	}
}

// TestAuthFailuresAreNotHeartbeats checks ADR-005 D1: a rejected arrival is
// counted and shown as evidence, but it is not a heartbeat.
func TestAuthFailuresAreNotHeartbeats(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	for range 15 {
		r.advance(time.Second)
		r.stepInput(Input{AuthFailures: 1})
	}
	if got := r.phase(node1); got != AgentUnreachable {
		t.Fatalf("phase %s, want unreachable: 401/403 arrivals are not heartbeats", got)
	}
	if got := r.st.AuthFailures(); got != 15 {
		t.Errorf("auth failures %d, want 15", got)
	}
	inc := r.mustIncident(node1, KindNode)
	if !containsSubstring(inc.Evidence.Note, "auth failures seen hub-wide: 15") {
		t.Errorf("evidence note %q does not report the authentication failures", inc.Evidence.Note)
	}
}

// TestDuplicateAndLateBatchesStillCountAsHeartbeats is the deliberate
// disagreement between ADR-005 D1 and ADR-006 D1: arrival proves the node is
// alive, the observation is still kept out of the current judgment.
func TestDuplicateAndLateBatchesStillCountAsHeartbeats(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)

	tests := []struct {
		name  string
		batch func() Batch
		event string
	}{
		{
			name: "a batch held in the ring buffer",
			batch: func() Batch {
				b := r.batch(node1, replace(node1, tCart, connectFail(tCart, "refused", 1)))
				b.QueueWaitMS = 20000
				b.Attempt = 3
				return b
			},
			event: ObserverLateBatch,
		},
		{
			name: "a duplicate retransmission",
			batch: func() Batch {
				b := r.batch(node1, replace(node1, tCart, connectFail(tCart, "refused", 1)))
				b.Seq = 1 // already applied
				return b
			},
			event: ObserverStaleBatch,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := r.phase(node1)
			r.advance(time.Second)
			events := r.step(tc.batch())
			if before != AgentHealthy {
				t.Fatalf("setup: phase %s", before)
			}
			v, _ := r.st.Agent(node1)
			if v.LastHeartbeatAt != r.now {
				t.Errorf("heartbeat time %s, want %s: an accepted batch is a heartbeat whatever its seq", v.LastHeartbeatAt, r.now)
			}
			found := false
			for _, e := range events {
				if e.Type == EventObserver && e.Reason == tc.event {
					found = true
				}
			}
			if !found {
				t.Errorf("no %s observer event", tc.event)
			}
			// The failing result it carried did not reach the judgment.
			if got := r.serviceState(svcCart); got != ServiceUP {
				t.Errorf("service %s, want up: an old observation must not change the present (ADR-006 D1)", got)
			}
		})
	}
}

// TestAgentRestartIsAnEventNotAnIncident is the ADR-005 D2 "Agent 재시작" row.
func TestAgentRestartIsAnEventNotAnIncident(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	// A new boot_id arrives before the node could reach Unreachable.
	r.advance(6 * time.Second)
	r.boots[node1] = bootID(node1, 2)
	r.seq[node1] = 0
	events := r.step(r.batch(node1, nil))

	if _, ok := r.incident(node1, KindNode); ok {
		t.Error("a node incident opened on an Agent restart; ADR-005 D2 makes it an event")
	}
	found := false
	for _, e := range events {
		if e.Type == EventObserver && e.Reason == ObserverAgentRestart && e.Target == node1 {
			found = true
		}
	}
	if !found {
		t.Error("no agent_restart observer event")
	}
	if got := r.phase(node1); got != AgentHealthy {
		t.Errorf("phase %s, want healthy", got)
	}
}

// TestNodeClassificationTable is the ADR-005 D2 classification table.
func TestNodeClassificationTable(t *testing.T) {
	tests := []struct {
		name string
		// setup runs after node-1 has been silent long enough to be
		// Unreachable; it decides what the other Agents saw.
		others func(r *rig)
		k8s    func(r *rig)
		want   string
	}{
		{
			name: "node failure suspected: the node's service fails from both other agents",
			others: func(r *rig) {
				r.cycles(2, func(agent string) []ProbeResult {
					if agent == node1 {
						return nil
					}
					return replace(agent, tCart, connectFail(tCart, "timeout", 2000))
				})
			},
			want: NodeCauseNodeFailureSuspected,
		},
		{
			name: "agent fault: the node's service is fine from the others and the node is Ready",
			others: func(r *rig) {
				r.cycles(2, func(agent string) []ProbeResult {
					if agent == node1 {
						return nil
					}
					return healthy(agent)
				})
			},
			want: NodeCauseAgentFault,
		},
		{
			name: "unknown: no observed service on the node",
			others: func(r *rig) {
				r.cycles(2, func(agent string) []ProbeResult {
					if agent == node1 {
						return nil
					}
					return healthy(agent)
				})
			},
			k8s: func(r *rig) {
				// Move the service off node-1.
				r.k8s.Pods[0].Node = node3
			},
			want: NodeCauseUnknown,
		},
		{
			name: "unknown: the Pod cache is stale, so the evidence cannot be read",
			others: func(r *rig) {
				r.cycles(2, func(agent string) []ProbeResult {
					if agent == node1 {
						return nil
					}
					return replace(agent, tCart, connectFail(tCart, "timeout", 2000))
				})
			},
			k8s: func(r *rig) {
				r.k8s.Stale = true
				r.k8s.Age = 30 * time.Second
			},
			want: NodeCauseUnknown,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.k8s != nil {
				tc.k8s(r)
			}
			r.cycle(healthy)
			tc.others(r)
			// 10s of probe cycles plus ticks to pass 15s of silence.
			r.ticks(6)
			if got := r.phase(node1); got != AgentUnreachable {
				t.Fatalf("setup: phase %s, want unreachable", got)
			}
			inc := r.mustIncident(node1, KindNode)
			if inc.Class != tc.want {
				t.Errorf("classification %q, want %q (evidence: %s / %v)", inc.Class, tc.want, inc.Evidence.Note, inc.Evidence.K8s)
			}
		})
	}
}

// TestNodeEvidenceCarriesNodeReady checks the ADR-005 D2 evidence K: the Node
// Ready condition and when it changed are in the evidence. Since TASK-017 the
// evidence is the one the incident opened with and does not change afterwards:
// it carries the condition as it was at that moment (still Ready=True, the
// kubelet's lease had not run out yet), and the later flip to Unknown does not
// rewrite it.
func TestNodeEvidenceCarriesNodeReady(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return replace(agent, tCart, connectFail(tCart, "timeout", 2000))
	})
	r.ticks(6)
	inc := r.mustIncident(node1, KindNode)
	opening := inc.Evidence.K8s
	hasReady := func(lines []string, state string) bool {
		for _, line := range lines {
			if containsSubstring(line, "Ready="+state) {
				return true
			}
		}
		return false
	}
	if !hasReady(opening, "True") {
		t.Errorf("opening evidence %v does not carry the Node Ready condition", opening)
	}

	// The Ready condition flips to Unknown later, as it does in a real
	// cluster roughly 50s in (ADR-005 D2 evidence K). The opening evidence is
	// not rewritten by it (TASK-017).
	r.k8s.Nodes[0].Ready = "Unknown"
	r.k8s.Nodes[0].ChangedAt = r.now
	r.tick()
	inc = r.mustIncident(node1, KindNode)
	if hasReady(inc.Evidence.K8s, "Unknown") || !hasReady(inc.Evidence.K8s, "True") {
		t.Errorf("evidence %v changed after the incident opened", inc.Evidence.K8s)
	}
	if len(inc.Evidence.Points) == 0 {
		t.Error("evidence carries no per-point probe results (ADR-005 D2 evidence P)")
	}
}

// TestMetricsErrorIsAnObserverEvent checks ADR-003 D5: a batch whose metric
// collection failed is still a heartbeat, and the failure is an observer
// event rather than a target verdict.
func TestMetricsErrorIsAnObserverEvent(t *testing.T) {
	r := newRig(t)
	b := r.batch(node1, nil)
	b.MetricsError = true
	r.step(b)
	if !r.hasObserver(ObserverMetricsUnavailable, node1) {
		t.Error("no metrics_unavailable observer event")
	}
	if got := r.phase(node1); got != AgentHealthy {
		t.Errorf("phase %s, want healthy", got)
	}
	// A second failing batch does not repeat the event.
	before := len(r.eventsOf(EventObserver, node1))
	r.advance(time.Second)
	b = r.batch(node1, nil)
	b.MetricsError = true
	r.step(b)
	if got := len(r.eventsOf(EventObserver, node1)); got != before {
		t.Errorf("observer events %d, want %d: the event is emitted on change", got, before)
	}
	r.advance(time.Second)
	r.step(r.batch(node1, nil))
	if !r.hasObserver(ObserverMetricsRecovered, node1) {
		t.Error("no metrics_recovered observer event")
	}
}

func containsSubstring(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
