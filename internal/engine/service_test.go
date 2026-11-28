package engine

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// TestAvailabilityTable is the ADR-006 D2 state table, every row.
//
//	DOWN      | two or more points with two consecutive failures each
//	Suspected | one point with two consecutive failures, or only one point
//	          | has results and it fails
//	UP        | anything else
func TestAvailabilityTable(t *testing.T) {
	tests := []struct {
		name string
		// failing lists the Agents whose probe of cartservice fails.
		failing []string
		// silent lists the Agents that stop sending entirely, so their
		// points have no results.
		silent []string
		// rounds is how many probe periods the failure lasts.
		rounds int
		want   ServiceState
	}{
		{
			name:    "one failure at one point is not enough",
			failing: []string{node1},
			rounds:  1,
			want:    ServiceUP,
		},
		{
			name:    "two consecutive failures at one point: Suspected",
			failing: []string{node1},
			rounds:  2,
			want:    ServiceSuspected,
		},
		{
			name:    "one failure at two points is not enough",
			failing: []string{node1, node2},
			rounds:  1,
			want:    ServiceUP,
		},
		{
			name:    "two consecutive failures at two points: DOWN",
			failing: []string{node1, node2},
			rounds:  2,
			want:    ServiceDOWN,
		},
		{
			name:    "all three points failing: DOWN",
			failing: []string{node1, node2, node3},
			rounds:  2,
			want:    ServiceDOWN,
		},
		{
			name:    "two points with results, both failing: DOWN",
			failing: []string{node1, node2},
			silent:  []string{node3},
			rounds:  2,
			want:    ServiceDOWN,
		},
		{
			name:    "two points with results, one failing: Suspected",
			failing: []string{node1},
			silent:  []string{node3},
			rounds:  2,
			want:    ServiceSuspected,
		},
		{
			name:    "only one point has results and it fails: Suspected",
			failing: []string{node1},
			silent:  []string{node2, node3},
			rounds:  2,
			want:    ServiceSuspected,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			fails := set(tc.failing)
			silent := set(tc.silent)
			r.cycle(healthy)
			r.cycles(tc.rounds, func(agent string) []ProbeResult {
				if silent[agent] {
					// The Agent keeps sending nothing at all. Its heartbeat
					// stops too, which is what a stopped Agent looks like.
					return nil
				}
				if fails[agent] {
					return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
				}
				return healthy(agent)
			})
			if got := r.serviceState(svcCart); got != tc.want {
				t.Errorf("service state %s, want %s", got, tc.want)
			}
		})
	}
}

// TestDownCappedWhenTwoAgentsAreOut is the ADR-006 D2 rule that two or more
// Agents out of touch stop the engine at Suspected: with only one third of the
// cluster reporting, "two points agree" is not a majority of anything.
//
// It needs a fourth node: on three nodes two Unreachable Agents leave one
// point, which is Suspected by the row above anyway.
func TestDownCappedWhenTwoAgentsAreOut(t *testing.T) {
	r := newRig(t)
	const node4 = "worker-3"
	r.agents = append(r.agents, node4)
	r.k8s.Nodes = append(r.k8s.Nodes, NodeInfo{Name: node4, Ready: "True"})

	cartFails := func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
	}
	r.cycle(healthy)
	// All four Agents report; node-1 and node-2 see cartservice fail twice.
	r.cycles(2, func(agent string) []ProbeResult {
		if agent == node3 || agent == node4 {
			return healthy(agent)
		}
		return cartFails(agent)
	})
	if got := r.serviceState(svcCart); got != ServiceDOWN {
		t.Fatalf("setup: service %s, want down while all four Agents report", got)
	}
	// Now node-3 and node-4 stop sending entirely and reach Unreachable,
	// while node-1 and node-2 keep reporting the same failure.
	r.cycles(4, func(agent string) []ProbeResult {
		if agent == node3 || agent == node4 {
			return nil
		}
		return cartFails(agent)
	})
	if r.phase(node3) != AgentUnreachable || r.phase(node4) != AgentUnreachable {
		t.Fatalf("setup: phases %s/%s, want unreachable", r.phase(node3), r.phase(node4))
	}
	if got := r.serviceState(svcCart); got != ServiceSuspected {
		t.Errorf("service state %s, want suspected: two Agents Unreachable cap the verdict (ADR-006 D2)", got)
	}
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Severity != SeveritySuspected {
		t.Errorf("incident severity %s, want suspected", inc.Severity)
	}
	if inc.MaxSeverity != SeverityDown {
		t.Errorf("max severity %s, want down: demotion keeps the worst it reached (ADR-006 D6)", inc.MaxSeverity)
	}
}

