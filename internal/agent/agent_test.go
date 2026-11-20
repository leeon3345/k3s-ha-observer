package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

var bootStart = time.Date(2026, 11, 11, 3, 0, 0, 0, time.UTC)

const testBootID = "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b"

// recorder captures what the Hub side received.
type recorder struct {
	mu      sync.Mutex
	batches []wire.Batch
	bodies  []string
	// overlapping is set if two requests are ever in flight at once.
	inFlight    int
	overlapping bool
}

func (r *recorder) add(b wire.Batch, raw string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, b)
	r.bodies = append(r.bodies, raw)
}

func (r *recorder) enter() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inFlight++
	if r.inFlight > 1 {
		r.overlapping = true
	}
}

func (r *recorder) leave() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inFlight--
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.batches)
}

func (r *recorder) snapshot() []wire.Batch {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]wire.Batch, len(r.batches))
	copy(out, r.batches)
	return out
}

// hubStub serves POST /v1/batches with a scripted reply.
func hubStub(t *testing.T, rec *recorder, reply func(i int, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.enter()
		defer rec.leave()
		var buf bytes.Buffer
		var b wire.Batch
		if err := json.NewDecoder(io.TeeReader(r.Body, &buf)).Decode(&b); err != nil {
			t.Errorf("hub stub decode: %v", err)
		}
		rec.add(b, buf.String())
		reply(rec.count()-1, w)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func replyResult(result string) func(int, http.ResponseWriter) {
	return func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"result": result})
	}
}

func replyStatus(status int) func(int, http.ResponseWriter) {
	return func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"nope"}`))
	}
}

func newSender(t *testing.T, hubURL string, opts ...func(*Options)) *Sender {
	t.Helper()
	o := Options{
		HubURL:        hubURL,
		AgentID:       "master-1",
		BootID:        testBootID,
		BootStartedAt: bootStart,
		AgentVersion:  "sha-02ce441",
		Interval:      50 * time.Millisecond,
		Timeout:       40 * time.Millisecond,
	}
	for _, f := range opts {
		f(&o)
	}
	s, err := New(o)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	return s
}

// drive queues one batch and makes exactly one send attempt on it, without
// starting the batch loop or the sender loop.
func drive(t *testing.T, s *Sender) {
	t.Helper()
	s.collectOnce(context.Background())
	e, ok := s.buf.takeFront(context.Background())
	if !ok {
		t.Fatal("the buffer is empty right after collectOnce")
	}
	s.sendEntry(context.Background(), e)
}

func TestAppliedSetsConnected(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult(string(wire.ResultApplied)))
	s := newSender(t, srv.URL)

	drive(t, s)

	st := s.Status()
	if st.State != StateConnected {
		t.Fatalf("State = %q, want %q", st.State, StateConnected)
	}
	if st.LastSuccessAt.IsZero() {
		t.Error("LastSuccessAt was not set")
	}
	if st.LastResult != string(wire.ResultApplied) {
		t.Errorf("LastResult = %q", st.LastResult)
	}
	if st.ConsecutiveFailures != 0 {
		t.Errorf("ConsecutiveFailures = %d, want 0", st.ConsecutiveFailures)
	}
	if st.LastErrorKind != "" || st.LastError != "" {
		t.Errorf("error fields set on success: %+v", st)
	}
}

// AC5: a result other than applied is accepted (200) but does not advance
// last_success_at. TASK-004 adds "duplicate" (ADR-007 D3-1) to the set: it is
// acked like the others and, like them, is not "applied", so the TASK-001
// meaning of connected and not_applied is unchanged (TASK-004 AC4).
func TestStaleResultsSetNotApplied(t *testing.T) {
	for _, result := range []string{
		string(wire.ResultDuplicate),
		string(wire.ResultStaleSeq),
		string(wire.ResultStaleBoot),
	} {
		t.Run(result, func(t *testing.T) {
			rec := &recorder{}
			applied := true
			srv := hubStub(t, rec, func(i int, w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				if applied {
					_ = json.NewEncoder(w).Encode(map[string]string{"result": "applied"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"result": result})
			})
			s := newSender(t, srv.URL)

			drive(t, s)
			successAt := s.Status().LastSuccessAt
			if successAt.IsZero() {
				t.Fatal("first applied attempt did not set LastSuccessAt")
			}

			applied = false
			drive(t, s)

			st := s.Status()
			if st.State != StateNotApplied {
				t.Fatalf("State = %q, want %q", st.State, StateNotApplied)
			}
			if !st.LastSuccessAt.Equal(successAt) {
				t.Errorf("LastSuccessAt moved to %v, want it to stay %v", st.LastSuccessAt, successAt)
			}
			if st.NotAppliedTotal != 1 {
				t.Errorf("NotAppliedTotal = %d, want 1", st.NotAppliedTotal)
			}
			if st.LastResult != result {
				t.Errorf("LastResult = %q, want %q", st.LastResult, result)
			}
		})
	}
}

// An unexpected body on a 200 cannot be confirmed as applied, and the Hub's
// string does not reach the diagnostic API verbatim.
func TestUnknownResultIsNotApplied(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"result":"<script>alert(1)</script>"}`))
	})
	s := newSender(t, srv.URL)

	drive(t, s)

	st := s.Status()
	if st.State != StateNotApplied {
		t.Fatalf("State = %q, want %q", st.State, StateNotApplied)
	}
	if st.LastResult != "unknown" {
		t.Fatalf("LastResult = %q, want \"unknown\"", st.LastResult)
	}
	if !st.LastSuccessAt.IsZero() {
		t.Error("LastSuccessAt must not be set without an applied result")
	}
}

