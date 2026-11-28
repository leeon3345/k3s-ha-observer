// Package hub is the Hub process: it connects the parts the other packages
// built (the receive path, the Kubernetes cache, the target list, the
// detection engine and the query API) and runs them behind two listeners.
//
// cmd/hub/main.go reads the configuration and calls Run; nothing else lives in
// the binary. The wiring sits here because package main can only be tested as
// a binary, and the conversions between the engine's types and the API's are
// several hundred lines that deserve tests of their own (TASK-012 Q1).
//
// Two ports, two trust levels (ADR-009 D5):
//
//   - the collection port takes Agent batches and answers /healthz and
//     /readyz. Authentication there is the Pod-token check inside the
//     collector, which this package cannot be started without: a Hub with no
//     verifier does not start (ADR-008 D5, TASK-012 AC1).
//   - the query port serves the dashboard and /api/v1/* behind the dashboard
//     token, /diag behind the same token, and /healthz and /readyz without
//     one, so kubelet can probe it whatever the NetworkPolicy says.
//
// One goroutine steps the detection engine once a second. It is the only
// writer of the engine state; every reader (the API functions) sees an
// immutable view that the loop publishes, so a request never waits for a Step.
package hub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/auth"
	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/persist"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/targets"
	"github.com/leeon3345/k3s-ha-observer/internal/topology"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// ClusterName is shown in the dashboard summary.
const ClusterName = "k3s-ha"

// DefaultStepInterval is the evaluation period of ADR-006 D1.
const DefaultStepInterval = time.Second

// Options are the seams of Run. The zero value is the production setting;
// every field exists so a test can drive the Hub on a fake clock against fake
// Kubernetes and TokenReview servers, or so TASK-015 can attach storage.
type Options struct {
	// Now is the Hub clock. It is passed to every component that reads time.
	// Defaults to time.Now.
	Now func() time.Time
	// KubeTokenPath and KubeCAPath are the Hub's own ServiceAccount
	// credentials, used for the Kubernetes LIST and for TokenReview. They
	// default to the paths kubelet mounts.
	KubeTokenPath string
	KubeCAPath    string
	// StepInterval is the engine's evaluation period. Defaults to one second.
	StepInterval time.Duration
	// FeedCapacity bounds the queue between the receive path and the engine.
	// Defaults to DefaultFeedCapacity.
	FeedCapacity int

	// OnEvents receives the events of every Step that produced any, in the
	// engine loop's goroutine, so it must not block the evaluation: queue the
	// work and return. It is called in addition to the database queue of
	// TASK-015 (which the Hub feeds itself), for a test or another consumer.
	// Nil means the events go to the log, the memory log and the database
	// queue only.
	OnEvents func([]engine.Event)
	// Restore returns the state to start from: the engine state and the
	// closed incidents. It is used when no database is configured; with one,
	// the Hub restores from it (persist.Store.Restore) and this is ignored.
	// Nil, and an error, both mean an empty start; an error is logged and the
	// Hub carries on, since ADR-007 treats a missing database as "storage
	// degraded", not as a reason to stay down.
	Restore func(ctx context.Context) (engine.State, []Incident, error)
	// StorageDegraded reports that nothing is being written to a database,
	// when no database is configured. Nil means true. With a database the
	// state is the Store's own.
	StorageDegraded func() bool
	// Persist adjusts the database options before the Store opens (timings
	// and AllowPlaintext for a test against a local PostgreSQL). Nil in
	// production.
	Persist func(*persist.Options)

	// Listening is called once both ports are bound, with their addresses.
	Listening func(ingestAddr, queryAddr string)
}

func (o Options) withDefaults() Options {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.KubeTokenPath == "" {
		o.KubeTokenPath = k8s.DefaultTokenPath
	}
	if o.KubeCAPath == "" {
		o.KubeCAPath = k8s.DefaultCAPath
	}
	if o.StepInterval <= 0 {
		o.StepInterval = DefaultStepInterval
	}
	return o
}

