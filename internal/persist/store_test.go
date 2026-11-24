package persist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// TestDSNRefusesWhatDoesNotVerify is the ADR-007 Security rule: only
// sslmode=verify-full is accepted, however it is spelled or injected.
func TestDSNRefusesWhatDoesNotVerify(t *testing.T) {
	const base = "postgres://u:pw-not-shown@db.example.com:5432/postgres"
	for _, tc := range []struct {
		name string
		dsn  string
		env  string
		want error
	}{
		{"verify-full", base + "?sslmode=verify-full", "", nil},
		{"verify-full as key=value", "host=db.example.com user=u password=pw-not-shown dbname=postgres sslmode=verify-full", "", nil},
		{"require", base + "?sslmode=require", "", ErrInsecureDSN},
		{"verify-ca", base + "?sslmode=verify-ca", "", ErrInsecureDSN},
		{"prefer", base + "?sslmode=prefer", "", ErrInsecureDSN},
		{"allow", base + "?sslmode=allow", "", ErrInsecureDSN},
		{"disable", base + "?sslmode=disable", "", ErrInsecureDSN},
		{"no sslmode", base, "", ErrInsecureDSN},
		{"environment cannot lower it", base + "?sslmode=verify-full", "disable", nil},
		{"environment cannot supply a weak one", base, "require", ErrInsecureDSN},
		{"environment can supply verify-full", base, "verify-full", nil},
		{"unparsable", "postgres://u:pw-not-shown@db.example.com:notaport/x", "", ErrInvalidDSN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("PGSSLMODE", tc.env)
			} else {
				t.Setenv("PGSSLMODE", "")
			}
			_, _, err := parseDSN(tc.dsn, false)
			if !errors.Is(err, tc.want) && !(tc.want == nil && err == nil) {
				t.Fatalf("parseDSN error = %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "pw-not-shown") {
				t.Errorf("the error text holds the password: %v", err)
			}
		})
	}
}

// TestInvalidDSNStopsOpen: a configuration that cannot work is an error, not a
// database to wait for.
func TestInvalidDSNStopsOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte("postgres://u:pw@db.example.com/x?sslmode=require"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), Options{DSNFile: p, HubInstanceID: "aaaaaaaa"})
	if !errors.Is(err, ErrInsecureDSN) || s != nil {
		t.Fatalf("Open = (%v, %v), want (nil, ErrInsecureDSN)", s, err)
	}
}

// TestDisabledWithoutDSNFile: no database configured is a working Store that
// keeps nothing, not an error (TASK-015 Scope 3).
func TestDisabledWithoutDSNFile(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "absent")} {
		s, err := Open(context.Background(), Options{DSNFile: path, HubInstanceID: "aaaaaaaa"})
		if err != nil || s == nil {
			t.Fatalf("Open(%q) = (%v, %v)", path, s, err)
		}
		if st := s.Status(); st.State != StateDisabled {
			t.Errorf("state %q, want disabled", st.State)
		}
		s.Enqueue([]engine.Event{{Type: engine.EventObserver}})
		if st := s.Status(); st.QueuedEvents != 0 || st.PendingIncidents != 0 {
			t.Errorf("a disabled Store queued %d events", st.QueuedEvents)
		}
		state, closed, err := s.Restore(context.Background())
		if err != nil || len(closed) != 0 || len(state.Incidents()) != 0 {
			t.Errorf("Restore = (%d open, %d closed, %v), want an empty state", len(state.Incidents()), len(closed), err)
		}
		ex, err := s.Export(context.Background(), t0, t0.Add(time.Hour))
		if err != nil || len(ex.Incidents) != 0 || len(ex.Events) != 0 {
			t.Errorf("Export = (%+v, %v), want nothing", ex, err)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	}
	var nilStore *Store
	nilStore.Enqueue(nil)
	if nilStore.Status().State != StateDisabled || !nilStore.Disabled() {
		t.Error("a nil Store is not disabled")
	}
}

