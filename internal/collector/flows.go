package collector

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// This file is the Hub receive path of the conntrack collector: POST
// /v1/flows (TASK-014 Scope 3, ADR-011 D1, ADR-008 D5 check 2).
//
// It is a separate type with a separate table from the main Agent's Collector,
// on purpose. Both senders use the node name as agent_id, so one table would
// let the boot replacement of the one push the other out, and a flow batch is
// not a heartbeat (ADR-005 D1): it must never make a node look alive to the
// detection engine, and the silence of a collector must never make a node
// look dead. Nothing here is visible to the engine.

// CollectorServiceAccount is the account the flow path accepts. The main
// Agent's token is refused here with 403, and the collector's token is refused
// on /v1/batches by the existing AgentServiceAccount check (TASK-014 AC4).
const CollectorServiceAccount = "system:serviceaccount:observer-net:collector"

// ErrCollectorTableFull is 503: the table of collectors is full and no entry
// has been silent long enough to be evicted.
const ErrCollectorTableFull = "collector_table_full"

// FlowOptions configures Flows.
type FlowOptions struct {
	// MaxBodyBytes is the flow batch body limit (OBSERVER_MAX_FLOW_BODY_BYTES),
	// much larger than the Agent batch's because a table is hundreds of
	// entries (wire.MaxFlowBodyBytes).
	MaxBodyBytes      int64
	MaxClockSkew      time.Duration
	MaxCollectors     int
	BootTakeoverAfter time.Duration
	// StaleAfter is how long a collector may be silent before it is shown as
	// stopped: three missed 10 s dumps (TASK-014 Q3). It is not the Agent's
	// Unreachable rule and shares nothing with it.
	StaleAfter time.Duration
	// CollectorExpiry is how long a stopped collector keeps its table slot
	// before a new one may evict it. Defaults to 60 s.
	CollectorExpiry time.Duration
	Now             func() time.Time
	Logger          *slog.Logger

	// Auth, AuthDisabled and ServiceAccount mean what they mean on Options.
	// ServiceAccount defaults to CollectorServiceAccount.
	Auth           Authenticator
	AuthDisabled   bool
	ServiceAccount string

	// OnFlows receives every batch that was applied (the newest of its
	// collector's current boot). It is called outside every lock, once per
	// batch and before the response is written, so it must not block. The
	// batch is shared with the handler and must be treated as read-only.
	// Duplicates and stale batches are not delivered: the table they would
	// describe is not the current one.
	OnFlows func(FlowEvent)
}

// FlowEvent is one applied flow batch delivered to FlowOptions.OnFlows.
type FlowEvent struct {
	Batch    *wire.FlowBatch
	RecvTime time.Time
}

// FlowCounters are the flow path's receive counters, shown on GET /diag apart
// from the batch path's.
type FlowCounters struct {
	ReceivedTotal         uint64 `json:"received_total"`
	AppliedTotal          uint64 `json:"applied_total"`
	DuplicateTotal        uint64 `json:"duplicate_total"`
	StaleSeqTotal         uint64 `json:"stale_seq_total"`
	StaleBootTotal        uint64 `json:"stale_boot_total"`
	RejectedTotal         uint64 `json:"rejected_total"`
	TooLargeTotal         uint64 `json:"too_large_total"`
	UnsupportedMediaTotal uint64 `json:"unsupported_media_total"`
	MalformedTotal        uint64 `json:"malformed_total"`
	TableFullTotal        uint64 `json:"table_full_total"`
	EvictedTotal          uint64 `json:"evicted_total"`
	TakeoverTotal         uint64 `json:"takeover_total"`
	ShuttingDownTotal     uint64 `json:"shutting_down_total"`
	UnauthenticatedTotal  uint64 `json:"unauthenticated_total"`
	ForbiddenTotal        uint64 `json:"forbidden_total"`
	AuthUnavailableTotal  uint64 `json:"auth_unavailable_total"`
	NodeCheckSkippedTotal uint64 `json:"node_check_skipped_total"`
	// FlowsTotal and DroppedFlowsTotal add up the flows of applied batches
	// and the entries the collectors reported leaving out.
	FlowsTotal        uint64 `json:"flows_total"`
	DroppedFlowsTotal uint64 `json:"dropped_flows_total"`
}

