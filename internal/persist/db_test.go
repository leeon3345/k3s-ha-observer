package persist

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// These tests need a PostgreSQL (OBSERVER_TEST_DSN); without one they skip.

const (
	idA = "aaaaaaaa111111111111111111111111"
	idB = "bbbbbbbb222222222222222222222222"
)

func evOpened(id, kind, target, sev string, at time.Time) engine.Event {
	return engine.Event{At: at, Type: engine.EventIncidentOpened, Kind: kind, Target: target,
		IncidentID: id, To: sev, Reason: "cause", Detail: "opened",
		Evidence: &engine.Evidence{Rule: "rule", Threshold: "t", Actual: "a", ResultAt: at.Add(-time.Second)}}
}

func evUpdated(id, kind, target, sev string, at time.Time) engine.Event {
	return engine.Event{At: at, Type: engine.EventIncidentUpdated, Kind: kind, Target: target,
		IncidentID: id, To: sev, Reason: "cause", Detail: "updated"}
}

func evClosed(id, kind, target, from string, at time.Time) engine.Event {
	return engine.Event{At: at, Type: engine.EventIncidentClosed, Kind: kind, Target: target,
		IncidentID: id, From: from, To: "closed", Reason: "cause", Detail: "closed",
		Evidence: &engine.Evidence{Rule: "close", Actual: "ok"}}
}

func evState(kind, target, from, to string, at time.Time) engine.Event {
	return engine.Event{At: at, Type: engine.EventStateTransition, Kind: kind, Target: target, From: from, To: to, Detail: "x"}
}

func evObserver(reason string, at time.Time) engine.Event {
	return engine.Event{At: at, Type: engine.EventObserver, Kind: engine.KindObserver, Reason: reason, Detail: "observer"}
}

// makeItem numbers events the way Enqueue does, without queueing them, so a
// test can write the same item twice.
func makeItem(s *Store, events []engine.Event, snaps ...engine.Incident) *item {
	it := &item{snaps: map[string]engine.Incident{}}
	for _, sn := range snaps {
		it.snaps[sn.ID] = sn
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range events {
		s.addRecLocked(it, ev)
	}
	return it
}

func mustWrite(t *testing.T, s *Store, conn *pgx.Conn, it *item) {
	t.Helper()
	if err := s.write(context.Background(), conn, it); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// TestMigrationsApplyOnce: two Hubs starting together apply the schema once.
func TestMigrationsApplyOnce(t *testing.T) {
	db := newTestDB(t)
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() { db.open(fmt.Sprintf("%08d%024d", i, i)) })
	}
	wg.Wait()
	db.open("cccccccc" + strings.Repeat("3", 24))

	list, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if got := db.count("schema_migrations"); got != len(list) {
		t.Errorf("%d versions recorded, want %d", got, len(list))
	}
	for _, table := range []string{"targets_state", "incidents", "incident_transitions", "observer_events", "hub_instances"} {
		db.count(table) // fails the test if the table is missing
	}
}

