// Package collector implements the Hub receive path: POST /v1/batches, the
// Pod-token check in front of it, and the in-memory table that holds the
// current boot and the heartbeat of each agent.
//
// The table keeps exactly one entry per agent_id (the current boot). It never
// accumulates a list of previous boots and there is no periodic cleanup
// goroutine; entries are evicted only when the table is full
// (TASK-001 "현재 boot 판정"). That table is also the K6 heartbeat table of
// ADR-007 D1: the last received_at, the current boot, and how many
// authentication failures arrived for that node.
//
// What this package decides and what it hands off:
//
//   - internal/auth answers "whose token is this?" and nothing else. This
//     package decides whether that identity may use this path and whether its
//     node name matches the batch (ADR-008 D5).
//   - internal/store holds the samples, the probe results and the duplicate
//     keys. This package decides the current boot and the order of a batch
//     (ADR-001 D3).
//
// Authentication happens before the body is read, so an unauthenticated
// sender never gets as far as the decoder. The batch's own agent_id is
// treated as a claim until the verified node name confirms it, and no
// per-agent state is created from an unverified body (ADR-005 D1 DR-5).
package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Error codes returned as {"error":"<code>"}. These stay here rather than in
// wire: the Agent does not branch on them, it only classifies the status code
// (TASK-003 Scope 3). The authentication codes are the exception the Agent
// must not treat as a permanent rejection: ADR-008 D5 has it re-read its
// token and retry with backoff on 401 and 403, because kubelet may have
// rotated the token a moment ago.
const (
	ErrShuttingDown     = "shutting_down"
	ErrAgentTableFull   = "agent_table_full"
	ErrMalformedJSON    = "malformed_json"
	ErrRequestTooLarge  = "request_too_large"
	ErrUnsupportedMedia = "unsupported_media_type"
	ErrMethodNotAllowed = "method_not_allowed"

	// ErrUnauthenticated is 401: no bearer token, or the API server did not
	// accept it (audience included).
	ErrUnauthenticated = "unauthenticated"
	// ErrAccountMismatch is 403: a valid token, but not the ServiceAccount
	// this path belongs to (ADR-008 D5 check 2).
	ErrAccountMismatch = "account_mismatch"
	// ErrNodeMismatch is 403: the token is bound to a different node than the
	// batch's agent_id (ADR-008 D5 check 3).
	ErrNodeMismatch = "node_mismatch"
	// ErrAuthUnavailable is 503: the TokenReview call produced no answer and
	// no valid cache entry stood in for it. This is the one 503 that feeds
	// ADR-005 D1's verification-unavailable guard.
	ErrAuthUnavailable = "auth_unavailable"
	// ErrAuthUnconfigured is 503: authentication is on, as it is by default,
	// but no verifier was wired in. Refusing is the safe answer; ADR-008 D5
	// forbids accepting a batch unverified.
	ErrAuthUnconfigured = "auth_unconfigured"
	// ErrStoreFull is 503: the duplicate-key set is saturated, so the batch
	// cannot be held with the key that makes a resend a duplicate
	// (ADR-007 D2).
	ErrStoreFull = "store_full"
)

// AgentServiceAccount is the account the main Agent batch path accepts
// (ADR-008 D5 check 2). The flow path of the conntrack collector takes
// observer-net:collector and is TASK-014's to add.
const AgentServiceAccount = "system:serviceaccount:observer-system:agent"

// Authenticator is the part of internal/auth this package uses. It is an
// interface so a test can stand in a fixed identity without a TokenReview
// server; *auth.Verifier is the production implementation.
type Authenticator interface {
	// Verify checks an Authorization header value and returns what the token
	// says about its sender.
	Verify(ctx context.Context, authorization string) (auth.Identity, error)
	// Snapshot returns the authentication state for GET /diag and for the
	// detection engine.
	Snapshot() auth.Snapshot
}

