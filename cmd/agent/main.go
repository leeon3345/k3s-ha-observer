// Command agent is the per-node Agent process: it collects this node's
// metrics, probes the targets the Hub hands it, sends one batch to the Hub on
// a fixed interval and serves the shared health and diagnostic endpoints.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/agent"
	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/conntrack"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/metrics"
	"github.com/leeon3345/k3s-ha-observer/internal/probe"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "agent: %v\n", err)
		os.Exit(exitCode(err))
	}
}

// exitCode maps a run failure to a process exit code: 2 for a configuration
// error, 1 for anything else including a shutdown that ran out of time
// (TASK-001 Scope 4 and 7).
func exitCode(err error) int {
	if errors.Is(err, config.ErrInvalid) {
		return 2
	}
	return 1
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.LoadAgent(args, getenv)
	if err != nil {
		return err
	}

	if cfg.Mode == config.ModeConntrack {
		return runConntrack(ctx, cfg, stdout)
	}

	handler := diag.NewLogHandler(stdout, cfg.LogLevel)
	log := slog.New(handler).With("component", "agent")

	bootID, err := wire.NewBootID()
	if err != nil {
		return fmt.Errorf("generate boot id: %w", err)
	}
	startedAt := time.Now().UTC()
	summary := cfg.Summary()
	log.Info("starting",
		"version", buildinfo.Version,
		"git_sha", buildinfo.GitSHA,
		"go_version", buildinfo.GoVersion(),
		"boot_id", bootID,
		"config", summary,
	)

	// Three pieces run on their own schedules and only hand over their latest
	// value; the Sender's fixed-rate timer is the one batch clock
	// (TASK-002 Scope 1, INDEX "병렬 진행 규칙" 5).
	collector, err := metrics.New(metrics.Options{
		KubeletHost: cfg.HostIP,
		Now:         time.Now,
		Logger:      log.With("component", "metrics"),
	})
	if err != nil {
		return fmt.Errorf("%w: %v", config.ErrInvalid, err)
	}
	// The business call reads the target list on every tick, and the list
	// lives in the Sender, which in turn needs the Prober's Round. The closure
	// breaks the cycle: sender is set before any goroutine that calls it starts.
	var sender *agent.Sender
	prober, err := probe.New(probe.Options{
		Targets: func() (string, []wire.Target) { return sender.Targets() },
		Now:     time.Now,
		Logger:  log.With("component", "probe"),
	})
	if err != nil {
		return fmt.Errorf("%w: %v", config.ErrInvalid, err)
	}
	sender, err = agent.New(agent.Options{
		HubURL:         cfg.HubURL,
		AgentID:        cfg.NodeName,
		BootID:         bootID,
		BootStartedAt:  startedAt,
		AgentVersion:   buildinfo.Version,
		Interval:       cfg.Interval,
		Timeout:        cfg.HubTimeout,
		Now:            time.Now,
		Logger:         log,
		Client:         &http.Client{Timeout: cfg.HubTimeout},
		BufferCapacity: cfg.BufferCapacity,
		// The same OBSERVER_MAX_BODY_BYTES as the Hub: an Agent that sizes its
		// batch for a larger limit would be answered 413 and its batches
		// dropped.
		MaxBodyBytes: cfg.MaxBodyBytes,
		TokenPath:    cfg.HubTokenFile,
		Round:        prober.Round,
		Business:     prober.TakeBusiness,
		Metrics:      collector.Latest,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", config.ErrInvalid, err)
	}

	ready := diag.NewReadiness()
	mux := http.NewServeMux()
	diag.Register(mux, diag.Options{
		Component: "agent",
		StartedAt: startedAt,
		BootID:    bootID,
		Config:    summary,
		Readiness: ready,
		Extra: func() map[string]any {
			return map[string]any{"hub": sender.Status().View()}
		},
	})

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// SIGTERM cancels ctx, and shutdown cancels workCtx, which stops all
	// three; shutdown then waits for them. workCtx has its own cancel because
	// a server failure also ends the process without ctx being cancelled.
	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()
	var workers sync.WaitGroup
	workers.Go(func() { collector.Run(workCtx) })
	workers.Go(func() { prober.RunBusiness(workCtx) })
	workers.Go(func() { sender.Run(workCtx) })
	workersDone := make(chan struct{})
	go func() { workers.Wait(); close(workersDone) }()

	ready.Set(true)
	// The bound address is logged because -listen may name port 0.
	log.Info("listening", "addr", ln.Addr().String())

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
	}

	// Shutdown order from TASK-001 Scope 7: fail readiness first, then drain
	// the server and the three workers within the timeout.
	log.Info("shutting down", "timeout", cfg.ShutdownTimeout.String())
	ready.Set(false)
	cancelWork()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown did not finish within %s: %w", cfg.ShutdownTimeout, err)
	}
	select {
	case <-workersDone:
	case <-shutdownCtx.Done():
		return fmt.Errorf("metrics, probe and sender did not stop within %s", cfg.ShutdownTimeout)
	}
	log.Info("stopped")
	return nil
}

