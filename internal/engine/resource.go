package engine

import (
	"fmt"
	"sort"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Resource overload: ADR-006 D5. Four ratios, three consecutive samples each,
// and psi recorded as evidence only — never as a threshold (사람 결정).

// Resource metrics the engine judges.
const (
	resourceCPU = "cpu"
	resourceMem = "mem"
)

// Resource target kinds.
const (
	resourceContainer = "container"
	resourceNode      = "node"
)

// resourceKey is one judged ratio.
type resourceKey struct {
	Kind   string
	Target string
	Metric string
}

// resourceState is the sample streak of one ratio. The streaks count samples,
// not evaluations: ADR-006 D5 says "연속 3샘플", and a sample is a value whose
// measurement time is new (the kubelet repeats a value across batches,
// ADR-003 D3).
type resourceState struct {
	LastObservedAt time.Time
	HighStreak     int
	LowStreak      int
	Ratio          float64
	HasRatio       bool
	// NoLimit marks a container the ratio rules cannot judge; ADR-006 D5
	// leaves it as "limit 없음" rather than assuming a limit.
	NoLimit         bool
	NoLimitReported bool
}

// ResourceView is one judged ratio, for the dashboard and TASK-012.
type ResourceView struct {
	Kind       string
	Target     string
	Metric     string
	Ratio      float64
	HasRatio   bool
	NoLimit    bool
	HighStreak int
	ObservedAt time.Time
}

// Resources returns the judged ratios, sorted.
func (s State) Resources() []ResourceView {
	keys := make([]resourceKey, 0, len(s.resources))
	for k := range s.resources {
		keys = append(keys, k)
	}
	sortResourceKeys(keys)
	out := make([]ResourceView, 0, len(keys))
	for _, k := range keys {
		rs := s.resources[k]
		out = append(out, ResourceView{
			Kind:       k.Kind,
			Target:     k.Target,
			Metric:     k.Metric,
			Ratio:      rs.Ratio,
			HasRatio:   rs.HasRatio,
			NoLimit:    rs.NoLimit,
			HighStreak: rs.HighStreak,
			ObservedAt: rs.LastObservedAt,
		})
	}
	return out
}

func sortResourceKeys(keys []resourceKey) {
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].Kind != keys[b].Kind {
			return keys[a].Kind < keys[b].Kind
		}
		if keys[a].Target != keys[b].Target {
			return keys[a].Target < keys[b].Target
		}
		return keys[a].Metric < keys[b].Metric
	})
}

// applyMetrics records one batch's samples. It runs in two passes: the latest
// value of every series first, then the ratios. A ratio needs two series
// (available and total memory, usage and limit), and the two can arrive in
// either order inside one batch.
func (ec *evalCtx) applyMetrics(agent string, samples []MetricSample) {
	if len(samples) == 0 {
		return
	}
	type driver struct {
		sample MetricSample
		node   string
	}
	list := append([]MetricSample(nil), samples...)
	sort.Slice(list, func(a, b int) bool {
		if list[a].Kind != list[b].Kind {
			return list[a].Kind < list[b].Kind
		}
		if list[a].Namespace != list[b].Namespace {
			return list[a].Namespace < list[b].Namespace
		}
		if list[a].Pod != list[b].Pod {
			return list[a].Pod < list[b].Pod
		}
		if list[a].Container != list[b].Container {
			return list[a].Container < list[b].Container
		}
		if list[a].Name != list[b].Name {
			return list[a].Name < list[b].Name
		}
		return list[a].ObservedAt.Before(list[b].ObservedAt)
	})

	var drivers []driver
	for _, s := range list {
		if s.ObservedAt.IsZero() || s.Name == "" {
			continue
		}
		node := s.Node
		if node == "" {
			node = agent
		}
		target := ""
		switch s.Kind {
		case wire.MetricTargetNode:
			target = nodeInterfaceSeries(node, s.Interface)
		case wire.MetricTargetPod:
			target = podSeries(s.Namespace, s.Pod)
		case wire.MetricTargetContainer:
			target = containerSeries(s.Namespace, s.Pod, s.Container)
		default:
			continue
		}
		key := seriesKey{Target: target, Name: s.Name}
		if prev, ok := ec.st.latest[key]; ok && !s.ObservedAt.After(prev.ObservedAt) {
			// ADR-006 D5: a value whose measurement time is not new is the
			// same sample again, not a second one.
			continue
		}
		ec.st.latest[key] = sampleValue{Value: s.Value, ObservedAt: s.ObservedAt}
		if isDriver(s.Kind, s.Name) {
			drivers = append(drivers, driver{sample: s, node: node})
		}
	}

	for _, d := range drivers {
		ec.applyRatio(d.sample, d.node)
	}
}

