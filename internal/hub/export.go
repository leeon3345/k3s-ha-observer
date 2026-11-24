package hub

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
)

// buildExport assembles the evidence bundle of ADR-007 D4. The incidents and
// the events (K3·K4) come from the database when there is one, merged with the
// Hub's memory, which is newer and holds what is not yet written. The metrics
// are the memory's last 15 minutes either way (K1·K2 are not stored yet).
//
// A range that begins before what is held says so in Gaps instead of looking
// complete, which is what ADR-007 D4 requires of a partial bundle. Without a
// database that is the Hub's own start; with one it is where the stored history
// begins (the oldest of the kept rows, or the first Hub instance on record).
func buildExport(ctx context.Context, h *hubRun, since, until time.Time) (api.Export, error) {
	if err := ctx.Err(); err != nil {
		return api.Export{}, err
	}
	v := h.view.Load()
	now := h.now()
	withDB := !h.db.Disabled()
	out := api.Export{
		HubInstanceID: h.bootID,
		Nodes:         []api.Node{},
		Services:      []api.Service{},
		Incidents:     []api.Incident{},
		Events:        []api.Event{},
		Metrics:       []api.Metrics{},
		Edges:         []api.TopologyEdge{},
	}
	// The Edge table as it is now (ADR-007 K7 first stage, memory only; the
	// database does not hold Edges).
	if g := h.topoView.Load(); g != nil {
		out.Edges = append(out.Edges, g.Edges...)
	}
	if withDB {
		out.Notes = append(out.Notes,
			"incidents and events: the database (most recent kept rows) merged with the Hub's memory; metrics: the Hub's memory only (last "+h.store.Retention().String()+")")
	} else {
		out.Notes = append(out.Notes,
			"memory only: this Hub has no database, so the bundle covers the Hub's memory and nothing older (storage disabled)")
	}
	if v == nil {
		out.Notes = append(out.Notes, "the Hub has not completed its first evaluation yet")
		return out, nil
	}
	out.Nodes = append(out.Nodes, v.Nodes...)
	out.Services = append(out.Services, v.Services...)
	memIncidents := h.book.between(since, until)
	events, oldest := h.book.eventsBetween(since, until)
	out.Incidents = append(out.Incidents, memIncidents...)
	out.Events = append(out.Events, events...)

	// The stored share. A failure leaves the memory share and says so.
	stored := false
	if withDB {
		ex, err := h.db.Export(ctx, since, until)
		out.Notes = append(out.Notes, ex.Notes...)
		if err != nil {
			out.Notes = append(out.Notes,
				fmt.Sprintf("the database could not be read (%v): incidents and events are the Hub's memory only", err))
		} else {
			stored = true
			out.Incidents = mergeIncidents(ex.Incidents, memIncidents)
			out.Events = mergeEvents(ex.Events, events)
			out.Gaps = append(out.Gaps, ex.Gaps...)
		}
	}
	out.Incidents = h.markPending(out.Incidents)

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
		reason := "older than the memory retention (" + h.store.Retention().String() + "); no database in this build"
		if withDB {
			reason = "older than the memory retention (" + h.store.Retention().String() + "); metrics are not stored in the database yet"
		}
		out.Gaps = append(out.Gaps, api.Gap{Section: "metrics", From: since.UTC(), To: to.UTC(), Reason: reason})
	}

	// Without the stored share, the event log is bounded by count, not time,
	// so its coverage starts at the oldest entry it still holds; with no entry
	// at all it has covered since this Hub started.
	if !stored {
		coverage := h.startedAt
		if !oldest.IsZero() && oldest.Before(coverage) {
			coverage = oldest
		}
		if since.Before(coverage) {
			to := coverage
			if until.Before(to) {
				to = until
			}
			reason := "before this Hub started or beyond the in-memory event log; no database in this build"
			if withDB {
				reason = "before this Hub started or beyond the in-memory event log; the database could not be read"
			}
			out.Gaps = append(out.Gaps, api.Gap{Section: "events", From: since.UTC(), To: to.UTC(), Reason: reason})
		}
	}
	return out, nil
}

// mergeIncidents joins the stored and the memory incidents by ID. Memory wins:
// it is the Hub's current view, and the stored row may be a step behind.
func mergeIncidents(stored, mem []api.Incident) []api.Incident {
	byID := make(map[string]api.Incident, len(stored)+len(mem))
	for _, in := range stored {
		byID[in.ID] = in
	}
	for _, in := range mem {
		byID[in.ID] = in
	}
	out := make([]api.Incident, 0, len(byID))
	for _, in := range byID {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].OpenedAt.Equal(out[j].OpenedAt) {
			return out[i].OpenedAt.Before(out[j].OpenedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

type eventKey struct {
	atMicro                                            int64
	typ, kind, target, from, to, incident, why, detail string
}

// mergeEvents joins the stored and the memory events, oldest first, dropping
// the ones both hold. The database keeps microseconds, memory nanoseconds, so
// the time is compared at microseconds. The detail is part of the key: two Hub
// instances can record an event of the same kind at the same instant (both say
// OBSERVER_START), and only their detail tells them apart.
func mergeEvents(stored, mem []api.Event) []api.Event {
	seen := make(map[eventKey]bool, len(stored)+len(mem))
	var out []api.Event
	for _, list := range [][]api.Event{stored, mem} {
		for _, e := range list {
			k := eventKey{e.At.UnixMicro(), e.Type, e.Kind, e.Target, e.From, e.To, e.IncidentID, e.Reason, e.Detail}
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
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
