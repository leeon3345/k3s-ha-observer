package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// TASK-009 AC4: the experiment scenarios, as input sequences. Each one checks
// the number of incidents, their classification and their links, which is
// what ADR-006 V1 to V8 ask the experiments to show.
//
// These are the engine's half of the experiments. The real E1 to E5 runs are
// the human's (TASK-013); what is checked here is that the rules turn the
// expected observations into the expected incidents.

// assertOpen checks the whole set of open incidents, so a scenario also fails
// when it opens something nobody asked for (ADR-006 V8: one incident per
// (target, kind) per fault).
func (r *rig) assertOpen(want ...IncidentKey) {
	r.t.Helper()
	got := map[IncidentKey]Incident{}
	for _, inc := range r.st.Incidents() {
		got[inc.Key] = inc
	}
	for _, key := range want {
		if _, ok := got[key]; !ok {
			r.t.Errorf("no open incident for %+v", key)
			continue
		}
		delete(got, key)
	}
	for key, inc := range got {
		r.t.Errorf("unexpected open incident %s for %+v (%s/%s)", inc.ID, key, inc.Severity, inc.Class)
	}
}

// TestScenarioE2PodDeleteShortRestart is E2: a Pod is deleted and comes back
// between two probe rounds, so one probe round fails. ADR-006 D2's
// short-restart rule has to record it, and the frontend's failing home-page
// call must not become a second incident (ADR-006 D7).
func TestScenarioE2PodDeleteShortRestart(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)

	// kubectl delete pod: a new Pod with a new UID takes over, and the
	// restart is visible in the cache.
	r.k8s.Pods[0].UID = "uid-cart-restarted"
	r.k8s.Pods[0].Name = "cartservice-zzz"

	// One probe round catches the gap; the home-page call fails for two
	// rounds because cartservice was briefly gone.
	r.cycle(func(agent string) []ProbeResult {
		return replaceMany(agent, map[string][]ProbeResult{
			tCart:     connectFail(tCart, wire.ProbeOutcomeRefused, 1),
			tFrontend: append(okRound(tFrontend), business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40)),
		})
	})
	r.cycle(func(agent string) []ProbeResult {
		return replaceMany(agent, map[string][]ProbeResult{
			tFrontend: append(okRound(tFrontend), business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40)),
		})
	})

	// One incident, on cartservice, classified as a short restart.
	r.assertOpen(IncidentKey{Target: svcCart, Kind: KindAvailability})
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Class != CauseShortRestart {
		t.Errorf("classification %q, want %q", inc.Class, CauseShortRestart)
	}
	if inc.MaxSeverity != SeverityDown {
		t.Errorf("max severity %s, want down", inc.MaxSeverity)
	}
	// ADR-006 D7: the frontend is recorded as affected on that one incident
	// instead of opening a dependency incident of its own.
	if !containsString(inc.DependencyOf, svcFrontend) {
		t.Errorf("affected services %v do not include the frontend", inc.DependencyOf)
	}
	// ADR-006 D2: the outage time is the first failing result and the
	// recovery time the first normal one.
	if inc.FirstSignalAt.IsZero() {
		t.Error("no first-signal time recorded")
	}

	// Everything recovers.
	r.cycles(16, healthy)
	r.assertOpen()
	if got := len(r.eventsOf(EventIncidentOpened, "")); got != 1 {
		t.Errorf("%d incidents opened over the whole scenario, want 1", got)
	}
}

// TestScenarioE3Latency is E3: tc netem delay on one service. One latency
// incident, and nothing else — every probe still succeeds, so availability
// must stay UP.
func TestScenarioE3Latency(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// 300ms health responses at every point: well over the 60ms threshold the
	// configured initial baseline gives.
	r.cycles(3, func(agent string) []ProbeResult {
		return replace(agent, tCart, slowRound(tCart, 2, 300))
	})

	r.assertOpen(IncidentKey{Target: svcCart, Kind: KindLatency})
	if got := r.serviceState(svcCart); got != ServiceUP {
		t.Errorf("availability %s, want up: a slow service is not an unavailable one", got)
	}
	inc := r.mustIncident(svcCart, KindLatency)
	if inc.Severity != SeverityWarn {
		t.Errorf("severity %s, want warn", inc.Severity)
	}
	if len(inc.Evidence.Points) < 2 {
		t.Errorf("evidence has %d point results, want at least the two points that fired", len(inc.Evidence.Points))
	}
	if !containsSubstring(inc.Evidence.Threshold, "x3") {
		t.Errorf("evidence threshold %q does not state the rule", inc.Evidence.Threshold)
	}

	// The delay is removed.
	r.cycles(2, healthy)
	r.assertOpen()
}

