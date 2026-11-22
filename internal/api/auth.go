package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The read-only dashboard token (ADR-009 D5, TASK-010 Scope 6).
//
// A browser enters the token once and receives a stateless cookie whose value
// is HMAC-SHA256(token, "dashboard-session"). The Hub keeps no session, so a
// replacement Hub that reads the same Secret accepts the same cookie (ADR-009
// V4, E5-H), and changing the token invalidates every cookie at once. curl
// sends the token itself as "Authorization: Bearer <token>".
//
// The token reaches the Hub as a mounted Secret file. It is never written to a
// log, an error or a response, and it is never accepted in a URL.

const (
	// cookieName and cookieMessage fix the cookie format. Changing either
	// signs every browser out, so they are constants rather than options.
	cookieName    = "observer_session"
	cookieMessage = "dashboard-session"

	// minTokenLen is the shortest token the api accepts. scripts/create-secrets.sh
	// writes 64 hex characters (32 random bytes, ADR-009 D5); a file that is
	// empty or a few characters long is a placeholder, and serving the dashboard
	// behind it would be serving it behind a guessable password.
	minTokenLen = 16
	// maxTokenFileBytes bounds the file read. A Secret that large is a mistake.
	maxTokenFileBytes = 4096
	// maxLoginBody bounds the login form.
	maxLoginBody = 4096

	// failLogInterval spaces the auth failure log lines: a client guessing
	// tokens must not be able to fill the Hub's log.
	failLogInterval = 10 * time.Second

	// DefaultTokenReload is how long a token file read is reused before the
	// file is read again. The wait only matters when the Secret changes or
	// appears late; ADR-009 D5 still says to restart the Hub after a rotation.
	DefaultTokenReload = 5 * time.Second
)

//go:embed static/login.html
var loginPage []byte

// Stats are the api's own counters, for the /diag "counters" member that
// TASK-012 builds. None of them carries a credential.
type Stats struct {
	// AuthFailures counts requests that presented a credential that did not
	// match: a wrong bearer token, a wrong or stale cookie, a wrong login.
	AuthFailures uint64 `json:"auth_failures"`
	// Unauthenticated counts requests that presented no credential at all,
	// which is what the first visit of a browser looks like.
	Unauthenticated uint64 `json:"unauthenticated"`
	// TokenUnavailable counts requests refused because the token file could
	// not be used (fail closed).
	TokenUnavailable uint64 `json:"token_unavailable"`
}

// tokenSource reads the token file, reuses the result for a short while and
// derives the cookie value. An unusable file leaves it with no token, and a
// caller treats "no token" as "refuse everything".
type tokenSource struct {
	path string
	ttl  time.Duration
	now  func() time.Time
	log  *slog.Logger

	mu     sync.Mutex
	loaded bool
	at     time.Time
	token  []byte
	cookie []byte
	// reason is why the last load failed, "" while it works. It is kept only
	// to log a change of state once instead of on every request.
	reason string
}

// get returns the current token and its cookie value, or nil, nil when the
// token cannot be used.
func (s *tokenSource) get() (token, cookie []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.loaded && now.Sub(s.at) < s.ttl {
		return s.token, s.cookie
	}
	s.loaded = true
	s.at = now

	tok, reason := readToken(s.path)
	if reason != "" {
		if reason != s.reason {
			s.log.Error("dashboard token unusable, refusing all requests",
				"path", s.path, "reason", reason)
		}
		s.reason = reason
		s.token, s.cookie = nil, nil
		return nil, nil
	}
	if s.reason != "" || s.token == nil {
		s.log.Info("dashboard token loaded", "path", s.path)
	}
	s.reason = ""
	if !bytes.Equal(tok, s.token) {
		s.token = tok
		s.cookie = cookieValue(tok)
	}
	return s.token, s.cookie
}

// readToken reads and checks the token file. It returns the token, or a short
// reason that never contains file content.
func readToken(path string) (token []byte, reason string) {
	if path == "" {
		return nil, "no token file configured"
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "file missing"
		}
		return nil, "file unreadable"
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFileBytes+1))
	if err != nil {
		return nil, "file unreadable"
	}
	if len(b) > maxTokenFileBytes {
		return nil, "file too large"
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, "file empty"
	}
	if len(b) < minTokenLen {
		return nil, "token too short"
	}
	return b, ""
}

// cookieValue is HMAC-SHA256(token, "dashboard-session") (ADR-009 D5).
func cookieValue(token []byte) []byte {
	m := hmac.New(sha256.New, token)
	m.Write([]byte(cookieMessage))
	return m.Sum(nil)
}

