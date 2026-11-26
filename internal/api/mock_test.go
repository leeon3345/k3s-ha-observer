package api

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"
)

// mockScenario is one scenario of static/mock-data.js, in the api's own types.
// Decoding the file into it with unknown members refused is what keeps the
// design mock-up and the real API in step: the screen was designed on this data
// (TASK-010 Scope 1), and if a field is renamed in types.go the mock stops
// decoding.
type mockScenario struct {
	Cluster   string     `json:"cluster"`
	Observer  Observer   `json:"observer"`
	Nodes     []Node     `json:"nodes"`
	Services  []Service  `json:"services"`
	Incidents []Incident `json:"incidents"`
	Topology  Topology   `json:"topology"`
}

type mockFile struct {
	Base     time.Time    `json:"base"`
	Normal   mockScenario `json:"normal"`
	Incident mockScenario `json:"incident"`
}

const mockPrefix = "window.OBSERVER_MOCK_DATA = "

func loadMockFile(t *testing.T) mockFile {
	t.Helper()
	b, err := fs.ReadFile(staticFS, "static/mock-data.js")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), mockPrefix)
	if !ok {
		t.Fatalf("mock-data.js does not contain %q", mockPrefix)
	}
	dec := json.NewDecoder(strings.NewReader(rest))
	dec.DisallowUnknownFields()
	var f mockFile
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("mock-data.js does not match the API types: %v", err)
	}
	return f
}

func TestMockMatchesAPITypes(t *testing.T) {
	f := loadMockFile(t)
	if f.Base.IsZero() {
		t.Fatal("no base time")
	}

	// normal: nothing wrong.
	n := f.Normal
	if len(n.Nodes) != 3 || len(n.Services) != 11 {
		t.Errorf("normal: %d nodes, %d services; the cluster has 3 and the mock shows 11 cards", len(n.Nodes), len(n.Services))
	}
	for _, nd := range n.Nodes {
		if nd.State != StateHealthy {
			t.Errorf("normal: node %s is %s", nd.Name, nd.State)
		}
	}
	for _, s := range n.Services {
		if s.State != StateUp {
			t.Errorf("normal: service %s is %s", s.Name, s.State)
		}
	}
	for _, i := range n.Incidents {
		if i.Open {
			t.Errorf("normal: incident %s is open", i.ID)
		}
	}

	// incident: every state the screen has to draw, and consistent links.
	in := f.Incident
	states := map[string]int{}
	for _, s := range in.Services {
		states[s.State]++
	}
	if states[StateUp] == 0 || states[StateWarn] == 0 || states[StateDown] == 0 {
		t.Errorf("incident: service states %v; the screen needs up, warn and down", states)
	}
	nodeStates := map[string]int{}
	for _, nd := range in.Nodes {
		nodeStates[nd.State]++
	}
	if nodeStates[StateHealthy] == 0 || nodeStates[StateUnreachable] == 0 {
		t.Errorf("incident: node states %v", nodeStates)
	}

	byID := map[string]Incident{}
	for _, i := range in.Incidents {
		if byID[i.ID].ID != "" {
			t.Errorf("duplicate incident id %s", i.ID)
		}
		byID[i.ID] = i
		if i.OpenedAt.IsZero() || i.Severity == "" || i.Evidence.Rule == "" {
			t.Errorf("incident %s is incomplete: %+v", i.ID, i)
		}
		if i.Open == !i.ClosedAt.IsZero() {
			t.Errorf("incident %s: open=%v with closed_at=%v", i.ID, i.Open, i.ClosedAt)
		}
	}
	grouped := false
	for _, i := range in.Incidents {
		if i.NodeIncidentID != "" {
			parent, ok := byID[i.NodeIncidentID]
			if !ok || parent.Kind != "node" {
				t.Errorf("incident %s points at %q, which is not a node incident", i.ID, i.NodeIncidentID)
			}
			grouped = true
			found := false
			for _, a := range parent.AffectedServices {
				found = found || a == i.Target
			}
			if !found {
				t.Errorf("node incident %s does not list %s among its affected services", parent.ID, i.Target)
			}
		}
	}
	if !grouped {
		t.Error("the mock has no service incident grouped under a node incident, so the screen's nesting is not exercised")
	}
	svc := map[string]Service{}
	for _, s := range in.Services {
		svc[s.Name] = s
		for _, id := range s.IncidentIDs {
			i, ok := byID[id]
			if !ok || !i.Open || i.Target != s.Name {
				t.Errorf("service %s lists incident %q, which is not an open incident of that service", s.Name, id)
			}
		}
		if s.State != StateUp && len(s.IncidentIDs) == 0 {
			t.Errorf("service %s is %s with no incident", s.Name, s.State)
		}
	}
	for _, nd := range in.Nodes {
		if nd.IncidentID != "" && byID[nd.IncidentID].Target != nd.Name {
			t.Errorf("node %s points at incident %s", nd.Name, nd.IncidentID)
		}
	}
	// Both an open warn and a closed incident exist, so every row style is drawn.
	var open, closed int
	for _, i := range in.Incidents {
		if i.Open {
			open++
		} else {
			closed++
		}
	}
	if open < 5 || closed < 2 {
		t.Errorf("incident: %d open, %d closed; the one-screen check needs a full list", open, closed)
	}
}

