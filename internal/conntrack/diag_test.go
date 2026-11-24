package conntrack

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestStateNames(t *testing.T) {
	for st, want := range map[TCPState]string{
		StateSynSent: "SYN_SENT", StateEstablished: "ESTABLISHED", StateTimeWait: "TIME_WAIT",
		StateClose: "CLOSE", StateSynSent2: "SYN_SENT2", TCPState(42): "UNKNOWN",
	} {
		if got := st.String(); got != want {
			t.Errorf("state %d = %q, want %q", st, got, want)
		}
	}
	if len(States()) != 10 {
		t.Errorf("States() has %d entries, want 10", len(States()))
	}
}

func sampleEntries(t *testing.T) []Entry {
	t.Helper()
	mk := func(id uint32, state TCPState, status Status, timeout uint32) Entry {
		return Entry{
			ID:       id,
			Orig:     Tuple{Src: addr("10.42.1.26"), Dst: addr("10.43.74.79"), SrcPort: 55644, DstPort: 7000},
			Reply:    Tuple{Src: addr("10.42.0.26"), Dst: addr("10.42.1.26"), SrcPort: 7000, DstPort: 55644},
			State:    state,
			HasState: true,
			Status:   status,
			Timeout:  timeout,
		}
	}
	const all = StatusSeenReply | StatusAssured | StatusConfirmed
	return []Entry{
		mk(10, StateEstablished, all|StatusDstNAT, 86396),
		mk(11, StateTimeWait, all|StatusSrcNAT, 114),
		mk(12, StateSynSent, StatusConfirmed, 118),
		mk(12, StateClose, StatusSeenReply|StatusConfirmed, 9),
		mk(0, StateEstablished, StatusSeenReply, 0),
	}
}

func TestTally(t *testing.T) {
	s := Tally(sampleEntries(t))
	if s.Total != 5 || s.ByState[StateEstablished] != 2 || s.ByState[StateTimeWait] != 1 || s.ByState[StateSynSent] != 1 || s.ByState[StateClose] != 1 {
		t.Errorf("state counts wrong: %+v", s)
	}
	if s.SeenReply != 4 || s.NoReply != 1 || s.Assured != 2 || s.Confirmed != 4 || s.SrcNAT != 1 || s.DstNAT != 1 {
		t.Errorf("status counts wrong: %+v", s)
	}
	if s.TimeoutNonZero != 4 || s.TimeoutMax != 86396 {
		t.Errorf("timeout counts wrong: nonzero=%d max=%d", s.TimeoutNonZero, s.TimeoutMax)
	}
	// ID 12 appears twice and ID 0 means none.
	if s.IDNonZero != 4 || s.IDDistinct != 3 {
		t.Errorf("id counts wrong: nonzero=%d distinct=%d", s.IDNonZero, s.IDDistinct)
	}
	if s.IPv4 != 5 || s.IPv6 != 0 {
		t.Errorf("family counts wrong: %d %d", s.IPv4, s.IPv6)
	}
}

// ipOrPort matches a dotted quad, an IPv6-looking colon group, or any number
// that could be a port. The only digits the output may carry are counts and
// seconds, so the test compares against the values it expects instead of
// banning all digits.
var dottedQuad = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)

// TestOnceOutputHasNoAddressOrPort is AC6's second half: the diagnostic output
// carries counts only. The entries hold addresses and ports that are easy to
// grep for.
func TestOnceOutputHasNoAddressOrPort(t *testing.T) {
	dir := t.TempDir()
	status := writeFile(t, dir, "status", "Name:\tagent\nUid:\t0\t0\t0\t0\nCapInh:\t0000000000000000\nCapPrm:\t0000000000001000\nCapEff:\t0000000000001000\nCapBnd:\t0000000000001000\nCapAmb:\t0000000000000000\nNoNewPrivs:\t1\n")
	timeout := writeFile(t, dir, "timeout", "86400\n")

	var out bytes.Buffer
	err := RunOnce(context.Background(), &out, DiagOptions{
		Dump:        func(context.Context) ([]Entry, error) { return sampleEntries(t), nil },
		StatusPath:  status,
		TimeoutPath: timeout,
	})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	text := out.String()

	for _, secret := range []string{"10.42.1.26", "10.43.74.79", "10.42.0.26", "55644", "7000", "10.42", "10.43"} {
		if strings.Contains(text, secret) {
			t.Errorf("output contains %q:\n%s", secret, text)
		}
	}
	if m := dottedQuad.FindString(text); m != "" {
		t.Errorf("output contains an address-looking value %q", m)
	}
	for _, want := range []string{
		"entries_tcp=5", "state_established=2", "state_time_wait=1", "status_seen_reply=4",
		"timeout_max_seconds=86396", "id_distinct=3",
		"uid=0", "cap_eff=0000000000001000", "no_new_privs=1",
		"sysctl_established_timeout_seconds=86400", "dump_ok=true",
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestOnceReportsADumpFailureAndReturnsIt(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("operation not permitted")
	var out bytes.Buffer
	err := RunOnce(context.Background(), &out, DiagOptions{
		Dump:        func(context.Context) ([]Entry, error) { return nil, boom },
		StatusPath:  filepath.Join(dir, "missing-status"),
		TimeoutPath: filepath.Join(dir, "missing-timeout"),
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the dump error", err)
	}
	text := out.String()
	for _, want := range []string{"dump_ok=false", "dump_error=operation not permitted", "process_status_error=", "sysctl_established_timeout_error="} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "entries_tcp") {
		t.Error("counts were printed for a failed dump")
	}
}

func TestOnceMeasuresTheDump(t *testing.T) {
	dir := t.TempDir()
	base := time.Unix(1000, 0)
	calls := 0
	now := func() time.Time {
		calls++
		return base.Add(time.Duration(calls-1) * 250 * time.Millisecond)
	}
	var out bytes.Buffer
	err := RunOnce(context.Background(), &out, DiagOptions{
		Dump:        func(context.Context) ([]Entry, error) { return nil, nil },
		StatusPath:  filepath.Join(dir, "none"),
		TimeoutPath: filepath.Join(dir, "none"),
		Now:         now,
	})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if !strings.Contains(out.String(), "dump_ms=250\n") {
		t.Errorf("duration not measured through Now:\n%s", out.String())
	}
}

func TestParseProcStatusTakesTheEffectiveUID(t *testing.T) {
	p, err := ParseProcStatus(strings.NewReader("Name:\tx\nUid:\t1000\t65532\t65532\t65532\nCapEff:\t0000000000001000\nOther:\tz\nnocolon\n"))
	if err != nil {
		t.Fatalf("ParseProcStatus: %v", err)
	}
	if p.UID != "65532" || p.CapEff != "0000000000001000" || p.CapPrm != "" {
		t.Errorf("parsed = %+v", p)
	}
}

func TestReadEstablishedTimeout(t *testing.T) {
	dir := t.TempDir()
	if n, err := ReadEstablishedTimeout(writeFile(t, dir, "ok", "86400\n")); err != nil || n != 86400 {
		t.Errorf("= %d, %v; want 86400", n, err)
	}
	if _, err := ReadEstablishedTimeout(writeFile(t, dir, "bad", "soon\n")); err == nil {
		t.Error("a non-number was accepted")
	}
	if _, err := ReadEstablishedTimeout(filepath.Join(dir, "absent")); err == nil {
		t.Error("a missing file was accepted")
	}
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}