// Run starts the Hub with the production options and returns when ctx is
// cancelled and the Hub has shut down, or when it cannot serve. logger must
// not carry a component attribute: each part adds its own.
func Run(ctx context.Context, cfg config.Hub, logger *slog.Logger) error {
	return RunWith(ctx, cfg, logger, Options{})
}

// RunWith is Run with explicit Options.
func RunWith(ctx context.Context, cfg config.Hub, logger *slog.Logger, opts Options) error {
	opts = opts.withDefaults()
	h, err := newHubRun(cfg, logger, opts)
	if err != nil {
		return err
	}
	return h.run(ctx)
}

// hubRun is one running Hub.
type hubRun struct {
	cfg  config.Hub
	opts Options
	log  *slog.Logger
	now  func() time.Time

	bootID    string
	startedAt time.Time
	summary   map[string]string

	col      *collector.Collector
	flows    *collector.Flows // the conntrack collectors' path, apart from col (TASK-014)
	flowFeed *flowFeed
	store    *store.Store
	db       *persist.Store // the database behind the history; disabled when none is configured
	verifier *auth.Verifier
	cache    *k8s.Cache
	api      *api.API
	book     *book
	feed     *feed
	tgt      *targetBook
	ready    *diag.Readiness

	view atomic.Pointer[view]
	// topo is owned by the engine loop goroutine like state is; topoView is
	// the graph it last published, which the API and the export read.
	topo      topology.State
	topoView  atomic.Pointer[api.Topology]
	topoStats atomic.Pointer[topoStats]

	// Owned by the engine loop goroutine, which is the only one that reads or
	// writes them after start-up.
	state        engine.State
	prevCounters collector.Counters
	since        map[string]sinceEntry

	steps      atomic.Uint64
	lastStepAt atomic.Int64
}

