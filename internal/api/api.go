package api

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// Defaults for Options. They bound what one request can cost the Hub and what
// one response can weigh (ADR-009 D8 "응답 크기는 시간 범위·개수로 제한한다").
const (
	// DefaultIncidentWindow is how far back /incidents looks when the client
	// gives no since. Open incidents are listed whatever their age.
	DefaultIncidentWindow = time.Hour
	// DefaultMetricsWindow is the Hub's in-memory series length (ADR-007,
	// "최근 15분"). A since older than this is raised to it.
	DefaultMetricsWindow = 15 * time.Minute
	// DefaultMaxIncidents caps the incident list, and DefaultMaxMetricPoints
	// and DefaultMaxMetricSeries cap one metrics response. 400 points is more
	// than 15 minutes of 5 second samples (180) with room for a finer interval.
	DefaultMaxIncidents    = 200
	DefaultMaxMetricPoints = 400
	DefaultMaxMetricSeries = 16
	// DefaultMaxResponseBytes caps an ordinary JSON response. The endpoints
	// bound their own counts, so this is a backstop and not the usual limiter.
	DefaultMaxResponseBytes = 2 << 20
	// DefaultMaxExportRange and DefaultMaxExportBytes bound the evidence
	// bundle (ADR-007 D4: "시간 범위 필수, 최대 범위 제한").
	DefaultMaxExportRange = 24 * time.Hour
	DefaultMaxExportBytes = 16 << 20
)

// Options configures the API. Every data function may be nil: the matching
// endpoint then answers with an empty result, or 501 for /export, so the
// handler can be assembled and tested piece by piece.
//
// The functions are called on every request, from many goroutines at once,
// so they must be safe for concurrent use and should read memory only. They
// return the api's own types; TASK-012 converts the engine's views and the
// store's rows.
type Options struct {
	// TokenFile is the mounted read-only token Secret (ADR-009 D5). If it is
	// missing or unusable every request is refused.
	TokenFile string
	// TokenReload is how long a read of TokenFile is reused. Zero means
	// DefaultTokenReload.
	TokenReload time.Duration

	// Cluster is the name shown in the summary.
	Cluster string

	// Observer reports the observer's own health.
	Observer func() Observer
	// Nodes and Services list the current state.
	Nodes    func() []Node
	Services func() []Service
	// Incidents returns every open incident and the incidents closed since
	// the given time.
	Incidents func(since time.Time) []Incident
	// Metrics returns the series of one target since the given time. The
	// second result is false for a target the Hub does not know.
	Metrics func(target string, since time.Time) (Metrics, bool)
	// Topology returns the service graph. Nil until TASK-014.
	Topology func() Topology
	// Export builds the evidence bundle for [since, until). The api has
	// already checked the range. Nil until TASK-012.
	Export func(ctx context.Context, since, until time.Time) (Export, error)

	// Now and Logger default to time.Now and a discarding logger.
	Now    func() time.Time
	Logger *slog.Logger

	// Limits. A zero value takes the Default* constant of the same name.
	MaxIncidents     int
	MaxMetricPoints  int
	MaxMetricSeries  int
	MaxResponseBytes int
	MaxExportRange   time.Duration
	MaxExportBytes   int
	MetricsWindow    time.Duration
}

func (o Options) withDefaults() Options {
	if o.TokenReload <= 0 {
		o.TokenReload = DefaultTokenReload
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.MaxIncidents <= 0 {
		o.MaxIncidents = DefaultMaxIncidents
	}
	if o.MaxMetricPoints <= 0 {
		o.MaxMetricPoints = DefaultMaxMetricPoints
	}
	if o.MaxMetricSeries <= 0 {
		o.MaxMetricSeries = DefaultMaxMetricSeries
	}
	if o.MaxResponseBytes <= 0 {
		o.MaxResponseBytes = DefaultMaxResponseBytes
	}
	if o.MaxExportRange <= 0 {
		o.MaxExportRange = DefaultMaxExportRange
	}
	if o.MaxExportBytes <= 0 {
		o.MaxExportBytes = DefaultMaxExportBytes
	}
	if o.MetricsWindow <= 0 {
		o.MetricsWindow = DefaultMetricsWindow
	}
	return o
}

// API is the query API, the dashboard and the token gate.
type API struct {
	o           Options
	tok         *tokenSource
	mux         *http.ServeMux
	stats       counters
	lastFailLog atomic.Int64
}

// New builds the API. It never fails: an unusable token file is a runtime
// state that refuses requests, not a startup error, so the Hub still comes up
// and says so on /diag and in its log.
func New(o Options) *API {
	o = o.withDefaults()
	a := &API{
		o: o,
		tok: &tokenSource{
			path: o.TokenFile,
			ttl:  o.TokenReload,
			now:  o.Now,
			log:  o.Logger,
		},
		mux: http.NewServeMux(),
	}
	a.routes()
	return a
}

// Handler is the screen and the /api/v1 endpoints behind the token gate. It
// does not serve /healthz, /readyz or /diag: those belong to package diag and
// TASK-012 mounts them next to this handler.
func (a *API) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if r.URL.Path == "/login" {
			a.login(w, r)
			return
		}
		if !a.authorize(w, r, true) {
			return
		}
		a.mux.ServeHTTP(w, r)
	})
}

// setSecurityHeaders sets what every response from this package carries. The
// content security policy is what makes "no external script, no CDN" (ADR-009
// D1, V9) a property the browser enforces and not only a property of today's
// files. The dashboard draws with SVG attributes and CSS classes, so it needs
// no inline style and no inline script.
func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy",
		"default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

//go:embed static
var staticFS embed.FS

// assets are the files the dashboard page loads, by URL path.
var assets = map[string]struct{ file, contentType string }{
	"/app.js":       {"static/app.js", "text/javascript; charset=utf-8"},
	"/style.css":    {"static/style.css", "text/css; charset=utf-8"},
	"/mock.js":      {"static/mock.js", "text/javascript; charset=utf-8"},
	"/mock-data.js": {"static/mock-data.js", "text/javascript; charset=utf-8"},
}

func (a *API) routes() {
	a.mux.HandleFunc("GET /{$}", serveFile("static/index.html", "text/html; charset=utf-8"))
	for p, f := range assets {
		a.mux.HandleFunc("GET "+p, serveFile(f.file, f.contentType))
	}

	a.mux.HandleFunc("GET /api/v1/summary", a.handleSummary)
	a.mux.HandleFunc("GET /api/v1/nodes", a.handleNodes)
	a.mux.HandleFunc("GET /api/v1/services", a.handleServices)
	a.mux.HandleFunc("GET /api/v1/incidents", a.handleIncidents)
	a.mux.HandleFunc("GET /api/v1/metrics", a.handleMetrics)
	a.mux.HandleFunc("GET /api/v1/topology", a.handleTopology)
	a.mux.HandleFunc("GET /api/v1/export", a.handleExport)
}

// serveFile serves one embedded file. The files are read at request time from
// the embedded filesystem, which is in memory; a missing file would be a build
// error in the embed directive, not a runtime condition.
func serveFile(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(staticFS, name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "asset missing")
			return
		}
		w.Header().Set("Content-Type", contentType)
		// The page changes with the binary, so a browser must ask again and
		// not run last release's script against this release's API.
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
}
