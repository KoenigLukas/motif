package playback

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeDeadlines is a DeadlineStore in memory.
type fakeDeadlines struct {
	mu        sync.Mutex
	deadlines map[uuid.UUID]time.Time
	failDue   error
	failNext  error
}

func (f *fakeDeadlines) DueSessions(_ context.Context, now time.Time) ([]uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDue != nil {
		return nil, f.failDue
	}
	var out []uuid.UUID
	for id, at := range f.deadlines {
		if !at.After(now) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeDeadlines) NextDeadline(context.Context) (time.Time, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		return time.Time{}, false, f.failNext
	}
	var next time.Time
	found := false
	for _, at := range f.deadlines {
		if !found || at.Before(next) {
			next, found = at, true
		}
	}
	return next, found, nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Verifies: IR-PLAY-003 (a missing source past its wait ends the session),
// FR-AUDIO-016 (grace expiry ends it), FR-PLAY-011
func TestDeadlinesPass(t *testing.T) {
	base := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return base }
	due, later := uuid.New(), uuid.New()
	errBoom := errors.New("boom")
	tests := []struct {
		name      string
		store     *fakeDeadlines
		endErr    error
		wantEnded []uuid.UUID
		wantWait  time.Duration
	}{
		{"nothing set", &fakeDeadlines{}, nil, nil, DeadlineMaxWait},
		{
			"one due, one later", &fakeDeadlines{deadlines: map[uuid.UUID]time.Time{due: base.Add(-time.Second), later: base.Add(5 * time.Second)}},
			nil, []uuid.UUID{due}, 5 * time.Second,
		},
		{
			"far deadline waits at most the max", &fakeDeadlines{deadlines: map[uuid.UUID]time.Time{later: base.Add(time.Hour)}},
			nil, nil, DeadlineMaxWait,
		},
		{
			"end fails: retry soon", &fakeDeadlines{deadlines: map[uuid.UUID]time.Time{due: base}},
			errBoom, []uuid.UUID{due}, DeadlineRetryWait,
		},
		{"read fails: retry soon", &fakeDeadlines{failDue: errBoom}, nil, nil, DeadlineRetryWait},
		{"next fails: retry soon", &fakeDeadlines{failNext: errBoom}, nil, nil, DeadlineRetryWait},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := NewDeadlines()
			var ended []uuid.UUID
			d.Bind(tc.store, func(_ context.Context, id uuid.UUID) error {
				ended = append(ended, id)
				tc.store.mu.Lock()
				if tc.endErr == nil {
					delete(tc.store.deadlines, id)
				}
				tc.store.mu.Unlock()
				return tc.endErr
			})
			got := d.Pass(t.Context(), now, quiet())
			if got != tc.wantWait {
				t.Errorf("wait = %s, want %s", got, tc.wantWait)
			}
			if len(ended) != len(tc.wantEnded) || (len(ended) > 0 && ended[0] != tc.wantEnded[0]) {
				t.Errorf("ended = %v, want %v", ended, tc.wantEnded)
			}
		})
	}
}

// Run ends a due session after a kick and returns when its context ends.
func TestDeadlinesRunEndsOnKick(t *testing.T) {
	var mu sync.Mutex
	at := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return at }
	id := uuid.New()
	store := &fakeDeadlines{deadlines: map[uuid.UUID]time.Time{id: at.Add(time.Hour)}}
	ended := make(chan uuid.UUID, 1)
	d := NewDeadlines()
	d.Bind(store, func(_ context.Context, sid uuid.UUID) error {
		store.mu.Lock()
		delete(store.deadlines, sid)
		store.mu.Unlock()
		ended <- sid
		return nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); d.Run(ctx, now, quiet()) }()
	mu.Lock()
	at = at.Add(2 * time.Hour)
	mu.Unlock()
	d.Kick()
	select {
	case got := <-ended:
		if got != id {
			t.Errorf("ended %s, want %s", got, id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the kicked job did not end the due session")
	}
	cancel()
	<-done
}

// Verifies: IR-PLAY-003 (a repeated event ID is seen; a dropped one is not),
// D-067 (the granted incarnation only grows)
func TestRegistryEventsAndGrants(t *testing.T) {
	r := NewRegistry(0)
	s, ev, sp := uuid.New(), uuid.New(), uuid.New()
	if r.EventSeen(s, ev) || r.Len() != 0 {
		t.Fatal("EventSeen of an unknown session is true or created state")
	}
	r.DropEvent(s, ev)
	if _, ok := r.Granted(s, sp); ok || r.Len() != 0 {
		t.Fatal("Granted of an unknown session found a grant or created state")
	}
	if !r.AcceptEvent(s, ev) || !r.EventSeen(s, ev) {
		t.Fatal("an accepted event is not seen")
	}
	r.DropEvent(s, ev)
	if r.EventSeen(s, ev) || !r.AcceptEvent(s, ev) {
		t.Fatal("a dropped event is still seen")
	}
	r.SetGranted(s, sp, 5, time.Unix(1, 0))
	r.SetGranted(s, sp, 3, time.Unix(2, 0))
	if got, ok := r.Granted(s, sp); !ok || got != 5 {
		t.Errorf("Granted = %d, %v; want 5", got, ok)
	}
	r.Forget(s)
	if _, ok := r.Granted(s, sp); ok {
		t.Error("a forgotten session keeps its grants")
	}
}
