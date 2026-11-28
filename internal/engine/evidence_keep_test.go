package engine

import (
	"reflect"
	"testing"
	"time"
)

// TASK-017: what justified opening an incident is kept, what justified closing
// it is kept next to it, and the same result is not listed twice.

// TestRecoveryDoesNotReplaceTheOpeningEvidence is (a) and (b): a node that
// comes back keeps the evidence it was judged Unreachable with, and the
// recovery judgment is recorded apart.
func TestRecoveryDoesNotReplaceTheOpeningEvidence(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	r.ticks(15)
	if r.phase(node1) != AgentUnreachable {
		t.Fatalf("setup: phase %s, want unreachable", r.phase(node1))
	}
	nodeInc := r.mustIncident(node1, KindNode)
	opening := nodeInc.Evidence
	if opening.Rule == "" || opening.RecoveryRule() {
		t.Fatalf("setup: opening evidence %+v is not a judgment of unreachable", opening)
	}
	if nodeInc.RecoveryEvidence != nil {
		t.Fatalf("an open incident already has recovery evidence: %+v", nodeInc.RecoveryEvidence)
	}
	opened := r.eventsOf(EventIncidentOpened, node1)
	if len(opened) != 1 || opened[0].Evidence == nil || !reflect.DeepEqual(*opened[0].Evidence, opening) {
		t.Fatalf("opened event evidence %+v, want the incident's %+v", opened[0].Evidence, opening)
	}

	// Two receipts: ADR-005 D4 recovery.
	r.advance(time.Second)
	r.step(r.batch(node1, nil))
	r.advance(2 * time.Second)
	r.step(r.batch(node1, nil))
	if _, open := r.incident(node1, KindNode); open {
		t.Fatal("node incident still open after recovery")
	}
	closed := r.eventsOf(EventIncidentClosed, node1)
	if len(closed) != 1 {
		t.Fatalf("%d close events, want 1", len(closed))
	}
	ev := closed[0]

	// (a) the opening evidence is what it was.
	if ev.Evidence == nil || !reflect.DeepEqual(*ev.Evidence, opening) {
		t.Errorf("closed event's evidence %+v changed from the opening evidence %+v", ev.Evidence, opening)
	}
	// (b) the recovery judgment is kept apart, and says it is a recovery.
	rec := ev.RecoveryEvidence
	if rec == nil {
		t.Fatal("closed event has no recovery evidence")
	}
	if rec.Rule != "ADR-005 D4 recovery" || rec.Actual == "" {
		t.Errorf("recovery evidence %+v, want the ADR-005 D4 recovery rule with a measured value", rec)
	}
	if rec.Rule == opening.Rule || rec.Actual == opening.Actual {
		t.Errorf("recovery evidence %+v repeats the opening one %+v", rec, opening)
	}
}

// RecoveryRule reports whether the evidence is a recovery judgment: the way the
// 2026-11-26 incidents showed their opening evidence overwritten.
func (e Evidence) RecoveryRule() bool { return e.Rule == "ADR-005 D4 recovery" }

// A service incident that is promoted keeps its opening evidence as well; the
// step is recorded by the updated event, which carries that step's evidence.
func TestPromotionDoesNotReplaceTheOpeningEvidence(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent != node1 {
			return healthy(agent)
		}
		return cartDown(agent)
	})
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Severity != SeveritySuspected {
		t.Fatalf("setup: severity %s, want suspected", inc.Severity)
	}
	opening := inc.Evidence

	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return cartDown(agent)
	})
	promoted := r.mustIncident(svcCart, KindAvailability)
	if promoted.Severity != SeverityDown {
		t.Fatalf("setup: severity %s, want down", promoted.Severity)
	}
	if !reflect.DeepEqual(promoted.Evidence, opening) {
		t.Errorf("promotion replaced the opening evidence: %+v -> %+v", opening, promoted.Evidence)
	}
	updates := r.eventsOf(EventIncidentUpdated, svcCart)
	if len(updates) == 0 || updates[len(updates)-1].Evidence == nil || updates[len(updates)-1].Evidence.Rule == opening.Rule {
		t.Errorf("the promotion left no record of its own evidence: %+v", updates)
	}
}

// A service incident that closes keeps its opening evidence too, and the
// recovery evidence is there when the close rule gave one.
func TestServiceCloseKeepsTheOpeningEvidence(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(4, func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, "refused", 1))
	})
	inc := r.mustIncident(svcCart, KindAvailability)
	opening := inc.Evidence
	r.cycles(14, healthy)
	if _, open := r.incident(svcCart, KindAvailability); open {
		t.Fatal("setup: the incident did not close")
	}
	closed := r.eventsOf(EventIncidentClosed, svcCart)
	if len(closed) != 1 {
		t.Fatalf("%d close events, want 1", len(closed))
	}
	if closed[0].Evidence == nil || !reflect.DeepEqual(*closed[0].Evidence, opening) {
		t.Errorf("close replaced the opening evidence: %+v -> %+v", opening, closed[0].Evidence)
	}
	if closed[0].RecoveryEvidence == nil || closed[0].RecoveryEvidence.Rule == "" {
		t.Errorf("no recovery evidence on the close event: %+v", closed[0].RecoveryEvidence)
	}
}

// (c) the evidence of a node lists the probe results of every service on it,
// so with two services on the node one Agent's answer came up twice. The same
// (agent, outcome, at) is stored once.
func TestNodeEvidenceListsAnAgentResultOnce(t *testing.T) {
	r := newRig(t)
	// A second service on node-1: the same two Agents probe both.
	r.k8s.Pods[1].Node = node1
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return healthy(agent)
	})
	r.ticks(6)
	inc := r.mustIncident(node1, KindNode)
	pts := inc.Evidence.Points
	if len(pts) == 0 {
		t.Fatal("no per-point results in the node evidence")
	}
	type key struct {
		agent, outcome string
		at             time.Time
	}
	seen := map[key]bool{}
	for _, p := range pts {
		k := key{p.Agent, p.Outcome, p.At}
		if seen[k] {
			t.Errorf("point %+v is listed twice: %+v", p, pts)
		}
		seen[k] = true
	}
	if len(pts) != 2 {
		t.Errorf("%d points, want one per other Agent (2): %+v", len(pts), pts)
	}
}

func TestDedupePoints(t *testing.T) {
	at := time.Date(2026, 11, 28, 1, 2, 3, 0, time.UTC)
	in := []PointResult{
		{Agent: "master-1", Outcome: "ok", At: at},
		{Agent: "master-2", Outcome: "ok", At: at},
		{Agent: "master-1", Outcome: "ok", At: at, Streak: 3}, // the same result again
		{Agent: "master-1", Outcome: "ok", At: at.Add(time.Second)},
		{Agent: "master-1", Outcome: "timeout", At: at},
	}
	got := dedupePoints(in)
	if len(got) != 4 || got[0].Agent != "master-1" || got[1].Agent != "master-2" || got[2].At != at.Add(time.Second) || got[3].Outcome != "timeout" {
		t.Errorf("dedupePoints = %+v", got)
	}
	if len(in) != 5 {
		t.Errorf("the input was changed: %+v", in)
	}
	// fit applies it, with and without a limit.
	for _, limit := range []int{0, 1 << 20} {
		if n := len((Evidence{Rule: "x", Points: in}).fit(limit).Points); n != 4 {
			t.Errorf("fit(%d) keeps %d points, want 4", limit, n)
		}
	}
}
