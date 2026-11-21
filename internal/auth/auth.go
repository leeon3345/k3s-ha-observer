// Package auth verifies the Pod token an Agent or a collector sends with
// every batch (ADR-008 D5). It answers one question — "whose token is this?" —
// and nothing else: it reads the Authorization header, has the Kubernetes API
// server check the token with a TokenReview, and returns the Identity the
// answer carries. It never looks at the request body, so deciding whether
// that identity may use a given path, and whether its node name matches the
// batch, belongs to the receive path (internal/collector).
//
// The package imports nothing from this module (internal/archtest allow
// list): it is a leaf, so the Agent side cannot reach the Hub's
// authentication state through it, and the TokenReview client here is
// deliberately separate from the one in internal/k8s rather than shared
// across that boundary.
//
// What is kept in memory is a hash, never a token. The cache is keyed by the
// SHA-256 of the bearer token, and the token itself appears in no log line,
// no error and no diagnostic output (ADR-008 D5, Task AC5).
package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Defaults for the TokenReview path (ADR-008 D4·D5).
const (
	// DefaultAudience is the Hub-only audience. A token minted for it is
	// refused by the API server and by kubelet, so a token captured on the
	// collection path cannot be replayed against them (ADR-008 D4).
	DefaultAudience = "observer-hub"
	// DefaultCacheTTL is the "5 minutes" of ADR-008 D5. The effective TTL is
	// the shorter of this and the token's own expiry.
	DefaultCacheTTL = 5 * time.Minute
	// DefaultTimeout bounds one TokenReview call. Past it the call counts as
	// failed and the cache decides, so it is kept well inside the Agent's own
	// request timeout.
	DefaultTimeout = 2 * time.Second
	// DefaultMaxCacheEntries bounds the cache. Three nodes plus the collector
	// hold one token each and kubelet rotates them hourly, so this is far
	// above the working set; it only keeps a flood of distinct tokens from
	// growing the map without bound.
	DefaultMaxCacheEntries = 256

	// DefaultTokenPath and DefaultCAPath are the Hub's own ServiceAccount
	// credentials, used to call the TokenReview API. They are the same files
	// internal/k8s reads; the constants are repeated rather than imported
	// because this package may not import inside the module.
	DefaultTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	DefaultCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// reviewPath is the TokenReview collection. A TokenReview is created, not
// read, so the call is a POST and a success is 201 (200 is accepted too).
const reviewPath = "/apis/authentication.k8s.io/v1/tokenreviews"

// NodeNameExtraKey is where the API server puts the node a ServiceAccount
// token was bound to. ADR-008 D5 check 3 compares it with the batch's
// agent_id, and records the fact when the field is absent: whether this
// cluster's API server fills it is confirmed by V3, not assumed here.
const NodeNameExtraKey = "authentication.kubernetes.io/node-name"

// maxTokenBytes bounds the Hub's own token file read. A projected
// ServiceAccount token is about one kilobyte.
const maxTokenBytes = 1 << 16

// MaxTokenLen bounds the bearer token this package will hash and send on. A
// projected token is about a kilobyte; anything far past that is refused
// without a call, so an unauthenticated sender cannot make the Hub forward
// megabytes to the API server under its own credentials.
const MaxTokenLen = 8 << 10

// maxReviewBytes bounds the TokenReview response that is decoded.
const maxReviewBytes = 1 << 20

// Verification failures. The receive path maps them to status codes:
// ErrNoToken and ErrInvalidToken are 401, ErrUnavailable is 503. A token that
// verifies but belongs to the wrong account is not an error here at all — it
// is an Identity the caller refuses (ADR-008 D5).
var (
	// ErrNoToken means the request carried no usable Authorization: Bearer
	// header.
	ErrNoToken = errors.New("auth: no bearer token")
	// ErrInvalidToken means the API server did not accept the token, or
	// accepted it for other audiences than this Hub's.
	ErrInvalidToken = errors.New("auth: token not accepted")
	// ErrUnavailable means the TokenReview call itself produced no answer and
	// no valid cache entry could stand in for it. ADR-008 D5 requires a
	// retryable refusal here: a token is never accepted unverified.
	ErrUnavailable = errors.New("auth: token verification unavailable")
)

// Identity is what a verified token says about its sender.
//
// NodeName is empty when the TokenReview answer carried no node name. That is
// not a failure: ADR-008 D5 skips the node check in that case and has the Hub
// record it (V3).
type Identity struct {
	// ServiceAccount is the authenticated user name, for example
	// "system:serviceaccount:observer-system:agent".
	ServiceAccount string
	// NodeName is the node the token was bound to, or "".
	NodeName string
}

// Options configures a Verifier.
type Options struct {
	// Host and Port are the API server address, taken from
	// KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT by the caller
	// rather than from a DNS name, so a CoreDNS failure does not stop
	// verification (ADR-004 D1, the same reason internal/k8s does it).
	// Both are required.
	Host string
	Port string
	// TokenPath is the Hub's own ServiceAccount token, re-read on every call
	// because kubelet rotates it. Defaults to DefaultTokenPath.
	TokenPath string
	// CAPath is the CA bundle the API server's certificate is verified
	// against. There is deliberately no option to skip verification.
	// Defaults to DefaultCAPath.
	CAPath string
	// Audience is the audience a token must have been minted for. Defaults
	// to DefaultAudience.
	Audience string
	// Timeout bounds one TokenReview call. Defaults to DefaultTimeout.
	Timeout time.Duration
	// CacheTTL is the longest a verification result is reused. The entry also
	// expires at the token's own expiry, whichever comes first (ADR-008 D5).
	// Defaults to DefaultCacheTTL.
	CacheTTL time.Duration
	// MaxCacheEntries bounds the cache. Defaults to DefaultMaxCacheEntries.
	MaxCacheEntries int
	// Now defaults to time.Now.
	Now func() time.Time
	// Logger defaults to a discarding logger.
	Logger *slog.Logger
}

// Counters are the authentication counters shown on GET /diag. None of them
// names a token or an agent: a count of refusals is all this level knows.
type Counters struct {
	// VerifiedTotal counts requests that produced an Identity, cache hits
	// included. CacheHitTotal counts how many of those needed no call, and
	// ReviewTotal counts the TokenReview calls actually made.
	VerifiedTotal uint64 `json:"verified_total"`
	CacheHitTotal uint64 `json:"cache_hit_total"`
	ReviewTotal   uint64 `json:"review_total"`
	// NoTokenTotal and InvalidTotal are the two 401 causes.
	NoTokenTotal uint64 `json:"no_token_total"`
	InvalidTotal uint64 `json:"invalid_total"`
	// UnavailableTotal counts the verification-unavailable answers, which is
	// what ADR-005 D1's guard watches.
	UnavailableTotal uint64 `json:"unavailable_total"`
	// NodeNameMissingTotal counts TokenReview answers that carried no node
	// name, so the ADR-008 D5 check 3 was skipped (V3 records this).
	NodeNameMissingTotal uint64 `json:"node_name_missing_total"`
}

// Snapshot is the authentication state the Hub reports and the detection
// engine reads.
type Snapshot struct {
	Audience     string   `json:"audience"`
	CacheEntries int      `json:"cache_entries"`
	Counters     Counters `json:"counters"`
	// FirstSuccessAt is when a TokenReview call first succeeded, and
	// LastUnavailableAt when verification was last unavailable. ADR-005 D1
	// ends the restart grace period 15s after the first success and holds new
	// Suspected/Unreachable verdicts for 15s after the last unavailable
	// answer. Both are nil until they happen.
	//
	// Only a failed TokenReview sets LastUnavailableAt. A 503 from shutdown
	// or from a saturated table never reaches this package, which is what
	// keeps those out of the guard (ADR-005 D1, Task AC4).
	FirstSuccessAt    *time.Time `json:"first_success_at,omitempty"`
	LastUnavailableAt *time.Time `json:"last_unavailable_at,omitempty"`
}

// entry is one cached verification. The key is the token hash; the token
// itself is not stored.
type entry struct {
	identity  Identity
	expiresAt time.Time
}

// Verifier verifies bearer tokens against the TokenReview API and caches the
// results. It is safe to use from many request goroutines.
type Verifier struct {
	opts Options
	host string
	log  *slog.Logger

	// clientMu guards the lazily built HTTPS client: the CA file may not be
	// readable at start-up and that must not stop the Hub from starting
	// (ADR-004 D4 takes the same line for the K8s cache).
	clientMu sync.Mutex
	client   *http.Client

	mu       sync.Mutex
	cache    map[string]entry
	counters Counters
	first    time.Time
	lastBad  time.Time
}

// New validates the options and builds a Verifier. It reads no file and opens
// no connection, so a missing CA file is reported on the first verification
// rather than at start-up.
func New(opts Options) (*Verifier, error) {
	if opts.TokenPath == "" {
		opts.TokenPath = DefaultTokenPath
	}
	if opts.CAPath == "" {
		opts.CAPath = DefaultCAPath
	}
	if opts.Audience == "" {
		opts.Audience = DefaultAudience
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.CacheTTL == 0 {
		opts.CacheTTL = DefaultCacheTTL
	}
	if opts.MaxCacheEntries == 0 {
		opts.MaxCacheEntries = DefaultMaxCacheEntries
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}

	var problems []string
	if opts.Host == "" {
		problems = append(problems, "Host is required")
	} else if strings.ContainsAny(opts.Host, "/?# \t") {
		problems = append(problems, "Host must be a host, not a URL")
	}
	port, err := strconv.Atoi(opts.Port)
	if opts.Port == "" {
		problems = append(problems, "Port is required")
	} else if err != nil || port < 1 || port > 65535 {
		problems = append(problems, "Port must be a number between 1 and 65535")
	}
	if opts.Timeout <= 0 {
		problems = append(problems, "Timeout must be positive")
	}
	if opts.CacheTTL <= 0 {
		problems = append(problems, "CacheTTL must be positive")
	}
	if opts.MaxCacheEntries <= 0 {
		problems = append(problems, "MaxCacheEntries must be positive")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("auth: %s", strings.Join(problems, "; "))
	}

	return &Verifier{
		opts:  opts,
		host:  net.JoinHostPort(opts.Host, opts.Port),
		log:   opts.Logger.With("component", "auth"),
		cache: make(map[string]entry),
	}, nil
}

// Audience returns the audience a token must carry.
func (v *Verifier) Audience() string { return v.opts.Audience }

// Verify checks the value of an Authorization header and returns what the
// token says about its sender.
//
// The order is the one ADR-008 D5 lays out: the header must carry a bearer
// token, a valid cache entry answers without a call, otherwise the API server
// decides. A call that produces no answer ends in ErrUnavailable rather than
// in an accepted request.
func (v *Verifier) Verify(ctx context.Context, authorization string) (Identity, error) {
	token, ok := bearerToken(authorization)
	if !ok {
		v.bump(func(c *Counters) { c.NoTokenTotal++ })
		return Identity{}, ErrNoToken
	}
	if !usableToken(token) {
		// Refused without a call: a token that is not a bounded run of
		// printable, space-free bytes is not something the API server minted,
		// and forwarding it would put an arbitrary payload into a request the
		// Hub makes with its own credentials.
		v.bump(func(c *Counters) { c.InvalidTotal++ })
		return Identity{}, ErrInvalidToken
	}

	sum := sha256.Sum256([]byte(token))
	key := hex.EncodeToString(sum[:])

	if id, ok := v.fromCache(key, v.opts.Now()); ok {
		v.bump(func(c *Counters) {
			c.VerifiedTotal++
			c.CacheHitTotal++
		})
		return id, nil
	}

	id, ttl, err := v.review(ctx, token)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			v.bump(func(c *Counters) { c.InvalidTotal++ })
			// The hash prefix is enough to tell two refused tokens apart in a
			// log without carrying the token itself.
			v.log.Warn("token refused", "token_sha256_prefix", key[:12], "reason", err.Error())
			return Identity{}, err
		}
		v.markUnavailable(v.opts.Now())
		v.log.Warn("token verification unavailable", "error", err.Error())
		return Identity{}, ErrUnavailable
	}

	v.store(key, id, ttl, v.opts.Now())
	return id, nil
}

