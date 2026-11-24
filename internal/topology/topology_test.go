package topology

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
)

const estMax = 86400

var snap = snapshot()

func build(s State, now time.Time, batches ...FlowBatchFromNode) (State, api.Topology) {
	return Build(s, batches, snap, nil, now)
}

func findEdge(t *testing.T, g api.Topology, from, to string) api.TopologyEdge {
	t.Helper()
	for _, e := range g.Edges {
		if e.From == from && e.To == to {
			return e
		}
	}
	t.Fatalf("no edge %s -> %s in %+v", from, to, g.Edges)
	return api.TopologyEdge{}
}

func hasEdge(g api.Topology, from, to string) bool {
	for _, e := range g.Edges {
		if e.From == from && e.To == to {
			return true
		}
	}
	return false
}

// A frontend -> currency connection as master-2 reports it.
func feCurrency(timeout uint32) fl {
	return fl{id: 11, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: timeout}
}

// AC3 (a): a synthetic flow makes a new Edge at the next dump.
func TestNewEdgeAppearsAtTheNextDump(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	s, g := build(s, t0)
	if len(g.Edges) != 0 {
		t.Fatalf("edges before any batch: %+v", g.Edges)
	}

	f := feCurrency(estMax)
	f.isNew = true
	s, g = build(s, t0.Add(10*time.Second), batch("master-2", t0.Add(10*time.Second), estMax, f))
	e := findEdge(t, g, "frontend", "currencyservice")
	if e.State != api.EdgeActive || e.Source != "observed" || e.ViaService != "currencyservice" || e.NewConns1m != 1 || e.ActiveConns != 1 {
		t.Fatalf("edge = %+v", e)
	}
	if !e.LastSeenAt.Equal(t0.Add(10 * time.Second)) {
		t.Errorf("last seen = %v", e.LastSeenAt)
	}
	if s.Len() != 1 {
		t.Fatalf("table = %d edges", s.Len())
	}
}

// AC3 (b): an Edge whose entry is still in the table but shows no activity
// for ten minutes is idle; an entry that has left the table is gone.
func TestIdleAfterTenMinutesAndGoneWhenTheEntryLeaves(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	at := t0
	// Discovery: the entry's timeout is at its maximum, so a packet has just
	// been seen.
	s, _ = build(s, at, batch("master-2", at, estMax, feCurrency(estMax)))

	// Then the connection rests: the remaining timeout only counts down, one
	// dump every ten seconds.
	var g api.Topology
	rest := uint32(estMax)
	// The first minute still counts as activity (the timeout is within 60 s of
	// its maximum), so the ten minutes run from t0+60s: active until t0+11m,
	// idle after it.
	for at.Before(t0.Add(10*time.Minute + 50*time.Second)) {
		at = at.Add(10 * time.Second)
		rest -= 10
		s, g = build(s, at, batch("master-2", at, estMax, feCurrency(rest)))
	}
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeActive {
		t.Fatalf("at t0+10m50s: %s, want active", st)
	}
	at = at.Add(20 * time.Second) // t0+11m10s, past the ten minutes
	rest -= 20
	s, g = build(s, at, batch("master-2", at, estMax, feCurrency(rest)))
	e := findEdge(t, g, "frontend", "currencyservice")
	if e.State != api.EdgeIdle {
		t.Fatalf("at t0+11m10s: %s, want idle", e.State)
	}
	if e.ActiveConns != 1 {
		t.Errorf("an idle Edge still has its open connection: %d", e.ActiveConns)
	}

	// The entry leaves the table: gone.
	at = at.Add(10 * time.Second)
	s, g = build(s, at, batch("master-2", at, estMax))
	if st := findEdge(t, g, "frontend", "currencyservice"); st.State != api.EdgeGone || st.ActiveConns != 0 {
		t.Fatalf("after the entry left: %+v, want gone with no open connection", st)
	}

	// A connection that comes back makes the Edge active again.
	at = at.Add(10 * time.Second)
	f := feCurrency(estMax)
	f.isNew = true
	_, g = build(s, at, batch("master-2", at, estMax, f))
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeActive {
		t.Fatalf("after the connection came back: %s, want active", st)
	}
}