func TestServerErrorSetsDisconnected(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyStatus(http.StatusInternalServerError))
	s := newSender(t, srv.URL)

	drive(t, s)

	st := s.Status()
	if st.State != StateDisconnected {
		t.Fatalf("State = %q, want %q", st.State, StateDisconnected)
	}
	if st.LastErrorKind != ErrorKindHTTPStatus {
		t.Errorf("LastErrorKind = %q, want %q", st.LastErrorKind, ErrorKindHTTPStatus)
	}
	if st.LastError != "status 500" {
		t.Errorf("LastError = %q, want \"status 500\"", st.LastError)
	}
	if st.ConsecutiveFailures != 1 {
		t.Errorf("ConsecutiveFailures = %d, want 1", st.ConsecutiveFailures)
	}
}

func TestServiceUnavailableSetsDisconnected(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyStatus(http.StatusServiceUnavailable))
	s := newSender(t, srv.URL)
	drive(t, s)
	if got := s.Status().State; got != StateDisconnected {
		t.Fatalf("State = %q, want %q", got, StateDisconnected)
	}
}

func TestBadRequestSetsRejected(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyStatus(http.StatusBadRequest))
	s := newSender(t, srv.URL)

	drive(t, s)

	st := s.Status()
	if st.State != StateRejected {
		t.Fatalf("State = %q, want %q", st.State, StateRejected)
	}
	if st.LastError != "status 400" {
		t.Errorf("LastError = %q", st.LastError)
	}
}

// AC5: when the Hub is gone the state shows the failure and its cause.
func TestConnectionRefusedSetsDisconnected(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	url := srv.URL
	srv.Close()

	s := newSender(t, url)
	drive(t, s)

	st := s.Status()
	if st.State != StateDisconnected {
		t.Fatalf("State = %q, want %q", st.State, StateDisconnected)
	}
	if st.LastErrorKind != ErrorKindConnect && st.LastErrorKind != ErrorKindTimeout {
		t.Fatalf("LastErrorKind = %q, want connect or timeout", st.LastErrorKind)
	}
	if st.LastError == "" {
		t.Error("LastError is empty")
	}
	if strings.Contains(st.LastError, "http://") {
		t.Errorf("LastError contains a URL: %q", st.LastError)
	}
}

// ADR-001 D3 requires DNS-caused failures to be recorded as their own cause.
//
// The resolver error is injected through a stub dialer rather than resolved
// for real: a real lookup of an .invalid name depends on the machine's
// resolver and can take longer than the send timeout, in which case the
// attempt fails as a timeout before any DNS error exists to classify.
func TestDNSFailureClassifiedAsDNS(t *testing.T) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return nil, &net.DNSError{
					Err:        "no such host",
					Name:       "hub.invalid",
					IsNotFound: true,
				}
			},
		},
	}
	s := newSender(t, "http://hub.invalid:8080", func(o *Options) { o.Client = client })
	drive(t, s)

	st := s.Status()
	if st.State != StateDisconnected {
		t.Fatalf("State = %q, want %q", st.State, StateDisconnected)
	}
	if st.LastErrorKind != ErrorKindDNS {
		t.Fatalf("LastErrorKind = %q, want %q (error %q)", st.LastErrorKind, ErrorKindDNS, st.LastError)
	}
	if strings.Contains(st.LastError, "http://") {
		t.Errorf("LastError contains a URL: %q", st.LastError)
	}
}

