package wire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var (
	recvTime = time.Date(2026, 11, 11, 3, 0, 5, 0, time.UTC)
	maxSkew  = 30 * time.Second
	bootTime = time.Date(2026, 11, 11, 3, 0, 0, 0, time.UTC)
)

func validBatch() Batch {
	return Batch{
		SchemaVersion: SchemaVersion,
		AgentID:       "master-1",
		BootID:        strings.Repeat("4f0c2a1b", 4),
		Seq:           42,
		BootStartedAt: bootTime,
		AgentTime:     recvTime,
		AgentVersion:  "sha-02ce441",
	}
}

func TestValidateAcceptsValidBatch(t *testing.T) {
	b := validBatch()
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestValidateRejects(t *testing.T) {
	long := strings.Repeat("a", 254)
	tests := []struct {
		name   string
		mutate func(*Batch)
		reason string
	}{
		{"schema version 0", func(b *Batch) { b.SchemaVersion = 0 }, ReasonUnsupportedSchemaVersion},
		{"schema version 2", func(b *Batch) { b.SchemaVersion = 2 }, ReasonUnsupportedSchemaVersion},
		{"agent id empty", func(b *Batch) { b.AgentID = "" }, ReasonInvalidAgentID},
		{"agent id uppercase", func(b *Batch) { b.AgentID = "Master-1" }, ReasonInvalidAgentID},
		{"agent id underscore", func(b *Batch) { b.AgentID = "master_1" }, ReasonInvalidAgentID},
		{"agent id too long", func(b *Batch) { b.AgentID = long }, ReasonInvalidAgentID},
		{"boot id short", func(b *Batch) { b.BootID = "abc" }, ReasonInvalidBootID},
		{"boot id uppercase hex", func(b *Batch) { b.BootID = strings.Repeat("A", 32) }, ReasonInvalidBootID},
		{"boot id non hex", func(b *Batch) { b.BootID = strings.Repeat("g", 32) }, ReasonInvalidBootID},
		{"seq zero", func(b *Batch) { b.Seq = 0 }, ReasonInvalidSeq},
		{"boot started at missing", func(b *Batch) { b.BootStartedAt = time.Time{} }, ReasonMissingBootStartedAt},
		{"agent time missing", func(b *Batch) { b.AgentTime = time.Time{} }, ReasonMissingAgentTime},
		// boot_started_at after agent_time is no longer a rejection:
		// ADR-005 D5 records it as a clock jump instead. The replacement is
		// TestClockWentBackwardIsAcceptedAndReported in contract_test.go.
		{
			"agent time beyond skew",
			func(b *Batch) { b.AgentTime = recvTime.Add(maxSkew + time.Second) },
			ReasonAgentTimeInFuture,
		},
		{
			"boot started beyond skew",
			func(b *Batch) {
				b.AgentTime = recvTime.Add(maxSkew + 2*time.Second)
				b.BootStartedAt = recvTime.Add(maxSkew + time.Second)
			},
			ReasonAgentTimeInFuture,
		},
		{"agent version too long", func(b *Batch) { b.AgentVersion = strings.Repeat("v", 65) }, ReasonInvalidAgentVersion},
		{"agent version bad char", func(b *Batch) { b.AgentVersion = "sha 02ce441" }, ReasonInvalidAgentVersion},
		{"agent version newline", func(b *Batch) { b.AgentVersion = "sha\n02ce441" }, ReasonInvalidAgentVersion},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := validBatch()
			tc.mutate(&b)
			err := b.Validate(recvTime, maxSkew)
			if err == nil {
				t.Fatalf("Validate() = nil, want reason %q", tc.reason)
			}
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("Validate() error type = %T, want *ValidationError", err)
			}
			if ve.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", ve.Reason, tc.reason)
			}
		})
	}
}

// boot_started_at exactly at recv_time + maxSkew is inside the allowed range.
// TASK-001 records this as the residual risk: the limit bounds the input, it
// does not authenticate the sender.
func TestValidateAllowsFutureInsideSkew(t *testing.T) {
	b := validBatch()
	b.AgentTime = recvTime.Add(maxSkew)
	b.BootStartedAt = recvTime.Add(maxSkew)
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil at exactly recv+skew", err)
	}
}

func TestValidateAcceptsEmptyAgentVersion(t *testing.T) {
	b := validBatch()
	b.AgentVersion = ""
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil for optional agent_version", err)
	}
}

// A TASK-002 Agent adds a "samples" field to this same schema version. This
// build must ignore it rather than reject the batch (ADR-001 D3 "스키마").
func TestDecodeIgnoresUnknownSamplesField(t *testing.T) {
	raw := `{"schema_version":1,"agent_id":"master-1","boot_id":"` + strings.Repeat("4f0c2a1b", 4) +
		`","seq":7,"boot_started_at":"2026-11-11T03:00:00Z","agent_time":"2026-11-11T03:00:05Z",` +
		`"samples":[{"name":"cpu","value":1}],"future_field":"x"}`
	var b Batch
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("Unmarshal() = %v, want nil", err)
	}
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if b.Seq != 7 {
		t.Fatalf("Seq = %d, want 7", b.Seq)
	}
}

// A sample-less batch must not carry a "samples" key at all (TASK-001
// "Heartbeat"); the compatibility rule reads a missing key as zero samples.
func TestEncodeOmitsSamplesKey(t *testing.T) {
	out, err := json.Marshal(validBatch())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if strings.Contains(string(out), "samples") {
		t.Fatalf("encoded batch contains a samples key: %s", out)
	}
}

func TestEncodeOmitsEmptyAgentVersion(t *testing.T) {
	b := validBatch()
	b.AgentVersion = ""
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if strings.Contains(string(out), "agent_version") {
		t.Fatalf("encoded batch contains agent_version: %s", out)
	}
}

func TestNewBootID(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id, err := NewBootID()
		if err != nil {
			t.Fatalf("NewBootID() = %v", err)
		}
		if !ValidBootID(id) {
			t.Fatalf("NewBootID() = %q, not 32 lowercase hex", id)
		}
		if seen[id] {
			t.Fatalf("NewBootID() repeated %q", id)
		}
		seen[id] = true
	}
}

func TestValidAgentIDBoundaries(t *testing.T) {
	if !ValidAgentID(strings.Repeat("a", 253)) {
		t.Error("253 characters must be valid")
	}
	if ValidAgentID(strings.Repeat("a", 254)) {
		t.Error("254 characters must be invalid")
	}
	if !ValidAgentID("node-1.example.com") {
		t.Error("dots and dashes must be valid")
	}
}

func TestValidAgentVersionBoundaries(t *testing.T) {
	if !ValidAgentVersion(strings.Repeat("v", 64)) {
		t.Error("64 characters must be valid")
	}
	if ValidAgentVersion(strings.Repeat("v", 65)) {
		t.Error("65 characters must be invalid")
	}
	if !ValidAgentVersion("sha-1a2b3c4_x+y.z") {
		t.Error("allowed punctuation must be valid")
	}
}