// TestStaleResultsStopCounting is the ADR-006 D1 freshness rule: a point whose
// newest result is older than the freshness window is "결과 없음", its
// consecutive count goes back to zero, and an empty point is not a failure.
func TestStaleResultsStopCounting(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
	})
	if got := r.serviceState(svcCart); got != ServiceDOWN {
		t.Fatalf("setup: service %s, want down", got)
	}
	inc := r.mustIncident(svcCart, KindAvailability)

	// The Agents keep their heartbeat but stop probing (no targets, say), so
	// the results age out.
	for range 16 {
		r.advance(time.Second)
		var batches []Batch
		for _, a := range r.agents {
			batches = append(batches, r.batch(a, nil))
		}
		r.step(batches...)
	}
	if got := r.serviceState(svcCart); got != ServiceUP {
		t.Errorf("service state %s, want up: a point with no results is not a failing point", got)
	}
	// The incident is not closed on an absence of evidence: closing needs two
	// points reporting a low error rate (ADR-006 D6).
	got := r.mustIncident(svcCart, KindAvailability)
	if got.ID != inc.ID {
		t.Errorf("incident %s replaced by %s", inc.ID, got.ID)
	}
	if !got.RecoveredAt.IsZero() {
		t.Errorf("recovery time %s recorded from an absence of results", got.RecoveredAt)
	}
}

// TestCauseTable is the ADR-006 D3 classification table, every row.
func TestCauseTable(t *testing.T) {
	tests := []struct {
		name  string
		round func(agent string) []ProbeResult
		want  string
	}{
		{
			name: "connection refused",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
			},
			want: CauseProcessStoppedOrNoBackend,
		},
		{
			name: "connection reset",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeReset, 1))
			},
			want: CauseProcessStoppedOrNoBackend,
		},
		{
			name: "connect timed out",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000))
			},
			want: CausePathBlockedOrUnresponsive,
		},
		{
			name: "connected, health timed out",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, healthFail(tCart, wire.ProbeOutcomeTimeout, 0, 2000))
			},
			want: CauseUnresponsive,
		},
		{
			name: "connected, health reports NOT_SERVING",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, healthFail(tCart, wire.ProbeOutcomeNotServing, 0, 5))
			},
			want: CauseSelfReportedUnhealthy,
		},
		{
			name: "connected, health returns an HTTP error",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, healthFail(tCart, wire.ProbeOutcomeHTTPStatus, 503, 5))
			},
			want: CauseSelfReportedUnhealthy,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.cycle(healthy)
			r.cycles(2, tc.round)
			inc := r.mustIncident(svcCart, KindAvailability)
			if inc.Class != tc.want {
				t.Errorf("classification %q, want %q", inc.Class, tc.want)
			}
		})
	}
}

// TestSinglePointFailureIsPathSuspected is the ADR-006 D3 rule that a failure
// seen from one point only may be that path rather than the service.
func TestSinglePointFailureIsPathSuspected(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		if agent != node1 {
			return healthy(agent)
		}
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000))
	})
	inc := r.mustIncident(svcCart, KindAvailability)
	want := CausePathSuspectedPrefix + CausePathBlockedOrUnresponsive
	if inc.Class != want {
		t.Errorf("classification %q, want %q", inc.Class, want)
	}
}

// TestRefusedCarriesReadyBackends checks the evidence ADR-006 D3 asks for so a
// refused connection can be told from a Service with no ready backend.
func TestRefusedCarriesReadyBackends(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.k8s.Pods[0].Ready = false
	r.cycles(2, func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
	})
	inc := r.mustIncident(svcCart, KindAvailability)
	found := false
	for _, line := range inc.Evidence.K8s {
		if containsSubstring(line, "ready backends 0 of 1") {
			found = true
		}
	}
	if !found {
		t.Errorf("evidence %v does not say how many ready backends the Service has", inc.Evidence.K8s)
	}
}