// secureEqual compares two secrets in constant time. Both sides are hashed
// first so the comparison does not depend on their lengths either.
func secureEqual(a, b []byte) bool {
	ha := sha256.Sum256(a)
	hb := sha256.Sum256(b)
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// credential is what a request presented.
type credential int

const (
	// credNone: nothing presented.
	credNone credential = iota
	// credBad: something presented and none of it matched.
	credBad
	// credOK: a valid bearer token or cookie.
	credOK
	// credNoToken: the Hub has no usable token, so nothing can match.
	credNoToken
)

// check classifies the credentials on r. A valid bearer token or a valid
// cookie is enough; when both are present either may be the valid one.
func (a *API) check(r *http.Request) credential {
	token, cookie := a.tok.get()
	if token == nil {
		return credNoToken
	}
	presented := false

	if h := r.Header.Get("Authorization"); h != "" {
		presented = true
		if scheme, rest, ok := strings.Cut(h, " "); ok && strings.EqualFold(scheme, "Bearer") {
			if secureEqual([]byte(strings.TrimSpace(rest)), token) {
				return credOK
			}
		}
	}
	if c, err := r.Cookie(cookieName); err == nil {
		presented = true
		if got, err := hex.DecodeString(c.Value); err == nil && hmac.Equal(got, cookie) {
			return credOK
		}
	}
	if presented {
		return credBad
	}
	return credNone
}

// authorize is the shared gate. It returns true when the request may go on,
// and otherwise has already written the refusal.
func (a *API) authorize(w http.ResponseWriter, r *http.Request, html bool) bool {
	switch a.check(r) {
	case credOK:
		return true
	case credBad:
		a.recordFailure("bad_credential")
	case credNoToken:
		a.stats.tokenUnavailable.Add(1)
	default:
		a.stats.unauthenticated.Add(1)
	}
	a.deny(w, r, html, false)
	return false
}

// recordFailure counts a failed attempt and logs it, at most once per
// failLogInterval. The log line carries the running count and the kind of
// failure, nothing the client sent (ADR-009 D5 "실패는 횟수만 기록").
func (a *API) recordFailure(kind string) {
	n := a.stats.authFailures.Add(1)
	now := a.o.Now().UnixNano()
	last := a.lastFailLog.Load()
	if now-last < int64(failLogInterval) || !a.lastFailLog.CompareAndSwap(last, now) {
		return
	}
	a.o.Logger.Warn("dashboard auth failure", "kind", kind, "failures_total", n)
}

// deny writes the 401. A browser asking for a page, or submitting the token
// form, gets the form again; every other client, and every API path, gets JSON.
func (a *API) deny(w http.ResponseWriter, r *http.Request, html, badLogin bool) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if html && acceptsHTML(r) && (read || r.URL.Path == "/login") {
		writeLoginPage(w, badLogin)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="observer"`)
	writeError(w, http.StatusUnauthorized, "unauthorized")
}

// acceptsHTML reports whether the client asked for a page: a browser does, curl
// does not, and an API path is never answered with a page.
func acceptsHTML(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// login handles the token form: POST /login with a "token" field. It is the
// one path that needs no credential, and it grants the stateless cookie.
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	token, cookie := a.tok.get()
	if token == nil {
		a.stats.tokenUnavailable.Add(1)
		a.deny(w, r, true, false)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "bad form")
		return
	}
	// PostForm, not Form: a token in the query string would end up in the
	// URL, the browser history and proxies' logs.
	got := strings.TrimSpace(r.PostForm.Get("token"))
	if !secureEqual([]byte(got), token) {
		a.recordFailure("bad_login")
		a.deny(w, r, true, true)
		return
	}
	// HttpOnly keeps the value from scripts and SameSite=Strict from other
	// sites. Secure is deliberately absent: the dashboard is plain HTTP on the
	// host-only network, and a browser does not send a Secure cookie over
	// HTTP (ADR-009 D5).
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    hex.EncodeToString(cookie),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// loginBadMarker is the placeholder in login.html for the failure message.
// The replacement is one of two fixed strings, never request data.
var loginBadMarker = []byte("<!--ERROR-->")

func writeLoginPage(w http.ResponseWriter, bad bool) {
	msg := []byte("")
	if bad {
		msg = []byte(`<p class="err" role="alert">토큰이 올바르지 않습니다.</p>`)
	}
	body := bytes.Replace(loginPage, loginBadMarker, msg, 1)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// The form needs inline CSS and nothing else: no script, no image, no
	// connection. This overrides the stricter default set for the dashboard.
	h.Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write(body)
}

// RequireToken wraps h so it is reached only with a valid token. TASK-012
// uses it for /diag, which shares a port with the unauthenticated /healthz and
// /readyz that kubelet probes (TASK-010 Scope 6). A refusal is always JSON:
// /diag is read by curl.
func (a *API) RequireToken(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if !a.authorize(w, r, false) {
			return
		}
		h.ServeHTTP(w, r)
	})
}

// counters are the atomic counters behind Stats.
type counters struct {
	authFailures     atomic.Uint64
	unauthenticated  atomic.Uint64
	tokenUnavailable atomic.Uint64
}

// Stats returns the api's counters.
func (a *API) Stats() Stats {
	return Stats{
		AuthFailures:     a.stats.authFailures.Load(),
		Unauthenticated:  a.stats.unauthenticated.Load(),
		TokenUnavailable: a.stats.tokenUnavailable.Load(),
	}
}
