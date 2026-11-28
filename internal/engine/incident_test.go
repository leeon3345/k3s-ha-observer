package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// cartDown is a round where cartservice refuses the connection.
func cartDown(agent string) []ProbeResult {
	return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
}

// frontendBusinessFails is a round where frontend's health is fine but its
// home-page call returns 500: the ADR-006 D3 dependency signal.
func frontendBusinessFails(agent string) []ProbeResult {
	var out []ProbeResult
	for _, p := range healthy(agent) {
		if p.TargetID == tFrontend && p.Kind == wire.ProbeKindBusiness {
			continue
		}
		out = append(out, p)
	}
	return append(out, business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40))
}

// TestDependencyIncident is the ADR-006 D3 dependency row and its D6 close
// rule: health fine at two points or more, business call failing twice at two
// points or more.
func TestDependencyIncident(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycle(func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return frontendBusinessFails(agent)
	})
	if _, ok := r.incident(svcFrontend, KindDependency); ok {
		t.Fatal("dependency incident opened after one failing business call")
	}
	r.cycle(func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return frontendBusinessFails(agent)
	})
	inc := r.mustIncident(svcFrontend, KindDependency)
	if inc.Severity != SeverityWarn || inc.Class != CauseDependencySuspected {
		t.Fatalf("incident %s/%s, want warn/dependency_suspected", inc.Severity, inc.Class)
	}
	// ADR-006 D3: the services the home-page call passes through are listed
	// as candidates, not as the broken hop.
	if !containsSubstring(inc.Evidence.Note, svcCart) || !containsSubstring(inc.Evidence.Note, svcCatalog) {
		t.Errorf("evidence note %q does not list the related services", inc.Evidence.Note)
	}
	// The frontend's own availability is untouched: ADR-006 D3 gives it a
	// WARN beside its availability state, not instead of it.
	if got := r.serviceState(svcFrontend); got != ServiceUP {
		t.Errorf("frontend availability %s, want up", got)
	}

	r.cycles(2, healthy)
	if _, ok := r.incident(svcFrontend, KindDependency); ok {
		t.Error("dependency incident still open after the business call succeeded at every point")
	}
}

// TestDependencyAbsorbedWhenDownstreamOpensFirst is ADR-006 D7: a downstream
// outage is one incident, not two. The frontend is marked affected on the
// downstream incident and no dependency incident opens.
func TestDependencyAbsorbedWhenDownstreamOpensFirst(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// cartservice goes DOWN, and the frontend's home-page call starts failing
	// because of it.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		var out []ProbeResult
		for _, p := range cartDown(agent) {
			if p.TargetID == tFrontend && p.Kind == wire.ProbeKindBusiness {
				continue
			}
			out = append(out, p)
		}
		return append(out, business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40))
	})
	if _, ok := r.incident(svcFrontend, KindDependency); ok {
		t.Error("a dependency incident opened while the downstream service already had one (ADR-006 D7)")
	}
	cart := r.mustIncident(svcCart, KindAvailability)
	if !containsString(cart.DependencyOf, svcFrontend) {
		t.Errorf("downstream incident does not record the affected frontend: %v", cart.DependencyOf)
	}
}

// TestDependencyAbsorbedWhenItOpensFirst is the other order of ADR-006 D7: the
// dependency incident opens one or two seconds earlier and is then absorbed.
func TestDependencyAbsorbedWhenItOpensFirst(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// The business call fails first, while cartservice's own probes still
	// pass.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return frontendBusinessFails(agent)
	})
	dep := r.mustIncident(svcFrontend, KindDependency)

	// Now cartservice fails its own probes too.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		var out []ProbeResult
		for _, p := range cartDown(agent) {
			if p.TargetID == tFrontend && p.Kind == wire.ProbeKindBusiness {
				continue
			}
			out = append(out, p)
		}
		return append(out, business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40))
	})
	if _, ok := r.incident(svcFrontend, KindDependency); ok {
		t.Error("dependency incident still open after the downstream incident opened (ADR-006 D7 absorbs it)")
	}
	cart := r.mustIncident(svcCart, KindAvailability)
	closed := r.eventsOf(EventIncidentClosed, svcFrontend)
	if len(closed) != 1 {
		t.Fatalf("%d close events for the dependency incident, want 1", len(closed))
	}
	if closed[0].IncidentID != dep.ID {
		t.Errorf("closed %s, want %s", closed[0].IncidentID, dep.ID)
	}
	// What closed it is the recovery evidence (TASK-017); the opening evidence
	// of the dependency incident stays as it was.
	if closed[0].RecoveryEvidence == nil || !containsSubstring(closed[0].RecoveryEvidence.Note, cart.ID) {
		t.Errorf("close evidence %+v does not name the absorbing incident %s", closed[0].RecoveryEvidence, cart.ID)
	}
	if closed[0].Evidence == nil || containsSubstring(closed[0].Evidence.Note, cart.ID) {
		t.Errorf("the dependency incident's opening evidence was replaced by the close evidence: %+v", closed[0].Evidence)
	}
	if !containsString(cart.DependencyOf, svcFrontend) {
		t.Errorf("downstream incident does not record the affected frontend: %v", cart.DependencyOf)
	}
}

