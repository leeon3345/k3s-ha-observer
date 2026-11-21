package probe

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Cluster checks for AC4 and AC5, which only a real target can answer: AC4 is
// ADR-002 V1, that the standard library gRPC Health implementation gets
// SERVING from an Online Boutique service, and AC5 is ADR-002 V4, that a
// process stopped with SIGSTOP is recorded as a successful connect with a
// health timeout.
//
// They are not CI tests. The AI session does not touch the cluster
// (Playbook §7.4·§7.5), so this runs as a test binary the operator
// cross-compiles and runs from a short-lived Pod:
// scripts/task-006-probe-check.sh does both. Without
// OBSERVER_PROBE_ADDR it skips, which is how `go test ./...` sees it.
const (
	envAddr     = "OBSERVER_PROBE_ADDR"
	envMethod   = "OBSERVER_PROBE_METHOD"
	envPath     = "OBSERVER_PROBE_PATH"
	envRepeat   = "OBSERVER_PROBE_REPEAT"
	envInterval = "OBSERVER_PROBE_INTERVAL"
)

// TestClusterTarget probes one real target. One round asserts the target is
// healthy (AC4); several rounds only report what each one saw, because the
// failure of AC5 is the operator's to inject part-way through (AC5).
func TestClusterTarget(t *testing.T) {
	addr := os.Getenv(envAddr)
	if addr == "" {
		t.Skipf("set %s to ip:port to probe a cluster target (AC4, AC5)", envAddr)
	}

	method := os.Getenv(envMethod)
	if method == "" {
		method = wire.ProbeMethodGRPC
	}
	switch method {
	case wire.ProbeMethodGRPC, wire.ProbeMethodHTTP, wire.ProbeMethodTCP:
	default:
		t.Fatalf("%s=%q, want grpc, http or tcp", envMethod, method)
	}

	repeat := envInt(t, envRepeat, 1)
	if repeat < 1 {
		t.Fatalf("%s must be at least 1", envRepeat)
	}
	interval := time.Duration(envInt(t, envInterval, 1000)) * time.Millisecond

	tgt := target(t, "cluster-target", addr, method)
	tgt.HTTPPath = os.Getenv(envPath)

	p := newProber(t, Options{Timeout: DefaultTimeout})
	t.Logf("probing %s as %s, %d round(s) %v apart, %v limit", addr, method, repeat, interval, DefaultTimeout)

	counts := map[string]int{}
	for round := 1; round <= repeat; round++ {
		if round > 1 {
			time.Sleep(interval)
		}
		start := time.Now()
		results := p.Round(context.Background(), []wire.Target{tgt})
		elapsed := time.Since(start)

		if len(results) == 0 {
			t.Errorf("round %d: no result at all", round)
			continue
		}
		for _, r := range results {
			counts[r.Kind+"/"+r.Outcome]++
			t.Logf("round %d  %-8s %-12s connect_ms=%-9.3f response_ms=%-9.3f http=%d  (lap %v)",
				round, r.Kind, r.Outcome, r.ConnectMS, r.ResponseMS, r.HTTPStatus, elapsed)
		}
		// Every result has to pass the transport contract, or the batch
		// carrying it would be rejected and the heartbeat lost with it.
		assertValid(t, results)

		if repeat == 1 {
			// AC4: one round against a healthy target must be healthy.
			idx := byKind(results)
			connect := idx[tgt.ID+"/connect"]
			if connect.Outcome != wire.ProbeOutcomeOK {
				t.Errorf("connect: outcome %q, want ok", connect.Outcome)
			}
			if method != wire.ProbeMethodTCP {
				health, ok := idx[tgt.ID+"/health"]
				if !ok {
					t.Fatal("no health result")
				}
				if health.Outcome != wire.ProbeOutcomeOK {
					t.Errorf("health: outcome %q, want ok (ADR-002 V1 wants SERVING from the standard library implementation)", health.Outcome)
				}
			}
		}
	}

	t.Log("outcome totals over all rounds:")
	for key, n := range counts {
		t.Logf("  %-24s %d", key, n)
	}
}

// envInt reads an integer environment variable, falling back to def when it
// is unset.
func envInt(t *testing.T, name string, def int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("%s=%q: %v", name, raw, err)
	}
	return n
}
