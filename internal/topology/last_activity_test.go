package topology

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
)

// TASK-014 (Design decision 2026-11-28): the Edge carries last_activity_at, the
// time its state is judged from. These tests pin that it is that very time:
// (a) a dump with activity moves it, (b) a dump with none leaves it where it
// was while last_seen_at moves on, (c) ten minutes after it the Edge is idle
// and it still reads the same.

// busy is the entry of a live connection: its timeout was just reset to the
// maximum. quiet is the same connection with nothing on it for an hour.
func busy() fl  { return feCurrency(estMax) }
func quiet() fl { return feCurrency(estMax - 3600) }

func edgeOf(t *testing.T, g api.Topology) api.TopologyEdge {
	t.Helper()
	return findEdge(t, g, "frontend", "currencyservice")
}

func TestLastActivityMovesWithActivity(t *testing.T) {
	s := NewState(Options{Namespace: ns})

	first := t0.Add(10 * time.Second)
	f := busy()
	f.isNew = true
	s, g := build(s, first, batch("master-2", first, estMax, f))
	if got := edgeOf(t, g).LastActivityAt; !got.Equal(first) {
		t.Fatalf("after the first dump: last_activity_at = %v, want %v", got, first)
	}

	later := first.Add(10 * time.Second)
	_, g = build(s, later, batch("master-2", later, estMax, busy()))
	e := edgeOf(t, g)
	if !e.LastActivityAt.Equal(later) || !e.LastSeenAt.Equal(later) {
		t.Fatalf("a dump with activity: last_activity_at = %v, last_seen_at = %v, both want %v", e.LastActivityAt, e.LastSeenAt, later)
	}
}

func TestLastActivityStaysWhenNothingHappens(t *testing.T) {
	s := NewState(Options{Namespace: ns})

	active := t0.Add(10 * time.Second)
	f := busy()
	f.isNew = true
	s, _ = build(s, active, batch("master-2", active, estMax, f))

	later := active.Add(30 * time.Second)
	_, g := build(s, later, batch("master-2", later, estMax, quiet()))
	e := edgeOf(t, g)
	if !e.LastActivityAt.Equal(active) {
		t.Fatalf("a dump with no activity moved last_activity_at to %v, want %v", e.LastActivityAt, active)
	}
	// last_seen_at is the receipt time of every dump that still holds an
	// entry: it moved, which is why it cannot stand for activity.
	if !e.LastSeenAt.Equal(later) {
		t.Fatalf("last_seen_at = %v, want %v", e.LastSeenAt, later)
	}
}

func TestIdleTenMinutesAfterLastActivity(t *testing.T) {
	s := NewState(Options{Namespace: ns})

	last := t0.Add(10 * time.Second)
	f := busy()
	f.isNew = true
	s, _ = build(s, last, batch("master-2", last, estMax, f))

	var g api.Topology
	at := last
	for at.Sub(last) < 10*time.Minute { // quiet dumps up to exactly ten minutes
		at = at.Add(10 * time.Second)
		s, g = build(s, at, batch("master-2", at, estMax, quiet()))
	}
	if e := edgeOf(t, g); e.State != api.EdgeActive || !e.LastActivityAt.Equal(last) {
		t.Fatalf("at last_activity_at + %v: state = %s, last_activity_at = %v; want active and %v", at.Sub(last), e.State, e.LastActivityAt, last)
	}

	at = at.Add(10 * time.Second) // the first dump past ten minutes
	_, g = build(s, at, batch("master-2", at, estMax, quiet()))
	e := edgeOf(t, g)
	if e.State != api.EdgeIdle {
		t.Fatalf("at last_activity_at + %v: state = %s, want idle", at.Sub(last), e.State)
	}
	if !e.LastActivityAt.Equal(last) {
		t.Fatalf("idle Edge: last_activity_at = %v, want it unchanged at %v", e.LastActivityAt, last)
	}
}
