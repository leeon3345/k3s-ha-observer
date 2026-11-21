package engine

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The test harness. Every test drives the engine through a fake clock: the rig
// holds the time, hands it to Step, and never reads the real clock. That is
// what the pure-function design of TASK-009 Objective buys, and the detection
// latency of AC3 is measured on this clock.

const (
	node1 = "master-1"
	node2 = "worker-1"
	node3 = "worker-2"

	svcCart     = "boutique/cartservice"
	svcFrontend = "boutique/frontend"
	svcCatalog  = "boutique/productcatalogservice"

	tCart     = "boutique/cartservice:7070"
	tFrontend = "boutique/frontend:80"
	tCatalog  = "boutique/productcatalogservice:3550"
)

// base is a fixed start time. A constant rather than time.Now, so a failing
// test prints the same times every run.
var base = time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)

type rig struct {
	t       *testing.T
	st      State
	now     time.Time
	hub     HubInfo
	k8s     K8sSnapshot
	targets []TargetInfo
	agents  []string

	seq   map[string]uint64
	boots map[string]string

	// events holds the events of the last Step, all of them every event so
	// far.
	events []Event
	all    []Event

	// prevSt and lastIn are the state and input of the last Step, so a test
	// can run the same evaluation again and compare (AC2 (e)).
	prevSt State
	lastIn Input
}

// newRig returns a three-node cluster whose Hub has been up long enough for
// the ADR-007 D5 grace to be over, with one service on each node.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		t:      t,
		st:     New(Config{}),
		now:    base,
		agents: []string{node1, node2, node3},
		hub: HubInfo{
			StartedAt:       base.Add(-time.Minute),
			TokenReviewOKAt: base.Add(-time.Minute),
		},
		seq:   map[string]uint64{},
		boots: map[string]string{},
	}
	r.targets = []TargetInfo{
		{TargetID: tCart, Service: svcCart},
		{TargetID: tCatalog, Service: svcCatalog},
		{TargetID: tFrontend, Service: svcFrontend, Business: true, Related: []string{svcCart, svcCatalog}},
	}
	r.k8s = K8sSnapshot{
		Ready: true,
		Age:   2 * time.Second,
		Nodes: []NodeInfo{
			{Name: node1, Ready: "True"},
			{Name: node2, Ready: "True"},
			{Name: node3, Ready: "True"},
		},
		Pods: []PodInfo{
			pod(svcCart, "cartservice-aaa", "uid-cart", node1, true, 0),
			pod(svcCatalog, "productcatalogservice-bbb", "uid-catalog", node2, true, 0),
			pod(svcFrontend, "frontend-ccc", "uid-frontend", node3, true, 0),
		},
	}
	for _, a := range r.agents {
		r.boots[a] = bootID(a, 1)
	}
	return r
}

func pod(service, name, uid, node string, ready bool, restarts int) PodInfo {
	return PodInfo{
		Namespace:    "boutique",
		Name:         name,
		UID:          uid,
		Node:         node,
		Service:      service,
		Ready:        ready,
		RestartCount: restarts,
		Containers: []ContainerInfo{{
			Name:          "server",
			CPULimitCores: 0.2,
			MemLimitBytes: 180 << 20,
		}},
	}
}

func bootID(agent string, n int) string {
	// A boot_id is 32 lowercase hex digits (wire.BootIDLen); the tests only
	// need it to be distinct and stable.
	out := ""
	for len(out) < wire.BootIDLen-2 {
		out += "ab"
	}
	return out[:wire.BootIDLen-2] + string(rune('0'+n%10)) + string(rune('a'+len(agent)%6))
}

// advance moves the fake clock forward without evaluating.
func (r *rig) advance(d time.Duration) { r.now = r.now.Add(d) }

// step runs one evaluation at the current time with the given batches.
func (r *rig) step(batches ...Batch) []Event {
	r.t.Helper()
	in := Input{
		Batches: batches,
		Hub:     r.hub,
		K8s:     r.k8s,
		Targets: r.targets,
	}
	return r.run(in)
}

// stepInput runs one evaluation with an input the caller completed itself.
func (r *rig) stepInput(in Input) []Event {
	r.t.Helper()
	if in.Hub == (HubInfo{}) {
		in.Hub = r.hub
	}
	if len(in.Targets) == 0 {
		in.Targets = r.targets
	}
	if in.K8s.Nodes == nil && in.K8s.Pods == nil && !in.K8s.Ready {
		in.K8s = r.k8s
	}
	return r.run(in)
}

