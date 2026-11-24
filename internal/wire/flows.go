package wire

import (
	"net/netip"
	"time"
)

// This file is the conntrack collector -> Hub contract (TASK-014 Scope 2,
// ADR-011 D1). The collector sends one flow summary per dump to
// POST /v1/flows. It is a separate path with its own state on the Hub: a flow
// batch is not a heartbeat (ADR-005 D1), and the collector and the main Agent
// of one node share an agent_id, so mixing them would let each one's boot
// replacement push the other out (ADR-011 D1).
//
// The schema version is the same as the Agent batch's: within one version only
// additions are made and unknown fields are ignored (ADR-001 D3).

// FlowsPath is the receive endpoint of flow batches. Like Path it is part of
// the transport contract, so the collector builds its request URL from it and
// the Hub routes it from the same constant.
const FlowsPath = "/v1/flows"

// Limits of one flow batch. The Hub decodes before it validates, so
// MaxFlowsPerBatch bounds the work per batch; MaxFlowBodyBytes is the request
// body limit the flows endpoint is meant to enforce. It is far above the
// Agent's OBSERVER_MAX_BODY_BYTES because a node's table is a few hundred
// entries (738 TCP entries on master-1, 2026-11-24), which a 64 KiB body cannot
// hold. A test pins that MaxFlowsPerBatch worst-case flows fit in it.
const (
	MaxFlowsPerBatch = 2000
	MaxFlowBodyBytes = 1 << 20
)

// FlowStateMax is the largest conntrack TCP state value (SYN_SENT2). The
// collector maps a state it does not know to 0 (none) rather than sending it.
const FlowStateMax = 9

// Flow status bits: the conntrack status bits (IPS_*) this project reads. The
// values are the kernel's, so the collector copies the bits it knows and
// masks off the rest. A bit outside FlowStatusMask is rejected.
const (
	FlowSeenReply uint32 = 1 << 1
	FlowAssured   uint32 = 1 << 2
	FlowConfirmed uint32 = 1 << 3
	FlowSrcNAT    uint32 = 1 << 4
	FlowDstNAT    uint32 = 1 << 5

	FlowStatusMask = FlowSeenReply | FlowAssured | FlowConfirmed | FlowSrcNAT | FlowDstNAT
)

// Flow is one connection of one node's conntrack table, as the collector saw
// it in one dump (ADR-011 D1 "흐름 요약"): both tuples in full, the TCP state,
// the status bits, the remaining timeout and the conntrack ID.
//
// The Hub identifies a connection by (node, collector boot_id, ID, tuples):
// the ID is only meaningful on its node and can be reused after the entry is
// gone (ADR-011 D2). The tuples are the whole identity of where the traffic
// went; what they mean (Pod, Service, infrastructure) is decided by the Hub.
type Flow struct {
	// ID is the kernel's conntrack ID. Zero is never a valid ID.
	ID uint32 `json:"id"`

	// Orig is the direction of the side that opened the connection; Reply is
	// the tuple the answers carry, after any NAT.
	OrigSrc    netip.Addr `json:"orig_src"`
	OrigSport  uint16     `json:"orig_sport"`
	OrigDst    netip.Addr `json:"orig_dst"`
	OrigDport  uint16     `json:"orig_dport"`
	ReplySrc   netip.Addr `json:"reply_src"`
	ReplySport uint16     `json:"reply_sport"`
	ReplyDst   netip.Addr `json:"reply_dst"`
	ReplyDport uint16     `json:"reply_dport"`

	// State is the conntrack TCP state number (0..FlowStateMax).
	State uint8 `json:"state"`
	// Status holds the FlowSeenReply.. bits.
	Status uint32 `json:"status,omitempty"`
	// TimeoutS is the remaining lifetime in seconds. The Hub reads recent
	// activity from it together with FlowBatch.EstablishedTimeoutS
	// (ADR-011 D2 "활성 판정").
	TimeoutS uint32 `json:"timeout_s,omitempty"`

	// New is true when this connection was not in the previous dump of the
	// same collector boot. The collector decides it, because only it holds
	// the previous dump (ADR-011 D3). It is never true in a baseline batch.
	New bool `json:"new,omitempty"`
	// Unanswered is true in the one batch where the collector counts this
	// connection as an attempt that got no answer: the same ID in two
	// consecutive dumps with no SEEN_REPLY, or gone without one (ADR-011 D3).
	// CLOSE is never an error signal and does not set it.
	Unanswered bool `json:"unanswered,omitempty"`
	// Gone marks an entry that is already out of the table and is reported
	// only because it vanished unanswered. It always comes with Unanswered, and
	// the Hub does not count it as an active connection.
	Gone bool `json:"gone,omitempty"`
}