// TestWriteTwiceChangesNothing is the first half of TASK-015 AC1: the same
// events written twice leave one step, one K4 row, one state.
func TestWriteTwiceChangesNothing(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()

	snap := engine.Incident{
		ID: "inc-aaaaaaaa-000001", Key: engine.IncidentKey{Target: "node-1", Kind: engine.KindNode},
		Severity: engine.SeverityUnreachable, MaxSeverity: engine.SeverityUnreachable, Class: "node_failure_suspected",
		OpenedAt: t0, FirstSignalAt: t0.Add(-5 * time.Second),
		AffectedServices: []string{"cart", "frontend"}, NodeIncidentID: "",
		SeverityChanges: []engine.SeverityChange{{At: t0, From: "", To: engine.SeverityUnreachable}},
		Evidence:        engine.Evidence{Rule: "ADR-005", Actual: "no receipt", ResultAt: t0},
	}
	it := makeItem(s, []engine.Event{
		evState(engine.KindAgent, "node-1", "healthy", "unreachable", t0),
		evOpened(snap.ID, engine.KindNode, "node-1", "unreachable", t0),
		evObserver("agent_restart", t0),
	}, snap)

	mustWrite(t, s, conn, it)
	mustWrite(t, s, conn, it) // the retry after a lost commit acknowledgement

	if got := db.count("incident_transitions"); got != 1 {
		t.Errorf("%d incident steps after writing twice, want 1", got)
	}
	if got := db.count("incidents"); got != 1 {
		t.Errorf("%d incidents, want 1", got)
	}
	if got := db.count("observer_events"); got != 2 { // the state transition and the observer event
		t.Errorf("%d K4 rows, want 2", got)
	}
	if got := db.count("targets_state WHERE kind = 'agent' AND target = 'node-1' AND state = 'unreachable'"); got != 1 {
		t.Errorf("agent state row missing or wrong")
	}

	// What the snapshot carried is in the row, not just what the event said.
	var first time.Time
	var affected string
	if err := db.admin.QueryRow(context.Background(),
		"SELECT first_signal_at, affected_services::text FROM "+db.schema+".incidents").Scan(&first, &affected); err != nil {
		t.Fatal(err)
	}
	if !first.Equal(t0.Add(-5*time.Second)) || !strings.Contains(affected, "frontend") {
		t.Errorf("row has first_signal_at %s and affected %s; the snapshot's values are missing", first, affected)
	}
	_ = it
}

// TestEventOnlyRowsAreWritten: with no snapshot the row is built from the
// events, through opened, updated and closed.
func TestEventOnlyRowsAreWritten(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()
	const id = "inc-aaaaaaaa-000007"
	for _, evs := range [][]engine.Event{
		{evOpened(id, engine.KindAvailability, "cart", "suspected", t0)},
		{evUpdated(id, engine.KindAvailability, "cart", "down", t0.Add(5*time.Second))},
		{evUpdated(id, engine.KindAvailability, "cart", "warn", t0.Add(10*time.Second))},
		{evClosed(id, engine.KindAvailability, "cart", "warn", t0.Add(20*time.Second))},
	} {
		mustWrite(t, s, conn, makeItem(s, evs))
	}
	var open bool
	var sev, maxSev string
	var closedAt time.Time
	if err := db.admin.QueryRow(context.Background(),
		"SELECT open, severity, max_severity, closed_at FROM "+db.schema+".incidents WHERE incident_id = $1", id).
		Scan(&open, &sev, &maxSev, &closedAt); err != nil {
		t.Fatal(err)
	}
	if open || sev != "warn" || maxSev != "down" || !closedAt.Equal(t0.Add(20*time.Second)) {
		t.Errorf("row: open=%v severity=%s max=%s closed_at=%s; want closed, warn, down, +20s", open, sev, maxSev, closedAt)
	}
	if got := db.count("incident_transitions WHERE incident_id = $1", id); got != 4 {
		t.Errorf("%d steps, want 4", got)
	}
	if got := db.count("targets_state WHERE kind = 'availability' AND target = 'cart' AND state = 'closed'"); got != 1 {
		t.Error("the target row does not show the incident closed")
	}
}