// TestMockServedThroughTheAPI feeds the mock into the real handler and decodes
// every response: whatever the screen draws from mock data can also come out of
// the Go code.
func TestMockServedThroughTheAPI(t *testing.T) {
	f := loadMockFile(t)
	sc := f.Incident
	h := newHarness(t, func(o *Options) {
		o.Observer = func() Observer { return sc.Observer }
		o.Nodes = func() []Node { return sc.Nodes }
		o.Services = func() []Service { return sc.Services }
		o.Incidents = func(time.Time) []Incident { return sc.Incidents }
	})
	var sum SummaryResponse
	decodeStrict(t, h.get("/api/v1/summary"), &sum)
	if sum.Services.Down != 2 || sum.Nodes.Unreachable != 1 || sum.OpenIncidents != 7 {
		t.Errorf("summary of the incident mock = %+v", sum)
	}
	var inc IncidentsResponse
	rec := h.get("/api/v1/incidents?since=" + "2026-01-01T00:00:00Z")
	decodeStrict(t, rec, &inc)
	if len(inc.Incidents) != len(sc.Incidents) {
		t.Errorf("%d incidents out, %d in", len(inc.Incidents), len(sc.Incidents))
	}
	// Open incidents come first and the worst of them leads: the node and the
	// two services it took down all rank as "not usable".
	for i := 0; i < 3; i++ {
		if !inc.Incidents[i].Open || severityRank(inc.Incidents[i].Severity) != 3 {
			t.Errorf("incident #%d is %s (%s); the three worst open incidents should lead", i, inc.Incidents[i].ID, inc.Incidents[i].Severity)
		}
	}
}

// TestMockScriptShape checks the parts of mock.js that Go can see without a
// JavaScript engine: the scenarios it advertises exist in the data.
func TestMockScriptShape(t *testing.T) {
	files := staticFiles(t)
	if !strings.Contains(files["mock.js"], "window.ObserverMock = { create: create }") {
		t.Error("mock.js does not export ObserverMock.create, which app.js calls")
	}
	if !strings.Contains(files["app.js"], "window.ObserverMock.create(") {
		t.Error("app.js does not call ObserverMock.create")
	}
	if !strings.HasPrefix(strings.TrimSpace(files["mock-data.js"]), "//") || !strings.Contains(files["mock-data.js"], mockPrefix) {
		t.Error("mock-data.js lost its header or its data assignment")
	}
	// Every ISO time in the data is UTC with a Z, because mock.js shifts only that form.
	isoish := regexp.MustCompile(`"\d{4}-\d\d-\d\dT[^"]*"`)
	strict := regexp.MustCompile(`^"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"$`)
	for _, s := range isoish.FindAllString(files["mock-data.js"], -1) {
		if !strict.MatchString(s) {
			t.Errorf("mock time %s is not YYYY-MM-DDTHH:MM:SSZ: mock.js would not shift it", s)
		}
	}
	if bytes.Count([]byte(files["mock-data.js"]), []byte(mockPrefix)) != 1 {
		t.Error("mock-data.js must assign the data exactly once")
	}
}

