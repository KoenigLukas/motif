// Package logging builds the agent's slog loggers (ADR 0028): JSON to
// standard output, every record carrying "component". The agent's logger
// also feeds a Sink (ADR 0075 point 5): a ring of the recent lines that
// readNodeLogs serves and a bounded upload queue for uploadNodeLogs, both
// in memory only, so nothing is written to the SD card (FR-OPS-013).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Levels lists the accepted log levels.
var Levels = []string{"debug", "info", "warn", "error"}

// ParseLevel maps a configured level name to a slog level.
func ParseLevel(s string) (slog.Level, error) {
	switch s {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown log level %q, want one of %s", s, strings.Join(Levels, ", "))
}

// New returns a JSON logger on w at the given level; every record carries
// component.
func New(w io.Writer, level, component string) (*slog.Logger, error) {
	l, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})
	return slog.New(h).With("component", component), nil
}