// New activity restarts the ten minutes.
func TestActivityRestartsTheIdleClock(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	s, _ = build(s, t0, batch("master-2", t0, estMax, feCurrency(estMax)))
	at := t0.Add(9 * time.Minute)
	s, _ = build(s, at, batch("master-2", at, estMax, feCurrency(estMax-540)))
	// A new connection on the same Edge.
	at = t0.Add(9*time.Minute + 30*time.Second)
	f := feCurrency(estMax - 570)
	f.isNew = true
	f.id = 12
	s, _ = build(s, at, batch("master-2", at, estMax, feCurrency(estMax-570), f))
	at = t0.Add(15 * time.Minute)
	_, g := build(s, at, batch("master-2", at, estMax, feCurrency(estMax-900), fl{id: 12, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax - 900}))
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeActive {
		t.Fatalf("5m30s after the last new connection: %s, want active", st)
	}
	at = t0.Add(20 * time.Minute)
	_, g = build(s, at)
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeIdle {
		t.Fatalf("10m30s after the last new connection: %s, want idle", st)
	}
}

// A collector that sends nothing leaves the Edges as they were: silence does
// not say the connections ended. Idle still follows the clock.
func TestSilenceDoesNotMakeAnEdgeGone(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	s, _ = build(s, t0, batch("master-2", t0, estMax, feCurrency(estMax)))
	_, g := build(s, t0.Add(5*time.Minute))
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeActive {
		t.Fatalf("5 minutes without a batch: %s, want active", st)
	}
	_, g = build(s, t0.Add(11*time.Minute))
	if st := findEdge(t, g, "frontend", "currencyservice").State; st != api.EdgeIdle {
		t.Fatalf("11 minutes without a batch: %s, want idle (not gone)", st)
	}
}

func TestGoneEdgeLeavesTheTableAfterTheRetention(t *testing.T) {
	s := NewState(Options{Namespace: ns, GoneRetention: 5 * time.Minute})
	s, _ = build(s, t0, batch("master-2", t0, estMax, feCurrency(estMax)))
	at := t0.Add(10 * time.Second)
	s, g := build(s, at, batch("master-2", at, estMax))
	if !hasEdge(g, "frontend", "currencyservice") {
		t.Fatal("a gone Edge disappeared at once")
	}
	s, g = build(s, t0.Add(5*time.Minute))
	if !hasEdge(g, "frontend", "currencyservice") {
		t.Fatal("removed inside the retention")
	}
	s, g = build(s, t0.Add(5*time.Minute+11*time.Second))
	if hasEdge(g, "frontend", "currencyservice") || s.Len() != 0 {
		t.Fatalf("a gone Edge outlived the retention: %+v", g.Edges)
	}
}