func newHubRun(cfg config.Hub, logger *slog.Logger, opts Options) (*hubRun, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	log := logger.With("component", "hub")

	bootID, err := wire.NewBootID()
	if err != nil {
		return nil, fmt.Errorf("generate boot id: %w", err)
	}
	h := &hubRun{
		cfg:       cfg,
		opts:      opts,
		log:       log,
		now:       opts.Now,
		bootID:    bootID,
		startedAt: opts.Now().UTC(),
		summary:   cfg.Summary(),
		book:      &book{},
		feed:      newFeed(opts.FeedCapacity),
		ready:     diag.NewReadiness(),
		state:     engine.New(engine.Config{}),
		since:     map[string]sinceEntry{},
	}
	log.Info("starting",
		"version", buildinfo.Version,
		"git_sha", buildinfo.GitSHA,
		"go_version", buildinfo.GoVersion(),
		"boot_id", bootID,
		"config", h.summary,
	)

	// The two Kubernetes consumers need the API server's address, which the
	// kubelet puts in every Pod's environment. Without it there is no way to
	// verify a token, and a Hub that cannot verify must not take batches.
	if cfg.KubeHost == "" || cfg.KubePort == "" {
		return nil, fmt.Errorf("%w: KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT must be set", config.ErrInvalid)
	}
	h.verifier, err = auth.New(auth.Options{
		Host:      cfg.KubeHost,
		Port:      cfg.KubePort,
		TokenPath: opts.KubeTokenPath,
		CAPath:    opts.KubeCAPath,
		Now:       opts.Now,
		Logger:    logger.With("component", "auth"),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: pod token verifier: %v", config.ErrInvalid, err)
	}
	h.cache, err = k8s.New(k8s.Options{
		Host:      cfg.KubeHost,
		Port:      cfg.KubePort,
		TokenPath: opts.KubeTokenPath,
		CAPath:    opts.KubeCAPath,
		Now:       opts.Now,
		Logger:    logger.With("component", "k8s"),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: kubernetes cache: %v", config.ErrInvalid, err)
	}
	h.tgt = &targetBook{cache: h.cache, namespace: cfg.TargetNamespace}

	h.store = store.New(store.Options{Now: opts.Now})
	h.col = collector.New(collector.Options{
		MaxBodyBytes:      cfg.MaxBodyBytes,
		MaxClockSkew:      cfg.MaxClockSkew,
		MaxAgents:         cfg.MaxAgents,
		BootTakeoverAfter: cfg.BootTakeoverAfter,
		AgentExpiry:       cfg.AgentExpiry,
		Now:               opts.Now,
		Logger:            logger.With("component", "collector"),
		Auth:              h.verifier,
		Store:             h.store,
		Targets: func() (string, []wire.Target) {
			_, version, list := h.tgt.current()
			return version, list
		},
		OnBatch: h.feed.offer,
	})

	h.flowFeed = newFlowFeed(opts.FeedCapacity)
	h.topo = topology.NewState(topology.Options{Namespace: cfg.TargetNamespace, NodeState: h.nodeState})
	h.flows = collector.NewFlows(collector.FlowOptions{
		MaxBodyBytes:      cfg.MaxFlowBodyBytes,
		MaxClockSkew:      cfg.MaxClockSkew,
		MaxCollectors:     cfg.MaxAgents,
		BootTakeoverAfter: cfg.BootTakeoverAfter,
		StaleAfter:        cfg.CollectorStale,
		CollectorExpiry:   cfg.AgentExpiry,
		Now:               opts.Now,
		Logger:            logger.With("component", "flows"),
		Auth:              h.verifier,
		OnFlows:           h.flowFeed.offer,
	})

	h.api = api.New(api.Options{
		TokenFile: cfg.DashboardTokenFile,
		Cluster:   ClusterName,
		Observer:  h.observer,
		Nodes:     h.nodes,
		Services:  h.services,
		Incidents: func(t time.Time) []api.Incident { return h.markPending(h.book.since(t)) },
		Metrics: func(target string, since time.Time) (api.Metrics, bool) {
			return metricsFor(h.store, h.view.Load(), target, since)
		},
		Topology: h.topologyGraph,
		Export: func(ctx context.Context, since, until time.Time) (api.Export, error) {
			return buildExport(ctx, h, since, until)
		},
		Now:    opts.Now,
		Logger: logger.With("component", "api"),
	})

	if err := h.openStorage(logger); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *hubRun) observer() api.Observer {
	if v := h.view.Load(); v != nil {
		return v.Observer
	}
	return api.Observer{}
}

func (h *hubRun) nodes() []api.Node {
	if v := h.view.Load(); v != nil {
		return v.Nodes
	}
	return nil
}

func (h *hubRun) services() []api.Service {
	if v := h.view.Load(); v != nil {
		return v.Services
	}
	return nil
}

// diagOptions is shared by both ports' health endpoints and the query port's
// /diag.
func (h *hubRun) diagOptions() diag.Options {
	return diag.Options{
		Component: "hub",
		StartedAt: h.startedAt,
		BootID:    h.bootID,
		Config:    h.summary,
		Readiness: h.ready,
		Extra:     h.diagExtra,
	}
}

func (h *hubRun) run(ctx context.Context) error {
	dopts := h.diagOptions()

	ingestMux := http.NewServeMux()
	ingestMux.Handle(wire.Path, h.col.Handler())
	ingestMux.Handle(wire.FlowsPath, h.flows.Handler())
	diag.RegisterHealth(ingestMux, dopts)

	queryMux := http.NewServeMux()
	queryMux.Handle("/", h.api.Handler())
	diag.RegisterHealth(queryMux, dopts)
	queryMux.Handle(diag.PathDiag, h.api.RequireToken(diag.DiagHandler(dopts)))

	ingestLn, err := net.Listen("tcp", h.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", h.cfg.ListenAddr, err)
	}
	queryLn, err := net.Listen("tcp", h.cfg.QueryListenAddr)
	if err != nil {
		_ = ingestLn.Close()
		return fmt.Errorf("listen on %s: %w", h.cfg.QueryListenAddr, err)
	}
	ingestSrv := &http.Server{Handler: ingestMux, ReadHeaderTimeout: 10 * time.Second}
	querySrv := &http.Server{Handler: queryMux, ReadHeaderTimeout: 10 * time.Second}

	// The cache and the loop outlive the listeners: they stop last, after the
	// servers have drained (TASK-012 Scope 4).
	runCtx, cancelRun := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRun()
	var workers sync.WaitGroup
	workers.Go(func() { h.cache.Run(runCtx) })
	workers.Go(func() { h.loop(runCtx) })

	serveErr := make(chan error, 2)
	go func() { serveErr <- ingestSrv.Serve(ingestLn) }()
	go func() { serveErr <- querySrv.Serve(queryLn) }()

	h.ready.Set(true)
	// The bound addresses are logged because the settings may name port 0.
	h.log.Info("listening", "addr", ingestLn.Addr().String(), "query_addr", queryLn.Addr().String())
	if h.opts.Listening != nil {
		h.opts.Listening(ingestLn.Addr().String(), queryLn.Addr().String())
	}

	var serveFailure error
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			serveFailure = fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
	}

	// Shutdown order of TASK-012 Scope 4: readiness false, the receive path
	// answers 503, both servers drain, and only then the engine loop and the
	// Kubernetes cache stop.
	h.log.Info("shutting down", "timeout", h.cfg.ShutdownTimeout.String())
	h.ready.Set(false)
	h.col.SetShuttingDown(true)
	h.flows.SetShuttingDown(true)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), h.cfg.ShutdownTimeout)
	defer cancel()
	var shutdownErr error
	var mu sync.Mutex
	var servers sync.WaitGroup
	for _, srv := range []*http.Server{ingestSrv, querySrv} {
		servers.Go(func() {
			if err := srv.Shutdown(shutdownCtx); err != nil {
				mu.Lock()
				shutdownErr = err
				mu.Unlock()
			}
		})
	}
	servers.Wait()

	cancelRun()
	stopped := make(chan struct{})
	go func() { workers.Wait(); close(stopped) }()
	select {
	case <-stopped:
		// The loop is the only producer, so the queue can only shrink now:
		// give the writer what is left of the shutdown time to empty it.
		h.closeStorage(shutdownCtx)
	case <-shutdownCtx.Done():
		if shutdownErr == nil {
			shutdownErr = errors.New("engine loop and kubernetes cache did not stop")
		}
	}

	switch {
	case serveFailure != nil:
		return serveFailure
	case shutdownErr != nil:
		return fmt.Errorf("shutdown did not finish within %s: %w", h.cfg.ShutdownTimeout, shutdownErr)
	}
	h.log.Info("stopped")
	return nil
}

