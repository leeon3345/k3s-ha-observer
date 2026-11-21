package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var base = time.Date(2026, 11, 21, 3, 0, 0, 0, time.UTC)

// clock is the injected clock, so the cache TTL and the token expiry can be
// exercised without waiting.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(t time.Time) *clock { return &clock{now: t} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// review is one TokenReview answer a fake API server gives.
type review struct {
	authenticated bool
	username      string
	audiences     []string
	nodeNames     []string
	reviewError   string
	// omitUser leaves the user object out entirely.
	omitUser bool
}

// apiServer is a fake Kubernetes API server answering TokenReview calls over
// TLS, which is the only transport the Verifier will use.
type apiServer struct {
	srv  *httptest.Server
	host string
	port string
	ca   string

	mu       sync.Mutex
	answer   func(spec tokenReviewSpec) review
	requests []tokenReviewSpec
}

// newAPIServer starts the fake API server and writes its certificate out as
// the CA file the Verifier verifies it against.
func newAPIServer(t *testing.T) *apiServer {
	t.Helper()
	a := &apiServer{}
	a.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != reviewPath {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+hubToken {
			// The Hub's own credential. A wrong one is the Hub's problem, not
			// the Agent's, so it answers 401 and the Verifier must turn that
			// into "unavailable" rather than into a verdict.
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var in tokenReview
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		a.mu.Lock()
		a.requests = append(a.requests, in.Spec)
		answer := a.answer
		a.mu.Unlock()

		rv := answer(in.Spec)
		out := tokenReview{
			APIVersion: "authentication.k8s.io/v1",
			Kind:       "TokenReview",
			Status: tokenReviewStatus{
				Authenticated: rv.authenticated,
				Audiences:     rv.audiences,
				Error:         rv.reviewError,
			},
		}
		if !rv.omitUser {
			out.Status.User = tokenReviewUser{Username: rv.username, UID: "uid-1"}
			if len(rv.nodeNames) > 0 {
				out.Status.User.Extra = map[string][]string{NodeNameExtraKey: rv.nodeNames}
			}
		}
		body, err := json.Marshal(out)
		if err != nil {
			http.Error(w, "marshal", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	}))
	t.Cleanup(a.srv.Close)

	host, port, err := net.SplitHostPort(a.srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort() = %v", err)
	}
	a.host, a.port = host, port

	// The httptest certificate is self-signed, so the leaf is also the root.
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.srv.Certificate().Raw})
	a.ca = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(a.ca, certPEM, 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	a.setAnswer(func(tokenReviewSpec) review {
		return review{authenticated: true, username: agentAccount, audiences: []string{DefaultAudience}}
	})
	return a
}

func (a *apiServer) setAnswer(f func(tokenReviewSpec) review) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answer = f
}

func (a *apiServer) seen() []tokenReviewSpec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]tokenReviewSpec(nil), a.requests...)
}

const (
	hubToken     = "hub.token.value"
	agentAccount = "system:serviceaccount:observer-system:agent"
)

// jwt builds a token whose payload carries exp. The signature is a constant:
// nothing in this package verifies it, and nothing may.
func jwt(t *testing.T, exp time.Time, nonce string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"exp": exp.Unix(), "jti": nonce})
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".c2ln"
}