// AC3 (c): over the limit the least recently observed Edge goes first, and
// the removals are counted.
func TestTheEdgeLimitDropsTheLeastRecentlyObserved(t *testing.T) {
	s := NewState(Options{Namespace: ns, EdgeLimit: 3})
	at := t0
	callers := []string{"10.42.0.49", "10.42.0.68", "10.42.1.5", "10.42.0.49", "10.42.0.68"}
	dsts := []fl{
		{src: callers[0], dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
		{src: callers[1], dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
		{src: callers[2], dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
		{src: callers[3], dst: "10.43.59.230", dport: 7070, rsrc: "10.42.2.33"},
		{src: callers[4], dst: "10.43.59.230", dport: 7070, rsrc: "10.42.2.33"},
	}
	nodes := []string{"master-1", "master-1", "master-2", "master-1", "master-1"}
	var g api.Topology
	for i, f := range dsts {
		at = at.Add(10 * time.Second)
		s, g = build(s, at, batch(nodes[i], at, estMax, f))
	}
	// Five Edges were observed, one batch each, so the first two are the
	// oldest and go.
	if len(g.Edges) != 3 || s.Counters().Evicted != 2 {
		t.Fatalf("edges = %d, evicted = %d, want 3 and 2: %+v", len(g.Edges), s.Counters().Evicted, g.Edges)
	}
	if hasEdge(g, "checkoutservice", "currencyservice") || hasEdge(g, "loadgen", "currencyservice") {
		t.Fatalf("the oldest Edges are still there: %+v", g.Edges)
	}
}

// The rate signals look at the last minute only.
func TestNewConnectionsAndFailuresAreOverTheLastMinute(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	a, b := t0, t0.Add(30*time.Second)
	f1 := feCurrency(estMax)
	f1.isNew = true
	f1again := feCurrency(estMax)
	f2 := fl{id: 12, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax, isNew: true, unans: true}
	s, _ = build(s, a, batch("master-2", a, estMax, f1))
	s, _ = build(s, b, batch("master-2", b, estMax, f1again, f2))

	_, g := build(s, t0.Add(59*time.Second))
	e := findEdge(t, g, "frontend", "currencyservice")
	if e.NewConns1m != 2 || e.FailedAttempts1m != 1 {
		t.Fatalf("at +59s: new=%d failed=%d, want 2 and 1", e.NewConns1m, e.FailedAttempts1m)
	}
	_, g = build(s, t0.Add(61*time.Second))
	e = findEdge(t, g, "frontend", "currencyservice")
	if e.NewConns1m != 1 || e.FailedAttempts1m != 1 {
		t.Fatalf("at +61s: new=%d failed=%d, want 1 and 1", e.NewConns1m, e.FailedAttempts1m)
	}
	_, g = build(s, t0.Add(91*time.Second))
	e = findEdge(t, g, "frontend", "currencyservice")
	if e.NewConns1m != 0 || e.FailedAttempts1m != 0 {
		t.Fatalf("at +91s: new=%d failed=%d, want 0 and 0", e.NewConns1m, e.FailedAttempts1m)
	}
}

// The open-connection gauge leaves closed entries out.
func TestActiveConnectionsDoNotCountClosedEntries(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	est := feCurrency(estMax)
	tw := fl{id: 12, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", state: tcpTimeWait, timeout: 100}
	cl := fl{id: 13, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", state: tcpClose, timeout: 9}
	_, g := build(s, t0, batch("master-2", t0, estMax, est, tw, cl))
	if e := findEdge(t, g, "frontend", "currencyservice"); e.ActiveConns != 1 {
		t.Fatalf("active = %d, want 1 (the ESTABLISHED one)", e.ActiveConns)
	}
}

// An attempt that got no answer is a failure on the Edge even when the entry
// is already gone; it is not an open connection.
func TestFailedAttemptThatVanishedStillCountsOnTheEdge(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	gone := fl{id: 21, src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", state: 1, unans: true, gone: true}
	_, g := build(s, t0, batch("master-2", t0, estMax, gone))
	e := findEdge(t, g, "frontend", "currencyservice")
	if e.FailedAttempts1m != 1 || e.ActiveConns != 0 || e.State != api.EdgeGone {
		t.Fatalf("edge = %+v, want one failure, no open connection, gone", e)
	}
}

// A workload with replicas on two nodes is one Edge fed by both nodes' tables.
// It is gone only when neither node has it.
func TestEdgeFedByTwoNodes(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	fromOne := fl{id: 1, src: "10.42.0.49", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax}
	fromTwo := fl{id: 2, src: "10.42.0.49", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax} // same workload name via the same Pod IP: master-1 only
	_ = fromTwo
	// Two replicas: the second one is a Pod of the same Deployment on master-3.
	sn := snapshot()
	sn.Pods = append(sn.Pods, deployPod(ns, "checkoutservice", "10.42.2.60", "master-3"))
	fromThree := fl{id: 3, src: "10.42.2.60", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax}

	var g api.Topology
	s, g = Build(s, []FlowBatchFromNode{
		batch("master-1", t0, estMax, fromOne),
		batch("master-3", t0, estMax, fromThree),
	}, sn, nil, t0)
	if e := findEdge(t, g, "checkoutservice", "currencyservice"); e.ActiveConns != 2 {
		t.Fatalf("open connections = %d, want 2 (one per node)", e.ActiveConns)
	}
	at := t0.Add(10 * time.Second)
	s, g = Build(s, []FlowBatchFromNode{batch("master-1", at, estMax)}, sn, nil, at)
	e := findEdge(t, g, "checkoutservice", "currencyservice")
	if e.State == api.EdgeGone || e.ActiveConns != 1 {
		t.Fatalf("master-1 lost it, master-3 has it: %+v", e)
	}
	at = at.Add(10 * time.Second)
	_, g = Build(s, []FlowBatchFromNode{batch("master-3", at, estMax)}, sn, nil, at)
	if e := findEdge(t, g, "checkoutservice", "currencyservice"); e.State != api.EdgeGone {
		t.Fatalf("neither node has it: %+v", e)
	}
}

type fakeProbes map[[2]string]ProbeQuality

func (f fakeProbes) Connect(node, service string) (ProbeQuality, bool) {
	q, ok := f[[2]string{node, service}]
	return q, ok
}

// L2: the Probe of the caller's node is attached to the Edge as a different
// kind of number, and an Edge with no Probe data has none.
func TestProbeQualityComesFromTheCallersNode(t *testing.T) {
	probes := fakeProbes{
		{"master-2", "currencyservice"}: {P95MS: 4.5, HasRTT: true},
		{"master-1", "currencyservice"}: {P95MS: 99, HasRTT: true}, // another node's Agent: must not be used
		{"master-2", "frontend"}:        {Timeout: true},
	}
	s := NewState(Options{Namespace: ns})
	toFrontend := fl{id: 5, src: "10.42.1.30", dst: "10.43.193.37", dport: 80, rsrc: "10.42.1.26", timeout: estMax}
	_, g := Build(s, []FlowBatchFromNode{batch("master-2", t0, estMax, feCurrency(estMax), toFrontend)}, snap, probes, t0)

	e := findEdge(t, g, "frontend", "currencyservice")
	if e.RTTMS == nil || *e.RTTMS != 4.5 || e.ProbeTimeout {
		t.Fatalf("edge = %+v, want rtt 4.5 from master-2's Agent", e)
	}
	a := findEdge(t, g, "observer-system/observer-agent", "frontend")
	if a.RTTMS != nil || !a.ProbeTimeout {
		t.Fatalf("agent edge = %+v, want no rtt and a probe timeout", a)
	}

	// No Probe view at all: no number, no timeout.
	_, g = Build(s, []FlowBatchFromNode{batch("master-2", t0, estMax, feCurrency(estMax))}, snap, nil, t0)
	if e := findEdge(t, g, "frontend", "currencyservice"); e.RTTMS != nil || e.ProbeTimeout {
		t.Fatalf("edge without a probe view = %+v", e)
	}
}

// The Probe goes through the Service the caller used; an Edge with no Service
// uses the target's name.
func TestProbeServiceIsViaOrTarget(t *testing.T) {
	probes := fakeProbes{{"master-1", "frontend-external"}: {P95MS: 7, HasRTT: true}}
	s := NewState(Options{Namespace: ns})
	nodeport := fl{id: 7, src: "10.42.0.68", dst: "192.168.64.12", dport: 30349, rsrc: "192.168.64.12", rdst: "192.168.64.11", timeout: estMax}
	_, g := Build(s, []FlowBatchFromNode{batch("master-1", t0, estMax, nodeport)}, snap, probes, t0)
	e := findEdge(t, g, "loadgen", "frontend-external")
	if e.RTTMS == nil || *e.RTTMS != 7 {
		t.Fatalf("edge = %+v", e)
	}
}

// Nodes of the graph are the Edges' ends, plus the observed Namespace's
// workloads that have no Edge, marked as metadata only.
func TestNodesIncludeMetadataOnlyWorkloads(t *testing.T) {
	s := NewState(Options{Namespace: ns, NodeState: func(n string) string {
		if n == "frontend" {
			return "up"
		}
		return ""
	}})
	toFrontend := fl{id: 5, src: External2(), dst: "192.168.64.11", dport: 30349, rsrc: "10.42.1.26", rdst: "10.42.0.0"}
	_, g := build(s, t0, batch("master-1", t0, estMax, toFrontend, feCurrencyOnMaster1()))

	byName := map[string]api.TopologyNode{}
	for _, n := range g.Nodes {
		byName[n.Name] = n
	}
	if byName["frontend"].State != "up" || byName["frontend"].MetaOnly {
		t.Errorf("frontend = %+v", byName["frontend"])
	}
	if n, ok := byName[External]; !ok || n.MetaOnly {
		t.Errorf("external = %+v, present=%v", n, ok)
	}
	// cartservice and checkoutservice have no Edge in this batch.
	for _, name := range []string{"cartservice", "checkoutservice"} {
		if n, ok := byName[name]; !ok || !n.MetaOnly {
			t.Errorf("%s = %+v, present=%v, want metadata only", name, n, ok)
		}
	}
	// Another Namespace's workloads and the observer's own are not listed as
	// metadata-only nodes.
	for _, name := range []string{"kube-system/coredns", "observer-system/observer-agent", "kube-system/svclb-frontend"} {
		if _, ok := byName[name]; ok {
			t.Errorf("%s is listed without an Edge", name)
		}
	}
	// A stable order.
	for i := 1; i < len(g.Nodes); i++ {
		if g.Nodes[i-1].Name >= g.Nodes[i].Name {
			t.Fatalf("nodes not sorted: %v", g.Nodes)
		}
	}
}

func External2() string { return "192.168.64.1" }

func feCurrencyOnMaster1() fl {
	return fl{id: 8, src: "10.42.0.68", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26", timeout: estMax}
}

// Build does not change the State it is given, so a caller can keep the old
// one or call Build twice from it with different inputs.
func TestBuildDoesNotMutateItsInput(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	s1, _ := build(s, t0, batch("master-2", t0, estMax, feCurrency(estMax)))
	n, c := s1.Len(), s1.Counters()

	f := fl{id: 9, src: "10.42.1.26", dst: "10.43.59.230", dport: 7070, rsrc: "10.42.2.33", timeout: estMax, isNew: true}
	s2, _ := build(s1, t0.Add(time.Second), batch("master-2", t0.Add(time.Second), estMax, f))
	if s1.Len() != n || s1.Counters() != c {
		t.Fatalf("the input State changed: %d edges, %+v", s1.Len(), s1.Counters())
	}
	if s2.Len() != 2 {
		t.Fatalf("the new State has %d edges, want 2", s2.Len())
	}
	// The same input twice gives the same answer.
	_, g1 := build(s1, t0.Add(time.Minute))
	_, g2 := build(s1, t0.Add(time.Minute))
	if len(g1.Edges) != len(g2.Edges) || g1.Edges[0] != g2.Edges[0] {
		t.Fatal("Build is not deterministic")
	}
}

// Dropped entries are counted by reason, for /diag.
func TestDropCounters(t *testing.T) {
	s := NewState(Options{Namespace: ns})
	infra := fl{id: 1, src: "10.42.0.1", dst: "10.42.0.49", dport: 5050}
	other := fl{id: 2, src: "10.42.1.26", dst: "10.42.0.26", dport: 7000}
	toNet := fl{id: 3, src: "10.42.0.68", dst: "93.184.216.34", dport: 443}
	outside := fl{id: 4, src: "172.16.0.5", dst: "93.184.216.34", dport: 443}
	good := feCurrencyOnMaster1()
	s, _ = build(s, t0, batch("master-1", t0, estMax, infra, other, toNet, outside, good))
	c := s.Counters()
	if c.Entries != 5 || c.DroppedInfra != 1 || c.DroppedOtherNode != 1 || c.DroppedNoService != 1 || c.DroppedOutside != 1 {
		t.Fatalf("counters = %+v", c)
	}
}

// The zero State is usable: Build fills in the defaults.
func TestZeroStateWorks(t *testing.T) {
	_, g := Build(State{}, []FlowBatchFromNode{batch("master-1", t0, estMax, feCurrencyOnMaster1())}, snap, nil, t0)
	if !hasEdge(g, "loadgen", "currencyservice") {
		t.Fatalf("edges = %+v", g.Edges)
	}
}
