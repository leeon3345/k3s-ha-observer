package conntrack

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// This file is the diagnostic mode's output (`agent --mode=conntrack --once`,
// TASK-014 Scope 1, S1·S2). It prints counts only. No address or port is ever
// written, so the output can be pasted into a Task or a report without
// carrying the cluster's traffic (AC6).

// Stats summarises one dump without keeping any entry.
type Stats struct {
	Total int
	// ByState counts entries per TCP state. NoState counts entries the kernel
	// sent without TCP protocol info.
	ByState map[TCPState]int
	NoState int

	SeenReply, Assured, Confirmed, SrcNAT, DstNAT int
	// NoReply counts entries without the SEEN_REPLY bit (a handshake that was
	// never answered, ADR-011 D3).
	NoReply int

	// TimeoutNonZero counts entries with a remaining timeout above zero.
	// TimeoutMax is the largest remaining timeout seen.
	TimeoutNonZero int
	TimeoutMax     uint32
	// IDNonZero counts entries with a conntrack ID; IDDistinct the distinct
	// IDs among them.
	IDNonZero  int
	IDDistinct int

	IPv4, IPv6 int
}

// Tally counts entries. It does not look at the order and does not keep
// a reference to the slice.
func Tally(entries []Entry) Stats {
	s := Stats{Total: len(entries), ByState: map[TCPState]int{}}
	ids := map[uint32]struct{}{}
	for _, e := range entries {
		if e.HasState {
			s.ByState[e.State]++
		} else {
			s.NoState++
		}
		if e.Status.Has(StatusSeenReply) {
			s.SeenReply++
		} else {
			s.NoReply++
		}
		if e.Status.Has(StatusAssured) {
			s.Assured++
		}
		if e.Status.Has(StatusConfirmed) {
			s.Confirmed++
		}
		if e.Status.Has(StatusSrcNAT) {
			s.SrcNAT++
		}
		if e.Status.Has(StatusDstNAT) {
			s.DstNAT++
		}
		if e.Timeout > 0 {
			s.TimeoutNonZero++
			if e.Timeout > s.TimeoutMax {
				s.TimeoutMax = e.Timeout
			}
		}
		if e.ID != 0 {
			s.IDNonZero++
			ids[e.ID] = struct{}{}
		}
		if e.Orig.Src.Is4() {
			s.IPv4++
		} else {
			s.IPv6++
		}
	}
	s.IDDistinct = len(ids)
	return s
}

// WriteStats prints the counts as key=value lines, one per line, in a fixed
// order so two runs can be compared with diff.
func WriteStats(w io.Writer, s Stats) error {
	var b strings.Builder
	line := func(k string, v any) { fmt.Fprintf(&b, "%s=%v\n", k, v) }
	line("entries_tcp", s.Total)
	for _, st := range States() {
		line("state_"+strings.ToLower(st.String()), s.ByState[st])
	}
	line("state_unknown", s.unknownStates())
	line("state_missing", s.NoState)
	line("status_seen_reply", s.SeenReply)
	line("status_no_reply", s.NoReply)
	line("status_assured", s.Assured)
	line("status_confirmed", s.Confirmed)
	line("status_src_nat", s.SrcNAT)
	line("status_dst_nat", s.DstNAT)
	line("timeout_nonzero", s.TimeoutNonZero)
	line("timeout_max_seconds", s.TimeoutMax)
	line("id_nonzero", s.IDNonZero)
	line("id_distinct", s.IDDistinct)
	line("family_ipv4", s.IPv4)
	line("family_ipv6", s.IPv6)
	_, err := io.WriteString(w, b.String())
	return err
}

// unknownStates counts entries whose state value is not one this package
// names.
func (s Stats) unknownStates() int {
	n := 0
	for st, c := range s.ByState {
		if st.String() == "UNKNOWN" {
			n += c
		}
	}
	return n
}

// ProcStatus is the part of /proc/<pid>/status that S2 records: the user the
// process runs as and its capability sets (ADR-011 V14).
type ProcStatus struct {
	UID        string
	CapInh     string
	CapPrm     string
	CapEff     string
	CapBnd     string
	CapAmb     string
	NoNewPrivs string
}

// ParseProcStatus reads the lines it knows and ignores the rest. A line that
// is absent leaves its field empty.
func ParseProcStatus(r io.Reader) (ProcStatus, error) {
	var p ProcStatus
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Uid":
			// Real, effective, saved, filesystem: the effective one is the
			// second.
			f := strings.Fields(v)
			if len(f) >= 2 {
				p.UID = f[1]
			}
		case "CapInh":
			p.CapInh = v
		case "CapPrm":
			p.CapPrm = v
		case "CapEff":
			p.CapEff = v
		case "CapBnd":
			p.CapBnd = v
		case "CapAmb":
			p.CapAmb = v
		case "NoNewPrivs":
			p.NoNewPrivs = v
		}
	}
	if err := sc.Err(); err != nil {
		return ProcStatus{}, fmt.Errorf("conntrack: read process status: %w", err)
	}
	return p, nil
}

// ReadProcStatus reads and parses a status file, normally /proc/self/status.
func ReadProcStatus(path string) (ProcStatus, error) {
	f, err := os.Open(path)
	if err != nil {
		return ProcStatus{}, fmt.Errorf("conntrack: %w", err)
	}
	defer f.Close()
	return ParseProcStatus(f)
}

// WriteProcStatus prints the status fields as key=value lines.
func WriteProcStatus(w io.Writer, p ProcStatus) error {
	_, err := fmt.Fprintf(w, "uid=%s\ncap_eff=%s\ncap_prm=%s\ncap_bnd=%s\ncap_inh=%s\ncap_amb=%s\nno_new_privs=%s\n",
		p.UID, p.CapEff, p.CapPrm, p.CapBnd, p.CapInh, p.CapAmb, p.NoNewPrivs)
	return err
}

// EstablishedTimeoutPath is the sysctl that holds the largest remaining
// timeout of an ESTABLISHED entry (ADR-011 D2 "활성 판정").
const EstablishedTimeoutPath = "/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established"

// ReadEstablishedTimeout reads that sysctl in seconds. The diagnostic mode
// also calls it, because S2 records whether it is readable on a read-only
// root filesystem.
func ReadEstablishedTimeout(path string) (uint32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("conntrack: %w", err)
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("conntrack: %s does not hold a number of seconds", path)
	}
	return uint32(n), nil
}