// newVerifier builds a Verifier pointed at the fake API server, with the
// Hub's own token in a temporary file.
func newVerifier(t *testing.T, a *apiServer, clk *clock, logs *bytes.Buffer, mutate func(*Options)) *Verifier {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(hubToken+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	opts := Options{
		Host:      a.host,
		Port:      a.port,
		CAPath:    a.ca,
		TokenPath: tokenPath,
		Now:       clk.Now,
	}
	if logs != nil {
		opts.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	if mutate != nil {
		mutate(&opts)
	}
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	return v
}

// AC3, first row: a token the API server accepts for this Hub's audience
// yields the identity the answer carries.
func TestVerifyAcceptsAgentToken(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	a.setAnswer(func(tokenReviewSpec) review {
		return review{
			authenticated: true,
			username:      agentAccount,
			audiences:     []string{DefaultAudience},
			nodeNames:     []string{"master-1"},
		}
	})
	v := newVerifier(t, a, clk, nil, nil)

	id, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "a"))
	if err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if id.ServiceAccount != agentAccount || id.NodeName != "master-1" {
		t.Fatalf("identity = %+v", id)
	}

	// The call asked for exactly this Hub's audience: without that, a token
	// minted for the API server would pass (ADR-008 D4).
	seen := a.seen()
	if len(seen) != 1 {
		t.Fatalf("tokenreview calls = %d, want 1", len(seen))
	}
	if len(seen[0].Audiences) != 1 || seen[0].Audiences[0] != DefaultAudience {
		t.Fatalf("audiences = %v, want [%s]", seen[0].Audiences, DefaultAudience)
	}

	s := v.Snapshot()
	if s.Counters.VerifiedTotal != 1 || s.Counters.ReviewTotal != 1 || s.Counters.CacheHitTotal != 0 {
		t.Errorf("counters = %+v", s.Counters)
	}
	if s.FirstSuccessAt == nil || !s.FirstSuccessAt.Equal(base) {
		t.Errorf("FirstSuccessAt = %v, want %v", s.FirstSuccessAt, base)
	}
	if s.LastUnavailableAt != nil {
		t.Errorf("LastUnavailableAt = %v, want nil", s.LastUnavailableAt)
	}
}

// AC3, second row: authenticated, but not for this Hub's audience.
func TestVerifyRefusesOtherAudience(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	for _, audiences := range [][]string{
		nil,
		{"https://kubernetes.default.svc"},
		{},
	} {
		a.setAnswer(func(tokenReviewSpec) review {
			return review{authenticated: true, username: agentAccount, audiences: audiences}
		})
		v := newVerifier(t, a, clk, nil, nil)
		_, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "b"))
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("audiences %v: Verify() = %v, want ErrInvalidToken", audiences, err)
		}
		if n := v.Snapshot().Counters.InvalidTotal; n != 1 {
			t.Errorf("audiences %v: InvalidTotal = %d, want 1", audiences, n)
		}
	}
}

// A token the API server did not authenticate at all, and one it reported an
// error for, are both 401 material rather than retryable.
func TestVerifyRefusesUnauthenticated(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)

	for name, rv := range map[string]review{
		"not authenticated": {authenticated: false},
		"review error":      {authenticated: true, username: agentAccount, audiences: []string{DefaultAudience}, reviewError: "token expired"},
		"no user":           {authenticated: true, audiences: []string{DefaultAudience}, omitUser: true},
	} {
		t.Run(name, func(t *testing.T) {
			a.setAnswer(func(tokenReviewSpec) review { return rv })
			v := newVerifier(t, a, clk, nil, nil)
			if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), name)); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("Verify() = %v, want ErrInvalidToken", err)
			}
		})
	}
}

// A missing or unusable Authorization header never reaches the API server.
func TestVerifyWithoutToken(t *testing.T) {
	a := newAPIServer(t)
	v := newVerifier(t, a, newClock(base), nil, nil)

	for _, header := range []string{"", "Bearer", "Bearer ", "Basic abc", "bearer\t"} {
		if _, err := v.Verify(context.Background(), header); !errors.Is(err, ErrNoToken) {
			t.Errorf("header %q: Verify() = %v, want ErrNoToken", header, err)
		}
	}
	// A header that carries a token with bytes no API server minted is
	// refused without a call.
	for _, header := range []string{"Bearer a\x00b", "Bearer " + strings.Repeat("x", MaxTokenLen+1)} {
		if _, err := v.Verify(context.Background(), header); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("header %q: Verify() = %v, want ErrInvalidToken", header, err)
		}
	}
	if n := len(a.seen()); n != 0 {
		t.Fatalf("tokenreview calls = %d, want 0", n)
	}
	// The scheme is matched without regard to case (RFC 7235).
	if _, err := v.Verify(context.Background(), "bearer "+jwt(t, base.Add(time.Hour), "c")); err != nil {
		t.Fatalf("lowercase scheme: Verify() = %v", err)
	}
}

