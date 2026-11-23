// Package engine holds the detection rules of ADR-005 and ADR-006 as one
// pure function.
//
//	Step(state, input, now) -> (next state, events)
//
// There is no clock and no I/O inside. The caller reads the clock, collects
// what arrived since the last tick, and hands both in; the engine returns a
// new state and the events that happened. Nothing in this package reaches
// into the store, the Kubernetes cache or the database: TASK-012 builds the
// Input from those and records the events (TASK-009 Scope, ADR-006 D6 "DB
// 기록은 TASK-012").
//
// Why a pure function: ADR-005 and ADR-006 are tables of thresholds and
// transitions, and the only way to test a table row by row is to be able to
// state the whole input and read the whole output. A hidden clock or a
// background goroutine would make every row a timing experiment instead
// (TASK-003 "탐지 엔진 Task", TASK-009 Objective).
//
// Call cadence: ADR-006 D1 evaluates every second and reflects probe results
// as batches arrive. Step does both in one call — it applies the batches it is
// given and then evaluates — so the caller buffers arrivals and calls Step
// once per second. The extra delay is under one evaluation period, which is
// the "+ 평가 1초" already in the ADR-006 D2 detection-latency arithmetic.
//
// Everything is judged on the Hub clock: a batch's results are stamped with
// the Step time that applied them, never with the Agent's observed_at. Agent
// and Hub clocks are never compared (ADR-006 D1, ADR-005 D5).
//
// Map iteration is sorted everywhere. Two Steps with the same state, input and
// time must return the same events in the same order (TASK-009 AC2 (e)), and
// Go's map order is deliberately random.
package engine

import (
	"sort"
	"time"
)

// Config holds the thresholds of ADR-005 D6 and ADR-006 D8. Every value is an
// initial value the experiments may change (ADR-006 D8); nothing here is
// learned at run time.
type Config struct {
	// Heartbeat and node judgment (ADR-005 D1, D4, D6).
	HeartbeatSuspected   time.Duration // 10s: no receipt for this long
	HeartbeatUnreachable time.Duration // 15s
	RecoveryReceipts     int           // 2 consecutive receipts recover a node
	HubGrace             time.Duration // 15s after Hub start (ADR-007 D5)
	TokenReviewGrace     time.Duration // 15s after the first TokenReview success (ADR-008 D5)
	UnverifiableGuard    time.Duration // 15s after the last "verification unavailable" 503

	// Probe judgment (ADR-006 D1, D2).
	ResultFreshness time.Duration // 15s without a result empties a point
	FailStreak      int           // 2 consecutive failures make a point "failing"
	DownPoints      int           // 2 failing points make a service DOWN
	RestartWindow   time.Duration // 10s each way for the short-restart rule
	LateQueueWait   time.Duration // 5s of ring-buffer wait marks a batch late

	// Latency WARN (ADR-006 D4). Baselines are the configured initial values
	// only; learning and the DB round trip are stage 3 (TASK-009 Scope 3).
	LatencyMultiple      float64       // 3x baseline
	LatencyMinIncrease   time.Duration // and at least +50ms
	LatencyStreak        int           // 2 consecutive slow rounds per point
	LatencyCloseMultiple float64       // below 2x baseline
	LatencyCloseIncrease time.Duration // or below baseline +25ms
	BaselineConnect      time.Duration // 10ms
	BaselineHealth       time.Duration // 10ms
	BaselineBusiness     time.Duration // 25ms

	// Error rate (ADR-006 D4-1).
	ErrorRateWindow time.Duration // 1m
	ErrorRateOpen   float64       // 0.20 at two points or more
	ErrorRateClose  float64       // below 0.10 at two points or more

	// Resource overload (ADR-006 D5).
	ContainerCPUOpen     float64 // usage / limit >= 0.80
	ContainerCPUClose    float64 // below 0.70
	ContainerMemOpen     float64 // working set / limit >= 0.90
	ContainerMemClose    float64 // below 0.80
	NodeCPUOpen          float64 // usage ratio >= 0.90
	NodeCPUClose         float64 // below 0.80
	NodeMemAvailOpen     float64 // available / total < 0.10
	NodeMemAvailClose    float64 // at or above 0.20
	ResourceSamples      int     // 3 consecutive samples to open
	ResourceCloseSamples int     // 2 consecutive samples to close

	// Incident bookkeeping (ADR-006 D6).
	CloseEvaluations int           // 2 consecutive evaluations of the close rule
	RecurrenceWindow time.Duration // reopening within 60s is marked a recurrence
	MaxEvidenceBytes int           // 2KiB (ADR-007 K3)

	// IDPrefix is put into every incident ID this state creates:
	// inc-<IDPrefix>-NNNNNN. The counter starts again at 1 in every process, so
	// without a prefix two Hub instances would hand out the same ID and the
	// database's unique key would refuse the second (TASK-015 Scope 5, ADR-007
	// D4). The Hub passes the first 8 characters of its boot_id. Empty keeps
	// the plain inc-NNNNNN form, which is what a state with no database uses.
	IDPrefix string
}

