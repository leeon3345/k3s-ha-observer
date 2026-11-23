package persist

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// Export is the database's share of an evidence bundle (ADR-007 D4): the K3
// and K4 rows of the requested range, what is still waiting to be stored, and
// where the stored history really begins. The Hub merges it with its memory.
// Metrics are not here: they are the memory's 15 minutes (TASK-015 Scope 6).
type Export struct {
	Incidents []api.Incident
	Events    []api.Event
	// Pending are the incidents with events not yet stored ("저장 대기").
	Pending []string
	// Gaps are the stretches of the range the stored history does not cover.
	Gaps  []api.Gap
	Notes []string
}

// Export reads the incidents that were open at any time in [since, until) and
// the events with since <= at < until. It opens its own short connection, so a
// bundle request never waits behind the writer. An error means the bundle has
// no database share; the caller says so in the bundle.
func (s *Store) Export(ctx context.Context, since, until time.Time) (Export, error) {
	var out Export
	if s.Disabled() {
		return out, nil
	}
	pending := s.PendingIncidents()
	out.Pending = sortedKeys(pending)
	if len(out.Pending) > 0 {
		out.Notes = append(out.Notes, "pending, not yet stored: "+strings.Join(out.Pending, ", "))
	}
	st := s.Status()
	if st.State != StateOK {
		out.Notes = append(out.Notes, fmt.Sprintf("storage %s: the stored history may be missing the newest events", st.State))
	}

	conn, err := s.dial(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	since, until = since.UTC(), until.UTC()
	rows, err := queryIncidents(ctx, conn,
		"WHERE opened_at < $2::timestamptz AND (open OR closed_at >= $1::timestamptz) ORDER BY opened_at, incident_id",
		since, until)
	if err != nil {
		return out, s.red.scrub(err)
	}
	for _, r := range rows {
		out.Incidents = append(out.Incidents, r.toAPI())
	}

	events, err := readEvents(ctx, conn, since, until)
	if err != nil {
		return out, s.red.scrub(err)
	}
	out.Events = events

	gaps, err := s.retentionGaps(ctx, conn, since, until)
	if err != nil {
		return out, s.red.scrub(err)
	}
	out.Gaps = gaps
	return out, nil
}

// readEvents joins the two event tables into the API's one list, oldest first.
func readEvents(ctx context.Context, conn *pgx.Conn, since, until time.Time) ([]api.Event, error) {
	var out []api.Event

	rows, err := conn.Query(ctx, `SELECT received_at, type, kind, target, from_state, to_state, reason, detail
		FROM observer_events WHERE received_at >= $1::timestamptz AND received_at < $2::timestamptz`, since, until)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e api.Event
		if err := rows.Scan(&e.At, &e.Type, &e.Kind, &e.Target, &e.From, &e.To, &e.Reason, &e.Detail); err != nil {
			rows.Close()
			return nil, err
		}
		e.At = e.At.UTC()
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = conn.Query(ctx, `SELECT t.received_at, t.type, i.kind, i.target, t.from_state, t.to_state, t.reason, t.detail, t.incident_id
		FROM incident_transitions t JOIN incidents i USING (incident_id)
		WHERE t.received_at >= $1::timestamptz AND t.received_at < $2::timestamptz`, since, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e api.Event
		var typ string
		if err := rows.Scan(&e.At, &typ, &e.Kind, &e.Target, &e.From, &e.To, &e.Reason, &e.Detail, &e.IncidentID); err != nil {
			return nil, err
		}
		e.At = e.At.UTC()
		if typ == ReasonObserverRestart {
			e.Type, e.Reason = engine.EventObserver, ReasonObserverRestart
		} else {
			e.Type = "incident_" + typ
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// retentionGaps says where the stored history starts. A table at its
// retention limit has lost its oldest rows, so it starts at its oldest
// remaining row; a table below the limit has lost nothing and starts when the
// first Hub instance recorded itself. A request that begins earlier gets a gap.
func (s *Store) retentionGaps(ctx context.Context, conn *pgx.Conn, since, until time.Time) ([]api.Gap, error) {
	var first *time.Time
	if err := conn.QueryRow(ctx, `SELECT min(started_at) FROM hub_instances`).Scan(&first); err != nil {
		return nil, err
	}
	var gaps []api.Gap
	add := func(section string, from *time.Time, reason string) {
		start := time.Time{}
		switch {
		case from != nil:
			start = from.UTC()
		case first != nil:
			start = first.UTC()
		default:
			return
		}
		if !since.Before(start) {
			return
		}
		to := start
		if until.Before(to) {
			to = until
		}
		gaps = append(gaps, api.Gap{Section: section, From: since, To: to, Reason: reason})
	}

	var n int64
	var oldest *time.Time
	if err := conn.QueryRow(ctx, `SELECT count(*), min(received_at) FROM observer_events`).Scan(&n, &oldest); err != nil {
		return nil, err
	}
	if n >= int64(s.opts.Retention) {
		add("events", oldest, fmt.Sprintf("older than the stored history: only the most recent %d events are kept", s.opts.Retention))
	} else {
		add("events", nil, "before the database recorded its first Hub instance")
	}

	oldest = nil
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM incidents`).Scan(&n); err != nil {
		return nil, err
	}
	if n >= int64(s.opts.Retention) {
		if err := conn.QueryRow(ctx, `SELECT min(closed_at) FROM incidents WHERE NOT open`).Scan(&oldest); err != nil {
			return nil, err
		}
		add("incidents", oldest, fmt.Sprintf("older than the stored history: only the most recent %d incidents are kept", s.opts.Retention))
	} else {
		add("incidents", nil, "before the database recorded its first Hub instance")
	}
	return gaps, nil
}