// Options configures a Collector. Now is injected so the boot-takeover and
// expiry rules can be tested without waiting (TASK-001 A3).
type Options struct {
	MaxBodyBytes      int64
	MaxClockSkew      time.Duration
	MaxAgents         int
	BootTakeoverAfter time.Duration
	AgentExpiry       time.Duration
	Now               func() time.Time
	Logger            *slog.Logger

	// Auth verifies the Pod token of every request. It is required unless
	// AuthDisabled is set: with authentication on and no verifier, every
	// request is answered 503 rather than accepted.
	Auth Authenticator
	// AuthDisabled turns the token check off. It exists for development only
	// and the default is off-by-absence, meaning authentication is on
	// (ADR-008 D5). GET /diag reports it when it is set.
	AuthDisabled bool
	// ServiceAccount is the account this path accepts. Defaults to
	// AgentServiceAccount.
	ServiceAccount string

	// Store holds the samples, the probe results and the duplicate keys. A
	// default store with the ADR-007 limits is built when this is nil.
	Store *store.Store

	// Targets returns the Hub's current probe target list and its version
	// (TASK-007 builds it). It is called outside the receive lock, once per
	// accepted batch, and the list travels back only when its version differs
	// from the one the batch reported (ADR-002 D5).
	//
	// It may be nil, and then no response ever carries a target list: an
	// Agent reads the resulting "targets": null as "your version is current"
	// and keeps probing what it has.
	Targets func() (version string, list []wire.Target)

	// OnBatch receives every batch that passed authentication and validation
	// and was answered 200, whatever the result: applied, duplicate,
	// stale_seq and stale_boot, late bursts included (TASK-012 Scope 3). The
	// detection engine counts a duplicate or a late batch as a heartbeat too
	// (ADR-005 D1), so a hook that saw only the stored ones would miss them.
	//
	// It is called outside every lock, once per batch and before the response
	// is written, so it must not block: the caller of the Hub receive path
	// waits for it. The usual implementation puts the event on a bounded
	// channel and counts what does not fit (ADR-001 D1). The batch is shared
	// with the handler and must be treated as read-only.
	OnBatch func(BatchEvent)
}

// BatchEvent is one batch delivered to Options.OnBatch.
type BatchEvent struct {
	Batch *wire.Batch
	// Result is what the receive path answered.
	Result wire.Result
	// RecvTime is the Hub clock at receipt (recv_time of ADR-001 D3).
	RecvTime time.Time
	// Current is true when the batch describes the present: applied, and not a
	// late burst. It is the flag the store keeps next to each sample.
	Current bool
}

// Counters are the Hub receive counters exposed on GET /diag.
type Counters struct {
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
	StoreFullTotal        uint64 `json:"store_full_total"`
	EvictedTotal          uint64 `json:"evicted_total"`
	TakeoverTotal         uint64 `json:"takeover_total"`
	ShuttingDownTotal     uint64 `json:"shutting_down_total"`
	// ClockBackwardTotal counts batches whose boot_started_at is after their
	// agent_time: the Agent clock stepped backwards while the process was
	// running. TASK-001 rejected those with 400; ADR-005 D5 accepts them and
	// records the clock jump here instead, because a rejected batch is not a
	// heartbeat and a clock problem alone must not make a live node
	// Unreachable (TASK-004 Scope 4).
	ClockBackwardTotal uint64 `json:"clock_backward_total"`
	// LateTotal counts the ADR-006 D1 late bursts: queue_wait_ms at or above
	// one Agent interval. Their samples are stored as history and are not
	// allowed to describe the present.
	LateTotal uint64 `json:"late_total"`
	// ResentTotal counts batches whose attempt is above 1. ADR-006 D1 records
	// attempt and deliberately does not judge on it.
	ResentTotal uint64 `json:"resent_total"`

	// The three authentication refusals, counted apart from the input errors
	// of ADR-001 D1 (ADR-008 D5).
	UnauthenticatedTotal uint64 `json:"unauthenticated_total"`
	ForbiddenTotal       uint64 `json:"forbidden_total"`
	AuthUnavailableTotal uint64 `json:"auth_unavailable_total"`
	// NodeCheckSkippedTotal counts verified requests whose TokenReview answer
	// carried no node name, so ADR-008 D5 check 3 was skipped (V3).
	NodeCheckSkippedTotal uint64 `json:"node_check_skipped_total"`
}