// DefaultConfig returns the initial values of ADR-005 D6 and ADR-006 D8.
func DefaultConfig() Config {
	return Config{
		HeartbeatSuspected:   10 * time.Second,
		HeartbeatUnreachable: 15 * time.Second,
		RecoveryReceipts:     2,
		HubGrace:             15 * time.Second,
		TokenReviewGrace:     15 * time.Second,
		UnverifiableGuard:    15 * time.Second,

		ResultFreshness: 15 * time.Second,
		FailStreak:      2,
		DownPoints:      2,
		RestartWindow:   10 * time.Second,
		LateQueueWait:   5 * time.Second,

		LatencyMultiple:      3,
		LatencyMinIncrease:   50 * time.Millisecond,
		LatencyStreak:        2,
		LatencyCloseMultiple: 2,
		LatencyCloseIncrease: 25 * time.Millisecond,
		BaselineConnect:      10 * time.Millisecond,
		BaselineHealth:       10 * time.Millisecond,
		BaselineBusiness:     25 * time.Millisecond,

		ErrorRateWindow: time.Minute,
		ErrorRateOpen:   0.20,
		ErrorRateClose:  0.10,

		ContainerCPUOpen:     0.80,
		ContainerCPUClose:    0.70,
		ContainerMemOpen:     0.90,
		ContainerMemClose:    0.80,
		NodeCPUOpen:          0.90,
		NodeCPUClose:         0.80,
		NodeMemAvailOpen:     0.10,
		NodeMemAvailClose:    0.20,
		ResourceSamples:      3,
		ResourceCloseSamples: 2,

		CloseEvaluations: 2,
		RecurrenceWindow: 60 * time.Second,
		MaxEvidenceBytes: 2048,
	}
}

// AgentPhase is the per-Agent heartbeat state of ADR-005 D1. The key is the
// agent_id, which is the node name.
type AgentPhase string

const (
	AgentHealthy     AgentPhase = "healthy"
	AgentSuspected   AgentPhase = "suspected"
	AgentUnreachable AgentPhase = "unreachable"
)

// ServiceState is the per-service availability of ADR-006 D2.
type ServiceState string

const (
	ServiceUP        ServiceState = "up"
	ServiceSuspected ServiceState = "suspected"
	ServiceDOWN      ServiceState = "down"
)

// State is everything the engine remembers between Steps. It is a value:
// Step copies it, works on the copy and returns it, so the state handed in is
// never modified and a caller may keep an older one.
type State struct {
	cfg Config

	agents    map[string]agentState
	points    map[pointKey]pointState
	services  map[string]serviceState
	pods      map[string]podState
	resources map[resourceKey]resourceState
	latest    map[seriesKey]sampleValue
	// serviceOf remembers which service a target ID belongs to, so a Step
	// that arrives without a target list does not rename a service and
	// orphan its incidents.
	serviceOf map[string]string

	incidents map[IncidentKey]Incident
	closed    map[IncidentKey]closedRecord
	// nodeServices records, per open node incident, the services that were on
	// that node when it opened. ADR-006 D7 links by that moment's Pod cache,
	// not by the current one.
	nodeServices map[string][]string

	lastUnverifiableAt time.Time
	unverifiable       bool
	// authFailures counts 401 and 403 arrivals since this Hub started. It is
	// Hub-wide on purpose: the agent_id of an unauthenticated body is not
	// trusted, so there is no per-Agent counter (ADR-005 D1, DR-5). The node
	// evidence shows it as "요청은 오지만 인증 실패".
	authFailures int
	nextID       int
}