// TestShortRestartRule is the ADR-006 D2 short-restart rule: one failing
// result plus Kubernetes evidence within ten seconds either way opens a DOWN
// incident even though no point reached two consecutive failures.
func TestShortRestartRule(t *testing.T) {
	tests := []struct {
		name string
		k8s  func(r *rig)
	}{
		{
			name: "restartCount increased",
			k8s:  func(r *rig) { r.k8s.Pods[0].RestartCount++ },
		},
		{
			name: "the Pod was replaced",
			k8s: func(r *rig) {
				r.k8s.Pods[0].UID = "uid-cart-2"
				r.k8s.Pods[0].Name = "cartservice-ddd"
			},
		},
		{
			name: "Pod Ready went false",
			k8s:  func(r *rig) { r.k8s.Pods[0].Ready = false },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.cycle(healthy)
			tc.k8s(r)
			// One failing round only, in the same period as the evidence.
			r.cycle(func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
			})
			if got := r.serviceState(svcCart); got != ServiceUP {
				t.Fatalf("service state %s: one failing round is not DOWN by D2 itself", got)
			}
			inc := r.mustIncident(svcCart, KindAvailability)
			if inc.Severity != SeverityDown || inc.Class != CauseShortRestart {
				t.Fatalf("incident %s/%s, want down/short_restart", inc.Severity, inc.Class)
			}

			// ADR-006 D2 records the recovery at the first normal result and
			// ADR-006 D4-1 keeps the incident open, demoted, while that
			// failure is still inside the one-minute error-rate window. What
			// the window delays is the confirmation time only.
			r.cycle(healthy)
			firstOK := r.now
			r.cycles(3, healthy)
			demoted := r.mustIncident(svcCart, KindAvailability)
			if demoted.Severity != SeverityWarn {
				t.Errorf("severity %s, want warn: the service is UP again", demoted.Severity)
			}
			if demoted.Class != CauseShortRestart {
				t.Errorf("classification %q, want %q: the error rate attaches as evidence, it does not relabel the incident", demoted.Class, CauseShortRestart)
			}
			if demoted.MaxSeverity != SeverityDown {
				t.Errorf("max severity %s, want down", demoted.MaxSeverity)
			}

			r.cycles(12, healthy)
			if _, ok := r.incident(svcCart, KindAvailability); ok {
				got := r.mustIncident(svcCart, KindAvailability)
				t.Fatalf("still open after the error-rate window cleared: %s", got.Evidence.Actual)
			}
			closed := r.eventsOf(EventIncidentClosed, svcCart)
			if len(closed) != 1 {
				t.Fatalf("%d close events, want 1", len(closed))
			}
			wantDetail := "recovered at " + firstOK.Format(time.RFC3339)
			if !containsSubstring(closed[0].Detail, wantDetail) {
				t.Errorf("close detail %q does not record the first normal result (%s)", closed[0].Detail, wantDetail)
			}
		})
	}
}

// TestRestartWithoutFailureIsAnEvent is the other half of ADR-006 D2: a
// restart that finished between two probes opens nothing.
func TestRestartWithoutFailureIsAnEvent(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.k8s.Pods[0].RestartCount++
	// The next evaluation sees the increase; the event follows once the
	// 10s window around it has passed with no failing probe.
	r.cycles(4, healthy)
	if _, ok := r.incident(svcCart, KindAvailability); ok {
		t.Error("an incident opened for a restart no probe noticed")
	}
	if !r.hasObserver(ObserverRestartObserved, svcCart) {
		t.Error("no restart_observed observer event")
	}
	// Only once.
	n := 0
	for _, e := range r.all {
		if e.Reason == ObserverRestartObserved {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d restart_observed events, want 1", n)
	}
}

// TestLatencyTable is the ADR-006 D4 latency rule. With the configured initial
// baselines (connect and health 10ms, business 25ms) the open thresholds are
// 60ms and 75ms: three times the baseline AND at least 50ms over it, so the
// larger of the two bounds.
func TestLatencyTable(t *testing.T) {
	tests := []struct {
		name      string
		connectMS float64
		healthMS  float64
		points    []string
		rounds    int
		wantWarn  bool
	}{
		{
			name:      "normal latency",
			connectMS: 2, healthMS: 4,
			points: []string{node1, node2, node3}, rounds: 3,
			wantWarn: false,
		},
		{
			name:      "three times the baseline but under +50ms",
			connectMS: 2, healthMS: 35,
			points: []string{node1, node2, node3}, rounds: 3,
			wantWarn: false,
		},
		{
			name:      "over +50ms but under three times the baseline is impossible at 10ms baseline, so just under the threshold",
			connectMS: 2, healthMS: 59,
			points: []string{node1, node2, node3}, rounds: 3,
			wantWarn: false,
		},
		{
			name:      "at the threshold, two points, two rounds",
			connectMS: 2, healthMS: 60,
			points: []string{node1, node2}, rounds: 2,
			wantWarn: true,
		},
		{
			name:      "well over the threshold at one point only",
			connectMS: 2, healthMS: 300,
			points: []string{node1}, rounds: 3,
			wantWarn: false,
		},
		{
			name:      "over the threshold at two points but only one round",
			connectMS: 2, healthMS: 300,
			points: []string{node1, node2}, rounds: 1,
			wantWarn: false,
		},
		{
			name:      "the connect time alone is over the threshold",
			connectMS: 80, healthMS: 4,
			points: []string{node1, node2}, rounds: 2,
			wantWarn: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			slow := set(tc.points)
			r.cycle(healthy)
			r.cycles(tc.rounds, func(agent string) []ProbeResult {
				if !slow[agent] {
					return healthy(agent)
				}
				return replace(agent, tCart, slowRound(tCart, tc.connectMS, tc.healthMS))
			})
			_, open := r.incident(svcCart, KindLatency)
			if open != tc.wantWarn {
				t.Errorf("latency incident open = %t, want %t", open, tc.wantWarn)
			}
			if open {
				inc := r.mustIncident(svcCart, KindLatency)
				if inc.Severity != SeverityWarn {
					t.Errorf("severity %s, want warn", inc.Severity)
				}
				if !containsSubstring(inc.Evidence.Note, "기준선 초기값") {
					t.Errorf("evidence note %q does not say which baseline was used", inc.Evidence.Note)
				}
			}
		})
	}
}

