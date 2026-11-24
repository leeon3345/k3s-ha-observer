package conntrack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

const testBoot = "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b"

var testStart = time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)

// fakeHub records what the collector sends and answers with a fixed status.
type fakeHub struct {
	mu      sync.Mutex
	status  int
	body    string
	batches []wire.FlowBatch
	auth    []string
	paths   []string
	ctypes  []string
	srv     *httptest.Server
}

func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()
	h := &fakeHub{status: http.StatusOK, body: `{"result":"applied"}`}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b wire.FlowBatch
		dec := json.NewDecoder(r.Body)
		err := dec.Decode(&b)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.paths = append(h.paths, r.URL.Path)
		h.auth = append(h.auth, r.Header.Get("Authorization"))
		h.ctypes = append(h.ctypes, r.Header.Get("Content-Type"))
		if err == nil {
			h.batches = append(h.batches, b)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(h.status)
		_, _ = w.Write([]byte(h.body))
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *fakeHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.batches)
}

func (h *fakeHub) set(status int, body string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status, h.body = status, body
}

func newTestCollector(t *testing.T, hub *fakeHub, dump func(context.Context) ([]Entry, error), mut func(*Options)) *Collector {
	t.Helper()
	o := Options{
		NodeName: "master-2", BootID: testBoot, BootStartedAt: testStart, Version: "sha-test",
		HubURL:   hub.srv.URL + "/",
		Interval: time.Second, Timeout: 500 * time.Millisecond,
		Dump: dump,
		Now:  func() time.Time { return testStart.Add(5 * time.Second) },
	}
	if mut != nil {
		mut(&o)
	}
	c, err := New(o)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	return c
}

func tableDump(tables ...[]Entry) func(context.Context) ([]Entry, error) {
	i := 0
	return func(context.Context) ([]Entry, error) {
		t := tables[min(i, len(tables)-1)]
		i++
		return t, nil
	}
}

func TestStepSendsTheFlowSummary(t *testing.T) {
	hub := newFakeHub(t)
	dir := t.TempDir()
	tok := writeFile(t, dir, "token", "tok-1\n")
	est := ent(1, 40001, StateEstablished, sAll)
	c := newTestCollector(t, hub,
		tableDump([]Entry{est}, []Entry{est, ent(2, 40002, StateEstablished, sAll)}),
		func(o *Options) { o.TokenPath = tok; o.EstablishedTimeoutS = 86400 })

	c.Step(context.Background())
	c.Step(context.Background())

	if hub.count() != 2 {
		t.Fatalf("batches = %d, want 2", hub.count())
	}
	b1, b2 := hub.batches[0], hub.batches[1]
	if hub.paths[0] != wire.FlowsPath || hub.ctypes[0] != "application/json" {
		t.Errorf("path %q content-type %q", hub.paths[0], hub.ctypes[0])
	}
	if hub.auth[0] != "Bearer tok-1" {
		t.Errorf("Authorization = %q", hub.auth[0])
	}
	if b1.AgentID != "master-2" || b1.BootID != testBoot || b1.Seq != 1 || b2.Seq != 2 {
		t.Errorf("envelope: %+v / seq %d", b1, b2.Seq)
	}
	if !b1.Baseline || b2.Baseline {
		t.Errorf("baseline flags: %v %v, want true false", b1.Baseline, b2.Baseline)
	}
	if b1.EstablishedTimeoutS != 86400 || b1.AgentVersion != "sha-test" {
		t.Errorf("fields: %+v", b1)
	}
	if len(b2.Flows) != 2 || !b2.Flows[1].New || b2.Flows[0].New {
		t.Errorf("second batch flows: %+v", b2.Flows)
	}
	// What was sent is what the Hub's rules accept.
	for i, b := range hub.batches {
		if err := b.Validate(testStart.Add(5*time.Second), time.Minute); err != nil {
			t.Errorf("batch %d: Validate() = %v", i, err)
		}
	}
	if s := c.Status(); s.Sent != 2 || s.Applied != 2 || s.LastSeq != 2 || s.LastError != "" {
		t.Errorf("status = %+v", s)
	}
}

