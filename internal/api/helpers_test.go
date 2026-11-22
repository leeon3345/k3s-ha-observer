package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// testToken has the shape scripts/create-secrets.sh writes: 32 random bytes as
// 64 hex characters. It is a fixture, not a credential.
const testToken = "3f9a1c5e7b2d4f60a8c1e3b5d7f9021436587a9bcdef0123456789abcdeffedc"

// t0 is the fixed "now" of the tests.
var t0 = time.Date(2026, 11, 22, 5, 0, 0, 0, time.UTC)

// fakeClock is a settable clock, so the token reload and the auth log
// interval are tested without sleeping.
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

func writeTokenFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	return p
}

// harness is an API with a token file, a fake clock and a captured log.
type harness struct {
	api   *API
	clock *fakeClock
	log   *bytes.Buffer
	token string // path of the token file
}

// newHarness builds an API over fixtures. mutate may change the options
// before New, for example to drop a data function.
func newHarness(t *testing.T, mutate func(*Options)) *harness {
	t.Helper()
	clock := &fakeClock{t: t0}
	logBuf := &bytes.Buffer{}
	tokenPath := writeTokenFile(t, testToken+"\n")
	o := fixtureOptions()
	o.TokenFile = tokenPath
	o.Now = clock.Now
	o.Logger = slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if mutate != nil {
		mutate(&o)
	}
	return &harness{api: New(o), clock: clock, log: logBuf, token: tokenPath}
}

func fp(v float64) *float64 { return &v }

// fixtureOptions has two nodes, three services and three incidents: one open
// node incident with a service incident linked to it, and one closed.
func fixtureOptions() Options {
	return Options{
		Cluster: "test-cluster",
		Observer: func() Observer {
			return Observer{RestartGrace: true, GraceRemainingS: 30, ClockWarnings: []string{"master-2"}}
		},
		Nodes: func() []Node {
			return []Node{
				{Name: "master-2", State: StateUnreachable, Cause: "node_failure_suspected", CPUPct: nil, MemPct: nil, DiskPct: nil, IncidentID: "inc-1"},
				{Name: "master-1", State: StateHealthy, LastHeartbeatAt: t0, CPUPct: fp(30), MemPct: fp(50), DiskPct: fp(40)},
			}
		},
		Services: func() []Service {
			return []Service{
				{Name: "frontend", State: StateUp, ResponseMS: fp(120), ErrorRatePct: fp(0), CPUPct: fp(20), MemPct: fp(30)},
				{Name: "cartservice", State: StateDown, Cause: "path_blocked_or_host_unresponsive", IncidentIDs: []string{"inc-2"}},
				{Name: "adservice", State: StateWarn, Cause: "latency", ResponseMS: fp(400), NoLimit: true},
			}
		},
		Incidents: func(since time.Time) []Incident {
			return []Incident{
				{ID: "inc-0", Kind: "latency", Target: "adservice", Open: false, Severity: SeverityWarn,
					OpenedAt: t0.Add(-40 * time.Minute), ClosedAt: t0.Add(-30 * time.Minute)},
				{ID: "inc-2", Kind: "availability", Target: "cartservice", Open: true, Severity: SeverityDown, NodeIncidentID: "inc-1",
					OpenedAt: t0.Add(-2 * time.Minute), Evidence: Evidence{Rule: "r", Threshold: "t", Actual: "a"}},
				{ID: "inc-1", Kind: "node", Target: "master-2", Open: true, Severity: SeverityUnreachable,
					OpenedAt: t0.Add(-3 * time.Minute), AffectedServices: []string{"cartservice"}, Evidence: Evidence{Rule: "r", Threshold: "t", Actual: "a"}},
				{ID: "inc-3", Kind: "latency", Target: "adservice", Open: true, Severity: SeverityWarn,
					OpenedAt: t0.Add(-1 * time.Minute)},
			}
		},
		Metrics: func(target string, since time.Time) (Metrics, bool) {
			if target != "node:master-1" && target != "service:frontend" {
				return Metrics{}, false
			}
			pts := make([]Point, 0, 4)
			for i := 0; i < 4; i++ {
				pts = append(pts, Point{T: t0.Add(time.Duration(i-4) * 5 * time.Second), V: float64(10 * (i + 1))})
			}
			return Metrics{Target: target, Series: []Series{{
				Name: "cpu", Unit: "%", Points: pts,
				Thresholds: []Threshold{{Label: "WARN 85%", Value: 85, Level: "warn"}},
			}}}, true
		},
		Export: func(ctx context.Context, since, until time.Time) (Export, error) {
			return Export{HubInstanceID: "hub-test"}, nil
		},
	}
}

// do sends a request straight to a handler.
func do(h http.Handler, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// get sends an authenticated GET with the right bearer token.
func (h *harness) get(path string) *httptest.ResponseRecorder {
	return do(h.api.Handler(), http.MethodGet, path, bearer(testToken))
}
