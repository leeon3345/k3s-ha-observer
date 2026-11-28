package api

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// This file is the response schema of the read-only query API (ADR-009 D8).
// The dashboard JavaScript reads exactly these field names, and TASK-012
// converts the engine's views and the store into these types, so a field is
// renamed here and in internal/api/static/app.js together or not at all.
//
// Conventions that hold for every type below:
//   - Times are RFC 3339 UTC. A time that does not apply (an incident that is
//     still open has no closed_at) is left out rather than written as the zero
//     time, so a client never has to recognise "0001-01-01".
//   - Percentages are 0-100 with a _pct suffix, durations are milliseconds
//     with an _ms suffix. A value the observer does not have (no limit set,
//     no sample yet) is JSON null, never 0: 0 would read as "idle".
//   - State, severity, kind and cause values are the engine's strings. The
//     api package does not interpret them beyond the severity order used to
//     sort incidents; a value it does not know is passed through and the
//     dashboard shows it verbatim.

// Node and service states. The engine reports a node as healthy, suspected or
// unreachable (ADR-005) and a service as up, suspected or down (ADR-006).
// "warn" is not an engine state: a service that is up but has an open warn
// incident (latency, error rate, resource) is reported as warn by TASK-012.
// "unknown" is for a target the observer has no verdict on yet, for example
// during the restart grace period (ADR-007 D5).
const (
	StateHealthy     = "healthy"
	StateUnreachable = "unreachable"
	StateUp          = "up"
	StateWarn        = "warn"
	StateSuspected   = "suspected"
	StateDown        = "down"
	StateUnknown     = "unknown"
)

// Node is one cluster node as the Heartbeat sees it (ADR-005) with the
// resource ratios the Agent on that node reports (ADR-009 D4 "노드 띠").
type Node struct {
	Name string `json:"name"`
	// State is healthy, suspected, unreachable or unknown.
	State string `json:"state"`
	// Cause is the node classification while it is not healthy
	// (node_failure_suspected, agent_fault, unknown).
	Cause string `json:"cause,omitempty"`
	// LastHeartbeatAt is when the Hub last received this node's Agent
	// heartbeat (Hub clock).
	LastHeartbeatAt time.Time `json:"last_heartbeat_at,omitzero"`
	CPUPct          *float64  `json:"cpu_pct"`
	MemPct          *float64  `json:"mem_pct"`
	DiskPct         *float64  `json:"disk_pct"`
	// NetRxBytesPerS and NetTxBytesPerS are the node's network receive and
	// transmit rates, the difference of two cumulative counters over the time
	// between them (ADR-003 D1, TASK-012 Scope 5). They are null until two
	// samples exist and across a counter reset, never 0 for "unknown".
	NetRxBytesPerS *float64 `json:"net_rx_bytes_per_s"`
	NetTxBytesPerS *float64 `json:"net_tx_bytes_per_s"`
	// ClockWarning is set when this node's clock disagrees with the Hub's
	// beyond the ADR-005 D5 limit, so its chart x axis is offset.
	ClockWarning bool `json:"clock_warning,omitempty"`
	// IncidentID is the open incident for this node, if any.
	IncidentID string `json:"incident_id,omitempty"`
}

// Service is one observed service (ADR-009 D4 "서비스 카드").
type Service struct {
	Name string `json:"name"`
	// State is up, warn, suspected, down or unknown.
	State string `json:"state"`
	// Cause is the ADR-006 D3 classification of the open incident, for
	// example process_stopped_or_no_backend or dependency_suspected. A
	// path_suspected:<hop> value carries its hop after the colon.
	Cause string `json:"cause,omitempty"`
	// Since is when the service entered its current state.
	Since time.Time `json:"since,omitzero"`
	// ResponseMS is the latest probe response time (p95 over the judgment
	// window). ErrorRatePct is the error rate over the last minute.
	ResponseMS   *float64 `json:"response_ms"`
	ErrorRatePct *float64 `json:"error_rate_1m_pct"`
	// CPUPct and MemPct are the ratio against the container limit
	// (ADR-006 D5). They are null when no limit is set; NoLimit says so.
	CPUPct  *float64 `json:"cpu_pct"`
	MemPct  *float64 `json:"mem_pct"`
	NoLimit bool     `json:"no_limit,omitempty"`
	// IncidentIDs are the open incidents whose target is this service.
	IncidentIDs []string `json:"incident_ids,omitempty"`
}

