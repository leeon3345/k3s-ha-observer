// Command hub is the Hub process: it receives Agent batches and serves the
// shared health and diagnostic endpoints.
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
	"syscall"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/buildinfo"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "hub: %v\n", err)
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
	cfg, err := config.LoadHub(args, getenv)
	if err != nil {
		return err
	}

	handler := diag.NewLogHandler(stdout, cfg.LogLevel)
	log := slog.New(handler).With("component", "hub")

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

	ready := diag.NewReadiness()
	col := collector.New(collector.Options{
		MaxBodyBytes:      cfg.MaxBodyBytes,
		MaxClockSkew:      cfg.MaxClockSkew,
		MaxAgents:         cfg.MaxAgents,
		BootTakeoverAfter: cfg.BootTakeoverAfter,
		AgentExpiry:       cfg.AgentExpiry,
		Now:               time.Now,
		Logger:            slog.New(handler).With("component", "collector"),
		// Pod token verification is on by default in the receive path
		// (ADR-008 D5), and it is turned off here because nothing has wired a
		// verifier yet: TASK-012 builds the auth.Verifier, the K8s cache and
		// the target list and connects all three. Until then this binary runs
		// the receive path unauthenticated and says so on GET /diag and in
		// the start-up log.
		AuthDisabled: true,
	})

	mux := http.NewServeMux()
	diag.Register(mux, diag.Options{
		Component: "hub",
		StartedAt: startedAt,
		BootID:    bootID,
		Config:    summary,
		Readiness: ready,
		Extra:     col.DiagExtra,
	})
	mux.Handle(wire.Path, col.Handler())

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ready.Set(true)
	// The bound address is logged because -listen may name port 0.
	log.Info("listening", "addr", ln.Addr().String())

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	// Shutdown order from TASK-001 Scope 7: fail readiness, make the receive
	// API answer 503, then drain the server within the timeout.
	log.Info("shutting down", "timeout", cfg.ShutdownTimeout.String())
	ready.Set(false)
	col.SetShuttingDown(true)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown did not finish within %s: %w", cfg.ShutdownTimeout, err)
	}
	log.Info("stopped")
	return nil
}