// classify is checked directly for the kinds that are awkward to provoke.
func TestClassify(t *testing.T) {
	s := newSender(t, "http://hub:8080")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"dns wrapped in url error",
			&url.Error{Op: "Post", URL: "http://hub:8080/v1/batches", Err: &net.OpError{
				Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "hub"},
			}},
			ErrorKindDNS,
		},
		{
			"dial refused",
			&url.Error{Op: "Post", URL: "http://hub:8080/v1/batches", Err: &net.OpError{
				Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused"),
			}},
			ErrorKindConnect,
		},
		{
			"timeout",
			&url.Error{Op: "Post", URL: "http://hub:8080/v1/batches", Err: context.DeadlineExceeded},
			ErrorKindTimeout,
		},
		{
			"other",
			&url.Error{Op: "Post", URL: "http://hub:8080/v1/batches", Err: errors.New("malformed HTTP response")},
			ErrorKindOther,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, msg := s.classify(tc.err)
			if kind != tc.want {
				t.Fatalf("kind = %q, want %q", kind, tc.want)
			}
			if strings.Contains(msg, "http://") {
				t.Errorf("message contains the URL: %q", msg)
			}
		})
	}
}

// AC4: a token placed in the Hub URL query must not reach /diag or the log.
func TestURLQueryTokenNeverLeaks(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	// Port 1 on loopback refuses connections, so this always fails.
	hubURL := "http://alice:s3cr3t@127.0.0.1:1/?token=SECRETQ"
	s := newSender(t, hubURL, func(o *Options) {
		o.HubURL = hubURL
		o.Logger = logger
	})

	drive(t, s)

	st := s.Status()
	view, err := json.Marshal(st.View())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	for _, secret := range []string{"SECRETQ", "s3cr3t", "alice", "token="} {
		if strings.Contains(string(view), secret) {
			t.Errorf("/diag status leaks %q: %s", secret, view)
		}
		if strings.Contains(logBuf.String(), secret) {
			t.Errorf("log leaks %q: %s", secret, logBuf.String())
		}
	}
	if st.LastError == "" {
		t.Error("LastError is empty, so the redaction check proves nothing")
	}
}

// The sender increments seq inside the boot and keeps the boot identity stable.
func TestSeqIncrementsAndBootIdentityIsStable(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	s := newSender(t, srv.URL)

	for i := 0; i < 4; i++ {
		drive(t, s)
	}

	got := rec.snapshot()
	if len(got) != 4 {
		t.Fatalf("hub received %d batches, want 4", len(got))
	}
	for i, b := range got {
		if b.Seq != uint64(i+1) {
			t.Errorf("batch %d: Seq = %d, want %d", i, b.Seq, i+1)
		}
		if b.BootID != testBootID {
			t.Errorf("batch %d: BootID = %q, want %q", i, b.BootID, testBootID)
		}
		if !wire.ValidBootID(b.BootID) {
			t.Errorf("batch %d: BootID %q is not 32 lowercase hex", i, b.BootID)
		}
		if b.AgentID != "master-1" {
			t.Errorf("batch %d: AgentID = %q", i, b.AgentID)
		}
		if b.SchemaVersion != wire.SchemaVersion {
			t.Errorf("batch %d: SchemaVersion = %d", i, b.SchemaVersion)
		}
		if !b.BootStartedAt.Equal(bootStart) {
			t.Errorf("batch %d: BootStartedAt = %v, want %v", i, b.BootStartedAt, bootStart)
		}
		if b.AgentVersion != "sha-02ce441" {
			t.Errorf("batch %d: AgentVersion = %q", i, b.AgentVersion)
		}
	}
	if got := s.Status().LastSeq; got != 4 {
		t.Errorf("LastSeq = %d, want 4", got)
	}
}

// Every batch the sender produces must pass the Hub's own validation.
func TestSentBatchPassesHubValidation(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	s := newSender(t, srv.URL)
	drive(t, s)

	got := rec.snapshot()
	if len(got) != 1 {
		t.Fatalf("hub received %d batches, want 1", len(got))
	}
	if err := got[0].Validate(time.Now(), 30*time.Second); err != nil {
		t.Fatalf("the Hub would reject the sender's own batch: %v", err)
	}
}

