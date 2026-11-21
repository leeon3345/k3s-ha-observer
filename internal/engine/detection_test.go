package engine

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// TASK-009 AC3: the detection latency the ADR-006 D2 arithmetic predicts,
// measured on the fake clock.
//
// The arithmetic is: up to one probe period (5s) to the first failing probe,
// another period to the second, up to the probe time limit (2s) for a result
// that times out, and up to one evaluation period (1s) before the engine
// looks. That is about 11s when the connection is refused straight away and
// about 13s when it times out (ADR-006 D2). The node side is up to 15s of
// silence plus the evaluation period: 16s (ADR-005 D1).
//
// The schedule below is the worst case of each: the fault lands immediately
// after a successful probe round, so a whole period is lost before the first
// failing one, and every batch is applied on the evaluation tick after the
// probe finished.

// tickTo runs one-second evaluations up to an offset from start, delivering
// the batches scheduled at each tick.
func (r *rig) tickTo(start time.Time, offset time.Duration, sched map[time.Duration]func(agent string) []ProbeResult) {
	r.t.Helper()
	for r.now.Before(start.Add(offset)) {
		r.advance(time.Second)
		f, ok := sched[r.now.Sub(start)]
		if !ok {
			r.step()
			continue
		}
		var batches []Batch
		for _, agent := range r.agents {
			probes := f(agent)
			if probes == nil {
				continue
			}
			batches = append(batches, r.batch(agent, probes))
		}
		r.step(batches...)
	}
}

// openedAt returns when the incident for a key opened, and whether it is open.
func (r *rig) openedAt(target, kind string) (time.Time, bool) {
	for _, e := range r.all {
		if e.Type == EventIncidentOpened && e.Target == target && e.Kind == kind {
			return e.At, true
		}
	}
	return time.Time{}, false
}

// transitionAt returns when an Agent or service was announced in a state.
func (r *rig) transitionAt(target, to string) (time.Time, bool) {
	for _, e := range r.all {
		if e.Type == EventStateTransition && e.Target == target && e.To == to {
			return e.At, true
		}
	}
	return time.Time{}, false
}

// TestDetectionLatencyService is AC3 for the service side.
func TestDetectionLatencyService(t *testing.T) {
	tests := []struct {
		name string
		// round is the failing probe round.
		round func(agent string) []ProbeResult
		// firstAt and secondAt are when the first and second failing results
		// are applied, as offsets from the fault.
		firstAt  time.Duration
		secondAt time.Duration
		budget   time.Duration
	}{
		{
			name: "connection refused, which fails immediately",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeRefused, 1))
			},
			// Probe at +5s fails at once, applied on the +6s evaluation; the
			// next at +10s, applied at +11s.
			firstAt: 6 * time.Second, secondAt: 11 * time.Second,
			budget: 11 * time.Second,
		},
		{
			name: "connect times out after the 2s limit",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, connectFail(tCart, wire.ProbeOutcomeTimeout, 2000))
			},
			// Probe starts at +5s, times out at +7s, applied at +8s; the next
			// starts at +10s, times out at +12s, applied at +13s.
			firstAt: 8 * time.Second, secondAt: 13 * time.Second,
			budget: 13 * time.Second,
		},
		{
			name: "health times out after the 2s limit",
			round: func(agent string) []ProbeResult {
				return replace(agent, tCart, healthFail(tCart, wire.ProbeOutcomeTimeout, 0, 2000))
			},
			firstAt: 8 * time.Second, secondAt: 13 * time.Second,
			budget: 13 * time.Second,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			// Two healthy rounds, the second one immediately before the fault.
			r.cycle(healthy)
			r.cycle(healthy)
			fault := r.now

			r.tickTo(fault, tc.budget+2*time.Second, map[time.Duration]func(string) []ProbeResult{
				tc.firstAt:  tc.round,
				tc.secondAt: tc.round,
			})

			at, ok := r.openedAt(svcCart, KindAvailability)
			if !ok {
				t.Fatalf("no availability incident opened within %s of the fault", tc.budget+2*time.Second)
			}
			if got := at.Sub(fault); got > tc.budget {
				t.Errorf("DOWN confirmed %s after the fault, budget %s (ADR-006 D2)", got, tc.budget)
			}
			inc := r.mustIncident(svcCart, KindAvailability)
			if inc.Severity != SeverityDown {
				t.Errorf("severity %s, want down", inc.Severity)
			}
			// ADR-006 Context: the first abnormal signal is recorded as well
			// as the confirmation.
			if got := inc.FirstSignalAt.Sub(fault); got != tc.firstAt {
				t.Errorf("first failing result recorded %s after the fault, want %s", got, tc.firstAt)
			}
		})
	}
}