// loop steps the detection engine until ctx is cancelled. The first Step runs
// at once, so the dashboard has a view as soon as the ports are open.
func (h *hubRun) loop(ctx context.Context) {
	h.step(h.now())
	t := time.NewTicker(h.opts.StepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.step(h.now())
		}
	}
}

// step runs one evaluation: it gathers what arrived since the last one, steps
// the pure engine function, records the events and publishes the next view.
func (h *hubRun) step(now time.Time) {
	snap, _, list := h.tgt.current()
	batches := h.feed.drain()

	cur := h.col.Snapshot()
	failures, unverifiable := authDelta(h.prevCounters, cur.Counters)
	h.prevCounters = cur.Counters
	var tokenOK time.Time
	if cur.Auth.Verifier != nil && cur.Auth.Verifier.FirstSuccessAt != nil {
		tokenOK = *cur.Auth.Verifier.FirstSuccessAt
	}

	in := toEngineInput(inputSources{
		Batches:          batches,
		AuthFailures:     failures,
		AuthUnverifiable: unverifiable,
		StartedAt:        h.startedAt,
		TokenReviewOKAt:  tokenOK,
		K8s:              snap,
		Namespace:        h.cfg.TargetNamespace,
		Targets:          list,
	})

	prev := h.state
	next, events := engine.Step(prev, in, now)
	h.state = next
	h.book.update(prev, next, events)
	h.logEvents(events)
	h.logTransitions(prev, events)
	if len(events) > 0 {
		h.persistEvents(prev, next, events)
		if h.opts.OnEvents != nil {
			h.opts.OnEvents(events)
		}
	}

	v := buildView(viewInputs{
		Now:            now.UTC(),
		State:          next,
		Hub:            in.Hub,
		K8sSnap:        snap,
		K8s:            in.K8s,
		Targets:        list,
		Store:          h.store,
		Heartbeats:     h.col.Heartbeats(),
		Open:           h.book.openIncidents(),
		Feed:           h.feed.stats(),
		Storage:        h.storageDegraded(),
		StorageState:   h.storageState(),
		StoragePending: h.pendingCount(),
		PrevSince:      h.since,
	})
	h.since = v.Since
	h.view.Store(v)
	h.stepTopology(now, snap, list)
	h.steps.Add(1)
	h.lastStepAt.Store(now.UnixNano())
}