// run is the one place that calls Step, so every test keeps the state and the
// input that produced the events.
func (r *rig) run(in Input) []Event {
	r.prevSt = r.st
	r.lastIn = in
	st, events := Step(r.st, in, r.now)
	r.st = st
	r.events = events
	r.all = append(r.all, events...)
	return events
}

// tick advances one evaluation period and evaluates, with no arrivals.
func (r *rig) tick() []Event {
	r.advance(time.Second)
	return r.step()
}

// ticks runs n evaluation periods with no arrivals.
func (r *rig) ticks(n int) {
	for range n {
		r.tick()
	}
}

// batch builds one accepted batch from an Agent.
func (r *rig) batch(agent string, probes []ProbeResult, samples ...MetricSample) Batch {
	r.seq[agent]++
	return Batch{
		AgentID: agent,
		BootID:  r.boots[agent],
		Seq:     r.seq[agent],
		Attempt: 1,
		Probes:  probes,
		Samples: samples,
	}
}

// cycle advances one probe period (5s, ADR-001 D3), delivers one round from
// every Agent and evaluates. f returns the probe results of one Agent; a nil
// return means that Agent sent nothing at all, which is how a stopped node
// behaves.
func (r *rig) cycle(f func(agent string) []ProbeResult) {
	r.t.Helper()
	r.advance(5 * time.Second)
	var batches []Batch
	for _, a := range r.agents {
		probes := f(a)
		if probes == nil {
			continue
		}
		batches = append(batches, r.batch(a, probes))
	}
	r.step(batches...)
}

// cycles runs n probe periods with the same behaviour.
func (r *rig) cycles(n int, f func(agent string) []ProbeResult) {
	r.t.Helper()
	for range n {
		r.cycle(f)
	}
}

// healthy is a probe round where every target answers quickly.
func healthy(agent string) []ProbeResult {
	var out []ProbeResult
	for _, target := range []string{tCart, tCatalog, tFrontend} {
		out = append(out, okRound(target)...)
	}
	out = append(out, business(tFrontend, wire.ProbeOutcomeOK, 0, 20))
	return out
}

func okRound(target string) []ProbeResult {
	return []ProbeResult{
		{TargetID: target, Kind: wire.ProbeKindConnect, Outcome: wire.ProbeOutcomeOK, DurationMS: 2},
		{TargetID: target, Kind: wire.ProbeKindHealth, Outcome: wire.ProbeOutcomeOK, DurationMS: 4},
	}
}

// connectFail is a round where the connection itself failed, so there is no
// health result (wire probe.go).
func connectFail(target, outcome string, ms float64) []ProbeResult {
	return []ProbeResult{
		{TargetID: target, Kind: wire.ProbeKindConnect, Outcome: outcome, DurationMS: ms},
	}
}

// healthFail is a round where the connection came up and the health call
// failed.
func healthFail(target, outcome string, status int, ms float64) []ProbeResult {
	return []ProbeResult{
		{TargetID: target, Kind: wire.ProbeKindConnect, Outcome: wire.ProbeOutcomeOK, DurationMS: 2},
		{TargetID: target, Kind: wire.ProbeKindHealth, Outcome: outcome, HTTPStatus: status, DurationMS: ms},
	}
}

func slowRound(target string, connectMS, healthMS float64) []ProbeResult {
	return []ProbeResult{
		{TargetID: target, Kind: wire.ProbeKindConnect, Outcome: wire.ProbeOutcomeOK, DurationMS: connectMS},
		{TargetID: target, Kind: wire.ProbeKindHealth, Outcome: wire.ProbeOutcomeOK, DurationMS: healthMS},
	}
}

func business(target, outcome string, status int, ms float64) ProbeResult {
	return ProbeResult{
		TargetID:   target,
		Kind:       wire.ProbeKindBusiness,
		Outcome:    outcome,
		HTTPStatus: status,
		DurationMS: ms,
	}
}

// replace swaps one target's round inside an otherwise healthy round.
func replace(agent, target string, probes []ProbeResult) []ProbeResult {
	var out []ProbeResult
	for _, p := range healthy(agent) {
		if p.TargetID == target {
			continue
		}
		out = append(out, p)
	}
	return append(out, probes...)
}

