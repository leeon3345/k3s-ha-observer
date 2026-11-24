package wire

import (
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// validFlow is a Pod -> Service connection the way the node of the caller
// reports it: orig towards a ClusterIP, reply from the DNAT'ed backend (the
// measured DR-8 values of ADR-011 D2).
func validFlow() Flow {
	return Flow{
		ID:         3418811,
		OrigSrc:    netip.MustParseAddr("10.42.1.26"),
		OrigSport:  55644,
		OrigDst:    netip.MustParseAddr("10.43.74.79"),
		OrigDport:  7000,
		ReplySrc:   netip.MustParseAddr("10.42.0.26"),
		ReplySport: 7000,
		ReplyDst:   netip.MustParseAddr("10.42.1.26"),
		ReplyDport: 55644,
		State:      3,
		Status:     FlowSeenReply | FlowAssured | FlowConfirmed | FlowDstNAT,
		TimeoutS:   86396,
	}
}

func validFlowBatch() FlowBatch {
	return FlowBatch{
		SchemaVersion: SchemaVersion,
		AgentID:       "master-2",
		BootID:        strings.Repeat("7a1d9e0c", 4),
		Seq:           3,
		BootStartedAt: bootTime,
		AgentTime:     recvTime,
		AgentVersion:  "sha-685ae7c",
		Flows:         []Flow{validFlow()},
	}
}

func TestFlowBatchAcceptsValid(t *testing.T) {
	b := validFlowBatch()
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	// A heartbeat-like batch with no flows is valid too: a quiet node still
	// says "I dumped and saw nothing".
	b.Flows = nil
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate(no flows) = %v, want nil", err)
	}
}

func TestFlowBatchRejects(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*FlowBatch)
		reason string
	}{
		// The envelope reasons are shared with the Agent batch.
		{"schema version 2", func(b *FlowBatch) { b.SchemaVersion = 2 }, ReasonUnsupportedSchemaVersion},
		{"agent id empty", func(b *FlowBatch) { b.AgentID = "" }, ReasonInvalidAgentID},
		{"boot id short", func(b *FlowBatch) { b.BootID = "abc" }, ReasonInvalidBootID},
		{"seq zero", func(b *FlowBatch) { b.Seq = 0 }, ReasonInvalidSeq},
		{"boot started at missing", func(b *FlowBatch) { b.BootStartedAt = time.Time{} }, ReasonMissingBootStartedAt},
		{"agent time missing", func(b *FlowBatch) { b.AgentTime = time.Time{} }, ReasonMissingAgentTime},
		{"agent time beyond skew", func(b *FlowBatch) { b.AgentTime = recvTime.Add(maxSkew + time.Second) }, ReasonAgentTimeInFuture},
		{"agent version bad char", func(b *FlowBatch) { b.AgentVersion = "sha 685" }, ReasonInvalidAgentVersion},

		{"dropped flows negative", func(b *FlowBatch) { b.DroppedFlows = -1 }, ReasonInvalidDroppedFlows},
		{"too many flows", func(b *FlowBatch) { b.Flows = repeatFlow(validFlow(), MaxFlowsPerBatch+1) }, ReasonTooManyFlows},

		{"flow id zero", func(b *FlowBatch) { b.Flows[0].ID = 0 }, ReasonInvalidFlowID},
		{"orig src missing", func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.Addr{} }, ReasonInvalidFlowAddress},
		{"orig dst missing", func(b *FlowBatch) { b.Flows[0].OrigDst = netip.Addr{} }, ReasonInvalidFlowAddress},
		{"reply src missing", func(b *FlowBatch) { b.Flows[0].ReplySrc = netip.Addr{} }, ReasonInvalidFlowAddress},
		{"reply dst missing", func(b *FlowBatch) { b.Flows[0].ReplyDst = netip.Addr{} }, ReasonInvalidFlowAddress},
		{"address with zone", func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.MustParseAddr("fe80::1%eth0") }, ReasonInvalidFlowAddress},
		{"ipv4-mapped address", func(b *FlowBatch) { b.Flows[0].OrigSrc = netip.MustParseAddr("::ffff:10.42.1.26") }, ReasonInvalidFlowAddress},
		{"orig sport zero", func(b *FlowBatch) { b.Flows[0].OrigSport = 0 }, ReasonInvalidFlowPort},
		{"orig dport zero", func(b *FlowBatch) { b.Flows[0].OrigDport = 0 }, ReasonInvalidFlowPort},
		{"reply sport zero", func(b *FlowBatch) { b.Flows[0].ReplySport = 0 }, ReasonInvalidFlowPort},
		{"reply dport zero", func(b *FlowBatch) { b.Flows[0].ReplyDport = 0 }, ReasonInvalidFlowPort},
		{"state above max", func(b *FlowBatch) { b.Flows[0].State = FlowStateMax + 1 }, ReasonInvalidFlowState},
		{"status unknown bit", func(b *FlowBatch) { b.Flows[0].Status = FlowSeenReply | 1<<9 }, ReasonInvalidFlowStatus},
		{"status bit 0 (expected)", func(b *FlowBatch) { b.Flows[0].Status = 1 }, ReasonInvalidFlowStatus},
		{"gone without unanswered", func(b *FlowBatch) { b.Flows[0].Gone = true }, ReasonInvalidFlowMarks},
		{"gone and new", func(b *FlowBatch) {
			b.Flows[0].Gone, b.Flows[0].Unanswered, b.Flows[0].New = true, true, true
		}, ReasonInvalidFlowMarks},
		{"baseline with a new flow", func(b *FlowBatch) {
			b.Baseline = true
			b.Flows[0].New = true
		}, ReasonBaselineWithNewFlows},
		// A bad second flow is found too, not only the first.
		{"second flow bad", func(b *FlowBatch) {
			b.Flows = append(b.Flows, validFlow())
			b.Flows[1].ID = 0
		}, ReasonInvalidFlowID},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := validFlowBatch()
			tc.mutate(&b)
			err := b.Validate(recvTime, maxSkew)
			if err == nil {
				t.Fatalf("Validate() = nil, want reason %q", tc.reason)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("error type = %T, want *ValidationError", err)
			}
			if ve.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", ve.Reason, tc.reason)
			}
		})
	}
}

