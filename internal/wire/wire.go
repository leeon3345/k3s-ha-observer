// Package wire holds the Agent -> Hub transport contract: the batch type, its
// validation rules and the schema version. Both binaries use this package so
// the two sides cannot drift apart (TASK-001 "패키지 구조와 이유").
package wire

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// SchemaVersion is the only schema version this build accepts. Within one
// version new fields may be added and unknown fields are ignored
// (ADR-001 D3 "스키마").
const SchemaVersion = 1

// Path is the receive endpoint. ADR-001 D3 makes the transmission itself the
// heartbeat, so a sample-less batch arrives here too rather than on a
// dedicated heartbeat path. The Agent builds its request URL from this and the
// Hub routes it, so the path is part of the transport contract and lives here
// rather than on either side (ADR-001 D1·D2, TASK-003 Scope 3).
const Path = "/v1/batches"

// Limits on the free-form strings an Agent sends. Hub /diag echoes them, so
// they are bounded here (TASK-001 "Security Considerations").
const (
	MaxAgentIDLen      = 253
	MaxAgentVersionLen = 64
	BootIDLen          = 32 // 16 random bytes as lowercase hex
)

// Batch is one POST /v1/batches body. A batch without samples is a heartbeat:
// ADR-001 D3 makes the transmission itself the heartbeat, so there is no
// separate heartbeat path. TASK-002 adds a "samples" field to this same
// schema version; a missing or empty "samples" means zero samples.
type Batch struct {
	SchemaVersion int       `json:"schema_version"`
	AgentID       string    `json:"agent_id"`
	BootID        string    `json:"boot_id"`
	Seq           uint64    `json:"seq"`
	BootStartedAt time.Time `json:"boot_started_at"`
	AgentTime     time.Time `json:"agent_time"`
	AgentVersion  string    `json:"agent_version,omitempty"`
}

// Result tells the Agent whether the accepted batch changed the current state.
// HTTP 200 means accepted; it does not mean applied (TASK-001 "응답 의미").
// The Hub writes it and the Agent reads it, so it belongs to the contract
// rather than to the receive path (TASK-003 Scope 3).
type Result string

const (
	ResultApplied   Result = "applied"
	ResultStaleSeq  Result = "stale_seq"
	ResultStaleBoot Result = "stale_boot"
)

// Rejection reasons. These are returned to the Agent as {"error":"<reason>"}
// with status 400 and are recorded by the Hub.
const (
	ReasonUnsupportedSchemaVersion = "unsupported_schema_version"
	ReasonInvalidAgentID           = "invalid_agent_id"
	ReasonInvalidBootID            = "invalid_boot_id"
	ReasonInvalidSeq               = "invalid_seq"
	ReasonMissingBootStartedAt     = "missing_boot_started_at"
	ReasonMissingAgentTime         = "missing_agent_time"
	ReasonBootStartedAtAfterAgent  = "boot_started_at_after_agent_time"
	ReasonBootStartedAtInFuture    = "boot_started_at_in_future"
	ReasonAgentTimeInFuture        = "agent_time_in_future"
	ReasonInvalidAgentVersion      = "invalid_agent_version"
)

// ValidationError reports a known input error. ADR-001 D1 limits permanent
// rejection (4xx) to exactly these: errors returned by decoding and
// validation code.
type ValidationError struct {
	Reason string
}

func (e *ValidationError) Error() string { return e.Reason }

func invalid(reason string) error { return &ValidationError{Reason: reason} }

// Validate checks the batch against the field rules in TASK-001 "Heartbeat".
// recvTime is the Hub clock at receipt and maxSkew is how far into the future
// an Agent clock may be; both future-time limits are bounds on the input range
// only and are not sender authentication (TASK-001 "남는 위험").
func (b *Batch) Validate(recvTime time.Time, maxSkew time.Duration) error {
	if b.SchemaVersion != SchemaVersion {
		return invalid(ReasonUnsupportedSchemaVersion)
	}
	if !ValidAgentID(b.AgentID) {
		return invalid(ReasonInvalidAgentID)
	}
	if !ValidBootID(b.BootID) {
		return invalid(ReasonInvalidBootID)
	}
	if b.Seq == 0 {
		return invalid(ReasonInvalidSeq)
	}
	if b.BootStartedAt.IsZero() {
		return invalid(ReasonMissingBootStartedAt)
	}
	if b.AgentTime.IsZero() {
		return invalid(ReasonMissingAgentTime)
	}
	if b.BootStartedAt.After(b.AgentTime) {
		return invalid(ReasonBootStartedAtAfterAgent)
	}
	limit := recvTime.Add(maxSkew)
	if b.AgentTime.After(limit) {
		return invalid(ReasonAgentTimeInFuture)
	}
	if b.BootStartedAt.After(limit) {
		return invalid(ReasonBootStartedAtInFuture)
	}
	if !ValidAgentVersion(b.AgentVersion) {
		return invalid(ReasonInvalidAgentVersion)
	}
	return nil
}

// ValidAgentID reports whether s is a usable agent_id. agent_id is the node
// name (ADR-001 D3), so the rule is the node name character set: lowercase
// letters, digits, '-' and '.', 1..253 characters.
func ValidAgentID(s string) bool {
	if s == "" || len(s) > MaxAgentIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '.':
		default:
			return false
		}
	}
	return true
}

// ValidBootID reports whether s is exactly BootIDLen lowercase hex digits.
func ValidBootID(s string) bool {
	if len(s) != BootIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// ValidAgentVersion reports whether s is an acceptable agent_version. The
// field is optional, so the empty string is valid.
func ValidAgentVersion(s string) bool {
	if len(s) > MaxAgentVersionLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == '+' || c == '-':
		default:
			return false
		}
	}
	return true
}

// NewBootID returns a fresh boot_id: 16 bytes from crypto/rand as lowercase
// hex. A new one is generated on every process start (ADR-001 D3).
func NewBootID() (string, error) {
	var buf [BootIDLen / 2]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
