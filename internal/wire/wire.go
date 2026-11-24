// Package wire holds the Agent -> Hub transport contract: the batch type, the
// Hub response type, their validation rules and the schema version. Both
// binaries use this package so the two sides cannot drift apart
// (TASK-001 "패키지 구조와 이유").
//
// The contract is split over five files: this one holds the batch envelope and
// the shared validators, metrics.go the metric samples, probe.go the probe
// results, response.go the Hub response and the probe target list, and
// flows.go the conntrack collector's flow batch (TASK-014).
package wire

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// SchemaVersion is the only schema version this build accepts. Within one
// version new fields may be added and unknown fields are ignored
// (ADR-001 D3 "스키마"). TASK-004 adds the metric, probe and late-batch fields
// below under this same version: every one of them is optional and a missing
// field reads as 0 or empty, which is how an older Agent's batch is read
// (ADR-006 D1, TASK-004 Q1).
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
	MaxAgentIDLen        = 253
	MaxAgentVersionLen   = 64
	BootIDLen            = 32 // 16 random bytes as lowercase hex
	MaxTargetsVersionLen = 64
	MaxTargetIDLen       = 253
	MaxNamespaceLen      = 63
	MaxNameLen           = 253
	MaxPodUIDLen         = 64
	MaxInterfaceNameLen  = 15 // Linux IFNAMSIZ - 1
)

// Counts one batch may carry. The Hub decodes before it validates, so these
// bound the work done per batch, not the body size; the body size limit stays
// OBSERVER_MAX_BODY_BYTES (TASK-004 Scope 2).
const (
	MaxMetricsPerBatch = 1000
	MaxProbesPerBatch  = 200
)

// Batch is one POST /v1/batches body. A batch without samples is a heartbeat:
// ADR-001 D3 makes the transmission itself the heartbeat, so there is no
// separate heartbeat path.
//
// Every field after AgentVersion is optional (TASK-004 Scope 1). A batch that
// carries none of them is the TASK-001 heartbeat and stays valid.
type Batch struct {
	SchemaVersion int       `json:"schema_version"`
	AgentID       string    `json:"agent_id"`
	BootID        string    `json:"boot_id"`
	Seq           uint64    `json:"seq"`
	BootStartedAt time.Time `json:"boot_started_at"`
	AgentTime     time.Time `json:"agent_time"`
	AgentVersion  string    `json:"agent_version,omitempty"`

	// Attempt is the send attempt number, 1 for the first. ADR-006 D1 records
	// it and deliberately does not judge on it: a batch resent right after a
	// transient error is not a late batch.
	Attempt int `json:"attempt,omitempty"`
	// QueueWaitMS is how long this batch sat in the Agent ring buffer before
	// this attempt, measured on the Agent monotonic clock. It is the only
	// field ADR-006 D1 judges a late batch by, so no cross-node clock
	// comparison enters that decision. TASK-002 fills it.
	QueueWaitMS int64 `json:"queue_wait_ms,omitempty"`
	// TargetsVersion is the version of the probe target list this Agent holds.
	// Empty means it has never received one (ADR-002 D5).
	TargetsVersion string `json:"targets_version,omitempty"`

	// Metrics are this interval's metric samples (ADR-003 D1). MetricsError is
	// set instead when collection failed; the batch is still sent so the
	// heartbeat survives, and the Hub records an observer error rather than a
	// healthy target (ADR-003 D5).
	Metrics      []MetricSample `json:"metrics,omitempty"`
	MetricsError *MetricsError  `json:"metrics_error,omitempty"`
	// DroppedMetrics counts samples the Agent left out of this batch to stay
	// under its size limit (TASK-002). It is not a Hub-side exclusion: that is
	// reported back in Response.Excluded.
	DroppedMetrics int `json:"dropped_metrics,omitempty"`

	// Probes are this round's probe results (ADR-002 D1). ProbeStatus is
	// ProbeStatusNoTargets when the Agent has never received a target list and
	// therefore probed nothing (ADR-002 D5).
	Probes      []ProbeResult `json:"probes,omitempty"`
	ProbeStatus string        `json:"probe_status,omitempty"`
}

