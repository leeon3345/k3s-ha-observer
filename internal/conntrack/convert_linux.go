//go:build linux

package conntrack

import (
	ct "github.com/ti-mo/conntrack"
)

// protoTCP is the IP protocol number of TCP. Only TCP entries are kept
// (ADR-011 D1).
const protoTCP = 6

// This file is Linux-only because the library's netfilter layer does not
// build elsewhere. The types it fills are in entry.go and build everywhere.

// fromFlow converts one library flow. ok is false for anything that is not a
// TCP entry with two valid addresses in each tuple.
func fromFlow(f ct.Flow) (e Entry, ok bool) {
	if f.TupleOrig.Proto.Protocol != protoTCP {
		return Entry{}, false
	}
	e = Entry{
		ID: f.ID,
		Orig: Tuple{
			Src:     f.TupleOrig.IP.SourceAddress,
			Dst:     f.TupleOrig.IP.DestinationAddress,
			SrcPort: f.TupleOrig.Proto.SourcePort,
			DstPort: f.TupleOrig.Proto.DestinationPort,
		},
		Reply: Tuple{
			Src:     f.TupleReply.IP.SourceAddress,
			Dst:     f.TupleReply.IP.DestinationAddress,
			SrcPort: f.TupleReply.Proto.SourcePort,
			DstPort: f.TupleReply.Proto.DestinationPort,
		},
		Status:  Status(f.Status),
		Timeout: f.Timeout,
	}
	if f.ProtoInfo.TCP != nil {
		e.State = TCPState(f.ProtoInfo.TCP.State)
		e.HasState = true
	}
	if !e.Orig.Src.IsValid() || !e.Orig.Dst.IsValid() || !e.Reply.Src.IsValid() || !e.Reply.Dst.IsValid() {
		return Entry{}, false
	}
	return e, true
}

func fromFlows(flows []ct.Flow) []Entry {
	out := make([]Entry, 0, len(flows))
	for _, f := range flows {
		if e, ok := fromFlow(f); ok {
			out = append(out, e)
		}
	}
	return out
}
