package engine

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The property tests of TASK-009 AC2. Each one drives the engine through
// randomly generated input and checks an invariant that must hold whatever
// the timing was. The generator is seeded explicitly, so a failure is
// reproducible from the seed printed in the message.
//
// TASK-003 asked for testing/quick or testing.F. A seeded generator is used
// instead because these properties are about sequences in time, which neither
// framework generates for us, and because the seed is then printed in the
// failure rather than hidden in a corpus file.

const (
	propSeeds = 120
	propSteps = 80
)

// outcomes are the probe outcomes the generator picks from.
var genOutcomes = []string{
	wire.ProbeOutcomeRefused,
	wire.ProbeOutcomeTimeout,
	wire.ProbeOutcomeReset,
	wire.ProbeOutcomeNotServing,
	wire.ProbeOutcomeHTTPStatus,
}

// generator produces one random run.
type generator struct {
	rnd *rand.Rand
	// failing are the Agents allowed to report failures. The property on
	// DOWN needs runs where only one point ever fails.
	failing map[string]bool
}

// randomRun drives the rig through steps of one second each. Batches arrive
// at random, carry random outcomes from the Agents in g.failing, and Agents
// go silent at random. It calls check after every Step.
func (g *generator) randomRun(r *rig, steps int, check func()) {
	for range steps {
		r.advance(time.Second)
		in := Input{Hub: r.hub, K8s: r.k8s, Targets: r.targets}
		for _, agent := range r.agents {
			// Each Agent sends on about a fifth of the ticks, which is one
			// batch per five seconds on average, and is silent otherwise.
			if g.rnd.IntN(5) != 0 {
				continue
			}
			var probes []ProbeResult
			for _, target := range []string{tCart, tCatalog, tFrontend} {
				switch {
				case g.failing[agent] && g.rnd.IntN(3) == 0:
					outcome := genOutcomes[g.rnd.IntN(len(genOutcomes))]
					if g.rnd.IntN(2) == 0 {
						probes = append(probes, connectFail(target, outcome, float64(g.rnd.IntN(2000)))...)
					} else {
						probes = append(probes, healthFail(target, outcome, 500, float64(g.rnd.IntN(2000)))...)
					}
				default:
					probes = append(probes, slowRound(target, float64(g.rnd.IntN(200)), float64(g.rnd.IntN(400)))...)
				}
			}
			if g.rnd.IntN(2) == 0 {
				probes = append(probes, business(tFrontend, wire.ProbeOutcomeOK, 0, float64(g.rnd.IntN(300))))
			} else {
				probes = append(probes, business(tFrontend, wire.ProbeOutcomeHTTPStatus, 500, 40))
			}
			b := r.batch(agent, probes)
			// Occasionally the batch is a late or duplicate one.
			switch g.rnd.IntN(10) {
			case 0:
				b.QueueWaitMS = int64(5000 + g.rnd.IntN(60000))
			case 1:
				b.Seq = 1
			}
			in.Batches = append(in.Batches, b)
		}
		if g.rnd.IntN(25) == 0 {
			in.AuthUnverifiable = true
		}
		if g.rnd.IntN(25) == 0 {
			in.AuthFailures = g.rnd.IntN(3)
		}
		r.stepInput(in)
		check()
	}
}

func newGenerator(seed uint64, failing ...string) *generator {
	g := &generator{
		rnd:     rand.New(rand.NewPCG(seed, seed^0x9e3779b9)),
		failing: map[string]bool{},
	}
	for _, a := range failing {
		g.failing[a] = true
	}
	return g
}