// isDriver reports whether a new sample of this metric advances a ratio
// streak. The other metrics are evidence only (psi, network counters).
func isDriver(kind, name string) bool {
	switch kind {
	case wire.MetricTargetContainer:
		return name == wire.MetricCPUUsageCores || name == wire.MetricMemWorkingSetBytes
	case wire.MetricTargetNode:
		return name == wire.MetricCPUUsageRatio || name == wire.MetricMemAvailableBytes
	}
	return false
}

// applyRatio turns one new sample into a ratio and advances the streaks of
// ADR-006 D5.
func (ec *evalCtx) applyRatio(s MetricSample, node string) {
	cfg := ec.cfg
	var key resourceKey
	var ratio float64
	var ok, noLimit bool

	switch {
	case s.Kind == wire.MetricTargetContainer && s.Name == wire.MetricCPUUsageCores:
		key = resourceKey{Kind: resourceContainer, Target: containerTarget(s), Metric: resourceCPU}
		limit := ec.limits[containerKey{s.Namespace, s.Pod, s.Container}].CPULimitCores
		if limit > 0 {
			ratio, ok = s.Value/limit, true
		} else {
			noLimit = true
		}
	case s.Kind == wire.MetricTargetContainer && s.Name == wire.MetricMemWorkingSetBytes:
		key = resourceKey{Kind: resourceContainer, Target: containerTarget(s), Metric: resourceMem}
		limit := ec.limits[containerKey{s.Namespace, s.Pod, s.Container}].MemLimitBytes
		if limit > 0 {
			ratio, ok = s.Value/limit, true
		} else {
			noLimit = true
		}
	case s.Kind == wire.MetricTargetNode && s.Name == wire.MetricCPUUsageRatio:
		key = resourceKey{Kind: resourceNode, Target: node, Metric: resourceCPU}
		ratio, ok = s.Value, true
	case s.Kind == wire.MetricTargetNode && s.Name == wire.MetricMemAvailableBytes:
		key = resourceKey{Kind: resourceNode, Target: node, Metric: resourceMem}
		total, has := ec.st.latest[seriesKey{Target: nodeSeries(node), Name: wire.MetricMemTotalBytes}]
		if has && total.Value > 0 {
			// The node rule is on available memory, so the ratio stored here
			// is the available fraction, and the comparison below is the other
			// way round from the container rules (ADR-006 D5).
			ratio, ok = s.Value/total.Value, true
		}
	default:
		return
	}

	rs := ec.st.resources[key]
	rs.LastObservedAt = s.ObservedAt
	rs.NoLimit = noLimit
	if !ok {
		rs.HasRatio = false
		rs.HighStreak = 0
		rs.LowStreak = 0
		ec.st.resources[key] = rs
		return
	}
	rs.Ratio = ratio
	rs.HasRatio = true

	open, close := cfg.ContainerCPUOpen, cfg.ContainerCPUClose
	available := false
	switch {
	case key.Kind == resourceContainer && key.Metric == resourceMem:
		open, close = cfg.ContainerMemOpen, cfg.ContainerMemClose
	case key.Kind == resourceNode && key.Metric == resourceCPU:
		open, close = cfg.NodeCPUOpen, cfg.NodeCPUClose
	case key.Kind == resourceNode && key.Metric == resourceMem:
		open, close, available = cfg.NodeMemAvailOpen, cfg.NodeMemAvailClose, true
	}

	high := atLeast(ratio, open)
	low := below(ratio, close)
	if available {
		// Available memory: overloaded when it falls below the open value,
		// recovered when it is back at or above the close value.
		high = below(ratio, open)
		low = atLeast(ratio, close)
	}
	if high {
		rs.HighStreak++
		rs.LowStreak = 0
	} else if low {
		rs.LowStreak++
		rs.HighStreak = 0
	} else {
		// Between the two thresholds: neither opens nor closes.
		rs.HighStreak = 0
		rs.LowStreak = 0
	}
	ec.st.resources[key] = rs
}

