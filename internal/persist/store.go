// Package persist keeps the incident and observer-event history of the Hub in
// an external PostgreSQL (TASK-015, ADR-007 F-2): K3 (incidents and their
// steps) and K4 (observer events). Metrics and probe results (K1·K2) stay in
// memory; their stored form is stage 3.
//
// The Hub decides in memory first, so nothing here sits on the detection path.
// Enqueue only appends to a bounded queue and returns; one writer goroutine
// writes the queue to the database in order, one transaction per Step's
// events, and retries with backoff when the database is slow or away. While it
// retries, the storage state is "degraded" and the incidents still queued are
// "pending". Receiving, detecting and the dashboard go on regardless.
//
// A write that is repeated is harmless. The writer numbers every step before
// the first attempt (transition_seq per incident, event_seq per Hub instance),
// so each attempt of the same transaction carries the same keys and the
// database's unique keys turn the second one into a no-op (ADR-007 D3-3). That
// covers the case a crash or a lost connection leaves open: the commit may or
// may not have happened.
//
// The connection string is read from a mounted Secret file, must say
// sslmode=verify-full, and never appears in a log line, an error or Status;
// only the host is kept (ADR-007 Security).
package persist

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// Storage states (ADR-007 U1).
const (
	StateOK       = "ok"
	StateDegraded = "degraded"
	StateDisabled = "disabled"
)

// Defaults of the Options. The numbers are ADR-007 D2's initial values, which
// the experiments may change.
const (
	DefaultLockTimeout    = 5 * time.Second // Q4: one retry fits in the 10s save period
	DefaultQueueLimit     = 1000
	DefaultRetention      = 1000
	DefaultBackoffMin     = time.Second
	DefaultBackoffMax     = 30 * time.Second
	DefaultPruneEvery     = 10 * time.Second
	DefaultPingEvery      = 10 * time.Second
	DefaultConnectTimeout = 10 * time.Second
	// softFailures is how many lock-wait failures in a row make the state
	// degraded. A connection failure makes it degraded at once.
	softFailures = 3
	// maxAttempts is how often a write the database refuses for a reason a
	// retry cannot cure (a data error) is tried before it is dropped, so one
	// bad row cannot stop every later one.
	maxAttempts = 3
)

// Options configures a Store. Only DSNFile is required in production; the rest
// have defaults, and several exist for tests.
type Options struct {
	// DSNFile is the mounted Secret file holding the connection string
	// (OBSERVER_DB_DSN_FILE). Missing or empty means no database: the Store is
	// disabled and keeps nothing.
	DSNFile string
	// HubInstanceID identifies this Hub process; the Hub passes its boot_id.
	// It is stored with every row.
	HubInstanceID string
	// Engine is the engine configuration Restore builds the state with. The
	// incident ID prefix is filled in from HubInstanceID when it is empty.
	Engine engine.Config
	// LockTimeout bounds how long a transaction waits for a row lock before
	// it rolls back and retries. Default 5s.
	LockTimeout time.Duration
	// QueueLimit bounds the events waiting to be written. Over it, the oldest
	// are dropped with a K4 note and a log line. Default 1000.
	QueueLimit int
	// Retention is how many incidents and how many observer events are kept
	// (ADR-007 D2). Default 1000 each.
	Retention int
	// Logger receives the Store's lines. Nil discards them.
	Logger *slog.Logger
	// Now is the Hub clock for the events the Store makes itself. Default
	// time.Now.
	Now func() time.Time

	// BackoffMin and BackoffMax bound the wait between attempts. PruneEvery
	// is how often old rows are removed, PingEvery how often an idle
	// connection is checked. ConnectTimeout bounds one connection attempt.
	BackoffMin     time.Duration
	BackoffMax     time.Duration
	PruneEvery     time.Duration
	PingEvery      time.Duration
	ConnectTimeout time.Duration

	// AllowPlaintext accepts a connection string without sslmode=verify-full.
	// For tests against a local PostgreSQL only; the Hub never sets it.
	AllowPlaintext bool
}

func (o Options) withDefaults() Options {
	if o.LockTimeout <= 0 {
		o.LockTimeout = DefaultLockTimeout
	}
	if o.QueueLimit <= 0 {
		o.QueueLimit = DefaultQueueLimit
	}
	if o.Retention <= 0 {
		o.Retention = DefaultRetention
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = DefaultBackoffMin
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = max(DefaultBackoffMax, o.BackoffMin)
	}
	if o.PruneEvery <= 0 {
		o.PruneEvery = DefaultPruneEvery
	}
	if o.PingEvery <= 0 {
		o.PingEvery = DefaultPingEvery
	}
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = DefaultConnectTimeout
	}
	if o.Engine.IDPrefix == "" && len(o.HubInstanceID) >= 8 {
		o.Engine.IDPrefix = o.HubInstanceID[:8]
	}
	return o
}

