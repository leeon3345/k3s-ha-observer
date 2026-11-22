package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// protectedPaths are the paths that must refuse a request without the token
// (TASK-010 Scope 6): the screen, the whole API, and what is wrapped by
// RequireToken. /healthz and /readyz are deliberately absent: they belong to
// package diag and carry no token because kubelet probes them.
var protectedPaths = []string{
	"/",
	"/app.js",
	"/style.css",
	"/api/v1/summary",
	"/api/v1/nodes",
	"/api/v1/services",
	"/api/v1/incidents",
	"/api/v1/metrics?target=node:master-1",
	"/api/v1/topology",
	"/api/v1/export?since=2026-11-22T00:00:00Z&until=2026-11-22T01:00:00Z",
}

// TestTokenRequired is AC3 "토큰 없음·틀림 → 401, 맞음 → 200" on every
// protected path.
func TestTokenRequired(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for _, p := range protectedPaths {
		t.Run(p, func(t *testing.T) {
			if got := do(handler, http.MethodGet, p, nil).Code; got != http.StatusUnauthorized {
				t.Errorf("no token: status %d, want 401", got)
			}
			if got := do(handler, http.MethodGet, p, bearer("not-the-token-at-all-but-long-enough")).Code; got != http.StatusUnauthorized {
				t.Errorf("wrong token: status %d, want 401", got)
			}
			if got := do(handler, http.MethodGet, p, bearer(testToken[:len(testToken)-1])).Code; got != http.StatusUnauthorized {
				t.Errorf("token missing its last character: status %d, want 401", got)
			}
			if got := do(handler, http.MethodGet, p, bearer(testToken+"x")).Code; got != http.StatusUnauthorized {
				t.Errorf("token with an extra character: status %d, want 401", got)
			}
			if got := do(handler, http.MethodGet, p, bearer(testToken)).Code; got != http.StatusOK {
				t.Errorf("right token: status %d, want 200", got)
			}
		})
	}
}

func TestBearerSchemeAndWhitespace(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for name, hdr := range map[string]string{
		"lower-case scheme": "bearer " + testToken,
		"upper-case scheme": "BEARER " + testToken,
	} {
		if got := do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Authorization": hdr}).Code; got != http.StatusOK {
			t.Errorf("%s: status %d, want 200 (the scheme is case-insensitive, RFC 7235)", name, got)
		}
	}
	for name, hdr := range map[string]string{
		"basic scheme": "Basic " + testToken,
		"no scheme":    testToken,
		"empty bearer": "Bearer ",
	} {
		if got := do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Authorization": hdr}).Code; got != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, got)
		}
	}
}

// TestTokenNotAcceptedInURL: a token in a query string would be written to
// browser history and proxy logs, so it is never read from there.
func TestTokenNotAcceptedInURL(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for _, p := range []string{"/api/v1/summary?token=" + testToken, "/api/v1/summary?access_token=" + testToken, "/?token=" + testToken} {
		if got := do(handler, http.MethodGet, p, nil).Code; got != http.StatusUnauthorized {
			t.Errorf("GET %s: status %d, want 401", p, got)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/login?token="+testToken, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /login with the token in the query: status %d, want 401", rec.Code)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Error("POST /login with the token in the query must not set a cookie")
	}
}

func login(h http.Handler, token string) *httptest.ResponseRecorder {
	form := url.Values{"token": {token}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// A browser submitting the form asks for a page.
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func wantCookieValue(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("dashboard-session"))
	return hex.EncodeToString(m.Sum(nil))
}

// TestLoginCookie covers ADR-009 D5: the cookie is HMAC(token,
// "dashboard-session"), HttpOnly and SameSite=Strict, and carries no Secure
// attribute (the dashboard is plain HTTP).
func TestLoginCookie(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()

	rec := login(handler, testToken)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login: status %d location %q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login set %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Value != wantCookieValue(testToken) {
		t.Errorf("cookie value is not HMAC-SHA256(token, \"dashboard-session\")")
	}
	if strings.Contains(c.Value, testToken) {
		t.Error("cookie value contains the token")
	}
	if !c.HttpOnly {
		t.Error("cookie is not HttpOnly")
	}
	if c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie SameSite = %v, want Strict", c.SameSite)
	}
	if c.Secure {
		t.Error("cookie has Secure; the browser would not send it over plain HTTP (ADR-009 D5)")
	}
	if c.Path != "/" {
		t.Errorf("cookie path %q, want /", c.Path)
	}

	withCookie := map[string]string{"Cookie": c.Name + "=" + c.Value}
	for _, p := range protectedPaths {
		if got := do(handler, http.MethodGet, p, withCookie).Code; got != http.StatusOK {
			t.Errorf("cookie on %s: status %d, want 200", p, got)
		}
	}
}

