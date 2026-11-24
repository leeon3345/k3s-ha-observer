package hub

import (
	"sort"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/topology"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// This file connects the Edge aggregation to the Hub (TASK-014 Scope 4·5·6,
// Q2). The flow receive path hands every applied batch to flowFeed without
// waiting; the engine loop's once-a-second step drains it, runs the
// aggregation and publishes the graph. The aggregation is not part of the
// detection engine's Step: it does not touch the engine's rules, state or its
// determinism tests, and the engine does not read it (Out of Scope of the
// Task).

// flowFeed carries applied flow batches from the receive path to the loop. It
// has the same contract as feed: offer never blocks, a full queue drops the
// batch and counts it. A dropped flow batch is one dump that is not folded in;
// the next dump is a whole table and replaces it.
type flowFeed struct {
	ch      chan collector.FlowEvent
	dropped atomic.Uint64
	offered atomic.Uint64
}

func newFlowFeed(capacity int) *flowFeed {
	if capacity <= 0 {
		capacity = DefaultFeedCapacity
	}
	return &flowFeed{ch: make(chan collector.FlowEvent, capacity)}
}

func (f *flowFeed) offer(e collector.FlowEvent) {
	select {
	case f.ch <- e:
		f.offered.Add(1)
	default:
		f.dropped.Add(1)
	}
}

func (f *flowFeed) drain() []collector.FlowEvent {
	var out []collector.FlowEvent
	for {
		select {
		case e := <-f.ch:
			out = append(out, e)
		default:
			return out
		}
	}
}

// probeWindow is how far back the Probe p95 looks (a minute of five-second
// Probes), the same span the dashboard's error rate uses.
const probeWindow = time.Minute

// probeConnect answers the Edge's Probe question from the store: the TCP
// connect results of one node's Agent towards one Service (ADR-011 D3).
type probeConnect struct {
	st      *store.Store
	targets []wire.Target
	now     time.Time
}

func (p probeConnect) targetID(service string) (string, bool) {
	for _, t := range p.targets {
		if t.Service == service {
			return t.ID, true
		}
		for _, m := range t.MergedServices {
			if m == service {
				return t.ID, true
			}
		}
	}
	return "", false
}

// Connect implements topology.ProbeView. ok is false when that node's Agent
// has no recent connect result for the Service.
func (p probeConnect) Connect(node, service string) (topology.ProbeQuality, bool) {
	id, found := p.targetID(service)
	if !found || node == "" {
		return topology.ProbeQuality{}, false
	}
	key := store.ProbeKey{AgentID: node, TargetID: id, Kind: wire.ProbeKindConnect}
	var times []float64
	for _, r := range p.st.ProbeRange(key, p.now.Add(-probeWindow), p.now) {
		if r.Current && r.Result.Outcome == wire.ProbeOutcomeOK {
			times = append(times, r.Result.ConnectMS)
		}
	}
	latest, have := p.st.LatestProbe(key)
	if len(times) == 0 && !have {
		return topology.ProbeQuality{}, false
	}
	q := topology.ProbeQuality{Timeout: have && latest.Outcome == wire.ProbeOutcomeTimeout}
	if len(times) > 0 {
		q.P95MS, q.HasRTT = percentile(times, 0.95), true
	}
	return q, true
}

// nodeState is the engine's last verdict for a service, for the graph's nodes.
func (h *hubRun) nodeState(name string) string {
	v := h.view.Load()
	if v == nil {
		return ""
	}
	for _, s := range v.Services {
		if s.Name == name {
			return s.State
		}
	}
	return ""
}

// stepTopology folds the flow batches that arrived into the Edge table and
// publishes the graph. It runs on the engine loop goroutine, which owns
// h.topo.
func (h *hubRun) stepTopology(now time.Time, snap k8s.Snapshot, targets []wire.Target) {
	var batches []topology.FlowBatchFromNode
	for _, e := range h.flowFeed.drain() {
		batches = append(batches, topology.FlowBatchFromNode{Batch: *e.Batch, RecvTime: e.RecvTime})
	}
	probes := probeConnect{st: h.store, targets: targets, now: now}
	next, graph := topology.Build(h.topo, batches, snap, probes, now)
	h.topo = next
	// The loop owns h.topo, so what /diag reads is a copy published with the
	// graph, not the table itself.
	h.topoStats.Store(&topoStats{edges: next.Len(), counters: next.Counters()})

	for _, c := range h.flows.Collectors() {
		if c.Stopped {
			graph.CollectorsStopped = append(graph.CollectorsStopped, c.Node)
		}
	}
	sort.Strings(graph.CollectorsStopped)
	h.topoView.Store(&graph)
}

// topologyGraph is what GET /api/v1/topology serves: the last published graph,
// or an empty one before the first step.
func (h *hubRun) topologyGraph() api.Topology {
	if g := h.topoView.Load(); g != nil {
		return *g
	}
	return api.Topology{Nodes: []api.TopologyNode{}, Edges: []api.TopologyEdge{}}
}

// topoStats is the aggregation's counters as of the last step.
type topoStats struct {
	edges    int
	counters topology.Counters
}

// topologyDiag is the aggregation's part of /diag. It reads the copy the loop
// published, never h.topo, which only the loop goroutine may touch.
func (h *hubRun) topologyDiag() map[string]any {
	var st topoStats
	if p := h.topoStats.Load(); p != nil {
		st = *p
	}
	c := st.counters
	return map[string]any{
		"edges":              st.edges,
		"entries_total":      c.Entries,
		"dropped_infra":      c.DroppedInfra,
		"dropped_other_node": c.DroppedOtherNode,
		"dropped_no_service": c.DroppedNoService,
		"dropped_outside":    c.DroppedOutside,
		"evicted_total":      c.Evicted,
		"feed": map[string]any{
			"queued":        len(h.flowFeed.ch),
			"offered_total": h.flowFeed.offered.Load(),
			"dropped_total": h.flowFeed.dropped.Load(),
		},
	}
}