// TestConcurrentWritersDoNotDeadlock is the second half of AC1: writers that
// change the same targets, naming them in opposite orders, finish without a
// deadlock. Run with -race.
func TestConcurrentWritersDoNotDeadlock(t *testing.T) {
	db := newTestDB(t)
	a, b := db.open(idA), db.open(idB)
	targets := []string{"svc-1", "svc-2", "svc-3", "svc-4"}
	reversed := []string{"svc-4", "svc-3", "svc-2", "svc-1"}

	const rounds = 25
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, w := range []struct {
		s     *Store
		order []string
	}{{a, targets}, {b, reversed}} {
		wg.Go(func() {
			conn := db.conn()
			for i := range rounds {
				var evs []engine.Event
				for _, tg := range w.order {
					evs = append(evs, evState(engine.KindService, tg, "up", "down", t0.Add(time.Duration(i)*time.Second)))
				}
				if err := w.s.write(context.Background(), conn, makeItem(w.s, evs)); err != nil {
					errs <- fmt.Errorf("%s: %w", w.s.opts.HubInstanceID[:8], err)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a writer failed: %v", err)
	}
	if got := db.count("observer_events"); got != 2*rounds*len(targets) {
		t.Errorf("%d K4 rows, want %d", got, 2*rounds*len(targets))
	}
}

// TestLockTimeoutRollsBackAndRetries: a transaction that cannot get a row lock
// within LockTimeout is rolled back and tried again, and writes once the lock
// is free (ADR-007 D3-3).
func TestLockTimeoutRollsBackAndRetries(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA, func(o *Options) { o.LockTimeout = 150 * time.Millisecond })

	// Create the target row, then hold its lock from another connection.
	mustWrite(t, s, db.conn(), makeItem(s, []engine.Event{evState(engine.KindService, "cart", "up", "up", t0)}))
	holder := db.conn()
	tx, err := holder.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(),
		"SELECT 1 FROM targets_state WHERE kind = 'service' AND target = 'cart' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}

	s.Enqueue([]engine.Event{evState(engine.KindService, "cart", "up", "down", t0.Add(time.Second))})
	waitFor(t, "a lock timeout retry", func() bool { return s.Status().Retries >= 2 })
	// The message is in the server's language; the SQLSTATE is not.
	if !strings.Contains(s.Status().LastError, "55P03") {
		t.Errorf("last error %q is not a lock_timeout (55P03)", s.Status().LastError)
	}
	if got := db.count("observer_events"); got != 1 {
		t.Errorf("%d K4 rows while the lock is held, want only the first", got)
	}

	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the queue to empty after the lock was released", func() bool { return idle(s) })
	if got := db.count("targets_state WHERE kind = 'service' AND target = 'cart' AND state = 'down'"); got != 1 {
		t.Error("the retried write did not land")
	}
}

// TestWriterStoresEngineEvents drives the real engine into a node incident and
// checks what the writer stored: the incident, its steps, the Agent state.
func TestWriterStoresEngineEvents(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	st, _, err := s.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sp := newStepper(t, st, graceOver(), s)
	sp.run(t0, 20, "node-2", "node-3")
	waitFor(t, "the queue to empty", func() bool { return idle(s) })

	open := sp.st.Incidents()
	if len(open) != 1 || open[0].Key.Target != "node-1" {
		t.Fatalf("the engine has incidents %+v, want one for node-1", open)
	}
	if want := "inc-aaaaaaaa-000001"; open[0].ID != want {
		t.Errorf("incident ID %q, want %q", open[0].ID, want)
	}
	var sev string
	var isOpen bool
	var first time.Time
	if err := db.admin.QueryRow(context.Background(),
		"SELECT severity, open, first_signal_at FROM "+db.schema+".incidents WHERE incident_id = $1", open[0].ID).
		Scan(&sev, &isOpen, &first); err != nil {
		t.Fatal(err)
	}
	if sev != "unreachable" || !isOpen {
		t.Errorf("stored incident severity=%s open=%v", sev, isOpen)
	}
	if !first.Equal(open[0].FirstSignalAt) {
		t.Errorf("stored first signal %s, engine %s", first, open[0].FirstSignalAt)
	}
	if got := db.count("targets_state WHERE kind = 'agent' AND target = 'node-1' AND state = 'unreachable'"); got != 1 {
		t.Error("the Agent's state is not stored")
	}
	// K4 holds the two transitions healthy->suspected->unreachable.
	if got := db.count("observer_events WHERE type = 'state_transition' AND target = 'node-1'"); got != 2 {
		t.Errorf("%d state transitions for node-1, want 2", got)
	}
	if st := s.Status(); st.State != StateOK || st.Committed == 0 {
		t.Errorf("status %+v, want ok with commits", st)
	}
}

// TestOutageThenRecovery is TASK-015 AC2: with the database away the engine
// and the receive path go on, the state is degraded and the incident pending;
// when it returns everything is stored in order and pending clears.
func TestOutageThenRecovery(t *testing.T) {
	db := newTestDB(t)
	px := newProxy(t, db.hostPort())
	s := db.openDSN(db.dsnVia(px), idA)
	st, _, err := s.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sp := newStepper(t, st, graceOver(), s)

	// Healthy: a first event is stored.
	s.Enqueue([]engine.Event{evObserver("before_outage", t0)})
	waitFor(t, "the first event to be stored", func() bool { return idle(s) && s.Status().Committed >= 1 })
	if s.Status().State != StateOK {
		t.Fatalf("state %s before the outage, want ok", s.Status().State)
	}

	px.Down()
	// The engine keeps judging and keeps handing events over, and none of it
	// waits for the database.
	start := time.Now()
	sp.run(t0, 20, "node-2", "node-3")
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("20 engine steps took %s with the database away", d)
	}
	waitFor(t, "storage degraded", func() bool { return s.Status().State == StateDegraded })

	pending := s.PendingIncidents()
	incs := sp.st.Incidents()
	if len(incs) != 1 || !pending[incs[0].ID] {
		t.Fatalf("pending %v, want the open incident %v", pending, incs)
	}
	if got := s.Status(); got.QueuedEvents == 0 || got.PendingIncidents != 1 || got.LastError == "" {
		t.Errorf("status during the outage: %+v", got)
	}
	// A bundle taken now says what is not stored yet.
	ex, err := s.Export(context.Background(), t0.Add(-time.Hour), t0.Add(time.Hour))
	if err == nil {
		t.Error("Export reported no error with the database away")
	}
	if len(ex.Pending) != 1 || !strings.Contains(strings.Join(ex.Notes, " "), "pending") {
		t.Errorf("export during the outage: pending=%v notes=%v", ex.Pending, ex.Notes)
	}

	px.Up()
	waitFor(t, "the queue to drain", func() bool { return idle(s) })
	waitFor(t, "storage ok", func() bool { return s.Status().State == StateOK })
	if s.PendingIncidents()[incs[0].ID] {
		t.Error("the incident is still pending after the database returned")
	}
	// Stored, and in order: the steps of the incident are numbered 1..n.
	if got := db.count("incidents WHERE incident_id = $1 AND open", incs[0].ID); got != 1 {
		t.Error("the incident was not stored after the outage")
	}
	var maxSeq, n int
	if err := db.admin.QueryRow(context.Background(),
		"SELECT max(transition_seq), count(*) FROM "+db.schema+".incident_transitions WHERE incident_id = $1", incs[0].ID).
		Scan(&maxSeq, &n); err != nil || maxSeq != n || n == 0 {
		t.Errorf("steps: max seq %d, count %d (%v)", maxSeq, n, err)
	}
	// The stretch is on record in K4 (ADR-007 U1).
	if got := db.count("observer_events WHERE reason = $1", ReasonStorageDegraded); got != 1 {
		t.Errorf("%d storage_degraded events, want 1", got)
	}
	if got := db.count("observer_events WHERE reason = 'before_outage'"); got != 1 {
		t.Error("the event from before the outage was lost")
	}
}

// TestRestartRecovery is TASK-015 AC3 with a fake clock: Hub A opens an
// incident and stops; Hub B starts on the same database. The incident is open
// under the same ID, OBSERVER_START names A and A's last committed_at, the
// incident has an observer_restart step, and no new judgment is made while the
// grace runs. Then the node recovers and the restored incident closes.
func TestRestartRecovery(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	a := db.open(idA)
	stA, _, err := a.Restore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spA := newStepper(t, stA, graceOver(), a)
	end := spA.run(t0, 20, "node-2", "node-3")
	incsA := spA.st.Incidents()
	if len(incsA) != 1 {
		t.Fatalf("Hub A has %d incidents, want 1", len(incsA))
	}
	waitFor(t, "Hub A's queue to empty", func() bool { return idle(a) })
	if err := a.Close(ctx); err != nil {
		t.Fatalf("close A: %v", err)
	}
	var lastA time.Time
	if err := db.admin.QueryRow(ctx, "SELECT last_committed_at FROM "+db.schema+".hub_instances WHERE hub_instance_id = $1", idA).Scan(&lastA); err != nil {
		t.Fatal(err)
	}

	// Hub B.
	clockB := end.Add(time.Second)
	b := db.open(idB, func(o *Options) { o.Now = func() time.Time { return clockB } })
	stB, closed, err := b.Restore(ctx)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(closed) != 0 {
		t.Errorf("%d closed incidents restored, want 0", len(closed))
	}
	incsB := stB.Incidents()
	if len(incsB) != 1 || incsB[0].ID != incsA[0].ID || incsB[0].Key != incsA[0].Key {
		t.Fatalf("Hub B restored %+v, want the incident %s", incsB, incsA[0].ID)
	}
	if !incsB[0].FirstSignalAt.Equal(incsA[0].FirstSignalAt) || incsB[0].Severity != incsA[0].Severity {
		t.Errorf("restored first signal %s severity %s; Hub A had %s %s",
			incsB[0].FirstSignalAt, incsB[0].Severity, incsA[0].FirstSignalAt, incsA[0].Severity)
	}

	// The grace: nobody has reported to B yet, and B judges nothing new.
	spB := newStepper(t, stB, engine.HubInfo{StartedAt: clockB, TokenReviewOKAt: clockB}, b)
	now := clockB
	for range 14 {
		now = now.Add(time.Second)
		for _, e := range spB.step(now) {
			if e.Type == engine.EventStateTransition || e.Type == engine.EventIncidentOpened {
				t.Fatalf("B judged during the grace: %s %s %s -> %s", e.Type, e.Kind, e.Target, e.To)
			}
		}
	}
	if got := spB.st.Incidents(); len(got) != 1 || got[0].ID != incsA[0].ID {
		t.Fatalf("B's incidents during the grace: %+v", got)
	}

	waitFor(t, "Hub B's queue to empty", func() bool { return idle(b) })
	var detail string
	if err := db.admin.QueryRow(ctx,
		"SELECT detail FROM "+db.schema+".observer_events WHERE hub_instance_id = $1 AND reason = $2", idB, ReasonObserverStart).
		Scan(&detail); err != nil {
		t.Fatalf("no OBSERVER_START for B: %v", err)
	}
	if !strings.Contains(detail, idA) || !strings.Contains(detail, lastA.UTC().Format(time.RFC3339Nano)) {
		t.Errorf("OBSERVER_START %q lacks A's ID %s or its last committed_at %s", detail, idA, lastA.UTC().Format(time.RFC3339Nano))
	}
	if got := db.count("incident_transitions WHERE incident_id = $1 AND type = 'observer_restart'", incsA[0].ID); got != 1 {
		t.Errorf("%d observer_restart steps, want 1", got)
	}

	// node-1 comes back: the restored incident closes under its own ID.
	for range 2 {
		now = now.Add(time.Second)
		spB.step(now, "node-1", "node-2", "node-3")
	}
	if len(spB.st.Incidents()) != 0 {
		t.Fatalf("incident still open in B after two receipts: %+v", spB.st.Incidents())
	}
	waitFor(t, "Hub B's queue to empty", func() bool { return idle(b) })
	var open bool
	var closedAt *time.Time
	if err := db.admin.QueryRow(ctx, "SELECT open, closed_at FROM "+db.schema+".incidents WHERE incident_id = $1", incsA[0].ID).
		Scan(&open, &closedAt); err != nil {
		t.Fatal(err)
	}
	if open || closedAt == nil {
		t.Errorf("stored incident open=%v closed_at=%v after B closed it", open, closedAt)
	}
	// The numbering carried on from A: no step was lost to a key clash.
	var maxSeq, n int
	if err := db.admin.QueryRow(ctx, "SELECT max(transition_seq), count(*) FROM "+db.schema+".incident_transitions WHERE incident_id = $1", incsA[0].ID).
		Scan(&maxSeq, &n); err != nil || maxSeq != n {
		t.Errorf("steps: max seq %d, count %d (%v)", maxSeq, n, err)
	}
	if b.Status().Dropped != 0 {
		t.Errorf("B dropped %d events", b.Status().Dropped)
	}
}

// TestIncidentIDsDoNotMeet is TASK-015 AC4 against the database: two Hub
// instances both open "the first incident" and both rows are stored, because
// the IDs carry the instance's prefix. (The engine's determinism test,
// TASK-009 AC2 (e), is in the engine package.)
func TestIncidentIDsDoNotMeet(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	// Both Hubs start before either has written, so neither restores the
	// other's incident: two instances running side by side, as in E5-b.
	type hub struct {
		s  *Store
		sp *stepper
	}
	var hubs []hub
	for _, id := range []string{idA, idB} {
		s := db.open(id)
		st, _, err := s.Restore(ctx)
		if err != nil {
			t.Fatal(err)
		}
		hubs = append(hubs, hub{s, newStepper(t, st, graceOver(), s)})
	}
	var ids []string
	for _, h := range hubs {
		h.sp.run(t0, 20, "node-2", "node-3")
		inc := h.sp.st.Incidents()
		if len(inc) != 1 {
			t.Fatalf("Hub %s has %d incidents", h.s.opts.HubInstanceID[:8], len(inc))
		}
		ids = append(ids, inc[0].ID)
	}
	for _, h := range hubs {
		waitFor(t, "queue to empty", func() bool { return idle(h.s) })
	}
	if ids[0] == ids[1] {
		t.Fatalf("both instances made the ID %s", ids[0])
	}
	if got := db.count("incidents"); got != 2 {
		t.Errorf("%d incident rows, want 2 (one per instance)", got)
	}
	if h := hubs[0].s.Status().Dropped + hubs[1].s.Status().Dropped; h != 0 {
		t.Errorf("%d events dropped: a key clash would show here", h)
	}
}

// TestRetention is TASK-015 AC6: over the limit the oldest closed incidents go
// first, an open incident stays, and so do the newest events.
func TestRetention(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA, func(o *Options) { o.Retention = 5 })
	conn := db.conn()
	ctx := context.Background()

	// Three open incidents, opened first, then eight that open and close.
	for i := range 3 {
		id := fmt.Sprintf("inc-aaaaaaaa-open%02d", i)
		mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened(id, engine.KindAvailability, fmt.Sprint("open-", i), "down", t0.Add(time.Duration(i)*time.Second))}))
	}
	var closedIDs []string
	for i := range 8 {
		id := fmt.Sprintf("inc-aaaaaaaa-shut%02d", i)
		closedIDs = append(closedIDs, id)
		at := t0.Add(time.Minute + time.Duration(i)*time.Second)
		mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened(id, engine.KindLatency, fmt.Sprint("svc-", i), "warn", at)}))
		mustWrite(t, s, conn, makeItem(s, []engine.Event{evClosed(id, engine.KindLatency, fmt.Sprint("svc-", i), "warn", at.Add(30*time.Second))}))
	}
	for i := range 12 {
		mustWrite(t, s, conn, makeItem(s, []engine.Event{evObserver(fmt.Sprint("obs", i), t0.Add(time.Duration(i)*time.Second))}))
	}
	if err := s.Prune(ctx); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	if got := db.count("incidents"); got != 5 {
		t.Errorf("%d incidents kept, want 5", got)
	}
	if got := db.count("incidents WHERE open"); got != 3 {
		t.Errorf("%d open incidents kept, want all 3", got)
	}
	// The two newest closed ones are the ones that stay.
	for i, id := range closedIDs {
		want := 0
		if i >= 6 {
			want = 1
		}
		if got := db.count("incidents WHERE incident_id = $1", id); got != want {
			t.Errorf("closed incident %s present=%d, want %d", id, got, want)
		}
	}
	if got := db.count("incident_transitions WHERE incident_id = $1", closedIDs[0]); got != 0 {
		t.Error("the steps of a removed incident are still there")
	}
	if got := db.count("incident_transitions WHERE incident_id = $1", closedIDs[7]); got != 2 {
		t.Errorf("the kept incident has %d steps, want 2", got)
	}
	if got := db.count("observer_events"); got != 5 {
		t.Errorf("%d K4 rows kept, want 5", got)
	}
	if got := db.count("observer_events WHERE reason = 'obs11'"); got != 1 {
		t.Error("the newest event was removed")
	}
	if got := db.count("observer_events WHERE reason = 'obs0'"); got != 0 {
		t.Error("the oldest event was kept")
	}
	if got := s.Status().Pruned; got != 6+7 {
		t.Errorf("pruned counter %d, want 13", got)
	}
}

