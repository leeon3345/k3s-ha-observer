//go:build linux

package conntrack

import (
	"testing"

	ct "github.com/ti-mo/conntrack"
)

// libFlow builds a library flow the way the kernel reports one: orig towards a
// ClusterIP, reply from the DNAT'ed backend.
func libFlow(id uint32, state uint8, status ct.Status, timeout uint32) ct.Flow {
	var f ct.Flow
	f.ID = id
	f.Timeout = timeout
	f.Status = status
	f.TupleOrig.IP.SourceAddress = addr("10.42.1.26")
	f.TupleOrig.IP.DestinationAddress = addr("10.43.74.79")
	f.TupleOrig.Proto = ct.ProtoTuple{Protocol: protoTCP, SourcePort: 55644, DestinationPort: 7000}
	f.TupleReply.IP.SourceAddress = addr("10.42.0.26")
	f.TupleReply.IP.DestinationAddress = addr("10.42.1.26")
	f.TupleReply.Proto = ct.ProtoTuple{Protocol: protoTCP, SourcePort: 7000, DestinationPort: 55644}
	f.ProtoInfo.TCP = &ct.ProtoInfoTCP{State: state}
	return f
}

func TestFromFlowKeepsWhatTheCollectorNeeds(t *testing.T) {
	f := libFlow(77, uint8(StateEstablished), ct.StatusSeenReply|ct.StatusAssured|ct.StatusConfirmed|ct.StatusDstNAT, 86396)
	e, ok := fromFlow(f)
	if !ok {
		t.Fatal("a TCP flow was dropped")
	}
	want := Entry{
		ID:       77,
		Orig:     Tuple{Src: addr("10.42.1.26"), Dst: addr("10.43.74.79"), SrcPort: 55644, DstPort: 7000},
		Reply:    Tuple{Src: addr("10.42.0.26"), Dst: addr("10.42.1.26"), SrcPort: 7000, DstPort: 55644},
		State:    StateEstablished,
		HasState: true,
		Status:   StatusSeenReply | StatusAssured | StatusConfirmed | StatusDstNAT,
		Timeout:  86396,
	}
	if e != want {
		t.Errorf("entry = %+v\nwant  %+v", e, want)
	}
	if !e.Status.Has(StatusDstNAT) || e.Status.Has(StatusSrcNAT) {
		t.Errorf("NAT bits wrong: %b", e.Status)
	}
}

func TestFromFlowsKeepsOnlyCompleteTCP(t *testing.T) {
	udp := libFlow(1, 0, 0, 30)
	udp.TupleOrig.Proto.Protocol = 17
	noReplyAddr := libFlow(2, 1, 0, 30)
	noReplyAddr.TupleReply.IP = ct.IPTuple{}
	noState := libFlow(3, 0, 0, 30)
	noState.ProtoInfo.TCP = nil

	got := fromFlows([]ct.Flow{udp, noReplyAddr, noState, libFlow(4, 3, ct.StatusSeenReply, 5)})
	if len(got) != 2 || got[0].ID != 3 || got[1].ID != 4 {
		t.Fatalf("kept %d entries, want IDs [3 4]: %+v", len(got), got)
	}
	if got[0].HasState {
		t.Error("an entry without TCP info claims to have a state")
	}
}
