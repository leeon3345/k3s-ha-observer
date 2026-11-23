package engine

import (
	"reflect"
	"testing"
	"time"
)

// downNode1 returns a rig, with the given Config, whose node1 has been silent
// long enough for the node incident to be open.
func downNode1(t *testing.T, cfg Config) *rig {
	t.Helper()
	r := newRig(t)
	r.st = New(cfg)
	r.heartbeatAll()
	// node1 is silent; the other two keep reporting, so only node1 fails.
	for range 15 {
		r.advance(time.Second)
		r.step(r.batch(node2, nil), r.batch(node3, nil))
	}
	if r.phase(node1) != AgentUnreachable {
		t.Fatalf("setup: node1 phase %s, want unreachable", r.phase(node1))
	}
	return r
}

// storedLast is what the database would hold for the Agents of r: the last
// state of every Agent (TASK-015 targets_state).
func storedLast(r *rig) map[TargetKey]string {
	last := map[TargetKey]string{}
	for _, a := range r.st.Agents() {
		last[TargetKey{Kind: KindAgent, Target: a.AgentID}] = string(a.Phase)
	}
	return last
}

// TestIncidentIDPrefix is TASK-015 AC4: the prefix goes into the ID, two
// prefixes never meet, and no prefix keeps the form the earlier tests name.
func TestIncidentIDPrefix(t *testing.T) {
	a := downNode1(t, Config{IDPrefix: "aaaa1111"})
	b := downNode1(t, Config{IDPrefix: "bbbb2222"})
	plain := downNode1(t, Config{})

	ida := a.mustIncident(node1, KindNode).ID
	idb := b.mustIncident(node1, KindNode).ID
	if ida != "inc-aaaa1111-000001" || idb != "inc-bbbb2222-000001" {
		t.Errorf("IDs %q and %q, want inc-<prefix>-000001", ida, idb)
	}
	if ida == idb {
		t.Error("two Hub instances produced the same incident ID")
	}
	if got := plain.mustIncident(node1, KindNode).ID; got != "inc-000001" {
		t.Errorf("ID without a prefix %q, want inc-000001", got)
	}
}

// restarted builds the rig of a new Hub instance that starts from a restore:
// the Hub has just started, so the ADR-005 D1 grace is running.
func restarted(t *testing.T, old *rig, cfg Config) *rig {
	t.Helper()
	r := newRig(t)
	r.now = old.now
	r.st = Restore(cfg, old.st.Incidents(), storedLast(old))
	r.hub = HubInfo{StartedAt: old.now, TokenReviewOKAt: old.now}
	return r
}

// TestRestoreContinuesOpenIncident is the engine half of TASK-015 AC3: the
// incident that was open stays open under its ID, the grace holds back every
// new judgment, and when the node comes back the same incident closes.
func TestRestoreContinuesOpenIncident(t *testing.T) {
	old := downNode1(t, Config{IDPrefix: "aaaa1111"})
	open := old.mustIncident(node1, KindNode)

	r := restarted(t, old, Config{IDPrefix: "bbbb2222"})
	if got, ok := r.incident(node1, KindNode); !ok || got.ID != open.ID {
		t.Fatalf("restored incident %v (found %v), want the open %s", got.ID, ok, open.ID)
	}
	if r.phase(node1) != AgentUnreachable {
		t.Fatalf("restored node1 phase %s, want unreachable", r.phase(node1))
	}

	// Inside the grace: nobody reports, and still nothing new is judged.
	for range 14 {
		for _, e := range r.tick() {
			if e.Type == EventStateTransition || e.Type == EventIncidentOpened {
				t.Fatalf("event %s %s %s -> %s during the grace", e.Type, e.Kind, e.Target, e.To)
			}
		}
	}
	if got := r.mustIncident(node1, KindNode); got.ID != open.ID {
		t.Fatalf("incident %s replaced %s during the grace", got.ID, open.ID)
	}
	for _, id := range []string{node2, node3} {
		if r.phase(id) != AgentHealthy {
			t.Errorf("%s phase %s during the grace, want healthy", id, r.phase(id))
		}
	}

	// node1 comes back: two receipts close the incident that was restored.
	r.advance(time.Second)
	r.step(r.batch(node1, nil))
	r.advance(2 * time.Second)
	r.step(r.batch(node1, nil))
	if _, ok := r.incident(node1, KindNode); ok {
		t.Fatal("restored node incident still open after two receipts")
	}
	closed := r.eventsOf(EventIncidentClosed, node1)
	if len(closed) != 1 || closed[0].IncidentID != open.ID {
		t.Fatalf("close events %+v, want one for %s", closed, open.ID)
	}
}