// logEvents writes one structured line per event (ADR-007 D4). Duplicate and
// late batches are observer events too, but they are routine after an outage
// and would drown the log, so those two go to debug.
func (h *hubRun) logEvents(events []engine.Event) {
	log := h.log.With("component", "engine")
	for _, e := range events {
		level := slog.LevelInfo
		if e.Type == engine.EventObserver &&
			(e.Reason == engine.ObserverStaleBatch || e.Reason == engine.ObserverLateBatch) {
			level = slog.LevelDebug
		}
		log.Log(context.Background(), level, "event",
			"type", e.Type, "kind", e.Kind, "target", e.Target,
			"from", e.From, "to", e.To, "incident_id", e.IncidentID,
			"reason", e.Reason, "detail", e.Detail)
	}
}

// logTransitions writes one structured line for each step of an open
// incident's severity (Suspected to DOWN, DOWN back to Suspected). The incident
// keeps the evidence it opened with and the API and the database hold no
// transition evidence, so this line is where the evidence of a step is kept:
// the experiment record reads it from the Hub's log (TASK-017 follow-up).
//
// The fields are the incident, the target and kind, the severity before and
// after, the time (UTC) and the evidence in the shape of the incident's own,
// already bounded to the same 2 KiB. Evidence holds service, Agent and node
// names and counts; no address, no port, no token. The detection is not
// touched: this only reads the events the engine returned.
func (h *hubRun) logTransitions(prev engine.State, events []engine.Event) {
	log := h.log.With("component", "engine")
	// The severity each incident has after the events handled so far, so two
	// steps in one evaluation are each logged from the severity before them.
	current := map[string]string{}
	for _, e := range events {
		if e.Type != engine.EventIncidentUpdated || e.To == "" {
			continue
		}
		from, known := current[e.IncidentID]
		if !known {
			before, ok := prev.Incident(engine.IncidentKey{Target: e.Target, Kind: e.Kind})
			if !ok || before.ID != e.IncidentID {
				// Opened in this very evaluation: there is no step to record.
				continue
			}
			from = string(before.Severity)
		}
		current[e.IncidentID] = e.To
		if from == e.To {
			continue // a change of class or link, not of severity
		}
		attrs := []any{
			"incident_id", e.IncidentID, "target", e.Target, "kind", e.Kind,
			"from_severity", from, "to_severity", e.To,
			"at", e.At.UTC().Format(time.RFC3339Nano),
		}
		if e.Evidence != nil {
			attrs = append(attrs, "evidence", toAPIEvidence(*e.Evidence))
		}
		log.Info("incident transition", attrs...)
	}
}