// A sample-less heartbeat carries no samples key (TASK-001 "Heartbeat").
func TestSentBodyHasNoSamplesKey(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	s := newSender(t, srv.URL)
	drive(t, s)

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.bodies) != 1 {
		t.Fatalf("bodies = %d, want 1", len(rec.bodies))
	}
	if strings.Contains(rec.bodies[0], "samples") {
		t.Fatalf("heartbeat body contains a samples key: %s", rec.bodies[0])
	}
}

// Run sends on its interval and the requests never overlap.
func TestRunSendsPeriodicallyWithoutOverlap(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.enter()
		var b wire.Batch
		_ = json.NewDecoder(r.Body).Decode(&b)
		rec.add(b, "")
		// Hold the request long enough that an overlapping send would be seen,
		// but well inside the send timeout: a timed-out attempt is retried with
		// a backoff now, which would slow the loop without proving anything.
		time.Sleep(8 * time.Millisecond)
		rec.leave()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"result": "applied"})
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) {
		o.Interval = 20 * time.Millisecond
		o.Timeout = 15 * time.Millisecond
		o.Backoff = testBackoff
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()

	deadline := time.After(2 * time.Second)
	for rec.count() < 4 {
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatalf("only %d batches arrived within 2s", rec.count())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done

	rec.mu.Lock()
	overlapping := rec.overlapping
	rec.mu.Unlock()
	if overlapping {
		t.Error("two heartbeat requests were in flight at once")
	}
}

// Run returns promptly when the context is cancelled.
func TestRunStopsOnContextCancel(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	s := newSender(t, srv.URL, func(o *Options) { o.Interval = time.Hour })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s of cancellation")
	}
}

// A cancelled context must not produce a new attempt, and the queued batch
// must stay in the buffer so a later run can still deliver it.
func TestSendEntrySkipsWhenContextIsDone(t *testing.T) {
	rec := &recorder{}
	srv := hubStub(t, rec, replyResult("applied"))
	s := newSender(t, srv.URL)

	s.collectOnce(context.Background())
	e, ok := s.buf.takeFront(context.Background())
	if !ok {
		t.Fatal("the buffer is empty right after collectOnce")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := s.sendEntry(ctx, e); got != outcomeRetry {
		t.Fatalf("sendEntry outcome = %v, want outcomeRetry", got)
	}

	if rec.count() != 0 {
		t.Fatalf("hub received %d batches, want 0", rec.count())
	}
	if got := s.Status().State; got != StateUnknown {
		t.Fatalf("State = %q, want %q", got, StateUnknown)
	}
	if got := s.Status().BufferLen; got != 1 {
		t.Fatalf("BufferLen = %d, want 1: the batch must not be discarded", got)
	}
}

func TestInitialStateIsUnknown(t *testing.T) {
	s := newSender(t, "http://hub:8080")
	st := s.Status()
	if st.State != StateUnknown {
		t.Fatalf("State = %q, want %q", st.State, StateUnknown)
	}
	v := st.View()
	if v.LastAttemptAt != "" || v.LastSuccessAt != "" {
		t.Errorf("times before the first attempt should render empty: %+v", v)
	}
}

// The sender posts to the Hub base URL joined with the receive path.
func TestEndpointJoinsBasePath(t *testing.T) {
	for _, base := range []string{"http://hub:8080", "http://hub:8080/", "http://hub:8080/prefix"} {
		s := newSender(t, base, func(o *Options) { o.HubURL = base })
		if !strings.HasSuffix(s.endpoint, wire.Path) {
			t.Errorf("endpoint %q does not end with %q", s.endpoint, wire.Path)
		}
	}
}

func TestTimeoutClassified(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.enter()
		defer rec.leave()
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := newSender(t, srv.URL, func(o *Options) { o.Timeout = 30 * time.Millisecond })
	drive(t, s)

	st := s.Status()
	if st.State != StateDisconnected {
		t.Fatalf("State = %q, want %q", st.State, StateDisconnected)
	}
	if st.LastErrorKind != ErrorKindTimeout {
		t.Fatalf("LastErrorKind = %q, want %q (error %q)", st.LastErrorKind, ErrorKindTimeout, st.LastError)
	}
	if strings.Contains(st.LastError, "http://") {
		t.Errorf("LastError contains a URL: %q", st.LastError)
	}
}

// --- redirects are never followed ---

// A Hub answering with a redirect must not move the heartbeat somewhere else.
// 307 and 308 are the dangerous ones because they preserve the POST body.
func TestRedirectIsNotFollowed(t *testing.T) {
	for _, status := range []int{
		http.StatusMovedPermanently,  // 301
		http.StatusFound,             // 302
		http.StatusSeeOther,          // 303
		http.StatusTemporaryRedirect, // 307
		http.StatusPermanentRedirect, // 308
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			// target records any request that manages to reach it.
			var mu sync.Mutex
			targetHits := 0
			var targetBodies []string
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
				mu.Lock()
				targetHits++
				targetBodies = append(targetBodies, string(raw))
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{"result": "applied"})
			}))
			defer target.Close()

			redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+wire.Path, status)
			}))
			defer redirector.Close()

			s := newSender(t, redirector.URL)
			drive(t, s)

			mu.Lock()
			hits := targetHits
			bodies := append([]string(nil), targetBodies...)
			mu.Unlock()

			if hits != 0 {
				t.Fatalf("the redirect target received %d requests, want 0 (bodies %q)", hits, bodies)
			}

			st := s.Status()
			if st.State != StateDisconnected {
				t.Errorf("State = %q, want %q", st.State, StateDisconnected)
			}
			if st.LastErrorKind != ErrorKindHTTPStatus {
				t.Errorf("LastErrorKind = %q, want %q", st.LastErrorKind, ErrorKindHTTPStatus)
			}
			if want := fmt.Sprintf("status %d", status); st.LastError != want {
				t.Errorf("LastError = %q, want %q", st.LastError, want)
			}
			if !st.LastSuccessAt.IsZero() {
				t.Error("a redirect must not count as a success")
			}
			if st.ConsecutiveFailures != 1 {
				t.Errorf("ConsecutiveFailures = %d, want 1", st.ConsecutiveFailures)
			}
		})
	}
}

