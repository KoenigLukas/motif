package library

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Verifies: FR-AUDIO-021, NFR-SEC-001 (a parser that panics on a malformed
// file ends neither the server nor the library: the error is not
// ErrUnavailable, and the slot is free again, also when the caller had given
// up)
func TestBoundedPanic(t *testing.T) {
	log := slog.New(slog.DiscardHandler) // the stacks
	for _, tc := range []struct {
		name    string
		givesUp bool
		err     error
	}{
		{name: "caller waits", err: supervise.ErrPanicked},
		{name: "caller gave up", givesUp: true, err: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				key := t.Name()
				g, err := enter(key) // keeps the gate to look at
				if err != nil {
					t.Fatal(err)
				}
				defer leave(key, g)
				for range MaxCallsPerRoot + 1 {
					release := make(chan struct{})
					if !tc.givesUp {
						close(release)
					}
					_, err := bounded(context.Background(), log, key, time.Second, func() (int, error) {
						<-release
						panic("malformed")
					}, func(int) { t.Error("cleanup of a call without a result") })
					if !errors.Is(err, tc.err) || errors.Is(err, ErrUnavailable) != tc.givesUp {
						t.Fatalf("err = %v, want %v", err, tc.err)
					}
					if tc.givesUp {
						close(release)
					}
					synctest.Wait()
					if len(g.slots) != 0 || g.stuck != 0 || g.users != 1 {
						t.Fatalf("gate after the panic: %d slots, %d stuck, %d users", len(g.slots), g.stuck, g.users-1)
					}
				}
			})
		})
	}
}