// TestNoSecretAnywhere is TASK-015 AC5: the connection string and the password
// reach no log line, no error, no Status. The database is unreachable on
// purpose, so the driver writes its connection errors, which is where a
// password would leak from.
func TestNoSecretAnywhere(t *testing.T) {
	const (
		password = "S3cr3t-Passw0rd!x"
		user     = "alice-the-user"
		host     = "127.0.0.1"
	)
	dsn := fmt.Sprintf("postgres://%s:%s@%s:1/postgres?sslmode=verify-full", user, "S3cr3t-Passw0rd%21x", host)
	p := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte(dsn), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	s, err := Open(context.Background(), Options{
		DSNFile: p, HubInstanceID: "aaaaaaaa11112222",
		BackoffMin: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond, ConnectTimeout: time.Second,
		Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeWithin(s, 300*time.Millisecond) })

	if st := s.Status(); st.State != StateDegraded {
		t.Fatalf("state %q, want degraded (nothing listens on port 1)", st.State)
	}
	s.Enqueue([]engine.Event{{At: t0, Type: engine.EventObserver, Kind: engine.KindObserver, Reason: "x"}})
	waitFor(t, "a few failed attempts", func() bool { return s.Status().ConsecutiveFailures >= 3 })

	_, _, restoreErr := s.Restore(context.Background())
	_, exportErr := s.Export(context.Background(), t0, t0.Add(time.Hour))
	if restoreErr == nil || exportErr == nil {
		t.Fatalf("Restore and Export should fail without a database: %v, %v", restoreErr, exportErr)
	}

	st := s.Status()
	statusJSON, _ := json.Marshal(st)
	all := strings.Join([]string{
		logs.String(), string(statusJSON), restoreErr.Error(), exportErr.Error(), st.LastError,
	}, "\n")
	for _, secret := range []string{password, "S3cr3t", user, dsn} {
		if strings.Contains(all, secret) {
			t.Errorf("%q appears in the logs, errors or Status:\n%s", secret, all)
		}
	}
	if st.Host != host || !strings.Contains(logs.String(), host) {
		t.Errorf("the host should be kept (Status.Host=%q); logs:\n%s", st.Host, logs.String())
	}
	if logs.String() == "" {
		t.Error("nothing was logged; the check proves nothing")
	}
}

// TestQueueOverflowDropsOldest: with the database away the queue is bounded,
// the oldest events go first, and the loss is noted (ADR-007 D2).
func TestQueueOverflowDropsOldest(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte("postgres://u:pw@127.0.0.1:1/postgres?sslmode=verify-full"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), Options{
		DSNFile: p, HubInstanceID: "aaaaaaaa", QueueLimit: 5,
		BackoffMin: time.Hour, BackoffMax: time.Hour, ConnectTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeWithin(s, 300*time.Millisecond) })

	start := time.Now()
	for i := range 20 {
		s.Enqueue([]engine.Event{{At: t0.Add(time.Duration(i) * time.Second), Type: engine.EventObserver, Reason: fmt.Sprint("e", i)}})
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("20 Enqueue calls took %s with the database away; they must not wait", d)
	}
	st := s.Status()
	if st.QueuedEvents > 6 { // the limit plus the one overflow notice
		t.Errorf("%d events queued, want at most 6", st.QueuedEvents)
	}
	if st.Dropped < 14 {
		t.Errorf("dropped %d, want at least 14", st.Dropped)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var reasons []string
	for _, it := range s.queue {
		for _, r := range it.recs {
			reasons = append(reasons, r.ev.Reason)
		}
	}
	if len(reasons) == 0 || reasons[len(reasons)-1] != ReasonQueueOverflow {
		t.Errorf("queued reasons %v: want the newest events and a final %s notice", reasons, ReasonQueueOverflow)
	}
	if reasons[0] == "e0" {
		t.Errorf("the oldest event e0 is still queued: %v", reasons)
	}
}