func repeatFlow(f Flow, n int) []Flow {
	out := make([]Flow, n)
	for i := range out {
		out[i] = f
	}
	return out
}

// The count limit is inclusive: exactly MaxFlowsPerBatch is accepted.
func TestFlowBatchCountLimitIsInclusive(t *testing.T) {
	b := validFlowBatch()
	b.Flows = repeatFlow(validFlow(), MaxFlowsPerBatch)
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate(%d flows) = %v, want nil", MaxFlowsPerBatch, err)
	}
}

// The status bits are the kernel's IPS_* values; a change here would silently
// reinterpret every flow the collector sends.
func TestFlowStatusBitsAreTheKernelsValues(t *testing.T) {
	for name, tc := range map[string]struct{ got, want uint32 }{
		"SEEN_REPLY": {FlowSeenReply, 2},
		"ASSURED":    {FlowAssured, 4},
		"CONFIRMED":  {FlowConfirmed, 8},
		"SRC_NAT":    {FlowSrcNAT, 16},
		"DST_NAT":    {FlowDstNAT, 32},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", name, tc.got, tc.want)
		}
	}
	if FlowStatusMask != 62 {
		t.Errorf("FlowStatusMask = %d, want 62", FlowStatusMask)
	}
}

// TestFlowBodyLimitHoldsTheWorstCase pins the size contract: the largest
// valid flow (IPv6 on every address, every number at its widest, every mark
// set) times MaxFlowsPerBatch, plus the envelope, fits in MaxFlowBodyBytes. A
// field added to Flow later that breaks this fails here instead of in the
// field as a 413.
func TestFlowBodyLimitHoldsTheWorstCase(t *testing.T) {
	v6 := netip.MustParseAddr("2001:0db8:ffff:ffff:ffff:ffff:ffff:ffff")
	worst := Flow{
		ID: 1<<32 - 1, OrigSrc: v6, OrigSport: 65535, OrigDst: v6, OrigDport: 65535,
		ReplySrc: v6, ReplySport: 65535, ReplyDst: v6, ReplyDport: 65535,
		State: FlowStateMax, Status: FlowStatusMask, TimeoutS: 1<<32 - 1,
		New: true, Unanswered: true,
	}
	b := validFlowBatch()
	b.EstablishedTimeoutS = 1<<32 - 1
	b.DroppedFlows = 1<<31 - 1
	b.Baseline = false
	b.AgentVersion = strings.Repeat("v", MaxAgentVersionLen)
	b.AgentID = strings.Repeat("a", MaxAgentIDLen)
	b.Flows = repeatFlow(worst, MaxFlowsPerBatch)
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if len(raw) > MaxFlowBodyBytes {
		t.Fatalf("worst-case body is %d bytes, over MaxFlowBodyBytes %d (one flow: %d bytes)",
			len(raw), MaxFlowBodyBytes, len(raw)/MaxFlowsPerBatch)
	}
	// And the same batch decodes and validates, so the limit is of a body
	// the Hub would accept.
	var back FlowBatch
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if err := back.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate(worst case) = %v, want nil", err)
	}
	// The measured 738-entry table of master-1 is far below the limit.
	if got := MaxFlowsPerBatch; got < 738*2 {
		t.Errorf("MaxFlowsPerBatch = %d leaves less than 2x room over the measured 738 entries", got)
	}
}

