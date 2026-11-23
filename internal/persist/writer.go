package persist

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// failKind says what a failed write needs.
type failKind int

const (
	// kindConn: the connection is gone or unusable. Reconnect.
	kindConn failKind = iota
	// kindLock: a deadlock, a lock wait that timed out, a statement timeout
	// or a serialization failure. The transaction was rolled back; the
	// connection is fine. Try again.
	kindLock
	// kindPermanent: the database refuses this data (a constraint or a data
	// error). A retry will not change that.
	kindPermanent
)

// classify reads the PostgreSQL error code. Anything that is not a PostgreSQL
// error is a connection problem.
func classify(err error) failKind {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return kindConn
	}
	switch pg.Code {
	case "40P01", // deadlock_detected
		"55P03", // lock_not_available (lock_timeout)
		"40001", // serialization_failure
		"57014": // query_canceled (statement_timeout)
		return kindLock
	}
	if len(pg.Code) >= 2 {
		switch pg.Code[:2] {
		case "22", "23", "42": // data exception, integrity constraint, syntax or missing object
			return kindPermanent
		}
	}
	// Class 08 (connection), 53 (resources), 57 (operator intervention, a
	// restart) and anything unknown: start over on a new connection.
	return kindConn
}

// dial opens one connection without touching the schema.
func (s *Store) dial(ctx context.Context) (*pgx.Conn, error) {
	cctx, cancel := context.WithTimeout(ctx, s.opts.ConnectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(cctx, s.cfg.Copy())
	if err != nil {
		return nil, s.red.scrub(err)
	}
	return conn, nil
}

// connect opens a connection, applies the migrations and records this Hub
// instance. The writer calls it after every lost connection, and Restore
// calls it once.
func (s *Store) connect(ctx context.Context) (*pgx.Conn, error) {
	conn, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, s.opts.ConnectTimeout)
	defer cancel()
	if err := migrate(cctx, conn); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, s.red.scrub(err)
	}
	if _, err := conn.Exec(cctx, `INSERT INTO hub_instances (hub_instance_id, started_at, last_committed_at)
		VALUES ($1::text, $2::timestamptz, clock_timestamp())
		ON CONFLICT (hub_instance_id) DO UPDATE SET last_committed_at = clock_timestamp()`,
		s.opts.HubInstanceID, s.startedAt()); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, s.red.scrub(err)
	}
	return conn, nil
}

func (s *Store) startedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started.IsZero() {
		s.started = s.opts.Now().UTC()
	}
	return s.started
}

// sleep waits d, and reports false if the Store was stopped meanwhile.
func (s *Store) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// run is the writer goroutine: one connection, one item at a time, in order.
func (s *Store) run() {
	defer close(s.done)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	var conn *pgx.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close(context.Background())
		}
	}()
	backoff := s.opts.BackoffMin
	lastPing := time.Now()
	lastPrune := time.Now()

	for ctx.Err() == nil {
		if conn == nil {
			c, err := s.connect(ctx)
			if err != nil {
				s.noteFailure(err, kindConn)
				if !s.sleep(ctx, backoff) {
					return
				}
				backoff = min(backoff*2, s.opts.BackoffMax)
				continue
			}
			conn, backoff = c, s.opts.BackoffMin
			s.noteSuccess()
		}

		it := s.head()
		if it == nil {
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			case <-time.After(s.opts.PingEvery):
				if err := conn.Ping(ctx); err != nil {
					s.noteFailure(s.red.scrub(err), kindConn)
					_ = conn.Close(context.WithoutCancel(ctx))
					conn = nil
					continue
				}
				s.noteSuccess()
				lastPing = time.Now()
			}
			if time.Since(lastPrune) >= s.opts.PruneEvery {
				lastPrune = time.Now()
				if err := s.prune(ctx, conn); err != nil && ctx.Err() == nil {
					s.noteFailure(s.red.scrub(err), classify(err))
				}
			}
			_ = lastPing
			continue
		}

		err := s.write(ctx, conn, it)
		if err == nil {
			s.finish(it)
			s.noteCommitted()
			backoff = s.opts.BackoffMin
			if time.Since(lastPrune) >= s.opts.PruneEvery {
				lastPrune = time.Now()
				if err := s.prune(ctx, conn); err != nil && ctx.Err() == nil {
					s.noteFailure(s.red.scrub(err), classify(err))
				}
			}
			continue
		}
		if ctx.Err() != nil {
			return
		}
		kind := classify(err)
		clean := s.red.scrub(err)
		s.noteFailure(clean, kind)
		s.countRetry()
		switch kind {
		case kindLock:
			// Rolled back; the same connection serves the retry.
			s.log.Warn("write rolled back; retrying", "reason", clean.Error(), "item", it.describe())
			if !s.sleep(ctx, s.opts.BackoffMin) {
				return
			}
		case kindPermanent:
			it.attempts++
			if it.attempts >= maxAttempts {
				s.log.Error("write refused by the database; giving the events up",
					"error", clean.Error(), "item", it.describe())
				s.giveUp(it)
				continue
			}
			s.log.Warn("write refused by the database; retrying", "error", clean.Error(), "attempt", it.attempts)
			if !s.sleep(ctx, s.opts.BackoffMin) {
				return
			}
		default:
			s.log.Warn("write failed; reconnecting", "error", clean.Error(), "item", it.describe())
			_ = conn.Close(context.WithoutCancel(ctx))
			conn = nil
			if !s.sleep(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, s.opts.BackoffMax)
		}
	}
}