func TestLoginWrong(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for _, tok := range []string{"", "wrong", strings.Repeat("a", 64), testToken + " extra"} {
		rec := login(handler, tok)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("login with %q: status %d, want 401", tok, rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("login with %q set a cookie", tok)
		}
	}
	// A token pasted with surrounding whitespace or a newline is accepted: it
	// is the same token.
	if rec := login(handler, "  "+testToken+"\n"); rec.Code != http.StatusSeeOther {
		t.Errorf("login with padded token: status %d, want 303", rec.Code)
	}
	// GET /login is not an error page, it goes to the form.
	if rec := do(handler, http.MethodGet, "/login", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("GET /login: status %d, want 303", rec.Code)
	}
	if rec := do(handler, http.MethodPut, "/login", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /login: status %d, want 405", rec.Code)
	}
}

func TestBadCookie(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	good := wantCookieValue(testToken)
	for name, v := range map[string]string{
		"not hex":      "zzzz",
		"empty":        "",
		"wrong key":    wantCookieValue("another-token-of-reasonable-length"),
		"truncated":    good[:len(good)-2],
		"the token":    testToken,
		"uppercase ok": strings.ToUpper(good), // hex is case-insensitive: still the same bytes
	} {
		code := do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Cookie": "observer_session=" + v}).Code
		want := http.StatusUnauthorized
		if name == "uppercase ok" {
			want = http.StatusOK
		}
		if code != want {
			t.Errorf("%s: status %d, want %d", name, code, want)
		}
	}
}

// TestCookieSurvivesHubRecreation is the stateless-cookie requirement behind
// ADR-009 V4: a new Hub reading the same Secret accepts a cookie the old one
// issued, and changing the Secret invalidates it.
func TestCookieSurvivesHubRecreation(t *testing.T) {
	first := newHarness(t, nil)
	rec := login(first.api.Handler(), testToken)
	c := rec.Result().Cookies()[0]
	cookie := map[string]string{"Cookie": c.Name + "=" + c.Value}

	// "Recreate the Hub": a new API value over the same token file, with no
	// state carried over.
	second := New(Options{TokenFile: first.token, Now: first.clock.Now})
	if got := do(second.Handler(), http.MethodGet, "/", cookie).Code; got != http.StatusOK {
		t.Errorf("recreated Hub with the same Secret: status %d, want 200", got)
	}

	// A Hub with a different Secret does not accept it.
	otherPath := writeTokenFile(t, strings.Repeat("b", 64))
	third := New(Options{TokenFile: otherPath, Now: first.clock.Now})
	if got := do(third.Handler(), http.MethodGet, "/", cookie).Code; got != http.StatusUnauthorized {
		t.Errorf("Hub with a different Secret: status %d, want 401", got)
	}
}

// TestFailClosed is AC3 "토큰 파일이 없으면 전부 거부": whatever is wrong with
// the token file, nothing gets in, not even a request that would have matched
// the file's previous content.
func TestFailClosed(t *testing.T) {
	cases := map[string]func(t *testing.T) string{
		"missing":     func(t *testing.T) string { return "/nonexistent/dir/token" },
		"no path":     func(t *testing.T) string { return "" },
		"empty":       func(t *testing.T) string { return writeTokenFile(t, "") },
		"whitespace":  func(t *testing.T) string { return writeTokenFile(t, " \n\t\n") },
		"too short":   func(t *testing.T) string { return writeTokenFile(t, "short") },
		"a directory": func(t *testing.T) string { return t.TempDir() },
		"too large":   func(t *testing.T) string { return writeTokenFile(t, strings.Repeat("a", maxTokenFileBytes+1)) },
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.TokenFile = mk(t) })
			handler := h.api.Handler()
			// The token the tests use is not in the file, but make the point
			// anyway: a Bearer that equals "" or the file content is refused.
			attempts := []map[string]string{nil, bearer(testToken), bearer(""), bearer("short")}
			for _, p := range protectedPaths {
				for _, hdr := range attempts {
					if got := do(handler, http.MethodGet, p, hdr).Code; got != http.StatusUnauthorized {
						t.Fatalf("%s %v: status %d, want 401 (fail closed)", p, hdr, got)
					}
				}
			}
			if rec := login(handler, testToken); rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
				t.Errorf("login with no usable token file: status %d, cookies %d", rec.Code, len(rec.Result().Cookies()))
			}
			if h.api.Stats().TokenUnavailable == 0 {
				t.Error("TokenUnavailable counter did not move")
			}
			if !strings.Contains(h.log.String(), "dashboard token unusable") {
				t.Errorf("no log line saying the token is unusable:\n%s", h.log.String())
			}
		})
	}
}