// Observer is the observer's own health (ADR-009 D4 "관측자 상태"). Anything
// set here is a problem with the observer, not with a target, and the
// dashboard shows it in the observer colour (blue).
type Observer struct {
	// RestartGrace is true while the Hub is inside the ADR-007 D5 grace
	// period after a restart; GraceRemainingS is how long is left.
	RestartGrace    bool `json:"restart_grace"`
	GraceRemainingS int  `json:"grace_remaining_s,omitempty"`
	// StoreLagging is the ADR-007 "storage degraded" state: the database
	// write is behind, detection and the dashboard are not.
	StoreLagging bool `json:"store_lagging"`
	// Storage is the state of the database behind the history (ADR-007 U1,
	// TASK-015): ok, degraded (writes are failing or late) or disabled (no
	// database is configured, memory only). StoreLagging is true for the last
	// two.
	Storage string `json:"storage,omitempty"`
	// K8sLagging is set when the Kubernetes cache is stale (ADR-004).
	K8sLagging bool `json:"k8s_lagging"`
	// ClockWarnings are the nodes whose clock is off (ADR-005 D5).
	ClockWarnings []string `json:"clock_warnings,omitempty"`
	// Notes are extra one-line explanations for the operator.
	Notes []string `json:"notes,omitempty"`
}

// Incident severities, in the engine's words. The api orders incidents by
// severity, so these four are the only values it ranks.
const (
	SeverityWarn        = "warn"
	SeveritySuspected   = "suspected"
	SeverityDown        = "down"
	SeverityUnreachable = "unreachable"
)

func severityRank(s string) int {
	switch s {
	case SeverityWarn:
		return 1
	case SeveritySuspected:
		return 2
	case SeverityDown, SeverityUnreachable:
		return 3
	}
	return 0
}

// Incident is one open or recently closed incident (ADR-006 D6).
type Incident struct {
	ID string `json:"id"`
	// Kind is availability, latency, dependency, resource_cpu, resource_mem
	// or node; Target is the service, container or node it is about.
	Kind   string `json:"kind"`
	Target string `json:"target"`
	// Open is false once the incident has closed.
	Open bool `json:"open"`
	// Severity is the current step, MaxSeverity the worst it reached.
	Severity    string `json:"severity"`
	MaxSeverity string `json:"max_severity,omitempty"`
	// Class is the cause classification (ADR-006 D3).
	Class string `json:"class,omitempty"`
	// OpenedAt is when the rule fired and FirstSignalAt the first abnormal
	// observation behind it. RecoveredAt is the first normal result and
	// ClosedAt the confirmation that closed it (ADR-006 D6).
	OpenedAt      time.Time `json:"opened_at"`
	FirstSignalAt time.Time `json:"first_signal_at,omitzero"`
	RecoveredAt   time.Time `json:"recovered_at,omitzero"`
	ClosedAt      time.Time `json:"closed_at,omitzero"`
	// Recurrence marks a reopen shortly after the previous close.
	Recurrence bool `json:"recurrence,omitempty"`
	// NodeIncidentID links a service incident to the node incident offered
	// as its cause; AffectedServices is the reverse, on the node incident.
	// The dashboard nests the former under the latter (ADR-006 D7).
	NodeIncidentID   string   `json:"node_incident_id,omitempty"`
	AffectedServices []string `json:"affected_services,omitempty"`
	// DependencyOf lists the services whose dependency incident this one
	// absorbed ("영향: frontend").
	DependencyOf []string `json:"dependency_of,omitempty"`
	// Evidence is what the incident was opened on: the rule, the threshold and
	// the value at that moment. It does not change afterwards (TASK-017). On a
	// record stored before TASK-017 it is whatever was last written there,
	// which for a closed incident is the recovery judgment.
	Evidence Evidence `json:"evidence"`
	// RecoveryEvidence is what the recovery was judged on, in the same shape.
	// Absent while the incident is open and on records stored before TASK-017.
	RecoveryEvidence *Evidence `json:"recovery_evidence,omitempty"`
	// Pending is set while some step of this incident is not yet written to
	// the database ("저장 대기", ADR-007 D3-3). The incident itself is real:
	// the verdict is the Hub's, only its record is late.
	Pending bool `json:"pending,omitempty"`
}