// Rejection reasons. These are returned to the Agent as {"error":"<reason>"}
// with status 400 and are recorded by the Hub.
const (
	ReasonUnsupportedSchemaVersion = "unsupported_schema_version"
	ReasonInvalidAgentID           = "invalid_agent_id"
	ReasonInvalidBootID            = "invalid_boot_id"
	ReasonInvalidSeq               = "invalid_seq"
	ReasonMissingBootStartedAt     = "missing_boot_started_at"
	ReasonMissingAgentTime         = "missing_agent_time"
	ReasonBootStartedAtInFuture    = "boot_started_at_in_future"
	ReasonAgentTimeInFuture        = "agent_time_in_future"
	ReasonInvalidAgentVersion      = "invalid_agent_version"

	ReasonInvalidAttempt        = "invalid_attempt"
	ReasonInvalidQueueWait      = "invalid_queue_wait_ms"
	ReasonInvalidTargetsVersion = "invalid_targets_version"
	ReasonInvalidDroppedMetrics = "invalid_dropped_metrics"

	ReasonTooManyMetrics            = "too_many_metrics"
	ReasonInvalidMetricTargetKind   = "invalid_metric_target_kind"
	ReasonInvalidMetricTarget       = "invalid_metric_target"
	ReasonInvalidMetricInterface    = "invalid_metric_interface"
	ReasonInvalidMetricName         = "invalid_metric_name"
	ReasonInvalidMetricValue        = "invalid_metric_value"
	ReasonMissingMetricObservedAt   = "missing_metric_observed_at"
	ReasonMetricObservedAtInFuture  = "metric_observed_at_in_future"
	ReasonInvalidMetricsErrorKind   = "invalid_metrics_error_kind"
	ReasonInvalidMetricsErrorDetail = "invalid_metrics_error_detail"

	ReasonTooManyProbes           = "too_many_probes"
	ReasonInvalidProbeTargetID    = "invalid_probe_target_id"
	ReasonInvalidProbeKind        = "invalid_probe_kind"
	ReasonInvalidProbeOutcome     = "invalid_probe_outcome"
	ReasonMissingProbeObservedAt  = "missing_probe_observed_at"
	ReasonProbeObservedAtInFuture = "probe_observed_at_in_future"
	ReasonInvalidProbeTiming      = "invalid_probe_timing"
	ReasonInvalidProbeHTTPStatus  = "invalid_probe_http_status"
	ReasonInvalidProbeStatus      = "invalid_probe_status"
)

// ValidationError reports a known input error. ADR-001 D1 limits permanent
// rejection (4xx) to exactly these: errors returned by decoding and
// validation code.
type ValidationError struct {
	Reason string
}

func (e *ValidationError) Error() string { return e.Reason }

func invalid(reason string) error { return &ValidationError{Reason: reason} }

// Validate checks the batch against the field rules in TASK-001 "Heartbeat"
// and TASK-004 Scope 2.
//
// recvTime is the Hub clock at receipt and maxSkew is how far into the future
// an Agent clock may be. Both future-time limits are bounds on the input range
// only and are not sender authentication (TASK-001 "남는 위험"). ADR-005 D5
// makes maxSkew a garbage-value defence rather than a clock check, so the
// default is an hour: a rejected batch is not a heartbeat, and a clock problem
// alone must not make a live node Unreachable.
func (b *Batch) Validate(recvTime time.Time, maxSkew time.Duration) error {
	limit, err := validateEnvelope(envelope{
		schemaVersion: b.SchemaVersion,
		agentID:       b.AgentID,
		bootID:        b.BootID,
		seq:           b.Seq,
		bootStartedAt: b.BootStartedAt,
		agentTime:     b.AgentTime,
		agentVersion:  b.AgentVersion,
	}, recvTime, maxSkew)
	if err != nil {
		return err
	}
	if b.Attempt < 0 {
		return invalid(ReasonInvalidAttempt)
	}
	if b.QueueWaitMS < 0 {
		return invalid(ReasonInvalidQueueWait)
	}
	if !ValidTargetsVersion(b.TargetsVersion) {
		return invalid(ReasonInvalidTargetsVersion)
	}
	if b.DroppedMetrics < 0 {
		return invalid(ReasonInvalidDroppedMetrics)
	}
	if len(b.Metrics) > MaxMetricsPerBatch {
		return invalid(ReasonTooManyMetrics)
	}
	for i := range b.Metrics {
		if err := b.Metrics[i].validate(limit); err != nil {
			return err
		}
	}
	if b.MetricsError != nil {
		if err := b.MetricsError.validate(); err != nil {
			return err
		}
	}
	if len(b.Probes) > MaxProbesPerBatch {
		return invalid(ReasonTooManyProbes)
	}
	for i := range b.Probes {
		if err := b.Probes[i].validate(limit); err != nil {
			return err
		}
	}
	if !validProbeStatus(b.ProbeStatus) {
		return invalid(ReasonInvalidProbeStatus)
	}
	return nil
}

// envelope is what a batch and a flow batch have in common: the identity of
// the sender and the clocks (ADR-001 D3). Both validate it through one
// function so the two cannot drift apart (TASK-014 Scope 2).
type envelope struct {
	schemaVersion int
	agentID       string
	bootID        string
	seq           uint64
	bootStartedAt time.Time
	agentTime     time.Time
	agentVersion  string
}

