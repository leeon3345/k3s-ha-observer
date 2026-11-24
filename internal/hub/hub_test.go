package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The integration tests start the real Hub (listeners, collector, verifier,
// Kubernetes cache, engine loop, API) against a fake API server that answers
// TokenReview and the three LISTs over TLS, with fake Agents posting batches.
// Time is a fake clock the test advances, so "fifteen seconds without a
// batch" costs milliseconds.

const (
	testNS         = "online-boutique"
	dashboardToken = "3f9a1c5e7b2d4f60a8c1e3b5d7f9021436587a9bcdef0123456789abcdeffedc"
)

var t0 = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// --- fake Kubernetes API server ---

type tokenAnswer struct {
	username  string
	node      string
	audiences []string
	rejected  bool
}

type fakeCluster struct {
	srv       *httptest.Server
	host      string
	port      string
	caPath    string
	tokenPath string

	mu      sync.Mutex
	tokens  map[string]tokenAnswer
	pods    []k8s.Pod
	svcs    []k8s.Service
	nodes   []k8s.Node
	reviews int
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()
	c := &fakeCluster{tokens: map[string]tokenAnswer{
		"token-master-1": {username: collector.AgentServiceAccount, node: "master-1", audiences: []string{auth.DefaultAudience}},
		"token-master-2": {username: collector.AgentServiceAccount, node: "master-2", audiences: []string{auth.DefaultAudience}},
		"token-master-3": {username: collector.AgentServiceAccount, node: "master-3", audiences: []string{auth.DefaultAudience}},
		// Valid for the API server, not for this Hub (ADR-008 D5 check 1).
		"token-other-audience": {username: collector.AgentServiceAccount, node: "master-1", audiences: []string{"https://kubernetes.default.svc"}},
		// A real token of another account (check 2).
		"token-other-account": {username: "system:serviceaccount:observer-system:hub", node: "master-1", audiences: []string{auth.DefaultAudience}},
		"token-rejected":      {rejected: true},
		// The conntrack collector's account (TASK-014): a real token for the
		// Hub audience, but a different account from the main Agent's.
		"token-collector-master-1": {username: collector.CollectorServiceAccount, node: "master-1", audiences: []string{auth.DefaultAudience}},
		"token-collector-master-2": {username: collector.CollectorServiceAccount, node: "master-2", audiences: []string{auth.DefaultAudience}},
		"token-collector-master-3": {username: collector.CollectorServiceAccount, node: "master-3", audiences: []string{auth.DefaultAudience}},
	}}
	c.nodes = []k8s.Node{readyNode("master-1"), readyNode("master-2"), readyNode("master-3")}
	c.pods = []k8s.Pod{
		testPod("frontend", "uid-frontend", "master-3", "10.42.2.10",
			&k8s.Probe{HTTPGet: &k8s.HTTPGetAction{Path: "/_healthz", Port: k8s.IntOrString{IsInt: true, Int: 8080}}},
			map[string]string{"cpu": "200m", "memory": "128Mi"}),
		testPod("cartservice", "uid-cart", "master-1", "10.42.0.20",
			&k8s.Probe{GRPC: &k8s.GRPCAction{Port: 7070}},
			map[string]string{"cpu": "300m", "memory": "128Mi"}),
	}
	// A Pod outside the observed Namespace must not become a target.
	other := testPod("kube-dns", "uid-dns", "master-2", "10.42.1.5", nil, nil)
	other.Metadata.Namespace = "kube-system"
	c.pods = append(c.pods, other)
	c.svcs = []k8s.Service{
		testService("frontend", "10.43.1.1", 80, 8080),
		testService("cartservice", "10.43.1.2", 7070, 7070),
	}

	c.srv = httptest.NewUnstartedServer(http.HandlerFunc(c.serve))
	// Closing keep-alive connections at shutdown makes the TLS server log
	// handshake errors; they carry no information here.
	c.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	c.srv.StartTLS()
	t.Cleanup(c.srv.Close)
	host, port, err := net.SplitHostPort(c.srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort() = %v", err)
	}
	c.host, c.port = host, port

	dir := t.TempDir()
	c.caPath = filepath.Join(dir, "ca.crt")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.srv.Certificate().Raw})
	if err := os.WriteFile(c.caPath, pemBytes, 0o600); err != nil {
		t.Fatalf("write CA: %v", err)
	}
	c.tokenPath = filepath.Join(dir, "hub-token")
	if err := os.WriteFile(c.tokenPath, []byte("hub-own-token"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	return c
}

func readyNode(name string) k8s.Node {
	changed := t0.Add(-time.Hour)
	return k8s.Node{
		Metadata: k8s.ObjectMeta{Name: name, UID: "uid-" + name},
		Status: k8s.NodeStatus{Conditions: []k8s.Condition{
			{Type: "Ready", Status: "True", LastTransitionTime: &changed},
		}},
	}
}

func testPod(app, uid, node, ip string, probe *k8s.Probe, limits map[string]string) k8s.Pod {
	owner := true
	return k8s.Pod{
		Metadata: k8s.ObjectMeta{
			Name: app + "-5d8c7f6b49-x", Namespace: testNS, UID: uid,
			Labels:          map[string]string{"app": app, "pod-template-hash": "5d8c7f6b49"},
			OwnerReferences: []k8s.OwnerReference{{Kind: "ReplicaSet", Name: app + "-5d8c7f6b49", Controller: &owner}},
		},
		Spec: k8s.PodSpec{NodeName: node, Containers: []k8s.Container{{
			Name:           "server",
			Resources:      k8s.ResourceRequirements{Limits: limits},
			ReadinessProbe: probe,
		}}},
		Status: k8s.PodStatus{
			Phase: "Running", PodIP: ip, PodIPs: []k8s.PodIP{{IP: ip}},
			Conditions:        []k8s.Condition{{Type: "Ready", Status: "True"}},
			ContainerStatuses: []k8s.ContainerStatus{{Name: "server", Ready: true}},
		},
	}
}

func testService(name, clusterIP string, port, target int) k8s.Service {
	return k8s.Service{
		Metadata: k8s.ObjectMeta{Name: name, Namespace: testNS, UID: "svc-" + name},
		Spec: k8s.ServiceSpec{
			Type: "ClusterIP", ClusterIP: clusterIP, ClusterIPs: []string{clusterIP},
			Selector: map[string]string{"app": name},
			Ports:    []k8s.ServicePort{{Port: port, TargetPort: k8s.IntOrString{IsInt: true, Int: target}, Protocol: "TCP"}},
		},
	}
}

func (c *fakeCluster) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/apis/authentication.k8s.io/v1/tokenreviews":
		c.reviews++
		var in struct {
			Spec struct {
				Token string `json:"token"`
			} `json:"spec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		ans, ok := c.tokens[in.Spec.Token]
		status := map[string]any{"authenticated": false}
		if ok && !ans.rejected {
			status = map[string]any{
				"authenticated": true,
				"audiences":     ans.audiences,
				"user": map[string]any{
					"username": ans.username,
					"extra":    map[string][]string{auth.NodeNameExtraKey: {ans.node}},
				},
			}
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "status": status})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pods":
		_ = json.NewEncoder(w).Encode(k8s.PodList{Items: c.pods})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services":
		_ = json.NewEncoder(w).Encode(k8s.ServiceList{Items: c.svcs})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/nodes":
		_ = json.NewEncoder(w).Encode(k8s.NodeList{Items: c.nodes})
	default:
		http.NotFound(w, r)
	}
}

// --- the Hub under test ---

type fixture struct {
	t     *testing.T
	clk   *fakeClock
	kube  *fakeCluster
	h     *hubRun
	cfg   config.Hub
	token string // dashboard token file
	// ingest and query are the bound addresses.
	ingest, query string

	logs *syncBuffer
	done chan error
	stop context.CancelFunc
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startHub runs the Hub on ephemeral ports. mutate may change the options and
// the settings before it starts.
func startHub(t *testing.T, mutate func(*config.Hub, *Options)) *fixture {
	t.Helper()
	f := &fixture{t: t, clk: &fakeClock{t: t0}, kube: newFakeCluster(t), logs: &syncBuffer{}, done: make(chan error, 1)}

	dir := t.TempDir()
	f.token = filepath.Join(dir, "dashboard-token")
	if err := os.WriteFile(f.token, []byte(dashboardToken), 0o600); err != nil {
		t.Fatalf("write dashboard token: %v", err)
	}
	f.cfg = config.Hub{
		Common: config.Common{
			ListenAddr: "127.0.0.1:0", LogLevel: "debug", ShutdownTimeout: 5 * time.Second,
		},
		QueryListenAddr:    "127.0.0.1:0",
		DashboardTokenFile: f.token,
		TargetNamespace:    testNS,
		MaxBodyBytes:       config.DefaultMaxBodyBytes,
		MaxClockSkew:       time.Hour,
		MaxAgents:          16,
		BootTakeoverAfter:  15 * time.Second,
		AgentExpiry:        time.Minute,
		KubeHost:           f.kube.host,
		KubePort:           f.kube.port,
	}
	listening := make(chan [2]string, 1)
	opts := Options{
		Now:           f.clk.Now,
		KubeTokenPath: f.kube.tokenPath,
		KubeCAPath:    f.kube.caPath,
		StepInterval:  2 * time.Millisecond,
		Listening:     func(i, q string) { listening <- [2]string{i, q} },
	}
	if mutate != nil {
		mutate(&f.cfg, &opts)
	}

	logger := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := newHubRun(f.cfg, logger, opts.withDefaults())
	if err != nil {
		t.Fatalf("newHubRun() = %v", err)
	}
	f.h = h
	ctx, cancel := context.WithCancel(context.Background())
	f.stop = cancel
	go func() { f.done <- h.run(ctx) }()
	t.Cleanup(func() { f.shutdown() })

	select {
	case a := <-listening:
		f.ingest, f.query = a[0], a[1]
	case err := <-f.done:
		t.Fatalf("Hub stopped before listening: %v (log: %s)", err, f.logs.String())
	case <-time.After(5 * time.Second):
		t.Fatal("Hub did not start listening within 5s")
	}
	return f
}

// shutdown cancels the Hub and returns what run returned. It is idempotent.
func (f *fixture) shutdown() error {
	f.stop()
	select {
	case err := <-f.done:
		f.done <- err // keep the result for a second call
		return err
	case <-time.After(10 * time.Second):
		f.t.Error("Hub did not shut down within 10s")
		return errors.New("timeout")
	}
}

// waitFor polls cond until it holds or five real seconds pass.
func (f *fixture) waitFor(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s (log tail: %s)", what, tail(f.logs.String(), 1500))
		}
		time.Sleep(time.Millisecond)
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// settle waits until the engine has taken in everything posted so far: two
// whole Steps start after this call, and each Step drains the feed.
func (f *fixture) settle() {
	f.t.Helper()
	want := f.h.steps.Load() + 2
	f.waitFor("two engine steps", func() bool { return f.h.steps.Load() >= want })
}

func (f *fixture) waitForKube() {
	f.t.Helper()
	f.waitFor("the first Kubernetes LIST", func() bool { return f.h.cache.Snapshot().Ready })
}

// --- HTTP helpers ---

func (f *fixture) ingestURL(path string) string { return "http://" + f.ingest + path }
func (f *fixture) queryURL(path string) string  { return "http://" + f.query + path }

func doGet(t *testing.T, url, token string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("NewRequest(%s) = %v", url, err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s = %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

// apiGet reads one /api/v1 endpoint with the dashboard token.
func (f *fixture) apiGet(path string, out any) {
	f.t.Helper()
	status, body := doGet(f.t, f.queryURL(path), dashboardToken)
	if status != http.StatusOK {
		f.t.Fatalf("GET %s = %d %s", path, status, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		f.t.Fatalf("decode %s: %v (%s)", path, err, body)
	}
}

func (f *fixture) nodes() map[string]api.Node {
	f.t.Helper()
	var r api.NodesResponse
	f.apiGet("/api/v1/nodes", &r)
	m := map[string]api.Node{}
	for _, n := range r.Nodes {
		m[n.Name] = n
	}
	return m
}

func (f *fixture) services() map[string]api.Service {
	f.t.Helper()
	var r api.ServicesResponse
	f.apiGet("/api/v1/services", &r)
	m := map[string]api.Service{}
	for _, s := range r.Services {
		m[s.Name] = s
	}
	return m
}

func (f *fixture) incidents() []api.Incident {
	f.t.Helper()
	var r api.IncidentsResponse
	f.apiGet("/api/v1/incidents", &r)
	return r.Incidents
}

// --- fake Agents ---

type simAgent struct {
	f       *fixture
	name    string
	token   string
	boot    string
	started time.Time
	seq     uint64

	version string
	targets []wire.Target
	// failing names the services whose probes fail (connect refused).
	failing map[string]bool

	netRx, netTx float64
	// metricsError sends a metrics_error instead of samples.
	metricsError bool
}

func newAgent(f *fixture, name string) *simAgent {
	return &simAgent{
		f: f, name: name, token: "token-" + name,
		boot:    strings.Repeat(name[len(name)-1:]+"a", 16),
		started: t0.Add(-time.Minute),
		failing: map[string]bool{},
	}
}

func (a *simAgent) batch() wire.Batch {
	a.seq++
	now := a.f.clk.Now()
	b := wire.Batch{
		SchemaVersion: wire.SchemaVersion, AgentID: a.name, BootID: a.boot, Seq: a.seq,
		BootStartedAt: a.started, AgentTime: now, AgentVersion: "sha-test", TargetsVersion: a.version,
	}
	if a.metricsError {
		b.MetricsError = &wire.MetricsError{Kind: wire.MetricsErrorKubeletTimeout, Detail: "kubelet timed out"}
	} else {
		a.netRx += 5000
		a.netTx += 2500
		node := func(name string, v float64) wire.MetricSample {
			return wire.MetricSample{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: name, Value: v, ObservedAt: now}
		}
		iface := func(name string, v float64) wire.MetricSample {
			s := node(name, v)
			s.Target.Interface = "enp0s1"
			return s
		}
		b.Metrics = []wire.MetricSample{
			node(wire.MetricCPUUsageRatio, 0.25),
			node(wire.MetricMemTotalBytes, 4e9), node(wire.MetricMemAvailableBytes, 3e9),
			node(wire.MetricFSUsedBytes, 10e9), node(wire.MetricFSCapacityBytes, 40e9),
			iface(wire.MetricNetRxBytesTotal, a.netRx), iface(wire.MetricNetTxBytesTotal, a.netTx),
		}
	}
	for _, t := range a.targets {
		if a.failing[t.Service] {
			b.Probes = append(b.Probes, wire.ProbeResult{
				TargetID: t.ID, Kind: wire.ProbeKindConnect, ObservedAt: now, Outcome: wire.ProbeOutcomeRefused,
			})
			continue
		}
		b.Probes = append(b.Probes,
			wire.ProbeResult{TargetID: t.ID, Kind: wire.ProbeKindConnect, ObservedAt: now, ConnectMS: 1, Outcome: wire.ProbeOutcomeOK},
			wire.ProbeResult{TargetID: t.ID, Kind: wire.ProbeKindHealth, ObservedAt: now, ResponseMS: 5, Outcome: wire.ProbeOutcomeOK},
		)
		if t.Business {
			b.Probes = append(b.Probes, wire.ProbeResult{TargetID: t.ID, Kind: wire.ProbeKindBusiness, ObservedAt: now, ResponseMS: 25, Outcome: wire.ProbeOutcomeOK})
		}
	}
	return b
}

// post sends the batch with the given token and returns the status and the
// raw body.
func postBatch(t *testing.T, f *fixture, token string, b wire.Batch) (int, []byte) {
	t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.ingestURL(wire.Path), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST batch = %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// send posts the Agent's next batch, applies the target list the answer
// carries, and returns the status.
func (a *simAgent) send() int {
	a.f.t.Helper()
	status, body := postBatch(a.f.t, a.f, a.token, a.batch())
	if status != http.StatusOK {
		return status
	}
	var resp wire.Response
	if err := json.Unmarshal(body, &resp); err != nil {
		a.f.t.Fatalf("decode response: %v (%s)", err, body)
	}
	if resp.Targets != nil {
		a.version, a.targets = resp.TargetsVersion, resp.Targets
	}
	return status
}

// round advances the fake clock one Agent interval, lets every given Agent
// send, and waits for the engine to take it in.
func (f *fixture) round(agents ...*simAgent) {
	f.t.Helper()
	f.clk.Advance(5 * time.Second)
	for _, a := range agents {
		if got := a.send(); got != http.StatusOK {
			f.t.Fatalf("%s: batch answered %d, want 200", a.name, got)
		}
	}
	f.settle()
}

// warmUp runs enough rounds that the restart grace is over and every Agent
// holds the target list.
func (f *fixture) warmUp(agents ...*simAgent) {
	f.t.Helper()
	f.waitForKube()
	for i := 0; i < 7; i++ {
		f.round(agents...)
	}
}

func threeAgents(f *fixture) []*simAgent {
	return []*simAgent{newAgent(f, "master-1"), newAgent(f, "master-2"), newAgent(f, "master-3")}
}

// --- AC1 ---

// AC1: the collection port takes only authenticated batches, and the query
// port shows what the engine decided.
func TestAC1_AuthenticatedBatchesReachTheEngine(t *testing.T) {
	f := startHub(t, nil)
	agents := threeAgents(f)
	f.waitForKube()

	probe := agents[0].batch()
	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"unknown token", "token-rejected", http.StatusUnauthorized},
		{"token for another audience", "token-other-audience", http.StatusUnauthorized},
		{"token of another account", "token-other-account", http.StatusForbidden},
		{"token of another node", "token-master-2", http.StatusForbidden},
		{"the Agent's own token", "token-master-1", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := probe
			b.Seq += 100 * uint64(len(tc.name)) // a fresh key per case, so none is a duplicate
			if status, body := postBatch(t, f, tc.token, b); status != tc.want {
				t.Fatalf("status = %d, want %d (%s)", status, tc.want, body)
			}
		})
	}
	// Refused batches reached neither the table nor the engine.
	for _, a := range f.h.col.Snapshot().Agents {
		if a.AgentID != "master-1" {
			t.Errorf("a refused batch created a row for %q", a.AgentID)
		}
	}

	// Real traffic from three Agents.
	f.warmUp(agents...)

	n := f.nodes()
	for _, name := range []string{"master-1", "master-2", "master-3"} {
		if n[name].State != api.StateHealthy {
			t.Errorf("node %s = %q, want healthy", name, n[name].State)
		}
		if n[name].CPUPct == nil || *n[name].CPUPct != 25 {
			t.Errorf("node %s cpu_pct = %v, want 25", name, n[name].CPUPct)
		}
		if n[name].MemPct == nil || *n[name].MemPct != 25 {
			t.Errorf("node %s mem_pct = %v, want 25", name, n[name].MemPct)
		}
		if n[name].DiskPct == nil || *n[name].DiskPct != 25 {
			t.Errorf("node %s disk_pct = %v, want 25", name, n[name].DiskPct)
		}
		// 5000 bytes every 5 seconds is 1000 bytes per second (Scope 5).
		if r := n[name].NetRxBytesPerS; r == nil || *r != 1000 {
			t.Errorf("node %s net_rx_bytes_per_s = %v, want 1000", name, r)
		}
		if r := n[name].NetTxBytesPerS; r == nil || *r != 500 {
			t.Errorf("node %s net_tx_bytes_per_s = %v, want 500", name, r)
		}
	}

	svc := f.services()
	if len(svc) != 2 {
		t.Fatalf("services = %v, want frontend and cartservice only (the other Namespace is not observed)", keys(svc))
	}
	for name, s := range svc {
		if s.State != api.StateUp {
			t.Errorf("service %s = %q, want up", name, s.State)
		}
		if s.ResponseMS == nil || *s.ResponseMS != 5 {
			t.Errorf("service %s response_ms = %v, want 5", name, s.ResponseMS)
		}
		if s.ErrorRatePct == nil || *s.ErrorRatePct != 0 {
			t.Errorf("service %s error rate = %v, want 0", name, s.ErrorRatePct)
		}
	}

	// Every Agent's probe of frontend fails: two Agents with two failures each
	// make it DOWN, and the incident shows on the query port with evidence.
	for _, a := range agents {
		a.failing["frontend"] = true
	}
	f.round(agents...)
	f.round(agents...)
	f.round(agents...)

	if s := f.services()["frontend"]; s.State != api.StateDown || len(s.IncidentIDs) == 0 {
		t.Fatalf("frontend = %+v, want down with an incident", s)
	}
	if s := f.services()["cartservice"]; s.State != api.StateUp {
		t.Errorf("cartservice = %q, want it unaffected", s.State)
	}
	var down *api.Incident
	for _, inc := range f.incidents() {
		inc := inc
		if inc.Target == "frontend" && inc.Kind == engine.KindAvailability {
			down = &inc
		}
	}
	if down == nil || !down.Open || down.Severity != api.SeverityDown {
		t.Fatalf("incidents = %+v, want an open availability/down incident for frontend", f.incidents())
	}
	if down.Evidence.Rule == "" || len(down.Evidence.Points) == 0 {
		t.Errorf("the incident has no evidence: %+v", down.Evidence)
	}

	// The summary carries the observer's own state: no database.
	var sum api.SummaryResponse
	f.apiGet("/api/v1/summary", &sum)
	if !sum.Observer.StoreLagging {
		t.Errorf("summary.observer.store_lagging = false, want true: this build has no database")
	}
	if sum.OpenIncidents == 0 || sum.Services.Down != 1 || sum.Nodes.Healthy != 3 {
		t.Errorf("summary = %+v", sum)
	}

	// /diag reports the verifier as on (ADR-008 D5).
	status, body := doGet(t, f.queryURL("/diag"), dashboardToken)
	if status != http.StatusOK {
		t.Fatalf("/diag = %d", status)
	}
	var diagBody struct {
		Targets struct {
			Count int          `json:"count"`
			List  []diagTarget `json:"list"`
		} `json:"targets"`
		K8s struct {
			Services []diagService `json:"services"`
			Pods     []diagPod     `json:"pods"`
		} `json:"k8s"`
		Auth struct {
			Enabled bool `json:"enabled"`
		} `json:"auth"`
		Storage struct {
			Degraded bool `json:"degraded"`
		} `json:"storage"`
		Business []businessSummary `json:"business"`
	}
	if err := json.Unmarshal(body, &diagBody); err != nil {
		t.Fatalf("decode /diag: %v", err)
	}
	if !diagBody.Auth.Enabled {
		t.Error("/diag auth.enabled = false, want true")
	}
	// ADR-002 V3 / ADR-004 V5: /diag lists the targets, Services and Pods of
	// the observed Namespace and nothing from other Namespaces.
	if diagBody.Targets.Count != 2 || len(diagBody.Targets.List) != 2 {
		t.Fatalf("/diag targets = %+v, want frontend and cartservice", diagBody.Targets)
	}
	byService := map[string]diagTarget{}
	for _, tg := range diagBody.Targets.List {
		byService[tg.Service] = tg
	}
	if fe := byService["frontend"]; fe.ClusterIP != "10.43.1.1" || fe.Port != 80 || fe.Method != "http" ||
		fe.ID != testNS+"/frontend:80" || len(fe.Pods) != 1 || fe.Pods[0] != "uid-frontend" {
		t.Errorf("frontend target = %+v", fe)
	}
	if cart := byService["cartservice"]; cart.Method != "grpc" || cart.Port != 7070 {
		t.Errorf("cartservice target = %+v", cart)
	}
	// ADR-002 V2: the business call's distribution, per Agent, from /diag.
	if len(diagBody.Business) != 3 {
		t.Fatalf("/diag business = %+v, want one row per Agent", diagBody.Business)
	}
	for _, b := range diagBody.Business {
		if b.Count == 0 || b.Failed != 0 || b.P50MS != 25 || b.P95MS != 25 || b.MaxMS != 25 {
			t.Errorf("business row = %+v, want only 25 ms successes", b)
		}
	}
	if len(diagBody.K8s.Services) != 2 || len(diagBody.K8s.Pods) != 2 {
		t.Errorf("/diag k8s = %d services, %d pods, want 2 and 2 (kube-system is not listed): %+v",
			len(diagBody.K8s.Services), len(diagBody.K8s.Pods), diagBody.K8s)
	}
	if strings.Contains(string(body), "10.42.1.5") || strings.Contains(string(body), "kube-dns") {
		t.Error("/diag lists a Pod of another Namespace")
	}
	if !diagBody.Storage.Degraded {
		t.Error("/diag storage.degraded = false, want true")
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// AC1: a Hub that cannot build a verifier does not start. There is no option
// that turns the check off, so the only way to run unauthenticated is to not
// run at all.
func TestAC1_NoVerifierNoStart(t *testing.T) {
	cluster := newFakeCluster(t)
	base := config.Hub{
		Common:          config.Common{ListenAddr: "127.0.0.1:0", LogLevel: "info", ShutdownTimeout: time.Second},
		QueryListenAddr: "127.0.0.1:0", DashboardTokenFile: "/nonexistent", TargetNamespace: testNS,
		MaxBodyBytes: 65536, MaxAgents: 16, BootTakeoverAfter: time.Second, AgentExpiry: time.Second,
		KubeHost: cluster.host, KubePort: cluster.port,
	}
	for _, tc := range []struct {
		name   string
		mutate func(*config.Hub)
	}{
		{"no API server host", func(c *config.Hub) { c.KubeHost = "" }},
		{"no API server port", func(c *config.Hub) { c.KubePort = "" }},
		{"host that is a URL", func(c *config.Hub) { c.KubeHost = "https://kubernetes" }},
		{"port out of range", func(c *config.Hub) { c.KubePort = "70000" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)
			err := Run(context.Background(), cfg, slog.New(slog.DiscardHandler))
			if err == nil {
				t.Fatal("Run = nil, want a refusal to start")
			}
			if !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("error does not wrap config.ErrInvalid: %v", err)
			}
		})
	}

	// With a verifier the same settings start.
	f := startHub(t, nil)
	if status, _ := doGet(t, f.queryURL("/healthz"), ""); status != http.StatusOK {
		t.Fatalf("/healthz = %d", status)
	}
}

// --- AC2 ---

// AC2: with the batches of one Agent stopped, the node is Unreachable within
// fifteen seconds of its last batch and Healthy again after two more.
func TestAC2_SilentAgentBecomesUnreachableThenRecovers(t *testing.T) {
	f := startHub(t, nil)
	agents := threeAgents(f)
	f.warmUp(agents...)
	if f.nodes()["master-2"].State != api.StateHealthy {
		t.Fatalf("master-2 = %+v before the silence", f.nodes()["master-2"])
	}

	// master-2 goes quiet; the clock moves a second at a time and the other two
	// keep reporting, so the silence is the only thing that changes.
	live := []*simAgent{agents[0], agents[2]}
	got := map[int]string{}
	for sec := 1; sec <= 16; sec++ {
		f.clk.Advance(time.Second)
		if sec%5 == 0 {
			for _, a := range live {
				a.send()
			}
		}
		f.settle()
		got[sec] = f.nodes()["master-2"].State
	}
	// Silence is counted from the Step that applied master-2's last batch,
	// which ran within one tick of its arrival: so the thresholds of
	// ADR-005 D6 (Suspected at 10 s, Unreachable at 15 s) hold to the second.
	for sec, want := range map[int]string{
		9:  api.StateHealthy,
		10: api.StateSuspected,
		14: api.StateSuspected,
		15: api.StateUnreachable,
		16: api.StateUnreachable,
	} {
		if got[sec] != want {
			t.Errorf("after %d s of silence master-2 = %q, want %q (all: %v)", sec, got[sec], want, got)
		}
	}
	n := f.nodes()["master-2"]
	if n.IncidentID == "" || n.Cause == "" {
		t.Errorf("an Unreachable node shows no incident or cause: %+v", n)
	}
	if n1 := f.nodes()["master-1"]; n1.State != api.StateHealthy {
		t.Errorf("master-1 = %q, want healthy", n1.State)
	}
	var open *api.Incident
	for _, inc := range f.incidents() {
		inc := inc
		if inc.Kind == engine.KindNode && inc.Target == "master-2" {
			open = &inc
		}
	}
	if open == nil || !open.Open {
		t.Fatalf("incidents = %+v, want an open node incident for master-2", f.incidents())
	}

	// Two receipts less than ten seconds apart recover it (ADR-005 D4).
	f.clk.Advance(time.Second)
	if status := agents[1].send(); status != http.StatusOK {
		t.Fatalf("master-2 batch = %d", status)
	}
	f.settle()
	if s := f.nodes()["master-2"].State; s == api.StateHealthy {
		t.Fatalf("one receipt must not recover the node, got %q", s)
	}
	f.clk.Advance(5 * time.Second)
	for _, a := range agents {
		a.send()
	}
	f.settle()
	if s := f.nodes()["master-2"].State; s != api.StateHealthy {
		t.Fatalf("after two receipts master-2 = %q, want healthy", s)
	}

	// The incident closed and moved to the closed list with its times.
	var closed *api.Incident
	for _, inc := range f.incidents() {
		inc := inc
		if inc.Kind == engine.KindNode && inc.Target == "master-2" {
			closed = &inc
		}
	}
	if closed == nil || closed.Open {
		t.Fatalf("incidents = %+v, want master-2's incident closed", f.incidents())
	}
	if closed.ClosedAt.IsZero() || closed.OpenedAt.IsZero() || closed.RecoveredAt.IsZero() {
		t.Errorf("closed incident lacks times: %+v", closed)
	}
	if closed.ID != open.ID {
		t.Errorf("closed incident ID %q != the open one %q", closed.ID, open.ID)
	}
	if closed.Evidence.Rule == "" {
		t.Errorf("closed incident lost its evidence: %+v", closed.Evidence)
	}
}

// --- AC3 ---

// AC3: the collection port carries batches and health only, the query port
// everything else, and the query port's gate is closed to a request with no
// token except for the two health endpoints.
func TestAC3_ListenersAreSplit(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()

	// Collection port: no query API, no diagnostics, no screen.
	for _, path := range []string{"/", "/api/v1/summary", "/api/v1/services", "/diag", "/login", "/app.js"} {
		if status, _ := doGet(t, f.ingestURL(path), dashboardToken); status != http.StatusNotFound {
			t.Errorf("collection port GET %s = %d, want 404 (even with the dashboard token)", path, status)
		}
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		if status, _ := doGet(t, f.ingestURL(path), ""); status != http.StatusOK {
			t.Errorf("collection port GET %s = %d, want 200", path, status)
		}
	}
	// GET on the batch path is a 405, not a way in.
	if status, _ := doGet(t, f.ingestURL(wire.Path), ""); status != http.StatusMethodNotAllowed {
		t.Errorf("collection port GET %s = %d, want 405", wire.Path, status)
	}

	// Query port: health without a token, everything else behind it.
	for _, path := range []string{"/healthz", "/readyz"} {
		if status, _ := doGet(t, f.queryURL(path), ""); status != http.StatusOK {
			t.Errorf("query port GET %s without a token = %d, want 200", path, status)
		}
	}
	for _, path := range []string{"/diag", "/", "/api/v1/summary", "/api/v1/nodes", "/api/v1/services", "/api/v1/incidents", "/api/v1/metrics?target=node:master-1", "/api/v1/export"} {
		if status, _ := doGet(t, f.queryURL(path), ""); status != http.StatusUnauthorized {
			t.Errorf("query port GET %s without a token = %d, want 401", path, status)
		}
		if status, _ := doGet(t, f.queryURL(path), "not-the-token"); status != http.StatusUnauthorized {
			t.Errorf("query port GET %s with a wrong token = %d, want 401", path, status)
		}
	}
	// With the token the screen and the diagnostics answer.
	for _, path := range []string{"/", "/diag", "/api/v1/summary", "/api/v1/topology"} {
		if status, body := doGet(t, f.queryURL(path), dashboardToken); status != http.StatusOK {
			t.Errorf("query port GET %s with the token = %d %s, want 200", path, status, body)
		}
	}
	// A batch is not accepted on the query port.
	req, _ := http.NewRequest(http.MethodPost, f.queryURL(wire.Path), strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+dashboardToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("the query port accepted a POST to %s", wire.Path)
	}
}

// The dashboard token never appears in /diag or in the log.
func TestDashboardTokenIsNeverEchoed(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()
	for i := 0; i < 3; i++ {
		doGet(t, f.queryURL("/api/v1/summary"), "wrong-"+dashboardToken)
	}
	_, body := doGet(t, f.queryURL("/diag"), dashboardToken)
	if strings.Contains(string(body), dashboardToken) {
		t.Error("/diag contains the dashboard token")
	}
	if strings.Contains(f.logs.String(), dashboardToken) {
		t.Errorf("the log contains the dashboard token: %s", tail(f.logs.String(), 800))
	}
	for _, tok := range []string{"token-master-1", "hub-own-token"} {
		agents := threeAgents(f)
		agents[0].send()
		if strings.Contains(f.logs.String(), tok) || strings.Contains(string(body), tok) {
			t.Errorf("a token value (%q) leaked into the log or /diag", tok)
		}
	}
}

// --- AC4 ---

// AC4: when the engine cannot take batches, the receive path still answers at
// the same speed and counts what it dropped. Two ways to stall the engine: a
// loop that never ticks again, and a loop stuck inside OnEvents.
func TestAC4_StalledEngineDoesNotSlowTheReceivePath(t *testing.T) {
	const capacity = 4
	const posts = 60

	stall := map[string]func(*config.Hub, *Options) (release func()){
		"loop that never ticks again": func(_ *config.Hub, o *Options) func() {
			o.StepInterval = time.Hour
			return func() {}
		},
		"loop stuck in OnEvents": func(_ *config.Hub, o *Options) func() {
			block := make(chan struct{})
			o.OnEvents = func([]engine.Event) { <-block }
			return func() { close(block) }
		},
	}
	for name, setup := range stall {
		t.Run(name, func(t *testing.T) {
			var release func()
			f := startHub(t, func(c *config.Hub, o *Options) {
				o.FeedCapacity = capacity
				release = setup(c, o)
			})
			defer release()
			f.waitForKube()

			a := newAgent(f, "master-1")
			if name == "loop stuck in OnEvents" {
				// A batch with a collection failure makes the engine emit an
				// observer event, which is what blocks the loop.
				a.metricsError = true
				a.send()
				f.waitFor("the loop to be stuck in OnEvents", func() bool { return f.h.feed.stats().Queued == 0 && f.h.steps.Load() >= 2 })
				a.metricsError = false
			}

			var worst time.Duration
			start := time.Now()
			for i := 0; i < posts; i++ {
				f.clk.Advance(time.Second)
				began := time.Now()
				if status := a.send(); status != http.StatusOK {
					t.Fatalf("post %d answered %d, want 200", i, status)
				}
				if d := time.Since(began); d > worst {
					worst = d
				}
			}
			total := time.Since(start)

			st := f.h.feed.stats()
			if st.DroppedTotal == 0 {
				t.Fatalf("nothing was dropped although the engine took nothing: %+v", st)
			}
			if st.Queued > capacity {
				t.Fatalf("queue length %d is over its bound %d", st.Queued, capacity)
			}
			// Generous: a blocked receive path would sit here forever.
			if worst > time.Second || total > 10*time.Second {
				t.Errorf("slowest post %s, all %d posts %s: the receive path waited for the engine", worst, posts, total)
			}
			// Every batch was stored and counted by the collector regardless.
			if got := f.h.col.Snapshot().Counters.AppliedTotal; got < uint64(posts) {
				t.Errorf("collector applied %d batches, want at least %d", got, posts)
			}
			status, body := doGet(t, f.queryURL("/diag"), dashboardToken)
			if status != http.StatusOK || !bytes.Contains(body, []byte(`"dropped_total"`)) {
				t.Errorf("/diag does not show the drop counter: %d %s", status, body)
			}
		})
	}
}

// --- OnEvents and Restore ---

// OnEvents is optional: with it nil the events go to the log and the memory
// log (this Task), and with it set it sees each Step's events (TASK-015).
func TestOnEventsReceivesEvents(t *testing.T) {
	var mu sync.Mutex
	var got []engine.Event
	f := startHub(t, func(_ *config.Hub, o *Options) {
		o.OnEvents = func(ev []engine.Event) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, ev...)
		}
	})
	agents := threeAgents(f)
	f.warmUp(agents...)
	// One Agent reports a collection failure: an observer event.
	agents[0].metricsError = true
	f.round(agents...)

	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, e := range got {
		if e.Type == engine.EventObserver && e.Reason == engine.ObserverMetricsUnavailable && e.Target == "master-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("OnEvents did not see the metrics_unavailable event: %+v", got)
	}
	if !strings.Contains(f.logs.String(), `"reason":"metrics_unavailable"`) {
		t.Errorf("the event was not logged: %s", tail(f.logs.String(), 600))
	}
}

func TestWithoutOnEventsEventsStillReachTheLogAndTheBundle(t *testing.T) {
	f := startHub(t, nil)
	agents := threeAgents(f)
	f.warmUp(agents...)
	agents[0].metricsError = true
	f.round(agents...)

	if !strings.Contains(f.logs.String(), `"msg":"event"`) {
		t.Errorf("no event line in the log: %s", tail(f.logs.String(), 600))
	}
	until := f.clk.Now().Add(time.Second)
	var exp api.ExportResponse
	f.apiGet("/api/v1/export?since="+t0.Format(time.RFC3339)+"&until="+until.Format(time.RFC3339), &exp)
	foundEvent := false
	for _, e := range exp.Events {
		if e.Reason == engine.ObserverMetricsUnavailable {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Errorf("the bundle has no event: %+v", exp.Events)
	}
	if len(exp.Nodes) != 3 || len(exp.Services) != 2 || len(exp.Metrics) == 0 {
		t.Errorf("bundle sections: %d nodes, %d services, %d metric targets", len(exp.Nodes), len(exp.Services), len(exp.Metrics))
	}
	if exp.HubInstanceID == "" {
		t.Error("the bundle names no Hub instance")
	}
	if len(exp.Notes) == 0 || !strings.Contains(exp.Notes[0], "memory only") {
		t.Errorf("the bundle does not say it is memory only: %v", exp.Notes)
	}
}

// A range that starts before the Hub did is marked, not passed off as whole.
func TestExportMarksTheMissingRange(t *testing.T) {
	f := startHub(t, nil)
	agents := threeAgents(f)
	f.warmUp(agents...)

	since := t0.Add(-2 * time.Hour)
	until := f.clk.Now()
	var exp api.ExportResponse
	f.apiGet("/api/v1/export?since="+since.Format(time.RFC3339)+"&until="+until.Format(time.RFC3339), &exp)
	sections := map[string]bool{}
	for _, g := range exp.Gaps {
		sections[g.Section] = true
		if !g.From.Equal(since) || g.To.Before(g.From) {
			t.Errorf("gap %+v does not start at the requested range", g)
		}
	}
	if !sections["metrics"] || !sections["events"] {
		t.Errorf("gaps = %+v, want metrics and events marked", exp.Gaps)
	}
}

func TestRestoreNilStartsEmptyAndErrorStartsAnyway(t *testing.T) {
	// nil: an empty start.
	f := startHub(t, nil)
	f.waitForKube()
	if len(f.incidents()) != 0 {
		t.Errorf("incidents = %+v on an empty start", f.incidents())
	}

	// An error is logged and the Hub carries on (ADR-007: degraded, not down).
	var called bool
	g := startHub(t, func(_ *config.Hub, o *Options) {
		o.Restore = func(context.Context) (engine.State, []Incident, error) {
			called = true
			return engine.State{}, nil, errors.New("database unreachable")
		}
	})
	if !called {
		t.Fatal("Restore was not called")
	}
	if status, _ := doGet(t, g.queryURL("/readyz"), ""); status != http.StatusOK {
		t.Fatalf("/readyz = %d after a failed restore", status)
	}
	if !strings.Contains(g.logs.String(), "restore failed") {
		t.Errorf("the failed restore was not logged: %s", tail(g.logs.String(), 400))
	}
}

func TestRestoreSeedsClosedIncidents(t *testing.T) {
	closedAt := t0.Add(-10 * time.Minute)
	f := startHub(t, func(_ *config.Hub, o *Options) {
		o.Restore = func(context.Context) (engine.State, []Incident, error) {
			return engine.New(engine.Config{}), []Incident{
				{ID: "inc-000007", Kind: engine.KindAvailability, Target: "frontend", Open: false,
					Severity: api.SeverityDown, OpenedAt: closedAt.Add(-time.Minute), ClosedAt: closedAt},
				// An open row in the restored list is ignored: open incidents
				// belong to the engine state.
				{ID: "inc-000008", Kind: engine.KindNode, Target: "master-1", Open: true},
			}, nil
		}
	})
	f.waitForKube()
	list := f.incidents()
	if len(list) != 1 || list[0].ID != "inc-000007" || list[0].Open {
		t.Fatalf("incidents = %+v, want the one restored closed incident", list)
	}
}

// --- shutdown ---

// Shutdown order of Scope 4: readiness false, the receive path answers 503,
// both servers drain, and run returns nil inside the timeout.
func TestShutdownIsOrderedAndClean(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()
	a := newAgent(f, "master-1")
	if status := a.send(); status != http.StatusOK {
		t.Fatalf("batch = %d", status)
	}
	if err := f.shutdown(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	for _, addr := range []string{f.ingest, f.query} {
		if _, err := http.Get("http://" + addr + "/healthz"); err == nil {
			t.Errorf("%s still serves after shutdown", addr)
		}
	}
	for _, msg := range []string{`"msg":"shutting down"`, `"msg":"stopped"`} {
		if !strings.Contains(f.logs.String(), msg) {
			t.Errorf("log lacks %s", msg)
		}
	}
	if !f.h.col.Snapshot().Auth.Enabled {
		t.Error("auth is not enabled in the collector")
	}
	if f.h.ready.Ready() {
		t.Error("readiness is still true after shutdown")
	}
}

// --- TASK-014: the flow path ---

func postFlowBatch(t *testing.T, f *fixture, token string, b wire.FlowBatch) (int, []byte) {
	t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, f.ingestURL(wire.FlowsPath), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST flows = %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func testFlowBatch(node string, seq uint64, at time.Time) wire.FlowBatch {
	return wire.FlowBatch{
		SchemaVersion: wire.SchemaVersion, AgentID: node, BootID: strings.Repeat("c", 32), Seq: seq,
		BootStartedAt: t0.Add(-time.Minute), AgentTime: at, AgentVersion: "sha-test",
		Flows: []wire.Flow{{
			ID:      1,
			OrigSrc: netip.MustParseAddr("10.42.2.10"), OrigSport: 41000, OrigDst: netip.MustParseAddr("10.43.1.2"), OrigDport: 7070,
			ReplySrc: netip.MustParseAddr("10.42.0.20"), ReplySport: 7070, ReplyDst: netip.MustParseAddr("10.42.2.10"), ReplyDport: 41000,
			State: 3, Status: wire.FlowSeenReply | wire.FlowDstNAT, TimeoutS: 86000,
		}},
	}
}

// TASK-014 AC4 end to end, with the real verifier against the fake API server:
// each path takes its own account and refuses the other's with 403, the
// collector table shows in /diag apart from the Agent table, and a flow batch
// makes no heartbeat.
func TestFlowPathTakesOnlyTheCollectorAccount(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()

	// Refusals first: none of them may reach the table.
	for _, tc := range []struct {
		name  string
		token string
		node  string
		want  int
	}{
		{"no token", "", "master-1", http.StatusUnauthorized},
		{"rejected token", "token-rejected", "master-1", http.StatusUnauthorized},
		{"the main Agent's token", "token-master-1", "master-1", http.StatusForbidden},
		{"another account", "token-other-account", "master-1", http.StatusForbidden},
		{"the collector of another node", "token-collector-master-2", "master-1", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if status, body := postFlowBatch(t, f, tc.token, testFlowBatch(tc.node, 1, f.clk.Now())); status != tc.want {
				t.Fatalf("status = %d, want %d (%s)", status, tc.want, body)
			}
		})
	}

	// The collector's token is refused on the Agent path.
	agent := newAgent(f, "master-1")
	if status, _ := postBatch(t, f, "token-collector-master-1", agent.batch()); status != http.StatusForbidden {
		t.Fatalf("collector token on /v1/batches = %d, want 403", status)
	}

	// The collector's own token is accepted.
	status, body := postFlowBatch(t, f, "token-collector-master-1", testFlowBatch("master-1", 1, f.clk.Now()))
	if status != http.StatusOK || !strings.Contains(string(body), `"result":"applied"`) {
		t.Fatalf("collector batch = %d %s, want 200 applied", status, body)
	}

	// /diag shows the collector table, and the Agent table does not hold it.
	code, raw := doGet(t, f.queryURL("/diag"), dashboardToken)
	if code != http.StatusOK {
		t.Fatalf("/diag = %d", code)
	}
	var diagBody struct {
		Flows struct {
			Collectors []struct {
				Node    string `json:"node"`
				Stopped bool   `json:"stopped"`
			} `json:"collectors"`
			Counters struct {
				Applied   uint64 `json:"applied_total"`
				Forbidden uint64 `json:"forbidden_total"`
			} `json:"counters"`
		} `json:"flows"`
		Agents []struct {
			AgentID string `json:"agent_id"`
		} `json:"agents"`
		Heartbeats []struct {
			AgentID string `json:"agent_id"`
		} `json:"heartbeats"`
	}
	if err := json.Unmarshal(raw, &diagBody); err != nil {
		t.Fatalf("decode /diag: %v", err)
	}
	if len(diagBody.Flows.Collectors) != 1 || diagBody.Flows.Collectors[0].Node != "master-1" || diagBody.Flows.Collectors[0].Stopped {
		t.Errorf("/diag flows.collectors = %+v", diagBody.Flows.Collectors)
	}
	if diagBody.Flows.Counters.Applied != 1 || diagBody.Flows.Counters.Forbidden == 0 {
		t.Errorf("/diag flows.counters = %+v", diagBody.Flows.Counters)
	}
	if len(diagBody.Agents) != 0 || len(diagBody.Heartbeats) != 0 {
		t.Errorf("a flow batch reached the Agent tables: agents=%v heartbeats=%v", diagBody.Agents, diagBody.Heartbeats)
	}
	// The query port does not serve the flow path.
	req, _ := http.NewRequest(http.MethodPost, f.queryURL(wire.FlowsPath), strings.NewReader("{}"))
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("the query port accepted a POST to %s", wire.FlowsPath)
		}
	}
}

// TASK-014 Scope 4 to 6 through the Hub: a flow batch from the collector of the
// caller's node becomes an Edge on the query port within a step, the collector
// is shown as stopped after thirty seconds of silence, the Edge is in the
// evidence bundle, and none of it reaches the engine's judgement.
func TestFlowBatchBecomesAnEdge(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()

	// frontend (10.42.2.10 on master-3) calls cartservice through its
	// ClusterIP; the reply comes from the backend Pod (10.42.0.20).
	b := testFlowBatch("master-3", 1, f.clk.Now())
	b.Flows[0].OrigSrc = netip.MustParseAddr("10.42.2.10")
	b.Flows[0].OrigDst = netip.MustParseAddr("10.43.1.2")
	b.Flows[0].OrigDport = 7070
	b.Flows[0].New = true
	if status, body := postFlowBatch(t, f, "token-collector-master-3", b); status != http.StatusOK {
		t.Fatalf("flow batch = %d %s", status, body)
	}

	var graph api.TopologyResponse
	waitUntil := func(cond func() bool, what string) {
		t.Helper()
		f.waitFor(what, cond)
	}
	fetch := func() {
		t.Helper()
		status, raw := doGet(t, f.queryURL("/api/v1/topology"), dashboardToken)
		if status != http.StatusOK {
			t.Fatalf("/topology = %d", status)
		}
		graph = api.TopologyResponse{}
		if err := json.Unmarshal(raw, &graph); err != nil {
			t.Fatalf("decode /topology: %v (%s)", err, raw)
		}
	}
	waitUntil(func() bool { fetch(); return len(graph.Edges) == 1 }, "the Edge to appear on /topology")

	e := graph.Edges[0]
	if e.From != "frontend" || e.To != "cartservice" || e.ViaService != "cartservice" || e.Source != "observed" ||
		e.State != api.EdgeActive || e.NewConns1m != 1 || e.ActiveConns != 1 {
		t.Fatalf("edge = %+v", e)
	}
	if len(graph.CollectorsStopped) != 0 {
		t.Fatalf("collectors stopped = %v, want none", graph.CollectorsStopped)
	}

	// The evidence bundle carries the Edge list (Scope 6).
	status, raw := doGet(t, f.queryURL("/api/v1/export?since="+t0.Add(-time.Hour).Format(time.RFC3339)+"&until="+f.clk.Now().Add(time.Hour).Format(time.RFC3339)), dashboardToken)
	if status != http.StatusOK {
		t.Fatalf("/export = %d", status)
	}
	var bundle api.ExportResponse
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("decode /export: %v", err)
	}
	if len(bundle.Edges) != 1 || bundle.Edges[0].From != "frontend" {
		t.Fatalf("export edges = %+v", bundle.Edges)
	}

	// Silence for thirty seconds: the collector is stopped, the Edge is not
	// gone, and no heartbeat was ever involved.
	f.clk.Advance(31 * time.Second)
	waitUntil(func() bool { fetch(); return len(graph.CollectorsStopped) == 1 }, "the collector to be shown as stopped")
	if graph.CollectorsStopped[0] != "master-3" {
		t.Fatalf("collectors stopped = %v", graph.CollectorsStopped)
	}
	if len(graph.Edges) != 1 || graph.Edges[0].State == api.EdgeGone {
		t.Fatalf("edges after the silence = %+v", graph.Edges)
	}

	// The diagnostic page shows the aggregation's counters.
	_, diagRaw := doGet(t, f.queryURL("/diag"), dashboardToken)
	var d struct {
		Topology struct {
			Edges   int `json:"edges"`
			Entries int `json:"entries_total"`
		} `json:"topology"`
	}
	if err := json.Unmarshal(diagRaw, &d); err != nil {
		t.Fatalf("decode /diag: %v", err)
	}
	if d.Topology.Edges != 1 || d.Topology.Entries != 1 {
		t.Errorf("/diag topology = %+v", d.Topology)
	}
}
