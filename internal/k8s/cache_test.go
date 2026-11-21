package k8s

import (
	"context"
	"encoding/pem"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests here stand up an httptest TLS server and point the Cache at it
// with its certificate as the CA, so the production path is exercised whole:
// real TLS verification, the Authorization header, the per-request timeout and
// the decoding. There is no option to skip verification, so the test supplies
// a CA rather than switching one off.

// fakeAPI is a stand-in API server. It records the tokens it was handed and
// can be told to fail, to stall, or to answer with a status.
type fakeAPI struct {
	srv *httptest.Server

	mu       sync.Mutex
	tokens   []string
	paths    []string
	queries  []string
	status   int
	stall    time.Duration
	bodies   map[string]string
	requests int
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	api := &fakeAPI{
		status: http.StatusOK,
		bodies: map[string]string{
			"/api/v1/pods":     podsJSON,
			"/api/v1/services": servicesJSON,
			"/api/v1/nodes":    nodesJSON,
		},
	}
	api.srv = httptest.NewTLSServer(http.HandlerFunc(api.handle))
	// The Cache drops idle connections after a failed cycle (ADR-004
	// Consequences), which the test server would otherwise report as a
	// handshake error on every reconnect.
	api.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	t.Cleanup(api.srv.Close)
	return api
}

func (a *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.requests++
	a.tokens = append(a.tokens, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	a.paths = append(a.paths, r.URL.Path)
	a.queries = append(a.queries, r.URL.RawQuery)
	status := a.status
	stall := a.stall
	body := a.bodies[r.URL.Path]
	a.mu.Unlock()

	if stall > 0 {
		select {
		case <-time.After(stall):
		case <-r.Context().Done():
			return
		}
	}
	if status != http.StatusOK {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"kind":"Status","message":"nope"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (a *fakeAPI) set(status int, stall time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status = status
	a.stall = stall
}

func (a *fakeAPI) seen() (tokens, paths, queries []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.tokens...), append([]string(nil), a.paths...), append([]string(nil), a.queries...)
}

// clock is a controllable time source, so the three-cycle staleness of
// ADR-004 D4 is checked by moving the clock rather than by sleeping.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// newTestCache points a Cache at the fake API server, with the server's own
// certificate written out as the CA file and a token file the test can
// rewrite.
func newTestCache(t *testing.T, api *fakeAPI, clk *clock, opts Options) (*Cache, string) {
	t.Helper()
	dir := t.TempDir()

	caPath := filepath.Join(dir, "ca.crt")
	cert := api.srv.Certificate()
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	if err := os.WriteFile(caPath, encoded, 0o600); err != nil {
		t.Fatalf("write CA: %v", err)
	}

	tokenPath := filepath.Join(dir, "token")
	writeToken(t, tokenPath, "token-first")

	host, port, err := net.SplitHostPort(strings.TrimPrefix(api.srv.URL, "https://"))
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}

	opts.Host = host
	opts.Port = port
	opts.CAPath = caPath
	opts.TokenPath = tokenPath
	opts.Now = clk.Now
	if opts.Interval == 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}

	c, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, tokenPath
}

func writeToken(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
}

// TestFirstCycleLoadsThreeResources checks the ADR-004 D4 start-up rule: the
// snapshot is not ready until the first LIST of all three resources has
// succeeded, and the LIST carries no resourceVersion (ADR-004 D1).
func TestFirstCycleLoadsThreeResources(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{})

	before := c.Snapshot()
	if before.Ready {
		t.Error("snapshot is ready before the first LIST")
	}
	for _, r := range before.Resources {
		if r.Loaded {
			t.Errorf("%s is loaded before the first LIST", r.Resource)
		}
	}

	c.listOnce(context.Background())

	snap := c.Snapshot()
	if !snap.Ready {
		t.Fatalf("snapshot is not ready after a successful cycle: %+v", snap.Resources)
	}
	if snap.Stale() {
		t.Errorf("a fresh snapshot is stale: %v", snap.StaleResources())
	}
	if len(snap.Pods) != 2 || len(snap.Services) != 2 || len(snap.Nodes) != 1 {
		t.Errorf("decoded %d pods, %d services, %d nodes; want 2, 2, 1",
			len(snap.Pods), len(snap.Services), len(snap.Nodes))
	}
	for _, r := range snap.Resources {
		if r.LastError != "" {
			t.Errorf("%s: LastError = %q", r.Resource, r.LastError)
		}
		if !r.Loaded || r.LastSuccess.IsZero() {
			t.Errorf("%s: not recorded as loaded", r.Resource)
		}
	}

	_, paths, queries := api.seen()
	wantPaths := map[string]bool{"/api/v1/pods": true, "/api/v1/services": true, "/api/v1/nodes": true}
	if len(paths) != 3 {
		t.Fatalf("%d requests in one cycle, want 3: %v", len(paths), paths)
	}
	for _, p := range paths {
		if !wantPaths[p] {
			t.Errorf("unexpected request path %q", p)
		}
	}
	for i, q := range queries {
		if q != "" {
			t.Errorf("request %d carried a query %q; ADR-004 D1 sends no resourceVersion", i, q)
		}
	}
}

