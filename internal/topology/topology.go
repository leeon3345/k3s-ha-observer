// Package topology builds the service graph from the conntrack collectors'
// flow batches (TASK-014 Scope 4, ADR-011 D2·D3). It is the Hub-side
// aggregation: the collectors send what each node's kernel saw, and this
// package says which of it is an Edge between which workloads, and keeps the
// Edges up to date.
//
// Build is a pure function of the previous state, the batches received, one
// Kubernetes snapshot and a clock reading. Nothing here reads a clock, a
// socket or the engine, so every rule is a table or a sequence of calls in a
// test (AC1, AC3). The Hub calls it when a flow batch arrives, to take that
// node's table in, and once a second with no batches, for the idle and gone
// judgement; it is not part of the detection engine's Step (TASK-014 Q2).
package topology

import (
	"sort"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Defaults of the Task: 1,000 Edges (ADR-007 K7), idle after ten minutes
// (ADR-011 D2), a one-minute window for the rate signals.
const (
	DefaultEdgeLimit     = 1000
	DefaultIdleAfter     = 10 * time.Minute
	DefaultGoneRetention = 30 * time.Minute
	rateWindow           = time.Minute
)

// Edge sources. Every Edge here is "observed": a connection was seen. The
// constant for the Probe-only source is the api's string, not produced by this
// package (a Probe says nothing about who the caller is).
const SourceObserved = "observed"

// Options configures the aggregation.
type Options struct {
	// Namespace is the observed Namespace, whose names stand bare in the
	// graph. Other Namespaces' names are prefixed.
	Namespace string
	// EdgeLimit bounds the table; the least recently observed Edge goes first
	// and is counted (ADR-007 K7).
	EdgeLimit int
	// IdleAfter is how long an Edge whose entries are still in the table may
	// show no activity before it is idle. GoneRetention is how long a gone
	// Edge stays listed after it was last seen.
	IdleAfter     time.Duration
	GoneRetention time.Duration
	// NodeState returns the engine's verdict for a node of the graph, or "".
	// It is a function so this package does not import the engine.
	NodeState func(name string) string
}

func (o Options) withDefaults() Options {
	if o.EdgeLimit <= 0 {
		o.EdgeLimit = DefaultEdgeLimit
	}
	if o.IdleAfter <= 0 {
		o.IdleAfter = DefaultIdleAfter
	}
	if o.GoneRetention <= 0 {
		o.GoneRetention = DefaultGoneRetention
	}
	return o
}

// FlowBatchFromNode is one applied flow batch with the Hub's receive time.
// The node is the batch's agent_id, which the receive path has verified.
type FlowBatchFromNode struct {
	Batch    wire.FlowBatch
	RecvTime time.Time
}

// ProbeQuality is what the Agent's Probe knows about one Service from one
// node.
type ProbeQuality struct {
	// P95MS is the TCP connect RTT p95 over the recent Probes; HasRTT is false
	// when there is none (every recent Probe failed).
	P95MS  float64
	HasRTT bool
	// Timeout is true when the latest Probe timed out.
	Timeout bool
}

// ProbeView answers what the Probe from the caller's node says about a
// Service (ADR-011 D3: the Edge carries the value of the Agent on the node the
// caller runs on). A nil ProbeView means no Probe data. ok is false when that
// node's Agent has not probed the Service.
type ProbeView interface {
	Connect(callerNode, service string) (q ProbeQuality, ok bool)
}

type edgeKey struct{ from, to string }

// nodeObs is what one node's latest dump said about an Edge.
type nodeObs struct {
	present bool
	open    int
	at      time.Time
}

type event struct {
	at time.Time
	n  int
}

type edgeState struct {
	via          string
	observer     bool
	system       bool
	lastObserved time.Time
	// lastActivity is the last time something happened on the Edge: a new
	// connection, a failed attempt, a state that is not steady, or an
	// ESTABLISHED entry whose timeout was just reset. An Edge starts with its
	// discovery time, so it has ten minutes before it can be idle.
	lastActivity time.Time
	byNode       map[string]nodeObs
	news         []event
	fails        []event
}

func (e *edgeState) clone() *edgeState {
	c := *e
	c.byNode = make(map[string]nodeObs, len(e.byNode))
	for k, v := range e.byNode {
		c.byNode[k] = v
	}
	c.news = append([]event(nil), e.news...)
	c.fails = append([]event(nil), e.fails...)
	return &c
}

func (e *edgeState) present() bool {
	for _, o := range e.byNode {
		if o.present {
			return true
		}
	}
	return false
}

func (e *edgeState) open() int {
	n := 0
	for _, o := range e.byNode {
		if o.present {
			n += o.open
		}
	}
	return n
}

// callerNode is the node that last saw the Edge, which is where the caller
// runs.
func (e *edgeState) callerNode() string {
	best, name := time.Time{}, ""
	for n, o := range e.byNode {
		if o.at.After(best) || (o.at.Equal(best) && n < name) {
			best, name = o.at, n
		}
	}
	return name
}

func sumSince(evs []event, cutoff time.Time) int {
	n := 0
	for _, ev := range evs {
		if ev.at.After(cutoff) {
			n += ev.n
		}
	}
	return n
}

// Counters count what Build did with the entries it was given, for /diag.
type Counters struct {
	Entries int
	// Dropped by reason: infrastructure, another node's Pod, no Service, and
	// outside the cluster.
	DroppedInfra     int
	DroppedOtherNode int
	DroppedNoService int
	DroppedOutside   int
	// Evicted counts Edges removed because the table was full (ADR-007 K7).
	Evicted uint64
}

// State is the Edge table. The zero value is not usable; NewState builds one.
// Build never changes the State it is given.
type State struct {
	opts     Options
	edges    map[edgeKey]*edgeState
	counters Counters
}

// NewState returns an empty table.
func NewState(o Options) State {
	return State{opts: o.withDefaults(), edges: map[edgeKey]*edgeState{}}
}

// Len is the number of Edges held.
func (s State) Len() int { return len(s.edges) }

// Counters returns what Build has done so far.
func (s State) Counters() Counters { return s.counters }

func (s State) clone() State {
	c := State{opts: s.opts.withDefaults(), edges: make(map[edgeKey]*edgeState, len(s.edges)), counters: s.counters}
	for k, e := range s.edges {
		c.edges[k] = e.clone()
	}
	return c
}

// Build takes the flow batches in, judges every Edge at now and returns the
// new table and the graph for the API.
//
// A batch is the whole filtered table of one node at one dump. An Edge that
// node reported before and that is not in this batch is no longer in that
// node's table, which is what gone means; a node that has sent nothing leaves
// its Edges as they were, because silence does not say the connections ended
// (the Hub shows the collector as stopped instead). The batches are applied in
// the order given.
func Build(prev State, batches []FlowBatchFromNode, snap k8s.Snapshot, probes ProbeView, now time.Time) (State, api.Topology) {
	next := prev.clone()
	ix := newIndex(snap, next.opts.Namespace)

	for i := range batches {
		next.apply(ix, &batches[i])
	}
	next.settle(now)
	return next, next.render(ix, probes, now)
}

// apply takes one node's dump in.
func (s *State) apply(ix *index, b *FlowBatchFromNode) {
	node := b.Batch.AgentID
	recv := b.RecvTime

	type agg struct {
		via      string
		observer bool
		system   bool
		present  bool
		open     int
		news     int
		fails    int
		activity bool
	}
	aggs := map[edgeKey]*agg{}
	for _, f := range b.Batch.Flows {
		s.counters.Entries++
		h, reason, ok := ix.classify(node, f)
		if !ok {
			s.drop(reason)
			continue
		}
		k := edgeKey{h.from, h.to}
		a := aggs[k]
		if a == nil {
			a = &agg{}
			aggs[k] = a
		}
		if h.via != "" {
			a.via = h.via
		}
		a.observer = h.observer
		a.system = h.system
		if f.Unanswered {
			a.fails++
		}
		// An entry that already left the table is reported only so its failed
		// attempt is counted; it is not a connection the Edge still has.
		if f.Gone {
			continue
		}
		a.present = true
		if isOpen(f) {
			a.open++
		}
		if f.New {
			a.news++
		}
		if hasActivity(f, b.Batch.EstablishedTimeoutS) {
			a.activity = true
		}
	}

	for k, a := range aggs {
		e := s.edges[k]
		if e == nil {
			e = &edgeState{byNode: map[string]nodeObs{}, lastActivity: recv, lastObserved: recv}
			s.edges[k] = e
		}
		if a.via != "" {
			e.via = a.via
		}
		e.observer = a.observer
		e.system = a.system
		if a.present {
			e.byNode[node] = nodeObs{present: true, open: a.open, at: recv}
			e.lastObserved = recv
			if a.activity {
				e.lastActivity = recv
			}
		} else if o, had := e.byNode[node]; had && o.present {
			e.byNode[node] = nodeObs{at: recv}
		}
		if a.news > 0 {
			e.news = append(e.news, event{recv, a.news})
		}
		if a.fails > 0 {
			e.fails = append(e.fails, event{recv, a.fails})
			// A failed attempt is something that happened on the Edge.
			e.lastActivity = recv
		}
	}

	// An Edge this node reported before and that is not in this dump is gone
	// from this node's table.
	for k, e := range s.edges {
		if o, had := e.byNode[node]; had && o.present {
			if a, in := aggs[k]; !in || !a.present {
				e.byNode[node] = nodeObs{at: recv}
			}
		}
	}
}

func (s *State) drop(reason string) {
	switch reason {
	case dropInfra:
		s.counters.DroppedInfra++
	case dropOtherNode:
		s.counters.DroppedOtherNode++
	case dropNotService:
		s.counters.DroppedNoService++
	default:
		s.counters.DroppedOutside++
	}
}

// settle drops what is old and enforces the table limit.
func (s *State) settle(now time.Time) {
	cutoff := now.Add(-rateWindow)
	for k, e := range s.edges {
		e.news = pruneEvents(e.news, cutoff)
		e.fails = pruneEvents(e.fails, cutoff)
		if !e.present() && now.Sub(e.lastObserved) > s.opts.GoneRetention && len(e.fails) == 0 {
			delete(s.edges, k)
		}
	}
	for len(s.edges) > s.opts.EdgeLimit {
		var victim edgeKey
		var oldest time.Time
		first := true
		for k, e := range s.edges {
			// Ties go to the smaller name so the choice is the same every run.
			if first || e.lastObserved.Before(oldest) ||
				(e.lastObserved.Equal(oldest) && (k.from < victim.from || (k.from == victim.from && k.to < victim.to))) {
				victim, oldest, first = k, e.lastObserved, false
			}
		}
		delete(s.edges, victim)
		s.counters.Evicted++
	}
}

func pruneEvents(evs []event, cutoff time.Time) []event {
	i := 0
	for i < len(evs) && !evs[i].at.After(cutoff) {
		i++
	}
	return evs[i:]
}

func (e *edgeState) stateAt(now time.Time, idleAfter time.Duration) string {
	switch {
	case !e.present():
		return api.EdgeGone
	case now.Sub(e.lastActivity) > idleAfter:
		return api.EdgeIdle
	default:
		return api.EdgeActive
	}
}

// render builds the API graph: the Edges in a stable order, the nodes they
// connect, and the workloads that exist in the metadata only.
func (s *State) render(ix *index, probes ProbeView, now time.Time) api.Topology {
	cutoff := now.Add(-rateWindow)
	out := api.Topology{Nodes: []api.TopologyNode{}, Edges: []api.TopologyEdge{}}
	named := map[string]bool{}

	keys := make([]edgeKey, 0, len(s.edges))
	for k := range s.edges {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].from != keys[j].from {
			return keys[i].from < keys[j].from
		}
		return keys[i].to < keys[j].to
	})
	for _, k := range keys {
		e := s.edges[k]
		edge := api.TopologyEdge{
			From:             k.from,
			To:               k.to,
			Source:           SourceObserved,
			LastSeenAt:       e.lastObserved.UTC(),
			LastActivityAt:   e.lastActivity.UTC(),
			ViaService:       e.via,
			Observer:         e.observer,
			System:           e.system,
			State:            e.stateAt(now, s.opts.IdleAfter),
			NewConns1m:       sumSince(e.news, cutoff),
			ActiveConns:      e.open(),
			FailedAttempts1m: sumSince(e.fails, cutoff),
		}
		if probes != nil {
			svc := e.via
			if svc == "" {
				svc = k.to
			}
			if q, ok := probes.Connect(e.callerNode(), svc); ok {
				if q.HasRTT {
					v := q.P95MS
					edge.RTTMS = &v
				}
				edge.ProbeTimeout = q.Timeout
			}
		}
		out.Edges = append(out.Edges, edge)
		named[k.from], named[k.to] = true, true
	}

	// Workloads of the observed Namespace with no Edge: "메타데이터상 존재".
	metaOnly := map[string]bool{}
	for _, info := range ix.pods {
		if !named[info.workload] && !info.observer && ix.namespaceOf(info.workload) {
			metaOnly[info.workload] = true
		}
	}
	names := make([]string, 0, len(named)+len(metaOnly))
	for n := range named {
		names = append(names, n)
	}
	for n := range metaOnly {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		node := api.TopologyNode{Name: n, MetaOnly: metaOnly[n]}
		if s.opts.NodeState != nil {
			node.State = s.opts.NodeState(n)
		}
		out.Nodes = append(out.Nodes, node)
	}
	return out
}

// namespaceOf reports whether a workload name belongs to the observed
// Namespace, which is the case when it carries no Namespace prefix.
func (ix *index) namespaceOf(workload string) bool {
	for i := 0; i < len(workload); i++ {
		if workload[i] == '/' {
			return false
		}
	}
	return true
}