// New returns the empty state. A zero Config is filled in with the ADR
// defaults field by field, so a caller may override one threshold without
// restating the table.
func New(cfg Config) State {
	return State{
		cfg:          withDefaults(cfg),
		agents:       map[string]agentState{},
		points:       map[pointKey]pointState{},
		services:     map[string]serviceState{},
		pods:         map[string]podState{},
		resources:    map[resourceKey]resourceState{},
		latest:       map[seriesKey]sampleValue{},
		serviceOf:    map[string]string{},
		incidents:    map[IncidentKey]Incident{},
		closed:       map[IncidentKey]closedRecord{},
		nodeServices: map[string][]string{},
	}
}

// withDefaults fills zero fields from DefaultConfig. A threshold of zero
// would silently mean "fire immediately", which is never what a caller that
// left a field out meant.
func withDefaults(cfg Config) Config {
	d := DefaultConfig()
	setD(&cfg.HeartbeatSuspected, d.HeartbeatSuspected)
	setD(&cfg.HeartbeatUnreachable, d.HeartbeatUnreachable)
	setI(&cfg.RecoveryReceipts, d.RecoveryReceipts)
	setD(&cfg.HubGrace, d.HubGrace)
	setD(&cfg.TokenReviewGrace, d.TokenReviewGrace)
	setD(&cfg.UnverifiableGuard, d.UnverifiableGuard)
	setD(&cfg.ResultFreshness, d.ResultFreshness)
	setI(&cfg.FailStreak, d.FailStreak)
	setI(&cfg.DownPoints, d.DownPoints)
	setD(&cfg.RestartWindow, d.RestartWindow)
	setD(&cfg.LateQueueWait, d.LateQueueWait)
	setF(&cfg.LatencyMultiple, d.LatencyMultiple)
	setD(&cfg.LatencyMinIncrease, d.LatencyMinIncrease)
	setI(&cfg.LatencyStreak, d.LatencyStreak)
	setF(&cfg.LatencyCloseMultiple, d.LatencyCloseMultiple)
	setD(&cfg.LatencyCloseIncrease, d.LatencyCloseIncrease)
	setD(&cfg.BaselineConnect, d.BaselineConnect)
	setD(&cfg.BaselineHealth, d.BaselineHealth)
	setD(&cfg.BaselineBusiness, d.BaselineBusiness)
	setD(&cfg.ErrorRateWindow, d.ErrorRateWindow)
	setF(&cfg.ErrorRateOpen, d.ErrorRateOpen)
	setF(&cfg.ErrorRateClose, d.ErrorRateClose)
	setF(&cfg.ContainerCPUOpen, d.ContainerCPUOpen)
	setF(&cfg.ContainerCPUClose, d.ContainerCPUClose)
	setF(&cfg.ContainerMemOpen, d.ContainerMemOpen)
	setF(&cfg.ContainerMemClose, d.ContainerMemClose)
	setF(&cfg.NodeCPUOpen, d.NodeCPUOpen)
	setF(&cfg.NodeCPUClose, d.NodeCPUClose)
	setF(&cfg.NodeMemAvailOpen, d.NodeMemAvailOpen)
	setF(&cfg.NodeMemAvailClose, d.NodeMemAvailClose)
	setI(&cfg.ResourceSamples, d.ResourceSamples)
	setI(&cfg.ResourceCloseSamples, d.ResourceCloseSamples)
	setI(&cfg.CloseEvaluations, d.CloseEvaluations)
	setD(&cfg.RecurrenceWindow, d.RecurrenceWindow)
	setI(&cfg.MaxEvidenceBytes, d.MaxEvidenceBytes)
	return cfg
}

func setD(p *time.Duration, def time.Duration) {
	if *p <= 0 {
		*p = def
	}
}

func setI(p *int, def int) {
	if *p <= 0 {
		*p = def
	}
}

func setF(p *float64, def float64) {
	if *p <= 0 {
		*p = def
	}
}

