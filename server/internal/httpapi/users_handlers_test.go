package httpapi

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

// Verifies: D-209 (the per-account lock wait of setAdministratorStatus ends
// with the request context and leaves the lock usable)
func TestAdminStatusLockWaitEndsWithContext(t *testing.T) {
	var locks keyedMutex
	key := uuid.New()
	unlock, err := locks.lock(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := locks.lock(ctx, key); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting with an ended context: %v, want context.Canceled", err)
	}

	unlock()
	if len(locks.keys) != 0 {
		t.Errorf("entries left after the last unlock: %d", len(locks.keys))
	}
	again, err := locks.lock(t.Context(), key)
	if err != nil {
		t.Fatalf("lock after the abandoned wait: %v", err)
	}
	again()
}