// ratioEpsilon absorbs the floating-point error of dividing one measured
// value by another. A container at exactly 80% of its limit is 0.16 cores of
// 0.2, and that division lands a hair under 0.8 in binary floating point:
// without the tolerance the ADR-006 D5 threshold would miss the very value it
// names.
const ratioEpsilon = 1e-9

// atLeast reports ratio >= threshold, counting a ratio at the threshold.
func atLeast(ratio, threshold float64) bool { return ratio >= threshold-ratioEpsilon }

// below reports ratio < threshold, not counting a ratio at the threshold.
func below(ratio, threshold float64) bool { return ratio < threshold-ratioEpsilon }

func containerTarget(s MetricSample) string {
	return s.Namespace + "/" + s.Pod + "/" + s.Container
}

// evaluateResources opens and closes the resource incidents of ADR-006 D5 and
// D6. The streaks were advanced by the samples; this pass only reads them.
func (ec *evalCtx) evaluateResources() {
	keys := make([]resourceKey, 0, len(ec.st.resources))
	for k := range ec.st.resources {
		keys = append(keys, k)
	}
	sortResourceKeys(keys)
	for _, k := range keys {
		ec.evaluateResource(k)
	}
}

func (ec *evalCtx) evaluateResource(k resourceKey) {
	cfg := ec.cfg
	rs := ec.st.resources[k]
	kind := KindResourceCPU
	if k.Metric == resourceMem {
		kind = KindResourceMem
	}
	key := IncidentKey{Target: k.Target, Kind: kind}

	if rs.NoLimit {
		if !rs.NoLimitReported {
			ec.emit(Event{
				Type:   EventObserver,
				Kind:   kind,
				Target: k.Target,
				Reason: ObserverNoLimit,
				Detail: fmt.Sprintf("container has no %s limit: ratio not judged (ADR-006 D5)", k.Metric),
			})
			rs.NoLimitReported = true
			ec.st.resources[k] = rs
		}
		ec.holdOpen(key)
		return
	}
	if !rs.HasRatio {
		ec.holdOpen(key)
		return
	}

	switch {
	case rs.HighStreak >= cfg.ResourceSamples:
		ec.openOrUpdate(key, SeverityWarn, resourceClass(k), time.Time{}, ec.resourceEvidence(k, rs))
	case rs.LowStreak >= cfg.ResourceCloseSamples:
		// The sample streak is the hysteresis here: the close threshold has
		// already held for ResourceCloseSamples samples (ADR-006 D6).
		ec.closing(key, 1, rs.LastObservedAt, ec.resourceEvidence(k, rs))
	default:
		ec.holdOpen(key)
	}
}

// Resource classifications.
const (
	CauseContainerCPU    = "container_cpu"
	CauseContainerMemory = "container_memory"
	CauseNodeCPU         = "node_cpu"
	CauseNodeMemory      = "node_memory_available"
)

