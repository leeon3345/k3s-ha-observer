package persist

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// testDSNEnv names the variable that points the database tests at a
// PostgreSQL. CI starts one (services: postgres); on a laptop the tests are
// skipped, and say so, when it is unset (TASK-015 Q2).
const testDSNEnv = "OBSERVER_TEST_DSN"

var schemaCounter atomic.Int64

// testDB is one schema in the test PostgreSQL, dropped at the end of the test,
// so tests do not see each other's rows and can run in parallel packages.
type testDB struct {
	t      *testing.T
	admin  *pgx.Conn
	schema string
	dsn    string // with search_path set
}

func newTestDB(t *testing.T) *testDB {
	t.Helper()
	base := os.Getenv(testDSNEnv)
	if base == "" {
		t.Skipf("%s is not set: skipping the PostgreSQL test (CI sets it; see TASK-015 Q2)", testDSNEnv)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to %s: %v", testDSNEnv, err)
	}
	schema := fmt.Sprintf("t015_%d_%d", os.Getpid(), schemaCounter.Add(1))
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("%s must be a postgres:// URL: %v", testDSNEnv, err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db := &testDB{t: t, admin: admin, schema: schema, dsn: u.String()}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	return db
}

// dsnFile writes the connection string to a file, as the Secret mount does.
func (db *testDB) dsnFile(dsn string) string {
	db.t.Helper()
	p := filepath.Join(db.t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte(dsn+"\n"), 0o600); err != nil {
		db.t.Fatal(err)
	}
	return p
}

// open opens a Store on this schema with test timings.
func (db *testDB) open(id string, mod ...func(*Options)) *Store {
	return db.openDSN(db.dsn, id, mod...)
}

func (db *testDB) openDSN(dsn, id string, mod ...func(*Options)) *Store {
	db.t.Helper()
	opts := Options{
		DSNFile:        db.dsnFile(dsn),
		HubInstanceID:  id,
		AllowPlaintext: true,
		BackoffMin:     20 * time.Millisecond,
		BackoffMax:     100 * time.Millisecond,
		PruneEvery:     time.Hour,
		PingEvery:      50 * time.Millisecond,
		ConnectTimeout: 2 * time.Second,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, m := range mod {
		m(&opts)
	}
	s, err := Open(context.Background(), opts)
	if err != nil {
		db.t.Fatalf("Open: %v", err)
	}
	db.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})
	return s
}

func (db *testDB) count(query string, args ...any) int {
	db.t.Helper()
	var n int
	if err := db.admin.QueryRow(context.Background(), "SELECT count(*) FROM "+db.schema+"."+query, args...).Scan(&n); err != nil {
		db.t.Fatalf("count %s: %v", query, err)
	}
	return n
}

// conn is a plain connection on this schema, for tests that call write
// directly.
func (db *testDB) conn() *pgx.Conn {
	db.t.Helper()
	cfg, err := pgx.ParseConfig(db.dsn)
	if err != nil {
		db.t.Fatal(err)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	c, err := pgx.ConnectConfig(context.Background(), cfg)
	if err != nil {
		db.t.Fatal(err)
	}
	db.t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// waitFor polls until cond holds, and fails the test if it does not.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// idle is true when nothing is queued or being written.
func idle(s *Store) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue) == 0
}

// proxy is a TCP forwarder in front of the test PostgreSQL that a test can
// shut and reopen, which is how the tests take the database away and bring it
// back without touching the server.
type proxy struct {
	t      *testing.T
	target string
	addr   string

	mu    sync.Mutex
	ln    net.Listener
	conns []net.Conn
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{t: t, target: target, addr: ln.Addr().String(), ln: ln}
	go p.serve(ln)
	t.Cleanup(p.Down)
	return p
}

func (p *proxy) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		up, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, c, up)
		p.mu.Unlock()
		go func() { _, _ = io.Copy(up, c); _ = up.Close(); _ = c.Close() }()
		go func() { _, _ = io.Copy(c, up); _ = up.Close(); _ = c.Close() }()
	}
}

