package conntrack

import (
	"net/netip"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

const (
	sAll   = StatusSeenReply | StatusAssured | StatusConfirmed
	sUnrep = StatusConfirmed
)

// ent builds an entry the way the kernel reports a Pod -> Service call: orig
// towards a ClusterIP, reply from the DNAT'ed backend (ADR-011 DR-8 shape).
func ent(id uint32, sport uint16, state TCPState, status Status) Entry {
	return Entry{
		ID:       id,
		Orig:     Tuple{Src: addr("10.42.1.26"), Dst: addr("10.43.74.79"), SrcPort: sport, DstPort: 7000},
		Reply:    Tuple{Src: addr("10.42.0.26"), Dst: addr("10.42.1.26"), SrcPort: 7000, DstPort: sport},
		State:    state,
		HasState: true,
		Status:   status,
		Timeout:  100,
	}
}

func flowByID(t *testing.T, s Summary, id uint32) wire.Flow {
	t.Helper()
	for _, f := range s.Flows {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("no flow with id %d in %+v", id, s.Flows)
	return wire.Flow{}
}

func hasID(s Summary, id uint32) bool {
	for _, f := range s.Flows {
		if f.ID == id {
			return true
		}
	}
	return false
}

// AC2 (a): a TIME_WAIT entry that stays in the table for 120 seconds shows in
// a dozen 10-second dumps and is one new connection, not twelve.
func TestTimeWaitEntryIsCountedOnce(t *testing.T) {
	mem := Memory{}
	base := []Entry{ent(1, 40001, StateEstablished, sAll)}
	_, mem = Summarize(mem, base, 0) // baseline

	totalNew := 0
	tw := ent(2, 40002, StateTimeWait, sAll)
	for dump := 0; dump < 12; dump++ {
		sum, next := Summarize(mem, append([]Entry{base[0]}, tw), 0)
		mem = next
		totalNew += sum.New
		if dump > 0 && flowByID(t, sum, 2).New {
			t.Fatalf("dump %d: the same TIME_WAIT entry is new again", dump)
		}
	}
	if totalNew != 1 {
		t.Fatalf("new connections over 12 dumps = %d, want 1", totalNew)
	}
}

// AC2 (b): the first dump after a collector start is a baseline and counts no
// new connection, including after a restart (a fresh Memory).
func TestFirstDumpIsABaseline(t *testing.T) {
	table := []Entry{ent(1, 40001, StateEstablished, sAll), ent(2, 40002, StateTimeWait, sAll)}

	sum, mem := Summarize(Memory{}, table, 0)
	if !sum.Baseline || sum.New != 0 {
		t.Fatalf("first dump: baseline=%v new=%d, want true, 0", sum.Baseline, sum.New)
	}
	for _, f := range sum.Flows {
		if f.New {
			t.Fatalf("flow %d is new in a baseline", f.ID)
		}
	}
	if !mem.Started() {
		t.Fatal("memory not started after the first dump")
	}

	// A connection that appears in the second dump is new.
	sum, _ = Summarize(mem, append(table, ent(3, 40003, StateEstablished, sAll)), 0)
	if sum.Baseline || sum.New != 1 || !flowByID(t, sum, 3).New || flowByID(t, sum, 1).New {
		t.Fatalf("second dump: %+v", sum)
	}

	// The collector restarts: a fresh Memory, the same table, again zero.
	sum, _ = Summarize(Memory{}, append(table, ent(3, 40003, StateEstablished, sAll)), 0)
	if !sum.Baseline || sum.New != 0 {
		t.Fatalf("after a restart: baseline=%v new=%d, want true, 0", sum.Baseline, sum.New)
	}
}

// A conntrack ID reused for another connection is a new connection: the Key is
// the ID with both tuples (ADR-011 D2).
func TestReusedIDWithOtherTuplesIsNew(t *testing.T) {
	_, mem := Summarize(Memory{}, []Entry{ent(7, 40001, StateEstablished, sAll)}, 0)
	sum, _ := Summarize(mem, []Entry{ent(7, 40999, StateEstablished, sAll)}, 0)
	if sum.New != 1 || !flowByID(t, sum, 7).New {
		t.Fatalf("reused ID: %+v", sum)
	}
}

// AC2 (c): an attempt without a reply counts from the second consecutive dump,
// once.
func TestUnansweredFromTheSecondDump(t *testing.T) {
	syn := ent(5, 41000, StateSynSent, sUnrep)
	_, mem := Summarize(Memory{}, nil, 0)

	sum, mem := Summarize(mem, []Entry{syn}, 0)
	if flowByID(t, sum, 5).Unanswered || sum.Unanswered != 0 {
		t.Fatal("counted after one dump")
	}
	sum, mem = Summarize(mem, []Entry{syn}, 0)
	if !flowByID(t, sum, 5).Unanswered || sum.Unanswered != 1 {
		t.Fatalf("not counted on the second dump: %+v", sum)
	}
	sum, _ = Summarize(mem, []Entry{syn}, 0)
	if flowByID(t, sum, 5).Unanswered || sum.Unanswered != 0 {
		t.Fatal("counted again on the third dump")
	}
}

// A handshake that completes between two dumps never counts.
func TestAnsweredBetweenDumpsIsNotUnanswered(t *testing.T) {
	_, mem := Summarize(Memory{}, nil, 0)
	_, mem = Summarize(mem, []Entry{ent(5, 41000, StateSynSent, sUnrep)}, 0)
	sum, mem := Summarize(mem, []Entry{ent(5, 41000, StateEstablished, sAll)}, 0)
	if sum.Unanswered != 0 || flowByID(t, sum, 5).Unanswered {
		t.Fatalf("an answered connection counted: %+v", sum)
	}
	// And a later unanswered streak of the same key starts from one again.
	sum, _ = Summarize(mem, []Entry{ent(5, 41000, StateSynSent, sUnrep)}, 0)
	if sum.Unanswered != 0 {
		t.Fatal("the streak did not restart")
	}
}

// AC2 (d): an unanswered entry that vanishes is counted once as a Gone flow;
// one already counted is not counted again, and one that was answered never.
func TestUnansweredThatVanishes(t *testing.T) {
	syn := ent(5, 41000, StateSynSent, sUnrep)

	// Vanishes after one unanswered dump: reported once, as a gone flow.
	_, mem := Summarize(Memory{}, nil, 0)
	_, mem = Summarize(mem, []Entry{syn}, 0)
	sum, mem := Summarize(mem, nil, 0)
	if sum.Unanswered != 1 || len(sum.Flows) != 1 {
		t.Fatalf("vanished unanswered: %+v", sum)
	}
	g := sum.Flows[0]
	if !g.Gone || !g.Unanswered || g.New || g.ID != 5 || g.OrigDport != 7000 {
		t.Fatalf("gone flow = %+v", g)
	}
	sum, _ = Summarize(mem, nil, 0)
	if sum.Unanswered != 0 || len(sum.Flows) != 0 {
		t.Fatalf("reported again: %+v", sum)
	}

	// Counted on the second dump, then vanishes: no second count.
	_, mem = Summarize(Memory{}, nil, 0)
	_, mem = Summarize(mem, []Entry{syn}, 0)
	_, mem = Summarize(mem, []Entry{syn}, 0) // counted here
	sum, _ = Summarize(mem, nil, 0)
	if sum.Unanswered != 0 || len(sum.Flows) != 0 {
		t.Fatalf("double count: %+v", sum)
	}

	// An answered connection that vanishes is just gone from the table.
	_, mem = Summarize(Memory{}, nil, 0)
	_, mem = Summarize(mem, []Entry{ent(6, 41001, StateEstablished, sAll)}, 0)
	sum, _ = Summarize(mem, nil, 0)
	if sum.Unanswered != 0 || len(sum.Flows) != 0 {
		t.Fatalf("an answered connection vanished: %+v", sum)
	}
}

// CLOSE is never an error signal: it keeps SEEN_REPLY from the connection that
// was answered, and carries no mark.
func TestCloseIsNotAnErrorSignal(t *testing.T) {
	_, mem := Summarize(Memory{}, nil, 0)
	for i := 0; i < 4; i++ {
		var sum Summary
		sum, mem = Summarize(mem, []Entry{ent(8, 42000, StateClose, sAll)}, 0)
		if sum.Unanswered != 0 {
			t.Fatalf("dump %d: CLOSE counted as unanswered", i)
		}
	}
}

func TestLimitKeepsMarksAndLiveConnectionsFirst(t *testing.T) {
	_, mem := Summarize(Memory{}, []Entry{
		ent(1, 1001, StateEstablished, sAll),
		ent(2, 1002, StateTimeWait, sAll),
		ent(3, 1003, StateTimeWait, sAll),
	}, 0)
	cur := []Entry{
		ent(2, 1002, StateTimeWait, sAll),
		ent(3, 1003, StateTimeWait, sAll),
		ent(1, 1001, StateEstablished, sAll),
		ent(4, 1004, StateTimeWait, sAll), // new, so it is kept over the old TIME_WAITs
		ent(5, 1005, StateClose, sAll),    // new
	}
	sum, _ := Summarize(mem, cur, 3)
	if len(sum.Flows) != 3 || sum.Dropped != 2 {
		t.Fatalf("flows=%d dropped=%d, want 3 and 2", len(sum.Flows), sum.Dropped)
	}
	for _, id := range []uint32{4, 5} {
		if !hasID(sum, id) {
			t.Errorf("new flow %d was dropped", id)
		}
	}
	if !hasID(sum, 1) {
		t.Error("the live ESTABLISHED flow was dropped")
	}
	// A dropped flow is still remembered, so it is not "new" again next dump.
	sum2, _ := Summarize(mem, cur, 0)
	if sum2.New != 2 {
		t.Fatalf("new = %d, want 2", sum2.New)
	}
}

func TestEntriesTheContractCannotCarryAreSkipped(t *testing.T) {
	noID := ent(0, 1001, StateEstablished, sAll)
	noPort := ent(2, 1002, StateEstablished, sAll)
	noPort.Reply.DstPort = 0
	mapped := ent(3, 1003, StateEstablished, sAll)
	mapped.Orig.Src = netip.MustParseAddr("::ffff:10.42.1.26")
	good := ent(4, 1004, StateEstablished, sAll)

	sum, _ := Summarize(Memory{}, []Entry{noID, noPort, mapped, good}, 0)
	if sum.Skipped != 3 || len(sum.Flows) != 1 || sum.Flows[0].ID != 4 {
		t.Fatalf("skipped=%d flows=%+v", sum.Skipped, sum.Flows)
	}
}

func TestToFlowMasksStatusAndUnknownState(t *testing.T) {
	e := ent(9, 1009, TCPState(42), sAll|StatusDstNAT|Status(1<<9))
	f := toFlow(e)
	if f.State != 0 {
		t.Errorf("unknown state = %d, want 0", f.State)
	}
	if f.Status != wire.FlowSeenReply|wire.FlowAssured|wire.FlowConfirmed|wire.FlowDstNAT {
		t.Errorf("status = %#x, the bit outside the contract was not masked", f.Status)
	}
	e.HasState = false
	if toFlow(e).State != 0 {
		t.Error("a missing state is not 0")
	}
}

// The flows Summarize returns are exactly what the Hub accepts: one batch with
// every kind of mark passes wire validation.
func TestSummaryFlowsPassWireValidation(t *testing.T) {
	_, mem := Summarize(Memory{}, []Entry{ent(1, 1001, StateSynSent, sUnrep), ent(2, 1002, StateSynSent, sUnrep)}, 0)
	sum, _ := Summarize(mem, []Entry{ent(1, 1001, StateSynSent, sUnrep), ent(3, 1003, StateEstablished, sAll)}, 0)
	// 1: second dump unanswered, 2: gone unanswered, 3: new.
	if sum.Unanswered != 2 || sum.New != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	b := wire.FlowBatch{
		SchemaVersion: wire.SchemaVersion, AgentID: "master-1",
		BootID: "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b", Seq: 2,
		BootStartedAt: time.Unix(1000, 0), AgentTime: time.Unix(1010, 0),
		Flows: sum.Flows,
	}
	if err := b.Validate(time.Unix(1010, 0), time.Minute); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestFilterKeepsEntriesTouchingTheCluster(t *testing.T) {
	f := NewFilter([]netip.Prefix{
		netip.MustParsePrefix("10.42.0.0/16"),
		netip.MustParsePrefix("10.43.0.0/16"),
		netip.MustParsePrefix("192.168.64.0/24"),
	})
	mk := func(os, od, rs, rd string) Entry {
		return Entry{ID: 1,
			Orig:  Tuple{Src: addr(os), Dst: addr(od), SrcPort: 1, DstPort: 2},
			Reply: Tuple{Src: addr(rs), Dst: addr(rd), SrcPort: 2, DstPort: 1}}
	}
	cases := map[string]struct {
		e    Entry
		keep bool
	}{
		"pod to service":          {mk("10.42.1.26", "10.43.74.79", "10.42.0.26", "10.42.1.26"), true},
		"external client to node": {mk("192.168.64.1", "192.168.64.11", "10.42.0.51", "10.42.0.1"), true},
		"node to the internet":    {mk("192.168.64.11", "93.184.216.34", "93.184.216.34", "192.168.64.11"), true},
		"unrelated":               {mk("172.16.0.5", "93.184.216.34", "93.184.216.34", "172.16.0.5"), false},
		// Only the reply side touches the cluster (a DNAT target).
		"reply only": {mk("172.16.0.5", "172.16.0.6", "10.42.0.9", "172.16.0.5"), true},
	}
	for name, tc := range cases {
		if got := f.Keep(tc.e); got != tc.keep {
			t.Errorf("%s: Keep = %v, want %v", name, got, tc.keep)
		}
	}
	all := []Entry{cases["pod to service"].e, cases["unrelated"].e}
	if got := f.Apply(all); len(got) != 1 {
		t.Errorf("Apply kept %d, want 1", len(got))
	}
	if got := NewFilter(nil).Apply(all); len(got) != 2 {
		t.Errorf("an empty filter kept %d, want 2", len(got))
	}
}
