package diag

import (
	"io"
	"log/slog"
)

// NewLogHandler builds the shared JSON log handler. Both binaries log
// structured JSON and tag every record with a "component" field
// (ADR-001 D1, TASK-001 Scope 8).
func NewLogHandler(w io.Writer, level string) slog.Handler {
	return slog.NewJSONHandler(w, &slog.HandlerOptions{Level: parseLevel(level)})
}

// parseLevel maps a configured level name to a slog level. package config has
// already rejected anything else, so an unknown name falls back to info.
func parseLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