// TestClassify reads PostgreSQL error codes the way the writer needs.
func TestClassify(t *testing.T) {
	pg := func(code string) error { return &pgconn.PgError{Code: code} }
	for _, tc := range []struct {
		err  error
		want failKind
	}{
		{pg("40P01"), kindLock}, // deadlock
		{pg("55P03"), kindLock}, // lock_timeout
		{pg("40001"), kindLock},
		{pg("57014"), kindLock},
		{pg("23505"), kindPermanent}, // unique violation
		{pg("22P02"), kindPermanent},
		{pg("42P01"), kindPermanent},
		{pg("08006"), kindConn},
		{pg("57P01"), kindConn}, // admin shutdown
		{pg("53300"), kindConn}, // too many connections
		{errors.New("EOF"), kindConn},
		{fmt.Errorf("wrapped: %w", pg("40P01")), kindLock},
	} {
		if got := classify(tc.err); got != tc.want {
			t.Errorf("classify(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

// TestFitEvidence is the K3 bound: at most 2 KiB, cut and marked when over.
func TestFitEvidence(t *testing.T) {
	ev := engine.Evidence{Rule: "ADR-006 D2 DOWN", Threshold: "2 points", Actual: "2 of 3", Note: strings.Repeat("n", 600)}
	for i := range 40 {
		ev.Points = append(ev.Points, engine.PointResult{Agent: fmt.Sprint("node-", i), Outcome: "refused", Streak: 3})
		ev.K8s = append(ev.K8s, strings.Repeat("k", 80))
	}
	if len(mustJSON(ev)) <= maxEvidenceBytes {
		t.Fatal("the fixture is not over the limit")
	}
	got, truncated := fitEvidence(ev, maxEvidenceBytes)
	if len(got) > maxEvidenceBytes {
		t.Errorf("fitted evidence is %d bytes, over %d", len(got), maxEvidenceBytes)
	}
	if !truncated {
		t.Error("cut evidence is not marked truncated")
	}
	var back engine.Evidence
	if err := json.Unmarshal([]byte(got), &back); err != nil || back.Rule != ev.Rule || !back.Truncated {
		t.Errorf("fitted evidence %q does not read back (%v)", got, err)
	}

	small := engine.Evidence{Rule: "r", Actual: "a"}
	if j, tr := fitEvidence(small, maxEvidenceBytes); tr || j != mustJSON(small) {
		t.Errorf("small evidence was changed: %s, truncated=%v", j, tr)
	}
	if got := clipString("한글한글", 4); got != "한" {
		t.Errorf("clipString split a UTF-8 sequence: %q", got)
	}
}

// TestParseFailureQuotesNothing: a connection string that does not parse (the
// real case: "$ " copied in front of it from a shell prompt) gives an error
// that says what to check and repeats none of the string, not the user name,
// not the host, not the password. The driver's own text does quote it.
func TestParseFailureQuotesNothing(t *testing.T) {
	const (
		user = "postgres.projectrefabc123"
		pw   = "pw-must-not-appear"
		host = "aws-1-example.pooler.example.com"
	)
	for _, tc := range []struct {
		name, dsn, hint string
	}{
		{"leading shell prompt", "$ postgres://" + user + ":" + pw + "@" + host + ":5432/postgres?sslmode=verify-full", "before ://"},
		{"leading quote", "'postgres://" + user + ":" + pw + "@" + host + "/postgres?sslmode=verify-full'", "before ://"},
		{"bad port", "postgres://" + user + ":" + pw + "@" + host + ":notaport/postgres?sslmode=verify-full", "percent-encode"},
		{"not a connection string", "just some words with " + pw, "neither"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parseDSN(tc.dsn, false)
			if !errors.Is(err, ErrInvalidDSN) {
				t.Fatalf("parseDSN = %v, want ErrInvalidDSN", err)
			}
			for _, secret := range []string{user, pw, host, tc.dsn} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error quotes %q: %v", secret, err)
				}
			}
			if !strings.Contains(err.Error(), tc.hint) {
				t.Errorf("the error %q has no hint %q", err.Error(), tc.hint)
			}
		})
	}
}
