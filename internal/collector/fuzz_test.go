package collector

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// knownStatus reports whether status is one of the answers POST /v1/batches
// may give to a body that arrives with a valid token and
// Content-Type: application/json on a Collector that is not shutting down.
// 503 stays in the set because a full agent table and a saturated
// duplicate-key set answer with it (TASK-001 "현재 boot 판정",
// ADR-007 D2). 401 and 403 are deliberately out: the fuzz verifier accepts
// the header, so no body may produce an authentication failure.
func knownStatus(status int) bool {
	switch status {
	case http.StatusOK,
		http.StatusBadRequest,
		http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType,
		http.StatusServiceUnavailable:
		return true
	default:
		return false
	}
}

// FuzzCollectorPost fuzzes the receive handler with arbitrary request bodies.
// Each input gets a fresh Collector on a fixed clock, so one input's state
// cannot change the next one's answer (TASK-003 Scope 4).
//
// Properties checked: the handler does not panic, the status is one of the
// documented set, and a 200 carries the whole response shape with one of the
// four known result values (TASK-004 Scope 3).
func FuzzCollectorPost(f *testing.F) {
	clk := newClock(base)
	valid, err := json.Marshal(batch("master-1", 1, 1, base, base))
	if err != nil {
		f.Fatalf("Marshal() = %v", err)
	}
	f.Add(valid)
	f.Add([]byte(``))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"schema_version":2}`))
	f.Add([]byte(`{"schema_version":1,"agent_id":"master-1"}`))
	// Two JSON values in one body: the receive path rejects it rather than
	// reading only the first.
	f.Add(append(append([]byte{}, valid...), valid...))
	f.Add([]byte(strings.Repeat("[", 512)))
	// TASK-004 fields, reaching the metric and probe rules through the
	// receive path rather than only the envelope.
	withSamples := batch("master-1", 1, 2, base, base)
	withSamples.Attempt = 1
	withSamples.QueueWaitMS = 5120
	withSamples.TargetsVersion = "t-7"
	withSamples.ProbeStatus = wire.ProbeStatusOK
	withSamples.Metrics = []wire.MetricSample{{
		Target:     wire.MetricTarget{Kind: wire.MetricTargetNode, Interface: "enp0s1"},
		Name:       wire.MetricNetRxBytesTotal,
		Value:      99812345,
		ObservedAt: base,
	}}
	withSamples.Probes = []wire.ProbeResult{{
		TargetID:   "online-boutique/frontend:80",
		Kind:       wire.ProbeKindHealth,
		ObservedAt: base,
		ResponseMS: 12.5,
		Outcome:    wire.ProbeOutcomeHTTPStatus,
		HTTPStatus: 503,
	}}
	rawSamples, err := json.Marshal(withSamples)
	if err != nil {
		f.Fatalf("Marshal() = %v", err)
	}
	f.Add(rawSamples)

	// A clock that stepped backwards is accepted since ADR-005 D5, so the
	// corpus holds one.
	backward := batch("master-1", 1, 3, base, base.Add(-time.Minute))
	rawBackward, err := json.Marshal(backward)
	if err != nil {
		f.Fatalf("Marshal() = %v", err)
	}
	f.Add(rawBackward)

	f.Add([]byte(`{"schema_version":1,"metrics":[{"target":{"kind":"pod"},"name":"net_rx_bytes_total","value":-1}]}`))
	f.Add([]byte(`{"schema_version":1,"probes":[{"kind":"connect","outcome":"ok","connect_ms":1e400}]}`))
	f.Add([]byte(`{"schema_version":1,"metrics":1,"probes":"none","metrics_error":[]}`))

	f.Fuzz(func(t *testing.T, body []byte) {
		c := New(Options{
			MaxBodyBytes:      65536,
			MaxClockSkew:      30 * time.Second,
			MaxAgents:         16,
			BootTakeoverAfter: 15 * time.Second,
			AgentExpiry:       60 * time.Second,
			Now:               clk.Now,
			// The token check is on, with a verifier that accepts the header
			// below as the Agent account and reports no node name. Fuzzing
			// the body with authentication switched off would exercise a
			// configuration the cluster never runs (ADR-008 D5).
			Auth: &fakeAuth{identity: auth.Identity{ServiceAccount: AgentServiceAccount}},
		})
		req := httptest.NewRequest(http.MethodPost, wire.Path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c.Handler().ServeHTTP(rec, req)

		if !knownStatus(rec.Code) {
			t.Fatalf("status = %d, want one of 200, 400, 413, 415, 503", rec.Code)
		}
		if rec.Code != http.StatusOK {
			return
		}
		var decoded wire.Response
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("200 body is not a wire.Response: %v (%q)", err, rec.Body.String())
		}
		if !decoded.Result.Known() {
			t.Fatalf("result = %q, want one of applied, duplicate, stale_seq, stale_boot", decoded.Result)
		}
	})
}