// Config returns the thresholds this state judges with.
func (s State) Config() Config { return s.cfg }

// clone deep-copies the state. Every map and every slice reachable from one
// is copied, so the returned state shares nothing with s.
func (s State) clone() State {
	out := s
	out.agents = make(map[string]agentState, len(s.agents))
	for k, v := range s.agents {
		out.agents[k] = v
	}
	out.points = make(map[pointKey]pointState, len(s.points))
	for k, v := range s.points {
		v.Window = append([]resultMark(nil), v.Window...)
		out.points[k] = v
	}
	out.services = make(map[string]serviceState, len(s.services))
	for k, v := range s.services {
		v.PodUIDs = append([]string(nil), v.PodUIDs...)
		out.services[k] = v
	}
	out.pods = make(map[string]podState, len(s.pods))
	for k, v := range s.pods {
		out.pods[k] = v
	}
	out.resources = make(map[resourceKey]resourceState, len(s.resources))
	for k, v := range s.resources {
		out.resources[k] = v
	}
	out.latest = make(map[seriesKey]sampleValue, len(s.latest))
	for k, v := range s.latest {
		out.latest[k] = v
	}
	out.serviceOf = make(map[string]string, len(s.serviceOf))
	for k, v := range s.serviceOf {
		out.serviceOf[k] = v
	}
	out.incidents = make(map[IncidentKey]Incident, len(s.incidents))
	for k, v := range s.incidents {
		out.incidents[k] = v.clone()
	}
	out.closed = make(map[IncidentKey]closedRecord, len(s.closed))
	for k, v := range s.closed {
		out.closed[k] = v
	}
	out.nodeServices = make(map[string][]string, len(s.nodeServices))
	for k, v := range s.nodeServices {
		out.nodeServices[k] = append([]string(nil), v...)
	}
	return out
}

// Input is everything that happened since the previous Step plus the current
// view of the slowly changing context. The engine holds no reference to it.
type Input struct {
	// Batches are the Agent batches the Hub accepted since the last Step, in
	// arrival order. Only an accepted batch on the main Agent path is a
	// heartbeat (ADR-005 D1); the caller does not put rejected arrivals here.
	Batches []Batch
	// AuthFailures counts arrivals rejected with 401 or 403 since the last
	// Step. It is a Hub-wide count, not per Agent: the agent_id in an
	// unauthenticated body is not trusted (ADR-005 D1, DR-5).
	AuthFailures int
	// AuthUnverifiable reports that the Hub answered at least one request with
	// a "verification unavailable" 503 since the last Step. It arms the
	// ADR-005 D1 guard. Shutting-down and table-full 503s do not belong here.
	AuthUnverifiable bool
	// Hub is the observer's own timing, for the restart grace.
	Hub HubInfo
	// K8s is the current Pod and Node cache (ADR-004).
	K8s K8sSnapshot
	// Targets is the current probe target list (ADR-002 D5, TASK-007).
	Targets []TargetInfo
}

// HubInfo is the observer's own state, for the ADR-007 D5 restart grace.
type HubInfo struct {
	// StartedAt is when this Hub process started. The grace runs until
	// StartedAt + HubGrace.
	StartedAt time.Time
	// TokenReviewOKAt is the first TokenReview success. While it is zero the
	// grace has not even started to run out (ADR-005 D1, ADR-008 D5).
	TokenReviewOKAt time.Time
}

// Batch is one accepted Agent batch. The engine reads only what it judges on;
// the store keeps the rest.
type Batch struct {
	AgentID     string
	BootID      string
	Seq         uint64
	Attempt     int
	QueueWaitMS int64
	Probes      []ProbeResult
	Samples     []MetricSample
	// MetricsError says the batch carried a metric collection failure instead
	// of samples (ADR-003 D5). It is an observer event, never a target verdict.
	MetricsError bool
}

// TargetInfo is one entry of the probe target list, as far as the engine
// needs it.
type TargetInfo struct {
	// TargetID is what a ProbeResult names (ADR-002 D5).
	TargetID string
	// Service is the display name of the service behind this target
	// ("namespace/name"). Incidents are keyed on it. Empty means the
	// TargetID is used as the name.
	Service string
	// Business says this target carries the home-page business call
	// (ADR-002 D8); only frontend has one.
	Business bool
	// Related are the services the home-page call passes through
	// (ADR-002 D8). They are the "관련 서비스" of the ADR-006 D3 dependency
	// classification and the D7 absorption rule.
	Related []string
}