// Snapshot returns the authentication state for GET /diag and for the
// detection engine.
func (v *Verifier) Snapshot() Snapshot {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := Snapshot{
		Audience:     v.opts.Audience,
		CacheEntries: len(v.cache),
		Counters:     v.counters,
	}
	if !v.first.IsZero() {
		t := v.first.UTC()
		s.FirstSuccessAt = &t
	}
	if !v.lastBad.IsZero() {
		t := v.lastBad.UTC()
		s.LastUnavailableAt = &t
	}
	return s
}

// fromCache returns a cached identity if the entry has not expired.
func (v *Verifier) fromCache(key string, now time.Time) (Identity, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	e, ok := v.cache[key]
	if !ok {
		return Identity{}, false
	}
	if !now.Before(e.expiresAt) {
		delete(v.cache, key)
		return Identity{}, false
	}
	return e.identity, true
}

// store records a successful verification and the first-success time.
//
// ttl is the token's own remaining lifetime, or 0 when it could not be read.
// The entry lives for the shorter of CacheTTL and ttl (ADR-008 D5).
func (v *Verifier) store(key string, id Identity, ttl time.Duration, now time.Time) {
	keep := v.opts.CacheTTL
	if ttl != 0 && ttl < keep {
		keep = ttl
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.counters.VerifiedTotal++
	if v.first.IsZero() {
		v.first = now
	}
	if id.NodeName == "" {
		v.counters.NodeNameMissingTotal++
	}
	if keep <= 0 {
		// The token is already at or past its own expiry. It verified, so the
		// request is answered, but nothing is cached.
		return
	}
	if len(v.cache) >= v.opts.MaxCacheEntries {
		v.evictLocked(now)
	}
	if len(v.cache) >= v.opts.MaxCacheEntries {
		// Still full of live entries: the result is simply not cached, which
		// costs a call next time and keeps the map bounded.
		return
	}
	v.cache[key] = entry{identity: id, expiresAt: now.Add(keep)}
}

// evictLocked drops expired entries, and if none had expired, the entry that
// expires first.
func (v *Verifier) evictLocked(now time.Time) {
	for k, e := range v.cache {
		if !now.Before(e.expiresAt) {
			delete(v.cache, k)
		}
	}
	if len(v.cache) < v.opts.MaxCacheEntries {
		return
	}
	victim, soonest := "", time.Time{}
	for k, e := range v.cache {
		if victim == "" || e.expiresAt.Before(soonest) {
			victim, soonest = k, e.expiresAt
		}
	}
	if victim != "" {
		delete(v.cache, victim)
	}
}

func (v *Verifier) markUnavailable(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.counters.UnavailableTotal++
	v.lastBad = now
}

func (v *Verifier) bump(f func(*Counters)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	f(&v.counters)
}

// tokenReview is the request and response body of the TokenReview API. Only
// the fields this check reads are declared; the rest of the object is ignored
// on decode.
type tokenReview struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Spec       tokenReviewSpec   `json:"spec"`
	Status     tokenReviewStatus `json:"status"`
}

