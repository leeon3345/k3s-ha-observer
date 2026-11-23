package persist

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// Restore reads what the previous Hub instance left (ADR-007 D5, TASK-015
// Scope 4) and returns the engine state to start from and the closed incidents
// the dashboard lists. Wire it to the Hub's Restore option; the Hub calls it
// once, before its first Step.
//
//   - the open incidents come back under their own IDs, and the last stored
//     state of each Agent with them (engine.Restore). The grace of ADR-005 D1
//     holds back every new judgment until the Agents have had time to report;
//   - K4 gets an OBSERVER_START event naming the previous instance and its
//     last committed_at, so the gap in observation is on record;
//   - every incident that was open gets an observer_restart step, so its
//     history shows the stretch nobody watched.
//
// With no database configured it returns an empty state and no error. When the
// database cannot be reached it returns an empty state and the error; the Hub
// logs it and starts anyway, since a missing database is "storage degraded",
// not a reason to stay down. OBSERVER_START is queued in both cases and is
// written once the database answers.
func (s *Store) Restore(ctx context.Context) (engine.State, []api.Incident, error) {
	cfg := s.opts.Engine
	if s.Disabled() {
		return engine.New(cfg), nil, nil
	}
	now := s.opts.Now().UTC()

	conn, err := s.connect(ctx)
	if err != nil {
		s.noteFailure(err, kindConn)
		s.enqueueInternal(startEvent(now, "", time.Time{}, 0, "the database could not be read at start: no previous state restored"))
		return engine.New(cfg), nil, fmt.Errorf("restore: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	fail := func(err error) (engine.State, []api.Incident, error) {
		err = s.red.scrub(err)
		s.enqueueInternal(startEvent(now, "", time.Time{}, 0, "the database could not be read at start: no previous state restored"))
		return engine.New(cfg), nil, fmt.Errorf("restore: %w", err)
	}

	prevID, prevAt, err := previousInstance(ctx, conn, s.opts.HubInstanceID)
	if err != nil {
		return fail(err)
	}
	openRows, err := queryIncidents(ctx, conn, "WHERE open ORDER BY incident_id")
	if err != nil {
		return fail(err)
	}
	closedRows, err := queryIncidents(ctx, conn,
		"WHERE NOT open ORDER BY closed_at DESC NULLS LAST, incident_id LIMIT $1", int64(s.opts.Retention))
	if err != nil {
		return fail(err)
	}
	last, err := readLastStates(ctx, conn)
	if err != nil {
		return fail(err)
	}
	ids := make([]string, 0, len(openRows))
	for _, r := range openRows {
		ids = append(ids, r.ID)
	}
	seqs, err := readTransitionSeqs(ctx, conn, ids)
	if err != nil {
		return fail(err)
	}

	open := make([]engine.Incident, 0, len(openRows))
	for _, r := range openRows {
		open = append(open, r.toEngine())
	}
	closed := make([]api.Incident, 0, len(closedRows))
	for _, r := range closedRows {
		closed = append(closed, r.toAPI())
	}
	state := engine.Restore(cfg, open, last)

	// The next step of a restored incident continues its numbering.
	s.mu.Lock()
	for id, n := range seqs {
		if n > s.transSeq[id] {
			s.transSeq[id] = n
		}
	}
	s.mu.Unlock()

	events := []engine.Event{startEvent(now, prevID, prevAt, len(open), "")}
	gap := "no previous instance on record"
	if prevID != "" {
		gap = fmt.Sprintf("nobody watched after %s (previous instance %s); this instance started at %s",
			prevAt.UTC().Format(time.RFC3339Nano), prevID, now.Format(time.RFC3339Nano))
	}
	for _, inc := range open {
		events = append(events, engine.Event{
			At: now, Type: typeObserverRestart, Kind: inc.Key.Kind, Target: inc.Key.Target,
			IncidentID: inc.ID, Reason: ReasonObserverRestart, Detail: gap,
		})
	}
	s.enqueueInternal(events...)
	s.log.Info("state restored",
		"previous_instance", prevID, "open_incidents", len(open), "closed_incidents", len(closed))
	return state, closed, nil
}

// startEvent is the OBSERVER_START event of ADR-007 D5.
func startEvent(now time.Time, prevID string, prevAt time.Time, open int, note string) engine.Event {
	detail := note
	if note == "" {
		detail = "no previous instance on record"
		if prevID != "" {
			detail = fmt.Sprintf("previous_instance=%s previous_last_committed_at=%s",
				prevID, prevAt.UTC().Format(time.RFC3339Nano))
		}
		detail += fmt.Sprintf(" open_incidents_restored=%d", open)
	}
	return engine.Event{
		At: now, Type: engine.EventObserver, Kind: engine.KindObserver,
		Reason: ReasonObserverStart, Detail: detail,
	}
}

// previousInstance is the instance, other than this one, that committed last.
func previousInstance(ctx context.Context, conn *pgx.Conn, self string) (string, time.Time, error) {
	var id string
	var at time.Time
	err := conn.QueryRow(ctx, `SELECT hub_instance_id, last_committed_at FROM hub_instances
		WHERE hub_instance_id <> $1::text ORDER BY last_committed_at DESC LIMIT 1`, self).Scan(&id, &at)
	if err == pgx.ErrNoRows {
		return "", time.Time{}, nil
	}
	return id, at.UTC(), err
}

// readLastStates is the last stored state of every Agent and service. A row
// that has never had a transition applied (empty state) is left out.
func readLastStates(ctx context.Context, conn *pgx.Conn) (map[engine.TargetKey]string, error) {
	rows, err := conn.Query(ctx, `SELECT kind, target, state FROM targets_state
		WHERE state <> '' AND kind IN ($1::text, $2::text)`, engine.KindAgent, engine.KindService)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[engine.TargetKey]string{}
	for rows.Next() {
		var k engine.TargetKey
		var state string
		if err := rows.Scan(&k.Kind, &k.Target, &state); err != nil {
			return nil, err
		}
		out[k] = state
	}
	return out, rows.Err()
}

// readTransitionSeqs is the highest step number each incident has stored.
func readTransitionSeqs(ctx context.Context, conn *pgx.Conn, ids []string) (map[string]int, error) {
	out := map[string]int{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := conn.Query(ctx, `SELECT incident_id, max(transition_seq) FROM incident_transitions
		WHERE incident_id = ANY($1::text[]) GROUP BY incident_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int32
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = int(n)
	}
	return out, rows.Err()
}