// TestRestoreKeepsNewIDsApart: an incident opened after the restart gets the
// new prefix, so it cannot meet the restored one.
func TestRestoreKeepsNewIDsApart(t *testing.T) {
	old := downNode1(t, Config{IDPrefix: "aaaa1111"})
	r := restarted(t, old, Config{IDPrefix: "bbbb2222"})
	r.hub = HubInfo{StartedAt: old.now.Add(-time.Hour), TokenReviewOKAt: old.now.Add(-time.Hour)}
	// node2 reports once and then goes silent long enough to become
	// Unreachable, while node3 keeps reporting.
	r.step(r.batch(node2, nil), r.batch(node3, nil))
	for range 20 {
		r.advance(time.Second)
		r.step(r.batch(node3, nil))
	}
	var fresh Incident
	for _, inc := range r.st.Incidents() {
		if inc.Key == (IncidentKey{Target: node2, Kind: KindNode}) {
			fresh = inc
		}
	}
	if fresh.ID != "inc-bbbb2222-000001" {
		t.Fatalf("incident opened after the restart is %q, want inc-bbbb2222-000001", fresh.ID)
	}
}

// TestRestoreIsDeterministic is TASK-009 AC2 (e) for Restore: the same
// arguments give the same state, and the same input then gives the same events.
func TestRestoreIsDeterministic(t *testing.T) {
	old := downNode1(t, Config{IDPrefix: "aaaa1111"})
	open := old.st.Incidents()
	last := storedLast(old)

	a := Restore(Config{IDPrefix: "bbbb2222"}, open, last)
	b := Restore(Config{IDPrefix: "bbbb2222"}, open, last)
	if !reflect.DeepEqual(a.Incidents(), b.Incidents()) || !reflect.DeepEqual(a.Agents(), b.Agents()) {
		t.Fatal("two restores of the same input differ")
	}

	in := Input{Hub: HubInfo{StartedAt: old.now, TokenReviewOKAt: old.now}, K8s: old.k8s, Targets: old.targets}
	_, ea := Step(a, in, old.now.Add(time.Second))
	_, eb := Step(b, in, old.now.Add(time.Second))
	if !reflect.DeepEqual(ea, eb) {
		t.Fatalf("same restored state and input gave different events:\n%+v\n%+v", ea, eb)
	}
}

// TestRestoreNodeIncidentWithoutAgentState: with no stored Agent state the
// open node incident still restores the Agent as Unreachable, or nothing could
// ever close the incident.
func TestRestoreNodeIncidentWithoutAgentState(t *testing.T) {
	old := downNode1(t, Config{})
	st := Restore(Config{}, old.st.Incidents(), nil)
	ag, ok := st.Agent(node1)
	if !ok || ag.Phase != AgentUnreachable {
		t.Fatalf("restored node1 %+v (found %v), want unreachable", ag, ok)
	}
}

// TestRestoreLeavesServiceStateOut: a restored "down" would be reported as a
// recovery in the first Step, because with no fresh probe result the engine
// computes "up". The service state is not restored; the open incident is.
func TestRestoreLeavesServiceStateOut(t *testing.T) {
	last := map[TargetKey]string{{Kind: KindService, Target: svcCart}: string(ServiceDOWN)}
	r := newRig(t)
	r.st = Restore(Config{}, nil, last)
	for _, e := range r.step() {
		if e.Type == EventStateTransition && e.Kind == KindService {
			t.Fatalf("service transition %s -> %s in the first Step after a restore", e.From, e.To)
		}
	}
}

// TestRestoreIgnoresClosedAndUnknown: closed incidents and states the engine
// does not know are not put into the state.
func TestRestoreIgnoresClosedAndUnknown(t *testing.T) {
	closed := Incident{ID: "inc-x-000001", Key: IncidentKey{Target: node1, Kind: KindNode}, Closed: true}
	st := Restore(Config{}, []Incident{closed}, map[TargetKey]string{
		{Kind: KindAgent, Target: node2}: "bogus",
		{Kind: "other", Target: "x"}:     "up",
	})
	if len(st.Incidents()) != 0 {
		t.Errorf("restored %d incidents, want 0", len(st.Incidents()))
	}
	if _, ok := st.Agent(node2); ok {
		t.Error("an unknown Agent phase was restored")
	}
}
