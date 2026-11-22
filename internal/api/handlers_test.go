package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// decodeStrict decodes a response body into v and fails on any member v does
// not have, so a field added to the output without a type is caught.
func decodeStrict(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v\nbody: %s", rec.Body.String(), err, rec.Body.String())
	}
}

func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, raw)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func wantKeys(t *testing.T, what string, raw []byte, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := keysOf(t, raw); !reflect.DeepEqual(got, want) {
		t.Errorf("%s keys = %v, want %v", what, got, want)
	}
}

func TestResponseHeaders(t *testing.T) {
	h := newHarness(t, nil)
	for _, p := range []string{"/api/v1/summary", "/api/v1/nodes", "/"} {
		rec := h.get(p)
		hdr := rec.Header()
		if hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("X-Frame-Options") != "DENY" || hdr.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: missing a security header: %v", p, hdr)
		}
		csp := hdr.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", p, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "http") {
			t.Errorf("%s: CSP %q allows more than this origin", p, csp)
		}
	}
	rec := h.get("/api/v1/summary")
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("API Cache-Control %q, want no-store", cc)
	}
}

func TestSummary(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.get("/api/v1/summary")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	wantKeys(t, "summary", rec.Body.Bytes(), "generated_at", "cluster", "nodes", "services", "open_incidents", "observer")

	var got SummaryResponse
	decodeStrict(t, rec, &got)
	if !got.GeneratedAt.Equal(t0) {
		t.Errorf("generated_at = %v, want the clock's %v", got.GeneratedAt, t0)
	}
	if got.Cluster != "test-cluster" {
		t.Errorf("cluster = %q", got.Cluster)
	}
	if want := (NodeCounts{Total: 2, Healthy: 1, Unreachable: 1}); got.Nodes != want {
		t.Errorf("nodes = %+v, want %+v", got.Nodes, want)
	}
	if want := (ServiceCounts{Total: 3, Up: 1, Warn: 1, Down: 1}); got.Services != want {
		t.Errorf("services = %+v, want %+v", got.Services, want)
	}
	if got.OpenIncidents != 3 {
		t.Errorf("open_incidents = %d, want 3 (the closed one is not counted)", got.OpenIncidents)
	}
	if !got.Observer.RestartGrace || got.Observer.GraceRemainingS != 30 || len(got.Observer.ClockWarnings) != 1 {
		t.Errorf("observer = %+v", got.Observer)
	}
	// Every observer flag is always present, even when false: a client never
	// has to tell "false" from "absent".
	var raw struct {
		Observer json.RawMessage `json:"observer"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"restart_grace", "store_lagging", "k8s_lagging"} {
		if !strings.Contains(string(raw.Observer), `"`+k+`"`) {
			t.Errorf("observer lacks %q: %s", k, raw.Observer)
		}
	}
}

func TestSummaryCountsUnknownStates(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Nodes = func() []Node { return []Node{{Name: "a", State: "weird"}, {Name: "b", State: StateSuspected}} }
		o.Services = func() []Service {
			return []Service{{Name: "a", State: StateUnknown}, {Name: "b", State: "weird"}, {Name: "c", State: StateSuspected}}
		}
	})
	var got SummaryResponse
	decodeStrict(t, h.get("/api/v1/summary"), &got)
	if got.Nodes.Unknown != 1 || got.Nodes.Suspected != 1 || got.Services.Unknown != 2 || got.Services.Suspected != 1 {
		t.Errorf("counts = %+v / %+v", got.Nodes, got.Services)
	}
}

// TestEmptyDataFunctions: every data function may be absent. The endpoints
// then answer with empty, well-formed JSON arrays, never null.
func TestEmptyDataFunctions(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Observer, o.Nodes, o.Services, o.Incidents, o.Metrics, o.Topology, o.Export = nil, nil, nil, nil, nil, nil, nil
	})
	for path, want := range map[string]string{
		"/api/v1/nodes":     `"nodes":[]`,
		"/api/v1/services":  `"services":[]`,
		"/api/v1/incidents": `"incidents":[]`,
		"/api/v1/topology":  `"nodes":[],"edges":[]`,
	} {
		rec := h.get(path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: status %d, body %s, want it to contain %s", path, rec.Code, rec.Body.String(), want)
		}
	}
	var sum SummaryResponse
	decodeStrict(t, h.get("/api/v1/summary"), &sum)
	if sum.Nodes.Total != 0 || sum.OpenIncidents != 0 {
		t.Errorf("empty summary = %+v", sum)
	}
	if got := h.get("/api/v1/metrics?target=node:x").Code; got != http.StatusNotFound {
		t.Errorf("metrics without a data function: %d, want 404", got)
	}
	if got := h.get("/api/v1/export?since=2026-11-22T00:00:00Z&until=2026-11-22T01:00:00Z").Code; got != http.StatusNotImplemented {
		t.Errorf("export without a data function: %d, want 501", got)
	}
}

func TestNodesAndServices(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Nodes = func() []Node {
			return []Node{
				{Name: "b", State: StateHealthy, CPUPct: fp(math.NaN()), MemPct: fp(math.Inf(1)), DiskPct: fp(40),
					NetRxBytesPerS: fp(math.NaN()), NetTxBytesPerS: fp(1234)},
				{Name: "a", State: StateHealthy},
			}
		}
	})
	rec := h.get("/api/v1/nodes")
	if rec.Code != http.StatusOK {
		t.Fatalf("a NaN ratio turned the response into %d: %s", rec.Code, rec.Body.String())
	}
	var n NodesResponse
	decodeStrict(t, rec, &n)
	if n.Nodes[0].Name != "a" || n.Nodes[1].Name != "b" {
		t.Errorf("nodes are not sorted by name: %+v", n.Nodes)
	}
	if n.Nodes[1].CPUPct != nil || n.Nodes[1].MemPct != nil || n.Nodes[1].DiskPct == nil {
		t.Errorf("non-finite ratios must become null and finite ones stay: %+v", n.Nodes[1])
	}
	// TASK-012 Scope 5: the network rates follow the same rule as the ratios.
	if n.Nodes[1].NetRxBytesPerS != nil || n.Nodes[1].NetTxBytesPerS == nil || *n.Nodes[1].NetTxBytesPerS != 1234 {
		t.Errorf("a non-finite rate must become null and a finite one stay: %+v", n.Nodes[1])
	}
	// The nullable members are present as null, not left out: "no data" is a
	// value the dashboard shows as a dash.
	var raw struct {
		Nodes []json.RawMessage `json:"nodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	wantKeys(t, "node", raw.Nodes[0], "name", "state", "cpu_pct", "mem_pct", "disk_pct",
		"net_rx_bytes_per_s", "net_tx_bytes_per_s")

	rec = newHarness(t, nil).get("/api/v1/services")
	var s ServicesResponse
	decodeStrict(t, rec, &s)
	names := []string{}
	for _, sv := range s.Services {
		names = append(names, sv.Name)
	}
	if !reflect.DeepEqual(names, []string{"adservice", "cartservice", "frontend"}) {
		t.Errorf("services not sorted by name: %v", names)
	}
	var rawS struct {
		Services []json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawS); err != nil {
		t.Fatal(err)
	}
	// The service with nothing but a name and a state still carries every
	// nullable member.
	wantKeys(t, "service (cartservice)", rawS.Services[1],
		"name", "state", "cause", "response_ms", "error_rate_1m_pct", "cpu_pct", "mem_pct", "incident_ids")
	if !s.Services[0].NoLimit {
		t.Errorf("no_limit lost: %+v", s.Services[0])
	}
}