// TestNodeLinkWhenNodeOpensFirst is ADR-006 D7: the node incident and the
// service incidents of that node are linked, not suppressed.
func TestNodeLinkWhenNodeOpensFirst(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// node-1 stops sending; the other two see cartservice (which runs on
	// node-1) fail.
	r.cycles(4, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return cartDown(agent)
	})
	node := r.mustIncident(node1, KindNode)
	cart := r.mustIncident(svcCart, KindAvailability)
	if cart.NodeIncidentID != node.ID {
		t.Errorf("service incident links to %q, want the node incident %s", cart.NodeIncidentID, node.ID)
	}
	if !containsString(node.AffectedServices, svcCart) {
		t.Errorf("node incident does not list the affected service: %v", node.AffectedServices)
	}
	// Both stay open: ADR-006 D7 links, it does not suppress.
	if cart.Severity != SeverityDown {
		t.Errorf("service incident severity %s, want down", cart.Severity)
	}
}

// TestNodeLinkWhenServiceOpensFirst is the ordering ADR-006 D7 calls out: the
// service reaches DOWN in about ten seconds and the node Unreachable in
// fifteen, so the service incident usually opens first and is linked
// afterwards.
func TestNodeLinkWhenServiceOpensFirst(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return cartDown(agent)
	})
	cart := r.mustIncident(svcCart, KindAvailability)
	if _, ok := r.incident(node1, KindNode); ok {
		t.Fatal("setup: the node incident opened before the service one")
	}
	if cart.NodeIncidentID != "" {
		t.Fatalf("service incident already links to %q", cart.NodeIncidentID)
	}

	r.ticks(6)
	node := r.mustIncident(node1, KindNode)
	cart = r.mustIncident(svcCart, KindAvailability)
	if cart.NodeIncidentID != node.ID {
		t.Errorf("service incident links to %q, want the node incident %s", cart.NodeIncidentID, node.ID)
	}
	updates := r.eventsOf(EventIncidentUpdated, svcCart)
	found := false
	for _, e := range updates {
		if containsSubstring(e.Detail, "cause candidate: node failure") {
			found = true
		}
	}
	if !found {
		t.Error("no update event recording the node failure as a cause candidate")
	}
}

// TestNodeLinkUsesPlacementAtOpenTime is the ADR-006 D7 rule that the link is
// made from the Pod placement at the moment the node incident opened: a
// service that moved to another node afterwards is not linked.
func TestNodeLinkUsesPlacementAtOpenTime(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// node-1 goes quiet with no service on it at all.
	r.k8s.Pods[0].Node = node2
	r.cycles(4, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return cartDown(agent)
	})
	node := r.mustIncident(node1, KindNode)
	cart := r.mustIncident(svcCart, KindAvailability)
	if cart.NodeIncidentID != "" {
		t.Errorf("a service on another node was linked to node incident %s", node.ID)
	}
	if len(node.AffectedServices) != 0 {
		t.Errorf("node incident lists services it does not host: %v", node.AffectedServices)
	}
}

// TestPromotionAndDemotion is the ADR-006 D6 promotion and demotion rule: one
// incident whose severity moves, with the history and the worst level kept.
func TestPromotionAndDemotion(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// One point failing: Suspected.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent != node1 {
			return healthy(agent)
		}
		return cartDown(agent)
	})
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Severity != SeveritySuspected {
		t.Fatalf("severity %s, want suspected", inc.Severity)
	}

	// A second point starts failing: the same incident is promoted.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return cartDown(agent)
	})
	promoted := r.mustIncident(svcCart, KindAvailability)
	if promoted.ID != inc.ID {
		t.Fatalf("a second incident %s opened; ADR-006 D6 allows one per key", promoted.ID)
	}
	if promoted.Severity != SeverityDown {
		t.Fatalf("severity %s, want down", promoted.Severity)
	}

	// node-2 recovers: the incident is demoted, not closed.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent != node1 {
			return healthy(agent)
		}
		return cartDown(agent)
	})
	demoted := r.mustIncident(svcCart, KindAvailability)
	if demoted.Severity != SeveritySuspected {
		t.Errorf("severity %s, want suspected", demoted.Severity)
	}
	if demoted.MaxSeverity != SeverityDown {
		t.Errorf("max severity %s, want down", demoted.MaxSeverity)
	}
	want := []Severity{SeverityDown, SeveritySuspected}
	if len(demoted.SeverityChanges) != 2 {
		t.Fatalf("%d severity changes, want 2: %v", len(demoted.SeverityChanges), demoted.SeverityChanges)
	}
	for i, ch := range demoted.SeverityChanges {
		if ch.To != want[i] {
			t.Errorf("severity change %d to %s, want %s", i, ch.To, want[i])
		}
		if ch.At.IsZero() {
			t.Errorf("severity change %d has no time", i)
		}
	}
	// Promotion and demotion are updates of one incident, not new ones.
	if got := len(r.eventsOf(EventIncidentOpened, svcCart)); got != 1 {
		t.Errorf("%d open events, want 1", got)
	}
}