// AgentView is one row of the agent table as shown on GET /diag.
type AgentView struct {
	AgentID       string    `json:"agent_id"`
	BootID        string    `json:"boot_id"`
	BootStartedAt time.Time `json:"boot_started_at"`
	LastSeq       uint64    `json:"last_seq"`
	AgentVersion  string    `json:"agent_version"`
	LastRecvTime  time.Time `json:"last_recv_time"`
	AgeSeconds    float64   `json:"age_seconds"`
	// LastAttempt is the attempt number of the last batch received, recorded
	// and not judged on (ADR-006 D1).
	LastAttempt int `json:"last_attempt"`
	// AuthFailures counts authentication failures that arrived for this node
	// and could be attributed to it, which means the token verified and named
	// this node. A 401 carries no verified node and is only counted globally
	// (ADR-005 D1 "요청은 오지만 인증 실패", DR-5).
	AuthFailures uint64 `json:"auth_failures"`
}

// Heartbeat is one row of the K6 heartbeat table (ADR-007 D1): when this
// agent was last heard from, which boot it is on, and how many
// authentication failures arrived for it.
//
// RecvTime is the Hub clock at receipt, the received_at of ADR-007 D1 and the
// recv_time of ADR-001 D3. ADR-005 D1 judges heartbeat freshness on it, and
// only a batch that was answered 200 updates it — a duplicate resend does,
// since it is still proof the sender is alive.
type Heartbeat struct {
	AgentID      string    `json:"agent_id"`
	BootID       string    `json:"boot_id"`
	RecvTime     time.Time `json:"recv_time"`
	LastSeq      uint64    `json:"last_seq"`
	AuthFailures uint64    `json:"auth_failures"`
}

// AuthView is the authentication part of GET /diag and of the snapshot the
// detection engine reads.
type AuthView struct {
	// Enabled is false only when the token check was turned off on purpose.
	Enabled        bool   `json:"enabled"`
	ServiceAccount string `json:"service_account"`
	// Verifier is the verifier's own state, nil when authentication is off.
	Verifier *auth.Snapshot `json:"verifier,omitempty"`
}

// Snapshot is a consistent copy of the Hub receive state.
type Snapshot struct {
	Agents   []AgentView
	Counters Counters
	Store    store.Stats
	Auth     AuthView
}

type entry struct {
	bootID        string
	bootStartedAt time.Time
	lastSeq       uint64
	agentVersion  string
	lastRecvTime  time.Time
	lastAttempt   int
	authFailures  uint64
	// lastAppliedAt advances only on an applied batch. The boot-takeover rule
	// reads it, so a stream of stale batches cannot keep a boot "current".
	lastAppliedAt time.Time
}

// Collector holds the Hub receive state.
type Collector struct {
	opts  Options
	log   *slog.Logger
	store *store.Store

	shuttingDown atomic.Bool
	// noNodeNameLogged keeps the "answer carried no node name" observation to
	// one log line per process; the counter carries the rest (V3).
	noNodeNameLogged atomic.Bool

	mu       sync.Mutex
	agents   map[string]*entry
	counters Counters
}

// New returns a Collector. Options without Now, Logger, ServiceAccount or
// Store get working defaults.
func New(opts Options) *Collector {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if opts.ServiceAccount == "" {
		opts.ServiceAccount = AgentServiceAccount
	}
	st := opts.Store
	if st == nil {
		st = store.New(store.Options{Now: opts.Now})
	}
	if !opts.AuthDisabled && opts.Auth == nil {
		log.Warn("no token verifier wired in: the receive path will refuse every batch with 503",
			"error", ErrAuthUnconfigured)
	}
	if opts.AuthDisabled {
		log.Warn("pod token verification is disabled: every sender that can reach the port is accepted")
	}
	return &Collector{
		opts:   opts,
		log:    log,
		store:  st,
		agents: make(map[string]*entry),
	}
}

// Store returns the memory store this Collector writes into, so the engine
// and the query API read the same one (TASK-009, TASK-010).
func (c *Collector) Store() *store.Store { return c.store }

// SetShuttingDown switches the receive path to 503. Shutdown calls this before
// http.Server.Shutdown so in-flight senders see a retryable refusal rather
// than a dropped connection (TASK-001 Scope 7, ADR-001 D1 "정상 종료").
//
// That 503 is deliberately not the authentication-unavailable one: ADR-005 D1
// excludes shutdown and table saturation from the verification guard, which is
// why only internal/auth records that state.
func (c *Collector) SetShuttingDown(v bool) { c.shuttingDown.Store(v) }

