package persist

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// storedIncident is an incidents row as read.
type storedIncident struct {
	incidentRow
	evidenceRaw []byte
}

const incidentColumns = `incident_id, kind, target, open, severity, max_severity, class,
	opened_at, first_signal_at, recovered_at, closed_at,
	recurrence, previous_id, node_incident_id, affected_services, dependency_of, severity_changes,
	evidence, observed_at, received_at`

func scanIncident(row pgx.Row) (storedIncident, error) {
	var (
		si                                      storedIncident
		first, recovered, closed, observed      *time.Time
		affected, dependency, changes, evidence []byte
	)
	r := &si.incidentRow
	if err := row.Scan(&r.ID, &r.Kind, &r.Target, &r.Open, &r.Severity, &r.MaxSeverity, &r.Class,
		&r.OpenedAt, &first, &recovered, &closed,
		&r.Recurrence, &r.PreviousID, &r.NodeIncidentID, &affected, &dependency, &changes,
		&evidence, &observed, &r.ReceivedAt); err != nil {
		return si, err
	}
	r.OpenedAt, r.ReceivedAt = r.OpenedAt.UTC(), r.ReceivedAt.UTC()
	for _, p := range []struct {
		dst *time.Time
		src *time.Time
	}{{&r.FirstSignalAt, first}, {&r.RecoveredAt, recovered}, {&r.ClosedAt, closed}, {&r.ObservedAt, observed}} {
		if p.src != nil {
			*p.dst = p.src.UTC()
		}
	}
	for _, p := range []struct {
		raw []byte
		dst any
	}{{affected, &r.AffectedServices}, {dependency, &r.DependencyOf}, {changes, &r.SeverityChanges}, {evidence, &r.Evidence}} {
		if len(p.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(p.raw, p.dst); err != nil {
			return si, fmt.Errorf("incident %s: stored JSON: %w", r.ID, err)
		}
	}
	si.evidenceRaw = evidence
	// recovery_evidence is a member of the same JSON (TASK-017). A row from
	// before has none and reads as it always did.
	if len(evidence) > 0 {
		var wrap struct {
			Recovery *engine.Evidence `json:"recovery_evidence"`
		}
		if err := json.Unmarshal(evidence, &wrap); err != nil {
			return si, fmt.Errorf("incident %s: stored JSON: %w", r.ID, err)
		}
		r.RecoveryEvidence = wrap.Recovery
	}
	return si, nil
}

func queryIncidents(ctx context.Context, conn *pgx.Conn, where string, args ...any) ([]storedIncident, error) {
	rows, err := conn.Query(ctx, "SELECT "+incidentColumns+" FROM incidents "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedIncident
	for rows.Next() {
		si, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, si)
	}
	return out, rows.Err()
}

// toEngine is the incident as the engine holds it (for engine.Restore).
func (si storedIncident) toEngine() engine.Incident {
	r := si.incidentRow
	return engine.Incident{
		ID:  r.ID,
		Key: engine.IncidentKey{Target: r.Target, Kind: r.Kind},
		// Severity and MaxSeverity are the stored strings; an unknown value is
		// kept as it is, since the engine only compares them.
		Severity:         engine.Severity(r.Severity),
		MaxSeverity:      engine.Severity(r.MaxSeverity),
		Class:            r.Class,
		OpenedAt:         r.OpenedAt,
		FirstSignalAt:    r.FirstSignalAt,
		RecoveredAt:      r.RecoveredAt,
		ConfirmedAt:      r.ClosedAt,
		Closed:           !r.Open,
		SeverityChanges:  r.SeverityChanges,
		Recurrence:       r.Recurrence,
		PreviousID:       r.PreviousID,
		NodeIncidentID:   r.NodeIncidentID,
		AffectedServices: r.AffectedServices,
		DependencyOf:     r.DependencyOf,
		Evidence:         r.Evidence,
		RecoveryEvidence: r.RecoveryEvidence,
	}
}

// toAPI is the incident as the query API shows it. Evidence goes through its
// JSON form: api.Evidence mirrors the engine's members on purpose.
func (si storedIncident) toAPI() api.Incident {
	r := si.incidentRow
	out := api.Incident{
		ID: r.ID, Kind: r.Kind, Target: r.Target, Open: r.Open,
		Severity: r.Severity, MaxSeverity: r.MaxSeverity, Class: r.Class,
		OpenedAt: r.OpenedAt, FirstSignalAt: r.FirstSignalAt, RecoveredAt: r.RecoveredAt, ClosedAt: r.ClosedAt,
		Recurrence: r.Recurrence, NodeIncidentID: r.NodeIncidentID,
		AffectedServices: r.AffectedServices, DependencyOf: r.DependencyOf,
	}
	if len(si.evidenceRaw) > 0 {
		_ = json.Unmarshal(si.evidenceRaw, &out.Evidence)
		var wrap struct {
			Recovery *api.Evidence `json:"recovery_evidence"`
		}
		if json.Unmarshal(si.evidenceRaw, &wrap) == nil {
			out.RecoveryEvidence = wrap.Recovery
		}
	}
	return out
}
