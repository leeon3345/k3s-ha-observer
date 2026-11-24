// Package conntrack reads the kernel's connection tracking table. It is the
// only place in the module that touches the conntrack library, and it exposes
// reads only: Dump and, if it is ever needed, DumpFilter. Flush, Delete,
// Update, Create and the other mutating calls of the library are not used
// anywhere in the repository, and readonly_test.go fixes that (TASK-014
// Scope 1, ADR-011 D4).
//
// The wrapper and its test only guard against a mistake in our own code. A
// compromised process that holds NET_ADMIN can call netlink directly
// (ADR-011 D5 residual risk).
package conntrack

import (
	"net/netip"
)

// TCPState is the kernel's conntrack TCP state (enum tcp_conntrack).
type TCPState uint8

// The values are the kernel's and are part of the netlink ABI.
const (
	StateNone        TCPState = 0
	StateSynSent     TCPState = 1
	StateSynRecv     TCPState = 2
	StateEstablished TCPState = 3
	StateFinWait     TCPState = 4
	StateCloseWait   TCPState = 5
	StateLastAck     TCPState = 6
	StateTimeWait    TCPState = 7
	StateClose       TCPState = 8
	StateSynSent2    TCPState = 9
)

var stateNames = [...]string{
	StateNone:        "NONE",
	StateSynSent:     "SYN_SENT",
	StateSynRecv:     "SYN_RECV",
	StateEstablished: "ESTABLISHED",
	StateFinWait:     "FIN_WAIT",
	StateCloseWait:   "CLOSE_WAIT",
	StateLastAck:     "LAST_ACK",
	StateTimeWait:    "TIME_WAIT",
	StateClose:       "CLOSE",
	StateSynSent2:    "SYN_SENT2",
}

// String returns the kernel's name for the state, or UNKNOWN for a value this
// package does not know.
func (s TCPState) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "UNKNOWN"
}

// States lists every state this package names, in kernel order. Output that
// counts per state walks it so the order is stable.
func States() []TCPState {
	out := make([]TCPState, len(stateNames))
	for i := range out {
		out[i] = TCPState(i)
	}
	return out
}

// Status holds the conntrack status bits (IPS_*) this project reads.
type Status uint32

// The values are the kernel's.
const (
	StatusSeenReply Status = 1 << 1
	StatusAssured   Status = 1 << 2
	StatusConfirmed Status = 1 << 3
	StatusSrcNAT    Status = 1 << 4
	StatusDstNAT    Status = 1 << 5
)

// Has reports whether every bit of f is set.
func (s Status) Has(f Status) bool { return s&f == f }

// Tuple is one direction of a connection.
type Tuple struct {
	Src     netip.Addr
	Dst     netip.Addr
	SrcPort uint16
	DstPort uint16
}

// Entry is one TCP entry of the conntrack table, reduced to what the
// collector needs (ADR-011 D1): both tuples, the TCP state, the status bits,
// the remaining timeout and the conntrack ID.
type Entry struct {
	// ID is the kernel's conntrack ID. It is meaningful only on this node and
	// can be reused after the entry is gone (ADR-011 D2).
	ID uint32
	// Orig is the tuple of the side that opened the connection; Reply is the
	// tuple the answers carry, after any NAT.
	Orig  Tuple
	Reply Tuple
	State TCPState
	// HasState is false when the kernel sent no TCP protocol info for the
	// entry. The diagnostic mode counts it to tell "state is not read" from
	// "state is NONE".
	HasState bool
	Status   Status
	// Timeout is the remaining lifetime in seconds.
	Timeout uint32
}