// TestLatencyHysteresis is the ADR-006 D6 close rule for latency: under twice
// the baseline or under the baseline plus 25ms. A value between the close and
// open thresholds neither opens nor closes.
func TestLatencyHysteresis(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(2, func(agent string) []ProbeResult {
		return replace(agent, tCart, slowRound(tCart, 2, 300))
	})
	inc := r.mustIncident(svcCart, KindLatency)

	// 40ms: no longer slow (under 60ms), not yet fast (the close threshold is
	// 35ms).
	r.cycles(3, func(agent string) []ProbeResult {
		return replace(agent, tCart, slowRound(tCart, 2, 40))
	})
	got := r.mustIncident(svcCart, KindLatency)
	if got.ID != inc.ID {
		t.Fatalf("incident %s replaced by %s", inc.ID, got.ID)
	}
	if !got.RecoveredAt.IsZero() {
		t.Errorf("recovery recorded at %s while still above the close threshold", got.RecoveredAt)
	}

	// Back under the close threshold at two points for two evaluations.
	r.cycles(2, func(agent string) []ProbeResult {
		return replace(agent, tCart, slowRound(tCart, 2, 20))
	})
	if _, ok := r.incident(svcCart, KindLatency); ok {
		t.Error("latency incident still open after two fast rounds at every point")
	}
}

// TestErrorRateOpensTheWarnStep is ADR-006 D4-1: intermittent failures that
// never reach two in a row open the availability incident at its lowest step
// rather than an incident of their own.
func TestErrorRateOpensTheWarnStep(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	// Every other round fails at node-1 and node-2: an error rate around 40%
	// with no two consecutive failures anywhere.
	for i := range 6 {
		bad := i%2 == 1
		r.cycle(func(agent string) []ProbeResult {
			if agent == node3 || !bad {
				return healthy(agent)
			}
			return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000))
		})
	}
	if got := r.serviceState(svcCart); got != ServiceUP {
		t.Fatalf("service state %s, want up: no point had two consecutive failures", got)
	}
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Severity != SeverityWarn || inc.Class != CauseErrorRate {
		t.Fatalf("incident %s/%s, want warn/error_rate", inc.Severity, inc.Class)
	}
	if r.countOpen(KindAvailability) != 1 {
		t.Errorf("%d availability incidents, want 1", r.countOpen(KindAvailability))
	}

	// ADR-006 D6: it closes once two points are under 10% and the service is
	// UP. The failures have to age out of the one-minute window first.
	r.cycles(14, healthy)
	if _, ok := r.incident(svcCart, KindAvailability); ok {
		got := r.mustIncident(svcCart, KindAvailability)
		t.Errorf("availability incident still open after the window cleared: %s", got.Evidence.Actual)
	}
}

// TestCompleteOutageOpensOneIncident is the ADR-006 D4-1 reason for putting
// the error rate on the availability incident: a service that is simply dead
// has a 100% error rate as well, and must not open two incidents.
func TestCompleteOutageOpensOneIncident(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycles(4, func(agent string) []ProbeResult {
		return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
	})
	if got := r.countOpen(KindAvailability); got != 1 {
		t.Fatalf("%d availability incidents, want 1", got)
	}
	inc := r.mustIncident(svcCart, KindAvailability)
	if inc.Severity != SeverityDown {
		t.Errorf("severity %s, want down", inc.Severity)
	}
	// The opening evidence is the one at the moment DOWN was judged
	// (TASK-017): it carries the error rate as it was then, not the 80% the
	// window reached afterwards.
	if !containsSubstring(inc.Evidence.Points[0].Outcome, "error rate") {
		t.Errorf("point evidence %q does not carry the error rate", inc.Evidence.Points[0].Outcome)
	}
}

func set(list []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range list {
		out[s] = true
	}
	return out
}
