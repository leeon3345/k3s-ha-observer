package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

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

// process starts run in a goroutine and exposes the bound address.
type process struct {
	addr string
	out  *syncBuffer
	err  chan error
	stop context.CancelFunc
}

// start runs the binary's run function with -listen on an ephemeral port and
// waits for the "listening" log record, which carries the bound address.
func start(t *testing.T, args []string, vars map[string]string) *process {
	t.Helper()
	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	p := &process{out: out, err: make(chan error, 1), stop: cancel}

	args = append([]string{"-listen", "127.0.0.1:0"}, args...)
	getenv := func(k string) string { return vars[k] }
	go func() { p.err <- run(ctx, args, getenv, out) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if rec, ok := out.logLine("listening"); ok {
			addr, _ := rec["addr"].(string)
			if addr != "" {
				p.addr = addr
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

func (p *process) url(path string) string { return "http://" + p.addr + path }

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

// AC6: SIGTERM maps to context cancellation; run then finishes inside the
// shutdown timeout and reports success, which main turns into exit code 0.
func TestRunServesThenShutsDownCleanly(t *testing.T) {
	p := start(t, []string{"-shutdown-timeout", "5s"}, nil)

	if status, body := getStatus(t, p.url(diag.PathReadyz)); status != http.StatusOK {
		t.Fatalf("/readyz = %d %q, want 200", status, body)
	}
	if status, _ := getStatus(t, p.url(diag.PathHealthz)); status != http.StatusOK {
		t.Fatalf("/healthz = %d, want 200", status)
	}

	if err := p.shutdown(t, 10*time.Second); err != nil {
		t.Fatalf("run = %v, want nil (exit code 0)", err)
	}

	// The listener is closed, so the port no longer serves.
	if _, err := http.Get(p.url(diag.PathReadyz)); err == nil {
		t.Error("the port still serves after shutdown")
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

// AC3: the start-up log and /diag both carry the build identity.
func TestStartupLogAndDiagCarryBuildIdentity(t *testing.T) {
	p := start(t, nil, nil)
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

	status, body := getStatus(t, p.url(diag.PathDiag))
	if status != http.StatusOK {
		t.Fatalf("/diag = %d", status)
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
	if _, ok := got["agents"]; !ok {
		t.Error("/diag has no agents member")
	}
	if _, ok := got["counters"]; !ok {
		t.Error("/diag has no counters member")
	}
}

// AC5 and AC7 end to end through the real binary wiring.
func TestHubAcceptsBatchOverHTTP(t *testing.T) {
	p := start(t, nil, nil)
	defer p.shutdown(t, 10*time.Second)

	now := time.Now().UTC()
	b := wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       "master-1",
		BootID:        "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b",
		Seq:           1,
		BootStartedAt: now.Add(-time.Minute),
		AgentTime:     now,
		AgentVersion:  "sha-02ce441",
	}
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	resp, err := http.Post(p.url(wire.Path), "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("Post() = %v", err)
	}
	// The 200 body is the one response shape since TASK-004, so it is decoded
	// as such here rather than as a map of strings.
	var decoded wire.Response
	err = json.NewDecoder(resp.Body).Decode(&decoded)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("Decode() = %v", err)
	}
	if resp.StatusCode != http.StatusOK || decoded.Result != wire.ResultApplied {
		t.Fatalf("status = %d, body = %+v, want 200 applied", resp.StatusCode, decoded)
	}
	if decoded.TargetsVersion != "" || decoded.Targets != nil {
		t.Errorf("response carries a target list before TASK-007: %+v", decoded)
	}

	_, diagBody := getStatus(t, p.url(diag.PathDiag))
	if !strings.Contains(diagBody, "master-1") {
		t.Errorf("/diag does not list the agent: %s", diagBody)
	}
}

func TestHubRejectsBadBatchOverHTTP(t *testing.T) {
	p := start(t, nil, nil)
	defer p.shutdown(t, 10*time.Second)

	resp, err := http.Post(p.url(wire.Path), "application/json", strings.NewReader(`{"schema_version":2}`))
	if err != nil {
		t.Fatalf("Post() = %v", err)
	}
	var decoded map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || decoded["error"] != wire.ReasonUnsupportedSchemaVersion {
		t.Fatalf("status = %d, body = %v, want 400 %s", resp.StatusCode, decoded, wire.ReasonUnsupportedSchemaVersion)
	}
}

// AC4: the Hub start-up log prints only the allow-listed summary.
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
	for _, key := range []string{"listen_addr", "log_level", "shutdown_timeout", "max_body_bytes", "max_agents"} {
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

// A listen failure is not a configuration error, so it maps to exit code 1.
func TestRunListenFailureIsExitCode1(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() = %v", err)
	}
	defer ln.Close()

	err = run(context.Background(), []string{"-listen", ln.Addr().String()}, func(string) string { return "" }, &syncBuffer{})
	if err == nil {
		t.Fatal("run = nil, want a listen error")
	}
	if errors.Is(err, config.ErrInvalid) {
		t.Fatalf("a listen failure must not look like a config error: %v", err)
	}
	if got := exitCode(err); got != 1 {
		t.Fatalf("exitCode = %d, want 1", got)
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
	err := run(ctx, []string{"-listen", "127.0.0.1:0"}, func(string) string { return "" }, &syncBuffer{})
	if err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
}
