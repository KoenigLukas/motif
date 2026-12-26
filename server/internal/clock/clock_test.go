package clock

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Verifies: FR-OPS-008 (the database connect retry waits on this clock and stops when its context ends)
func TestRealSleep(t *testing.T) {
	if err := (Real{}).Sleep(t.Context(), time.Millisecond); err != nil {
		t.Fatalf("Sleep = %v, want nil", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (Real{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep on an ended context = %v, want context.Canceled", err)
	}
}