// Snapshot copies the agent table, the counters, the store's size and the
// authentication state.
func (c *Collector) Snapshot() Snapshot {
	now := c.opts.Now()

	view := AuthView{Enabled: !c.opts.AuthDisabled, ServiceAccount: c.opts.ServiceAccount}
	if view.Enabled && c.opts.Auth != nil {
		s := c.opts.Auth.Snapshot()
		view.Verifier = &s
	}

	// The store has its own lock and is read before this one is taken, so no
	// two locks are ever held at once.
	stats := c.store.Stats()

	c.mu.Lock()
	defer c.mu.Unlock()
	s := Snapshot{
		Counters: c.counters,
		Store:    stats,
		Auth:     view,
		Agents:   make([]AgentView, 0, len(c.agents)),
	}
	for id, e := range c.agents {
		// Times are rendered in UTC so every timestamp in one /diag document
		// is directly comparable: recv times come from the Hub clock while
		// boot_started_at comes from the Agent.
		s.Agents = append(s.Agents, AgentView{
			AgentID:       id,
			BootID:        e.bootID,
			BootStartedAt: e.bootStartedAt.UTC(),
			LastSeq:       e.lastSeq,
			AgentVersion:  e.agentVersion,
			LastRecvTime:  e.lastRecvTime.UTC(),
			AgeSeconds:    now.Sub(e.lastRecvTime).Seconds(),
			LastAttempt:   e.lastAttempt,
			AuthFailures:  e.authFailures,
		})
	}
	return s
}

// Heartbeats returns the K6 heartbeat table (ADR-007 D1), one row per agent.
// ADR-005 D1 reads it every second to decide Healthy, Suspected and
// Unreachable.
func (c *Collector) Heartbeats() []Heartbeat {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Heartbeat, 0, len(c.agents))
	for id, e := range c.agents {
		out = append(out, Heartbeat{
			AgentID:      id,
			BootID:       e.bootID,
			RecvTime:     e.lastRecvTime.UTC(),
			LastSeq:      e.lastSeq,
			AuthFailures: e.authFailures,
		})
	}
	return out
}

// DiagExtra is the component-specific part of GET /diag (diag.Options.Extra).
// It lives here rather than in main so a new member of the receive state does
// not mean a change to the binary's wiring.
func (c *Collector) DiagExtra() map[string]any {
	s := c.Snapshot()
	return map[string]any{
		"agents":     s.Agents,
		"counters":   s.Counters,
		"store":      s.Store,
		"auth":       s.Auth,
		"heartbeats": c.Heartbeats(),
	}
}

// Handler serves POST /v1/batches.
func (c *Collector) Handler() http.Handler {
	return http.HandlerFunc(c.serveBatches)
}

