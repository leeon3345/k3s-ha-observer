package collector

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// knownStatus reports whether status is one of the answers POST /v1/batches
// may give to a body that arrives with Content-Type: application/json on a
// Collector that is not shutting down. 503 stays in the set because a full
// agent table answers with it (TASK-001 "현재 boot 판정").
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
// documented set, and a 200 carries exactly one of the known result values.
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

	f.Fuzz(func(t *testing.T, body []byte) {
		c := New(Options{
			MaxBodyBytes:      65536,
			MaxClockSkew:      30 * time.Second,
			MaxAgents:         16,
			BootTakeoverAfter: 15 * time.Second,
			AgentExpiry:       60 * time.Second,
			Now:               clk.Now,
		})
		req := httptest.NewRequest(http.MethodPost, wire.Path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c.Handler().ServeHTTP(rec, req)

		if !knownStatus(rec.Code) {
			t.Fatalf("status = %d, want one of 200, 400, 413, 415, 503", rec.Code)
		}
		if rec.Code != http.StatusOK {
			return
		}
		var decoded map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("200 body is not JSON: %v (%q)", err, rec.Body.String())
		}
		switch wire.Result(decoded["result"]) {
		case wire.ResultApplied, wire.ResultStaleSeq, wire.ResultStaleBoot:
		default:
			t.Fatalf("result = %q, want one of applied, stale_seq, stale_boot", decoded["result"])
		}
	})
}