type tokenReviewSpec struct {
	Token     string   `json:"token"`
	Audiences []string `json:"audiences,omitempty"`
}

type tokenReviewStatus struct {
	Authenticated bool            `json:"authenticated"`
	User          tokenReviewUser `json:"user"`
	// Audiences are the audiences the token is valid for, out of the ones
	// asked for. An answer that does not name this Hub's audience is refused:
	// that is ADR-008 D5 check 1.
	Audiences []string `json:"audiences"`
	Error     string   `json:"error"`
}

type tokenReviewUser struct {
	Username string `json:"username"`
	UID      string `json:"uid"`
	// Extra carries the node name under NodeNameExtraKey.
	Extra map[string][]string `json:"extra"`
}

// review makes one TokenReview call and reads the answer.
//
// It returns ErrInvalidToken when the API server answered and refused the
// token, and any other error when there was no usable answer at all — the
// caller turns the second kind into ErrUnavailable, never into an acceptance.
//
// The returned duration is the token's own remaining lifetime, or 0 when the
// expiry could not be read.
func (v *Verifier) review(ctx context.Context, token string) (Identity, time.Duration, error) {
	client, err := v.httpClient()
	if err != nil {
		return Identity{}, 0, err
	}
	hubToken, err := readToken(v.opts.TokenPath)
	if err != nil {
		return Identity{}, 0, err
	}

	body, err := json.Marshal(tokenReview{
		APIVersion: "authentication.k8s.io/v1",
		Kind:       "TokenReview",
		Spec: tokenReviewSpec{
			Token:     token,
			Audiences: []string{v.opts.Audience},
		},
	})
	if err != nil {
		return Identity{}, 0, fmt.Errorf("build tokenreview request: %v", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, v.opts.Timeout)
	defer cancel()
	u := &url.URL{Scheme: "https", Host: v.host, Path: reviewPath}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return Identity{}, 0, fmt.Errorf("build tokenreview request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+hubToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	v.bump(func(c *Counters) { c.ReviewTotal++ })

	resp, err := client.Do(req)
	if err != nil {
		// The URL error repeats the request URL, which holds no secret, but
		// it is unwrapped so the message stays short.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return Identity{}, 0, fmt.Errorf("tokenreview: %v", urlErr.Err)
		}
		return Identity{}, 0, fmt.Errorf("tokenreview: %v", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
	}()

	// A create answers 201; 200 is accepted as well. Anything else is the
	// Hub's own problem (its RBAC, its token, the API server) and must not be
	// read as a verdict on the Agent's token.
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Identity{}, 0, fmt.Errorf("tokenreview: API server returned %d", resp.StatusCode)
	}

	var out tokenReview
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxReviewBytes))
	if err := dec.Decode(&out); err != nil {
		// The body is not echoed: it is the answer to a request that carried
		// a token.
		return Identity{}, 0, errors.New("tokenreview: decode response")
	}

	st := out.Status
	if !st.Authenticated {
		return Identity{}, 0, fmt.Errorf("%w: not authenticated", ErrInvalidToken)
	}
	if st.Error != "" {
		// The API server's own text is not echoed; it may quote the token.
		return Identity{}, 0, fmt.Errorf("%w: review reported an error", ErrInvalidToken)
	}
	if !contains(st.Audiences, v.opts.Audience) {
		// Authenticated, but not for this Hub. A token minted for the API
		// server must not open the collection path (ADR-008 D4).
		return Identity{}, 0, fmt.Errorf("%w: audience mismatch", ErrInvalidToken)
	}
	if st.User.Username == "" {
		return Identity{}, 0, fmt.Errorf("%w: answer named no user", ErrInvalidToken)
	}

	id := Identity{
		ServiceAccount: st.User.Username,
		NodeName:       nodeName(st.User.Extra),
	}
	return id, tokenLifetime(token, v.opts.Now()), nil
}