// TestPropertyDownNeedsTwoPoints is AC2 (a): evidence from fewer than two of
// the three points is never DOWN. The runs here inject failures at one point
// only, at random times, with the other two Agents going silent at random —
// so "only one point has results and it fails" happens too, and that is
// Suspected, not DOWN (ADR-006 D2).
//
// The Kubernetes snapshot is held still on purpose: the ADR-006 D2
// short-restart rule can open a DOWN incident from a single failure plus a
// restart, and that rule has its own test.
func TestPropertyDownNeedsTwoPoints(t *testing.T) {
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1)
		g.randomRun(r, propSteps, func() {
			if got := r.serviceState(svcCart); got == ServiceDOWN {
				t.Fatalf("seed %d at %s: service DOWN with failures at one point only", seed, r.now)
			}
			for _, inc := range r.st.Incidents() {
				if inc.Key.Kind == KindAvailability && inc.Severity == SeverityDown {
					t.Fatalf("seed %d at %s: availability incident %s is DOWN with failures at one point only (class %s)",
						seed, r.now, inc.ID, inc.Class)
				}
			}
		})
	}
}

// TestPropertyTwoPointsCanReachDown is the other half: the generator does
// produce DOWN once two points fail, so the property above is not passing
// because nothing ever happens.
func TestPropertyTwoPointsCanReachDown(t *testing.T) {
	seen := false
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2)
		g.randomRun(r, propSteps, func() {
			if r.serviceState(svcCart) == ServiceDOWN {
				seen = true
			}
		})
		if seen {
			return
		}
	}
	t.Error("no run reached DOWN even with failures at two points; the generator is not exercising the rule")
}

// TestPropertyUnreachablePassesThroughSuspected is AC2 (b): an Agent never
// goes to Unreachable without a Suspected transition first.
func TestPropertyUnreachablePassesThroughSuspected(t *testing.T) {
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		// last holds the most recent phase each Agent was announced in.
		last := map[string]string{}
		g.randomRun(r, propSteps, func() {
			for _, e := range r.events {
				if e.Type != EventStateTransition || e.Kind != KindAgent {
					continue
				}
				if e.To == string(AgentUnreachable) && last[e.Target] != string(AgentSuspected) {
					t.Fatalf("seed %d at %s: agent %s went to unreachable from %q",
						seed, r.now, e.Target, last[e.Target])
				}
				last[e.Target] = e.To
			}
		})
	}
}

// TestPropertyRecoveryNeedsTwoReceipts is AC2 (c): no node recovery event
// before two receipts.
func TestPropertyRecoveryNeedsTwoReceipts(t *testing.T) {
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		// leftHealthy is when each Agent last stopped being Healthy;
		// receipts counts the batches accepted from it since then.
		leftHealthy := map[string]time.Time{}
		receipts := map[string]int{}
		g.randomRun(r, propSteps, func() {
			for _, b := range r.lastIn.Batches {
				if _, out := leftHealthy[b.AgentID]; out {
					receipts[b.AgentID]++
				}
			}
			for _, e := range r.events {
				if e.Type != EventStateTransition || e.Kind != KindAgent {
					continue
				}
				switch e.To {
				case string(AgentSuspected):
					if _, out := leftHealthy[e.Target]; !out {
						leftHealthy[e.Target] = r.now
						receipts[e.Target] = 0
					}
				case string(AgentHealthy):
					if receipts[e.Target] < 2 {
						t.Fatalf("seed %d at %s: agent %s recovered after %d receipts, want at least 2",
							seed, r.now, e.Target, receipts[e.Target])
					}
					delete(leftHealthy, e.Target)
					delete(receipts, e.Target)
				}
			}
		})
	}
}

// TestPropertyOneOpenIncidentPerKey is AC2 (d): a key never has two open
// incidents, which here means an open event is never followed by another one
// for the same key without a close in between.
func TestPropertyOneOpenIncidentPerKey(t *testing.T) {
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		open := map[IncidentKey]string{}
		g.randomRun(r, propSteps, func() {
			for _, e := range r.events {
				key := IncidentKey{Target: e.Target, Kind: e.Kind}
				switch e.Type {
				case EventIncidentOpened:
					if prev, ok := open[key]; ok {
						t.Fatalf("seed %d at %s: incident %s opened for %+v while %s was open",
							seed, r.now, e.IncidentID, key, prev)
					}
					open[key] = e.IncidentID
				case EventIncidentUpdated:
					if _, ok := open[key]; !ok {
						t.Fatalf("seed %d at %s: update for %+v with nothing open", seed, r.now, key)
					}
				case EventIncidentClosed:
					if open[key] != e.IncidentID {
						t.Fatalf("seed %d at %s: closed %s for %+v, open was %q",
							seed, r.now, e.IncidentID, key, open[key])
					}
					delete(open, key)
				}
			}
			// The state agrees with the event stream.
			live := map[IncidentKey]string{}
			for _, inc := range r.st.Incidents() {
				live[inc.Key] = inc.ID
			}
			if !reflect.DeepEqual(open, live) {
				t.Fatalf("seed %d at %s: events say %v, state says %v", seed, r.now, open, live)
			}
		})
	}
}