// AC3, fifth and sixth rows: with no answer from the API server a valid cache
// entry carries the request, and without one the answer is "unavailable".
func TestVerifyFallsBackToCacheThenFails(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, nil)
	token := "Bearer " + jwt(t, base.Add(time.Hour), "d")

	if _, err := v.Verify(context.Background(), token); err != nil {
		t.Fatalf("Verify() = %v", err)
	}

	// The API server goes away. The cached entry answers the same token.
	a.srv.Close()
	clk.advance(time.Minute)
	if _, err := v.Verify(context.Background(), token); err != nil {
		t.Fatalf("cached Verify() = %v, want success", err)
	}
	if n := v.Snapshot().Counters.CacheHitTotal; n != 1 {
		t.Fatalf("CacheHitTotal = %d, want 1", n)
	}
	if v.Snapshot().LastUnavailableAt != nil {
		t.Fatalf("a cache hit must not record an unavailable answer")
	}

	// A token with no cache entry cannot be verified at all, and that is the
	// one state ADR-005 D1's guard watches.
	clk.advance(time.Minute)
	if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "e")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Verify() = %v, want ErrUnavailable", err)
	}
	s := v.Snapshot()
	if s.Counters.UnavailableTotal != 1 {
		t.Errorf("UnavailableTotal = %d, want 1", s.Counters.UnavailableTotal)
	}
	if s.LastUnavailableAt == nil || !s.LastUnavailableAt.Equal(base.Add(2*time.Minute)) {
		t.Errorf("LastUnavailableAt = %v, want %v", s.LastUnavailableAt, base.Add(2*time.Minute))
	}

	// Once the cached entry's TTL runs out, even the known token can no
	// longer be answered: nothing is accepted unverified (ADR-008 D5).
	clk.advance(DefaultCacheTTL)
	if _, err := v.Verify(context.Background(), token); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expired cache: Verify() = %v, want ErrUnavailable", err)
	}
}

// The API server answering something other than a review is the Hub's own
// problem and must never be read as a verdict on the Agent's token.
func TestVerifyAPIErrorIsUnavailable(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)

	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError, http.StatusTooManyRequests} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", status)
		}))
		host, port, err := net.SplitHostPort(srv.Listener.Addr().String())
		if err != nil {
			t.Fatalf("SplitHostPort() = %v", err)
		}
		certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		ca := filepath.Join(t.TempDir(), "ca.crt")
		if err := os.WriteFile(ca, certPEM, 0o600); err != nil {
			t.Fatalf("WriteFile() = %v", err)
		}
		v := newVerifier(t, a, clk, nil, func(o *Options) {
			o.Host, o.Port, o.CAPath = host, port, ca
		})
		if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "f")); !errors.Is(err, ErrUnavailable) {
			t.Errorf("status %d: Verify() = %v, want ErrUnavailable", status, err)
		}
		srv.Close()
	}
}

// A CA file that is not in place is reported on verification rather than at
// start-up, so a missing file cannot stop the Hub from starting
// (ADR-004 D4 takes the same line).
func TestVerifyWithoutCAFile(t *testing.T) {
	a := newAPIServer(t)
	v := newVerifier(t, a, newClock(base), nil, func(o *Options) {
		o.CAPath = filepath.Join(t.TempDir(), "missing.crt")
	})
	if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "g")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Verify() = %v, want ErrUnavailable", err)
	}
}

// The cache lives for the shorter of CacheTTL and the token's own expiry
// (ADR-008 D5).
func TestCacheTTLIsCappedByTokenExpiry(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, nil)

	short := "Bearer " + jwt(t, base.Add(30*time.Second), "h")
	if _, err := v.Verify(context.Background(), short); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	clk.advance(31 * time.Second)
	if _, err := v.Verify(context.Background(), short); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if n := v.Snapshot().Counters.ReviewTotal; n != 2 {
		t.Fatalf("ReviewTotal = %d, want 2: the entry must expire with the token", n)
	}

	long := "Bearer " + jwt(t, base.Add(time.Hour), "i")
	if _, err := v.Verify(context.Background(), long); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	clk.advance(DefaultCacheTTL - time.Second)
	if _, err := v.Verify(context.Background(), long); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if n := v.Snapshot().Counters.ReviewTotal; n != 3 {
		t.Fatalf("ReviewTotal = %d, want 3: the entry must still be cached", n)
	}
	clk.advance(2 * time.Second)
	if _, err := v.Verify(context.Background(), long); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if n := v.Snapshot().Counters.ReviewTotal; n != 4 {
		t.Fatalf("ReviewTotal = %d, want 4: CacheTTL must cap the entry", n)
	}
}