// K8sSnapshot is the Pod and Node cache (ADR-004 D3). Staleness is decided by
// the cache owner, not here: ADR-004 D4 defines it and the engine only reads
// the verdict, so the two cannot drift apart.
type K8sSnapshot struct {
	Ready bool
	Stale bool
	Age   time.Duration
	Nodes []NodeInfo
	Pods  []PodInfo
}

// NodeInfo is one node's Ready condition, evidence K of ADR-005 D2.
type NodeInfo struct {
	Name string
	// Ready is the condition value as the API reports it: "True", "False" or
	// "Unknown". Empty means the cache has no value.
	Ready     string
	ChangedAt time.Time
}

// PodInfo is one Pod of the cache.
type PodInfo struct {
	Namespace string
	Name      string
	UID       string
	Node      string
	// Service is the service this Pod backs, as the target list names it.
	// Empty means the Pod is not an observed target's backend.
	Service      string
	Ready        bool
	RestartCount int
	Containers   []ContainerInfo
}

// ContainerInfo carries the limits the ADR-006 D5 ratios need. A zero limit
// means the container has none, which is "limit 없음", not zero capacity.
type ContainerInfo struct {
	Name          string
	CPULimitCores float64
	MemLimitBytes float64
}

// Step applies the input and evaluates every rule once. It returns the next
// state and the events of this evaluation. st is not modified.
func Step(st State, in Input, now time.Time) (State, []Event) {
	now = now.UTC()
	if st.agents == nil {
		// A zero State is usable: it gets the maps and the ADR default
		// thresholds. This has to happen before the clone, which would
		// otherwise produce a state with empty maps and every threshold at
		// zero, and a threshold of zero fires on the first evaluation.
		st = New(st.cfg)
	}
	next := st.clone()
	ec := &evalCtx{st: &next, in: &in, now: now}
	ec.prepare()
	ec.pruneClosed()
	ec.applyObserver()
	ec.applyBatches()
	ec.applyK8s()
	ec.evaluateAgents()
	ec.evaluateServices()
	ec.evaluateResources()
	return next, ec.events
}

// evalCtx is one Step. It holds the per-Step derivations so the rule
// functions do not recompute them.
type evalCtx struct {
	st     *State
	in     *Input
	now    time.Time
	events []Event

	cfg Config
	// agentIDs is every Agent the engine knows about, sorted.
	agentIDs []string
	// unreachable counts Agents in Suspected or Unreachable. Two or more of
	// them cap every service verdict at Suspected (ADR-006 D2).
	unreachable int
	// targets maps a target ID to its entry, and serviceOrder lists the
	// target IDs in a stable order.
	targets      map[string]TargetInfo
	targetOrder  []string
	podsByNode   map[string][]PodInfo
	servicePods  map[string][]PodInfo
	limits       map[containerKey]ContainerInfo
	nodes        map[string]NodeInfo
	graceActive  bool
	guardActive  bool
	hubGraceEnds time.Time
}

type containerKey struct {
	Namespace string
	Pod       string
	Container string
}

