package persist

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// maxEvidenceBytes is ADR-007 D2's bound on the evidence stored with an
// incident. The engine already fits its evidence to its own limit; this is the
// bound the database row keeps even if a caller passed something larger.
const maxEvidenceBytes = 2048

// statementTimeout bounds one statement, so a stuck connection cannot hold a
// transaction open for good. The lock wait has its own, shorter limit.
const statementTimeout = 30 * time.Second

// write stores one item in one transaction (ADR-007 D3-3):
//
//  1. the rows of the targets the item changes are locked with
//     SELECT … FOR UPDATE, in (kind, target) order, so two writers that touch
//     the same targets take the locks in the same order and cannot deadlock on
//     each other, and a second Hub writing the same target waits;
//  2. then, in the order of the events, the target state, the incident, the
//     incident step and the K4 row are written;
//  3. every insert carries its own unique key and ignores a conflict, so a
//     repeat of the same item changes nothing.
func (s *Store) write(ctx context.Context, conn *pgx.Conn, it *item) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL lock_timeout = %d", s.opts.LockTimeout.Milliseconds())); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", statementTimeout.Milliseconds())); err != nil {
		return err
	}

	for _, k := range lockKeys(it) {
		if err := lockTarget(ctx, tx, k, s.opts.HubInstanceID); err != nil {
			return err
		}
	}
	for _, r := range it.recs {
		if err := s.apply(ctx, tx, r, it); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE hub_instances SET last_committed_at = clock_timestamp() WHERE hub_instance_id = $1::text`,
		s.opts.HubInstanceID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type targetKey struct{ kind, target string }

// lockKeys is every target the item changes, sorted. Observer events change
// no target, so they take no lock.
func lockKeys(it *item) []targetKey {
	seen := map[targetKey]bool{}
	for _, r := range it.recs {
		switch r.kind {
		case recState, recTransition:
			if r.ev.Type == typeObserverRestart || r.ev.Target == "" {
				continue
			}
			seen[targetKey{r.ev.Kind, r.ev.Target}] = true
		}
	}
	keys := make([]targetKey, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		return keys[i].target < keys[j].target
	})
	return keys
}

// lockTarget makes sure the target's row exists and locks it. The insert comes
// first and ignores a conflict; the SELECT … FOR UPDATE that follows is what
// takes the lock, waiting for another transaction that holds it.
func lockTarget(ctx context.Context, tx pgx.Tx, k targetKey, instance string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO targets_state (kind, target, state, since, updated_at, committed_at, hub_instance_id)
		VALUES ($1::text, $2::text, '', 'epoch', 'epoch', clock_timestamp(), $3::text)
		ON CONFLICT (kind, target) DO NOTHING`, k.kind, k.target, instance); err != nil {
		return err
	}
	var one int
	return tx.QueryRow(ctx, `SELECT 1 FROM targets_state WHERE kind = $1::text AND target = $2::text FOR UPDATE`,
		k.kind, k.target).Scan(&one)
}

func (s *Store) apply(ctx context.Context, tx pgx.Tx, r rec, it *item) error {
	ev := r.ev
	at := ev.At.UTC()
	switch r.kind {
	case recObserver:
		return insertEvent(ctx, tx, s.opts.HubInstanceID, r)
	case recState:
		if err := setTargetState(ctx, tx, ev.Kind, ev.Target, ev.To, at, s.opts.HubInstanceID); err != nil {
			return err
		}
		return insertEvent(ctx, tx, s.opts.HubInstanceID, r)
	}

	// An incident step.
	if ev.Type != typeObserverRestart {
		if err := s.writeIncident(ctx, tx, ev, it); err != nil {
			return err
		}
		if err := setTargetState(ctx, tx, ev.Kind, ev.Target, ev.To, at, s.opts.HubInstanceID); err != nil {
			return err
		}
	}
	return insertTransition(ctx, tx, s.opts.HubInstanceID, r)
}