// giveUp drops an item the database refuses.
func (s *Store) giveUp(it *item) {
	n := it.events()
	s.finish(it)
	s.mu.Lock()
	s.st.Dropped += uint64(n)
	s.mu.Unlock()
}

func (s *Store) countRetry() {
	s.mu.Lock()
	s.st.Retries++
	s.mu.Unlock()
}

// noteFailure records a failed attempt. A connection failure makes the state
// degraded at once; a lock failure only after softFailures in a row, since a
// single deadlock that the retry cures is not a storage problem.
func (s *Store) noteFailure(err error, kind failKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.ConsecutiveFailures++
	if err != nil {
		s.st.LastError = s.red.clean(err.Error())
	}
	if kind == kindLock && s.st.ConsecutiveFailures < softFailures {
		return
	}
	if s.st.DegradedSince.IsZero() {
		s.st.DegradedSince = s.opts.Now().UTC()
		s.log.Warn("storage degraded", "host", s.host, "error", s.st.LastError)
	}
	s.st.State = StateDegraded
}

// noteSuccess records that the database answered. If the state was degraded,
// the stretch is written to K4 once the database is back (ADR-007 U1: "DB 장애
// 구간은 복구 뒤 K4에 기록한다").
func (s *Store) noteSuccess() {
	s.mu.Lock()
	var ev *engine.Event
	if s.st.State == StateDegraded && !s.st.DegradedSince.IsZero() {
		now := s.opts.Now().UTC()
		ev = &engine.Event{
			At:     s.st.DegradedSince,
			Type:   engine.EventObserver,
			Kind:   engine.KindObserver,
			Reason: ReasonStorageDegraded,
			Detail: fmt.Sprintf("storage degraded from %s to %s (%s); last error: %s",
				s.st.DegradedSince.Format(time.RFC3339), now.Format(time.RFC3339),
				now.Sub(s.st.DegradedSince).Round(time.Second), s.st.LastError),
		}
		s.log.Info("storage ok again", "degraded_for", now.Sub(s.st.DegradedSince).Round(time.Second).String())
	}
	s.st.State = StateOK
	s.st.DegradedSince = time.Time{}
	s.st.ConsecutiveFailures = 0
	s.mu.Unlock()
	if ev != nil {
		s.enqueueInternal(*ev)
	}
}

func (s *Store) noteCommitted() {
	s.mu.Lock()
	s.st.Committed++
	s.st.LastCommittedAt = time.Now().UTC()
	s.mu.Unlock()
	s.noteSuccess()
}