// A token that is already past its expiry verifies if the API server says so,
// but nothing is cached: the next request asks again.
func TestExpiredTokenIsNotCached(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, nil)
	token := "Bearer " + jwt(t, base.Add(-time.Second), "j")

	for i := 0; i < 2; i++ {
		if _, err := v.Verify(context.Background(), token); err != nil {
			t.Fatalf("Verify() = %v", err)
		}
	}
	if n := v.Snapshot().Counters.ReviewTotal; n != 2 {
		t.Errorf("ReviewTotal = %d, want 2", n)
	}
	if n := v.Snapshot().CacheEntries; n != 0 {
		t.Errorf("CacheEntries = %d, want 0", n)
	}
}

// A token that is not a JWT still verifies: the expiry is only used to
// shorten the entry, so an unreadable one falls back to CacheTTL.
func TestOpaqueTokenUsesCacheTTL(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, nil)

	if _, err := v.Verify(context.Background(), "Bearer opaque-token-value"); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	clk.advance(DefaultCacheTTL - time.Second)
	if _, err := v.Verify(context.Background(), "Bearer opaque-token-value"); err != nil {
		t.Fatalf("Verify() = %v", err)
	}
	if n := v.Snapshot().Counters.ReviewTotal; n != 1 {
		t.Fatalf("ReviewTotal = %d, want 1", n)
	}
}

// ADR-008 D5 check 3 is skipped when the answer carries no node name, and the
// fact is counted (V3). More than one node name is not a usable value either.
func TestNodeNameFromAnswer(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)

	tests := map[string]struct {
		nodes []string
		want  string
	}{
		"one":  {[]string{"master-2"}, "master-2"},
		"none": {nil, ""},
		"two":  {[]string{"master-2", "master-3"}, ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			a.setAnswer(func(tokenReviewSpec) review {
				return review{
					authenticated: true,
					username:      agentAccount,
					audiences:     []string{DefaultAudience},
					nodeNames:     tc.nodes,
				}
			})
			v := newVerifier(t, a, clk, nil, nil)
			id, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), name))
			if err != nil {
				t.Fatalf("Verify() = %v", err)
			}
			if id.NodeName != tc.want {
				t.Fatalf("NodeName = %q, want %q", id.NodeName, tc.want)
			}
			want := uint64(0)
			if tc.want == "" {
				want = 1
			}
			if n := v.Snapshot().Counters.NodeNameMissingTotal; n != want {
				t.Fatalf("NodeNameMissingTotal = %d, want %d", n, want)
			}
		})
	}
}

// AC5: the token is not in the logs, not in the diagnostic snapshot and not
// in a cache key. Only its SHA-256 appears, and only as a prefix.
func TestTokenNeverLeaves(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	logs := &bytes.Buffer{}
	v := newVerifier(t, a, clk, logs, nil)

	const secret = "s3cret-token-payload"
	good := "Bearer " + jwt(t, base.Add(time.Hour), secret)
	if _, err := v.Verify(context.Background(), good); err != nil {
		t.Fatalf("Verify() = %v", err)
	}

	// A refused token takes the logging path.
	a.setAnswer(func(tokenReviewSpec) review { return review{authenticated: false} })
	if _, err := v.Verify(context.Background(), "Bearer "+secret+".refused"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Verify() = %v, want ErrInvalidToken", err)
	}
	// So does an unavailable one.
	a.srv.Close()
	if _, err := v.Verify(context.Background(), "Bearer "+secret+".unavailable"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Verify() = %v, want ErrUnavailable", err)
	}

	if strings.Contains(logs.String(), secret) {
		t.Fatalf("the log holds the token: %s", logs.String())
	}

	snap, err := json.Marshal(v.Snapshot())
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	if strings.Contains(string(snap), secret) {
		t.Fatalf("the snapshot holds the token: %s", snap)
	}

	// The cache key is the hash, which is 64 hex characters and holds nothing
	// of the token itself.
	v.mu.Lock()
	keys := make([]string, 0, len(v.cache))
	for k := range v.cache {
		keys = append(keys, k)
	}
	v.mu.Unlock()
	for _, k := range keys {
		if len(k) != 64 {
			t.Errorf("cache key %q is not a sha256 hex digest", k)
		}
		if strings.Contains(k, secret) {
			t.Errorf("cache key holds the token: %q", k)
		}
	}
}