// validateEnvelope applies the envelope rules in the order TASK-001 fixed and
// returns the latest observed_at the rest of the body may carry.
func validateEnvelope(e envelope, recvTime time.Time, maxSkew time.Duration) (time.Time, error) {
	if e.schemaVersion != SchemaVersion {
		return time.Time{}, invalid(ReasonUnsupportedSchemaVersion)
	}
	if !ValidAgentID(e.agentID) {
		return time.Time{}, invalid(ReasonInvalidAgentID)
	}
	if !ValidBootID(e.bootID) {
		return time.Time{}, invalid(ReasonInvalidBootID)
	}
	if e.seq == 0 {
		return time.Time{}, invalid(ReasonInvalidSeq)
	}
	if e.bootStartedAt.IsZero() {
		return time.Time{}, invalid(ReasonMissingBootStartedAt)
	}
	if e.agentTime.IsZero() {
		return time.Time{}, invalid(ReasonMissingAgentTime)
	}
	// boot_started_at after agent_time is no longer a rejection: the Agent
	// clock stepped backwards while it was running, which ADR-005 D5 records
	// as a clock jump instead. ClockWentBackward reports it so the Hub can
	// count it.
	limit := recvTime.Add(maxSkew)
	if e.agentTime.After(limit) {
		return time.Time{}, invalid(ReasonAgentTimeInFuture)
	}
	if e.bootStartedAt.After(limit) {
		return time.Time{}, invalid(ReasonBootStartedAtInFuture)
	}
	if !ValidAgentVersion(e.agentVersion) {
		return time.Time{}, invalid(ReasonInvalidAgentVersion)
	}
	return limit, nil
}

// ClockWentBackward reports whether boot_started_at is after agent_time, which
// means the Agent clock stepped backwards while the process was running.
// TASK-001 rejected such a batch with 400; ADR-005 D5 accepts it and records a
// clock jump instead, so the Hub calls this after a successful Validate and
// counts it (TASK-004 Scope 4).
func (b *Batch) ClockWentBackward() bool {
	return b.BootStartedAt.After(b.AgentTime)
}

// ValidAgentID reports whether s is a usable agent_id. agent_id is the node
// name (ADR-001 D3), so the rule is the node name character set: lowercase
// letters, digits, '-' and '.', 1..253 characters.
func ValidAgentID(s string) bool {
	return validName(s, MaxAgentIDLen)
}

// validName reports whether s is 1..max characters of lowercase letters,
// digits, '-' or '.'. It is the Kubernetes object name character set, used for
// agent_id and for the namespace, pod and container names a metric sample
// names (ADR-003 D4).
func validName(s string, max int) bool {
	if s == "" || len(s) > max {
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
	return validToken(s, MaxAgentVersionLen)
}

// ValidTargetsVersion reports whether s is an acceptable targets_version. The
// field is optional: empty means the Agent has never received a target list
// (ADR-002 D5). The Hub mints the value (TASK-007); this only bounds its
// length and character set, because /diag and the dashboard echo it.
func ValidTargetsVersion(s string) bool {
	return validToken(s, MaxTargetsVersionLen)
}

// validToken reports whether s is at most max characters of letters, digits,
// '.', '_', '+' or '-'. The empty string is allowed: every field using it is
// optional.
func validToken(s string, max int) bool {
	if len(s) > max {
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

// ValidTargetID reports whether s is a usable probe target ID. The Hub builds
// the value (TASK-007) and TASK-008 keys stored probe results by
// (agent_id, target_id, kind), so the ID is treated as opaque here: this only
// bounds its length and character set. ':' and '/' are allowed so a
// namespace/service:port form fits.
func ValidTargetID(s string) bool {
	if s == "" || len(s) > MaxTargetIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '.' || c == '_' || c == ':' || c == '/':
		default:
			return false
		}
	}
	return true
}

// ValidPodUID reports whether s looks like a Kubernetes object UID: lowercase
// hex digits and '-', 1..64 characters. Pods are identified by UID because an
// IP can be reused (ADR-002 D2).
func ValidPodUID(s string) bool {
	if s == "" || len(s) > MaxPodUIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		case c == '-':
		default:
			return false
		}
	}
	return true
}

// ValidInterfaceName reports whether s is a usable network interface name
// (for example "enp0s1" or "flannel.1"), 1..15 characters.
func ValidInterfaceName(s string) bool {
	if s == "" || len(s) > MaxInterfaceNameLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '.' || c == '_' || c == ':' || c == '@':
		default:
			return false
		}
	}
	return true
}

// printableASCII reports whether s holds only printable ASCII, so a string the
// Hub echoes on /diag or into a log line cannot carry control characters.
func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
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