// TestFailClosedEmptyBearerMatchesEmptyFile is the sharp edge of fail closed:
// with an empty token file, "Authorization: Bearer " (an empty token) would be
// equal to the empty file content if the comparison ran at all.
func TestFailClosedEmptyBearerMatchesEmptyFile(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.TokenFile = writeTokenFile(t, "") })
	if got := do(h.api.Handler(), http.MethodGet, "/api/v1/summary", map[string]string{"Authorization": "Bearer "}).Code; got != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", got)
	}
}

// TestTokenFileReload covers a Secret that appears late and one that is
// rotated: the file is re-read after TokenReload, and an old cookie dies with
// the old token.
func TestTokenFileReload(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.TokenFile = filepathIn(t, "late-token") })
	handler := h.api.Handler()
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(testToken)).Code; got != http.StatusUnauthorized {
		t.Fatalf("before the file exists: status %d, want 401", got)
	}

	path := h.api.tok.path
	if err := os.WriteFile(path, []byte(testToken), 0o600); err != nil {
		t.Fatal(err)
	}
	// Inside the reload interval the earlier refusal still stands: the file is
	// not read on every request.
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(testToken)).Code; got != http.StatusUnauthorized {
		t.Errorf("inside the reload interval: status %d, want 401", got)
	}
	h.clock.Advance(DefaultTokenReload + time.Second)
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(testToken)).Code; got != http.StatusOK {
		t.Fatalf("after the reload interval: status %d, want 200", got)
	}

	rec := login(handler, testToken)
	cookie := map[string]string{"Cookie": "observer_session=" + rec.Result().Cookies()[0].Value}

	// Rotate: the old token and the old cookie stop working, the new token works.
	const rotated = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(path, []byte(rotated), 0o600); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(DefaultTokenReload + time.Second)
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(testToken)).Code; got != http.StatusUnauthorized {
		t.Errorf("old token after rotation: status %d, want 401", got)
	}
	if got := do(handler, http.MethodGet, "/api/v1/summary", cookie).Code; got != http.StatusUnauthorized {
		t.Errorf("old cookie after rotation: status %d, want 401", got)
	}
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(rotated)).Code; got != http.StatusOK {
		t.Errorf("new token after rotation: status %d, want 200", got)
	}

	// Removing the file closes the door again.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(DefaultTokenReload + time.Second)
	if got := do(handler, http.MethodGet, "/api/v1/summary", bearer(rotated)).Code; got != http.StatusUnauthorized {
		t.Errorf("after the file was removed: status %d, want 401", got)
	}
}

func filepathIn(t *testing.T, name string) string { return t.TempDir() + "/" + name }