// TestTokenIsReReadEveryRequest is the AC2 token rotation check: kubelet
// replaces the token file, and a token read once at start-up would start
// answering 401 (ADR-004 D1).
func TestTokenIsReReadEveryRequest(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, tokenPath := newTestCache(t, api, clk, Options{})

	c.listOnce(context.Background())
	writeToken(t, tokenPath, "token-rotated")
	clk.advance(DefaultInterval)
	c.listOnce(context.Background())

	tokens, _, _ := api.seen()
	if len(tokens) != 6 {
		t.Fatalf("%d requests over two cycles, want 6: %v", len(tokens), tokens)
	}
	for i, got := range tokens[:3] {
		if got != "token-first" {
			t.Errorf("request %d used %q, want token-first", i, got)
		}
	}
	for i, got := range tokens[3:] {
		if got != "token-rotated" {
			t.Errorf("request %d used %q, want token-rotated after the file was replaced", i+3, got)
		}
	}
}

// TestTimeoutIsBounded is the AC2 timeout check: one LIST may not outlive its
// own timeout, which is what keeps a cycle inside its period.
func TestTimeoutIsBounded(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{
		Interval: 300 * time.Millisecond,
		Timeout:  100 * time.Millisecond,
	})

	api.set(http.StatusOK, 5*time.Second)
	start := time.Now()
	c.listOnce(context.Background())
	elapsed := time.Since(start)

	// The three LISTs run concurrently, each under the same timeout, so one
	// timeout is the whole cycle's cost. One second of slack keeps this from
	// failing on a loaded CI runner.
	if elapsed > time.Second {
		t.Errorf("a stalled cycle took %s, want about the %s timeout", elapsed, 100*time.Millisecond)
	}
	snap := c.Snapshot()
	if snap.Ready {
		t.Error("a cycle that timed out left the snapshot ready")
	}
	for _, r := range snap.Resources {
		if r.LastError == "" {
			t.Errorf("%s: no error recorded for a timed-out LIST", r.Resource)
		}
	}
	t.Logf("stalled cycle returned in %s, errors: %q", elapsed, snap.Resources[0].LastError)
}