func TestIncidents(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.get("/api/v1/incidents")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	wantKeys(t, "incidents", rec.Body.Bytes(), "generated_at", "since", "incidents")
	var got IncidentsResponse
	decodeStrict(t, rec, &got)
	if !got.Since.Equal(t0.Add(-DefaultIncidentWindow)) {
		t.Errorf("default since = %v, want %v", got.Since, t0.Add(-DefaultIncidentWindow))
	}
	ids := []string{}
	for _, i := range got.Incidents {
		ids = append(ids, i.ID)
	}
	// Open first, worst first (unreachable = down > warn), then the closed one.
	// inc-1 (unreachable) and inc-2 (down) tie on rank and the newer opens first:
	// inc-2 opened 2m ago, inc-1 3m ago.
	if want := []string{"inc-2", "inc-1", "inc-3", "inc-0"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("order = %v, want %v", ids, want)
	}

	var raw struct {
		Incidents []json.RawMessage `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	wantKeys(t, "open incident", raw.Incidents[0],
		"id", "kind", "target", "open", "severity", "opened_at", "node_incident_id", "evidence")
	wantKeys(t, "evidence", mustField(t, raw.Incidents[0], "evidence"), "rule", "threshold", "actual")
	// A time that does not apply is absent, not "0001-01-01T00:00:00Z".
	if strings.Contains(rec.Body.String(), "0001-01-01") {
		t.Errorf("a zero time leaked into the response: %s", rec.Body.String())
	}
}

func mustField(t *testing.T, raw []byte, name string) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	v, ok := m[name]
	if !ok {
		t.Fatalf("no member %q in %s", name, raw)
	}
	return v
}

func TestIncidentsSince(t *testing.T) {
	var asked time.Time
	h := newHarness(t, func(o *Options) {
		inner := o.Incidents
		o.Incidents = func(since time.Time) []Incident { asked = since; return inner(since) }
	})
	cases := []struct {
		query   string
		want    time.Time
		wantIDs []string
		status  int
	}{
		{"since=15m", t0.Add(-15 * time.Minute), []string{"inc-2", "inc-1", "inc-3"}, 200}, // inc-0 closed 30m ago: dropped
		{"since=2026-11-22T04:00:00Z", time.Date(2026, 11, 22, 4, 0, 0, 0, time.UTC), []string{"inc-2", "inc-1", "inc-3", "inc-0"}, 200},
		// 13:00 KST is 04:00Z: the offset is honoured, so the incident closed at 04:30Z is still in.
		{"since=2026-11-22T13:00:00%2B09:00", time.Date(2026, 11, 22, 4, 0, 0, 0, time.UTC), []string{"inc-2", "inc-1", "inc-3", "inc-0"}, 200},
		{"since=-5m", time.Time{}, nil, 400},
		{"since=0s", time.Time{}, nil, 400},
		{"since=yesterday", time.Time{}, nil, 400},
		{"since=99999999h", time.Time{}, nil, 400},
	}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			rec := h.get("/api/v1/incidents?" + c.query)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body.String())
			}
			if c.status != 200 {
				var e ErrorResponse
				decodeStrict(t, rec, &e)
				if e.Error == "" {
					t.Error("error response has no message")
				}
				return
			}
			if !asked.Equal(c.want) {
				t.Errorf("the data function was asked since %v, want %v", asked, c.want)
			}
			var got IncidentsResponse
			decodeStrict(t, rec, &got)
			ids := []string{}
			for _, i := range got.Incidents {
				ids = append(ids, i.ID)
			}
			if !reflect.DeepEqual(ids, c.wantIDs) {
				t.Errorf("ids = %v, want %v", ids, c.wantIDs)
			}
		})
	}
}

func TestIncidentsTruncated(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.MaxIncidents = 2
	})
	var got IncidentsResponse
	decodeStrict(t, h.get("/api/v1/incidents"), &got)
	if len(got.Incidents) != 2 || !got.Truncated {
		t.Errorf("%d incidents, truncated=%v; want 2 and true", len(got.Incidents), got.Truncated)
	}
	// The summary still counts every open incident: truncation is the list's.
	var sum SummaryResponse
	decodeStrict(t, h.get("/api/v1/summary"), &sum)
	if sum.OpenIncidents != 3 {
		t.Errorf("open_incidents = %d, want 3", sum.OpenIncidents)
	}
}

func TestMetrics(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.get("/api/v1/metrics?target=node:master-1&since=15m")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	wantKeys(t, "metrics", rec.Body.Bytes(), "generated_at", "since", "target", "series")
	var got MetricsResponse
	decodeStrict(t, rec, &got)
	if got.Target != "node:master-1" || len(got.Series) != 1 || len(got.Series[0].Points) != 4 {
		t.Fatalf("metrics = %+v", got)
	}
	// A point is [unix_ms, value], and a threshold keeps its label and level.
	if !strings.Contains(rec.Body.String(), `"points":[[`+itoa(t0.Add(-20*time.Second).UnixMilli())+`,10],`) {
		t.Errorf("points are not written as [unix_ms, value]: %s", rec.Body.String())
	}
	if th := got.Series[0].Thresholds; len(th) != 1 || th[0].Label != "WARN 85%" || th[0].Level != "warn" {
		t.Errorf("thresholds = %+v", th)
	}
}

func itoa(v int64) string { b, _ := json.Marshal(v); return string(b) }

func TestMetricsTargetValidation(t *testing.T) {
	h := newHarness(t, nil)
	for target, want := range map[string]int{
		"":                        400,
		"has space":               400,
		"quote\"":                 400,
		"semi;colon":              400,
		"../../etc/passwd":        400,
		strings.Repeat("a", 201):  400,
		"node:master-1":           200,
		"service:frontend":        200,
		"service:nope":            404,
		"ns/pod-7d9f/server":      404, // well formed, unknown
		"node:master-1/extra.x_y": 404,
	} {
		path := "/api/v1/metrics"
		if target != "" || want == 400 {
			path += "?target=" + urlEscape(target)
		}
		if got := h.get(path).Code; got != want {
			t.Errorf("target %q: status %d, want %d", target, got, want)
		}
	}
	if got := h.get("/api/v1/metrics").Code; got != 400 {
		t.Errorf("no target at all: %d, want 400", got)
	}
}

func urlEscape(s string) string {
	r := strings.NewReplacer(" ", "%20", `"`, "%22", ";", "%3B", "#", "%23", "&", "%26")
	return r.Replace(s)
}

// TestMetricsWindowAndLimits covers the response bounds: a since older than the
// in-memory window is raised to it, a series is cut to the newest points, and
// what is dropped is reported.
func TestMetricsWindowAndLimits(t *testing.T) {
	var askedSince time.Time
	mk := func(n int) []Point {
		pts := make([]Point, 0, n+3)
		for i := 0; i < n; i++ {
			pts = append(pts, Point{T: t0.Add(-time.Duration(n-i) * time.Second), V: float64(i)})
		}
		return pts
	}
	h := newHarness(t, func(o *Options) {
		o.MaxMetricPoints = 5
		o.MaxMetricSeries = 2
		o.Metrics = func(target string, since time.Time) (Metrics, bool) {
			askedSince = since
			pts := mk(8)
			// Out-of-order, too old and non-finite points are cleaned up by the api.
			pts = append(pts, Point{T: t0.Add(-time.Hour), V: 1}, Point{T: t0, V: math.NaN()}, Point{T: t0, V: math.Inf(-1)})
			return Metrics{Target: target, Series: []Series{
				{Name: "cpu", Unit: "%", Points: pts, Thresholds: []Threshold{{Label: "ok", Value: 1, Level: "warn"}, {Label: "bad", Value: math.NaN(), Level: "warn"}}},
				{Name: "memory", Unit: "%", Points: mk(2)},
				{Name: "disk", Unit: "%", Points: mk(2)},
			}}, true
		}
	})
	rec := h.get("/api/v1/metrics?target=node:a&since=24h")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got MetricsResponse
	decodeStrict(t, rec, &got)
	if want := t0.Add(-DefaultMetricsWindow); !askedSince.Equal(want) || !got.Since.Equal(want) {
		t.Errorf("since was %v (asked) / %v (reported), want %v: the window is the memory limit", askedSince, got.Since, want)
	}
	if len(got.Series) != 2 || !got.Truncated {
		t.Errorf("%d series, truncated=%v; want 2 and true", len(got.Series), got.Truncated)
	}
	cpu := got.Series[0].Points
	if len(cpu) != 5 {
		t.Fatalf("%d cpu points, want 5 (the newest)", len(cpu))
	}
	for i, p := range cpu {
		if p.V != float64(3+i) { // values 3..7 are the newest five of 0..7
			t.Errorf("cpu[%d] = %v, want %v: the oldest points must be the ones dropped", i, p.V, 3+i)
		}
		if i > 0 && p.T.Before(cpu[i-1].T) {
			t.Error("points are not in time order")
		}
	}
	if th := got.Series[0].Thresholds; len(th) != 1 || th[0].Label != "ok" {
		t.Errorf("a non-finite threshold must be dropped: %+v", th)
	}
}

func TestMetricsSinceIsAtLeastTheWindow(t *testing.T) {
	var asked time.Time
	h := newHarness(t, func(o *Options) {
		o.Metrics = func(target string, since time.Time) (Metrics, bool) { asked = since; return Metrics{}, true }
	})
	h.get("/api/v1/metrics?target=node:a&since=5m")
	if want := t0.Add(-5 * time.Minute); !asked.Equal(want) {
		t.Errorf("since=5m asked %v, want %v", asked, want)
	}
	if rec := h.get("/api/v1/metrics?target=node:a&since=bogus"); rec.Code != 400 {
		t.Errorf("bad since: %d, want 400", rec.Code)
	}
	var got MetricsResponse
	decodeStrict(t, h.get("/api/v1/metrics?target=node:a"), &got)
	if got.Target != "node:a" || got.Series == nil || len(got.Series) != 0 {
		t.Errorf("an empty answer must name the target and carry an empty series list: %+v", got)
	}
}

func TestTopology(t *testing.T) {
	h := newHarness(t, nil) // no Topology function: TASK-014 is not here yet
	rec := h.get("/api/v1/topology")
	wantKeys(t, "topology", rec.Body.Bytes(), "generated_at", "nodes", "edges")
	var got TopologyResponse
	decodeStrict(t, rec, &got)
	if got.Nodes == nil || got.Edges == nil || len(got.Nodes) != 0 || len(got.Edges) != 0 {
		t.Errorf("topology before TASK-014 = %+v, want two empty lists", got)
	}

	h = newHarness(t, func(o *Options) {
		o.Topology = func() Topology {
			return Topology{
				Nodes: []TopologyNode{{Name: "frontend", State: StateUp}},
				Edges: []TopologyEdge{{From: "frontend", To: "cart", Source: "observed", RTTMS: fp(math.NaN())}, {From: "a", To: "b", Source: "probe", RTTMS: fp(2)}},
			}
		}
	})
	rec = h.get("/api/v1/topology")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	decodeStrict(t, rec, &got)
	if got.Edges[0].RTTMS != nil || got.Edges[1].RTTMS == nil || got.Edges[1].Source != "probe" {
		t.Errorf("edges = %+v", got.Edges)
	}
}

func TestMethodsAreReadOnly(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for _, p := range []string{"/", "/api/v1/summary", "/api/v1/nodes", "/api/v1/services", "/api/v1/incidents", "/api/v1/metrics?target=node:master-1", "/api/v1/topology", "/api/v1/export?since=a&until=b"} {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			if got := do(handler, m, p, bearer(testToken)).Code; got != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status %d, want 405 (the API has no state-changing endpoint)", m, p, got)
			}
		}
	}
	if got := do(handler, http.MethodHead, "/api/v1/summary", bearer(testToken)).Code; got != http.StatusOK {
		t.Errorf("HEAD: %d", got)
	}
}

