package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// fakeDeleter records the cutoffs of the cleanup runs and answers ids.
type fakeDeleter struct {
	mu      sync.Mutex
	cutoffs []time.Time
	ids     []pgtype.UUID
	err     error
	ran     chan struct{}
}

func (f *fakeDeleter) DeleteIdleSessions(_ context.Context, cutoff time.Time) ([]pgtype.UUID, error) {
	f.mu.Lock()
	f.cutoffs = append(f.cutoffs, cutoff)
	err := f.err
	f.mu.Unlock()
	select {
	case f.ran <- struct{}{}:
	default:
	}
	if err != nil {
		return nil, err
	}
	return f.ids, nil
}

func (f *fakeDeleter) runs() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cutoffs)
}

// Verifies: data-model.md auth_sessions (a periodic job deletes rows past
// refresh_idle_expires_at; it runs at start and every interval, survives a
// failed run and stops with its context)
func TestSessionCleanupRunsPeriodically(t *testing.T) {
	for _, failing := range []bool{false, true} {
		name := "succeeding"
		if failing {
			name = "failing"
		}
		t.Run(name, func(t *testing.T) {
			ended, kept := uuid.New(), uuid.New()
			del := &fakeDeleter{ran: make(chan struct{}, 1), ids: []pgtype.UUID{{Bytes: ended, Valid: true}}}
			hub := events.New(events.Options{})
			endedSub := subscribe(t, hub, ended)
			keptSub := subscribe(t, hub, kept)
			if failing {
				del.err = errors.New("database unreachable")
			}
			var logs bytes.Buffer
			var logMu sync.Mutex
			log := slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil))
			fixed := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				runSessionCleanup(ctx, del, hub, 5*time.Millisecond, func() time.Time { return fixed }, log)
			}()
			for range 3 {
				select {
				case <-del.ran:
				case <-time.After(5 * time.Second):
					t.Fatal("cleanup did not run")
				}
			}
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("cleanup did not stop with its context")
			}
			n := del.runs()
			time.Sleep(20 * time.Millisecond)
			if del.runs() != n {
				t.Error("cleanup ran after it stopped")
			}
			del.mu.Lock()
			for _, c := range del.cutoffs {
				if !c.Equal(fixed) {
					t.Errorf("cutoff %s, want the current time %s", c, fixed)
				}
			}
			del.mu.Unlock()
			logMu.Lock()
			out := logs.String()
			logMu.Unlock()
			want := "idle sessions deleted"
			if failing {
				want = "session cleanup failed"
			}
			if !strings.Contains(out, want) {
				t.Errorf("log lacks %q:\n%s", want, out)
			}
			// Verifies: CON-APP-002 (Stream ends with the session): the
			// streams of exactly the deleted sessions end.
			wantEnded := events.ReasonSignedOut
			if failing {
				wantEnded = events.ReasonOpen
			}
			if r := endedSub.Reason(); r != wantEnded {
				t.Errorf("stream of the deleted session: %v, want %v", r, wantEnded)
			}
			if r := keptSub.Reason(); r != events.ReasonOpen {
				t.Errorf("stream of a kept session: %v, want open", r)
			}
		})
	}
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// subscribe opens a stream of a session of its own user on hub.
func subscribe(t *testing.T, hub *events.Hub, session uuid.UUID) *events.Subscription {
	t.Helper()
	sub, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: session}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	return sub
}
