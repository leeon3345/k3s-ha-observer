package hub

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/persist"
)

// TASK-015 at the Hub level: the Hub opens the database store itself, feeds it
// the engine's events, restores from it, and shows its state on the query port.
// The tests that need a PostgreSQL skip without OBSERVER_TEST_DSN (CI sets it).

const hubTestDSNEnv = "OBSERVER_TEST_DSN"

var hubSchemaCounter atomic.Int64

type hubDB struct {
	t      *testing.T
	admin  *pgx.Conn
	schema string
	dsn    string
}

func newHubDB(t *testing.T) *hubDB {
	t.Helper()
	base := os.Getenv(hubTestDSNEnv)
	if base == "" {
		t.Skipf("%s is not set: skipping the PostgreSQL test (CI sets it; see TASK-015 Q2)", hubTestDSNEnv)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to %s: %v", hubTestDSNEnv, err)
	}
	schema := fmt.Sprintf("h015_%d_%d", os.Getpid(), hubSchemaCounter.Add(1))
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	// A password the test server ignores, so the tests can look for it in every
	// output the Hub makes (TASK-015 AC5).
	u.User = url.UserPassword(u.User.Username(), hubTestPassword)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	return &hubDB{t: t, admin: admin, schema: schema, dsn: u.String()}
}

const hubTestPassword = "pw-hub-test-9Zq"

func (db *hubDB) count(query string, args ...any) int {
	db.t.Helper()
	var n int
	if err := db.admin.QueryRow(context.Background(), "SELECT count(*) FROM "+db.schema+"."+query, args...).Scan(&n); err != nil {
		db.t.Fatalf("count %s: %v", query, err)
	}
	return n
}

// withDSN points the Hub at a connection string through a file, as the Secret
// mount does, and gives the store test timings.
func withDSN(t *testing.T, dsn string, plaintext bool) func(*config.Hub, *Options) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte(dsn), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(cfg *config.Hub, o *Options) {
		cfg.DBDSNFile = p
		cfg.ShutdownTimeout = time.Second
		o.Persist = func(po *persist.Options) {
			po.AllowPlaintext = plaintext
			po.BackoffMin, po.BackoffMax = 20*time.Millisecond, 100*time.Millisecond
			po.PingEvery = 50 * time.Millisecond
			po.ConnectTimeout = time.Second
		}
	}
}

// downFrontend makes every Agent's probe of frontend fail until it is DOWN.
func downFrontend(f *fixture, agents []*simAgent) {
	f.t.Helper()
	f.warmUp(agents...)
	for _, a := range agents {
		a.failing["frontend"] = true
	}
	f.round(agents...)
	f.round(agents...)
	f.round(agents...)
}

func (f *fixture) frontendIncident() (api.Incident, bool) {
	f.t.Helper()
	for _, inc := range f.incidents() {
		if inc.Target == "frontend" && inc.Kind == engine.KindAvailability {
			return inc, true
		}
	}
	return api.Incident{}, false
}

func (f *fixture) summary() api.SummaryResponse {
	f.t.Helper()
	var s api.SummaryResponse
	f.apiGet("/api/v1/summary", &s)
	return s
}

// everything the Hub says about itself on the query port, as one string.
func (f *fixture) allOutput() string {
	f.t.Helper()
	var b strings.Builder
	for _, path := range []string{"/diag", "/api/v1/summary", "/api/v1/incidents"} {
		_, body := doGet(f.t, f.queryURL(path), dashboardToken)
		b.Write(body)
	}
	_, body := doGet(f.t, f.queryURL("/api/v1/export?since="+t0.Add(-time.Hour).Format(time.RFC3339)+"&until="+f.clk.Now().Add(time.Hour).Format(time.RFC3339)), dashboardToken)
	b.Write(body)
	b.WriteString(f.logs.String())
	return b.String()
}