func TestExportValidation(t *testing.T) {
	var calls int
	h := newHarness(t, func(o *Options) {
		inner := o.Export
		o.Export = func(ctx context.Context, since, until time.Time) (Export, error) {
			calls++
			return inner(ctx, since, until)
		}
	})
	const base = "/api/v1/export?"
	bad := []string{
		"",
		"since=2026-11-22T00:00:00Z",
		"until=2026-11-22T01:00:00Z",
		"since=2026-11-22T00:00:00Z&until=",
		"since=15m&until=2026-11-22T01:00:00Z", // a duration is not allowed: the range is explicit
		"since=2026-11-22T00:00:00Z&until=yesterday",
		"since=2026-11-22T01:00:00Z&until=2026-11-22T00:00:00Z", // reversed
		"since=2026-11-22T01:00:00Z&until=2026-11-22T01:00:00Z", // empty
		"since=2026-11-21T00:00:00Z&until=2026-11-22T00:00:01Z", // one second over 24h
		"since=2020-01-01T00:00:00Z&until=2026-01-01T00:00:00Z",
	}
	for _, q := range bad {
		rec := h.get(base + q)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", q, rec.Code)
		}
		var e ErrorResponse
		decodeStrict(t, rec, &e)
	}
	if calls != 0 {
		t.Errorf("the data function ran %d times for requests the api should have refused", calls)
	}
	rec := h.get(base + "since=2026-11-21T00:00:00Z&until=2026-11-22T00:00:00Z") // exactly 24h
	if rec.Code != http.StatusOK || calls != 1 {
		t.Fatalf("a range of exactly the limit: status %d, calls %d: %s", rec.Code, calls, rec.Body.String())
	}
}