// TestDetectionLatencyNode is AC3 for the node side: ADR-005 D1 reaches
// Unreachable within 16s of a node that stops right after a send, which is
// the worst case of the 10-16s range the ADR calculates.
func TestDetectionLatencyNode(t *testing.T) {
	r := newRig(t)
	r.heartbeatAll()
	// The node stops immediately after that send: no batch of its own again.
	fault := r.now

	r.tickTo(fault, 20*time.Second, nil)

	suspected, ok := r.transitionAt(node1, string(AgentSuspected))
	if !ok {
		t.Fatal("no Suspected transition")
	}
	if got := suspected.Sub(fault); got > 11*time.Second {
		t.Errorf("Suspected %s after the fault, want within 11s (10s threshold plus one evaluation)", got)
	}
	at, ok := r.transitionAt(node1, string(AgentUnreachable))
	if !ok {
		t.Fatal("no Unreachable transition within 20s")
	}
	if got := at.Sub(fault); got > 16*time.Second {
		t.Errorf("Unreachable %s after the fault, budget 16s (ADR-005 D1, target 20s)", got)
	}
	nodeAt, ok := r.openedAt(node1, KindNode)
	if !ok {
		t.Fatal("no node incident opened")
	}
	if nodeAt != at {
		t.Errorf("node incident opened at %s, want the Unreachable time %s", nodeAt, at)
	}
}

// TestDetectionLatencyLatencyWarn is the ADR-006 D4 side of the same
// arithmetic: a latency WARN is confirmed within the same worst case as DOWN,
// which is the 15s target of the ADR-006 Context.
func TestDetectionLatencyLatencyWarn(t *testing.T) {
	r := newRig(t)
	r.cycle(healthy)
	r.cycle(healthy)
	fault := r.now
	slow := func(agent string) []ProbeResult {
		return replace(agent, tCart, slowRound(tCart, 2, 300))
	}
	r.tickTo(fault, 15*time.Second, map[time.Duration]func(string) []ProbeResult{
		6 * time.Second:  slow,
		11 * time.Second: slow,
	})
	at, ok := r.openedAt(svcCart, KindLatency)
	if !ok {
		t.Fatal("no latency incident opened within 15s")
	}
	if got := at.Sub(fault); got > 13*time.Second {
		t.Errorf("latency WARN confirmed %s after the fault, budget 13s (ADR-006 D4)", got)
	}
}

// TestDetectionLatencyResource is the ADR-006 Context target for CPU
// overload: 30s. Three samples at the kubelet refresh interval, which was
// observed at about 6s (ADR-006 Context), plus one evaluation.
func TestDetectionLatencyResource(t *testing.T) {
	r := newRig(t)
	fault := r.now
	for range 3 {
		r.advance(6 * time.Second)
		r.step(r.batch(node1, nil, containerSample(wire.MetricCPUUsageCores, 0.95*cpuLimitCores, r.now)))
	}
	at, ok := r.openedAt(cartContainer, KindResourceCPU)
	if !ok {
		t.Fatal("no CPU incident opened")
	}
	if got := at.Sub(fault); got > 30*time.Second {
		t.Errorf("CPU WARN confirmed %s after the fault, budget 30s (ADR-006 Context)", got)
	}
}
