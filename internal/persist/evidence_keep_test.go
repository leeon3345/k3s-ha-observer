package persist

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// TASK-017: the evidence column keeps what the incident opened on, holds what
// it closed on next to it as recovery_evidence, and reads back a row written
// before that unchanged.

var (
	openingEv  = engine.Evidence{Rule: "ADR-005 D1 Unreachable", Threshold: "15s", Actual: "no receipt for 15s", Note: "last receipt 00:00:01Z"}
	recoveryEv = engine.Evidence{Rule: "ADR-005 D4 recovery", Threshold: "recovery 2 receipts", Actual: "2 consecutive receipts under 10s apart"}
)

func readIncident(t *testing.T, db *testDB, id string) storedIncident {
	t.Helper()
	got, err := queryIncidents(context.Background(), db.conn(), "WHERE incident_id = $1", id)
	if err != nil || len(got) != 1 {
		t.Fatalf("read %s: %d rows, %v", id, len(got), err)
	}
	return got[0]
}

// Without a snapshot (the event is all there is): an updated event leaves the
// evidence alone, and the close adds recovery_evidence beside it.
func TestEvidenceKeptThroughUpdateAndCloseFromEvents(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()
	const id = "inc-aaaaaaaa-000201"

	open := evOpened(id, engine.KindNode, "master-2", "unreachable", t0)
	open.Evidence = &openingEv
	mustWrite(t, s, conn, makeItem(s, []engine.Event{open}))

	upd := evUpdated(id, engine.KindNode, "master-2", "unreachable", t0.Add(5*time.Second))
	upd.Evidence = &engine.Evidence{Rule: "a step's own evidence", Actual: "later"}
	mustWrite(t, s, conn, makeItem(s, []engine.Event{upd}))
	if si := readIncident(t, db, id); si.toAPI().Evidence.Rule != openingEv.Rule {
		t.Fatalf("an updated event replaced the opening evidence: %+v", si.toAPI().Evidence)
	}

	cl := evClosed(id, engine.KindNode, "master-2", "unreachable", t0.Add(time.Minute))
	cl.Evidence = &openingEv
	cl.RecoveryEvidence = &recoveryEv
	mustWrite(t, s, conn, makeItem(s, []engine.Event{cl}))

	got := readIncident(t, db, id).toAPI()
	if got.Evidence.Rule != openingEv.Rule || got.Evidence.Actual != openingEv.Actual {
		t.Errorf("evidence after the close = %+v, want the opening evidence %+v", got.Evidence, openingEv)
	}
	if got.RecoveryEvidence == nil || got.RecoveryEvidence.Rule != recoveryEv.Rule || got.RecoveryEvidence.Actual != recoveryEv.Actual {
		t.Errorf("recovery evidence = %+v, want %+v", got.RecoveryEvidence, recoveryEv)
	}
	// The row still decodes as the engine's incident, with both.
	eng := readIncident(t, db, id).toEngine()
	if eng.Evidence.Rule != openingEv.Rule || eng.RecoveryEvidence == nil || eng.RecoveryEvidence.Rule != recoveryEv.Rule {
		t.Errorf("engine incident evidence %+v, recovery %+v", eng.Evidence, eng.RecoveryEvidence)
	}
}

// With a snapshot: the close writes the whole row, and the opening evidence is
// the snapshot's, not the close event's.
func TestEvidenceKeptThroughCloseFromSnapshot(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()
	const id = "inc-aaaaaaaa-000202"

	open := evOpened(id, engine.KindNode, "master-3", "unreachable", t0)
	open.Evidence = &openingEv
	mustWrite(t, s, conn, makeItem(s, []engine.Event{open}))

	snap := engine.Incident{
		ID: id, Key: engine.IncidentKey{Target: "master-3", Kind: engine.KindNode},
		Severity: engine.SeverityUnreachable, MaxSeverity: engine.SeverityUnreachable, OpenedAt: t0, Evidence: openingEv,
	}
	cl := evClosed(id, engine.KindNode, "master-3", "unreachable", t0.Add(time.Minute))
	cl.Evidence = &openingEv
	cl.RecoveryEvidence = &recoveryEv
	mustWrite(t, s, conn, makeItem(s, []engine.Event{cl}, snap))

	got := readIncident(t, db, id).toAPI()
	if got.Evidence.Rule != openingEv.Rule || got.RecoveryEvidence == nil || got.RecoveryEvidence.Rule != recoveryEv.Rule {
		t.Errorf("evidence %+v, recovery %+v", got.Evidence, got.RecoveryEvidence)
	}
}