func TestExport(t *testing.T) {
	var gotSince, gotUntil time.Time
	h := newHarness(t, func(o *Options) {
		o.Export = func(ctx context.Context, since, until time.Time) (Export, error) {
			gotSince, gotUntil = since, until
			return Export{
				HubInstanceID: "hub-1",
				Nodes:         []Node{{Name: "n", State: StateHealthy, CPUPct: fp(math.NaN())}},
				Incidents:     []Incident{{ID: "inc-9", Kind: "node", Target: "n", Severity: SeverityDown, OpenedAt: t0}},
				Metrics:       []Metrics{{Target: "node:n", Series: []Series{{Name: "cpu", Unit: "%", Points: []Point{{T: t0, V: math.NaN()}, {T: t0, V: 3}}}}}},
				Gaps:          []Gap{{Section: "incidents", From: t0.Add(-time.Hour), To: t0.Add(-30 * time.Minute), Reason: "retention"}},
			}, nil
		}
	})
	rec := h.get("/api/v1/export?since=2026-11-22T13:00:00%2B09:00&until=2026-11-22T14:00:00%2B09:00")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	wantKeys(t, "export", rec.Body.Bytes(),
		"generated_at", "since", "until", "hub_instance_id", "nodes", "services", "incidents", "events", "metrics", "edges", "gaps")
	var got ExportResponse
	decodeStrict(t, rec, &got)
	if !gotSince.Equal(time.Date(2026, 11, 22, 4, 0, 0, 0, time.UTC)) || !gotUntil.Equal(time.Date(2026, 11, 22, 5, 0, 0, 0, time.UTC)) || gotSince.Location() != time.UTC {
		t.Errorf("the data function got %v .. %v, want 04:00Z .. 05:00Z in UTC", gotSince, gotUntil)
	}
	if !got.GeneratedAt.Equal(t0) || !got.Since.Equal(gotSince) || !got.Until.Equal(gotUntil) {
		t.Errorf("envelope = %v %v %v", got.GeneratedAt, got.Since, got.Until)
	}
	// Collections that were nil are empty arrays, and bad numbers are cleaned.
	for _, want := range []string{`"services":[]`, `"events":[]`, `"edges":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the bundle lacks %s: %s", want, rec.Body.String())
		}
	}
	if got.Nodes[0].CPUPct != nil || len(got.Metrics[0].Series[0].Points) != 1 {
		t.Errorf("bundle was not cleaned: nodes %+v, points %+v", got.Nodes, got.Metrics)
	}
	cd := rec.Header().Get("Content-Disposition")
	if cd != `attachment; filename="observer-export-20261122T040000Z-20261122T050000Z.json"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
}

func TestExportErrors(t *testing.T) {
	const q = "/api/v1/export?since=2026-11-22T00:00:00Z&until=2026-11-22T01:00:00Z"
	h := newHarness(t, func(o *Options) {
		o.Export = func(ctx context.Context, since, until time.Time) (Export, error) {
			return Export{}, errors.New("dial tcp 10.1.2.3:5432: connection refused (password=hunter2)")
		}
	})
	rec := h.get(q)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "10.1.2.3") {
		t.Errorf("the error detail reached the client: %s", rec.Body.String())
	}
	if !strings.Contains(h.log.String(), "export failed") {
		t.Errorf("the failure was not logged: %s", h.log.String())
	}
	if rec.Header().Get("Content-Disposition") != "" {
		t.Error("an error response carries a download header")
	}

	big := newHarness(t, func(o *Options) {
		o.MaxExportBytes = 1000
		o.Export = func(ctx context.Context, since, until time.Time) (Export, error) {
			ev := make([]Event, 100)
			for i := range ev {
				ev[i] = Event{At: t0, Type: "state_transition", Detail: strings.Repeat("x", 50)}
			}
			return Export{Events: ev}, nil
		}
	})
	rec = big.get(q)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "narrow") {
		t.Errorf("the 413 does not tell the client what to do: %s", rec.Body.String())
	}
	if rec.Header().Get("Content-Disposition") != "" {
		t.Error("a 413 carries a download header")
	}

	// A client that has gone away is not an export failure to log or answer.
	gone := newHarness(t, func(o *Options) {
		o.Export = func(ctx context.Context, since, until time.Time) (Export, error) { return Export{}, ctx.Err() }
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, q, nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec2 := httptest.NewRecorder()
	gone.api.Handler().ServeHTTP(rec2, req)
	if strings.Contains(gone.log.String(), "export failed") {
		t.Errorf("a cancelled request was logged as a failed export: %s", gone.log.String())
	}
}

func TestResponseSizeLimit(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.MaxResponseBytes = 100 })
	rec := h.get("/api/v1/services")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500 for a response over the byte limit", rec.Code)
	}
	if !strings.Contains(h.log.String(), "over size limit") {
		t.Errorf("no log line: %s", h.log.String())
	}
}

