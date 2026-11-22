package hub

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Target prefixes of GET /api/v1/metrics (api.Metrics.Target).
const (
	targetNodePrefix    = "node:"
	targetServicePrefix = "service:"
)

// metricsFor builds the recent series of one target from the memory store. The
// second result is false for a target the Hub does not know, which the api
// answers with 404. Points carry the Agent's observed_at, which is what the
// chart's x axis shows (ADR-009 D7).
func metricsFor(st *store.Store, v *view, target string, since time.Time) (api.Metrics, bool) {
	if v == nil {
		return api.Metrics{}, false
	}
	switch {
	case strings.HasPrefix(target, targetNodePrefix):
		name := strings.TrimPrefix(target, targetNodePrefix)
		for _, n := range v.Nodes {
			if n.Name == name {
				return api.Metrics{Target: target, Series: nodeSeriesFor(st, v.State.Config(), name, since)}, true
			}
		}
	case strings.HasPrefix(target, targetServicePrefix):
		name := strings.TrimPrefix(target, targetServicePrefix)
		for _, s := range v.Services {
			if s.Name == name {
				return api.Metrics{Target: target, Series: serviceSeriesFor(st, v, name, since)}, true
			}
		}
	}
	return api.Metrics{}, false
}

func nodeSeriesFor(st *store.Store, cfg engine.Config, agent string, since time.Time) []api.Series {
	rng := func(name string) []store.Sample { return st.Range(nodeKey(agent, name), since, time.Time{}) }

	cpu := api.Series{Name: "cpu", Unit: "%", Points: []api.Point{},
		Thresholds: []api.Threshold{{Label: pctLabel("WARN", cfg.NodeCPUOpen*100), Value: cfg.NodeCPUOpen * 100, Level: "warn"}}}
	for _, s := range rng(wire.MetricCPUUsageRatio) {
		cpu.Points = append(cpu.Points, api.Point{T: s.ObservedAt, V: clampPct(s.Value * 100)})
	}

	// Memory is shown as the used share. The node's total does not change, so
	// the newest total turns every available-bytes sample into a percentage.
	mem := api.Series{Name: "memory", Unit: "%", Points: []api.Point{},
		Thresholds: []api.Threshold{{Label: pctLabel("WARN", (1-cfg.NodeMemAvailOpen)*100), Value: (1 - cfg.NodeMemAvailOpen) * 100, Level: "warn"}}}
	if total, ok := nodeLatest(st, agent, wire.MetricMemTotalBytes); ok && total > 0 {
		for _, s := range rng(wire.MetricMemAvailableBytes) {
			mem.Points = append(mem.Points, api.Point{T: s.ObservedAt, V: clampPct((total - s.Value) / total * 100)})
		}
	}

	disk := api.Series{Name: "disk", Unit: "%", Points: []api.Point{}}
	if capacity, ok := nodeLatest(st, agent, wire.MetricFSCapacityBytes); ok && capacity > 0 {
		for _, s := range rng(wire.MetricFSUsedBytes) {
			disk.Points = append(disk.Points, api.Point{T: s.ObservedAt, V: clampPct(s.Value / capacity * 100)})
		}
	}
	return []api.Series{cpu, mem, disk}
}

// serviceSeriesFor draws the response time of one service: the results of its
// health (or, for a connect-only target, connect) probe from every Agent,
// merged in time order. Results that arrived in a late burst are history and
// are drawn too: the chart shows what was measured, and the verdict is the
// engine's, not the chart's.
func serviceSeriesFor(st *store.Store, v *view, service string, since time.Time) []api.Series {
	series := api.Series{Name: "response_ms", Unit: "ms", Points: []api.Point{}}
	var targetID string
	for _, t := range v.Targets {
		if t.Service == service {
			targetID = t.ID
			break
		}
	}
	if targetID == "" {
		return []api.Series{series}
	}
	idx := newProbeIndex(st, nil, v.At)
	kind := idx.kindFor(targetID)
	if kind == "" {
		return []api.Series{series}
	}
	for _, k := range idx.keys[targetID] {
		if k.Kind != kind {
			continue
		}
		for _, r := range st.ProbeRange(k, since, time.Time{}) {
			if r.Result.Outcome == wire.ProbeOutcomeOK {
				series.Points = append(series.Points, api.Point{T: r.Result.ObservedAt, V: probeMS(r.Result)})
			}
		}
	}
	sort.SliceStable(series.Points, func(i, j int) bool { return series.Points[i].T.Before(series.Points[j].T) })

	cfg := v.State.Config()
	base := cfg.BaselineHealth
	if kind == wire.ProbeKindConnect {
		base = cfg.BaselineConnect
	}
	warn := float64(base.Milliseconds()) * cfg.LatencyMultiple
	if min := float64((base + cfg.LatencyMinIncrease).Milliseconds()); min > warn {
		warn = min
	}
	series.Thresholds = []api.Threshold{{Label: msLabel("WARN", warn), Value: warn, Level: "warn"}}
	return []api.Series{series}
}

func pctLabel(prefix string, v float64) string {
	return prefix + " " + trimFloat(v) + "%"
}

func msLabel(prefix string, v float64) string {
	return prefix + " " + trimFloat(v) + "ms"
}

// trimFloat prints a threshold with at most one decimal and no trailing zero,
// so 90 reads "90" and 87.5 reads "87.5".
func trimFloat(v float64) string {
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}
