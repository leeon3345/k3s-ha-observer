package hub

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/persist"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// valueFreshness is how long a node's measured values are shown after its
// last heartbeat. Past it the node strip shows "측정값 없음" instead of numbers
// that describe a machine nobody has heard from. It is judged on the Hub
// clock (the receive time), never by comparing an Agent timestamp with it
// (ADR-005 D5).
const valueFreshness = 30 * time.Second

// responseWindow and errorWindow are how much of a probe series the service
// card summarises: the judgment window of ADR-006 D1 for the response time,
// and the one minute of ADR-006 D4-1 for the error rate. Both are measured
// back from the newest result of the same series, so the Agent's clock is only
// ever compared with itself.
const (
	responseWindow = 15 * time.Second
	errorWindow    = time.Minute
)

// view is the result of one evaluation, immutable once published. The API
// functions read it, so a request never touches the engine state or waits for
// a Step.
type view struct {
	At       time.Time
	State    engine.State
	Hub      engine.HubInfo
	Nodes    []api.Node
	Services []api.Service
	Observer api.Observer
	Targets  []wire.Target
	K8s      engine.K8sSnapshot
	// Since remembers when each service entered the state it shows now, so the
	// next Step can carry it forward.
	Since map[string]sinceEntry
}

type sinceEntry struct {
	State string
	At    time.Time
}

// viewInputs is everything buildView reads.
type viewInputs struct {
	Now        time.Time
	State      engine.State
	Hub        engine.HubInfo
	K8sSnap    k8s.Snapshot
	K8s        engine.K8sSnapshot
	Targets    []wire.Target
	Store      *store.Store
	Heartbeats []collector.Heartbeat
	Open       []Incident
	Feed       feedStats
	Storage    bool // storage is not ok: nothing, or not everything, is written to a database
	// StorageState is persist.StateOK, StateDegraded or StateDisabled; empty
	// derives it from Storage (an old caller with no database). StoragePending
	// is how many incidents wait to be written.
	StorageState   string
	StoragePending int
	PrevSince      map[string]sinceEntry
}

func buildView(in viewInputs) *view {
	hb := make(map[string]time.Time, len(in.Heartbeats))
	for _, h := range in.Heartbeats {
		hb[h.AgentID] = h.RecvTime
	}
	v := &view{
		At:      in.Now,
		State:   in.State,
		Hub:     in.Hub,
		Targets: in.Targets,
		K8s:     in.K8s,
	}
	v.Nodes = buildNodes(in, hb)
	v.Services, v.Since = buildServices(in, hb)
	v.Observer = buildObserver(in)
	return v
}

// nodePhase maps the engine's per-Agent phase to the API's node state.
func nodePhase(p engine.AgentPhase) string {
	switch p {
	case engine.AgentHealthy:
		return api.StateHealthy
	case engine.AgentSuspected:
		return api.StateSuspected
	case engine.AgentUnreachable:
		return api.StateUnreachable
	}
	return api.StateUnknown
}

// netSeries finds, per node, the series of the cumulative network counters.
// The node has no total, only an interface list, so the sample names the
// interface it was read from (ADR-003 D1); the first one in key order is used,
// and the Agent sends one.
type netSeries struct {
	rx, tx map[string]store.SeriesKey
}

func findNetSeries(st *store.Store) netSeries {
	ns := netSeries{rx: map[string]store.SeriesKey{}, tx: map[string]store.SeriesKey{}}
	for _, k := range st.SeriesKeys() {
		if k.Target.Kind != wire.MetricTargetNode {
			continue
		}
		switch k.Name {
		case wire.MetricNetRxBytesTotal:
			if _, ok := ns.rx[k.AgentID]; !ok {
				ns.rx[k.AgentID] = k
			}
		case wire.MetricNetTxBytesTotal:
			if _, ok := ns.tx[k.AgentID]; !ok {
				ns.tx[k.AgentID] = k
			}
		}
	}
	return ns
}