// FlowBatch is one POST /v1/flows body: the table of one node at one dump.
// The envelope is the Agent batch's (same names, same rules), so a sender is
// identified the same way.
//
// A flow batch carries the whole filtered table, not a delta: an entry that is
// missing from the next batch is gone, which is how the Hub ends an Edge
// (ADR-011 D2 "동적 갱신").
type FlowBatch struct {
	SchemaVersion int       `json:"schema_version"`
	AgentID       string    `json:"agent_id"`
	BootID        string    `json:"boot_id"`
	Seq           uint64    `json:"seq"`
	BootStartedAt time.Time `json:"boot_started_at"`
	AgentTime     time.Time `json:"agent_time"`
	AgentVersion  string    `json:"agent_version,omitempty"`

	// Baseline is true for the first dump of a collector boot. Its flows are
	// not counted as new connections (ADR-011 D3), so none of them carries
	// New.
	Baseline bool `json:"baseline,omitempty"`
	// EstablishedTimeoutS is the collector's reading of
	// nf_conntrack_tcp_timeout_established at start, the largest remaining
	// timeout an ESTABLISHED entry shows. Zero means it could not be read.
	EstablishedTimeoutS uint32 `json:"established_timeout_s,omitempty"`
	// DroppedFlows counts entries the collector left out to stay under
	// MaxFlowsPerBatch. It is not a Hub-side exclusion.
	DroppedFlows int `json:"dropped_flows,omitempty"`

	Flows []Flow `json:"flows,omitempty"`
}

// FlowResponse is the HTTP 200 body of POST /v1/flows. Result is one of the
// four Result values; a flow batch has no probe targets to hand back, so
// nothing else is carried. Rejections keep the {"error":"<code>"} body.
type FlowResponse struct {
	Result Result `json:"result"`
}

// Flow rejection reasons, in the same {"error":"<reason>"} form as the
// batch's. The envelope reasons are the ones in wire.go.
const (
	ReasonInvalidDroppedFlows  = "invalid_dropped_flows"
	ReasonTooManyFlows         = "too_many_flows"
	ReasonInvalidFlowID        = "invalid_flow_id"
	ReasonInvalidFlowAddress   = "invalid_flow_address"
	ReasonInvalidFlowPort      = "invalid_flow_port"
	ReasonInvalidFlowState     = "invalid_flow_state"
	ReasonInvalidFlowStatus    = "invalid_flow_status"
	ReasonInvalidFlowMarks     = "invalid_flow_marks"
	ReasonBaselineWithNewFlows = "baseline_with_new_flows"
)

// Validate checks the flow batch against the envelope rules of Batch.Validate
// and the flow rules above. recvTime and maxSkew mean what they mean there.
func (b *FlowBatch) Validate(recvTime time.Time, maxSkew time.Duration) error {
	if _, err := validateEnvelope(envelope{
		schemaVersion: b.SchemaVersion,
		agentID:       b.AgentID,
		bootID:        b.BootID,
		seq:           b.Seq,
		bootStartedAt: b.BootStartedAt,
		agentTime:     b.AgentTime,
		agentVersion:  b.AgentVersion,
	}, recvTime, maxSkew); err != nil {
		return err
	}
	if b.DroppedFlows < 0 {
		return invalid(ReasonInvalidDroppedFlows)
	}
	if len(b.Flows) > MaxFlowsPerBatch {
		return invalid(ReasonTooManyFlows)
	}
	for i := range b.Flows {
		if err := b.Flows[i].validate(); err != nil {
			return err
		}
		if b.Baseline && b.Flows[i].New {
			return invalid(ReasonBaselineWithNewFlows)
		}
	}
	return nil
}

// validAddr reports whether a is an address a tuple may carry: valid, not an
// IPv4-mapped IPv6 form, no zone. Whether it is a Pod or a node is the Hub's
// question, not the contract's.
func validAddr(a netip.Addr) bool {
	return a.IsValid() && a.Zone() == "" && !a.Is4In6()
}

func (f *Flow) validate() error {
	if f.ID == 0 {
		return invalid(ReasonInvalidFlowID)
	}
	if !validAddr(f.OrigSrc) || !validAddr(f.OrigDst) || !validAddr(f.ReplySrc) || !validAddr(f.ReplyDst) {
		return invalid(ReasonInvalidFlowAddress)
	}
	// Every flow is TCP, so a zero port is not a real connection.
	if f.OrigSport == 0 || f.OrigDport == 0 || f.ReplySport == 0 || f.ReplyDport == 0 {
		return invalid(ReasonInvalidFlowPort)
	}
	if f.State > FlowStateMax {
		return invalid(ReasonInvalidFlowState)
	}
	if f.Status&^FlowStatusMask != 0 {
		return invalid(ReasonInvalidFlowStatus)
	}
	// Gone only exists to report a failed attempt, and a connection that is
	// already out of the table cannot also be new.
	if f.Gone && (!f.Unanswered || f.New) {
		return invalid(ReasonInvalidFlowMarks)
	}
	return nil
}