func setTargetState(ctx context.Context, tx pgx.Tx, kind, target, state string, at time.Time, instance string) error {
	if target == "" || state == "" {
		return nil
	}
	// Only a change not older than the row's own applies, so a repeat of an
	// older item cannot turn the state back.
	_, err := tx.Exec(ctx, `UPDATE targets_state SET
			since = CASE WHEN state = $3::text THEN since ELSE $4::timestamptz END,
			state = $3::text,
			updated_at = $4::timestamptz,
			committed_at = clock_timestamp(),
			hub_instance_id = $5::text
		WHERE kind = $1::text AND target = $2::text AND updated_at <= $4::timestamptz`,
		kind, target, state, at, instance)
	return err
}

func insertEvent(ctx context.Context, tx pgx.Tx, instance string, r rec) error {
	ev := r.ev
	_, err := tx.Exec(ctx, `INSERT INTO observer_events
			(hub_instance_id, event_seq, type, kind, target, from_state, to_state, reason, detail, received_at, committed_at)
		VALUES ($1::text, $2::bigint, $3::text, $4::text, $5::text, $6::text, $7::text, $8::text, $9::text, $10::timestamptz, clock_timestamp())
		ON CONFLICT (hub_instance_id, event_seq) DO NOTHING`,
		instance, r.seq, ev.Type, ev.Kind, ev.Target, ev.From, ev.To, ev.Reason, ev.Detail, ev.At.UTC())
	return err
}

// transitionType is the step name stored with an incident step.
func transitionType(evType string) string {
	switch evType {
	case engine.EventIncidentOpened:
		return "opened"
	case engine.EventIncidentUpdated:
		return "updated"
	case engine.EventIncidentClosed:
		return "closed"
	}
	return ReasonObserverRestart
}

func insertTransition(ctx context.Context, tx pgx.Tx, instance string, r rec) error {
	ev := r.ev
	var observed any
	if ev.Evidence != nil && !ev.Evidence.ResultAt.IsZero() {
		observed = ev.Evidence.ResultAt.UTC()
	}
	// The incident row is written just before in the same transaction. The
	// EXISTS makes a step for an incident the database no longer holds (it was
	// pruned, or its opening was dropped from the queue) a no-op instead of a
	// foreign-key error that no retry could cure.
	_, err := tx.Exec(ctx, `INSERT INTO incident_transitions
			(incident_id, transition_seq, type, from_state, to_state, reason, detail, observed_at, received_at, committed_at, hub_instance_id)
		SELECT $1::text, $2::integer, $3::text, $4::text, $5::text, $6::text, $7::text, $8::timestamptz, $9::timestamptz, clock_timestamp(), $10::text
		WHERE EXISTS (SELECT 1 FROM incidents WHERE incident_id = $1::text)
		ON CONFLICT (incident_id, transition_seq) DO NOTHING`,
		ev.IncidentID, int32(r.seq), transitionType(ev.Type), ev.From, ev.To, ev.Reason, ev.Detail, observed, ev.At.UTC(), instance)
	return err
}

// incidentRow is the incidents table as Go values.
type incidentRow struct {
	ID, Kind, Target                     string
	Open                                 bool
	Severity, MaxSeverity, Class         string
	OpenedAt, FirstSignalAt, RecoveredAt time.Time
	ClosedAt                             time.Time
	Recurrence                           bool
	PreviousID, NodeIncidentID           string
	AffectedServices, DependencyOf       []string
	SeverityChanges                      []engine.SeverityChange
	// Evidence is what the incident opened on and never changes; RecoveryEvidence
	// is what it closed on, nil until then (TASK-017). Both live in the one
	// evidence JSON column: the second as the member recovery_evidence.
	Evidence               engine.Evidence
	RecoveryEvidence       *engine.Evidence
	ObservedAt, ReceivedAt time.Time
}