// (d) A row written before TASK-017: the evidence column holds the recovery
// judgment (it overwrote the opening one) and has no recovery_evidence. It is
// read as it always was, with no error and no invented recovery evidence.
func TestRowBeforeTask017ReadsUnchanged(t *testing.T) {
	db := newTestDB(t)
	s := db.open(idA)
	conn := db.conn()
	const id = "inc-aaaaaaaa-000203"

	open := evOpened(id, engine.KindNode, "master-1", "unreachable", t0)
	mustWrite(t, s, conn, makeItem(s, []engine.Event{open}))
	snap := engine.Incident{
		ID: id, Key: engine.IncidentKey{Target: "master-1", Kind: engine.KindNode},
		Severity: engine.SeverityUnreachable, MaxSeverity: engine.SeverityUnreachable, OpenedAt: t0,
		Evidence: recoveryEv, // what the old engine left in the column
	}
	cl := evClosed(id, engine.KindNode, "master-1", "unreachable", t0.Add(time.Minute))
	cl.Evidence = nil
	mustWrite(t, s, conn, makeItem(s, []engine.Event{cl}, snap))

	si := readIncident(t, db, id)
	got := si.toAPI()
	if got.Evidence.Rule != recoveryEv.Rule || got.RecoveryEvidence != nil {
		t.Errorf("old-format row: evidence %+v, recovery %+v", got.Evidence, got.RecoveryEvidence)
	}
	if eng := si.toEngine(); eng.RecoveryEvidence != nil || eng.Evidence.Rule != recoveryEv.Rule {
		t.Errorf("old-format row as the engine's: %+v", eng)
	}
}

// The JSON of a stored row, old and new, decodes without a database.
func TestStoredEvidenceJSONBothFormats(t *testing.T) {
	oldRaw := mustJSON(recoveryEv)
	newRaw, truncated := evidenceColumn(openingEv, &recoveryEv, maxEvidenceBytes)
	if truncated {
		t.Fatalf("a small evidence was cut: %s", newRaw)
	}

	old := storedIncident{evidenceRaw: []byte(oldRaw)}.toAPI()
	if old.Evidence.Rule != recoveryEv.Rule || old.RecoveryEvidence != nil {
		t.Errorf("old format: %+v / %+v", old.Evidence, old.RecoveryEvidence)
	}
	cur := storedIncident{evidenceRaw: []byte(newRaw)}.toAPI()
	if cur.Evidence.Rule != openingEv.Rule || cur.RecoveryEvidence == nil || cur.RecoveryEvidence.Rule != recoveryEv.Rule {
		t.Errorf("new format: %+v / %+v", cur.Evidence, cur.RecoveryEvidence)
	}
	// The members of the opening evidence are at the top level, as before.
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(newRaw), &top); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"rule", "threshold", "actual", "recovery_evidence"} {
		if _, ok := top[k]; !ok {
			t.Errorf("stored evidence has no %q member: %s", k, newRaw)
		}
	}
	// An empty column and an open incident are not an error either.
	if e := (storedIncident{}).toAPI(); e.RecoveryEvidence != nil {
		t.Errorf("empty row has recovery evidence: %+v", e)
	}
}

// The opening evidence and the recovery evidence are bounded one by one: a
// large recovery evidence does not squeeze the opening evidence.
func TestEvidenceColumnBoundsEachPartOnItsOwn(t *testing.T) {
	big := recoveryEv
	big.Note = strings.Repeat("r", 6000)
	raw, truncated := evidenceColumn(openingEv, &big, maxEvidenceBytes)
	if !truncated {
		t.Error("an oversized recovery evidence was not marked cut")
	}
	got := storedIncident{evidenceRaw: []byte(raw)}.toAPI()
	if got.Evidence.Note != openingEv.Note || got.Evidence.Truncated {
		t.Errorf("the opening evidence was cut by the recovery's size: %+v", got.Evidence)
	}
	// The cut is marked where it happened, so the API and the screen can say
	// which part was shortened.
	if got.RecoveryEvidence == nil || !got.RecoveryEvidence.Truncated {
		t.Errorf("the cut recovery evidence is not marked truncated: %+v", got.RecoveryEvidence)
	}
	if got.RecoveryEvidence == nil || len(mustJSON(got.RecoveryEvidence)) > maxEvidenceBytes+64 {
		t.Errorf("the recovery evidence is not bounded: %d bytes", len(mustJSON(got.RecoveryEvidence)))
	}
}
