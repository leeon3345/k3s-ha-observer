package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// dashboardToken has the shape scripts/create-secrets.sh writes. It is a
// fixture, not a credential.
const dashboardToken = "3f9a1c5e7b2d4f60a8c1e3b5d7f9021436587a9bcdef0123456789abcdeffedc"

// tokenFile writes the fixture token where -dashboard-token-file can read it.
func tokenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(dashboardToken), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	return p
}

// getAuth is getStatus with the dashboard bearer token.
func getAuth(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("NewRequest(%s) = %v", url, err)
	}
	req.Header.Set("Authorization", "Bearer "+dashboardToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do(%s) = %v", url, err)
	}
	defer resp.Body.Close()
	b := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(buf)
		b.Write(buf[:n])
		if readErr != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

// syncBuffer collects the log output written by run from another goroutine.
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

// logLine returns the first JSON log record whose msg field equals msg.
func (b *syncBuffer) logLine(msg string) (map[string]any, bool) {
	for _, line := range strings.Split(b.String(), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec["msg"] == msg {
			return rec, true
		}
	}
	return nil, false
}

// process starts run in a goroutine and exposes the bound addresses.
type process struct {
	addr      string // collection port
	queryAddr string
	out       *syncBuffer
	err       chan error
	stop      context.CancelFunc
}