// TestOneIncidentPerKeyThroughALongOutage is the ADR-006 D6 duplicate
// suppression: every evaluation during an outage updates the incident instead
// of opening another.
func TestOneIncidentPerKeyThroughALongOutage(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(20, cartDown)
	if got := r.countOpen(KindAvailability); got != 1 {
		t.Errorf("%d availability incidents, want 1", got)
	}
	if got := len(r.eventsOf(EventIncidentOpened, svcCart)); got != 1 {
		t.Errorf("%d open events over 20 evaluations, want 1", got)
	}
}

// TestRecurrenceIsMarked is the ADR-006 D6 recurrence rule: reopening within
// sixty seconds of a close is marked and names the previous incident.
func TestRecurrenceIsMarked(t *testing.T) {
	tests := []struct {
		name string
		// quiet is how long the node stays healthy between the two outages.
		quiet          time.Duration
		wantRecurrence bool
	}{
		{name: "reopened 16s after the close", quiet: 0, wantRecurrence: true},
		{name: "reopened 46s after the close", quiet: 30 * time.Second, wantRecurrence: true},
		{name: "reopened 76s after the close", quiet: 60 * time.Second, wantRecurrence: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.heartbeatAll()
			r.ticks(15)
			first := r.mustIncident(node1, KindNode)

			// Two receipts recover it.
			r.advance(time.Second)
			r.step(r.batch(node1, nil))
			r.advance(time.Second)
			r.step(r.batch(node1, nil))
			closedAt := r.now
			if _, ok := r.incident(node1, KindNode); ok {
				t.Fatal("setup: node incident did not close")
			}

			// Stay healthy for a while, then go silent again.
			for r.now.Before(closedAt.Add(tc.quiet)) {
				r.advance(time.Second)
				r.step(r.batch(node1, nil))
			}
			r.ticks(16)
			second := r.mustIncident(node1, KindNode)
			if second.ID == first.ID {
				t.Fatalf("the same incident %s reopened; a close is final (ADR-006 D6)", first.ID)
			}
			if second.Recurrence != tc.wantRecurrence {
				t.Errorf("recurrence %t, want %t (opened %s after the close)",
					second.Recurrence, tc.wantRecurrence, second.OpenedAt.Sub(closedAt))
			}
			if tc.wantRecurrence && second.PreviousID != first.ID {
				t.Errorf("previous incident %q, want %s", second.PreviousID, first.ID)
			}
			if !tc.wantRecurrence && second.PreviousID != "" {
				t.Errorf("previous incident %q set outside the recurrence window", second.PreviousID)
			}
		})
	}
}

// TestIncidentKeyTargets checks the ADR-006 D6 target definitions: a service
// for availability, latency and dependency; a container or node for resources;
// a node for a node incident.
func TestIncidentKeyTargets(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// node-1 stops sending; the other two see cartservice refuse connections
	// and productcatalogservice answer slowly, and report overloaded metrics.
	for range 4 {
		r.advance(5 * time.Second)
		var batches []Batch
		for _, agent := range r.agents {
			if agent == node1 {
				continue
			}
			probes := replaceMany(agent, map[string][]ProbeResult{
				tCart:    connectFail(tCart, wire.ProbeOutcomeRefused, 1),
				tCatalog: slowRound(tCatalog, 2, 300),
			})
			var samples []MetricSample
			if agent == node2 {
				samples = []MetricSample{
					containerSample(wire.MetricCPUUsageCores, 0.95*cpuLimitCores, r.now),
					nodeSample(node2, wire.MetricCPUUsageRatio, 0.95, r.now),
				}
			}
			batches = append(batches, r.batch(agent, probes, samples...))
		}
		r.step(batches...)
	}

	want := map[IncidentKey]bool{
		{Target: svcCart, Kind: KindAvailability}:      false,
		{Target: svcCatalog, Kind: KindLatency}:        false,
		{Target: cartContainer, Kind: KindResourceCPU}: false,
		{Target: node2, Kind: KindResourceCPU}:         false,
		{Target: node1, Kind: KindNode}:                false,
	}
	for _, inc := range r.st.Incidents() {
		if _, ok := want[inc.Key]; !ok {
			t.Errorf("unexpected incident key %+v", inc.Key)
			continue
		}
		want[inc.Key] = true
	}
	for key, found := range want {
		if !found {
			t.Errorf("no incident for key %+v", key)
		}
	}
}