// TestNoTokenInLogsOrResponses is AC3 "로그에 토큰 값이 없다". It drives every
// kind of failure with a distinctive wrong token, and a success, and checks
// that neither the real token nor any presented token reaches the log or any
// response body.
func TestNoTokenInLogsOrResponses(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	const wrong = "ZZZ-wrong-token-that-must-not-be-logged-ZZZ"

	var bodies []string
	collect := func(rec *httptest.ResponseRecorder) {
		bodies = append(bodies, rec.Body.String())
		for k, v := range rec.Header() {
			bodies = append(bodies, k+": "+strings.Join(v, ","))
		}
	}
	collect(do(handler, http.MethodGet, "/api/v1/summary", bearer(wrong)))
	collect(do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Cookie": "observer_session=" + wrong}))
	collect(do(handler, http.MethodGet, "/api/v1/summary?token="+wrong, nil))
	collect(login(handler, wrong))
	collect(do(handler, http.MethodGet, "/", map[string]string{"Accept": "text/html"}))
	collect(do(handler, http.MethodGet, "/api/v1/summary", bearer(testToken)))
	collect(do(h.api.RequireToken(http.NotFoundHandler()), http.MethodGet, "/diag", bearer(wrong)))

	h.clock.Advance(time.Minute)
	collect(do(handler, http.MethodGet, "/api/v1/summary", bearer(wrong))) // logs once more

	all := h.log.String() + strings.Join(bodies, "\n")
	for _, secret := range []string{testToken, wrong, wantCookieValue(testToken)} {
		if strings.Contains(all, secret) {
			t.Errorf("a secret value reached a log or a response: %q", secret)
		}
	}
	if !strings.Contains(h.log.String(), "dashboard auth failure") {
		t.Errorf("failures were not logged at all:\n%s", h.log.String())
	}
	// The failure log line carries a count and a kind, nothing the client sent.
	if !strings.Contains(h.log.String(), "failures_total=") {
		t.Errorf("the failure log has no count:\n%s", h.log.String())
	}
}

// TestFailureCounting: the counter counts presented-but-wrong credentials,
// separately from requests that presented none (a browser's first visit).
func TestFailureCounting(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	do(handler, http.MethodGet, "/api/v1/summary", nil)
	do(handler, http.MethodGet, "/", map[string]string{"Accept": "text/html"})
	do(handler, http.MethodGet, "/api/v1/summary", bearer("wrong-wrong-wrong-wrong"))
	do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Cookie": "observer_session=00"})
	login(handler, "nope")
	st := h.api.Stats()
	if st.Unauthenticated != 2 || st.AuthFailures != 3 || st.TokenUnavailable != 0 {
		t.Errorf("Stats = %+v, want 2 unauthenticated, 3 failures, 0 unavailable", st)
	}
}

// TestFailureLogIsRateLimited: a client guessing tokens must not fill the log.
func TestFailureLogIsRateLimited(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()
	for i := 0; i < 200; i++ {
		do(handler, http.MethodGet, "/api/v1/summary", bearer("wrong-wrong-wrong-wrong"))
	}
	if n := strings.Count(h.log.String(), "dashboard auth failure"); n != 1 {
		t.Errorf("%d failure log lines for 200 failures inside one interval, want 1", n)
	}
	if got := h.api.Stats().AuthFailures; got != 200 {
		t.Errorf("AuthFailures = %d, want 200: the count must stay exact even when the log is limited", got)
	}
	h.clock.Advance(failLogInterval + time.Second)
	do(handler, http.MethodGet, "/api/v1/summary", bearer("wrong-wrong-wrong-wrong"))
	if n := strings.Count(h.log.String(), "dashboard auth failure"); n != 2 {
		t.Errorf("%d failure log lines after the interval, want 2", n)
	}
}

// TestRequireToken covers the middleware TASK-012 puts around /diag.
func TestRequireToken(t *testing.T) {
	h := newHarness(t, nil)
	reached := 0
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++; _, _ = w.Write([]byte("diag body")) })
	guarded := h.api.RequireToken(inner)

	rec := do(guarded, http.MethodGet, "/diag", nil)
	if rec.Code != http.StatusUnauthorized || reached != 0 {
		t.Fatalf("no token: status %d, handler reached %d times", rec.Code, reached)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("refusal Content-Type %q, want JSON (curl reads /diag)", ct)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Error("401 without WWW-Authenticate")
	}
	// A browser asking for /diag gets JSON too, not the login form.
	if rec := do(guarded, http.MethodGet, "/diag", map[string]string{"Accept": "text/html"}); strings.Contains(rec.Body.String(), "<form") {
		t.Error("RequireToken answered a browser with the login form")
	}
	if rec := do(guarded, http.MethodGet, "/diag", bearer("wrong-wrong-wrong-wrong")); rec.Code != http.StatusUnauthorized || reached != 0 {
		t.Fatalf("wrong token: status %d, handler reached %d", rec.Code, reached)
	}
	if rec := do(guarded, http.MethodGet, "/diag", bearer(testToken)); rec.Code != http.StatusOK || reached != 1 || rec.Body.String() != "diag body" {
		t.Fatalf("right token: status %d, reached %d, body %q", rec.Code, reached, rec.Body.String())
	}
	lr := login(h.api.Handler(), testToken)
	cookie := map[string]string{"Cookie": "observer_session=" + lr.Result().Cookies()[0].Value}
	if rec := do(guarded, http.MethodGet, "/diag", cookie); rec.Code != http.StatusOK {
		t.Errorf("cookie on /diag: status %d, want 200", rec.Code)
	}

	// And it fails closed too.
	closed := New(Options{TokenFile: "/nonexistent/token", Now: h.clock.Now}).RequireToken(inner)
	if rec := do(closed, http.MethodGet, "/diag", bearer(testToken)); rec.Code != http.StatusUnauthorized {
		t.Errorf("RequireToken with no token file: status %d, want 401", rec.Code)
	}
}

