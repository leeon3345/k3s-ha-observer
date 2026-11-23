package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/persist"
)

// The database behind the incident history (TASK-015, ADR-007 F-2). The Hub
// decides in memory first; everything here is the record that follows, so no
// function in this file may make the engine loop or a request wait for it.

// openStorage opens the database store and restores from it. It is called
// once, before the loop starts, so nothing else touches the state yet.
//
// With no connection string file the Store is disabled and the Hub keeps its
// state in memory, as before (storage "disabled"). With one it is "ok" or
// "degraded"; a database that cannot be reached at start is degraded, never a
// reason not to start (ADR-007 U1). A connection string the Store refuses (it
// cannot be parsed, or it does not verify the server) is a configuration
// error: the Hub does not start (ADR-007 Security).
func (h *hubRun) openStorage(logger *slog.Logger) error {
	popts := persist.Options{
		DSNFile:       h.cfg.DBDSNFile,
		HubInstanceID: h.bootID,
		Logger:        logger.With("component", "persist"),
		Now:           h.opts.Now,
	}
	if h.opts.Persist != nil {
		h.opts.Persist(&popts)
	}
	db, err := persist.Open(context.Background(), popts)
	if err != nil {
		return fmt.Errorf("%w: database connection string: %v", config.ErrInvalid, err)
	}
	h.db = db

	if db.Disabled() {
		if h.opts.Restore != nil {
			st, incs, err := h.opts.Restore(context.Background())
			if err != nil {
				h.log.Warn("restore failed; starting from an empty state", "error", err.Error())
				return nil
			}
			h.state = st
			h.book.restoreClosed(incs)
		}
		return nil
	}

	st, incs, err := db.Restore(context.Background())
	// Restore returns a state with this Hub's incident ID prefix even when it
	// could read nothing, and that state is the one to use: a plain state
	// would number incidents without the prefix and collide with the stored
	// ones.
	h.state = st
	if err != nil {
		h.log.Warn("restore failed; starting from an empty state", "error", err.Error())
		return nil
	}
	h.book.restoreClosed(apiIncidents(incs))
	return nil
}

func apiIncidents(in []api.Incident) []Incident { return in }

// closeStorage lets the writer empty its queue, for as long as ctx allows.
func (h *hubRun) closeStorage(ctx context.Context) {
	if h.db.Disabled() {
		return
	}
	if err := h.db.Close(ctx); err != nil {
		h.log.Warn("database queue not emptied at shutdown", "error", err.Error())
	}
}

// persistEvents hands one Step's events to the database queue, with the
// incidents they concern as the engine holds them: the state after the Step for
// an open incident, the state before it for one that just closed. An event says
// what changed, not the whole incident (the first signal, the link to a node
// incident); the snapshot supplies that, and a restart needs it.
func (h *hubRun) persistEvents(prev, next engine.State, events []engine.Event) {
	if h.db.Disabled() {
		return
	}
	var snaps []engine.Incident
	seen := map[string]bool{}
	for _, e := range events {
		if e.IncidentID == "" || seen[e.IncidentID] {
			continue
		}
		seen[e.IncidentID] = true
		key := engine.IncidentKey{Target: e.Target, Kind: e.Kind}
		// The same key can hold a different incident after a close and a
		// reopen in one Step, so the ID has to match.
		if inc, ok := next.Incident(key); ok && inc.ID == e.IncidentID {
			snaps = append(snaps, inc)
		} else if inc, ok := prev.Incident(key); ok && inc.ID == e.IncidentID {
			snaps = append(snaps, inc)
		}
	}
	h.db.Enqueue(events, snaps...)
}

// storageState is ok, degraded or disabled (ADR-007 U1).
func (h *hubRun) storageState() string {
	if !h.db.Disabled() {
		return h.db.Status().State
	}
	// No database: the test seam, then the plain fact that nothing is stored.
	if h.opts.StorageDegraded != nil && !h.opts.StorageDegraded() {
		return persist.StateOK
	}
	return persist.StateDisabled
}

func (h *hubRun) storageDegraded() bool { return h.storageState() != persist.StateOK }

func (h *hubRun) pendingCount() int {
	if h.db.Disabled() {
		return 0
	}
	return len(h.db.PendingIncidents())
}

// markPending sets Pending on the incidents whose record is not yet written.
func (h *hubRun) markPending(in []Incident) []Incident {
	if h.db.Disabled() || len(in) == 0 {
		return in
	}
	pending := h.db.PendingIncidents()
	if len(pending) == 0 {
		return in
	}
	out := make([]Incident, len(in))
	copy(out, in)
	for i := range out {
		out[i].Pending = pending[out[i].ID]
	}
	return out
}

// storageDiag is the "storage" section of /diag. "degraded" stays for what
// read it before the database existed. Nothing in it comes from the connection
// string but the host name (persist.Status keeps that and no more).
func (h *hubRun) storageDiag() map[string]any {
	m := map[string]any{"degraded": h.storageDegraded()}
	if h.db.Disabled() {
		m["storage"] = persist.StateDisabled
		return m
	}
	b, err := json.Marshal(h.db.Status())
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	m["degraded"] = h.storageDegraded()
	return m
}