// runConntrack runs the conntrack mode (ADR-011 D5). With -once it dumps the
// table once, prints counts without any address or port, and exits: the plain
// key=value text of S1 and S2, not log lines, so it can be pasted into the
// Task as it is. Without it, it is the collector: dump every interval and send
// the flow summary to the Hub until the context ends.
//
// It serves no HTTP. It runs in the host network namespace, where a listener
// would open a port on the node, and it has nothing to answer: the Hub's view
// of it is the arrival of its batches.
func runConntrack(ctx context.Context, cfg *config.Agent, stdout io.Writer) error {
	if cfg.Once {
		return conntrack.RunOnce(ctx, stdout, conntrack.DiagOptions{})
	}

	log := slog.New(diag.NewLogHandler(stdout, cfg.LogLevel)).With("component", "conntrack")
	bootID, err := wire.NewBootID()
	if err != nil {
		return fmt.Errorf("generate boot id: %w", err)
	}
	startedAt := time.Now().UTC()

	// The largest remaining timeout of an ESTABLISHED entry, which the Hub
	// needs to read "recent activity" (ADR-011 D2). Unreadable is not fatal:
	// the Hub then judges activity some other way.
	var establishedS uint32
	if n, err := conntrack.ReadEstablishedTimeout(conntrack.EstablishedTimeoutPath); err != nil {
		log.Warn("established timeout not readable, sending 0", "error", err.Error())
	} else {
		establishedS = n
	}

	nets := make([]string, len(cfg.ConntrackNets))
	for i, n := range cfg.ConntrackNets {
		nets[i] = n.String()
	}
	log.Info("starting",
		"version", buildinfo.Version,
		"git_sha", buildinfo.GitSHA,
		"go_version", buildinfo.GoVersion(),
		"boot_id", bootID,
		"node_name", cfg.NodeName,
		"hub_url", config.RedactURL(cfg.HubURL),
		"interval", cfg.ConntrackInterval.String(),
		"hub_timeout", cfg.HubTimeout.String(),
		"nets", nets,
		"max_flow_body_bytes", cfg.MaxFlowBodyBytes,
		"established_timeout_s", establishedS,
	)

	col, err := conntrack.New(conntrack.Options{
		NodeName:            cfg.NodeName,
		BootID:              bootID,
		BootStartedAt:       startedAt,
		Version:             buildinfo.Version,
		HubURL:              cfg.HubURL,
		TokenPath:           cfg.HubTokenFile,
		Interval:            cfg.ConntrackInterval,
		Timeout:             cfg.HubTimeout,
		Filter:              conntrack.NewFilter(cfg.ConntrackNets),
		MaxBodyBytes:        cfg.MaxFlowBodyBytes,
		EstablishedTimeoutS: establishedS,
		Logger:              log,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", config.ErrInvalid, err)
	}
	col.Run(ctx)
	log.Info("stopped")
	return nil
}