// writeIncident writes the incident row for an incident step: the whole row
// from the snapshot when there is one, or from the event alone when not.
func (s *Store) writeIncident(ctx context.Context, tx pgx.Tx, ev engine.Event, it *item) error {
	if snap, ok := it.snaps[ev.IncidentID]; ok {
		return upsertIncident(ctx, tx, rowFromSnapshot(snap, ev), s.opts.HubInstanceID, true)
	}
	switch ev.Type {
	case engine.EventIncidentOpened:
		return upsertIncident(ctx, tx, rowFromOpened(ev), s.opts.HubInstanceID, false)
	case engine.EventIncidentUpdated:
		return updateIncidentFromEvent(ctx, tx, ev)
	default:
		return closeIncidentFromEvent(ctx, tx, ev)
	}
}

func rowFromSnapshot(inc engine.Incident, ev engine.Event) incidentRow {
	row := incidentRow{
		ID: inc.ID, Kind: inc.Key.Kind, Target: inc.Key.Target,
		Open:     !inc.Closed,
		Severity: string(inc.Severity), MaxSeverity: string(inc.MaxSeverity), Class: inc.Class,
		OpenedAt: inc.OpenedAt, FirstSignalAt: inc.FirstSignalAt, RecoveredAt: inc.RecoveredAt,
		Recurrence: inc.Recurrence, PreviousID: inc.PreviousID, NodeIncidentID: inc.NodeIncidentID,
		AffectedServices: inc.AffectedServices, DependencyOf: inc.DependencyOf,
		SeverityChanges: inc.SeverityChanges, Evidence: inc.Evidence, RecoveryEvidence: inc.RecoveryEvidence,
		ReceivedAt: ev.At.UTC(),
	}
	if ev.Type == engine.EventIncidentClosed {
		// The snapshot of a closing incident is the state before it closed; the
		// event is the close.
		row.Open = false
		row.ClosedAt = ev.At.UTC()
		// The recovery time can be set in the closing Step itself (a short
		// restart, a node's second receipt), after the snapshot was taken,
		// so the event's value comes first. The close time is a last resort:
		// it was up to the whole close window late (TASK-013 E2-a dry run).
		switch {
		case !ev.RecoveredAt.IsZero():
			row.RecoveredAt = ev.RecoveredAt.UTC()
		case row.RecoveredAt.IsZero():
			row.RecoveredAt = ev.At.UTC()
		}
		// The opening evidence stays the snapshot's. The close event brings the
		// recovery judgment apart (TASK-017).
		if ev.RecoveryEvidence != nil {
			row.RecoveryEvidence = ev.RecoveryEvidence
		}
		if row.Severity == "" {
			row.Severity = ev.From
		}
	}
	if row.MaxSeverity == "" {
		row.MaxSeverity = row.Severity
	}
	row.ObservedAt = row.Evidence.ResultAt
	return row
}

func rowFromOpened(ev engine.Event) incidentRow {
	row := incidentRow{
		ID: ev.IncidentID, Kind: ev.Kind, Target: ev.Target, Open: true,
		Severity: ev.To, MaxSeverity: ev.To, Class: ev.Reason,
		OpenedAt: ev.At.UTC(), FirstSignalAt: ev.At.UTC(), ReceivedAt: ev.At.UTC(),
	}
	if ev.Evidence != nil {
		row.Evidence = *ev.Evidence
		row.ObservedAt = ev.Evidence.ResultAt
	}
	return row
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Strings, numbers and times only: Marshal cannot fail.
		return "null"
	}
	return string(b)
}

func listJSON(l []string) string {
	if l == nil {
		l = []string{}
	}
	return mustJSON(l)
}

// fitEvidence bounds the evidence to the K3 size and reports whether it had to
// cut anything. The per-point results go first, from the end, then the
// Kubernetes lines and the note; the rule and the values are cut last.
func fitEvidence(ev engine.Evidence, limit int) (string, bool) {
	size := func() int { return len(mustJSON(ev)) }
	if size() <= limit {
		return mustJSON(ev), ev.Truncated
	}
	ev.Points = append([]engine.PointResult(nil), ev.Points...)
	ev.K8s = append([]string(nil), ev.K8s...)
	for len(ev.Points) > 0 && size() > limit {
		ev.Points = ev.Points[:len(ev.Points)-1]
		ev.Truncated = true
	}
	for len(ev.K8s) > 0 && size() > limit {
		ev.K8s = ev.K8s[:len(ev.K8s)-1]
		ev.Truncated = true
	}
	if size() > limit {
		ev.Note, ev.Truncated = "", true
	}
	for size() > limit && len(ev.Actual) > 0 {
		ev.Actual, ev.Truncated = clipString(ev.Actual, len(ev.Actual)/2), true
	}
	for size() > limit && len(ev.Threshold) > 0 {
		ev.Threshold, ev.Truncated = clipString(ev.Threshold, len(ev.Threshold)/2), true
	}
	if size() > limit {
		ev.Rule, ev.Truncated = clipString(ev.Rule, limit/2), true
	}
	return mustJSON(ev), ev.Truncated
}