// TestHealthPathsAreNotServedHere: /healthz and /readyz are package diag's,
// mounted by TASK-012 beside this handler without the token. The api handler
// must neither serve them nor pretend to.
func TestHealthPathsAreNotServedHere(t *testing.T) {
	h := newHarness(t, nil)
	for _, p := range []string{"/healthz", "/readyz", "/diag"} {
		if got := h.get(p).Code; got != http.StatusNotFound {
			t.Errorf("GET %s with the token: status %d, want 404", p, got)
		}
	}
}

func TestLoginPageForBrowsers(t *testing.T) {
	h := newHarness(t, nil)
	handler := h.api.Handler()

	rec := do(handler, http.MethodGet, "/", map[string]string{"Accept": "text/html,application/xhtml+xml"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<form method="post" action="/login"`) || !strings.Contains(body, `name="token"`) {
		t.Errorf("the 401 page for a browser has no token form:\n%s", body)
	}
	if strings.Contains(body, "<script") {
		t.Error("the login page has a script")
	}
	if strings.Contains(body, "<!--ERROR-->") {
		t.Error("the error marker was left in the page")
	}
	// Only inline CSS is allowed on this page; scripts fall under default-src 'none'.
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "style-src 'unsafe-inline'") || strings.Contains(csp, "script-src") {
		t.Errorf("login page CSP %q", csp)
	}

	// A wrong login shows the message; the first visit does not.
	if strings.Contains(body, "올바르지 않습니다") {
		t.Error("the first visit already shows the wrong-token message")
	}
	bad := login(handler, "wrong")
	if !strings.Contains(bad.Body.String(), "토큰이 올바르지 않습니다.") {
		t.Errorf("a wrong login does not say so:\n%s", bad.Body.String())
	}

	// curl, and any request for an API path, gets JSON even with a browser Accept.
	if rec := do(handler, http.MethodGet, "/", nil); !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("no Accept header: Content-Type %q, want JSON", rec.Header().Get("Content-Type"))
	}
	if rec := do(handler, http.MethodGet, "/api/v1/summary", map[string]string{"Accept": "text/html"}); !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("API path with a browser Accept: Content-Type %q, want JSON", rec.Header().Get("Content-Type"))
	}
}

func TestSecureEqual(t *testing.T) {
	if !secureEqual([]byte("abc"), []byte("abc")) || secureEqual([]byte("abc"), []byte("abd")) ||
		secureEqual([]byte("abc"), []byte("abcd")) || secureEqual([]byte(""), []byte("a")) {
		t.Error("secureEqual gave a wrong answer")
	}
}

func TestReadToken(t *testing.T) {
	tok, reason := readToken(writeTokenFile(t, "  "+testToken+" \r\n"))
	if reason != "" || string(tok) != testToken {
		t.Errorf("readToken = %q, %q; want the trimmed token", tok, reason)
	}
	if _, r := readToken("/nonexistent/token"); r != "file missing" {
		t.Errorf("missing file: reason %q", r)
	}
	if _, r := readToken(writeTokenFile(t, "")); r != "file empty" {
		t.Errorf("empty file: reason %q", r)
	}
	if _, r := readToken(writeTokenFile(t, "0123456789abcde")); r != "token too short" {
		t.Errorf("15-character token: reason %q", r)
	}
	if _, r := readToken(writeTokenFile(t, "0123456789abcdef")); r != "" {
		t.Errorf("16-character token: reason %q, want accepted", r)
	}
}