// The token is read again for every request (ADR-008 D5: kubelet rotates it in
// place).
func TestTokenIsReadForEveryRequest(t *testing.T) {
	hub := newFakeHub(t)
	dir := t.TempDir()
	tok := writeFile(t, dir, "token", "first")
	c := newTestCollector(t, hub, tableDump(nil), func(o *Options) { o.TokenPath = tok })
	c.Step(context.Background())
	if err := os.WriteFile(tok, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Step(context.Background())
	if hub.auth[0] != "Bearer first" || hub.auth[1] != "Bearer second" {
		t.Errorf("Authorization headers = %q", hub.auth)
	}
}

// A configured token that cannot be read stops the request: the batch is not
// sent unauthenticated. The error names the kind only.
func TestUnreadableTokenSendsNothing(t *testing.T) {
	hub := newFakeHub(t)
	dir := t.TempDir()
	for name, path := range map[string]string{
		"missing": filepath.Join(dir, "absent"),
		"empty":   writeFile(t, dir, "empty", "  \n"),
		"two":     writeFile(t, dir, "two", "a\nb"),
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestCollector(t, hub, tableDump(nil), func(o *Options) { o.TokenPath = path })
			c.Step(context.Background())
			if s := c.Status(); s.SendFailures != 1 || s.Sent != 0 {
				t.Fatalf("status = %+v", s)
			}
		})
	}
	if hub.count() != 0 {
		t.Fatalf("%d batches were sent without a usable token", hub.count())
	}
}

func TestNoTokenPathSendsNoAuthorizationHeader(t *testing.T) {
	hub := newFakeHub(t)
	c := newTestCollector(t, hub, tableDump(nil), nil)
	c.Step(context.Background())
	if hub.count() != 1 || hub.auth[0] != "" {
		t.Fatalf("count=%d auth=%q", hub.count(), hub.auth)
	}
}

// A failed dump sends nothing, so the Hub's silence timer runs.
func TestFailedDumpSendsNothing(t *testing.T) {
	hub := newFakeHub(t)
	boom := errors.New("operation not permitted")
	c := newTestCollector(t, hub, func(context.Context) ([]Entry, error) { return nil, boom }, nil)
	c.Step(context.Background())
	if hub.count() != 0 {
		t.Fatal("a batch was sent after a failed dump")
	}
	if s := c.Status(); s.DumpFailures != 1 || !strings.Contains(s.LastError, "operation not permitted") {
		t.Fatalf("status = %+v", s)
	}
	// The failure does not consume a sequence number or the baseline.
	c2 := newTestCollector(t, hub, tableDump(nil), nil)
	c2.Step(context.Background())
	if hub.batches[0].Seq != 1 || !hub.batches[0].Baseline {
		t.Fatalf("first batch = %+v", hub.batches[0])
	}
}

func TestHubRefusalsAreCountedAndNotRetried(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"forbidden":    {http.StatusForbidden, `{"error":"account_mismatch"}`, "credentials"},
		"unauthorized": {http.StatusUnauthorized, `{"error":"unauthenticated"}`, "credentials"},
		"too large":    {http.StatusRequestEntityTooLarge, `{"error":"request_too_large"}`, "status 413"},
		"unavailable":  {http.StatusServiceUnavailable, `{"error":"x"}`, "status 503"},
		"bad body":     {http.StatusOK, `not json`, "unreadable"},
		"unknown":      {http.StatusOK, `{"result":"banana"}`, "unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			hub := newFakeHub(t)
			hub.set(tc.status, tc.body)
			c := newTestCollector(t, hub, tableDump(nil), nil)
			c.Step(context.Background())
			if hub.count() != 1 {
				t.Fatalf("requests = %d, want exactly 1 (no retry)", hub.count())
			}
			s := c.Status()
			if s.SendFailures != 1 || s.Applied != 0 || !strings.Contains(s.LastError, tc.want) {
				t.Fatalf("status = %+v, want an error containing %q", s, tc.want)
			}
		})
	}
}

// A not-applied answer is a delivered batch, not a failure.
func TestNotAppliedIsNotAFailure(t *testing.T) {
	hub := newFakeHub(t)
	hub.set(http.StatusOK, `{"result":"stale_seq"}`)
	c := newTestCollector(t, hub, tableDump(nil), nil)
	c.Step(context.Background())
	if s := c.Status(); s.Sent != 1 || s.Applied != 0 || s.SendFailures != 0 {
		t.Fatalf("status = %+v", s)
	}
}

// A redirect is not followed: the token would go wherever it points.
func TestRedirectIsNotFollowed(t *testing.T) {
	target := newFakeHub(t)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.srv.URL+wire.FlowsPath, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)
	hub := &fakeHub{srv: redirector}
	c := newTestCollector(t, hub, tableDump(nil), nil)
	c.Step(context.Background())
	if target.count() != 0 {
		t.Fatal("the redirect was followed")
	}
	if s := c.Status(); s.SendFailures != 1 {
		t.Fatalf("status = %+v", s)
	}
}