// TestScenarioE4DependencyFailure is E4: the frontend's calls to one
// downstream service are blocked, so its health probe still passes while the
// home-page call fails. ADR-006 D3 classifies that as a dependency, and the
// downstream service's own probes still pass, so it has no incident.
func TestScenarioE4DependencyFailure(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return replaceMany(agent, map[string][]ProbeResult{
			tFrontend: append(okRound(tFrontend), business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40)),
		})
	})

	r.assertOpen(IncidentKey{Target: svcFrontend, Kind: KindDependency})
	inc := r.mustIncident(svcFrontend, KindDependency)
	if inc.Class != CauseDependencySuspected {
		t.Errorf("classification %q, want %q", inc.Class, CauseDependencySuspected)
	}
	if got := r.serviceState(svcFrontend); got != ServiceUP {
		t.Errorf("frontend availability %s, want up: its own health probe passes", got)
	}
	if got := r.serviceState(svcCatalog); got != ServiceUP {
		t.Errorf("downstream availability %s, want up: its own probes pass", got)
	}
	// ADR-006 D3: the services the home-page call passes through are
	// candidates. Naming the broken hop needs an observed conntrack edge
	// (ADR-011), which this build does not have.
	if !containsSubstring(inc.Evidence.Note, "candidates") {
		t.Errorf("evidence note %q does not mark the related services as candidates", inc.Evidence.Note)
	}

	// A business call that times out is the same classification (ADR-006 D3).
	r.cycles(2, healthy)
	r.assertOpen()
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 {
			return healthy(agent)
		}
		return replaceMany(agent, map[string][]ProbeResult{
			tFrontend: append(okRound(tFrontend), business(tFrontend, wire.ProbeOutcomeTimeout, 0, 4000)),
		})
	})
	again := r.mustIncident(svcFrontend, KindDependency)
	if again.ID == inc.ID {
		t.Error("the closed dependency incident was reopened instead of a new one (ADR-006 D6)")
	}
	if !again.Recurrence {
		t.Error("the second dependency incident is not marked a recurrence")
	}
}

// TestScenarioE5NodeStopped is E5: a node is stopped or isolated. No
// heartbeat from its Agent, and its service fails from the other two points.
// ADR-005 D2 classifies the node, ADR-006 D7 links the service incident to
// it, and neither is suppressed.
func TestScenarioE5NodeStopped(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// node-1 is stopped. cartservice runs there, so the other two Agents see
	// it fail; their own services are unaffected.
	stopped := r.now
	r.cycles(4, func(agent string) []ProbeResult {
		if agent == node1 {
			return nil
		}
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000))
	})

	r.assertOpen(
		IncidentKey{Target: node1, Kind: KindNode},
		IncidentKey{Target: svcCart, Kind: KindAvailability},
	)
	node := r.mustIncident(node1, KindNode)
	cart := r.mustIncident(svcCart, KindAvailability)

	if node.Class != NodeCauseNodeFailureSuspected {
		t.Errorf("node classification %q, want %q", node.Class, NodeCauseNodeFailureSuspected)
	}
	if !containsString(node.AffectedServices, svcCart) {
		t.Errorf("node incident affected services %v do not include the service on it", node.AffectedServices)
	}
	if cart.NodeIncidentID != node.ID {
		t.Errorf("service incident links to %q, want the node incident %s", cart.NodeIncidentID, node.ID)
	}
	if cart.Severity != SeverityDown {
		t.Errorf("service severity %s, want down: ADR-006 D7 links, it does not suppress", cart.Severity)
	}
	// ADR-005 D1: within the 20s target.
	if got := node.OpenedAt.Sub(stopped); got > 20*time.Second {
		t.Errorf("node Unreachable %s after the stop, target 20s", got)
	}
	// ADR-005 D2: the other points' results are in the evidence.
	if len(node.Evidence.Points) == 0 {
		t.Error("node evidence carries no per-point probe results")
	}

	// The node comes back: the buffered batches arrive late and must not
	// change the present, then two timely receipts recover the node
	// (ADR-005 D4, ADR-006 D1).
	r.advance(time.Second)
	late := r.batch(node1, replace(node1, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000)))
	late.QueueWaitMS = 45000
	late.Attempt = 4
	r.step(late)
	if _, ok := r.incident(node1, KindNode); !ok {
		t.Error("node incident closed on one receipt")
	}
	r.advance(2 * time.Second)
	r.step(r.batch(node1, healthy(node1)))
	if got := r.phase(node1); got != AgentHealthy {
		t.Fatalf("phase %s after two receipts, want healthy", got)
	}
	r.cycles(16, healthy)
	r.assertOpen()
	if !r.hasObserver(ObserverLateBatch, node1) {
		t.Error("the buffered batch was not recorded as a late arrival")
	}
}

