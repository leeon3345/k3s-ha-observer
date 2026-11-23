package persist

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// keepInstances is how many Hub instance rows are kept. Two are needed to
// answer "who ran before me"; the rest are history.
const keepInstances = 50

// prune enforces the retention of ADR-007 D2: the most recent Retention
// incidents (the oldest closed ones go first, an open incident is never
// removed) and the most recent Retention observer events. The steps of a
// removed incident go with it (ON DELETE CASCADE). Each removed row is
// counted in Status.Pruned, since a bundle for an older range must say its
// range was cut (ADR-007 D4).
func (s *Store) prune(ctx context.Context, conn *pgx.Conn) error {
	var total int64
	tag, err := conn.Exec(ctx, `DELETE FROM incidents WHERE incident_id IN (
			SELECT incident_id FROM incidents WHERE NOT open
			ORDER BY closed_at, incident_id
			LIMIT GREATEST((SELECT count(*) FROM incidents) - $1::bigint, 0))`, int64(s.opts.Retention))
	if err != nil {
		return err
	}
	total += tag.RowsAffected()

	tag, err = conn.Exec(ctx, `DELETE FROM observer_events WHERE (hub_instance_id, event_seq) IN (
			SELECT hub_instance_id, event_seq FROM observer_events
			ORDER BY received_at, hub_instance_id, event_seq
			LIMIT GREATEST((SELECT count(*) FROM observer_events) - $1::bigint, 0))`, int64(s.opts.Retention))
	if err != nil {
		return err
	}
	total += tag.RowsAffected()

	if _, err := conn.Exec(ctx, `DELETE FROM hub_instances WHERE hub_instance_id IN (
			SELECT hub_instance_id FROM hub_instances ORDER BY started_at DESC OFFSET $1::bigint)
		AND hub_instance_id <> $2::text`, int64(keepInstances), s.opts.HubInstanceID); err != nil {
		return err
	}

	if total > 0 {
		s.mu.Lock()
		s.st.Pruned += uint64(total)
		s.mu.Unlock()
		s.log.Info("old rows removed for retention", "rows", total, "retention", s.opts.Retention)
	}
	return nil
}

// Prune removes old rows now, outside the writer's schedule. The writer calls
// the same code every PruneEvery.
func (s *Store) Prune(ctx context.Context) error {
	if s.Disabled() {
		return nil
	}
	conn, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	return s.red.scrub(s.prune(ctx, conn))
}