func buildNodes(in viewInputs, hb map[string]time.Time) []api.Node {
	agents := map[string]engine.AgentView{}
	for _, a := range in.State.Agents() {
		agents[a.AgentID] = a
	}
	names := map[string]bool{}
	for n := range agents {
		names[n] = true
	}
	for _, n := range in.K8s.Nodes {
		if n.Name != "" {
			names[n.Name] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	nodeIncident := map[string]Incident{}
	for _, inc := range in.Open {
		if inc.Kind == engine.KindNode {
			nodeIncident[inc.Target] = inc
		}
	}
	nets := findNetSeries(in.Store)

	out := make([]api.Node, 0, len(sorted))
	for _, name := range sorted {
		n := api.Node{Name: name, State: api.StateUnknown}
		if a, ok := agents[name]; ok {
			n.State = nodePhase(a.Phase)
			n.LastHeartbeatAt = a.LastHeartbeatAt.UTC()
		}
		if inc, ok := nodeIncident[name]; ok {
			n.Cause = inc.Class
			n.IncidentID = inc.ID
		}
		recv, heard := hb[name]
		if heard {
			n.LastHeartbeatAt = recv.UTC()
		}
		if heard && in.Now.Sub(recv) <= valueFreshness {
			n.CPUPct, n.MemPct, n.DiskPct = nodeRatios(in.Store, name)
			n.NetRxBytesPerS = counterRate(in.Store, nets.rx, name)
			n.NetTxBytesPerS = counterRate(in.Store, nets.tx, name)
		}
		out = append(out, n)
	}
	return out
}

func nodeKey(agent, name string) store.SeriesKey {
	return store.SeriesKey{AgentID: agent, Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: name}
}

func nodeLatest(st *store.Store, agent, name string) (float64, bool) {
	s, ok := st.LatestSample(nodeKey(agent, name))
	if !ok {
		return 0, false
	}
	return s.Value, true
}

func ptr(v float64) *float64 { return &v }

// nodeRatios returns the node strip's three percentages, nil for a value that
// has no sample or cannot be computed (a missing total is "unknown", not 0).
func nodeRatios(st *store.Store, agent string) (cpu, mem, disk *float64) {
	if v, ok := nodeLatest(st, agent, wire.MetricCPUUsageRatio); ok {
		cpu = ptr(math.Max(0, v*100))
	}
	total, okT := nodeLatest(st, agent, wire.MetricMemTotalBytes)
	avail, okA := nodeLatest(st, agent, wire.MetricMemAvailableBytes)
	if okT && okA && total > 0 {
		mem = ptr(clampPct((total - avail) / total * 100))
	}
	used, okU := nodeLatest(st, agent, wire.MetricFSUsedBytes)
	capacity, okC := nodeLatest(st, agent, wire.MetricFSCapacityBytes)
	if okU && okC && capacity > 0 {
		disk = ptr(clampPct(used / capacity * 100))
	}
	return cpu, mem, disk
}

func clampPct(v float64) float64 { return math.Min(100, math.Max(0, v)) }

// counterRate turns the last two samples of a cumulative counter into a rate
// per second. Both timestamps are the Agent's, from one series, so no clock is
// compared with another. A counter that went down was reset (the node's
// interface was recreated, or the Agent read another one), and that interval
// is left empty rather than shown as a huge negative or a made-up zero
// (TASK-012 Scope 5).
func counterRate(st *store.Store, keys map[string]store.SeriesKey, agent string) *float64 {
	key, ok := keys[agent]
	if !ok {
		return nil
	}
	return rateOf(st.Range(key, time.Time{}, time.Time{}))
}

func rateOf(samples []store.Sample) *float64 {
	if len(samples) < 2 {
		return nil
	}
	a, b := samples[len(samples)-2], samples[len(samples)-1]
	if b.Value < a.Value {
		return nil
	}
	dt := b.ObservedAt.Sub(a.ObservedAt).Seconds()
	if dt <= 0 {
		return nil
	}
	return ptr((b.Value - a.Value) / dt)
}

// serviceState maps the engine's availability state to the API's.
func serviceState(s engine.ServiceState) string {
	switch s {
	case engine.ServiceUP:
		return api.StateUp
	case engine.ServiceSuspected:
		return api.StateSuspected
	case engine.ServiceDOWN:
		return api.StateDown
	}
	return api.StateUnknown
}

// incidentService returns the service an open incident is about, or "" for a
// node incident or an incident that cannot be placed. Resource incidents are
// about a container ("namespace/pod/container"), which belongs to the service
// its Pod backs.
func incidentService(inc Incident, podService map[string]string) string {
	switch inc.Kind {
	case engine.KindAvailability, engine.KindLatency, engine.KindDependency:
		return inc.Target
	case engine.KindResourceCPU, engine.KindResourceMem:
		parts := strings.Split(inc.Target, "/")
		if len(parts) == 3 {
			return podService[parts[0]+"/"+parts[1]]
		}
	}
	return ""
}

func buildServices(in viewInputs, hb map[string]time.Time) ([]api.Service, map[string]sinceEntry) {
	podService := map[string]string{}
	for _, p := range in.K8s.Pods {
		if p.Service != "" {
			podService[p.Namespace+"/"+p.Name] = p.Service
		}
	}

	engineState := map[string]engine.ServiceState{}
	names := map[string]bool{}
	for _, s := range in.State.Services() {
		engineState[s.Service] = s.State
		names[s.Service] = true
	}
	targetIDs := map[string]string{} // service -> target id
	for _, t := range in.Targets {
		names[t.Service] = true
		targetIDs[t.Service] = t.ID
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	byService := map[string][]Incident{}
	for _, inc := range in.Open {
		if svc := incidentService(inc, podService); svc != "" {
			byService[svc] = append(byService[svc], inc)
		}
	}

	// Container resource ratios per service: the highest of its containers.
	type ratios struct {
		cpu, mem          *float64
		noLimitCPU, noMem bool
	}
	res := map[string]*ratios{}
	for _, r := range in.State.Resources() {
		if r.Kind != "container" {
			continue
		}
		parts := strings.Split(r.Target, "/")
		if len(parts) != 3 {
			continue
		}
		svc := podService[parts[0]+"/"+parts[1]]
		if svc == "" {
			continue
		}
		rt := res[svc]
		if rt == nil {
			rt = &ratios{}
			res[svc] = rt
		}
		pct := func(cur **float64) {
			if !r.HasRatio {
				return
			}
			p := r.Ratio * 100
			if *cur == nil || p > **cur {
				*cur = ptr(p)
			}
		}
		switch r.Metric {
		case "cpu":
			pct(&rt.cpu)
			rt.noLimitCPU = rt.noLimitCPU || r.NoLimit
		case "mem":
			pct(&rt.mem)
			rt.noMem = rt.noMem || r.NoLimit
		}
	}

	probes := newProbeIndex(in.Store, hb, in.Now)

	since := make(map[string]sinceEntry, len(sorted))
	out := make([]api.Service, 0, len(sorted))
	for _, name := range sorted {
		svc := api.Service{Name: name, State: api.StateUnknown}
		if st, ok := engineState[name]; ok {
			svc.State = serviceState(st)
		}

		incs := byService[name]
		sort.SliceStable(incs, func(i, j int) bool { return incs[i].ID < incs[j].ID })
		var worst *Incident
		for i := range incs {
			svc.IncidentIDs = append(svc.IncidentIDs, incs[i].ID)
			if worst == nil || severityOrder(incs[i].Severity) > severityOrder(worst.Severity) {
				worst = &incs[i]
			}
		}
		if worst != nil {
			svc.Cause = worst.Class
		}
		// "warn" is not an engine state: an up service with an open incident
		// of any kind is reported as warn (api types, "warn").
		if svc.State == api.StateUp && len(incs) > 0 {
			svc.State = api.StateWarn
		}

		if id, ok := targetIDs[name]; ok {
			svc.ResponseMS, svc.ErrorRatePct = probes.summary(id)
		}
		if rt := res[name]; rt != nil {
			svc.CPUPct, svc.MemPct = rt.cpu, rt.mem
			svc.NoLimit = (rt.cpu == nil && rt.noLimitCPU) || (rt.mem == nil && rt.noMem)
		}

		prev, known := in.PrevSince[name]
		switch {
		case known && prev.State == svc.State:
			since[name] = prev
		default:
			since[name] = sinceEntry{State: svc.State, At: in.Now}
		}
		svc.Since = since[name].At.UTC()
		out = append(out, svc)
	}
	return out, since
}

func severityOrder(s string) int {
	switch s {
	case api.SeverityWarn:
		return 1
	case api.SeveritySuspected:
		return 2
	case api.SeverityDown, api.SeverityUnreachable:
		return 3
	}
	return 0
}

// probeIndex answers "what do this service's Agents' recent results say",
// reading the store once per Step. Only results that describe the present
// count (a late burst is history, ADR-006 D1), and only Agents heard from
// recently, so a silent node's last results do not read as live.
type probeIndex struct {
	st    *store.Store
	keys  map[string][]store.ProbeKey // target id -> keys (all agents, all kinds)
	fresh func(agent string) bool
}

func newProbeIndex(st *store.Store, hb map[string]time.Time, now time.Time) *probeIndex {
	idx := &probeIndex{st: st, keys: map[string][]store.ProbeKey{}}
	for _, k := range st.ProbeKeys() {
		idx.keys[k.TargetID] = append(idx.keys[k.TargetID], k)
	}
	idx.fresh = func(agent string) bool {
		t, ok := hb[agent]
		return ok && now.Sub(t) <= valueFreshness
	}
	return idx
}

// kindFor picks the probe kind a target's card is drawn from: the health
// result when the target has one, the connect result when it is probed by
// connecting only. The business call is a separate measurement.
func (p *probeIndex) kindFor(target string) string {
	kind := ""
	for _, k := range p.keys[target] {
		if k.Kind == wire.ProbeKindHealth {
			return wire.ProbeKindHealth
		}
		if k.Kind == wire.ProbeKindConnect {
			kind = wire.ProbeKindConnect
		}
	}
	return kind
}

// summary returns the p95 response time over the judgment window (successful
// results of every fresh Agent) and the error rate over the last minute
// (failed results over all results), both nil when there is nothing to
// summarise.
func (p *probeIndex) summary(target string) (responseMS, errorRatePct *float64) {
	kind := p.kindFor(target)
	if kind == "" {
		return nil, nil
	}
	var times []float64
	failed, total := 0, 0
	for _, k := range p.keys[target] {
		if k.Kind != kind || !p.fresh(k.AgentID) {
			continue
		}
		results := p.currentResults(k)
		if len(results) == 0 {
			continue
		}
		anchor := results[len(results)-1].ObservedAt
		for _, r := range results {
			if !r.ObservedAt.Before(anchor.Add(-errorWindow)) {
				total++
				if r.Outcome != wire.ProbeOutcomeOK {
					failed++
				}
			}
			if r.Outcome == wire.ProbeOutcomeOK && !r.ObservedAt.Before(anchor.Add(-responseWindow)) {
				times = append(times, probeMS(r))
			}
		}
	}
	if len(times) > 0 {
		responseMS = ptr(percentile(times, 0.95))
	}
	if total > 0 {
		errorRatePct = ptr(float64(failed) / float64(total) * 100)
	}
	return responseMS, errorRatePct
}

func (p *probeIndex) currentResults(k store.ProbeKey) []wire.ProbeResult {
	var out []wire.ProbeResult
	for _, r := range p.st.ProbeRange(k, time.Time{}, time.Time{}) {
		if r.Current {
			out = append(out, r.Result)
		}
	}
	return out
}

func probeMS(r wire.ProbeResult) float64 {
	if r.Kind == wire.ProbeKindConnect {
		return r.ConnectMS
	}
	return r.ResponseMS
}

// percentile is the nearest-rank percentile of a non-empty list.
func percentile(vals []float64, q float64) float64 {
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	rank := int(math.Ceil(q*float64(len(s)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(s) {
		rank = len(s) - 1
	}
	return s[rank]
}

// buildObserver reports the observer's own health (ADR-009 D4): the restart
// grace, the storage state, a lagging Kubernetes cache and the notes an
// operator needs to read the rest of the screen correctly.
func buildObserver(in viewInputs) api.Observer {
	storage := in.StorageState
	if storage == "" {
		storage = persist.StateOK
		if in.Storage {
			storage = persist.StateDisabled
		}
	}
	o := api.Observer{
		RestartGrace: in.State.Grace(in.Hub, in.Now),
		StoreLagging: storage != persist.StateOK,
		Storage:      storage,
		K8sLagging:   !in.K8sSnap.Ready || in.K8sSnap.Stale(),
	}
	if o.RestartGrace {
		if rem := graceRemaining(in); rem > 0 {
			o.GraceRemainingS = int(math.Ceil(rem.Seconds()))
		}
	}
	switch storage {
	case persist.StateDisabled:
		o.Notes = append(o.Notes, "DB 저장 없음: 메모리만 사용 중입니다(storage disabled). Hub를 다시 시작하면 Incident와 이력이 사라집니다")
	case persist.StateDegraded:
		note := "DB 저장 지연·실패: 이력 저장이 밀리고 있습니다(storage degraded). 판정과 화면은 메모리 기준으로 계속됩니다"
		if in.StoragePending > 0 {
			note += ". 저장 대기 Incident " + strconv.Itoa(in.StoragePending) + "건: 이 상태에서 Hub가 다시 시작되면 사라질 수 있습니다"
		}
		o.Notes = append(o.Notes, note)
	}
	if in.State.Unverifiable() {
		o.Notes = append(o.Notes, "TokenReview 응답 불가: 새 Heartbeat 판정을 보류하고 있습니다")
	}
	if !in.K8sSnap.Ready {
		o.Notes = append(o.Notes, "Kubernetes 조회 전: Pod·Node 기반 판정과 대상 목록을 아직 쓰지 않습니다")
	}
	for _, a := range in.State.Agents() {
		if a.MetricsFailing {
			o.Notes = append(o.Notes, a.AgentID+": 메트릭 수집 실패 중(Heartbeat는 정상)")
		}
	}
	if in.Feed.DroppedTotal > 0 {
		o.Notes = append(o.Notes, "탐지 엔진 큐가 가득 차 배치 "+strconv.FormatUint(in.Feed.DroppedTotal, 10)+"건이 판정에서 빠졌습니다")
	}
	return o
}

// graceRemaining is how long the restart grace still has to run: until the
// Hub has been up for HubGrace and the first TokenReview success is
// TokenReviewGrace behind (ADR-005 D1). It is zero while the first success has
// not happened, because the end is then unknown.
func graceRemaining(in viewInputs) time.Duration {
	cfg := in.State.Config()
	if in.Hub.StartedAt.IsZero() || in.Hub.TokenReviewOKAt.IsZero() {
		return 0
	}
	end := in.Hub.StartedAt.Add(cfg.HubGrace)
	if t := in.Hub.TokenReviewOKAt.Add(cfg.TokenReviewGrace); t.After(end) {
		end = t
	}
	return end.Sub(in.Now)
}