// diagExtra is the Hub-specific part of /diag: the collector's tables and
// counters, plus the state of everything this package added. Nothing here
// carries a token or a credential.
func (h *hubRun) diagExtra() map[string]any {
	m := h.col.DiagExtra()
	open, closed := h.book.counts()
	engineInfo := map[string]any{
		"steps_total":      h.steps.Load(),
		"incidents_open":   open,
		"incidents_closed": closed,
	}
	if ns := h.lastStepAt.Load(); ns != 0 {
		engineInfo["last_step_at"] = time.Unix(0, ns).UTC().Format(time.RFC3339Nano)
	}
	if v := h.view.Load(); v != nil {
		engineInfo["grace"] = v.Observer.RestartGrace
		engineInfo["auth_unverifiable"] = v.State.Unverifiable()
	}
	m["engine"] = engineInfo
	m["flows"] = h.flows.DiagExtra()
	m["topology"] = h.topologyDiag()
	m["business"] = businessStats(h.store)
	m["feed"] = h.feed.stats()
	m["storage"] = h.storageDiag()
	m["api"] = h.api.Stats()

	snap, version, list := h.tgt.current()
	m["targets"] = map[string]any{"version": version, "count": len(list), "list": diagTargets(list)}
	resources := make([]map[string]any, 0, len(snap.Resources))
	for _, r := range snap.Resources {
		resources = append(resources, map[string]any{
			"resource": r.Resource, "loaded": r.Loaded,
			"age_s": r.Age.Seconds(), "stale": r.Stale,
			"last_error": r.LastError, "objects": r.Objects,
		})
	}
	services, pods := diagCluster(snap, h.cfg.TargetNamespace)
	m["k8s"] = map[string]any{
		"ready": snap.Ready, "namespace": h.cfg.TargetNamespace, "resources": resources,
		"services": services, "pods": pods,
	}
	return m
}

// diagTarget is one probe target as /diag shows it, for the comparison with
// `kubectl get svc,pods -n <namespace> -o wide` (ADR-002 V3, ADR-004 V5). The
// HTTP headers of a readiness probe are left out: they are copied from a Pod
// spec and are not something a diagnostic page needs to repeat.
type diagTarget struct {
	ID             string   `json:"id"`
	Service        string   `json:"service"`
	MergedServices []string `json:"merged_services,omitempty"`
	ClusterIP      string   `json:"cluster_ip"`
	Port           int      `json:"port"`
	Method         string   `json:"probe_method"`
	HTTPPath       string   `json:"http_path,omitempty"`
	Business       bool     `json:"business,omitempty"`
	Pods           []string `json:"pods"` // Pod UIDs
}

func diagTargets(list []wire.Target) []diagTarget {
	out := make([]diagTarget, 0, len(list))
	for _, t := range list {
		d := diagTarget{
			ID: t.ID, Service: t.Service, MergedServices: t.MergedServices, ClusterIP: t.ClusterIP,
			Port: t.Port, Method: t.Method, HTTPPath: t.HTTPPath, Business: t.Business, Pods: []string{},
		}
		for _, p := range t.Pods {
			d.Pods = append(d.Pods, p.UID)
		}
		out = append(out, d)
	}
	return out
}

// diagService and diagPod are the Services and Pods of the observed Namespace
// as the Hub's cache holds them.
type diagService struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	ClusterIP string `json:"cluster_ip"`
	Selector  bool   `json:"has_selector"`
}

type diagPod struct {
	Name     string `json:"name"`
	UID      string `json:"uid"`
	Node     string `json:"node"`
	IP       string `json:"ip"`
	Ready    bool   `json:"ready"`
	Restarts int    `json:"restarts"`
}

