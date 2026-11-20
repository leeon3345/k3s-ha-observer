// Package collector implements the Hub receive path: POST /v1/batches and the
// in-memory table that holds the current boot of each agent.
//
// The table keeps exactly one entry per agent_id (the current boot). It never
// accumulates a list of previous boots and there is no periodic cleanup
// goroutine; entries are evicted only when the table is full
// (TASK-001 "현재 boot 판정").
package collector

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Error codes returned as {"error":"<code>"}. These stay here rather than in
// wire: the Agent does not branch on them, it only classifies the status code
// (TASK-003 Scope 3).
const (
	ErrShuttingDown     = "shutting_down"
	ErrAgentTableFull   = "agent_table_full"
	ErrMalformedJSON    = "malformed_json"
	ErrRequestTooLarge  = "request_too_large"
	ErrUnsupportedMedia = "unsupported_media_type"
	ErrMethodNotAllowed = "method_not_allowed"
)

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
}

// Counters are the Hub receive counters exposed on GET /diag.
type Counters struct {
	ReceivedTotal         uint64 `json:"received_total"`
	AppliedTotal          uint64 `json:"applied_total"`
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
	// ClockBackwardTotal counts batches whose boot_started_at is after their
	// agent_time: the Agent clock stepped backwards while the process was
	// running. TASK-001 rejected those with 400; ADR-005 D5 accepts them and
	// records the clock jump here instead, because a rejected batch is not a
	// heartbeat and a clock problem alone must not make a live node
	// Unreachable (TASK-004 Scope 4).
	ClockBackwardTotal uint64 `json:"clock_backward_total"`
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
}

// Snapshot is a consistent copy of the Hub receive state.
type Snapshot struct {
	Agents   []AgentView
	Counters Counters
}

type entry struct {
	bootID        string
	bootStartedAt time.Time
	lastSeq       uint64
	agentVersion  string
	lastRecvTime  time.Time
	// lastAppliedAt advances only on an applied batch. The boot-takeover rule
	// reads it, so a stream of stale batches cannot keep a boot "current".
	lastAppliedAt time.Time
}

// Collector holds the Hub receive state.
type Collector struct {
	opts Options
	log  *slog.Logger

	shuttingDown atomic.Bool

	mu       sync.Mutex
	agents   map[string]*entry
	counters Counters
}

// New returns a Collector. Options without Now or Logger get working defaults.
func New(opts Options) *Collector {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Collector{
		opts:   opts,
		log:    log,
		agents: make(map[string]*entry),
	}
}

// SetShuttingDown switches the receive path to 503. Shutdown calls this before
// http.Server.Shutdown so in-flight senders see a retryable refusal rather
// than a dropped connection (TASK-001 Scope 7, ADR-001 D1 "정상 종료").
func (c *Collector) SetShuttingDown(v bool) { c.shuttingDown.Store(v) }

// Snapshot copies the agent table and the counters.
func (c *Collector) Snapshot() Snapshot {
	now := c.opts.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Snapshot{Counters: c.counters, Agents: make([]AgentView, 0, len(c.agents))}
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
		})
	}
	return s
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

	// The batch is valid, so agent_id is safe to log from here on.
	if b.ClockWentBackward() {
		c.bump(func(n *Counters) { n.ClockBackwardTotal++ })
		c.log.Warn("agent clock stepped backwards",
			"agent_id", b.AgentID, "seq", b.Seq,
			"boot_started_at", b.BootStartedAt.UTC(), "agent_time", b.AgentTime.UTC())
	}

	result, ok := c.apply(&b, recvTime)
	if !ok {
		c.log.Warn("agent table full", "agent_id", b.AgentID)
		writeError(w, http.StatusServiceUnavailable, ErrAgentTableFull)
		return
	}
	// One body shape for all four results (TASK-004 Scope 3). Excluded stays
	// zero because this build excludes no samples, and the target list is
	// empty until TASK-007 builds one: an Agent that sent no targets_version
	// gets the same empty version back and so asks for nothing
	// (ADR-002 D5, ADR-007 D3-1).
	writeJSON(w, http.StatusOK, wire.Response{Result: result})
}

// apply runs the current-boot decision table. It is the only place that
// mutates shared state, it holds the lock for the whole decision, and it does
// no decoding or outbound calls (ADR-001 D1 "전제").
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

	if e.bootID == b.BootID {
		if b.Seq <= e.lastSeq {
			// A batch the client gave up on can still arrive late and out of
			// order (ADR-001 D3 "이유"). Receipt is recorded, state is not.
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
	*e = *newEntry(b, recvTime)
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