// httpClient returns the HTTPS client, building it on first use.
func (v *Verifier) httpClient() (*http.Client, error) {
	v.clientMu.Lock()
	defer v.clientMu.Unlock()
	if v.client != nil {
		return v.client, nil
	}
	pem, err := os.ReadFile(v.opts.CAPath)
	if err != nil {
		return nil, fmt.Errorf("read API server CA: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("API server CA file holds no certificate")
	}
	v.client = newHTTPClient(pool, v.opts.Timeout)
	return v.client, nil
}

// newHTTPClient builds the client used for every TokenReview call.
func newHTTPClient(pool *x509.CertPool, timeout time.Duration) *http.Client {
	transport := &http.Transport{
		// No proxy: the API server is inside the cluster, and an environment
		// proxy would send both tokens to a third party.
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout: timeout,
		MaxIdleConns:        2,
		MaxIdleConnsPerHost: 2,
		// Shorter than the default 90s: an API server that goes away must not
		// leave an idle connection for the next call to wait on
		// (ADR-004 Consequences).
		IdleConnTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			// Following a redirect would send both tokens to whatever host
			// the response named.
			return errors.New("API server redirect refused")
		},
	}
}

// readToken reads the Hub's own ServiceAccount token. It is re-read on every
// call because kubelet replaces the file when the token is rotated
// (ADR-004 D1). The value never appears in an error.
func readToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTokenBytes))
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("service account token file is empty")
	}
	if !usableToken(token) {
		return "", errors.New("service account token holds an unexpected byte")
	}
	return token, nil
}