func diagCluster(snap k8s.Snapshot, namespace string) ([]diagService, []diagPod) {
	services := []diagService{}
	for _, s := range snap.Services {
		if s.Metadata.Namespace != namespace {
			continue
		}
		services = append(services, diagService{
			Name: s.Metadata.Name, Type: s.Spec.Type, ClusterIP: s.Spec.ClusterIP, Selector: len(s.Spec.Selector) > 0,
		})
	}
	pods := []diagPod{}
	for i := range snap.Pods {
		p := &snap.Pods[i]
		if p.Metadata.Namespace != namespace {
			continue
		}
		ready, _ := p.Ready()
		d := diagPod{Name: p.Metadata.Name, UID: p.Metadata.UID, Node: p.Spec.NodeName, IP: p.Status.PodIP, Ready: ready}
		for _, cs := range p.Status.ContainerStatuses {
			d.Restarts += cs.RestartCount
		}
		pods = append(pods, d)
	}
	return services, pods
}

// targetBook builds the probe target list from the Kubernetes cache, and only
// when the cache has taken a new LIST: every batch asks for the list, and
// rebuilding it per request would be the same work done hundreds of times
// over (TASK-012 Scope 2). A snapshot is replaced whole by the cache on every
// successful LIST, so the time of the last success of each resource says
// whether anything new can have arrived.
type targetBook struct {
	cache     *k8s.Cache
	namespace string

	mu      sync.Mutex
	stamp   string
	version string
	list    []wire.Target
}

// current returns the latest snapshot with the target list built from it.
func (b *targetBook) current() (k8s.Snapshot, string, []wire.Target) {
	snap := b.cache.Snapshot()
	stamp := snapshotStamp(snap)

	b.mu.Lock()
	defer b.mu.Unlock()
	if stamp != b.stamp || b.list == nil {
		b.version, b.list = targets.Build(snap, b.namespace)
		b.stamp = stamp
	}
	// The snapshot handed back is the fresh one, whose freshness figures are
	// current; the target list is the one built at the last LIST.
	return snap, b.version, b.list
}

// snapshotStamp identifies the data of a snapshot: whether it is ready and
// when each resource last loaded.
func snapshotStamp(s k8s.Snapshot) string {
	stamp := "n"
	if s.Ready {
		stamp = "r"
	}
	for _, r := range s.Resources {
		stamp += "|" + r.LastSuccess.UTC().Format(time.RFC3339Nano)
	}
	return stamp
}

// businessSummary is the response-time distribution of the business call
// (the home page, GET / on frontend) as one Agent saw it, over everything the
// memory store still holds. It is what ADR-002 V2 measures again once the
// calls start from the Agents, and it is read from /diag because the dashboard
// draws the health probe, not this one.
type businessSummary struct {
	Agent    string  `json:"agent"`
	TargetID string  `json:"target_id"`
	Count    int     `json:"count"`
	OK       int     `json:"ok"`
	Failed   int     `json:"failed"`
	P50MS    float64 `json:"p50_ms"`
	P95MS    float64 `json:"p95_ms"`
	MaxMS    float64 `json:"max_ms"`
}

func businessStats(st *store.Store) []businessSummary {
	out := []businessSummary{}
	for _, k := range st.ProbeKeys() {
		if k.Kind != wire.ProbeKindBusiness {
			continue
		}
		sum := businessSummary{Agent: k.AgentID, TargetID: k.TargetID}
		var ok []float64
		for _, r := range st.ProbeRange(k, time.Time{}, time.Time{}) {
			sum.Count++
			if r.Result.Outcome == wire.ProbeOutcomeOK {
				sum.OK++
				ok = append(ok, r.Result.ResponseMS)
			} else {
				sum.Failed++
			}
		}
		if len(ok) > 0 {
			sum.P50MS = percentile(ok, 0.5)
			sum.P95MS = percentile(ok, 0.95)
			sum.MaxMS = percentile(ok, 1)
		}
		out = append(out, sum)
	}
	return out
}