func (c *Collector) serveBatches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed)
		return
	}

	c.bump(func(n *Counters) { n.ReceivedTotal++ })

	// Refuse before doing any work while shutting down: 503 is retryable
	// (ADR-001 D1 "일시적 실패").
	if c.shuttingDown.Load() {
		c.bump(func(n *Counters) { n.ShuttingDownTotal++ })
		writeError(w, http.StatusServiceUnavailable, ErrShuttingDown)
		return
	}

	// The token is checked before the body is read: an unauthenticated sender
	// must not reach the decoder (ADR-008 D5).
	id, ok := c.authenticate(w, r)
	if !ok {
		return
	}

	if !jsonContentType(r.Header.Get("Content-Type")) {
		c.bump(func(n *Counters) { n.UnsupportedMediaTotal++ })
		writeError(w, http.StatusUnsupportedMediaType, ErrUnsupportedMedia)
		return
	}

	body := http.MaxBytesReader(w, r.Body, c.opts.MaxBodyBytes)
	var b wire.Batch
	// Unknown fields are ignored on purpose: within one schema version fields
	// may be added, so a TASK-002 Agent sending "samples" must still be
	// accepted by this build (ADR-001 D3 "스키마").
	dec := json.NewDecoder(body)
	if err := dec.Decode(&b); err != nil {
		c.rejectBody(w, err)
		return
	}
	// One request carries exactly one batch. Decode stops at the end of the
	// first JSON value, so without this check a second value or trailing junk
	// after it would go unread and unchecked. Reading to the end also makes
	// the body size limit apply to the whole request rather than to the first
	// value alone.
	if err := expectEOF(dec); err != nil {
		c.rejectBody(w, err)
		return
	}

	recvTime := c.opts.Now()
	if err := b.Validate(recvTime, c.opts.MaxClockSkew); err != nil {
		reason := "invalid_batch"
		var ve *wire.ValidationError
		if errors.As(err, &ve) {
			reason = ve.Reason
		}
		c.bump(func(n *Counters) { n.RejectedTotal++ })
		// b.AgentID is attacker-controlled and failed validation, so it is not
		// echoed into the log here.
		c.log.Warn("batch rejected", "reason", reason, "seq", b.Seq)
		writeError(w, http.StatusBadRequest, reason)
		return
	}

	// ADR-008 D5 check 3, the one check that needs the body: the verified node
	// name must be the agent_id the batch claims.
	if !c.checkNode(w, id, &b) {
		return
	}

	// The batch is valid and its sender is who it says it is, so agent_id is
	// safe to log from here on.
	if b.ClockWentBackward() {
		c.bump(func(n *Counters) { n.ClockBackwardTotal++ })
		c.log.Warn("agent clock stepped backwards",
			"agent_id", b.AgentID, "seq", b.Seq,
			"boot_started_at", b.BootStartedAt.UTC(), "agent_time", b.AgentTime.UTC())
	}

	late := store.Late(&b)
	c.bump(func(n *Counters) {
		if late {
			n.LateTotal++
		}
		if b.Attempt > 1 {
			n.ResentTotal++
		}
	})

	// Step 1 of ADR-007 D3-1: the duplicate key, decided atomically in the
	// store and apart from the ordering decision below (ADR-001 D3).
	switch c.store.Claim(b.AgentID, b.BootID, b.Seq, recvTime) {
	case store.ClaimFull:
		c.bump(func(n *Counters) { n.StoreFullTotal++ })
		c.log.Warn("duplicate key set full", "agent_id", b.AgentID)
		writeError(w, http.StatusServiceUnavailable, ErrStoreFull)
		return
	case store.ClaimDuplicate:
		// A batch that was accepted once. Nothing is stored again, but the
		// arrival is still proof the sender is alive, so the heartbeat moves
		// (ADR-005 D1).
		c.touch(&b, recvTime)
		c.deliver(&b, wire.ResultDuplicate, recvTime, false)
		c.respond(w, &b, wire.ResultDuplicate, wire.Excluded{})
		return
	}

	// Step 2: the current-boot and ordering decision.
	result, ok := c.apply(&b, recvTime)
	if !ok {
		// Refused after the claim, so the key goes back: the Agent's retry
		// must be judged afresh rather than answered as a duplicate of a
		// batch that was never stored.
		c.store.Release(b.AgentID, b.BootID, b.Seq)
		c.log.Warn("agent table full", "agent_id", b.AgentID)
		writeError(w, http.StatusServiceUnavailable, ErrAgentTableFull)
		return
	}

	// Step 3: the samples. A batch that is not the current state of its agent
	// — a late burst, a stale seq, a stale boot — is stored as history and
	// marked so the detection engine does not judge on it (ADR-006 D1).
	current := result == wire.ResultApplied && !late
	excluded := c.store.Add(&b, recvTime, current)

	c.deliver(&b, result, recvTime, current)
	c.respond(w, &b, result, excluded)
}

// deliver hands an accepted batch to the OnBatch hook, if there is one.
func (c *Collector) deliver(b *wire.Batch, result wire.Result, recvTime time.Time, current bool) {
	if c.opts.OnBatch == nil {
		return
	}
	c.opts.OnBatch(BatchEvent{Batch: b, Result: result, RecvTime: recvTime, Current: current})
}