// Evidence is the judgment evidence of ADR-006 D6. Its JSON members are the
// engine's, so converting from the engine is a field copy.
type Evidence struct {
	Rule      string        `json:"rule"`
	Threshold string        `json:"threshold"`
	Actual    string        `json:"actual"`
	Points    []PointResult `json:"points,omitempty"`
	ResultAt  time.Time     `json:"result_at,omitzero"`
	K8s       []string      `json:"k8s,omitempty"`
	Note      string        `json:"note,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
}

// PointResult is one Agent's contribution to a judgment.
type PointResult struct {
	Agent   string    `json:"agent"`
	Outcome string    `json:"outcome"`
	Streak  int       `json:"streak"`
	ValueMS float64   `json:"value_ms,omitempty"`
	At      time.Time `json:"at,omitzero"`
}

// Point is one sample of a time series. It is written as the two-element
// array [unix_milliseconds, value] instead of an object: a 15 minute series
// at 5 second resolution is 180 points, and the array form is about half the
// bytes of {"t":...,"v":...} on a response sent every 5 seconds.
type Point struct {
	T time.Time
	V float64
}

// MarshalJSON writes [unix_ms, value].
func (p Point) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]float64{float64(p.T.UnixMilli()), p.V})
}

// UnmarshalJSON reads [unix_ms, value]. It insists on exactly two elements:
// decoding into a Go array would silently drop a third.
func (p *Point) UnmarshalJSON(b []byte) error {
	var a []float64
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	if len(a) != 2 {
		return fmt.Errorf("a point has 2 elements, got %d", len(a))
	}
	p.T = time.UnixMilli(int64(a[0])).UTC()
	p.V = a[1]
	return nil
}

// Threshold is a horizontal reference line on a chart (ADR-009 D4 "임계값 선").
type Threshold struct {
	// Label is the text beside the line, for example "WARN 80%".
	Label string  `json:"label"`
	Value float64 `json:"value"`
	// Level is warn or down and picks the line colour.
	Level string `json:"level"`
}

// Series is one line of a chart.
type Series struct {
	// Name is the metric: cpu, memory, disk or response_ms.
	Name       string      `json:"name"`
	Unit       string      `json:"unit"`
	Points     []Point     `json:"points"`
	Thresholds []Threshold `json:"thresholds,omitempty"`
}

// Metrics is the recent time series of one target, from the Hub's memory
// (ADR-009 D8 "최근 15분"). Target is "node:<name>" or "service:<name>".
type Metrics struct {
	Target string   `json:"target"`
	Series []Series `json:"series"`
	// ClockWarning is set when the target's node clock is off, so the x axis
	// (the Agent's observed_at, ADR-009 D7) is offset from Hub time.
	ClockWarning bool `json:"clock_warning,omitempty"`
}

// TopologyNode is one service of the graph. State is the engine's verdict on
// the service, "" for a node the engine does not judge (the external entry).
// MetaOnly marks a workload that exists in the cluster metadata but has no
// observed Edge: it is drawn apart from the observed ones (ADR-011 D2
// "동적 갱신").
type TopologyNode struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	MetaOnly bool   `json:"meta_only,omitempty"`
}

// Edge states (ADR-011 D2, TASK-014 Scope 4). The Hub sets them from the
// conntrack dumps: gone when the connection entries have left the table,
// idle when they are there but nothing has happened for ten minutes.
const (
	EdgeActive = "active"
	EdgeIdle   = "idle"
	EdgeGone   = "gone"
)

// TopologyEdge is one caller-to-callee link. Source says where the edge is
// known from, "observed" (a connection was seen) or "probe" (only a probe
// reaches the target), as ADR-011 D3 requires.
//
// The first five fields are TASK-010's and keep their meaning. The rest are
// TASK-014's, all additive (ADR-001 D3): the observed signals (new
// connections in the last minute, open connections, attempts that got no
// answer) and the Probe result, which is a different measurement and is never
// folded into them (ADR-011 D3).
type TopologyEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Source string `json:"source"`
	// RTTMS is the Agent-side TCP connect RTT p95 from the node of the caller
	// to the target Service (ADR-011 D3 "능동 Probe"); it is not the RTT of the
	// calls the services made to each other. Nil when no Probe covers it.
	RTTMS      *float64  `json:"rtt_ms"`
	LastSeenAt time.Time `json:"last_seen_at,omitzero"`
	// LastActivityAt is the time of the last dump that showed activity on the
	// Edge: a new connection, an unanswered attempt, a state that is not steady
	// or an ESTABLISHED entry whose timeout was just reset (ADR-011 D2). It is
	// the very time the Edge's state is judged from: the Edge is idle when it is
	// more than ten minutes old. LastSeenAt moves with every dump that still
	// holds an entry, so it cannot tell a busy Edge from a quiet one; this can.
	// A service-name level value: no address, no port (TASK-014 AC6).
	LastActivityAt time.Time `json:"last_activity_at,omitzero"`

	// ViaService is the Service the caller went through, when it went through
	// one. The Edge itself is caller workload -> backend workload.
	ViaService string `json:"via_service,omitempty"`
	// Observer is true when the caller is part of the observer itself (an
	// Agent or a collector); the screen hides those Edges by default
	// (ADR-011 D6).
	Observer bool `json:"observer,omitempty"`
	// System is true when the caller is a Pod of an infrastructure Namespace
	// (kube-system) or the destination is the Kubernetes API Service. These
	// say nothing about the application, so the screen hides them by default
	// under a toggle of their own (TASK-016 Q5).
	System bool `json:"system,omitempty"`
	// State is EdgeActive, EdgeIdle or EdgeGone.
	State string `json:"state,omitempty"`
	// NewConns1m, ActiveConns and FailedAttempts1m are the "관측" signals:
	// connections first seen in the last minute, connections currently open
	// (TIME_WAIT and CLOSE entries are closed ones and not counted), and
	// attempts counted as unanswered in the last minute.
	NewConns1m       int `json:"new_conns_1m"`
	ActiveConns      int `json:"active_conns"`
	FailedAttempts1m int `json:"failed_attempts_1m"`
	// ProbeTimeout is true when the latest Probe from the caller's node to the
	// target Service timed out. It is the Probe's answer, not the observed
	// Edge's.
	ProbeTimeout bool `json:"probe_timeout,omitempty"`
}

// Topology is the service graph. CollectorsStopped names the nodes whose
// conntrack collector has gone quiet, so the screen can tell "no traffic on
// that node's Edges" from "that node is not reporting" (ADR-011 D2).
type Topology struct {
	Nodes             []TopologyNode `json:"nodes"`
	Edges             []TopologyEdge `json:"edges"`
	CollectorsStopped []string       `json:"collectors_stopped,omitempty"`
}

// Event is one K4 event of the evidence bundle (ADR-007 D3): a state
// transition, an incident step or an observer event.
type Event struct {
	At         time.Time `json:"at"`
	Type       string    `json:"type"`
	Kind       string    `json:"kind,omitempty"`
	Target     string    `json:"target,omitempty"`
	From       string    `json:"from,omitempty"`
	To         string    `json:"to,omitempty"`
	IncidentID string    `json:"incident_id,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// Gap marks a stretch of the requested range the bundle could not fill, for
// example because retention has dropped it (ADR-007 D4: "일부 구간이 없으면
// 실제 보존 시작·종료 시각과 누락을 표시한다").
type Gap struct {
	// Section is the part of the bundle that has the hole: incidents,
	// events or metrics.
	Section string    `json:"section"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Reason  string    `json:"reason"`
}

// Export is the evidence bundle body (ADR-007 D4). TASK-012 fills it from the
// database and the memory cache; this task only bounds and serves it.
type Export struct {
	HubInstanceID string         `json:"hub_instance_id,omitempty"`
	Nodes         []Node         `json:"nodes"`
	Services      []Service      `json:"services"`
	Incidents     []Incident     `json:"incidents"`
	Events        []Event        `json:"events"`
	Metrics       []Metrics      `json:"metrics"`
	Edges         []TopologyEdge `json:"edges"`
	Gaps          []Gap          `json:"gaps,omitempty"`
	Notes         []string       `json:"notes,omitempty"`
}

// The response envelopes below wrap the payload with the generation time the
// dashboard turns into "N초 전 갱신" (ADR-009 D3). The api sets
// GeneratedAt, so the data functions never do.

// NodeCounts is the "상단 요약" tally of nodes, computed from the same list
// /nodes returns so the summary cannot disagree with the strip under it.
type NodeCounts struct {
	Total       int `json:"total"`
	Healthy     int `json:"healthy"`
	Suspected   int `json:"suspected"`
	Unreachable int `json:"unreachable"`
	Unknown     int `json:"unknown"`
}

// ServiceCounts tallies services by state.
type ServiceCounts struct {
	Total     int `json:"total"`
	Up        int `json:"up"`
	Warn      int `json:"warn"`
	Suspected int `json:"suspected"`
	Down      int `json:"down"`
	Unknown   int `json:"unknown"`
}

// SummaryResponse is GET /api/v1/summary.
type SummaryResponse struct {
	GeneratedAt   time.Time     `json:"generated_at"`
	Cluster       string        `json:"cluster"`
	Nodes         NodeCounts    `json:"nodes"`
	Services      ServiceCounts `json:"services"`
	OpenIncidents int           `json:"open_incidents"`
	Observer      Observer      `json:"observer"`
}

// NodesResponse is GET /api/v1/nodes.
type NodesResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	Nodes       []Node    `json:"nodes"`
}

// ServicesResponse is GET /api/v1/services.
type ServicesResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	Services    []Service `json:"services"`
}

// IncidentsResponse is GET /api/v1/incidents. Open incidents come first,
// worst first; closed ones follow, newest first. Truncated is set when the
// list was cut at the api's incident limit.
type IncidentsResponse struct {
	GeneratedAt time.Time  `json:"generated_at"`
	Since       time.Time  `json:"since"`
	Incidents   []Incident `json:"incidents"`
	Truncated   bool       `json:"truncated,omitempty"`
}

// MetricsResponse is GET /api/v1/metrics.
type MetricsResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	Since       time.Time `json:"since"`
	Metrics
	Truncated bool `json:"truncated,omitempty"`
}

// TopologyResponse is GET /api/v1/topology.
type TopologyResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	Topology
}

// ExportResponse is GET /api/v1/export. GeneratedAt is the bundle's
// exported_at (ADR-007 D4).
type ExportResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	Since       time.Time `json:"since"`
	Until       time.Time `json:"until"`
	Export
}

// ErrorResponse is the body of every error the api writes.
type ErrorResponse struct {
	Error string `json:"error"`
}

// finite returns p, or nil if it points at NaN or an infinity. encoding/json
// refuses to encode those, which would turn one bad ratio from the engine
// into a 500 for the whole response.
func finite(p *float64) *float64 {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return nil
	}
	return p
}
