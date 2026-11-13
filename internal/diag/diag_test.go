package diag

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
)

var startedAt = time.Date(2026, 11, 11, 3, 0, 0, 0, time.UTC)

func newServer(t *testing.T, o Options) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, o)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatalf("Get(%s) = %v", path, err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

// AC6: readiness starts false, turns true when serving, and false again on
// shutdown. /healthz only reports that the process is alive.
func TestHealthzAlwaysOKAndReadyzFollowsReadiness(t *testing.T) {
	ready := NewReadiness()
	srv := newServer(t, Options{Component: "hub", StartedAt: startedAt, Readiness: ready})

	// Before start-up completes.
	if status, _ := get(t, srv, PathHealthz); status != http.StatusOK {
		t.Errorf("/healthz before ready = %d, want 200", status)
	}
	if status, _ := get(t, srv, PathReadyz); status != http.StatusServiceUnavailable {
		t.Errorf("/readyz before ready = %d, want 503", status)
	}

	ready.Set(true)
	if status, body := get(t, srv, PathReadyz); status != http.StatusOK || !strings.Contains(body, "ok") {
		t.Errorf("/readyz when ready = %d %q, want 200 ok", status, body)
	}

	// Shutdown sets readiness false first.
	ready.Set(false)
	if status, _ := get(t, srv, PathReadyz); status != http.StatusServiceUnavailable {
		t.Errorf("/readyz while shutting down = %d, want 503", status)
	}
	if status, _ := get(t, srv, PathHealthz); status != http.StatusOK {
		t.Errorf("/healthz while shutting down = %d, want 200: liveness is process liveness", status)
	}
}

func TestReadyzWithoutReadinessIsNotReady(t *testing.T) {
	srv := newServer(t, Options{Component: "hub", StartedAt: startedAt})
	if status, _ := get(t, srv, PathReadyz); status != http.StatusServiceUnavailable {
		t.Fatalf("/readyz = %d, want 503", status)
	}
}

// AC3: /diag reports version, git_sha and go_version.
func TestDiagReportsBuildIdentity(t *testing.T) {
	ready := NewReadiness()
	ready.Set(true)
	srv := newServer(t, Options{
		Component: "agent",
		StartedAt: startedAt,
		BootID:    "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b",
		Config:    map[string]string{"node_name": "master-1", "hub_url": "http://hub:8080"},
		Readiness: ready,
		Extra: func() map[string]any {
			return map[string]any{"hub": map[string]any{"state": "connected"}}
		},
	})

	status, body := get(t, srv, PathDiag)
	if status != http.StatusOK {
		t.Fatalf("/diag = %d, want 200", status)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal(%q) = %v", body, err)
	}
	if got["component"] != "agent" {
		t.Errorf("component = %v, want agent", got["component"])
	}
	if got["version"] != buildinfo.Version {
		t.Errorf("version = %v, want %q", got["version"], buildinfo.Version)
	}
	if got["git_sha"] != buildinfo.GitSHA {
		t.Errorf("git_sha = %v, want %q", got["git_sha"], buildinfo.GitSHA)
	}
	if got["go_version"] != buildinfo.GoVersion() {
		t.Errorf("go_version = %v, want %q", got["go_version"], buildinfo.GoVersion())
	}
	if got["started_at"] != "2026-11-11T03:00:00Z" {
		t.Errorf("started_at = %v", got["started_at"])
	}
	if got["boot_id"] != "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b" {
		t.Errorf("boot_id = %v", got["boot_id"])
	}
	cfg, ok := got["config"].(map[string]any)
	if !ok || cfg["node_name"] != "master-1" {
		t.Errorf("config = %v", got["config"])
	}
	hub, ok := got["hub"].(map[string]any)
	if !ok || hub["state"] != "connected" {
		t.Errorf("hub = %v", got["hub"])
	}
}

func TestDiagWithoutBootIDOmitsTheField(t *testing.T) {
	srv := newServer(t, Options{Component: "hub", StartedAt: startedAt})
	_, body := get(t, srv, PathDiag)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if _, present := got["boot_id"]; present {
		t.Errorf("boot_id present without a value: %s", body)
	}
}

// Extra must not be able to overwrite the shared fields.
func TestExtraCannotOverrideSharedFields(t *testing.T) {
	srv := newServer(t, Options{
		Component: "hub",
		StartedAt: startedAt,
		Extra: func() map[string]any {
			return map[string]any{"component": "spoofed", "git_sha": "spoofed", "config": "spoofed"}
		},
	})
	_, body := get(t, srv, PathDiag)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if got["component"] != "hub" {
		t.Errorf("component = %v, want hub", got["component"])
	}
	if got["git_sha"] != buildinfo.GitSHA {
		t.Errorf("git_sha = %v, want %q", got["git_sha"], buildinfo.GitSHA)
	}
}

func TestDiagRejectsNonGet(t *testing.T) {
	srv := newServer(t, Options{Component: "hub", StartedAt: startedAt})
	for _, path := range []string{PathHealthz, PathReadyz, PathDiag} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest() = %v", err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("Do() = %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", path, resp.StatusCode)
		}
	}
}

// The diagnostic endpoint prints only the summary it is given: there is no
// environment dump (AC4).
func TestDiagPrintsOnlyTheGivenConfig(t *testing.T) {
	// Invented fixture, not a real credential.
	t.Setenv("OBSERVER_DB_DSN", "postgres://u:fake-dsn-password@db/observer")
	srv := newServer(t, Options{
		Component: "hub",
		StartedAt: startedAt,
		Config:    map[string]string{"listen_addr": ":8080"},
	})
	_, body := get(t, srv, PathDiag)
	for _, secret := range []string{"fake-dsn-password", "OBSERVER_DB_DSN", "postgres://"} {
		if strings.Contains(body, secret) {
			t.Errorf("/diag leaks %q: %s", secret, body)
		}
	}
}

func TestParseLevel(t *testing.T) {
	tests := map[string]string{
		"debug": "DEBUG",
		"info":  "INFO",
		"warn":  "WARN",
		"error": "ERROR",
		"":      "INFO",
		"weird": "INFO",
	}
	for in, want := range tests {
		if got := parseLevel(in).String(); got != want {
			t.Errorf("parseLevel(%q) = %q, want %q", in, got, want)
		}
	}
}