// CollectorView is one row of the collector table: the state of one node's
// collector, which is not the state of that node's Agent.
type CollectorView struct {
	Node          string    `json:"node"`
	BootID        string    `json:"boot_id"`
	BootStartedAt time.Time `json:"boot_started_at"`
	LastSeq       uint64    `json:"last_seq"`
	Version       string    `json:"version"`
	LastRecvTime  time.Time `json:"last_recv_time"`
	AgeSeconds    float64   `json:"age_seconds"`
	// Stopped is true when no flow batch has arrived for StaleAfter. It is
	// what lets the dashboard tell "no traffic on this node's Edges" from "this
	// node is not reporting" (ADR-011 D2 "남는 위험").
	Stopped bool `json:"stopped"`
	// LastFlows and LastDropped describe the last applied batch.
	LastFlows   int `json:"last_flows"`
	LastDropped int `json:"last_dropped"`
	// EstablishedTimeoutS is what the collector read from the sysctl, 0 if it
	// could not.
	EstablishedTimeoutS uint32 `json:"established_timeout_s"`
	AuthFailures        uint64 `json:"auth_failures"`
}

type collectorEntry struct {
	bootID        string
	bootStartedAt time.Time
	lastSeq       uint64
	version       string
	lastRecvTime  time.Time
	lastAppliedAt time.Time
	lastFlows     int
	lastDropped   int
	establishedS  uint32
	authFailures  uint64
}

// Flows holds the flow receive state.
type Flows struct {
	opts FlowOptions
	log  *slog.Logger

	shuttingDown     atomic.Bool
	noNodeNameLogged atomic.Bool

	mu         sync.Mutex
	collectors map[string]*collectorEntry
	counters   FlowCounters
}

// NewFlows returns a Flows. Options without Now, Logger, ServiceAccount,
// StaleAfter, CollectorExpiry or MaxCollectors get working defaults.
func NewFlows(opts FlowOptions) *Flows {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if opts.ServiceAccount == "" {
		opts.ServiceAccount = CollectorServiceAccount
	}
	if opts.StaleAfter <= 0 {
		opts.StaleAfter = 30 * time.Second
	}
	if opts.CollectorExpiry <= 0 {
		opts.CollectorExpiry = 60 * time.Second
	}
	if opts.MaxCollectors <= 0 {
		opts.MaxCollectors = 16
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = wire.MaxFlowBodyBytes
	}
	if !opts.AuthDisabled && opts.Auth == nil {
		log.Warn("no token verifier wired in: the flow path will refuse every batch with 503",
			"error", ErrAuthUnconfigured)
	}
	if opts.AuthDisabled {
		log.Warn("pod token verification is disabled: every sender that can reach the flow path is accepted")
	}
	return &Flows{opts: opts, log: log, collectors: make(map[string]*collectorEntry)}
}

// SetShuttingDown switches the flow path to 503, like Collector's.
func (f *Flows) SetShuttingDown(v bool) { f.shuttingDown.Store(v) }

// Handler serves POST /v1/flows.
func (f *Flows) Handler() http.Handler { return http.HandlerFunc(f.serveFlows) }

// Counters returns a copy of the flow counters.
func (f *Flows) Counters() FlowCounters {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counters
}