// TestMockBar: mock data is marked on the page itself, and only in mock mode.
// The tab title alone is not enough: screenshots show the page, not the tab.
func TestMockBar(t *testing.T) {
	files := staticFiles(t)
	if !regexp.MustCompile(`<div id="mockbar"[^>]*\bhidden\b`).MatchString(files["index.html"]) {
		t.Error("index.html must have a #mockbar that is hidden until the script shows it")
	}
	app := files["app.js"]
	if !strings.Contains(app, "목업 데이터 — 실제 Hub 데이터가 아닙니다") {
		t.Error("app.js does not put the mock-data wording on the page")
	}
	// The bar is switched on inside the mock branch and nowhere else, so a real
	// dashboard never shows it.
	i := strings.Index(app, "if (mockName) {")
	j := strings.Index(app, "bar.hidden = false")
	k := strings.Index(app, "} else {\n    backend = realBackend;")
	if i < 0 || j < i || k < j {
		t.Errorf("bar.hidden = false must sit inside the mockName branch (positions %d %d %d)", i, j, k)
	}
	if strings.Count(app, "bar.hidden = false") != 1 {
		t.Error("the mock bar is shown from more than one place")
	}
	// It shares no colour with a status.
	css := files["style.css"]
	m := regexp.MustCompile(`--mock:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(css)
	if m == nil {
		t.Fatal("no --mock colour")
	}
	for _, status := range []string{"--status-ok", "--status-caution", "--status-warning", "--status-critical", "--accent", "--accent-text"} {
		sm := regexp.MustCompile(status + `:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(css)
		if sm == nil {
			// A renamed token must not turn this comparison into a no-op.
			t.Errorf("style.css has no %s colour to compare the mock bar with", status)
			continue
		}
		if strings.EqualFold(sm[1], m[1]) {
			t.Errorf("the mock bar colour %s is the colour of %s", m[1], status)
		}
	}
}

// The topology tab is designed on the mock too (TASK-014 Scope 5): both
// scenarios must draw from real shapes, name only nodes they list, and the
// incident one must exercise every style the legend promises.
func TestMockTopology(t *testing.T) {
	f := loadMockFile(t)
	for name, sc := range map[string]mockScenario{"normal": f.Normal, "incident": f.Incident} {
		tp := sc.Topology
		if len(tp.Nodes) == 0 || len(tp.Edges) == 0 {
			t.Fatalf("%s: topology is empty", name)
		}
		nodes := map[string]TopologyNode{}
		for _, n := range tp.Nodes {
			if nodes[n.Name].Name != "" {
				t.Errorf("%s: duplicate node %s", name, n.Name)
			}
			nodes[n.Name] = n
		}
		seen := map[string]bool{}
		for _, e := range tp.Edges {
			if _, ok := nodes[e.From]; !ok {
				t.Errorf("%s: edge from %q, which is not a node", name, e.From)
			}
			if _, ok := nodes[e.To]; !ok {
				t.Errorf("%s: edge to %q, which is not a node", name, e.To)
			}
			key := e.From + ">" + e.To
			if seen[key] {
				t.Errorf("%s: duplicate edge %s", name, key)
			}
			seen[key] = true
			if e.Source != "observed" || e.LastSeenAt.IsZero() {
				t.Errorf("%s: edge %s is incomplete: %+v", name, key, e)
			}
			switch e.State {
			case EdgeActive, EdgeIdle, EdgeGone:
			default:
				t.Errorf("%s: edge %s has state %q", name, key, e.State)
			}
		}
		// An observer's own service never has a verdict of its own.
		if nodes["external"].State != "" {
			t.Errorf("%s: the external entry has a state", name)
		}
	}

	// normal: nothing failed, nothing stopped.
	for _, e := range f.Normal.Topology.Edges {
		if e.FailedAttempts1m != 0 || e.ProbeTimeout {
			t.Errorf("normal: edge %s>%s failed: %+v", e.From, e.To, e)
		}
	}
	if len(f.Normal.Topology.CollectorsStopped) != 0 {
		t.Error("normal: a collector is stopped")
	}

	// incident: one of each style.
	in := f.Incident.Topology
	var failed, timeout, idle, gone, observer bool
	for _, e := range in.Edges {
		failed = failed || e.FailedAttempts1m > 0
		timeout = timeout || e.ProbeTimeout
		idle = idle || e.State == EdgeIdle
		gone = gone || e.State == EdgeGone
		observer = observer || e.Observer
	}
	meta := false
	for _, n := range in.Nodes {
		meta = meta || n.MetaOnly
	}
	for what, ok := range map[string]bool{
		"an edge with failed attempts": failed, "a probe timeout": timeout, "an idle edge": idle,
		"a gone edge": gone, "an observer edge": observer, "a metadata-only node": meta,
		"a stopped collector": len(in.CollectorsStopped) > 0,
	} {
		if !ok {
			t.Errorf("incident: the topology mock has no %s, so the screen does not draw it", what)
		}
	}
}