// authenticate runs ADR-008 D5 checks 1 and 2: the token must verify, and the
// identity it names must be the account this path belongs to. It writes the
// refusal itself and reports whether the request may go on.
func (c *Collector) authenticate(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	if c.opts.AuthDisabled {
		return auth.Identity{}, true
	}
	if c.opts.Auth == nil {
		// Authentication is on and there is no verifier. ADR-008 D5 does not
		// allow accepting the batch, so the answer is a retryable refusal.
		c.bump(func(n *Counters) { n.AuthUnavailableTotal++ })
		writeError(w, http.StatusServiceUnavailable, ErrAuthUnconfigured)
		return auth.Identity{}, false
	}

	id, err := c.opts.Auth.Verify(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrUnavailable):
			// The one 503 ADR-005 D1's guard watches. internal/auth recorded
			// the time; nothing else here may.
			c.bump(func(n *Counters) { n.AuthUnavailableTotal++ })
			writeError(w, http.StatusServiceUnavailable, ErrAuthUnavailable)
		default:
			c.bump(func(n *Counters) { n.UnauthenticatedTotal++ })
			writeError(w, http.StatusUnauthorized, ErrUnauthenticated)
		}
		return auth.Identity{}, false
	}

	if id.ServiceAccount != c.opts.ServiceAccount {
		// A token that verified, for an account this path does not serve.
		// The node name is verified, so the refusal may be attributed to its
		// node if that node already has a row.
		c.authFailure(id.NodeName)
		c.log.Warn("batch refused: wrong service account",
			"service_account", id.ServiceAccount, "node_name", id.NodeName)
		writeError(w, http.StatusForbidden, ErrAccountMismatch)
		return auth.Identity{}, false
	}
	return id, true
}

// checkNode runs ADR-008 D5 check 3. An answer that carried no node name
// skips the check and is recorded instead of being refused: whether this
// cluster's API server fills the field is what V3 confirms.
func (c *Collector) checkNode(w http.ResponseWriter, id auth.Identity, b *wire.Batch) bool {
	if c.opts.AuthDisabled {
		return true
	}
	if id.NodeName == "" {
		c.bump(func(n *Counters) { n.NodeCheckSkippedTotal++ })
		if c.noNodeNameLogged.CompareAndSwap(false, true) {
			c.log.Warn("tokenreview answers carry no node name, so the node check is skipped (ADR-008 V3)")
		}
		return true
	}
	if id.NodeName == b.AgentID {
		return true
	}
	c.authFailure(id.NodeName)
	c.log.Warn("batch refused: token node does not match agent_id",
		"node_name", id.NodeName, "agent_id", b.AgentID)
	writeError(w, http.StatusForbidden, ErrNodeMismatch)
	return false
}

// authFailure counts one authentication refusal. nodeName is attributed to
// its row when it has one; no row is created from it, because a row is
// heartbeat state and a refused batch is not a heartbeat (ADR-005 D1).
func (c *Collector) authFailure(nodeName string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counters.ForbiddenTotal++
	if nodeName == "" {
		return
	}
	if e, ok := c.agents[nodeName]; ok {
		e.authFailures++
	}
}