// clipString cuts s to at most n bytes without splitting a UTF-8 sequence.
func clipString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

const upsertIncidentSQL = `INSERT INTO incidents
	(incident_id, kind, target, open, severity, max_severity, class,
	 opened_at, first_signal_at, recovered_at, closed_at,
	 recurrence, previous_id, node_incident_id, affected_services, dependency_of, severity_changes,
	 evidence, truncated, observed_at, received_at, committed_at, hub_instance_id)
VALUES ($1::text, $2::text, $3::text, $4::boolean, $5::text, $6::text, $7::text,
	$8::timestamptz, $9::timestamptz, $10::timestamptz, $11::timestamptz,
	$12::boolean, $13::text, $14::text, $15::jsonb, $16::jsonb, $17::jsonb,
	$18::jsonb, $19::boolean, $20::timestamptz, $21::timestamptz, clock_timestamp(), $22::text)
ON CONFLICT (incident_id) DO `

const upsertIncidentUpdate = `UPDATE SET
	open = EXCLUDED.open, severity = EXCLUDED.severity, max_severity = EXCLUDED.max_severity, class = EXCLUDED.class,
	first_signal_at = EXCLUDED.first_signal_at, recovered_at = EXCLUDED.recovered_at, closed_at = EXCLUDED.closed_at,
	recurrence = EXCLUDED.recurrence, previous_id = EXCLUDED.previous_id, node_incident_id = EXCLUDED.node_incident_id,
	affected_services = EXCLUDED.affected_services, dependency_of = EXCLUDED.dependency_of,
	severity_changes = EXCLUDED.severity_changes, evidence = EXCLUDED.evidence, truncated = EXCLUDED.truncated,
	observed_at = EXCLUDED.observed_at, received_at = EXCLUDED.received_at, committed_at = clock_timestamp(),
	hub_instance_id = EXCLUDED.hub_instance_id
WHERE incidents.received_at <= EXCLUDED.received_at`

// upsertIncident writes the whole row. With overwrite it replaces an existing
// row that is not newer; without, an existing row is left alone (an "opened"
// event seen a second time).
func upsertIncident(ctx context.Context, tx pgx.Tx, row incidentRow, instance string, overwrite bool) error {
	evJSON, truncated := evidenceColumn(row.Evidence, row.RecoveryEvidence, maxEvidenceBytes)
	sql := upsertIncidentSQL + `NOTHING`
	if overwrite {
		sql = upsertIncidentSQL + upsertIncidentUpdate
	}
	_, err := tx.Exec(ctx, sql,
		row.ID, row.Kind, row.Target, row.Open, row.Severity, row.MaxSeverity, row.Class,
		row.OpenedAt.UTC(), nullTime(row.FirstSignalAt), nullTime(row.RecoveredAt), nullTime(row.ClosedAt),
		row.Recurrence, row.PreviousID, row.NodeIncidentID,
		listJSON(row.AffectedServices), listJSON(row.DependencyOf), mustJSON(nonNilChanges(row.SeverityChanges)),
		evJSON, truncated, nullTime(row.ObservedAt), row.ReceivedAt.UTC(), instance)
	return err
}

func nonNilChanges(c []engine.SeverityChange) []engine.SeverityChange {
	if c == nil {
		return []engine.SeverityChange{}
	}
	return c
}