// Collectors returns the collector table, one row per node, ordered by node
// name so a screen and a test see a stable list. Stopped is judged at the
// time of the call.
func (f *Flows) Collectors() []CollectorView {
	now := f.opts.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]CollectorView, 0, len(f.collectors))
	for node, e := range f.collectors {
		age := now.Sub(e.lastRecvTime)
		out = append(out, CollectorView{
			Node:                node,
			BootID:              e.bootID,
			BootStartedAt:       e.bootStartedAt.UTC(),
			LastSeq:             e.lastSeq,
			Version:             e.version,
			LastRecvTime:        e.lastRecvTime.UTC(),
			AgeSeconds:          age.Seconds(),
			Stopped:             age > f.opts.StaleAfter,
			LastFlows:           e.lastFlows,
			LastDropped:         e.lastDropped,
			EstablishedTimeoutS: e.establishedS,
			AuthFailures:        e.authFailures,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out
}

// DiagExtra is the flow path's part of GET /diag.
func (f *Flows) DiagExtra() map[string]any {
	return map[string]any{
		"counters":        f.Counters(),
		"collectors":      f.Collectors(),
		"service_account": f.opts.ServiceAccount,
		"stale_after_s":   f.opts.StaleAfter.Seconds(),
	}
}

func (f *Flows) bump(fn func(*FlowCounters)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.counters)
}

func (f *Flows) serveFlows(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed)
		return
	}
	f.bump(func(n *FlowCounters) { n.ReceivedTotal++ })

	if f.shuttingDown.Load() {
		f.bump(func(n *FlowCounters) { n.ShuttingDownTotal++ })
		writeError(w, http.StatusServiceUnavailable, ErrShuttingDown)
		return
	}

	// The token is checked before the body is read, as on the batch path.
	id, ok := f.authenticate(w, r)
	if !ok {
		return
	}
	if !jsonContentType(r.Header.Get("Content-Type")) {
		f.bump(func(n *FlowCounters) { n.UnsupportedMediaTotal++ })
		writeError(w, http.StatusUnsupportedMediaType, ErrUnsupportedMedia)
		return
	}

	body := http.MaxBytesReader(w, r.Body, f.opts.MaxBodyBytes)
	var b wire.FlowBatch
	dec := json.NewDecoder(body)
	if err := dec.Decode(&b); err != nil {
		f.rejectBody(w, err)
		return
	}
	if err := expectEOF(dec); err != nil {
		f.rejectBody(w, err)
		return
	}

	recvTime := f.opts.Now()
	if err := b.Validate(recvTime, f.opts.MaxClockSkew); err != nil {
		reason := "invalid_batch"
		var ve *wire.ValidationError
		if errors.As(err, &ve) {
			reason = ve.Reason
		}
		f.bump(func(n *FlowCounters) { n.RejectedTotal++ })
		// The body failed validation, so its agent_id is not echoed.
		f.log.Warn("flow batch rejected", "reason", reason, "seq", b.Seq)
		writeError(w, http.StatusBadRequest, reason)
		return
	}
	if !f.checkNode(w, id, &b) {
		return
	}

	result, ok := f.apply(&b, recvTime)
	if !ok {
		f.log.Warn("collector table full", "node", b.AgentID)
		writeError(w, http.StatusServiceUnavailable, ErrCollectorTableFull)
		return
	}
	if result == wire.ResultApplied && f.opts.OnFlows != nil {
		f.opts.OnFlows(FlowEvent{Batch: &b, RecvTime: recvTime})
	}
	writeJSON(w, http.StatusOK, wire.FlowResponse{Result: result})
}

// authenticate runs ADR-008 D5 checks 1 and 2 for the flow path: the token
// must verify, and it must be the collector's account, not the Agent's.
func (f *Flows) authenticate(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	if f.opts.AuthDisabled {
		return auth.Identity{}, true
	}
	if f.opts.Auth == nil {
		f.bump(func(n *FlowCounters) { n.AuthUnavailableTotal++ })
		writeError(w, http.StatusServiceUnavailable, ErrAuthUnconfigured)
		return auth.Identity{}, false
	}
	id, err := f.opts.Auth.Verify(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		if errors.Is(err, auth.ErrUnavailable) {
			f.bump(func(n *FlowCounters) { n.AuthUnavailableTotal++ })
			writeError(w, http.StatusServiceUnavailable, ErrAuthUnavailable)
		} else {
			f.bump(func(n *FlowCounters) { n.UnauthenticatedTotal++ })
			writeError(w, http.StatusUnauthorized, ErrUnauthenticated)
		}
		return auth.Identity{}, false
	}
	if id.ServiceAccount != f.opts.ServiceAccount {
		f.authFailure(id.NodeName)
		f.log.Warn("flow batch refused: wrong service account",
			"service_account", id.ServiceAccount, "node_name", id.NodeName)
		writeError(w, http.StatusForbidden, ErrAccountMismatch)
		return auth.Identity{}, false
	}
	return id, true
}

// checkNode runs ADR-008 D5 check 3: the verified node must be the agent_id the
// batch names.
func (f *Flows) checkNode(w http.ResponseWriter, id auth.Identity, b *wire.FlowBatch) bool {
	if f.opts.AuthDisabled {
		return true
	}
	if id.NodeName == "" {
		f.bump(func(n *FlowCounters) { n.NodeCheckSkippedTotal++ })
		if f.noNodeNameLogged.CompareAndSwap(false, true) {
			f.log.Warn("tokenreview answers carry no node name, so the node check is skipped on the flow path (ADR-008 V3)")
		}
		return true
	}
	if id.NodeName == b.AgentID {
		return true
	}
	f.authFailure(id.NodeName)
	f.log.Warn("flow batch refused: token node does not match agent_id",
		"node_name", id.NodeName, "agent_id", b.AgentID)
	writeError(w, http.StatusForbidden, ErrNodeMismatch)
	return false
}