// respond writes the 200 body: one shape for all four results
// (TASK-004 Scope 3).
//
// The target list travels only when the Hub's version differs from the one
// the batch reported (ADR-002 D5). When it does and the Hub has no targets,
// the member is an empty array and not null: TASK-002's Agent reads null as
// "your version is current, keep the list you hold" and [] as "there are no
// targets", so a nil slice here would leave it probing a list the Hub no
// longer has (Task Scope 1, 2026-11-21).
func (c *Collector) respond(w http.ResponseWriter, b *wire.Batch, result wire.Result, excluded wire.Excluded) {
	resp := wire.Response{Result: result, Excluded: excluded}
	if c.opts.Targets != nil {
		// Called outside every lock: nothing in the receive critical section
		// may call out (ADR-001 D1).
		version, list := c.opts.Targets()
		resp.TargetsVersion = version
		if version != b.TargetsVersion {
			if list == nil {
				list = []wire.Target{}
			}
			resp.Targets = list
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// touch records the arrival of a duplicate: receipt moves, state does not.
func (c *Collector) touch(b *wire.Batch, recvTime time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counters.DuplicateTotal++
	if e, ok := c.agents[b.AgentID]; ok {
		e.lastRecvTime = recvTime
		e.lastAttempt = b.Attempt
	}
}

// apply runs the current-boot decision table. It is the only place that
// mutates the agent table, it holds the lock for the whole decision, and it
// does no decoding or outbound calls (ADR-001 D1 "전제").
func (c *Collector) apply(b *wire.Batch, recvTime time.Time) (wire.Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, known := c.agents[b.AgentID]
	if !known {
		if len(c.agents) >= c.opts.MaxAgents {
			victim, found := c.oldestExpiredLocked(recvTime)
			if !found {
				c.counters.TableFullTotal++
				return "", false
			}
			delete(c.agents, victim)
			c.counters.EvictedTotal++
		}
		c.agents[b.AgentID] = newEntry(b, recvTime)
		c.counters.AppliedTotal++
		return wire.ResultApplied, true
	}

	e.lastAttempt = b.Attempt

	if e.bootID == b.BootID {
		if b.Seq <= e.lastSeq {
			// A batch the client gave up on can still arrive late and out of
			// order (ADR-001 D3 "이유"). Receipt is recorded, state is not.
			// This is not a duplicate: the key was not in the store, so this
			// seq has never been stored (ADR-001 D3 "이유" again).
			e.lastRecvTime = recvTime
			c.counters.StaleSeqTotal++
			return wire.ResultStaleSeq, true
		}
		e.lastSeq = b.Seq
		e.agentVersion = b.AgentVersion
		e.lastRecvTime = recvTime
		e.lastAppliedAt = recvTime
		c.counters.AppliedTotal++
		return wire.ResultApplied, true
	}

	// A different boot of the same agent.
	newer := b.BootStartedAt.After(e.bootStartedAt)
	silent := recvTime.Sub(e.lastAppliedAt) > c.opts.BootTakeoverAfter
	if !newer && !silent {
		// A late batch from a previous process must not overwrite the state of
		// the new one.
		e.lastRecvTime = recvTime
		c.counters.StaleBootTotal++
		return wire.ResultStaleBoot, true
	}
	if !newer {
		// Took over only because the current boot went quiet: a boot with an
		// earlier start time may then take the slot (clock stepped backwards,
		// or the current boot is gone).
		c.counters.TakeoverTotal++
	}
	failures := e.authFailures
	*e = *newEntry(b, recvTime)
	// The authentication failures seen for this node are a property of the
	// node, not of the process that happens to be sending, so they survive a
	// boot change.
	e.authFailures = failures
	c.counters.AppliedTotal++
	return wire.ResultApplied, true
}

// oldestExpiredLocked returns the agent_id with the oldest receipt among the
// entries that have been silent for longer than AgentExpiry.
func (c *Collector) oldestExpiredLocked(recvTime time.Time) (string, bool) {
	victim := ""
	var oldest time.Time
	for id, e := range c.agents {
		if recvTime.Sub(e.lastRecvTime) <= c.opts.AgentExpiry {
			continue
		}
		if victim == "" || e.lastRecvTime.Before(oldest) {
			victim, oldest = id, e.lastRecvTime
		}
	}
	return victim, victim != ""
}

func newEntry(b *wire.Batch, recvTime time.Time) *entry {
	return &entry{
		bootID:        b.BootID,
		bootStartedAt: b.BootStartedAt,
		lastSeq:       b.Seq,
		agentVersion:  b.AgentVersion,
		lastRecvTime:  recvTime,
		lastAttempt:   b.Attempt,
		lastAppliedAt: recvTime,
	}
}

func (c *Collector) bump(f func(*Counters)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f(&c.counters)
}

// errTrailingData reports a body holding more than one JSON value.
var errTrailingData = errors.New("unexpected data after the first JSON value")

// expectEOF consumes the rest of the body and reports an error unless nothing
// but whitespace follows the value the decoder has already read.
func expectEOF(dec *json.Decoder) error {
	_, err := dec.Token()
	switch {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		// Includes *http.MaxBytesError when the trailing data pushes the body
		// past the limit, which rejectBody turns into 413.
		return err
	default:
		return errTrailingData
	}
}

// rejectBody answers a body that could not be read as exactly one batch.
func (c *Collector) rejectBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		c.bump(func(n *Counters) { n.TooLargeTotal++ })
		writeError(w, http.StatusRequestEntityTooLarge, ErrRequestTooLarge)
		return
	}
	c.bump(func(n *Counters) { n.MalformedTotal++ })
	c.log.Warn("batch rejected", "reason", ErrMalformedJSON)
	writeError(w, http.StatusBadRequest, ErrMalformedJSON)
}

// jsonContentType reports whether the header names application/json. Any
// other or missing type is refused with 415 rather than guessed.
func jsonContentType(h string) bool {
	if h == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(h)
	if err != nil {
		return false
	}
	return mt == "application/json"
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
