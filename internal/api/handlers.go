package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// maxRelativeSince bounds a since written as a duration ("90m"). A year is
// far past anything the Hub keeps, and the bound keeps a typo such as "9999999h"
// from overflowing time arithmetic.
const maxRelativeSince = 366 * 24 * time.Hour

// targetPattern is what a metrics target may look like: node:<name>,
// service:<name>, or a namespace/pod/container path. Anything else is refused
// before it reaches the data function.
var targetPattern = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]{1,200}$`)

func (a *API) now() time.Time { return a.o.Now().UTC() }

// writeError writes the JSON error body used by every refusal.
func writeError(w http.ResponseWriter, status int, msg string) {
	b, err := json.Marshal(ErrorResponse{Error: msg})
	if err != nil {
		b = []byte(`{"error":"internal error"}`)
	}
	writeBody(w, status, b)
}

func writeBody(w http.ResponseWriter, status int, b []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// marshal encodes v and checks it against limit. On failure it has logged and
// the caller writes the error response.
func (a *API) marshal(v any, limit int) ([]byte, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		a.o.Logger.Error("encode response", "err", err)
		return nil, false
	}
	if len(b) > limit {
		a.o.Logger.Error("response over size limit", "bytes", len(b), "limit", limit)
		return nil, false
	}
	return b, true
}

func (a *API) respond(w http.ResponseWriter, v any) {
	b, ok := a.marshal(v, a.o.MaxResponseBytes)
	if !ok {
		writeError(w, http.StatusInternalServerError, "response unavailable")
		return
	}
	writeBody(w, http.StatusOK, b)
}

// parseSince reads a since: an RFC 3339 time, or a duration back from now.
func parseSince(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 || d > maxRelativeSince {
		return time.Time{}, errors.New("since must be an RFC 3339 time or a duration such as 15m")
	}
	return now.Add(-d), nil
}

// cleanNodes returns a copy sorted by name with every ratio finite.
func cleanNodes(in []Node) []Node {
	out := make([]Node, len(in))
	for i, n := range in {
		n.CPUPct, n.MemPct, n.DiskPct = finite(n.CPUPct), finite(n.MemPct), finite(n.DiskPct)
		n.NetRxBytesPerS, n.NetTxBytesPerS = finite(n.NetRxBytesPerS), finite(n.NetTxBytesPerS)
		out[i] = n
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// cleanServices returns a copy sorted by name with every ratio finite.
func cleanServices(in []Service) []Service {
	out := make([]Service, len(in))
	for i, s := range in {
		s.ResponseMS, s.ErrorRatePct = finite(s.ResponseMS), finite(s.ErrorRatePct)
		s.CPUPct, s.MemPct = finite(s.CPUPct), finite(s.MemPct)
		out[i] = s
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func cleanEdges(in []TopologyEdge) []TopologyEdge {
	out := make([]TopologyEdge, len(in))
	for i, e := range in {
		e.RTTMS = finite(e.RTTMS)
		out[i] = e
	}
	return out
}

func (a *API) nodes() []Node {
	if a.o.Nodes == nil {
		return []Node{}
	}
	return cleanNodes(a.o.Nodes())
}

func (a *API) services() []Service {
	if a.o.Services == nil {
		return []Service{}
	}
	return cleanServices(a.o.Services())
}

// incidents returns the open incidents and those closed since the given time,
// ordered for display: open ones first, worst and newest first, then closed
// ones, newest first. It does not truncate; the handler does, so the summary
// can still count every open incident.
func (a *API) incidents(since time.Time) []Incident {
	if a.o.Incidents == nil {
		return []Incident{}
	}
	in := a.o.Incidents(since)
	out := make([]Incident, 0, len(in))
	for _, inc := range in {
		// The function is asked for incidents since the given time, and this
		// check keeps a function that over-returns from widening the window.
		if !inc.Open && !inc.ClosedAt.IsZero() && inc.ClosedAt.Before(since) {
			continue
		}
		out = append(out, inc)
	}
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.Open != y.Open {
			return x.Open
		}
		if x.Open {
			if rx, ry := severityRank(x.Severity), severityRank(y.Severity); rx != ry {
				return rx > ry
			}
			if !x.OpenedAt.Equal(y.OpenedAt) {
				return x.OpenedAt.After(y.OpenedAt)
			}
			return x.ID < y.ID
		}
		if !x.ClosedAt.Equal(y.ClosedAt) {
			return x.ClosedAt.After(y.ClosedAt)
		}
		return x.ID < y.ID
	})
	return out
}

func (a *API) handleSummary(w http.ResponseWriter, r *http.Request) {
	now := a.now()
	resp := SummaryResponse{GeneratedAt: now, Cluster: a.o.Cluster}

	nodes := a.nodes()
	resp.Nodes.Total = len(nodes)
	for _, n := range nodes {
		switch n.State {
		case StateHealthy:
			resp.Nodes.Healthy++
		case StateSuspected:
			resp.Nodes.Suspected++
		case StateUnreachable:
			resp.Nodes.Unreachable++
		default:
			resp.Nodes.Unknown++
		}
	}

	services := a.services()
	resp.Services.Total = len(services)
	for _, s := range services {
		switch s.State {
		case StateUp:
			resp.Services.Up++
		case StateWarn:
			resp.Services.Warn++
		case StateSuspected:
			resp.Services.Suspected++
		case StateDown:
			resp.Services.Down++
		default:
			resp.Services.Unknown++
		}
	}

	for _, inc := range a.incidents(now.Add(-DefaultIncidentWindow)) {
		if inc.Open {
			resp.OpenIncidents++
		}
	}
	if a.o.Observer != nil {
		resp.Observer = a.o.Observer()
	}
	a.respond(w, resp)
}

func (a *API) handleNodes(w http.ResponseWriter, r *http.Request) {
	a.respond(w, NodesResponse{GeneratedAt: a.now(), Nodes: a.nodes()})
}

func (a *API) handleServices(w http.ResponseWriter, r *http.Request) {
	a.respond(w, ServicesResponse{GeneratedAt: a.now(), Services: a.services()})
}

func (a *API) handleIncidents(w http.ResponseWriter, r *http.Request) {
	now := a.now()
	since := now.Add(-DefaultIncidentWindow)
	if s := r.URL.Query().Get("since"); s != "" {
		t, err := parseSince(s, now)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		since = t
	}
	list := a.incidents(since)
	resp := IncidentsResponse{GeneratedAt: now, Since: since}
	if len(list) > a.o.MaxIncidents {
		list = list[:a.o.MaxIncidents]
		resp.Truncated = true
	}
	resp.Incidents = list
	a.respond(w, resp)
}

// boundMetrics enforces the response limits on one target's series: points
// older than since and non-finite values are dropped, points are put in time
// order, and the series count and the points per series are capped, keeping
// the newest points. The bool reports whether a cap cut anything.
func (a *API) boundMetrics(m Metrics, since time.Time) (Metrics, bool) {
	truncated := false
	in := m.Series
	if len(in) > a.o.MaxMetricSeries {
		in = in[:a.o.MaxMetricSeries]
		truncated = true
	}
	out := make([]Series, 0, len(in))
	for _, s := range in {
		pts := make([]Point, 0, len(s.Points))
		for _, p := range s.Points {
			if p.T.Before(since) || math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				continue
			}
			pts = append(pts, p)
		}
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].T.Before(pts[j].T) })
		if len(pts) > a.o.MaxMetricPoints {
			pts = pts[len(pts)-a.o.MaxMetricPoints:]
			truncated = true
		}
		var ths []Threshold
		for _, t := range s.Thresholds {
			if !math.IsNaN(t.Value) && !math.IsInf(t.Value, 0) {
				ths = append(ths, t)
			}
		}
		s.Points, s.Thresholds = pts, ths
		out = append(out, s)
	}
	m.Series = out
	return m, truncated
}

func (a *API) handleMetrics(w http.ResponseWriter, r *http.Request) {
	now := a.now()
	q := r.URL.Query()
	target := q.Get("target")
	if !targetPattern.MatchString(target) || strings.Contains(target, "..") {
		writeError(w, http.StatusBadRequest, "target is required, for example node:master-1 or service:frontend")
		return
	}
	// The Hub keeps the metrics window in memory only, so a longer since is
	// raised to it rather than refused: the dashboard does not need to know.
	earliest := now.Add(-a.o.MetricsWindow)
	since := earliest
	if s := q.Get("since"); s != "" {
		t, err := parseSince(s, now)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		since = t
	}
	if since.Before(earliest) {
		since = earliest
	}
	if a.o.Metrics == nil {
		writeError(w, http.StatusNotFound, "unknown target")
		return
	}
	m, ok := a.o.Metrics(target, since)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown target")
		return
	}
	if m.Target == "" {
		m.Target = target
	}
	m, truncated := a.boundMetrics(m, since)
	a.respond(w, MetricsResponse{GeneratedAt: now, Since: since, Metrics: m, Truncated: truncated})
}

func (a *API) handleTopology(w http.ResponseWriter, r *http.Request) {
	t := Topology{}
	if a.o.Topology != nil {
		t = a.o.Topology()
	}
	if t.Nodes == nil {
		t.Nodes = []TopologyNode{}
	}
	t.Edges = cleanEdges(t.Edges)
	a.respond(w, TopologyResponse{GeneratedAt: a.now(), Topology: t})
}

// handleExport serves the evidence bundle (ADR-007 D4). Unlike the other
// endpoints it requires an explicit absolute range, and it refuses a range
// longer than MaxExportRange, because the bundle is the one response whose
// size grows with the question asked.
func (a *API) handleExport(w http.ResponseWriter, r *http.Request) {
	if a.o.Export == nil {
		writeError(w, http.StatusNotImplemented, "export is not available")
		return
	}
	q := r.URL.Query()
	if q.Get("since") == "" || q.Get("until") == "" {
		writeError(w, http.StatusBadRequest, "since and until are required, as RFC 3339 times")
		return
	}
	since, err := time.Parse(time.RFC3339Nano, q.Get("since"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "since must be an RFC 3339 time")
		return
	}
	until, err := time.Parse(time.RFC3339Nano, q.Get("until"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "until must be an RFC 3339 time")
		return
	}
	since, until = since.UTC(), until.UTC()
	if !until.After(since) {
		writeError(w, http.StatusBadRequest, "until must be after since")
		return
	}
	if until.Sub(since) > a.o.MaxExportRange {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("the range is longer than the limit of %s", a.o.MaxExportRange))
		return
	}

	exp, err := a.o.Export(r.Context(), since, until)
	if err != nil {
		// A client that went away is not a failure of the export.
		if r.Context().Err() != nil {
			return
		}
		a.o.Logger.Error("export failed", "err", err)
		writeError(w, http.StatusInternalServerError, "export failed")
		return
	}
	exp.Nodes = cleanNodes(exp.Nodes)
	exp.Services = cleanServices(exp.Services)
	exp.Edges = cleanEdges(exp.Edges)
	if exp.Incidents == nil {
		exp.Incidents = []Incident{}
	}
	if exp.Events == nil {
		exp.Events = []Event{}
	}
	metrics := make([]Metrics, 0, len(exp.Metrics))
	for _, m := range exp.Metrics {
		bm, _ := a.boundMetrics(m, time.Time{})
		metrics = append(metrics, bm)
	}
	exp.Metrics = metrics

	resp := ExportResponse{GeneratedAt: a.now(), Since: since, Until: until, Export: exp}
	b, ok := a.marshal(resp, a.o.MaxExportBytes)
	if !ok {
		writeError(w, http.StatusRequestEntityTooLarge, "the bundle is too large, narrow the since/until range")
		return
	}
	const stamp = "20060102T150405Z"
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="observer-export-%s-%s.json"`, since.Format(stamp), until.Format(stamp)))
	writeBody(w, http.StatusOK, b)
}
