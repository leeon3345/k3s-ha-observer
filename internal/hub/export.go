package hub

import (
	"context"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
)

// buildExport assembles the evidence bundle of ADR-007 D4 from memory only.
// There is no database in this build (TASK-015 adds the stored range), so the
// bundle covers what the Hub still holds: the memory store's retention for the
// series and the in-memory event log and incidents. A requested range that
// starts earlier says so in Gaps instead of looking complete, which is what
// ADR-007 D4 requires of a partial bundle.
func buildExport(ctx context.Context, h *hubRun, since, until time.Time) (api.Export, error) {
	if err := ctx.Err(); err != nil {
		return api.Export{}, err
	}
	v := h.view.Load()
	now := h.now()
	out := api.Export{
		HubInstanceID: h.bootID,
		Nodes:         []api.Node{},
		Services:      []api.Service{},
		Incidents:     []api.Incident{},
		Events:        []api.Event{},
		Metrics:       []api.Metrics{},
		Edges:         []api.TopologyEdge{},
		Notes: []string{
			"memory only: this Hub keeps no database yet, so the bundle covers the Hub's memory and nothing older (storage degraded)",
		},
	}
	if v == nil {
		out.Notes = append(out.Notes, "the Hub has not completed its first evaluation yet")
		return out, nil
	}
	out.Nodes = append(out.Nodes, v.Nodes...)
	out.Services = append(out.Services, v.Services...)
	out.Incidents = append(out.Incidents, h.book.between(since, until)...)

	events, oldest := h.book.eventsBetween(since, until)
	out.Events = append(out.Events, events...)

	// The series cover the store's retention, counted back from now.
	retentionStart := now.Add(-h.store.Retention())
	from := since
	if from.Before(retentionStart) {
		from = retentionStart
	}
	if until.After(from) {
		for _, n := range v.Nodes {
			if m, ok := metricsFor(h.store, v, targetNodePrefix+n.Name, from); ok {
				out.Metrics = append(out.Metrics, trimBefore(m, until))
			}
		}
		for _, s := range v.Services {
			if m, ok := metricsFor(h.store, v, targetServicePrefix+s.Name, from); ok {
				out.Metrics = append(out.Metrics, trimBefore(m, until))
			}
		}
	}

	if since.Before(retentionStart) {
		to := retentionStart
		if until.Before(to) {
			to = until
		}
		out.Gaps = append(out.Gaps, api.Gap{
			Section: "metrics", From: since.UTC(), To: to.UTC(),
			Reason: "older than the memory retention (" + h.store.Retention().String() + "); no database in this build",
		})
	}
	// The event log is bounded by count, not time, so its coverage starts at
	// the oldest entry it still holds; with no entry at all it has covered
	// since this Hub started.
	coverage := h.startedAt
	if !oldest.IsZero() && oldest.Before(coverage) {
		coverage = oldest
	}
	if since.Before(coverage) {
		to := coverage
		if until.Before(to) {
			to = until
		}
		out.Gaps = append(out.Gaps, api.Gap{
			Section: "events", From: since.UTC(), To: to.UTC(),
			Reason: "before this Hub started or beyond the in-memory event log; no database in this build",
		})
	}
	return out, nil
}

// trimBefore drops the points at or after until, so a bundle for [since,
// until) holds no sample outside its range.
func trimBefore(m api.Metrics, until time.Time) api.Metrics {
	for i := range m.Series {
		kept := m.Series[i].Points[:0:0]
		for _, p := range m.Series[i].Points {
			if p.T.Before(until) {
				kept = append(kept, p)
			}
		}
		m.Series[i].Points = kept
	}
	return m
}