// The example document decodes, validates and re-encodes to the same JSON:
// no field is dropped, renamed or changed on the way through.
func TestFlowsTestdataRoundTrip(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "flows-*.json"))
	if err != nil {
		t.Fatalf("Glob() = %v", err)
	}
	if len(paths) == 0 {
		t.Fatal("found no flow batch examples")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw := readFile(t, path)
			var b FlowBatch
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatalf("Unmarshal() = %v", err)
			}
			if err := b.Validate(fileRecvTime, fileSkew); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			out, err := json.Marshal(b)
			if err != nil {
				t.Fatalf("Marshal() = %v", err)
			}
			assertSameJSON(t, raw, out)
			var again FlowBatch
			if err := json.Unmarshal(out, &again); err != nil {
				t.Fatalf("Unmarshal(re-encoded) = %v", err)
			}
			if !reflect.DeepEqual(b, again) {
				t.Fatalf("round trip changed the batch:\n first = %+v\nsecond = %+v", b, again)
			}
		})
	}
}

// Within one schema version unknown fields are ignored (ADR-001 D3), so a
// collector one release ahead still validates.
func TestFlowBatchIgnoresUnknownFields(t *testing.T) {
	raw := []byte(`{"schema_version":1,"agent_id":"master-2","boot_id":"` + strings.Repeat("7a1d9e0c", 4) +
		`","seq":3,"boot_started_at":"2026-11-11T03:00:00Z","agent_time":"2026-11-11T03:00:05Z",` +
		`"future":"x","flows":[{"id":5,"orig_src":"10.42.1.26","orig_sport":1,"orig_dst":"10.43.0.1","orig_dport":443,` +
		`"reply_src":"192.168.64.11","reply_sport":6443,"reply_dst":"10.42.1.26","reply_dport":1,"state":3,"future_flow":1}]}`)
	var b FlowBatch
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if err := b.Validate(fileRecvTime, fileSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// Bodies the typed struct cannot hold never reach Validate: the receive path
// answers them 400 as undecodable.
func TestFlowBatchUndecodableShapes(t *testing.T) {
	for name, body := range map[string]string{
		"port above 65535":       `{"flows":[{"orig_sport":65536}]}`,
		"negative id":            `{"flows":[{"id":-1}]}`,
		"id above uint32":        `{"flows":[{"id":4294967296}]}`,
		"address not an address": `{"flows":[{"orig_src":"banana"}]}`,
		"state as a string":      `{"flows":[{"state":"ESTABLISHED"}]}`,
		"flows as an object":     `{"flows":{}}`,
		"timeout negative":       `{"flows":[{"timeout_s":-5}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			var b FlowBatch
			if err := json.Unmarshal([]byte(body), &b); err == nil {
				t.Fatalf("Unmarshal(%s) = nil, want an error", body)
			}
		})
	}
}

func TestFlowResponseShape(t *testing.T) {
	raw, err := json.Marshal(FlowResponse{Result: ResultApplied})
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if string(raw) != `{"result":"applied"}` {
		t.Fatalf("FlowResponse = %s", raw)
	}
}

// The flows endpoint is a path of its own, not the batch path.
func TestFlowsPath(t *testing.T) {
	if FlowsPath != "/v1/flows" || FlowsPath == Path {
		t.Fatalf("FlowsPath = %q, Path = %q", FlowsPath, Path)
	}
}
