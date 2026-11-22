// Package diag serves the endpoints both binaries share: GET /healthz,
// GET /readyz and GET /diag. The shape is the same for Agent and Hub; the
// component-specific contents arrive through Options.Extra.
package diag

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
)

// Endpoint paths.
const (
	PathHealthz = "/healthz"
	PathReadyz  = "/readyz"
	PathDiag    = "/diag"
)

// Readiness is the readiness flag. It starts false, is set true once the
// process can serve, and is set false first thing on shutdown.
//
// The Agent's readiness is deliberately not tied to its Hub connection: tying
// them would turn a Hub outage into a NotReady Agent DaemonSet, stalling the
// rollout and blurring which side actually failed. The connection shows up on
// /diag instead (TASK-001 "HTTP").
type Readiness struct {
	ready atomic.Bool
}

// NewReadiness returns a not-ready flag.
func NewReadiness() *Readiness { return &Readiness{} }

// Set stores the readiness state.
func (r *Readiness) Set(ready bool) { r.ready.Store(ready) }

// Ready reports the readiness state.
func (r *Readiness) Ready() bool { return r.ready.Load() }

// Options describes what this process reports.
type Options struct {
	Component string
	StartedAt time.Time
	BootID    string
	Config    map[string]string
	Readiness *Readiness
	// Extra adds the component-specific members of /diag: "hub" for the
	// Agent, "agents" and "counters" for the Hub. It may be nil.
	Extra func() map[string]any
}

// Register installs the three shared endpoints on mux.
func Register(mux *http.ServeMux, o Options) {
	RegisterHealth(mux, o)
	mux.Handle(PathDiag, DiagHandler(o))
}

// RegisterHealth installs GET /healthz and GET /readyz only. The Hub uses it
// to serve them on both of its ports while /diag exists on the query port
// alone, behind the dashboard token (ADR-009 D5, TASK-012 Scope 4).
func RegisterHealth(mux *http.ServeMux, o Options) {
	mux.HandleFunc(PathHealthz, func(w http.ResponseWriter, r *http.Request) {
		if !readRequest(w, r) {
			return
		}
		// Liveness here means the process is running, nothing more. Tying it
		// to the detection engine is a later Task (TASK-001 Out of Scope).
		writeText(w, http.StatusOK, "ok")
	})

	mux.HandleFunc(PathReadyz, func(w http.ResponseWriter, r *http.Request) {
		if !readRequest(w, r) {
			return
		}
		if o.Readiness == nil || !o.Readiness.Ready() {
			writeText(w, http.StatusServiceUnavailable, "not ready")
			return
		}
		writeText(w, http.StatusOK, "ok")
	})
}

// DiagHandler returns the GET /diag handler. It does no authentication of its
// own: a caller that serves it on an exposed port wraps it first.
func DiagHandler(o Options) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !readRequest(w, r) {
			return
		}
		body := map[string]any{}
		if o.Extra != nil {
			for k, v := range o.Extra() {
				body[k] = v
			}
		}
		// The shared fields are written last so Extra cannot overwrite them.
		body["component"] = o.Component
		body["version"] = buildinfo.Version
		body["git_sha"] = buildinfo.GitSHA
		body["go_version"] = buildinfo.GoVersion()
		body["started_at"] = o.StartedAt.UTC().Format(time.RFC3339Nano)
		// Config is the allow-listed summary built by package config; no
		// environment dump reaches this endpoint (TASK-001 AC4).
		body["config"] = o.Config
		if o.BootID != "" {
			body["boot_id"] = o.BootID
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(body)
	})
}

func readRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeText(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	return true
}

func writeText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}