// TestFailureKeepsLastSnapshotAndGoesStale is the rest of AC2 and the heart of
// ADR-004 D4: a failed LIST keeps the last snapshot, the resource's age keeps
// growing, and past three cycles the snapshot reports the "K8s 조회 지연"
// condition. A stale snapshot must never be read as "no Pods".
func TestFailureKeepsLastSnapshotAndGoesStale(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{})

	c.listOnce(context.Background())
	first := c.Snapshot()
	if len(first.Pods) != 2 {
		t.Fatalf("first cycle decoded %d pods, want 2", len(first.Pods))
	}

	api.set(http.StatusInternalServerError, 0)
	clk.advance(DefaultInterval)
	c.listOnce(context.Background())

	kept := c.Snapshot()
	if len(kept.Pods) != 2 || len(kept.Services) != 2 || len(kept.Nodes) != 1 {
		t.Errorf("a failed cycle dropped the snapshot: %d pods, %d services, %d nodes",
			len(kept.Pods), len(kept.Services), len(kept.Nodes))
	}
	if !kept.Ready {
		t.Error("a failed cycle after a successful one made the snapshot not ready")
	}
	if kept.Stale() {
		t.Errorf("one missed cycle is already stale: %v", kept.StaleResources())
	}
	for _, r := range kept.Resources {
		if r.LastError == "" {
			t.Errorf("%s: no error recorded for a 500", r.Resource)
		}
		if !strings.Contains(r.LastError, "500") {
			t.Errorf("%s: LastError = %q, want the status in it", r.Resource, r.LastError)
		}
		if !r.LastSuccess.Equal(first.Resources[0].LastSuccess) {
			t.Errorf("%s: LastSuccess moved on a failed cycle", r.Resource)
		}
	}

	// Past three cycles (15s by default) every resource is delayed.
	clk.advance(3 * DefaultInterval)
	c.listOnce(context.Background())
	stale := c.Snapshot()
	if !stale.Stale() {
		t.Fatalf("still not stale after %s with StaleAfter %s", 3*DefaultInterval, c.opts.StaleAfter)
	}
	if got := stale.StaleResources(); len(got) != 3 {
		t.Errorf("StaleResources = %v, want all three", got)
	}
	for _, r := range stale.Resources {
		if r.Age <= c.opts.StaleAfter {
			t.Errorf("%s: Age = %s, want more than %s", r.Resource, r.Age, c.opts.StaleAfter)
		}
	}
	t.Logf("stale after %s: %v", stale.Resources[0].Age, stale.StaleResources())

	// Recovery clears it, which is what ADR-004 V4 asks to see.
	api.set(http.StatusOK, 0)
	clk.advance(DefaultInterval)
	c.listOnce(context.Background())
	recovered := c.Snapshot()
	if recovered.Stale() {
		t.Errorf("still stale after a successful LIST: %v", recovered.StaleResources())
	}
	for _, r := range recovered.Resources {
		if r.LastError != "" {
			t.Errorf("%s: LastError = %q after recovery", r.Resource, r.LastError)
		}
	}
}

// TestUnauthorizedIsReportedPerResource checks that a 401 is recorded as the
// observer's own failure rather than as an empty cluster. ADR-004 V3 counts
// these, so the status has to reach the recorded error.
func TestUnauthorizedIsReportedPerResource(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{})

	api.set(http.StatusUnauthorized, 0)
	c.listOnce(context.Background())

	snap := c.Snapshot()
	if snap.Ready {
		t.Error("a 401 left the snapshot ready")
	}
	for _, r := range snap.Resources {
		if !strings.Contains(r.LastError, "401") {
			t.Errorf("%s: LastError = %q, want 401 in it", r.Resource, r.LastError)
		}
	}
}