// sevRank is the SQL form of the engine's severity order, for a column or a
// parameter named by expr.
func sevRank(expr string) string {
	return "(CASE " + expr + " WHEN 'warn' THEN 1 WHEN 'suspected' THEN 2 WHEN 'down' THEN 3 WHEN 'unreachable' THEN 3 ELSE 0 END)"
}

// storedEvidence is the evidence column: the opening evidence's members, and
// recovery_evidence beside them once the incident has closed. A row written
// before TASK-017 has the first part only, and its evidence is whatever was
// last written there; it reads back unchanged.
type storedEvidence struct {
	engine.Evidence
	RecoveryEvidence *engine.Evidence `json:"recovery_evidence,omitempty"`
}

// evidenceColumn is the value of the evidence column and whether anything was
// cut. The opening evidence and the recovery evidence are each bounded to the
// K3 size on their own: neither may squeeze the other.
func evidenceColumn(opening engine.Evidence, recovery *engine.Evidence, limit int) (string, bool) {
	openJSON, truncated := fitEvidence(opening, limit)
	if recovery == nil {
		return openJSON, truncated
	}
	recJSON, recTruncated := fitEvidence(*recovery, limit)
	var se storedEvidence
	var rec engine.Evidence
	if json.Unmarshal([]byte(openJSON), &se.Evidence) != nil || json.Unmarshal([]byte(recJSON), &rec) != nil {
		// Both strings were just written by mustJSON: this cannot fail. Keep the
		// opening evidence rather than lose the row.
		return openJSON, truncated
	}
	se.RecoveryEvidence = &rec
	return mustJSON(se), truncated || recTruncated
}

// recoveryJSON is the recovery evidence of a close event as a JSON value for
// jsonb_set, or nil when the event has none.
func recoveryJSON(ev engine.Event) (any, bool) {
	if ev.RecoveryEvidence == nil {
		return nil, false
	}
	return fitEvidence(*ev.RecoveryEvidence, maxEvidenceBytes)
}

// updateIncidentFromEvent applies an "updated" event with no snapshot: the
// severity and the class the event names. The evidence is not touched: what
// the incident opened on stays (TASK-017); this step's own evidence is on the
// event.
func updateIncidentFromEvent(ctx context.Context, tx pgx.Tx, ev engine.Event) error {
	_, err := tx.Exec(ctx, `UPDATE incidents SET
			severity = CASE WHEN $2::text <> '' THEN $2::text ELSE severity END,
			max_severity = CASE WHEN `+sevRank("$2::text")+` > `+sevRank("max_severity")+` THEN $2::text ELSE max_severity END,
			class = CASE WHEN $3::text <> '' THEN $3::text ELSE class END,
			received_at = $4::timestamptz, committed_at = clock_timestamp()
		WHERE incident_id = $1::text AND received_at <= $4::timestamptz`,
		ev.IncidentID, ev.To, ev.Reason, ev.At.UTC())
	return err
}

// closeIncidentFromEvent applies a "closed" event with no snapshot. The
// event's recovery time wins over the row's, and the close time is used only
// when neither has one (see rowFromSnapshot).
func closeIncidentFromEvent(ctx context.Context, tx pgx.Tx, ev engine.Event) error {
	// The recovery evidence goes into the evidence column as the member
	// recovery_evidence; the opening evidence's members are left as they are
	// (TASK-017).
	recJSON, truncated := recoveryJSON(ev)
	_, err := tx.Exec(ctx, `UPDATE incidents SET
			open = false, closed_at = $2::timestamptz,
			recovered_at = COALESCE($4::timestamptz, recovered_at, $2::timestamptz),
			evidence = CASE WHEN $3::jsonb IS NULL THEN evidence
				ELSE jsonb_set(evidence, '{recovery_evidence}', $3::jsonb) END,
			truncated = truncated OR $5::boolean,
			received_at = $2::timestamptz, committed_at = clock_timestamp()
		WHERE incident_id = $1::text AND received_at <= $2::timestamptz`,
		ev.IncidentID, ev.At.UTC(), recJSON, nullTime(ev.RecoveredAt), truncated)
	return err
}
