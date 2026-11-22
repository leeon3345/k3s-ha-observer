package hub

import (
	"strconv"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// This file turns what the Hub holds (collector batches, the Kubernetes cache,
// the target list) into the detection engine's Input. Every function here is
// pure: the same arguments give the same result, so each is tested row by row
// (TASK-012 Scope 2, Task "함수 계약").

// homePageDependencies are the services the home-page business call passes
// through (ADR-002 D8: frontend to product catalog, currency, cart and ads,
// cart to redis). They are the "관련 서비스" of the ADR-006 D3 dependency
// classification and the D7 absorption rule, and they are attached to the
// business target only. A name that is not an observed service is dropped.
var homePageDependencies = []string{
	"adservice",
	"cartservice",
	"currencyservice",
	"productcatalogservice",
	"redis-cart",
}

// inputSources is everything toEngineInput reads.
type inputSources struct {
	// Batches are the batches delivered since the last Step, in arrival order.
	Batches []collector.BatchEvent
	// AuthFailures and AuthUnverifiable come from authDelta.
	AuthFailures     int
	AuthUnverifiable bool
	// StartedAt is when this Hub process started; TokenReviewOKAt the first
	// TokenReview success, zero until then.
	StartedAt       time.Time
	TokenReviewOKAt time.Time
	K8s             k8s.Snapshot
	Namespace       string
	Targets         []wire.Target
}

func toEngineInput(src inputSources) engine.Input {
	in := engine.Input{
		AuthFailures:     src.AuthFailures,
		AuthUnverifiable: src.AuthUnverifiable,
		Hub:              engine.HubInfo{StartedAt: src.StartedAt, TokenReviewOKAt: src.TokenReviewOKAt},
		K8s:              toEngineK8s(src.K8s, src.Namespace, src.Targets),
		Targets:          toEngineTargets(src.Targets),
	}
	for _, ev := range src.Batches {
		if ev.Batch == nil {
			continue
		}
		in.Batches = append(in.Batches, toEngineBatch(ev))
	}
	return in
}

// toEngineBatch converts one delivered batch. Duplicates, stale batches and
// late bursts are converted too: the engine counts every one of them as a
// heartbeat and decides for itself which may describe the present
// (ADR-005 D1, ADR-006 D1), from the boot, the seq and queue_wait_ms the batch
// carries. The result and the current flag the collector computed are not
// passed on, so the two components cannot disagree about "current" without it
// showing in a test.
func toEngineBatch(ev collector.BatchEvent) engine.Batch {
	b := ev.Batch
	out := engine.Batch{
		AgentID:      b.AgentID,
		BootID:       b.BootID,
		Seq:          b.Seq,
		Attempt:      b.Attempt,
		QueueWaitMS:  b.QueueWaitMS,
		MetricsError: b.MetricsError != nil,
	}
	for _, p := range b.Probes {
		out.Probes = append(out.Probes, toEngineProbe(p))
	}
	for _, m := range b.Metrics {
		out.Samples = append(out.Samples, toEngineSample(b.AgentID, m))
	}
	return out
}

// toEngineProbe reads the duration the probe kind measured: wire reports a
// connect time and a response time in two fields because a result carries
// only one (ADR-002 D1).
func toEngineProbe(p wire.ProbeResult) engine.ProbeResult {
	d := p.ResponseMS
	if p.Kind == wire.ProbeKindConnect {
		d = p.ConnectMS
	}
	return engine.ProbeResult{
		TargetID:   p.TargetID,
		Kind:       p.Kind,
		Outcome:    p.Outcome,
		DurationMS: d,
		HTTPStatus: p.HTTPStatus,
		ObservedAt: p.ObservedAt,
	}
}

// toEngineSample names the node by the batch's agent_id: a sample says what it
// measured, not who sent it (ADR-003 D4).
func toEngineSample(agentID string, m wire.MetricSample) engine.MetricSample {
	return engine.MetricSample{
		Kind:       m.Target.Kind,
		Node:       agentID,
		Namespace:  m.Target.Namespace,
		Pod:        m.Target.Pod,
		Container:  m.Target.Container,
		Interface:  m.Target.Interface,
		Name:       m.Name,
		Value:      m.Value,
		ObservedAt: m.ObservedAt,
	}
}

// toEngineTargets maps the wire target list to the engine's. Incidents are
// keyed on the service name, which the engine takes from Service. Only the
// business target carries Related (homePageDependencies), restricted to the
// services that are observed targets, so a dependency that is not deployed
// cannot make a dependency incident that nothing could ever close.
func toEngineTargets(list []wire.Target) []engine.TargetInfo {
	present := make(map[string]bool, len(list))
	for _, t := range list {
		present[t.Service] = true
	}
	out := make([]engine.TargetInfo, 0, len(list))
	for _, t := range list {
		info := engine.TargetInfo{
			TargetID: t.ID,
			Service:  t.Service,
			Business: t.Business,
		}
		if t.Business {
			for _, dep := range homePageDependencies {
				if dep != t.Service && present[dep] {
					info.Related = append(info.Related, dep)
				}
			}
		}
		out = append(out, info)
	}
	return out
}

// toEngineK8s converts the Kubernetes cache. Only the observed Namespace's
// Pods are passed; each carries the service it backs, found through the Pod
// UIDs of the target list, which is how the engine links a node to the
// services on it (ADR-006 D7). Staleness is the cache's own verdict
// (ADR-004 D4).
func toEngineK8s(snap k8s.Snapshot, namespace string, targets []wire.Target) engine.K8sSnapshot {
	out := engine.K8sSnapshot{
		Ready: snap.Ready,
		Stale: snap.Stale(),
	}
	for _, r := range snap.Resources {
		if r.Age > out.Age {
			out.Age = r.Age
		}
	}

	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		info := engine.NodeInfo{Name: n.Metadata.Name}
		for _, c := range n.Status.Conditions {
			if c.Type != "Ready" {
				continue
			}
			info.Ready = c.Status
			if c.LastTransitionTime != nil {
				info.ChangedAt = c.LastTransitionTime.UTC()
			}
			break
		}
		out.Nodes = append(out.Nodes, info)
	}

	serviceOfPod := make(map[string]string)
	for _, t := range targets {
		for _, p := range t.Pods {
			serviceOfPod[p.UID] = t.Service
		}
	}
	for i := range snap.Pods {
		p := &snap.Pods[i]
		if p.Metadata.Namespace != namespace {
			continue
		}
		ready, _ := p.Ready()
		info := engine.PodInfo{
			Namespace: p.Metadata.Namespace,
			Name:      p.Metadata.Name,
			UID:       p.Metadata.UID,
			Node:      p.Spec.NodeName,
			Service:   serviceOfPod[p.Metadata.UID],
			Ready:     ready,
		}
		for _, cs := range p.Status.ContainerStatuses {
			info.RestartCount += cs.RestartCount
		}
		for _, c := range p.Spec.Containers {
			ci := engine.ContainerInfo{Name: c.Name}
			// A missing or unreadable limit stays zero, which the engine reads
			// as "limit 없음" and not as zero capacity (ADR-006 D5).
			if v, ok := parseQuantity(c.Resources.Limits["cpu"]); ok {
				ci.CPULimitCores = v
			}
			if v, ok := parseQuantity(c.Resources.Limits["memory"]); ok {
				ci.MemLimitBytes = v
			}
			info.Containers = append(info.Containers, ci)
		}
		out.Pods = append(out.Pods, info)
	}
	return out
}