// TestMissingTokenAndCADoNotPanic checks ADR-004 D4's start order: the Hub
// opens its collection API before the API client can work, so a token or CA
// that is not mounted yet has to come back as a per-resource error.
func TestMissingTokenAndCADoNotPanic(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, tokenPath := newTestCache(t, api, clk, Options{})
	if err := os.Remove(tokenPath); err != nil {
		t.Fatalf("remove token: %v", err)
	}

	c.listOnce(context.Background())
	snap := c.Snapshot()
	if snap.Ready {
		t.Error("snapshot is ready without a token")
	}
	for _, r := range snap.Resources {
		if !strings.Contains(r.LastError, "service account token") {
			t.Errorf("%s: LastError = %q, want the missing token named", r.Resource, r.LastError)
		}
	}

	missingCA, err := New(Options{
		Host: "127.0.0.1", Port: "6443",
		CAPath:    filepath.Join(t.TempDir(), "absent.crt"),
		TokenPath: tokenPath,
		Now:       clk.Now,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	missingCA.listOnce(context.Background())
	for _, r := range missingCA.Snapshot().Resources {
		if !strings.Contains(r.LastError, "CA") {
			t.Errorf("%s: LastError = %q, want the missing CA named", r.Resource, r.LastError)
		}
	}
}

// TestTokenNeverAppearsInAnError guards the ADR-004 Security rule the hard
// way: the recorded error reaches the Hub log and its diagnostic API, so no
// failure path may put the bearer token in it.
func TestTokenNeverAppearsInAnError(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, tokenPath := newTestCache(t, api, clk, Options{})
	const secret = "eyJhbGciOiJSUzI1NiJ9.super-secret-token-value"
	writeToken(t, tokenPath, secret)

	api.set(http.StatusForbidden, 0)
	c.listOnce(context.Background())
	for _, r := range c.Snapshot().Resources {
		if strings.Contains(r.LastError, secret) {
			t.Errorf("%s: the token is in the recorded error: %q", r.Resource, r.LastError)
		}
	}
}

// TestRunStopsWithContext checks that the long-running loop ends with its
// context rather than leaking a goroutine.
func TestRunStopsWithContext(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{
		Interval: 20 * time.Millisecond,
		Timeout:  10 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		c.Run(ctx)
		close(done)
	}()

	// Run lists once before waiting, so a snapshot is there without a tick.
	deadline := time.Now().Add(2 * time.Second)
	for !c.Snapshot().Ready {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("no snapshot within two seconds")
		}
		time.Sleep(time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

// TestNewRejectsBadOptions covers the option rules, in particular that the
// timeout stays below the cycle so one slow LIST cannot outlive its period.
func TestNewRejectsBadOptions(t *testing.T) {
	for _, tc := range []struct {
		what string
		opts Options
		want string
	}{
		{"no host", Options{Port: "443"}, "Host is required"},
		{"host is a URL", Options{Host: "https://10.43.0.1", Port: "443"}, "Host must be a host"},
		{"no port", Options{Host: "10.43.0.1"}, "Port is required"},
		{"port is not a number", Options{Host: "10.43.0.1", Port: "https"}, "Port must be a number"},
		{"port out of range", Options{Host: "10.43.0.1", Port: "70000"}, "Port must be a number"},
		{
			"timeout at the interval",
			Options{Host: "10.43.0.1", Port: "443", Interval: time.Second, Timeout: time.Second},
			"Timeout must be below Interval",
		},
		{
			"negative interval",
			Options{Host: "10.43.0.1", Port: "443", Interval: -time.Second},
			"Interval must be positive",
		},
	} {
		t.Run(tc.what, func(t *testing.T) {
			_, err := New(tc.opts)
			if err == nil {
				t.Fatalf("New accepted %+v", tc.opts)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}

	c, err := New(Options{Host: "10.43.0.1", Port: "443"})
	if err != nil {
		t.Fatalf("New with defaults: %v", err)
	}
	if c.opts.Interval != DefaultInterval || c.opts.Timeout != DefaultTimeout {
		t.Errorf("defaults = %s/%s, want %s/%s", c.opts.Interval, c.opts.Timeout, DefaultInterval, DefaultTimeout)
	}
	if c.opts.StaleAfter != DefaultStaleCycle*DefaultInterval {
		t.Errorf("StaleAfter = %s, want three cycles (%s)", c.opts.StaleAfter, DefaultStaleCycle*DefaultInterval)
	}
	if c.host != "10.43.0.1:443" {
		t.Errorf("host = %q, want 10.43.0.1:443", c.host)
	}
}

// TestHostPortFromEnv covers ADR-004 D1's address source: the environment,
// never a DNS name, so CoreDNS cannot take the Hub's view of the API away.
func TestHostPortFromEnv(t *testing.T) {
	env := map[string]string{
		"KUBERNETES_SERVICE_HOST": "10.43.0.1",
		"KUBERNETES_SERVICE_PORT": "443",
	}
	getenv := func(k string) string { return env[k] }
	host, port, err := HostPortFromEnv(getenv)
	if err != nil {
		t.Fatalf("HostPortFromEnv: %v", err)
	}
	if host != "10.43.0.1" || port != "443" {
		t.Errorf("got %s:%s, want 10.43.0.1:443", host, port)
	}

	delete(env, "KUBERNETES_SERVICE_PORT")
	if _, _, err := HostPortFromEnv(getenv); err == nil {
		t.Error("a missing KUBERNETES_SERVICE_PORT was accepted")
	}
}

// TestClockGoingBackwardDoesNotMakeDataFresher checks the clamp in Snapshot: a
// backwards clock step must not turn into a negative age, which would read as
// data from the future.
func TestClockGoingBackwardDoesNotMakeDataFresher(t *testing.T) {
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{})
	c.listOnce(context.Background())
	clk.advance(-time.Minute)

	for _, r := range c.Snapshot().Resources {
		if r.Age < 0 {
			t.Errorf("%s: Age = %s", r.Resource, r.Age)
		}
		if r.Stale {
			t.Errorf("%s: a backwards clock made the data stale", r.Resource)
		}
	}
}

// smallest usable list bodies. The shapes are the real API's; the fields are
// the ones ADR-004 D3 names.
var (
	podsJSON = `{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[
      {"metadata":{"name":"frontend-6c5b8d7f49-abcde","namespace":"online-boutique",
        "uid":"11112222-1f2e-4a3b-8c7d-333344445555","labels":{"app":"frontend","pod-template-hash":"6c5b8d7f49"},
        "ownerReferences":[{"kind":"ReplicaSet","name":"frontend-6c5b8d7f49","controller":true}]},
       "spec":{"nodeName":"master-1","hostNetwork":false,
        "containers":[{"name":"server","ports":[{"name":"http","containerPort":8080,"protocol":"TCP"}],
          "resources":{"requests":{"cpu":"100m","memory":"64Mi"},"limits":{"cpu":"200m","memory":"128Mi"}},
          "readinessProbe":{"httpGet":{"path":"/_healthz","port":8080,"scheme":"HTTP",
            "httpHeaders":[{"name":"Cookie","value":"shop_session-id=x-readiness-probe"}]}}}]},
       "status":{"phase":"Running","podIP":"10.42.0.51","podIPs":[{"ip":"10.42.0.51"}],
        "conditions":[{"type":"Ready","status":"True"}],
        "containerStatuses":[{"name":"server","ready":true,"restartCount":3,
          "state":{"running":{"startedAt":"2026-11-21T10:00:00Z"}}}]}},
      {"metadata":{"name":"svclb-traefik-7f8d-2kx9m","namespace":"kube-system",
        "uid":"66667777-1f2e-4a3b-8c7d-888899990000",
        "ownerReferences":[{"kind":"DaemonSet","name":"svclb-traefik","controller":true}]},
       "spec":{"nodeName":"master-1","hostNetwork":true,
        "containers":[{"name":"lb-tcp-80","resources":{}}]},
       "status":{"phase":"Running","podIP":"192.168.64.11","podIPs":[{"ip":"192.168.64.11"}],
        "conditions":[{"type":"Ready","status":"True"}]}}]}`

	servicesJSON = `{"kind":"ServiceList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[
      {"metadata":{"name":"frontend","namespace":"online-boutique"},
       "spec":{"type":"ClusterIP","clusterIP":"10.43.193.37","clusterIPs":["10.43.193.37"],
        "selector":{"app":"frontend"},
        "ports":[{"name":"http","protocol":"TCP","port":80,"targetPort":8080}]}},
      {"metadata":{"name":"frontend-external","namespace":"online-boutique"},
       "spec":{"type":"LoadBalancer","clusterIP":"10.43.218.152","clusterIPs":["10.43.218.152"],
        "selector":{"app":"frontend"},"externalTrafficPolicy":"Cluster",
        "ports":[{"name":"http","protocol":"TCP","port":80,"targetPort":8080,"nodePort":30349}]}}]}`

	nodesJSON = `{"kind":"NodeList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[
      {"metadata":{"name":"master-1","labels":{"kubernetes.io/hostname":"master-1"}},
       "spec":{"podCIDR":"10.42.0.0/24","podCIDRs":["10.42.0.0/24"]},
       "status":{"addresses":[{"type":"InternalIP","address":"192.168.64.11"},
          {"type":"Hostname","address":"master-1"}],
        "conditions":[{"type":"MemoryPressure","status":"False"},
          {"type":"Ready","status":"True","reason":"KubeletReady"}]}}]}`
)

// decodedSnapshot is the fixture above, decoded once for the lookup tests.
func decodedSnapshot(t *testing.T) Snapshot {
	t.Helper()
	api := newFakeAPI(t)
	clk := newClock()
	c, _ := newTestCache(t, api, clk, Options{})
	c.listOnce(context.Background())
	snap := c.Snapshot()
	if !snap.Ready {
		t.Fatalf("fixture did not load: %+v", snap.Resources)
	}
	return snap
}