func TestOptionsDefaults(t *testing.T) {
	o := Options{}.withDefaults()
	if o.MaxIncidents != DefaultMaxIncidents || o.MaxMetricPoints != DefaultMaxMetricPoints || o.MaxMetricSeries != DefaultMaxMetricSeries ||
		o.MaxResponseBytes != DefaultMaxResponseBytes || o.MaxExportRange != DefaultMaxExportRange || o.MaxExportBytes != DefaultMaxExportBytes ||
		o.MetricsWindow != DefaultMetricsWindow || o.TokenReload != DefaultTokenReload || o.Now == nil || o.Logger == nil {
		t.Errorf("defaults not applied: %+v", o)
	}
	// 15 minutes of 5-second samples must fit under the default point cap.
	if DefaultMaxMetricPoints < int(DefaultMetricsWindow/(5*time.Second)) {
		t.Error("DefaultMaxMetricPoints cannot hold the metrics window at 5 s resolution")
	}
}

func TestPointJSON(t *testing.T) {
	b, err := json.Marshal(Point{T: time.UnixMilli(1700000000123), V: 1.5})
	if err != nil || string(b) != "[1700000000123,1.5]" {
		t.Fatalf("Marshal = %s, %v", b, err)
	}
	var p Point
	if err := json.Unmarshal([]byte("[1700000000123,1.5]"), &p); err != nil || p.T.UnixMilli() != 1700000000123 || p.V != 1.5 || p.T.Location() != time.UTC {
		t.Fatalf("Unmarshal = %+v, %v", p, err)
	}
	if err := json.Unmarshal([]byte(`{"t":1}`), &p); err == nil {
		t.Error("an object is not a point")
	}
	if err := json.Unmarshal([]byte(`[1,2,3]`), &p); err == nil {
		t.Error("three elements are not a point")
	}
}

// TestConcurrentRequests runs the whole handler from many goroutines so the
// race detector sees the token cache and the counters under load.
func TestConcurrentRequests(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	done := make(chan struct{})
	for i := 0; i < 16; i++ {
		go func(i int) {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 50; j++ {
				hdr := bearer(testToken)
				if (i+j)%3 == 0 {
					hdr = bearer("wrong-wrong-wrong-wrong")
				}
				do(handler, http.MethodGet, "/api/v1/summary", hdr)
				h.clock.Advance(time.Second)
			}
		}(i)
	}
	for i := 0; i < 16; i++ {
		<-done
	}
	if h.api.Stats().AuthFailures == 0 {
		t.Error("no failures counted")
	}
}
