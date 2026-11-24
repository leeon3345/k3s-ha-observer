package conntrack

import (
	"net/netip"
	"sort"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// This file turns dumps into flow summaries (TASK-014 Scope 1, ADR-011 D1·D3).
// It is pure: a dump goes in with the memory the previous dump left, and the
// flows to send and the memory for the next dump come out. Nothing reads the
// kernel or the clock here, so every rule is tested with plain values.

// Filter keeps the entries that touch the cluster: an entry stays when any of
// its four addresses is inside one of the networks (ADR-011 D1: Pod CIDR,
// Service CIDR, node addresses). With no networks everything is kept.
type Filter struct {
	nets []netip.Prefix
}

// NewFilter returns a Filter over the given networks.
func NewFilter(nets []netip.Prefix) Filter { return Filter{nets: nets} }

func (f Filter) has(a netip.Addr) bool {
	for _, n := range f.nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// Keep reports whether the entry touches one of the networks.
func (f Filter) Keep(e Entry) bool {
	if len(f.nets) == 0 {
		return true
	}
	return f.has(e.Orig.Src) || f.has(e.Orig.Dst) || f.has(e.Reply.Src) || f.has(e.Reply.Dst)
}

// Apply returns the kept entries in their original order.
func (f Filter) Apply(entries []Entry) []Entry {
	if len(f.nets) == 0 {
		return entries
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if f.Keep(e) {
			out = append(out, e)
		}
	}
	return out
}

// Key identifies one connection on one node during one collector boot:
// the conntrack ID together with both tuples. The ID alone is not enough, it
// is reused after an entry is gone (ADR-011 D2 "노드 안 연결 식별"). The node
// and the boot are implicit in whose Memory it lives in.
type Key struct {
	ID    uint32
	Orig  Tuple
	Reply Tuple
}

func keyOf(e Entry) Key { return Key{ID: e.ID, Orig: e.Orig, Reply: e.Reply} }

// unansweredAt is how many consecutive dumps a connection must be seen with no
// reply before it is counted as an attempt that got no answer: "연속 두 덤프"
// (ADR-011 D3). A healthy handshake takes milliseconds, so a connection that
// is still unanswered a full interval later is not a slow one.
const unansweredAt = 2

type seenEntry struct {
	// unanswered is how many consecutive dumps, ending with the last one,
	// showed this connection without SEEN_REPLY.
	unanswered int
	// flow is how the connection looked in the last dump, kept to report it
	// if it vanishes unanswered.
	flow wire.Flow
}

// Memory is what the previous dump left behind. The zero value is "no dump
// yet": the first Summarize with it is the baseline.
type Memory struct {
	started bool
	seen    map[Key]seenEntry
}

// Started reports whether a dump has been summarised with this memory, which
// is false until the first dump after the collector started.
func (m Memory) Started() bool { return m.started }

// Len is the number of connections remembered.
func (m Memory) Len() int { return len(m.seen) }

// Summary is the outcome of one dump.
type Summary struct {
	// Flows are the entries to send, the whole filtered table, at most the
	// limit given to Summarize.
	Flows []wire.Flow
	// Dropped counts entries left out to stay under the limit.
	Dropped int
	// Skipped counts entries the contract cannot carry (no conntrack ID, a
	// zero port, an unusable address). One such entry would get the whole
	// batch rejected, so it is left out and counted instead.
	Skipped int
	// Baseline is true for the first dump of a collector boot: nothing in it
	// counts as a new connection (ADR-011 D3).
	Baseline bool
	// New and Unanswered count the marks set on Flows, for the log. They are
	// counted before the limit is applied, so a dropped flow is still counted
	// here but the marks of flows that are kept are never dropped.
	New        int
	Unanswered int
}

// Summarize compares the current dump with the memory of the previous one and
// returns the flow summary and the memory for the next dump. limit bounds the
// number of flows returned, 0 meaning no bound.
//
// Rules (ADR-011 D3):
//   - New: a connection whose Key was not in the previous dump of this boot.
//     A TIME_WAIT entry that stays in the table for 120 seconds is the same
//     Key in every dump, so it is counted once. The first dump is a baseline
//     and sets no New.
//   - Unanswered: the same Key seen without SEEN_REPLY in two consecutive
//     dumps, reported once on the second; or gone from the table after one
//     such dump, reported once as a Gone flow. A connection that did get a
//     reply never counts, and CLOSE is not an error signal.
func Summarize(prev Memory, cur []Entry, limit int) (Summary, Memory) {
	baseline := !prev.started
	next := Memory{started: true, seen: make(map[Key]seenEntry, len(cur))}
	sum := Summary{Baseline: baseline}

	flows := make([]wire.Flow, 0, len(cur))
	for _, e := range cur {
		if !sendable(e) {
			sum.Skipped++
			continue
		}
		k := keyOf(e)
		if _, dup := next.seen[k]; dup {
			continue
		}
		old, known := prev.seen[k]

		f := toFlow(e)
		f.New = !baseline && !known
		unanswered := 0
		if !e.Status.Has(StatusSeenReply) {
			unanswered = old.unanswered + 1
		}
		f.Unanswered = unanswered == unansweredAt
		if f.New {
			sum.New++
		}
		if f.Unanswered {
			sum.Unanswered++
		}
		// The remembered flow carries no marks: it is only the shape of the
		// connection, copied into a Gone report if it vanishes.
		shape := f
		shape.New, shape.Unanswered = false, false
		next.seen[k] = seenEntry{unanswered: unanswered, flow: shape}
		flows = append(flows, f)
	}

	// Connections that vanished while still unanswered, once. The map has no
	// order, so the reports are sorted for a stable result.
	var gone []wire.Flow
	for k, s := range prev.seen {
		if _, still := next.seen[k]; still {
			continue
		}
		if s.unanswered >= 1 && s.unanswered < unansweredAt {
			g := s.flow
			g.Unanswered, g.Gone, g.New = true, true, false
			g.TimeoutS = 0
			gone = append(gone, g)
			sum.Unanswered++
		}
	}
	sort.Slice(gone, func(i, j int) bool { return gone[i].ID < gone[j].ID })
	flows = append(flows, gone...)

	if limit > 0 && len(flows) > limit {
		prioritize(flows)
		sum.Dropped = len(flows) - limit
		flows = flows[:limit]
	}
	sum.Flows = flows
	return sum, next
}

// sendable reports whether wire.Flow can carry the entry: the rules of
// wire.Flow validation, checked here so a bad entry does not cost the batch.
func sendable(e Entry) bool {
	ok := func(a netip.Addr) bool { return a.IsValid() && a.Zone() == "" && !a.Is4In6() }
	return e.ID != 0 &&
		ok(e.Orig.Src) && ok(e.Orig.Dst) && ok(e.Reply.Src) && ok(e.Reply.Dst) &&
		e.Orig.SrcPort != 0 && e.Orig.DstPort != 0 && e.Reply.SrcPort != 0 && e.Reply.DstPort != 0
}

// prioritize orders flows so the ones that must not be lost come first: marks
// (new, unanswered, gone), then connections that are alive, then the ones that
// are only waiting to expire (TIME_WAIT, CLOSE). It is stable, so the dump's
// own order is kept inside each class.
func prioritize(flows []wire.Flow) {
	rank := func(f wire.Flow) int {
		switch {
		case f.New || f.Unanswered || f.Gone:
			return 0
		case TCPState(f.State) == StateTimeWait || TCPState(f.State) == StateClose:
			return 2
		default:
			return 1
		}
	}
	sort.SliceStable(flows, func(i, j int) bool { return rank(flows[i]) < rank(flows[j]) })
}

// toFlow converts an entry to its wire form without any mark. The status is
// masked to the bits the contract carries, and a state the contract does not
// know goes out as 0 (none) rather than being rejected by the Hub.
func toFlow(e Entry) wire.Flow {
	state := uint8(0)
	if e.HasState && e.State <= wire.FlowStateMax {
		state = uint8(e.State)
	}
	return wire.Flow{
		ID:         e.ID,
		OrigSrc:    e.Orig.Src,
		OrigSport:  e.Orig.SrcPort,
		OrigDst:    e.Orig.Dst,
		OrigDport:  e.Orig.DstPort,
		ReplySrc:   e.Reply.Src,
		ReplySport: e.Reply.SrcPort,
		ReplyDst:   e.Reply.Dst,
		ReplyDport: e.Reply.DstPort,
		State:      state,
		Status:     uint32(e.Status) & wire.FlowStatusMask,
		TimeoutS:   e.Timeout,
	}
}
