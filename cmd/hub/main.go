// Command hub is the Hub process. The wiring lives in internal/hub; this
// binary only reads the configuration and runs it (TASK-012 Scope 2).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/leeon3345/k3s-ha-observer/internal/config"
	"github.com/leeon3345/k3s-ha-observer/internal/diag"
	"github.com/leeon3345/k3s-ha-observer/internal/hub"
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
	// The logger carries no component attribute: hub.Run adds one per part.
	logger := slog.New(diag.NewLogHandler(stdout, cfg.LogLevel))
	return hub.Run(ctx, *cfg, logger)
}
