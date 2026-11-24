package wire

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// flowFuzzSeeds starts the corpus from the table tests' own inputs: the
// accepted batch, one rejection from each flow rule, and bodies the typed
// struct cannot decode (TASK-014 AC5, TASK-003 fuzz rule).
func flowFuzzSeeds(f *testing.F) [][]byte {
	f.Helper()
	batches := []FlowBatch{validFlowBatch()}

	mutations := []func(*FlowBatch){
		func(b *FlowBatch) { b.SchemaVersion = 2 },
		func(b *FlowBatch) { b.AgentID = "" },
		func(b *FlowBatch) { b.Seq = 0 },
		func(b *FlowBatch) { b.DroppedFlows = -1 },
		func(b *FlowBatch) { b.Flows[0].ID = 0 },
		func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.Addr{} },
		func(b *FlowBatch) { b.Flows[0].ReplyDport = 0 },
		func(b *FlowBatch) { b.Flows[0].State = FlowStateMax + 1 },
		func(b *FlowBatch) { b.Flows[0].Status = 1 << 9 },
		func(b *FlowBatch) { b.Flows[0].Gone = true },
		func(b *FlowBatch) { b.Baseline, b.Flows[0].New = true, true },
		func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.MustParseAddr("::ffff:10.42.1.26") },
		func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.MustParseAddr("fe80::1%eth0") },
		func(b *FlowBatch) { b.EstablishedTimeoutS = 86400; b.Baseline = true },
		func(b *FlowBatch) {
			b.Flows[0].Unanswered, b.Flows[0].Gone = true, true
			b.AgentTime = recvTime.Add(maxSkew + time.Second)
		},
	}
	for _, m := range mutations {
		b := validFlowBatch()
		m(&b)
		batches = append(batches, b)
	}

	seeds := make([][]byte, 0, len(batches)+8)
	for _, b := range batches {
		raw, err := json.Marshal(b)
		if err != nil {
			f.Fatalf("Marshal() = %v", err)
		}
		seeds = append(seeds, raw)
	}
	seeds = append(seeds,
		[]byte(``),
		[]byte(`{}`),
		[]byte(`null`),
		[]byte(`{"schema_version":1,"flows":[{}]}`),
		[]byte(`{"schema_version":1,"flows":[{"orig_src":"10.0.0.1","orig_sport":65536}]}`),
		[]byte(`{"schema_version":1,"flows":[{"id":4294967296}]}`),
		[]byte(`{"schema_version":1,"flows":{"id":1}}`),
		[]byte(`{"schema_version":1,"agent_id":"master-2","boot_id":"`+strings.Repeat("7a1d9e0c", 4)+
			`","seq":1,"boot_started_at":"2026-11-11T03:00:00Z","agent_time":"2026-11-11T03:00:05Z","future":1}`),
	)
	return seeds
}

// FuzzFlowBatchDecodeValidate fuzzes the path that reads flow bytes off the
// network: json.Unmarshal into FlowBatch, then Validate. The clock and the skew
// are fixed so a crashing input stays reproducible.
//
// Properties:
//   - neither decoding nor validation panics;
//   - a nil error from Validate implies the envelope predicates and every flow
//     rule hold, so the Hub cannot accept a batch its own rules reject;
//   - a non-nil error is always a *ValidationError with a reason.
func FuzzFlowBatchDecodeValidate(f *testing.F) {
	for _, seed := range flowFuzzSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var b FlowBatch
		if err := json.Unmarshal(data, &b); err != nil {
			return
		}
		err := b.Validate(recvTime, maxSkew)
		if err == nil {
			if !ValidAgentID(b.AgentID) || !ValidBootID(b.BootID) || !ValidAgentVersion(b.AgentVersion) {
				t.Fatalf("Validate() = nil with a bad envelope: %q %q %q", b.AgentID, b.BootID, b.AgentVersion)
			}
			if b.Seq == 0 || b.DroppedFlows < 0 || len(b.Flows) > MaxFlowsPerBatch {
				t.Fatalf("Validate() = nil but seq=%d dropped=%d flows=%d", b.Seq, b.DroppedFlows, len(b.Flows))
			}
			for i, fl := range b.Flows {
				switch {
				case fl.ID == 0:
					t.Fatalf("flow %d: Validate() = nil with id 0", i)
				case !validAddr(fl.OrigSrc) || !validAddr(fl.OrigDst) || !validAddr(fl.ReplySrc) || !validAddr(fl.ReplyDst):
					t.Fatalf("flow %d: Validate() = nil with a bad address", i)
				case fl.OrigSport == 0 || fl.OrigDport == 0 || fl.ReplySport == 0 || fl.ReplyDport == 0:
					t.Fatalf("flow %d: Validate() = nil with a zero port", i)
				case fl.State > FlowStateMax:
					t.Fatalf("flow %d: Validate() = nil with state %d", i, fl.State)
				case fl.Status&^FlowStatusMask != 0:
					t.Fatalf("flow %d: Validate() = nil with status %#x", i, fl.Status)
				case fl.Gone && (!fl.Unanswered || fl.New):
					t.Fatalf("flow %d: Validate() = nil with gone but not unanswered, or new", i)
				case b.Baseline && fl.New:
					t.Fatalf("flow %d: Validate() = nil with new in a baseline batch", i)
				}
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