// TestEvidenceFitsTheStoreLimit checks the ADR-007 K3 bound: the evidence is
// trimmed to fit rather than handed to the store to refuse.
func TestEvidenceFitsTheStoreLimit(t *testing.T) {
	ev := Evidence{
		Rule:      "ADR-006 D2 DOWN",
		Threshold: strings.Repeat("t", 400),
		Actual:    strings.Repeat("a", 400),
		Note:      strings.Repeat("n", 400),
	}
	for i := range 200 {
		ev.Points = append(ev.Points, PointResult{
			Agent:   "agent-" + string(rune('a'+i%26)),
			Outcome: strings.Repeat("o", 50),
			Streak:  i,
			At:      base,
		})
		ev.K8s = append(ev.K8s, strings.Repeat("k", 80))
	}
	if ev.Size() <= 2048 {
		t.Fatalf("test evidence is only %d bytes; it has to exceed the limit", ev.Size())
	}
	got := ev.fit(2048)
	if got.Size() > 2048 {
		t.Errorf("trimmed evidence is %d bytes, want at most 2048", got.Size())
	}
	if !got.Truncated {
		t.Error("trimmed evidence is not marked truncated")
	}
	if got.Rule != ev.Rule {
		t.Errorf("rule %q was cut; the rule name is what makes the row readable", got.Rule)
	}
}

// TestRealEvidenceStaysInsideTheLimit checks the same bound on evidence the
// engine actually builds.
func TestRealEvidenceStaysInsideTheLimit(t *testing.T) {
	r := newRig(t)
	// Twelve nodes, so the per-point list is long.
	r.agents = nil
	for i := range 12 {
		name := "node-" + string(rune('a'+i))
		r.agents = append(r.agents, name)
		r.k8s.Nodes = append(r.k8s.Nodes, NodeInfo{Name: name, Ready: "True"})
	}
	r.cycle(healthy)
	r.cycles(2, cartDown)
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Evidence.Size() > r.st.Config().MaxEvidenceBytes {
		t.Errorf("evidence is %d bytes, over the %d limit", inc.Evidence.Size(), r.st.Config().MaxEvidenceBytes)
	}
	// The evidence ADR-006 D6 names must all be there.
	if inc.Evidence.Rule == "" || inc.Evidence.Threshold == "" || inc.Evidence.Actual == "" {
		t.Errorf("evidence is missing the rule, the threshold or the actual value: %+v", inc.Evidence)
	}
	if len(inc.Evidence.Points) == 0 {
		t.Error("evidence carries no per-point results")
	}
	if inc.Evidence.ResultAt.IsZero() {
		t.Error("evidence carries no result time")
	}
}

// TestNodeLinkSurvivesTheNodeIncidentClosing checks that the recorded cause
// candidate is not erased when the node comes back: a service that is still
// DOWN went down during that node failure, and ADR-006 D6 keeps the judgment
// evidence on the incident.
func TestNodeLinkSurvivesTheNodeIncidentClosing(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(4, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return cartDown(agent)
	})
	node := r.mustIncident(node1, KindNode)
	if got := r.mustIncident(svcCart, KindAvailability).NodeIncidentID; got != node.ID {
		t.Fatalf("setup: service incident links to %q, want %s", got, node.ID)
	}

	// The node's Agent comes back, but cartservice is still refusing.
	r.advance(time.Second)
	r.step(r.batch(node1, cartDown(node1)))
	r.advance(2 * time.Second)
	r.step(r.batch(node1, cartDown(node1)))
	if r.phase(node1) != AgentHealthy {
		t.Fatalf("setup: node phase %s, want healthy", r.phase(node1))
	}
	if _, ok := r.incident(node1, KindNode); ok {
		t.Fatal("setup: node incident did not close")
	}

	cart := r.mustIncident(svcCart, KindAvailability)
	if cart.NodeIncidentID != node.ID {
		t.Errorf("cause candidate %q was erased when the node incident closed, want %s", cart.NodeIncidentID, node.ID)
	}
}