// The cache is bounded: a flood of distinct tokens must not grow the map
// without end.
func TestCacheIsBounded(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, func(o *Options) { o.MaxCacheEntries = 4 })

	for i := 0; i < 20; i++ {
		if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), fmt.Sprint(i))); err != nil {
			t.Fatalf("Verify() = %v", err)
		}
	}
	if n := v.Snapshot().CacheEntries; n > 4 {
		t.Fatalf("CacheEntries = %d, want at most 4", n)
	}
}

// Many goroutines verifying at once must not race, and the counters must add
// up.
func TestVerifyConcurrent(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	v := newVerifier(t, a, clk, nil, nil)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		for j := 0; j < 8; j++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), fmt.Sprint(i))); err != nil {
					t.Error(err)
				}
			}(i)
		}
	}
	wg.Wait()

	if n := v.Snapshot().Counters.VerifiedTotal; n != 64 {
		t.Fatalf("VerifiedTotal = %d, want 64", n)
	}
}

func TestNewRejectsBadOptions(t *testing.T) {
	tests := map[string]Options{
		"no host":       {Port: "6443"},
		"host is a URL": {Host: "https://api/", Port: "6443"},
		"no port":       {Host: "10.43.0.1"},
		"bad port":      {Host: "10.43.0.1", Port: "https"},
		"port range":    {Host: "10.43.0.1", Port: "70000"},
		"timeout":       {Host: "10.43.0.1", Port: "6443", Timeout: -time.Second},
		"cache ttl":     {Host: "10.43.0.1", Port: "6443", CacheTTL: -time.Second},
		"entries":       {Host: "10.43.0.1", Port: "6443", MaxCacheEntries: -1},
	}
	for name, opts := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := New(opts); err == nil {
				t.Fatalf("New() = nil error, want a problem report")
			}
		})
	}
	v, err := New(Options{Host: "10.43.0.1", Port: "6443"})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	if v.Audience() != DefaultAudience {
		t.Fatalf("Audience() = %q, want %q", v.Audience(), DefaultAudience)
	}
}

// The Hub's own token file is read on every call, because kubelet replaces it
// when the token is rotated (ADR-004 D1).
func TestHubTokenIsRereadEveryCall(t *testing.T) {
	a := newAPIServer(t)
	clk := newClock(base)
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("stale-token"), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	v := newVerifier(t, a, clk, nil, func(o *Options) { o.TokenPath = tokenPath })

	// The fake API server refuses the Hub's stale credential.
	if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "k")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Verify() = %v, want ErrUnavailable", err)
	}
	if err := os.WriteFile(tokenPath, []byte(hubToken), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	if _, err := v.Verify(context.Background(), "Bearer "+jwt(t, base.Add(time.Hour), "k")); err != nil {
		t.Fatalf("after rotation: Verify() = %v", err)
	}
}

func TestReadTokenRefusesBadFiles(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("  \n"), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	if _, err := readToken(empty); err == nil {
		t.Errorf("readToken(empty) = nil error")
	}
	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("abc\x00def"), 0o600); err != nil {
		t.Fatalf("WriteFile() = %v", err)
	}
	if _, err := readToken(bad); err == nil {
		t.Errorf("readToken(bad) = nil error")
	}
	if _, err := readToken(filepath.Join(dir, "missing")); err == nil {
		t.Errorf("readToken(missing) = nil error")
	}
}
