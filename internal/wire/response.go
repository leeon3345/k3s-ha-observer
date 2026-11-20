package wire

// Result tells the Agent what the Hub did with the batch it accepted.
// HTTP 200 means accepted; it does not mean applied (TASK-001 "응답 의미").
// All four values come with 200 and the Agent acks every one of them
// (ADR-001 D3, ADR-007 D3-1). The Hub writes it and the Agent reads it, so it
// belongs to the contract rather than to the receive path (TASK-003 Scope 3).
type Result string

const (
	// ResultApplied is ADR-007 D3-1's AcceptedVolatile: taken into the
	// in-memory store, which is not the same as written to the database.
	ResultApplied Result = "applied"
	// ResultDuplicate is ADR-007 D3-1's Duplicate: the key
	// (agent_id, boot_id, seq) is already there. TASK-008 decides when that
	// holds; until then the receive path never returns this value
	// (TASK-004 Scope 3 "경계").
	ResultDuplicate Result = "duplicate"
	// ResultStaleSeq and ResultStaleBoot are received but not reflected in
	// the current state (ADR-001 D3, ADR-006 D1).
	ResultStaleSeq  Result = "stale_seq"
	ResultStaleBoot Result = "stale_boot"
)

// Known reports whether r is one of the four defined results. The Agent keeps
// only known values so an unexpected body cannot put an arbitrary string on
// its diagnostic API.
func (r Result) Known() bool {
	switch r {
	case ResultApplied, ResultDuplicate, ResultStaleSeq, ResultStaleBoot:
		return true
	default:
		return false
	}
}

// Excluded reports samples the Hub itself left out of the batch it accepted,
// which is ADR-007 D3-1's "AcceptedVolatile + 제외 개수·사유". Count 0 with an
// empty reason means nothing was excluded. It is not the Agent's own
// Batch.DroppedMetrics, which is counted before sending.
type Excluded struct {
	Count  int    `json:"count"`
	Reason string `json:"reason"`
}

// ExcludedReasonSeriesLimit is the only exclusion reason so far: the
// in-memory time-series cap (ADR-007 D3-1). TASK-008 sets it; the receive path
// does not yet exclude anything.
const ExcludedReasonSeriesLimit = "series_limit"

// Response is the HTTP 200 body of POST /v1/batches. One shape covers all four
// results, so the Agent parses one thing (TASK-004 Scope 3). Rejections keep
// their own {"error":"<code>"} body with a 4xx or 503 status.
//
// None of the four members is omitted when empty: the Agent reads a fixed
// shape, and "targets": null is the normal answer, meaning the Hub has nothing
// newer than the version the Agent sent.
type Response struct {
	Result   Result   `json:"result"`
	Excluded Excluded `json:"excluded"`
	// TargetsVersion is the Hub's current probe target list version. Targets
	// carries the list itself only when it differs from the version the batch
	// reported, so the steady state is a version string and nothing else
	// (ADR-002 D5). The Hub never connects to an Agent (ADR-004 D2), which is
	// why the list travels on this response.
	TargetsVersion string   `json:"targets_version"`
	Targets        []Target `json:"targets"`
}

// Probe methods, chosen from the readinessProbe definition behind the Service
// (ADR-002 D2).
const (
	ProbeMethodGRPC = "grpc"
	ProbeMethodHTTP = "http"
	ProbeMethodTCP  = "tcp"
)

// Target is one probe target: a Service address, never a DNS name, so a
// CoreDNS failure stays separable from a target failure (ADR-002 D2).
//
// The Hub builds the list (TASK-007) and the Agent probes it (TASK-006). The
// Agent does not validate it: it comes from the Hub, over the connection the
// Agent itself opened, and the Hub built it from the Kubernetes API.
type Target struct {
	// ID is what a ProbeResult names. TASK-008 keys stored results on it.
	ID        string `json:"id"`
	Namespace string `json:"namespace"`
	// Service is the representative ClusterIP Service. MergedServices names
	// the Services folded into this one target because they share a selector
	// and targetPort, so one Pod set cannot open two Incidents
	// (ADR-002 D2, for example frontend and frontend-external).
	Service        string   `json:"service"`
	MergedServices []string `json:"merged_services,omitempty"`
	ClusterIP      string   `json:"cluster_ip"`
	Port           int      `json:"port"`
	// Method is grpc, http or tcp. HTTPPath and HTTPHeaders mirror the
	// readinessProbe for an http target and are empty otherwise.
	Method      string       `json:"probe_method"`
	HTTPPath    string       `json:"http_path,omitempty"`
	HTTPHeaders []HTTPHeader `json:"http_headers,omitempty"`
	// Business marks the one target that also gets the read-only business
	// call, GET / on the frontend (ADR-002 D1·D8).
	Business bool `json:"business,omitempty"`
	// Pods is the Pod list behind the target: present (not terminating, has
	// an IP), Ready or not, identified by UID because an IP can be reused.
	// Per-Pod probing is only an aid where a Service has more than one
	// replica; the verdict is made on the Service address (ADR-002 D2).
	Pods []TargetPod `json:"pods,omitempty"`
}

// HTTPHeader is one header the health or business call sends. A list keeps
// the order and allows a repeated name, which a map would not.
type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// TargetPod is one Pod behind a target.
type TargetPod struct {
	UID string `json:"uid"`
	IP  string `json:"ip"`
}