func (ec *evalCtx) prepare() {
	ec.cfg = ec.st.cfg
	ec.targets = make(map[string]TargetInfo, len(ec.in.Targets))
	for _, t := range ec.in.Targets {
		if t.TargetID == "" {
			continue
		}
		if _, dup := ec.targets[t.TargetID]; dup {
			continue
		}
		ec.targets[t.TargetID] = t
		ec.targetOrder = append(ec.targetOrder, t.TargetID)
		if t.Service != "" {
			ec.st.serviceOf[t.TargetID] = t.Service
		}
	}
	sort.Strings(ec.targetOrder)

	ec.nodes = make(map[string]NodeInfo, len(ec.in.K8s.Nodes))
	for _, n := range ec.in.K8s.Nodes {
		if n.Name != "" {
			ec.nodes[n.Name] = n
		}
	}
	ec.podsByNode = map[string][]PodInfo{}
	ec.servicePods = map[string][]PodInfo{}
	ec.limits = map[containerKey]ContainerInfo{}
	for _, p := range ec.in.K8s.Pods {
		if p.Node != "" {
			ec.podsByNode[p.Node] = append(ec.podsByNode[p.Node], p)
		}
		if p.Service != "" {
			ec.servicePods[p.Service] = append(ec.servicePods[p.Service], p)
		}
		for _, c := range p.Containers {
			ec.limits[containerKey{p.Namespace, p.Name, c.Name}] = c
		}
	}

	// The Agents the engine knows: everyone it has heard from, plus every node
	// in the cache. A node whose Agent has never reported since the Hub
	// started still has to become Unreachable once the grace is over —
	// ADR-005 D1 keys the state on the node name, and ADR-007 D5 has a
	// restarted Hub judge the nodes it restored (E5-H).
	seen := map[string]bool{}
	for id := range ec.st.agents {
		if !seen[id] {
			seen[id] = true
			ec.agentIDs = append(ec.agentIDs, id)
		}
	}
	for _, n := range ec.in.K8s.Nodes {
		if n.Name == "" || seen[n.Name] {
			continue
		}
		seen[n.Name] = true
		ec.agentIDs = append(ec.agentIDs, n.Name)
	}
	sort.Strings(ec.agentIDs)
	for _, id := range ec.agentIDs {
		ag, ok := ec.st.agents[id]
		if !ok {
			ag = agentState{Phase: AgentHealthy, FirstSeenAt: ec.now}
			ec.st.agents[id] = ag
		}
		if ag.Phase != AgentHealthy {
			ec.unreachable++
		}
	}
}

// applyObserver records the Hub's own state: the restart grace of ADR-007 D5
// and the authentication-unverifiable guard of ADR-005 D1.
func (ec *evalCtx) applyObserver() {
	if ec.in.AuthUnverifiable {
		ec.st.lastUnverifiableAt = ec.now
	}
	cfg := ec.cfg
	if !ec.st.lastUnverifiableAt.IsZero() &&
		!ec.now.After(ec.st.lastUnverifiableAt.Add(cfg.UnverifiableGuard)) {
		ec.guardActive = true
	}
	if ec.guardActive != ec.st.unverifiable {
		ec.st.unverifiable = ec.guardActive
		reason := ObserverAuthVerifiable
		detail := "token review answers again; heartbeat judgment resumes"
		if ec.guardActive {
			reason = ObserverAuthUnverifiable
			detail = "token review unavailable (503); new heartbeat judgments held"
		}
		ec.emit(Event{
			Type:   EventObserver,
			Kind:   KindObserver,
			Reason: reason,
			Detail: detail,
		})
	}

	// ADR-005 D1: the grace is over only once both the Hub uptime and the
	// first TokenReview success are 15s behind us.
	hub := ec.in.Hub
	ec.graceActive = false
	if hub.StartedAt.IsZero() || ec.now.Before(hub.StartedAt.Add(cfg.HubGrace)) {
		ec.graceActive = true
	}
	if hub.TokenReviewOKAt.IsZero() || ec.now.Before(hub.TokenReviewOKAt.Add(cfg.TokenReviewGrace)) {
		ec.graceActive = true
	}
	ec.hubGraceEnds = hub.StartedAt.Add(cfg.HubGrace)
}

// Grace reports whether the ADR-007 D5 restart grace is still running; the
// dashboard shows "관측자 재시작 후 유예 중" while it is.
func (s State) Grace(hub HubInfo, now time.Time) bool {
	now = now.UTC()
	if hub.StartedAt.IsZero() || now.Before(hub.StartedAt.Add(s.cfg.HubGrace)) {
		return true
	}
	if hub.TokenReviewOKAt.IsZero() || now.Before(hub.TokenReviewOKAt.Add(s.cfg.TokenReviewGrace)) {
		return true
	}
	return false
}

// Unverifiable reports whether the ADR-005 D1 authentication guard is armed.
func (s State) Unverifiable() bool { return s.unverifiable }

func (ec *evalCtx) emit(e Event) {
	if e.At.IsZero() {
		e.At = ec.now
	}
	ec.events = append(ec.events, e)
}