func TestUnreachableHubIsAFailureWithoutTheURL(t *testing.T) {
	hub := newFakeHub(t)
	hub.srv.Close()
	c := newTestCollector(t, hub, tableDump(nil), nil)
	c.Step(context.Background())
	s := c.Status()
	if s.SendFailures != 1 || strings.Contains(s.LastError, "127.0.0.1") || strings.Contains(s.LastError, "http") {
		t.Fatalf("status = %+v", s)
	}
}

// A body over the Hub's limit would be answered 413 and cost the batch, so the
// collector drops the flows that matter least until it fits, and says so.
func TestBodyOverTheLimitDropsTheLeastImportantFlows(t *testing.T) {
	hub := newFakeHub(t)
	var table []Entry
	for i := 0; i < 60; i++ {
		table = append(table, ent(uint32(100+i), uint16(30000+i), StateTimeWait, sAll))
	}
	live := ent(1, 40001, StateEstablished, sAll)
	table = append(table, live)
	c := newTestCollector(t, hub, tableDump(table), func(o *Options) { o.MaxBodyBytes = 4000 })
	c.Step(context.Background())
	if hub.count() != 1 {
		t.Fatal("no batch sent")
	}
	b := hub.batches[0]
	raw, _ := json.Marshal(b)
	if len(raw) > 4000 {
		t.Fatalf("body is %d bytes, over the 4000 limit", len(raw))
	}
	if b.DroppedFlows == 0 || len(b.Flows)+b.DroppedFlows != 61 {
		t.Fatalf("flows=%d dropped=%d, want them to add up to 61", len(b.Flows), b.DroppedFlows)
	}
	foundLive := false
	for _, f := range b.Flows {
		if f.ID == 1 {
			foundLive = true
		}
	}
	if !foundLive {
		t.Error("the live connection was dropped before the TIME_WAIT ones")
	}
}

func TestFilterIsAppliedBeforeSending(t *testing.T) {
	hub := newFakeHub(t)
	keep := ent(1, 40001, StateEstablished, sAll)
	other := ent(2, 40002, StateEstablished, sAll)
	other.Orig.Src, other.Orig.Dst = addr("172.16.0.5"), addr("172.16.0.6")
	other.Reply.Src, other.Reply.Dst = addr("172.16.0.6"), addr("172.16.0.5")
	c := newTestCollector(t, hub, tableDump([]Entry{keep, other}), func(o *Options) {
		o.Filter = NewFilter([]netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")})
	})
	c.Step(context.Background())
	if b := hub.batches[0]; len(b.Flows) != 1 || b.Flows[0].ID != 1 {
		t.Fatalf("flows = %+v", b.Flows)
	}
}

func TestNewRejectsBadOptions(t *testing.T) {
	ok := Options{NodeName: "master-1", BootID: testBoot, HubURL: "http://hub", Interval: time.Second, Timeout: time.Millisecond}
	for name, mut := range map[string]func(*Options){
		"node name":      func(o *Options) { o.NodeName = "Master_1" },
		"boot id":        func(o *Options) { o.BootID = "x" },
		"interval":       func(o *Options) { o.Interval = 0 },
		"timeout":        func(o *Options) { o.Timeout = 0 },
		"timeout = tick": func(o *Options) { o.Timeout = o.Interval },
		"hub url":        func(o *Options) { o.HubURL = "" },
		"max flows":      func(o *Options) { o.MaxFlows = wire.MaxFlowsPerBatch + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			o := ok
			mut(&o)
			if _, err := New(o); err == nil {
				t.Fatal("New() = nil, want an error")
			}
		})
	}
	if _, err := New(ok); err != nil {
		t.Fatalf("New(valid) = %v", err)
	}
}

// Run makes the first dump at once and stops when the context ends.
func TestRunDumpsAtOnceAndStops(t *testing.T) {
	hub := newFakeHub(t)
	c := newTestCollector(t, hub, tableDump(nil), func(o *Options) { o.Interval = 20 * time.Millisecond; o.Timeout = 10 * time.Millisecond })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	deadline := time.After(3 * time.Second)
	for hub.count() < 3 {
		select {
		case <-deadline:
			t.Fatalf("only %d batches arrived", hub.count())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for i, b := range hub.batches {
		if b.Seq != uint64(i+1) {
			t.Fatalf("batch %d has seq %d", i, b.Seq)
		}
	}
}