// authDelta turns two readings of the collector's counters into what the
// engine takes as input: how many 401 and 403 answers arrived since the last
// Step, and whether verification was unavailable at least once. Only the
// authentication-unavailable 503 counts for the second; shutdown and table
// saturation are counted elsewhere and never reach the guard (ADR-005 D1).
// A counter that went down (it cannot, within one process) reads as no change.
func authDelta(prev, cur collector.Counters) (failures int, unverifiable bool) {
	fail := func(a, b uint64) int {
		if b < a {
			return 0
		}
		return int(b - a)
	}
	failures = fail(prev.UnauthenticatedTotal, cur.UnauthenticatedTotal) +
		fail(prev.ForbiddenTotal, cur.ForbiddenTotal)
	unverifiable = cur.AuthUnavailableTotal > prev.AuthUnavailableTotal
	return failures, unverifiable
}

// parseQuantity reads a Kubernetes resource quantity such as "300m", "0.5",
// "2", "180Mi" or "1G" into a float: cores for a CPU quantity, bytes for a
// memory one. It reports false for an empty or malformed value, which the
// caller treats as "no limit".
func parseQuantity(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	suffixes := []struct {
		s string
		m float64
	}{
		{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30},
		{"Ti", 1 << 40}, {"Pi", 1 << 50}, {"Ei", 1 << 60},
		{"n", 1e-9}, {"u", 1e-6}, {"m", 1e-3},
		{"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}, {"E", 1e18},
	}
	mult := 1.0
	num := s
	for _, sf := range suffixes {
		if strings.HasSuffix(s, sf.s) {
			mult = sf.m
			num = strings.TrimSuffix(s, sf.s)
			break
		}
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v * mult, true
}
