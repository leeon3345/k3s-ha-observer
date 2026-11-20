package wire

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// fuzzSeeds are the bodies the seed corpus starts from: the table-based tests'
// own inputs, so the corpus covers the accepted batch, every rejection reason
// and the shapes that never reach Validate at all.
func fuzzSeeds(f *testing.F) [][]byte {
	f.Helper()
	batches := []Batch{validBatch()}

	b := validBatch()
	b.SchemaVersion = 2
	batches = append(batches, b)

	b = validBatch()
	b.AgentID = ""
	batches = append(batches, b)

	b = validBatch()
	b.BootID = "abc"
	batches = append(batches, b)

	b = validBatch()
	b.Seq = 0
	batches = append(batches, b)

	b = validBatch()
	b.BootStartedAt = time.Time{}
	batches = append(batches, b)

	b = validBatch()
	b.AgentTime = time.Time{}
	batches = append(batches, b)

	b = validBatch()
	b.BootStartedAt = b.AgentTime.Add(time.Second)
	batches = append(batches, b)

	b = validBatch()
	b.AgentTime = recvTime.Add(maxSkew + time.Second)
	batches = append(batches, b)

	b = validBatch()
	b.AgentVersion = strings.Repeat("v", 65)
	batches = append(batches, b)

	seeds := make([][]byte, 0, len(batches)+6)
	for _, batch := range batches {
		raw, err := json.Marshal(batch)
		if err != nil {
			f.Fatalf("Marshal() = %v", err)
		}
		seeds = append(seeds, raw)
	}

	// Bodies that are not a batch at all, or that carry fields this version
	// ignores (ADR-001 D3 "스키마").
	seeds = append(seeds,
		[]byte(``),
		[]byte(`{}`),
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`{"schema_version":1,"agent_id":"master-1","boot_id":"`+strings.Repeat("4f0c2a1b", 4)+
			`","seq":7,"boot_started_at":"2026-11-11T03:00:00Z","agent_time":"2026-11-11T03:00:05Z",`+
			`"samples":[{"name":"cpu","value":1}],"future_field":"x"}`),
		[]byte(`{"schema_version":1,"seq":18446744073709551615}`),
	)
	return seeds
}

// FuzzBatchDecodeValidate fuzzes the only path that reads bytes straight off
// the network: json.Unmarshal into Batch, then Validate. Both the clock and
// the skew are fixed so a crashing input stays reproducible (TASK-003 Scope 4).
//
// Properties checked:
//   - neither decoding nor validation panics;
//   - a nil error from Validate implies the three field predicates hold, so
//     the Hub cannot accept a batch whose strings the validators reject;
//   - a non-nil error is always a *ValidationError, which is what ADR-001 D1
//     limits permanent (4xx) rejection to.
func FuzzBatchDecodeValidate(f *testing.F) {
	for _, seed := range fuzzSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var b Batch
		if err := json.Unmarshal(data, &b); err != nil {
			// A body this build cannot decode is answered with 400 by the
			// receive path and never reaches Validate.
			return
		}
		err := b.Validate(recvTime, maxSkew)
		if err == nil {
			if !ValidAgentID(b.AgentID) {
				t.Fatalf("Validate() = nil but ValidAgentID(%q) = false", b.AgentID)
			}
			if !ValidBootID(b.BootID) {
				t.Fatalf("Validate() = nil but ValidBootID(%q) = false", b.BootID)
			}
			if !ValidAgentVersion(b.AgentVersion) {
				t.Fatalf("Validate() = nil but ValidAgentVersion(%q) = false", b.AgentVersion)
			}
			return
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("Validate() error type = %T, want *ValidationError", err)
		}
		if ve.Reason == "" {
			t.Fatal("ValidationError.Reason is empty")
		}
	})
}
