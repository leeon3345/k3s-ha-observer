package api

import (
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// knownStatic is every file that may sit in static/. A file not listed here
// fails TestStaticFileSet: adding a vendored chart or graph library, a font or
// an image has to be a decision somebody makes in this list, not something that
// slips in (ADR-009 D1·D2, V9 "라이브러리 없음").
var knownStatic = map[string]bool{
	"index.html":   true,
	"login.html":   true,
	"app.js":       true,
	"style.css":    true,
	"mock.js":      true,
	"mock-data.js": true,
}

// maxStaticBytes is far above these hand-written files and far below any chart
// library, so a vendored bundle cannot hide under a plain file name.
const maxStaticBytes = 96 << 10

func staticFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(staticFS, p)
		if err != nil {
			return err
		}
		out[strings.TrimPrefix(p, "static/")] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no embedded static files")
	}
	return out
}

func TestStaticFileSet(t *testing.T) {
	files := staticFiles(t)
	for name, body := range files {
		if !knownStatic[name] {
			t.Errorf("unexpected static file %q: a library, font or image needs a deliberate entry in knownStatic", name)
		}
		if len(body) > maxStaticBytes {
			t.Errorf("%s is %d bytes, over %d: a vendored bundle?", name, len(body), maxStaticBytes)
		}
	}
	for name := range knownStatic {
		if _, ok := files[name]; !ok {
			t.Errorf("known static file %q is missing", name)
		}
	}
}

// allowedURLs are strings that look like URLs but are never requested: an XML
// namespace name is an identifier, not an address.
var allowedURLs = map[string]bool{"http://www.w3.org/2000/svg": true}

var (
	urlRe       = regexp.MustCompile(`https?://[^\s'"<>)\\]+`)
	protoRelRe  = regexp.MustCompile(`(?i)(?:src|href|action)\s*=\s*["']?\s*//|url\(\s*["']?\s*//|@import`)
	tagAttrRe   = regexp.MustCompile(`(?is)<(script|link|img|iframe|object|embed|source|video|audio|form|base|meta)\b([^>]*)>`)
	attrValueRe = regexp.MustCompile(`(?is)\b(src|href|action|content)\s*=\s*["']?([^"'\s>]+)`)
	inlineOnRe  = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
)

// TestNoExternalReferences is AC4: no file refers to anything outside this
// origin, so the dashboard works with no internet (ADR-009 D1) and a CDN can
// neither be a dependency nor a place the page sends the operator's browser.
func TestNoExternalReferences(t *testing.T) {
	for name, body := range staticFiles(t) {
		for _, u := range urlRe.FindAllString(body, -1) {
			if !allowedURLs[u] {
				t.Errorf("%s refers to %s", name, u)
			}
		}
		if loc := protoRelRe.FindString(body); loc != "" {
			t.Errorf("%s has a protocol-relative reference or @import: %q", name, loc)
		}
		for _, bad := range []string{"cdn.", "unpkg", "jsdelivr", "cdnjs", "googleapis", "gstatic", "cloudflare"} {
			if strings.Contains(strings.ToLower(body), bad) {
				t.Errorf("%s mentions %q", name, bad)
			}
		}
	}
}

// TestHTMLUsesOnlyThisOrigin looks at each element that can load something.
func TestHTMLUsesOnlyThisOrigin(t *testing.T) {
	files := staticFiles(t)
	served := map[string]bool{}
	for p := range assets {
		served[strings.TrimPrefix(p, "/")] = true
	}
	for _, name := range []string{"index.html", "login.html"} {
		body := files[name]
		for _, m := range tagAttrRe.FindAllStringSubmatch(body, -1) {
			tag, attrs := strings.ToLower(m[1]), m[2]
			if tag == "script" && !strings.Contains(strings.ToLower(attrs), "src=") {
				t.Errorf("%s has an inline <script>: the content security policy would block it, and it would be code outside the reviewed files", name)
			}
			if tag == "meta" {
				continue
			}
			for _, a := range attrValueRe.FindAllStringSubmatch(attrs, -1) {
				attr, v := strings.ToLower(a[1]), a[2]
				if attr == "content" {
					continue
				}
				if strings.HasPrefix(v, "http") || strings.HasPrefix(v, "//") || strings.HasPrefix(strings.ToLower(v), "javascript:") {
					t.Errorf("%s: <%s %s=%q> leaves this origin", name, tag, attr, v)
				}
				if tag != "form" && !served[v] && !strings.HasPrefix(v, "data:") {
					t.Errorf("%s: <%s %s=%q> is not a file the handler serves", name, tag, attr, v)
				}
			}
		}
		if inlineOnRe.MatchString(body) {
			t.Errorf("%s has an inline event handler attribute", name)
		}
	}
	// The dashboard page uses no inline style either: the policy allows only
	// style sheets from this origin, so an inline style would silently not apply.
	if strings.Contains(strings.ToLower(files["index.html"]), "<style") || regexp.MustCompile(`(?i)\sstyle\s*=`).MatchString(files["index.html"]) {
		t.Error("index.html has inline style")
	}
	if strings.Contains(strings.ToLower(files["login.html"]), "<link") {
		t.Error("login.html loads a style sheet; it must stand alone because it is shown before the token is accepted")
	}
}