// bearerToken pulls the token out of an Authorization header value. The
// scheme is matched without regard to case, as RFC 7235 requires.
func bearerToken(header string) (string, bool) {
	const scheme = "bearer "
	if len(header) <= len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return "", false
	}
	token := strings.TrimSpace(header[len(scheme):])
	if token == "" {
		return "", false
	}
	return token, true
}

// usableToken reports whether s is a bounded run of printable, space-free
// ASCII: what a JWT is, and what can go into an HTTP header unescaped.
func usableToken(s string) bool {
	if s == "" || len(s) > MaxTokenLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// nodeName reads the node name out of the TokenReview answer's extra fields.
// It returns "" when the field is absent, which ADR-008 D5 treats as "skip
// the node check and record it" rather than as a failure.
func nodeName(extra map[string][]string) string {
	values := extra[NodeNameExtraKey]
	if len(values) != 1 {
		// More than one node name is not a value this check can use: the
		// comparison would have to pick one, and nothing says which.
		return ""
	}
	return values[0]
}

// tokenLifetime reads the exp claim of a JWT and returns how long the token
// still has. It returns 0 when the claim cannot be read.
//
// The signature is deliberately not checked: the API server has already done
// that, and the only use of this value is to shorten the cache entry. A token
// claiming a later expiry than it has gains nothing, because CacheTTL still
// caps the entry (ADR-008 D5).
func tokenLifetime(token string, now time.Time) time.Duration {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return 0
	}
	d := time.Unix(claims.Exp, 0).Sub(now)
	if d == 0 {
		// Zero means "could not be read" to the caller, so an exp exactly at
		// now is reported as the smallest expired value instead.
		return -1
	}
	return d
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