// A redirect pointing at a completely different host must not be contacted
// either, and the Location value must not leak into the diagnostic state.
func TestRedirectToForeignHostIsNotFollowed(t *testing.T) {
	var mu sync.Mutex
	reached := false
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reached = true
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer foreign.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", foreign.URL+"/steal")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	s := newSender(t, redirector.URL)
	drive(t, s)

	mu.Lock()
	got := reached
	mu.Unlock()
	if got {
		t.Fatal("the foreign host was contacted")
	}
	st := s.Status()
	if st.State != StateDisconnected {
		t.Errorf("State = %q, want %q", st.State, StateDisconnected)
	}
	if strings.Contains(st.LastError, "steal") || strings.Contains(st.LastError, foreign.URL) {
		t.Errorf("LastError leaks the redirect target: %q", st.LastError)
	}
}

// The redirect policy must be installed even when the caller supplies its own
// http.Client, which is what cmd/agent does.
func TestRedirectPolicyAppliesToSuppliedClient(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"result": "applied"})
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+wire.Path, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	supplied := &http.Client{Timeout: 2 * time.Second}
	s := newSender(t, redirector.URL, func(o *Options) { o.Client = supplied })
	drive(t, s)

	mu.Lock()
	got := hits
	mu.Unlock()
	if got != 0 {
		t.Fatalf("the redirect target received %d requests, want 0", got)
	}
	if supplied.CheckRedirect == nil {
		t.Error("New did not install a redirect policy on the supplied client")
	}
}

// AC4: the Agent keeps all four result values, so none of them is recorded as
// "unknown". The response also carries members this build ignores; they must
// not stop it reading the result (TASK-004 Scope 3).
func TestAllResultsAreKept(t *testing.T) {
	for _, result := range []wire.Result{
		wire.ResultApplied,
		wire.ResultDuplicate,
		wire.ResultStaleSeq,
		wire.ResultStaleBoot,
	} {
		t.Run(string(result), func(t *testing.T) {
			rec := &recorder{}
			srv := hubStub(t, rec, func(i int, w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(wire.Response{
					Result:         result,
					Excluded:       wire.Excluded{Count: 2, Reason: wire.ExcludedReasonSeriesLimit},
					TargetsVersion: "t-7",
					Targets: []wire.Target{{
						ID:        "online-boutique/frontend:80",
						Namespace: "online-boutique",
						Service:   "frontend",
						ClusterIP: "10.43.12.7",
						Port:      80,
						Method:    wire.ProbeMethodHTTP,
					}},
				})
			})
			s := newSender(t, srv.URL)
			drive(t, s)

			st := s.Status()
			if st.LastResult != string(result) {
				t.Fatalf("LastResult = %q, want %q", st.LastResult, result)
			}
			wantState := StateNotApplied
			if result == wire.ResultApplied {
				wantState = StateConnected
			}
			if st.State != wantState {
				t.Fatalf("State = %q, want %q", st.State, wantState)
			}
		})
	}
}