// TestNoDatabaseIsDisabled: with no connection string file the Hub is what
// TASK-012 shipped, and says "disabled" rather than "degraded".
func TestNoDatabaseIsDisabled(t *testing.T) {
	f := startHub(t, nil)
	f.waitForKube()
	s := f.summary()
	if s.Observer.Storage != persist.StateDisabled || !s.Observer.StoreLagging {
		t.Errorf("observer storage=%q store_lagging=%v, want disabled and true", s.Observer.Storage, s.Observer.StoreLagging)
	}
	if !strings.Contains(strings.Join(s.Observer.Notes, " "), "storage disabled") {
		t.Errorf("notes %v do not say storage is disabled", s.Observer.Notes)
	}
	if !f.h.db.Disabled() {
		t.Error("the Hub opened a database store with no connection string file")
	}
}

// TestInsecureDatabaseStringStopsTheHub: a connection string that does not
// verify the server is refused at start, and the password is not in the error
// (ADR-007 Security).
func TestInsecureDatabaseStringStopsTheHub(t *testing.T) {
	f := startHub(t, nil)
	cfg := f.cfg
	p := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(p, []byte("postgres://u:"+hubTestPassword+"@db.example.com/x?sslmode=require"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DBDSNFile = p
	_, err := newHubRun(cfg, slog.New(slog.DiscardHandler), Options{
		Now: f.clk.Now, KubeTokenPath: f.kube.tokenPath, KubeCAPath: f.kube.caPath,
	}.withDefaults())
	if err == nil || !strings.Contains(err.Error(), "invalid configuration") {
		t.Fatalf("newHubRun = %v, want an invalid configuration error", err)
	}
	if strings.Contains(err.Error(), hubTestPassword) {
		t.Errorf("the error holds the password: %v", err)
	}
}

// TestDatabaseAwayKeepsTheHubGoing is TASK-015 AC2 and AC5 at the API: nothing
// listens on the database port, yet receiving, detecting and the dashboard go
// on; storage reads degraded, the incident is pending, and no secret is in any
// output.
func TestDatabaseAwayKeepsTheHubGoing(t *testing.T) {
	dsn := "postgres://alice-db-user:" + hubTestPassword + "@127.0.0.1:1/postgres?sslmode=verify-full"
	f := startHub(t, withDSN(t, dsn, false))
	agents := threeAgents(f)
	downFrontend(f, agents)

	if status, _ := doGet(t, f.queryURL("/readyz"), ""); status != 200 {
		t.Fatalf("/readyz = %d with the database away", status)
	}
	if s := f.services()["frontend"]; s.State != api.StateDown {
		t.Fatalf("frontend = %q: detection stopped with the database away", s.State)
	}
	inc, ok := f.frontendIncident()
	if !ok || !inc.Open {
		t.Fatalf("incidents = %+v, want the open frontend incident", f.incidents())
	}
	if !inc.Pending {
		t.Errorf("incident %s is not pending although nothing can be stored", inc.ID)
	}
	s := f.summary()
	if s.Observer.Storage != persist.StateDegraded || !s.Observer.StoreLagging {
		t.Errorf("observer storage=%q store_lagging=%v, want degraded and true", s.Observer.Storage, s.Observer.StoreLagging)
	}
	if !strings.Contains(strings.Join(s.Observer.Notes, " "), "저장 대기") {
		t.Errorf("notes %v do not mention the pending incident", s.Observer.Notes)
	}
	out := f.allOutput()
	for _, secret := range []string{hubTestPassword, "alice-db-user", dsn} {
		if strings.Contains(out, secret) {
			t.Errorf("%q appears in the Hub's output", secret)
		}
	}
	if !strings.Contains(out, "127.0.0.1") {
		t.Error("the host is not in the output; the check proves nothing")
	}
}

// TestHubStoresIncidentsAndAnotherHubContinuesThem is TASK-015 AC3 at the Hub:
// Hub A opens an incident and stops; Hub B starts on the same database and
// shows the same incident, open, in its restart grace, and its bundle names
// OBSERVER_START with A's instance.
func TestHubStoresIncidentsAndAnotherHubContinuesThem(t *testing.T) {
	db := newHubDB(t)
	ctx := context.Background()

	a := startHub(t, withDSN(t, db.dsn, true))
	agents := threeAgents(a)
	downFrontend(a, agents)
	inc, ok := a.frontendIncident()
	if !ok {
		t.Fatalf("Hub A has no frontend incident: %+v", a.incidents())
	}
	a.waitFor("the incident to be stored", func() bool {
		return db.count("incidents WHERE incident_id = $1 AND open", inc.ID) == 1 && len(a.h.db.PendingIncidents()) == 0
	})
	if got, _ := a.frontendIncident(); got.Pending {
		t.Error("the incident is still pending after it was stored")
	}
	if st := a.summary().Observer.Storage; st != persist.StateOK {
		t.Errorf("storage %q with a healthy database, want ok", st)
	}
	out := a.allOutput()
	if strings.Contains(out, hubTestPassword) {
		t.Error("the password is in Hub A's output")
	}
	if !strings.Contains(out, `"storage":"ok"`) {
		t.Errorf("/diag has no storage section saying ok")
	}
	if !strings.HasPrefix(inc.ID, "inc-"+a.h.bootID[:8]+"-") {
		t.Errorf("incident ID %q does not carry Hub A's prefix %s", inc.ID, a.h.bootID[:8])
	}
	if err := a.shutdown(); err != nil {
		t.Fatalf("Hub A shutdown: %v", err)
	}
	if got := db.count("hub_instances WHERE hub_instance_id = $1", a.h.bootID); got != 1 {
		t.Fatalf("Hub A is not on record")
	}

	b := startHub(t, withDSN(t, db.dsn, true))
	b.waitForKube()
	got, ok := b.frontendIncident()
	if !ok || got.ID != inc.ID || !got.Open {
		t.Fatalf("Hub B shows %+v (found %v), want the open incident %s", got, ok, inc.ID)
	}
	if got.Evidence.Rule == "" || !got.FirstSignalAt.Equal(inc.FirstSignalAt) {
		t.Errorf("restored incident lost its evidence or first signal: %+v", got)
	}
	if !b.summary().Observer.RestartGrace {
		t.Error("Hub B does not report the restart grace")
	}
	for _, s := range b.services() {
		if s.State == api.StateDown {
			// Service state is re-derived from fresh probe results; with none
			// yet, nothing is declared down by a restored state alone.
			t.Errorf("service %s is down on a Hub that has seen no result", s.Name)
		}
	}

	b.waitFor("OBSERVER_START to be stored", func() bool {
		return db.count("observer_events WHERE hub_instance_id = $1 AND reason = $2", b.h.bootID, persist.ReasonObserverStart) == 1
	})
	var exp api.ExportResponse
	b.apiGet("/api/v1/export?since="+t0.Add(-time.Hour).Format(time.RFC3339)+"&until="+b.clk.Now().Add(time.Hour).Format(time.RFC3339), &exp)
	if exp.HubInstanceID != b.h.bootID {
		t.Errorf("bundle instance %q, want %q", exp.HubInstanceID, b.h.bootID)
	}
	var start, restart, opened bool
	for _, e := range exp.Events {
		switch {
		case e.Reason == persist.ReasonObserverStart && strings.Contains(e.Detail, a.h.bootID):
			start = true
		case e.Reason == persist.ReasonObserverRestart && e.IncidentID == inc.ID:
			restart = true
		case e.Type == engine.EventIncidentOpened && e.IncidentID == inc.ID:
			opened = true
		}
	}
	if !start || !restart || !opened {
		t.Errorf("bundle events lack OBSERVER_START naming A (%v), observer_restart (%v) or A's incident_opened (%v): %+v",
			start, restart, opened, exp.Events)
	}
	if len(exp.Notes) == 0 || !strings.Contains(exp.Notes[0], "database") {
		t.Errorf("bundle notes %v do not say the database is part of it", exp.Notes)
	}
	// Events held in memory and in the database appear once.
	seen := map[string]int{}
	for _, e := range exp.Events {
		seen[fmt.Sprint(e.At.UnixMicro(), e.Type, e.Kind, e.Target, e.To, e.IncidentID, e.Reason, e.Detail)]++
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("event %s appears %d times in the bundle", k, n)
		}
	}
	_ = ctx
}