// TestPropertyDeterministic is AC2 (e): the same state, input and time give
// the same events and the same next state. Go randomizes map iteration, so
// this is a real risk in an engine that walks maps of Agents, points and
// incidents.
func TestPropertyDeterministic(t *testing.T) {
	for seed := range uint64(propSeeds) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		g.randomRun(r, propSteps, func() {
			// Run the same evaluation again from the state it started in.
			again, events := Step(r.prevSt, r.lastIn, r.now)
			if !reflect.DeepEqual(events, r.events) {
				t.Fatalf("seed %d at %s: events differ between two identical Steps\nfirst:  %+v\nsecond: %+v",
					seed, r.now, r.events, events)
			}
			if !reflect.DeepEqual(again.Agents(), r.st.Agents()) {
				t.Fatalf("seed %d at %s: agent state differs between two identical Steps", seed, r.now)
			}
			if !reflect.DeepEqual(again.Services(), r.st.Services()) {
				t.Fatalf("seed %d at %s: service state differs between two identical Steps", seed, r.now)
			}
			if !reflect.DeepEqual(again.Incidents(), r.st.Incidents()) {
				t.Fatalf("seed %d at %s: incidents differ between two identical Steps", seed, r.now)
			}
			if !reflect.DeepEqual(again.Resources(), r.st.Resources()) {
				t.Fatalf("seed %d at %s: resource state differs between two identical Steps", seed, r.now)
			}
		})
	}
}

// TestPropertyStateHandedInIsNotModified checks the other half of the pure
// function: Step must not reach into the state it was given, or a caller that
// kept the previous state would see it change under them.
func TestPropertyStateHandedInIsNotModified(t *testing.T) {
	for seed := range uint64(20) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		g.randomRun(r, propSteps, func() {
			before := snapshot(r.prevSt)
			Step(r.prevSt, r.lastIn, r.now)
			if after := snapshot(r.prevSt); !reflect.DeepEqual(before, after) {
				t.Fatalf("seed %d at %s: Step modified the state it was given", seed, r.now)
			}
		})
	}
}

// snapshot is the public view of a state, for comparison.
func snapshot(s State) []any {
	return []any{s.Agents(), s.Services(), s.Incidents(), s.Resources(), s.AuthFailures(), s.Unverifiable()}
}

// TestEvidenceAlwaysFitsTheLimit checks across random runs that nothing the
// engine builds breaks the ADR-007 K3 bound.
func TestEvidenceAlwaysFitsTheLimit(t *testing.T) {
	for seed := range uint64(20) {
		r := newRig(t)
		g := newGenerator(seed, node1, node2, node3)
		limit := r.st.Config().MaxEvidenceBytes
		g.randomRun(r, propSteps, func() {
			for _, inc := range r.st.Incidents() {
				if got := inc.Evidence.Size(); got > limit {
					t.Fatalf("seed %d at %s: incident %s evidence is %d bytes, over %d",
						seed, r.now, inc.ID, got, limit)
				}
			}
			for _, e := range r.events {
				if e.Evidence != nil && e.Evidence.Size() > limit {
					t.Fatalf("seed %d at %s: event evidence is %d bytes, over %d", seed, r.now, e.Evidence.Size(), limit)
				}
			}
		})
	}
}
