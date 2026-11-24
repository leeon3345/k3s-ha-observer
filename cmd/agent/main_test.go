package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/agent"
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

type process struct {
	addr string
	out  *syncBuffer
	err  chan error
	stop context.CancelFunc
}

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
			if addr, _ := rec["addr"].(string); addr != "" {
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

// hubDiag reads the hub member of the Agent's /diag response.
func (p *process) hubDiag(t *testing.T) map[string]any {
	t.Helper()
	_, body := getStatus(t, p.url(diag.PathDiag))
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal(%q) = %v", body, err)
	}
	hub, ok := got["hub"].(map[string]any)
	if !ok {
		t.Fatalf("/diag has no hub member: %s", body)
	}
	return hub
}

// waitForHubState polls /diag until hub.state reaches want.
func (p *process) waitForHubState(t *testing.T, want string, within time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(within)
	var last map[string]any
	for time.Now().Before(deadline) {
		last = p.hubDiag(t)
		if last["state"] == want {
			return last
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("hub.state = %v, want %q within %s (hub: %v)", last["state"], want, within, last)
	return nil
}

// stubHub serves the receive path with a scripted result.
func stubHub(t *testing.T, result *string, received *int32, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b wire.Batch
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		*received++
		current := *result
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"result": current})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func agentEnv(hubURL string) map[string]string {
	return map[string]string{
		config.EnvNodeName: "master-1",
		config.EnvHubURL:   hubURL,
		// Nothing listens on the kubelet port here, so metric collection
		// fails and the batch carries a metrics error: the Agent must still
		// connect and heartbeat (ADR-003 D5).
		config.EnvHostIP: "127.0.0.1",
	}
}

// AC5: the Agent sends a heartbeat and /diag shows the connection.
func TestAgentConnectsToHub(t *testing.T) {
	var mu sync.Mutex
	var received int32
	result := string(wire.ResultApplied)
	srv := stubHub(t, &result, &received, &mu)

	p := start(t, []string{"-interval", "50ms", "-hub-timeout", "40ms"}, agentEnv(srv.URL))
	defer p.shutdown(t, 10*time.Second)

	hub := p.waitForHubState(t, agent.StateConnected, 5*time.Second)
	if hub["last_success_at"] == "" {
		t.Error("last_success_at is empty while connected")
	}
	if hub["last_result"] != string(wire.ResultApplied) {
		t.Errorf("last_result = %v", hub["last_result"])
	}
	if hub["last_error_kind"] != "" {
		t.Errorf("last_error_kind = %v, want empty", hub["last_error_kind"])
	}

	mu.Lock()
	got := received
	mu.Unlock()
	if got < 1 {
		t.Errorf("the Hub received %d batches, want at least 1", got)
	}
}

// AC5: a stale result leaves last_success_at untouched.
func TestAgentNotAppliedKeepsLastSuccessAt(t *testing.T) {
	var mu sync.Mutex
	var received int32
	result := string(wire.ResultApplied)
	srv := stubHub(t, &result, &received, &mu)

	p := start(t, []string{"-interval", "50ms", "-hub-timeout", "40ms"}, agentEnv(srv.URL))
	defer p.shutdown(t, 10*time.Second)

	connected := p.waitForHubState(t, agent.StateConnected, 5*time.Second)
	successAt, _ := connected["last_success_at"].(string)
	if successAt == "" {
		t.Fatal("last_success_at is empty while connected")
	}

	mu.Lock()
	result = string(wire.ResultStaleBoot)
	mu.Unlock()

	hub := p.waitForHubState(t, agent.StateNotApplied, 5*time.Second)
	if hub["last_success_at"] != successAt {
		t.Errorf("last_success_at = %v, want it to stay %q", hub["last_success_at"], successAt)
	}
	if hub["last_result"] != string(wire.ResultStaleBoot) {
		t.Errorf("last_result = %v", hub["last_result"])
	}
	if n, _ := hub["not_applied_total"].(float64); n < 1 {
		t.Errorf("not_applied_total = %v, want at least 1", hub["not_applied_total"])
	}
}

// AC5: when the Hub is unreachable /diag shows disconnected with a cause, and
// readiness stays 200 because Agent readiness is not tied to the Hub.
func TestAgentDisconnectedButStaysReady(t *testing.T) {
	var mu sync.Mutex
	var received int32
	result := string(wire.ResultApplied)
	srv := stubHub(t, &result, &received, &mu)
	hubURL := srv.URL
	srv.Close()

	p := start(t, []string{"-interval", "50ms", "-hub-timeout", "40ms"}, agentEnv(hubURL))
	defer p.shutdown(t, 10*time.Second)

	hub := p.waitForHubState(t, agent.StateDisconnected, 5*time.Second)
	kind, _ := hub["last_error_kind"].(string)
	if kind != agent.ErrorKindConnect && kind != agent.ErrorKindTimeout {
		t.Errorf("last_error_kind = %q, want connect or timeout", kind)
	}
	if hub["last_error"] == "" {
		t.Error("last_error is empty")
	}
	if hub["last_success_at"] != "" {
		t.Errorf("last_success_at = %v, want empty: nothing ever succeeded", hub["last_success_at"])
	}

	if status, _ := getStatus(t, p.url(diag.PathReadyz)); status != http.StatusOK {
		t.Errorf("/readyz = %d, want 200: readiness must not follow the Hub connection", status)
	}
}

// AC4: a token in the Hub URL query must not reach /diag or the log.
func TestAgentDoesNotLeakHubURLSecrets(t *testing.T) {
	// Port 1 on loopback always refuses, so the send fails and an error is
	// recorded; that is what makes the redaction check meaningful.
	hubURL := "http://alice:s3cr3t@127.0.0.1:1/?token=SECRETQ"
	p := start(t, []string{"-interval", "50ms", "-hub-timeout", "40ms"}, agentEnv(hubURL))
	defer p.shutdown(t, 10*time.Second)

	hub := p.waitForHubState(t, agent.StateDisconnected, 5*time.Second)
	if hub["last_error"] == "" {
		t.Fatal("last_error is empty, so the redaction check proves nothing")
	}

	_, diagBody := getStatus(t, p.url(diag.PathDiag))
	logged := p.out.String()
	for _, secret := range []string{"SECRETQ", "s3cr3t", "alice", "token="} {
		if strings.Contains(diagBody, secret) {
			t.Errorf("/diag leaks %q: %s", secret, diagBody)
		}
		if strings.Contains(logged, secret) {
			t.Errorf("log leaks %q: %s", secret, logged)
		}
	}
	if !strings.Contains(diagBody, "REDACTED") {
		t.Errorf("/diag does not show the redacted hub_url: %s", diagBody)
	}
}

// AC3 and AC6 for the Agent binary.
func TestAgentStartupAndCleanShutdown(t *testing.T) {
	var mu sync.Mutex
	var received int32
	result := string(wire.ResultApplied)
	srv := stubHub(t, &result, &received, &mu)

	p := start(t, []string{"-interval", "50ms", "-hub-timeout", "40ms", "-shutdown-timeout", "5s"}, agentEnv(srv.URL))

	rec, ok := p.out.logLine("starting")
	if !ok {
		t.Fatalf("no starting record: %s", p.out.String())
	}
	if rec["component"] != "agent" {
		t.Errorf("component = %v, want agent", rec["component"])
	}
	if rec["version"] != buildinfo.Version || rec["git_sha"] != buildinfo.GitSHA {
		t.Errorf("build identity missing from the start-up log: %v", rec)
	}
	bootID, _ := rec["boot_id"].(string)
	if !wire.ValidBootID(bootID) {
		t.Errorf("boot_id = %q, not 32 lowercase hex", bootID)
	}

	_, body := getStatus(t, p.url(diag.PathDiag))
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if got["component"] != "agent" || got["go_version"] != buildinfo.GoVersion() {
		t.Errorf("/diag = %v", got)
	}
	cfg, _ := got["config"].(map[string]any)
	if cfg["node_name"] != "master-1" {
		t.Errorf("/diag config node_name = %v", cfg["node_name"])
	}

	if err := p.shutdown(t, 10*time.Second); err != nil {
		t.Fatalf("run = %v, want nil (exit code 0)", err)
	}
	if _, err := http.Get(p.url(diag.PathReadyz)); err == nil {
		t.Error("the port still serves after shutdown")
	}
	if _, ok := p.out.logLine("stopped"); !ok {
		t.Errorf("no stopped record: %s", p.out.String())
	}
}

func TestAgentRunRejectsBadConfig(t *testing.T) {
	tests := []struct {
		name string
		args []string
		vars map[string]string
	}{
		{"node name missing", nil, map[string]string{config.EnvHubURL: "http://hub:8080"}},
		{"hub url missing", nil, map[string]string{config.EnvNodeName: "master-1"}},
		{
			"host ip missing", nil,
			map[string]string{config.EnvNodeName: "master-1", config.EnvHubURL: "http://hub:8080"},
		},
		{"buffer capacity zero", []string{"-buffer-capacity", "0"}, agentEnv("http://hub:8080")},
		{"max body bytes zero", []string{"-max-body-bytes", "0"}, agentEnv("http://hub:8080")},
		{
			"hub timeout not below interval",
			[]string{"-interval", "1s", "-hub-timeout", "2s"},
			agentEnv("http://hub:8080"),
		},
		{"bad hub url scheme", nil, agentEnv("ftp://hub:8080")},
		{"unknown flag", []string{"-nope"}, agentEnv("http://hub:8080")},
		{"unknown mode", []string{"-mode", "sniffer"}, agentEnv("http://hub:8080")},
		{"once without conntrack mode", []string{"-once"}, agentEnv("http://hub:8080")},
		{"conntrack mode with a bad network", []string{"-mode=conntrack", "-conntrack-nets", "banana"}, agentEnv("http://hub:8080")},
		{"conntrack mode needs a hub url", []string{"-mode=conntrack"}, map[string]string{config.EnvNodeName: "master-1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string { return tc.vars[k] }
			err := run(context.Background(), tc.args, getenv, &syncBuffer{})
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

func TestAgentExitCode(t *testing.T) {
	if got := exitCode(config.ErrInvalid); got != 2 {
		t.Errorf("exitCode(ErrInvalid) = %d, want 2", got)
	}
	if got := exitCode(errors.New("boom")); got != 1 {
		t.Errorf("exitCode(other) = %d, want 1", got)
	}
}

func TestAgentRunWithCancelledContextReturnsNil(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	getenv := func(k string) string { return agentEnv("http://127.0.0.1:1")[k] }
	err := run(ctx, []string{"-listen", "127.0.0.1:0"}, getenv, &syncBuffer{})
	if err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
}

// TestConntrackModeStartsAndStops runs the collector mode end to end as far as
// a test can without the kernel: the dump fails here (no conntrack on the test
// host, or no NET_ADMIN on it), which the collector survives by logging and
// trying again, and a cancelled context ends it cleanly. The flow path itself
// is covered in internal/conntrack.
func TestConntrackModeStartsAndStops(t *testing.T) {
	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	vars := map[string]string{config.EnvNodeName: "master-1", config.EnvHubURL: "http://10.43.0.50:8080"}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-mode=conntrack"}, func(k string) string { return vars[k] }, out)
	}()

	deadline := time.After(5 * time.Second)
	for {
		if _, ok := out.logLine("starting"); ok {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("run returned before it started: %v", err)
		case <-deadline:
			t.Fatalf("no start-up line; output:\n%s", out.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v, want nil on cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after the context was cancelled")
	}
	if rec, _ := out.logLine("starting"); rec["hub_url"] != "http://10.43.0.50:8080" || rec["node_name"] != "master-1" {
		t.Errorf("start-up line = %v", rec)
	}
}