// Down closes the listener and every open connection.
func (p *proxy) Down() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln != nil {
		_ = p.ln.Close()
		p.ln = nil
	}
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// Up listens again on the same address.
func (p *proxy) Up() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln != nil {
		return
	}
	var ln net.Listener
	var err error
	for range 50 {
		if ln, err = net.Listen("tcp", p.addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		p.t.Fatalf("proxy: listen again on %s: %v", p.addr, err)
	}
	p.ln = ln
	go p.serve(ln)
}

// dsnVia replaces the host and port of the test DSN with the proxy's.
func (db *testDB) dsnVia(p *proxy) string {
	u, err := url.Parse(db.dsn)
	if err != nil {
		db.t.Fatal(err)
	}
	u.Host = p.addr
	return u.String()
}

// targetOf is the host:port of the test DSN.
func (db *testDB) hostPort() string {
	u, err := url.Parse(db.dsn)
	if err != nil {
		db.t.Fatal(err)
	}
	h := u.Host
	if u.Port() == "" {
		h += ":5432"
	}
	return h
}

// ---- engine helpers ----

var t0 = time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)

// bootHex is a 32-digit hex boot_id for a test Agent.
func bootHex(n int) string { return fmt.Sprintf("%032x", n) }

// stepper drives the real engine the way the Hub does and hands what it
// returns to a Store, with the incident snapshots the Hub passes.
type stepper struct {
	t     *testing.T
	st    engine.State
	hub   engine.HubInfo
	seq   map[string]uint64
	store *Store
	// all collects every event, to assert on.
	all []engine.Event
}

func newStepper(t *testing.T, st engine.State, hub engine.HubInfo, s *Store) *stepper {
	return &stepper{t: t, st: st, hub: hub, seq: map[string]uint64{}, store: s}
}

var nodes = []engine.NodeInfo{{Name: "node-1", Ready: "True"}, {Name: "node-2", Ready: "True"}, {Name: "node-3", Ready: "True"}}

// step runs one evaluation at now. Agents named in alive send a batch; the
// rest are silent.
func (sp *stepper) step(now time.Time, alive ...string) []engine.Event {
	sp.t.Helper()
	var batches []engine.Batch
	for _, a := range alive {
		sp.seq[a]++
		batches = append(batches, engine.Batch{AgentID: a, BootID: bootHex(1), Seq: sp.seq[a], Attempt: 1})
	}
	prev := sp.st
	next, events := engine.Step(prev, engine.Input{
		Batches: batches,
		Hub:     sp.hub,
		K8s:     engine.K8sSnapshot{Ready: true, Age: time.Second, Nodes: nodes},
	}, now)
	sp.st = next
	sp.all = append(sp.all, events...)
	if len(events) > 0 && sp.store != nil {
		sp.store.Enqueue(events, snapshotsFor(prev, next, events)...)
	}
	return events
}

// run steps once a second from `from` for n seconds.
func (sp *stepper) run(from time.Time, n int, alive ...string) time.Time {
	now := from
	for range n {
		now = now.Add(time.Second)
		sp.step(now, alive...)
	}
	return now
}

// snapshotsFor is what the Hub passes next to the events: the incident after
// the Step when it is still open, before the Step when it closed.
func snapshotsFor(prev, next engine.State, events []engine.Event) []engine.Incident {
	var out []engine.Incident
	seen := map[string]bool{}
	for _, e := range events {
		if e.IncidentID == "" || seen[e.IncidentID] {
			continue
		}
		seen[e.IncidentID] = true
		key := engine.IncidentKey{Target: e.Target, Kind: e.Kind}
		if inc, ok := next.Incident(key); ok {
			out = append(out, inc)
		} else if inc, ok := prev.Incident(key); ok {
			out = append(out, inc)
		}
	}
	return out
}

// graceOver is a Hub that started a minute before t0, so no grace is running.
func graceOver() engine.HubInfo {
	return engine.HubInfo{StartedAt: t0.Add(-time.Minute), TokenReviewOKAt: t0.Add(-time.Minute)}
}

// logBuffer collects log lines for AC5.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func contains(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// closeWithin closes a Store, giving it d to flush. A Store whose database is
// away cannot flush, so a test that left events queued must not wait for ever.
func closeWithin(s *Store, d time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	_ = s.Close(ctx)
}