// TestScriptsDoNotBuildMarkup: the page writes server data with textContent
// and text nodes only. innerHTML and its relatives would turn a pod name or an
// evidence line into markup.
func TestScriptsDoNotBuildMarkup(t *testing.T) {
	files := staticFiles(t)
	for _, name := range []string{"app.js", "mock.js"} {
		body := files[name]
		for _, bad := range []string{
			"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "createContextualFragment",
			"eval(", "new Function", "setTimeout(\"", "setTimeout('", "setInterval(\"", "setInterval('",
			"WebSocket", "EventSource", "sendBeacon", "importScripts", "XMLHttpRequest", "import(",
			"localStorage", "sessionStorage", "document.cookie",
		} {
			if strings.Contains(body, bad) {
				t.Errorf("%s uses %s", name, bad)
			}
		}
	}
}

// TestScriptsCallOnlyRealEndpoints keeps the screen and the router in step: a
// path the page requests must be one the handler serves.
func TestScriptsCallOnlyRealEndpoints(t *testing.T) {
	known := map[string]bool{
		"/api/v1/summary": true, "/api/v1/nodes": true, "/api/v1/services": true, "/api/v1/incidents": true,
		"/api/v1/metrics": true, "/api/v1/topology": true, "/api/v1/export": true,
	}
	re := regexp.MustCompile(`/api/v1/[a-z]+`)
	files := staticFiles(t)
	h := newHarness(t, nil)
	seen := map[string]bool{}
	for _, name := range []string{"app.js", "mock.js"} {
		for _, p := range re.FindAllString(files[name], -1) {
			seen[p] = true
			if !known[p] {
				t.Errorf("%s calls %s, which is not an endpoint", name, p)
			}
		}
	}
	for p := range seen {
		if strings.HasSuffix(p, "/export") {
			continue // needs a range; the screen does not call it
		}
		q := p
		if strings.HasSuffix(p, "/metrics") {
			q += "?target=node:master-1"
		}
		if got := h.get(q).Code; got != http.StatusOK {
			t.Errorf("GET %s: status %d", q, got)
		}
	}
	for _, need := range []string{"/api/v1/summary", "/api/v1/nodes", "/api/v1/services", "/api/v1/incidents", "/api/v1/metrics"} {
		if !seen[need] {
			t.Errorf("app.js never calls %s", need)
		}
	}
}

// TestAssetsAreServed covers the page itself: / and every file it loads are
// served with the right type to an authorised request and refused to anyone else.
func TestAssetsAreServed(t *testing.T) {
	h := newHarness(t, nil)

	rec := h.get("/")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), `src="app.js"`) {
		t.Error("the page does not load app.js")
	}
	// The page changes with the binary: a browser may keep it but must ask again.
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("GET / Cache-Control %q, want no-cache", rec.Header().Get("Cache-Control"))
	}

	paths := make([]string, 0, len(assets))
	for p := range assets {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		rec := h.get(p)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("GET %s: %d, %d bytes", p, rec.Code, rec.Body.Len())
		}
		if ct := rec.Header().Get("Content-Type"); ct != assets[p].contentType {
			t.Errorf("GET %s: Content-Type %q, want %q", p, ct, assets[p].contentType)
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s: Cache-Control %q, want no-cache so a new release is picked up", p, rec.Header().Get("Cache-Control"))
		}
	}

	// Every embedded file but the login page is reachable; none is orphaned.
	for name := range staticFiles(t) {
		if name == "login.html" || name == "index.html" {
			continue
		}
		if _, ok := assets["/"+name]; !ok {
			t.Errorf("static/%s is embedded but not served", name)
		}
	}
	// The login page is never served as a file: it comes only with a 401.
	for _, p := range []string{"/login.html", "/static/login.html", "/index.html", "/static/index.html"} {
		if got := h.get(p).Code; got != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, got)
		}
	}
	// And a request for an unknown path is a 404, not the dashboard.
	if got := h.get("/nope").Code; got != http.StatusNotFound {
		t.Errorf("GET /nope: %d", got)
	}
}

// TestChartHostRuleReachesOnlyTheChart: the chart panel's `svg { width: 100% }`
// rule must name the chart itself. A descendant selector (`.chart-host svg`)
// also caught the legend swatches inside the hover tooltip, which then grew to
// the size of the chart and pushed the tooltip's text apart (TASK-016).
func TestChartHostRuleReachesOnlyTheChart(t *testing.T) {
	css := staticFiles(t)["style.css"]
	if regexp.MustCompile(`\.chart-host\s+svg\b`).MatchString(css) {
		t.Error("style.css has a `.chart-host svg` descendant rule: it resizes the swatches in the tooltip; use `.chart-host > svg`")
	}
	if !regexp.MustCompile(`\.chart-host\s*>\s*svg\b`).MatchString(css) {
		t.Error("style.css has no `.chart-host > svg` rule: the chart would not fill its host")
	}
}