// TestScenarioE1CPUOverload is E1: CPU load on one container. It is listed
// under ADR-006 V3 rather than TASK-009 AC4, and is here because it is the
// one scenario driven entirely by metrics.
func TestScenarioE1CPUOverload(t *testing.T) {
	r := newRig(t)
	// The probes keep passing: an overloaded container is still answering.
	r.cycle(healthy)
	for range 4 {
		// The kubelet refreshes its Summary about every 6s (ADR-006 Context),
		// so that is the sample interval here.
		r.advance(6 * time.Second)
		var batches []Batch
		for _, agent := range r.agents {
			var samples []MetricSample
			if agent == node1 {
				// The node hosting the container reports its metrics
				// (ADR-003 D4).
				samples = []MetricSample{
					containerSample(wire.MetricCPUUsageCores, 0.95*cpuLimitCores, r.now),
					{
						Kind: wire.MetricTargetPod, Namespace: "boutique", Pod: "cartservice-aaa",
						Name: wire.MetricCPUPSISomeAvg10, Value: 65.25, ObservedAt: r.now,
					},
				}
			}
			batches = append(batches, r.batch(agent, healthy(agent), samples...))
		}
		r.step(batches...)
	}
	r.assertOpen(IncidentKey{Target: cartContainer, Kind: KindResourceCPU})
	inc := r.mustIncident(cartContainer, KindResourceCPU)
	if inc.Severity != SeverityWarn {
		t.Errorf("severity %s, want warn", inc.Severity)
	}
	if !containsSubstring(inc.Evidence.Note, "psi some.avg10 65.25") {
		t.Errorf("evidence note %q does not carry the psi reading (ADR-006 D5)", inc.Evidence.Note)
	}
	if got := r.serviceState(svcCart); got != ServiceUP {
		t.Errorf("availability %s, want up: overload is reported apart from availability", got)
	}
}

// TestClosedEventCarriesRecoveredAt: the close event carries the first normal
// result's time as a field, not only in Detail. A short restart keeps
// updating the incident until the Step that closes it, so the state before
// that Step has no recovery time and the Hub can only learn it from the
// event (TASK-013 E2-a dry run, 2026-11-23).
func TestClosedEventCarriesRecoveredAt(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.k8s.Pods[0].UID = "uid-cart-restarted"
	r.k8s.Pods[0].Name = "cartservice-zzz"
	r.cycle(func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
	})
	r.cycles(16, healthy)
	r.assertOpen()

	closed := r.eventsOf(EventIncidentClosed, svcCart)
	if len(closed) != 1 {
		t.Fatalf("%d close events for %s, want 1", len(closed), svcCart)
	}
	e := closed[0]
	if e.RecoveredAt.IsZero() {
		t.Fatal("close event has no RecoveredAt")
	}
	if e.RecoveredAt.After(e.At) {
		t.Errorf("RecoveredAt %s is after the close %s", e.RecoveredAt, e.At)
	}
	want := "recovered at " + e.RecoveredAt.Format(time.RFC3339)
	if !strings.HasPrefix(e.Detail, want) {
		t.Errorf("Detail %q does not start with %q", e.Detail, want)
	}
}