// start runs the binary's run function with -listen on an ephemeral port and
// waits for the "listening" log record, which carries the bound address.
func start(t *testing.T, args []string, vars map[string]string) *process {
	t.Helper()
	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	p := &process{out: out, err: make(chan error, 1), stop: cancel}

	args = append([]string{"-listen", "127.0.0.1:0", "-query-listen", "127.0.0.1:0"}, args...)
	// The Hub refuses to start without the API server's address, so the
	// fixture sets one that nothing listens on: every LIST and TokenReview
	// fails, which is exactly the "cluster not reachable yet" state.
	env := map[string]string{
		config.EnvKubeHost: "127.0.0.1",
		config.EnvKubePort: "1",
	}
	for k, v := range vars {
		env[k] = v
	}
	getenv := func(k string) string { return env[k] }
	go func() { p.err <- run(ctx, args, getenv, out) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if rec, ok := out.logLine("listening"); ok {
			addr, _ := rec["addr"].(string)
			query, _ := rec["query_addr"].(string)
			if addr != "" && query != "" {
				p.addr, p.queryAddr = addr, query
				return p
			}
		}
		select {
		case err := <-p.err:
			cancel()
			t.Fatalf("run returned before listening: %v (log: %s)", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listening record within 5s (log: %s)", out.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// shutdown cancels the context and returns run's error.
func (p *process) shutdown(t *testing.T, within time.Duration) error {
	t.Helper()
	p.stop()
	select {
	case err := <-p.err:
		return err
	case <-time.After(within):
		t.Fatalf("run did not return within %s (log: %s)", within, p.out.String())
		return nil
	}
}

func (p *process) url(path string) string      { return "http://" + p.addr + path }
func (p *process) queryURL(path string) string { return "http://" + p.queryAddr + path }

func getStatus(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("Get(%s) = %v", url, err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if readErr != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

// AC6 of TASK-001: SIGTERM maps to context cancellation; run then finishes
// inside the shutdown timeout and reports success, which main turns into exit
// code 0. Both ports answer the health endpoints, and both close.
func TestRunServesThenShutsDownCleanly(t *testing.T) {
	p := start(t, []string{"-shutdown-timeout", "5s"}, nil)

	for name, url := range map[string]func(string) string{"collection": p.url, "query": p.queryURL} {
		if status, body := getStatus(t, url(diag.PathReadyz)); status != http.StatusOK {
			t.Fatalf("%s /readyz = %d %q, want 200", name, status, body)
		}
		if status, _ := getStatus(t, url(diag.PathHealthz)); status != http.StatusOK {
			t.Fatalf("%s /healthz = %d, want 200", name, status)
		}
	}

	if err := p.shutdown(t, 10*time.Second); err != nil {
		t.Fatalf("run = %v, want nil (exit code 0)", err)
	}

	// Both listeners are closed, so neither port serves.
	for _, u := range []string{p.url(diag.PathReadyz), p.queryURL(diag.PathReadyz)} {
		if _, err := http.Get(u); err == nil {
			t.Errorf("%s still serves after shutdown", u)
		}
	}
	if _, ok := p.out.logLine("stopped"); !ok {
		t.Errorf("no stopped record: %s", p.out.String())
	}
	if rec, ok := p.out.logLine("shutting down"); !ok {
		t.Errorf("no shutting down record: %s", p.out.String())
	} else if rec["timeout"] != "5s" {
		t.Errorf("shutdown timeout logged as %v, want 5s", rec["timeout"])
	}
}

// AC3 of TASK-001: the start-up log and /diag both carry the build identity.
// /diag sits behind the dashboard token since TASK-012.
func TestStartupLogAndDiagCarryBuildIdentity(t *testing.T) {
	p := start(t, []string{"-dashboard-token-file", tokenFile(t)}, nil)
	defer p.shutdown(t, 10*time.Second)

	rec, ok := p.out.logLine("starting")
	if !ok {
		t.Fatalf("no starting record: %s", p.out.String())
	}
	if rec["component"] != "hub" {
		t.Errorf("component = %v, want hub", rec["component"])
	}
	if rec["version"] != buildinfo.Version {
		t.Errorf("version = %v, want %q", rec["version"], buildinfo.Version)
	}
	if rec["git_sha"] != buildinfo.GitSHA {
		t.Errorf("git_sha = %v, want %q", rec["git_sha"], buildinfo.GitSHA)
	}
	if rec["go_version"] != buildinfo.GoVersion() {
		t.Errorf("go_version = %v, want %q", rec["go_version"], buildinfo.GoVersion())
	}
	bootID, _ := rec["boot_id"].(string)
	if !wire.ValidBootID(bootID) {
		t.Errorf("boot_id = %q, not 32 lowercase hex", bootID)
	}

	status, body := getAuth(t, p.queryURL(diag.PathDiag))
	if status != http.StatusOK {
		t.Fatalf("/diag = %d %s", status, body)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal(%q) = %v", body, err)
	}
	if got["component"] != "hub" || got["version"] != buildinfo.Version ||
		got["git_sha"] != buildinfo.GitSHA || got["go_version"] != buildinfo.GoVersion() {
		t.Errorf("/diag build identity = %v", got)
	}
	if got["boot_id"] != bootID {
		t.Errorf("/diag boot_id = %v, want the logged %q", got["boot_id"], bootID)
	}
	for _, key := range []string{"agents", "counters", "auth", "engine", "feed", "storage", "k8s", "targets"} {
		if _, ok := got[key]; !ok {
			t.Errorf("/diag has no %s member", key)
		}
	}
	// AC1 of TASK-012: the receive path runs with the token check on.
	if a, _ := got["auth"].(map[string]any); a["enabled"] != true {
		t.Errorf("/diag auth.enabled = %v, want true", a["enabled"])
	}
}

// The collection port takes batches only: the token is checked before the
// body, so an unauthenticated POST never reaches the decoder. (The full
// path, against a fake TokenReview, is in internal/hub.)
func TestCollectionPortRefusesAnUnauthenticatedBatch(t *testing.T) {
	p := start(t, nil, nil)
	defer p.shutdown(t, 10*time.Second)

	resp, err := http.Post(p.url(wire.Path), "application/json", strings.NewReader(`{"schema_version":1}`))
	if err != nil {
		t.Fatalf("Post() = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

// AC4 of TASK-001: the Hub start-up log prints only the allow-listed summary.
func TestStartupLogPrintsAllowListedConfigOnly(t *testing.T) {
	// Invented fixtures, not real credentials.
	p := start(t, nil, map[string]string{
		"OBSERVER_DB_DSN":   "postgres://u:fake-dsn-password@db/observer",
		"OBSERVER_PASSWORD": "fake-password-value",
	})
	defer p.shutdown(t, 10*time.Second)

	logged := p.out.String()
	for _, secret := range []string{"fake-password-value", "fake-dsn-password", "OBSERVER_DB_DSN", "postgres://"} {
		if strings.Contains(logged, secret) {
			t.Errorf("log leaks %q: %s", secret, logged)
		}
	}
	rec, ok := p.out.logLine("starting")
	if !ok {
		t.Fatal("no starting record")
	}
	cfg, ok := rec["config"].(map[string]any)
	if !ok {
		t.Fatalf("config = %v", rec["config"])
	}
	for _, key := range []string{"listen_addr", "query_listen_addr", "log_level", "shutdown_timeout", "max_body_bytes", "max_agents", "target_namespace"} {
		if _, present := cfg[key]; !present {
			t.Errorf("config summary is missing %q: %v", key, cfg)
		}
	}
}

// A configuration error must stop start-up and map to exit code 2.
func TestRunRejectsBadConfig(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"unknown flag", []string{"-nope"}},
		{"max agents zero", []string{"-max-agents", "0"}},
		{"bad log level", []string{"-log-level", "trace"}},
		{"bad listen address", []string{"-listen", "localhost"}},
		{"bad query listen address", []string{"-query-listen", "8090"}},
		{"both ports the same", []string{"-listen", ":8080", "-query-listen", ":8080"}},
		{"bad namespace", []string{"-target-namespace", "Not_A_Namespace"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(context.Background(), tc.args, func(string) string { return "" }, &syncBuffer{})
			if err == nil {
				t.Fatal("run = nil, want a configuration error")
			}
			if !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("error does not wrap config.ErrInvalid: %v", err)
			}
			if got := exitCode(err); got != 2 {
				t.Fatalf("exitCode = %d, want 2", got)
			}
		})
	}
}

// A Hub that cannot reach a verifier's address must not start: without the
// API server there is no way to check a Pod token, and ADR-008 D5 forbids
// accepting a batch unchecked (TASK-012 AC1). It is a deployment error, so
// exit code 2.
func TestRunRefusesToStartWithoutTheAPIServerAddress(t *testing.T) {
	err := run(context.Background(), []string{"-listen", "127.0.0.1:0", "-query-listen", "127.0.0.1:0"},
		func(string) string { return "" }, &syncBuffer{})
	if err == nil {
		t.Fatal("run = nil, want an error: no API server address, so no verifier")
	}
	if !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("error does not wrap config.ErrInvalid: %v", err)
	}
	if got := exitCode(err); got != 2 {
		t.Fatalf("exitCode = %d, want 2", got)
	}
}

func kubeEnv(k string) string {
	switch k {
	case config.EnvKubeHost:
		return "127.0.0.1"
	case config.EnvKubePort:
		return "1"
	}
	return ""
}

// A listen failure is not a configuration error, so it maps to exit code 1,
// on either port.
func TestRunListenFailureIsExitCode1(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() = %v", err)
	}
	defer ln.Close()
	busy := ln.Addr().String()

	for name, args := range map[string][]string{
		"collection port busy": {"-listen", busy, "-query-listen", "127.0.0.1:0"},
		"query port busy":      {"-listen", "127.0.0.1:0", "-query-listen", busy},
	} {
		t.Run(name, func(t *testing.T) {
			err := run(context.Background(), args, kubeEnv, &syncBuffer{})
			if err == nil {
				t.Fatal("run = nil, want a listen error")
			}
			if errors.Is(err, config.ErrInvalid) {
				t.Fatalf("a listen failure must not look like a config error: %v", err)
			}
			if got := exitCode(err); got != 1 {
				t.Fatalf("exitCode = %d, want 1", got)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	if got := exitCode(config.ErrInvalid); got != 2 {
		t.Errorf("exitCode(ErrInvalid) = %d, want 2", got)
	}
	if got := exitCode(errors.New("boom")); got != 1 {
		t.Errorf("exitCode(other) = %d, want 1", got)
	}
}

// An already cancelled context must still produce a clean return.
func TestRunWithCancelledContextReturnsNil(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := run(ctx, []string{"-listen", "127.0.0.1:0", "-query-listen", "127.0.0.1:0"}, kubeEnv, &syncBuffer{})
	if err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
}