func resourceClass(k resourceKey) string {
	switch {
	case k.Kind == resourceContainer && k.Metric == resourceCPU:
		return CauseContainerCPU
	case k.Kind == resourceContainer && k.Metric == resourceMem:
		return CauseContainerMemory
	case k.Kind == resourceNode && k.Metric == resourceCPU:
		return CauseNodeCPU
	default:
		return CauseNodeMemory
	}
}

func (ec *evalCtx) resourceEvidence(k resourceKey, rs resourceState) Evidence {
	cfg := ec.cfg
	var threshold string
	switch {
	case k.Kind == resourceContainer && k.Metric == resourceCPU:
		threshold = fmt.Sprintf("usage/limit >= %.0f%% for %d samples (close below %.0f%%)", cfg.ContainerCPUOpen*100, cfg.ResourceSamples, cfg.ContainerCPUClose*100)
	case k.Kind == resourceContainer && k.Metric == resourceMem:
		threshold = fmt.Sprintf("working set/limit >= %.0f%% for %d samples (close below %.0f%%)", cfg.ContainerMemOpen*100, cfg.ResourceSamples, cfg.ContainerMemClose*100)
	case k.Kind == resourceNode && k.Metric == resourceCPU:
		threshold = fmt.Sprintf("usage >= %.0f%% for %d samples (close below %.0f%%)", cfg.NodeCPUOpen*100, cfg.ResourceSamples, cfg.NodeCPUClose*100)
	default:
		threshold = fmt.Sprintf("available < %.0f%% for %d samples (close at or above %.0f%%)", cfg.NodeMemAvailOpen*100, cfg.ResourceSamples, cfg.NodeMemAvailClose*100)
	}
	ev := Evidence{
		Rule:      "ADR-006 D5 " + resourceClass(k),
		Threshold: threshold,
		Actual:    fmt.Sprintf("%.1f%% over %d consecutive samples", rs.Ratio*100, rs.HighStreak),
		ResultAt:  rs.LastObservedAt,
	}
	var notes []string
	// psi and the limit value are recorded next to the judgment but are never
	// thresholds (ADR-006 D5, 사람 결정).
	switch k.Kind {
	case resourceContainer:
		ns, pod, container := splitContainerTarget(k.Target)
		lim := ec.limits[containerKey{ns, pod, container}]
		notes = append(notes, fmt.Sprintf("limits: cpu %.3f cores, memory %.0f bytes", lim.CPULimitCores, lim.MemLimitBytes))
		if psi, ok := ec.st.latest[seriesKey{Target: podSeries(ns, pod), Name: wire.MetricCPUPSISomeAvg10}]; ok {
			notes = append(notes, fmt.Sprintf("pod cpu psi some.avg10 %.2f", psi.Value))
		}
		ev.K8s = ec.podK8s(ns, pod)
	case resourceNode:
		if psi, ok := ec.st.latest[seriesKey{Target: nodeSeries(k.Target), Name: wire.MetricCPUPSISomeAvg10}]; ok {
			notes = append(notes, fmt.Sprintf("node cpu psi some.avg10 %.2f", psi.Value))
		}
		if n, ok := ec.nodes[k.Target]; ok {
			ev.K8s = append(ev.K8s, fmt.Sprintf("node %s Ready=%s", k.Target, orNone(n.Ready)))
		}
	}
	ev.Note = joinNotes(notes)
	return ev
}

func (ec *evalCtx) podK8s(namespace, pod string) []string {
	for _, p := range ec.in.K8s.Pods {
		if p.Namespace == namespace && p.Name == pod {
			return []string{fmt.Sprintf("pod %s/%s node=%s ready=%t restarts=%d uid=%s",
				p.Namespace, p.Name, p.Node, p.Ready, p.RestartCount, p.UID)}
		}
	}
	return nil
}

func splitContainerTarget(target string) (namespace, pod, container string) {
	first := -1
	last := -1
	for i := range len(target) {
		if target[i] != '/' {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 || last == first {
		return "", "", target
	}
	return target[:first], target[first+1 : last], target[last+1:]
}