// replaceMany swaps several targets' rounds inside an otherwise healthy round.
func replaceMany(agent string, m map[string][]ProbeResult) []ProbeResult {
	var out []ProbeResult
	for _, p := range healthy(agent) {
		if _, ok := m[p.TargetID]; ok {
			continue
		}
		out = append(out, p)
	}
	for _, target := range []string{tCart, tCatalog, tFrontend} {
		if probes, ok := m[target]; ok {
			out = append(out, probes...)
		}
	}
	return out
}

// phase returns an Agent's heartbeat phase.
func (r *rig) phase(agent string) AgentPhase {
	r.t.Helper()
	v, ok := r.st.Agent(agent)
	if !ok {
		r.t.Fatalf("agent %s unknown", agent)
	}
	return v.Phase
}

// serviceState returns a service's availability state.
func (r *rig) serviceState(service string) ServiceState {
	v, ok := r.st.Service(service)
	if !ok {
		return ""
	}
	return v.State
}

// incident returns the open incident for a key.
func (r *rig) incident(target, kind string) (Incident, bool) {
	return r.st.Incident(IncidentKey{Target: target, Kind: kind})
}

// mustIncident fails if there is no open incident for the key.
func (r *rig) mustIncident(target, kind string) Incident {
	r.t.Helper()
	inc, ok := r.incident(target, kind)
	if !ok {
		r.t.Fatalf("no open %s incident for %s; open: %v", kind, target, r.openKeys())
	}
	return inc
}

func (r *rig) openKeys() []IncidentKey {
	var out []IncidentKey
	for _, inc := range r.st.Incidents() {
		out = append(out, inc.Key)
	}
	return out
}

// countOpen counts the open incidents of a kind.
func (r *rig) countOpen(kind string) int {
	n := 0
	for _, inc := range r.st.Incidents() {
		if inc.Key.Kind == kind {
			n++
		}
	}
	return n
}

// eventsOf filters the whole run's events.
func (r *rig) eventsOf(typ, target string) []Event {
	var out []Event
	for _, e := range r.all {
		if e.Type == typ && (target == "" || e.Target == target) {
			out = append(out, e)
		}
	}
	return out
}

// hasObserver reports whether an observer event with this reason was emitted.
func (r *rig) hasObserver(reason, target string) bool {
	for _, e := range r.all {
		if e.Type == EventObserver && e.Reason == reason && (target == "" || e.Target == target) {
			return true
		}
	}
	return false
}

func (r *rig) heartbeatAll() {
	r.t.Helper()
	var batches []Batch
	for _, a := range r.agents {
		batches = append(batches, r.batch(a, nil))
	}
	r.step(batches...)
}

// TestZeroStateUsesDefaults checks that Step on a zero State judges by the
// ADR thresholds rather than by zero. A zero threshold would fire on the
// first evaluation, so this is the difference between "no config" and "every
// target is in trouble".
func TestZeroStateUsesDefaults(t *testing.T) {
	st, events := Step(State{}, Input{
		Hub:     HubInfo{StartedAt: base.Add(-time.Minute), TokenReviewOKAt: base.Add(-time.Minute)},
		K8s:     K8sSnapshot{Ready: true, Nodes: []NodeInfo{{Name: node1, Ready: "True"}}},
		Batches: []Batch{{AgentID: node1, BootID: bootID(node1, 1), Seq: 1}},
	}, base)

	if got := st.Config().HeartbeatUnreachable; got != 15*time.Second {
		t.Errorf("unreachable threshold %s, want the ADR-005 D6 default 15s", got)
	}
	for _, e := range events {
		if e.Type == EventIncidentOpened {
			t.Errorf("incident opened on the first evaluation: %+v", e)
		}
	}
	v, ok := st.Agent(node1)
	if !ok || v.Phase != AgentHealthy {
		t.Errorf("agent %+v (known %t), want healthy", v, ok)
	}
}

// TestConfigOverrideKeepsOtherDefaults checks that a caller can set one
// threshold without restating the whole ADR table.
func TestConfigOverrideKeepsOtherDefaults(t *testing.T) {
	st := New(Config{HeartbeatSuspected: 3 * time.Second})
	if got := st.Config().HeartbeatSuspected; got != 3*time.Second {
		t.Errorf("suspected threshold %s, want the override 3s", got)
	}
	if got := st.Config().HeartbeatUnreachable; got != 15*time.Second {
		t.Errorf("unreachable threshold %s, want the default 15s", got)
	}
}