// Status is the Store's state for /diag and the dashboard (ADR-007 U1). It
// holds no connection string and no password; Host is the database host name.
type Status struct {
	// State is ok, degraded or disabled.
	State string `json:"storage"`
	// Host is the database host name, nothing else of the connection string.
	Host          string `json:"host,omitempty"`
	HubInstanceID string `json:"hub_instance_id,omitempty"`

	// QueuedEvents is how many events wait to be written, PendingIncidents how
	// many incidents they concern.
	QueuedEvents     int `json:"queued_events"`
	PendingIncidents int `json:"pending_incidents"`

	// Committed counts transactions written, Retries the attempts that had to
	// be repeated, Dropped the events given up (queue overflow, or a write the
	// database refuses for good), Pruned the rows removed for retention.
	Committed uint64 `json:"committed"`
	Retries   uint64 `json:"retries"`
	Dropped   uint64 `json:"dropped"`
	Pruned    uint64 `json:"pruned"`

	ConsecutiveFailures int `json:"consecutive_failures"`
	// LastError is the last failure with every secret removed.
	LastError       string    `json:"last_error,omitempty"`
	LastCommittedAt time.Time `json:"last_committed_at,omitzero"`
	DegradedSince   time.Time `json:"degraded_since,omitzero"`
}

// Store writes the incident and event history to PostgreSQL and reads it back.
type Store struct {
	opts     Options
	log      *slog.Logger
	disabled bool
	host     string
	cfg      *pgx.ConnConfig
	red      *redactor

	mu       sync.Mutex
	queue    []*item
	queued   int
	inflight *item
	transSeq map[string]int // per incident: the last transition_seq handed out
	eventSeq int64
	st       Status
	started  time.Time

	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

// Open reads the connection string and starts the writer. It returns a usable
// Store in every case but a connection string the Store refuses:
//
//   - no DSN file: the Store is disabled; everything is a no-op, the Hub keeps
//     its state in memory;
//   - the database cannot be reached or the schema cannot be applied: the
//     Store is degraded and the writer keeps trying;
//   - a connection string that cannot be parsed or does not verify the server:
//     an error (ErrInvalidDSN, ErrInsecureDSN) and a nil Store. The Hub should
//     refuse to start, because that is a configuration to fix, not a database
//     to wait for.
//
// ctx bounds the first connection attempt only. Close stops the writer.
func Open(ctx context.Context, opts Options) (*Store, error) {
	opts = opts.withDefaults()
	s := &Store{
		opts:     opts,
		log:      opts.Logger,
		transSeq: map[string]int{},
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	s.st.HubInstanceID = opts.HubInstanceID

	dsn, err := readDSN(opts.DSNFile)
	switch {
	case errors.Is(err, errNoDSN):
		s.disabled = true
		s.st.State = StateDisabled
		close(s.done)
		s.log.Info("storage disabled: no connection string file", "path", opts.DSNFile)
		return s, nil
	case err != nil:
		return nil, err
	}
	cfg, red, err := parseDSN(dsn, opts.AllowPlaintext)
	if err != nil {
		return nil, err
	}
	// A transaction-mode pooler cannot keep prepared statements between
	// statements, so none are used: every statement is sent unnamed.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	s.cfg, s.red, s.host = cfg, red, cfg.Host
	s.st.Host = cfg.Host
	s.st.State = StateDegraded

	// First attempt, so a healthy database makes the Store "ok" before Restore
	// reads from it. A failure is not an error: the writer retries.
	if conn, err := s.connect(ctx); err != nil {
		s.noteFailure(err, kindConn)
		s.log.Warn("storage degraded: cannot reach the database at start", "host", s.host, "error", err.Error())
	} else {
		_ = conn.Close(context.WithoutCancel(ctx))
		s.noteSuccess()
	}
	go s.run()
	return s, nil
}

// Close stops the writer after it has tried to write what is queued, for as
// long as ctx allows. Anything still queued then is lost, which is the
// ADR-007 D3-3 limit of "저장 대기" data.
func (s *Store) Close(ctx context.Context) error {
	if s == nil || s.disabled {
		return nil
	}
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		for {
			s.mu.Lock()
			empty := len(s.queue) == 0 && s.inflight == nil
			s.mu.Unlock()
			if empty {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	<-flushed
	s.stopOnce.Do(func() { close(s.stop) })
	select {
	case <-s.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	left := s.queued
	s.mu.Unlock()
	if left > 0 {
		return fmt.Errorf("persist: closed with %d events not written", left)
	}
	return nil
}

// Disabled reports whether no database is configured.
func (s *Store) Disabled() bool { return s == nil || s.disabled }

// Status returns the state and the counters.
func (s *Store) Status() Status {
	if s == nil {
		return Status{State: StateDisabled}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.st
	out.QueuedEvents = s.queued
	out.PendingIncidents = len(s.pendingLocked())
	return out
}

// PendingIncidents returns the IDs of the incidents with events not yet
// written, which the API shows as "저장 대기" (TASK-015 Scope 2).
func (s *Store) PendingIncidents() map[string]bool {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingLocked()
}

func (s *Store) pendingLocked() map[string]bool {
	out := map[string]bool{}
	add := func(it *item) {
		if it == nil {
			return
		}
		for _, r := range it.recs {
			if r.kind == recTransition {
				out[r.ev.IncidentID] = true
			}
		}
	}
	add(s.inflight)
	for _, it := range s.queue {
		add(it)
	}
	return out
}

// sortedKeys is a small helper for deterministic output.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