// TestEvidenceBoundInDatabase: evidence over 2 KiB is stored cut and marked.
func TestEvidenceBoundInDatabase(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	big := engine.Evidence{Rule: "ADR-006 D2 DOWN", Actual: "2 of 3", Note: strings.Repeat("n", 5000)}
	for i := range 30 {
		big.Points = append(big.Points, engine.PointResult{Agent: fmt.Sprint("node-", i), Outcome: "refused", Streak: 2})
	}
	ev := evOpened("inc-aaaaaaaa-000001", engine.KindAvailability, "cart", "down", t0)
	ev.Evidence = &big
	mustWrite(t, s, db.conn(), makeItem(s, []engine.Event{ev}))

	var size int
	var truncated bool
	if err := db.admin.QueryRow(context.Background(),
		"SELECT length(evidence::text), truncated FROM "+db.schema+".incidents").Scan(&size, &truncated); err != nil {
		t.Fatal(err)
	}
	// jsonb::text adds spaces after separators, so allow for that in the
	// check; the writer's own bound is on the compact form.
	if size > maxEvidenceBytes*3/2 || !truncated {
		t.Errorf("stored evidence is %d bytes truncated=%v, want it cut and marked", size, truncated)
	}
}

// TestExport: the range, both event tables merged oldest first, the gaps, and
// the incidents that were open in the range.
func TestExport(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA, func(o *Options) { o.Retention = 4 })
	conn := db.conn()
	ctx := context.Background()

	mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened("inc-a-1", engine.KindAvailability, "cart", "down", t0)}))
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evClosed("inc-a-1", engine.KindAvailability, "cart", "down", t0.Add(time.Minute))}))
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened("inc-a-2", engine.KindNode, "node-1", "unreachable", t0.Add(2*time.Minute))}))
	for i := range 6 {
		mustWrite(t, s, conn, makeItem(s, []engine.Event{evObserver(fmt.Sprint("obs", i), t0.Add(time.Duration(i)*30*time.Second))}))
	}
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}

	ex, err := s.Export(ctx, t0.Add(-10*time.Minute), t0.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if len(ex.Incidents) != 2 {
		t.Fatalf("%d incidents in the bundle, want 2: %+v", len(ex.Incidents), ex.Incidents)
	}
	for i := 1; i < len(ex.Events); i++ {
		if ex.Events[i].At.Before(ex.Events[i-1].At) {
			t.Fatalf("events are not oldest first: %v before %v", ex.Events[i].At, ex.Events[i-1].At)
		}
	}
	var steps int
	for _, e := range ex.Events {
		if strings.HasPrefix(e.Type, "incident_") && e.IncidentID != "" {
			steps++
		}
	}
	if steps != 3 {
		t.Errorf("%d incident steps in the events, want 3", steps)
	}
	// Retention is 4 and there are 4 K4 rows kept: the history starts at the
	// oldest of them, and the request began earlier.
	var eventsGap bool
	for _, g := range ex.Gaps {
		if g.Section == "events" && g.From.Equal(t0.Add(-10*time.Minute)) && g.To.After(g.From) {
			eventsGap = true
		}
	}
	if !eventsGap {
		t.Errorf("no events gap reported for a range that starts before the kept history: %+v", ex.Gaps)
	}

	// A narrow range holds only what was open or happened in it.
	narrow, err := s.Export(ctx, t0.Add(3*time.Minute), t0.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(narrow.Incidents) != 1 || narrow.Incidents[0].ID != "inc-a-2" {
		t.Errorf("narrow range incidents %+v, want only the one still open", narrow.Incidents)
	}
}

// TestRestoreWithoutHistory: a new database restores an empty state and still
// writes OBSERVER_START.
func TestRestoreWithoutHistory(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	st, closed, err := s.Restore(context.Background())
	if err != nil || len(closed) != 0 || len(st.Incidents()) != 0 {
		t.Fatalf("Restore = (%d open, %d closed, %v)", len(st.Incidents()), len(closed), err)
	}
	waitFor(t, "OBSERVER_START to be stored", func() bool {
		return idle(s) && db.count("observer_events WHERE reason = $1", ReasonObserverStart) == 1
	})
	var detail string
	if err := db.admin.QueryRow(context.Background(),
		"SELECT detail FROM "+db.schema+".observer_events WHERE reason = $1", ReasonObserverStart).Scan(&detail); err != nil || !strings.Contains(detail, "no previous instance") {
		t.Errorf("OBSERVER_START %q (%v)", detail, err)
	}
}

// TestRestoreWhenDatabaseIsAway: the Hub starts anyway, degraded, and the
// start event is stored once the database is back.
func TestRestoreWhenDatabaseIsAway(t *testing.T) {
	db := newTestDB(t)
	px := newProxy(t, db.hostPort())
	px.Down()
	s := db.openDSN(db.dsnVia(px), idA)
	if s.Status().State != StateDegraded {
		t.Fatalf("state %s, want degraded", s.Status().State)
	}
	st, closed, err := s.Restore(context.Background())
	if err == nil {
		t.Error("Restore reported no error with the database away")
	}
	if len(st.Incidents()) != 0 || len(closed) != 0 {
		t.Error("Restore returned state it cannot have read")
	}
	if errors.Is(err, ErrInsecureDSN) {
		t.Errorf("unexpected error kind: %v", err)
	}
	px.Up()
	waitFor(t, "OBSERVER_START to be stored after the database returned", func() bool {
		return idle(s) && db.count("observer_events WHERE reason = $1", ReasonObserverStart) == 1
	})
	if s.Status().State != StateOK {
		t.Errorf("state %s after the database returned", s.Status().State)
	}
}

// TestClosedRecoveredAtComesFromTheEvent: the database row takes the close
// event's recovery time, not the close time, on both write paths — event only
// and with a snapshot whose recovery time is still empty (TASK-013 E2-a dry
// run: a short restart gets its recovery time in the closing Step).
func TestClosedRecoveredAtComesFromTheEvent(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()
	recovered := t0.Add(6 * time.Second)
	closedAt := t0.Add(57 * time.Second)

	read := func(id string) time.Time {
		t.Helper()
		var got time.Time
		if err := db.admin.QueryRow(context.Background(),
			"SELECT recovered_at FROM "+db.schema+".incidents WHERE incident_id = $1", id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Event only.
	const idEv = "inc-aaaaaaaa-000101"
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened(idEv, engine.KindAvailability, "email", "down", t0)}))
	closeEv := evClosed(idEv, engine.KindAvailability, "email", "down", closedAt)
	closeEv.RecoveredAt = recovered
	mustWrite(t, s, conn, makeItem(s, []engine.Event{closeEv}))
	if got := read(idEv); !got.Equal(recovered) {
		t.Errorf("event-only close: recovered_at %s, want %s", got, recovered)
	}

	// With a snapshot that has no recovery time yet.
	const idSn = "inc-aaaaaaaa-000102"
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened(idSn, engine.KindAvailability, "cart", "down", t0)}))
	snap := engine.Incident{
		ID:       idSn,
		Key:      engine.IncidentKey{Target: "cart", Kind: engine.KindAvailability},
		Severity: engine.SeverityDown, MaxSeverity: engine.SeverityDown,
		OpenedAt: t0,
	}
	closeSn := evClosed(idSn, engine.KindAvailability, "cart", "down", closedAt)
	closeSn.RecoveredAt = recovered
	mustWrite(t, s, conn, makeItem(s, []engine.Event{closeSn}, snap))
	if got := read(idSn); !got.Equal(recovered) {
		t.Errorf("snapshot close: recovered_at %s, want %s", got, recovered)
	}

	// Neither has one: the close time stands in.
	const idNone = "inc-aaaaaaaa-000103"
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evOpened(idNone, engine.KindAvailability, "ad", "down", t0)}))
	mustWrite(t, s, conn, makeItem(s, []engine.Event{evClosed(idNone, engine.KindAvailability, "ad", "down", closedAt)}))
	if got := read(idNone); !got.Equal(closedAt) {
		t.Errorf("no recovery time: recovered_at %s, want the close time %s", got, closedAt)
	}
}