// authFailure counts one refusal, attributed to its node when that node
// already has a row. No row is created from a refused request.
func (f *Flows) authFailure(node string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counters.ForbiddenTotal++
	if node == "" {
		return
	}
	if e, ok := f.collectors[node]; ok {
		e.authFailures++
	}
}

// apply runs the current-boot decision for one collector. The table is the
// collector's own: a flow batch moves no Agent heartbeat.
//
// Same boot: a higher seq is applied, the same seq is a duplicate, a lower one
// is stale. A different boot takes over when it started later, or when the
// current one has gone quiet for BootTakeoverAfter; otherwise it is a late
// batch of a previous process. A flow batch is the whole table, so a skipped
// seq loses nothing the next one does not carry.
func (f *Flows) apply(b *wire.FlowBatch, recvTime time.Time) (wire.Result, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	e, known := f.collectors[b.AgentID]
	if !known {
		if len(f.collectors) >= f.opts.MaxCollectors {
			victim, found := f.oldestExpiredLocked(recvTime)
			if !found {
				f.counters.TableFullTotal++
				return "", false
			}
			delete(f.collectors, victim)
			f.counters.EvictedTotal++
		}
		f.collectors[b.AgentID] = f.newEntry(b, recvTime)
		f.countApplied(b)
		return wire.ResultApplied, true
	}

	if e.bootID == b.BootID {
		switch {
		case b.Seq == e.lastSeq:
			e.lastRecvTime = recvTime
			f.counters.DuplicateTotal++
			return wire.ResultDuplicate, true
		case b.Seq < e.lastSeq:
			e.lastRecvTime = recvTime
			f.counters.StaleSeqTotal++
			return wire.ResultStaleSeq, true
		}
		f.fill(e, b, recvTime)
		f.countApplied(b)
		return wire.ResultApplied, true
	}

	newer := b.BootStartedAt.After(e.bootStartedAt)
	silent := recvTime.Sub(e.lastAppliedAt) > f.opts.BootTakeoverAfter
	if !newer && !silent {
		e.lastRecvTime = recvTime
		f.counters.StaleBootTotal++
		return wire.ResultStaleBoot, true
	}
	if !newer {
		f.counters.TakeoverTotal++
	}
	failures := e.authFailures
	ne := f.newEntry(b, recvTime)
	ne.authFailures = failures
	f.collectors[b.AgentID] = ne
	f.countApplied(b)
	return wire.ResultApplied, true
}

func (f *Flows) newEntry(b *wire.FlowBatch, recvTime time.Time) *collectorEntry {
	e := &collectorEntry{bootID: b.BootID, bootStartedAt: b.BootStartedAt}
	f.fill(e, b, recvTime)
	return e
}

func (f *Flows) fill(e *collectorEntry, b *wire.FlowBatch, recvTime time.Time) {
	e.lastSeq = b.Seq
	e.version = b.AgentVersion
	e.lastRecvTime = recvTime
	e.lastAppliedAt = recvTime
	e.lastFlows = len(b.Flows)
	e.lastDropped = b.DroppedFlows
	e.establishedS = b.EstablishedTimeoutS
}

func (f *Flows) countApplied(b *wire.FlowBatch) {
	f.counters.AppliedTotal++
	f.counters.FlowsTotal += uint64(len(b.Flows))
	f.counters.DroppedFlowsTotal += uint64(b.DroppedFlows)
}

// oldestExpiredLocked returns the node whose collector has been silent longest
// among those silent for longer than CollectorExpiry.
func (f *Flows) oldestExpiredLocked(recvTime time.Time) (string, bool) {
	victim := ""
	var oldest time.Time
	for node, e := range f.collectors {
		if recvTime.Sub(e.lastRecvTime) <= f.opts.CollectorExpiry {
			continue
		}
		if victim == "" || e.lastRecvTime.Before(oldest) {
			victim, oldest = node, e.lastRecvTime
		}
	}
	return victim, victim != ""
}

func (f *Flows) rejectBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		f.bump(func(n *FlowCounters) { n.TooLargeTotal++ })
		writeError(w, http.StatusRequestEntityTooLarge, ErrRequestTooLarge)
		return
	}
	f.bump(func(n *FlowCounters) { n.MalformedTotal++ })
	f.log.Warn("flow batch rejected", "reason", ErrMalformedJSON)
	writeError(w, http.StatusBadRequest, ErrMalformedJSON)
}
