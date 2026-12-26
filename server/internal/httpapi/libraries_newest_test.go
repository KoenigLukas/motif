package httpapi

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// newestProbe is a store whose looks find what result returns, with an
// administrator listening.
type newestProbe struct {
	*NewestCovers
	clock  *testClock
	sub    *events.Subscription
	result func(ctx context.Context, l db.AudioLibrary) ([]string, error)
	stored map[uuid.UUID]db.AudioLibrary // what load reads
}

func newNewestProbe(t *testing.T) *newestProbe {
	t.Helper()
	p := &newestProbe{clock: newTestClock(), stored: map[uuid.UUID]db.AudioLibrary{}}
	hub := events.New(events.Options{Now: p.clock.Now})
	sub, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New(), Admin: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	p.sub = sub
	p.NewestCovers = NewNewestCovers(NewestCoversOptions{Events: hub, Now: p.clock.Now})
	p.load = func(_ context.Context, id uuid.UUID) (db.AudioLibrary, error) {
		l, ok := p.stored[id]
		if !ok {
			return l, errLibraryGone
		}
		return l, nil
	}
	p.changed = func(ctx context.Context, id uuid.UUID) {
		p.srv.publish(ctx, events.Changed(events.ResourceLibrary, id), events.Administrators())
	}
	p.find = func(ctx context.Context, l db.AudioLibrary) ([]string, error) { return p.result(ctx, l) }
	return p
}

func (p *newestProbe) library(root string) db.AudioLibrary {
	id := uuid.New()
	l := db.AudioLibrary{ID: pgtype.UUID{Bytes: id, Valid: true}, Kind: "server_folder", RootPath: root, Availability: "available"}
	p.stored[id] = l
	return l
}

// events is how many events came since the last call.
func (p *newestProbe) events() (n int) {
	for ; len(p.sub.Events()) > 0; n++ {
		<-p.sub.Events()
	}
	return n
}

// Verifies: FR-AUDIO-021 (a look is due at first, after more than 10 minutes
// and after a change by motif; a stale result is served meanwhile; an event
// only for another result; a failed look keeps the last result and is repeated
// after 1 minute, then every 10, until one succeeds or motif changes the files)
func TestNewestCoversDueLooks(t *testing.T) {
	p := newNewestProbe(t)
	lib := p.library("/music")
	found := func(ids ...string) func() ([]string, error) { return func() ([]string, error) { return ids, nil } }
	fails := func() ([]string, error) { return nil, errors.New("gone") }
	var result func() ([]string, error)
	p.result = func(context.Context, db.AudioLibrary) ([]string, error) { return result() }
	for _, step := range []struct {
		name    string
		later   time.Duration
		changed bool
		served  []string                 // by the request
		look    func() ([]string, error) // nil: the request starts none
		event   int
	}{
		{name: "first request", look: found("a", "b"), event: 1},
		{name: "re-read on the event", served: []string{"a", "b"}},
		{name: "after 10 minutes", later: newestCoversAge, served: []string{"a", "b"}},
		{name: "later", later: time.Second, served: []string{"a", "b"}, look: found("c", "a"), event: 1},
		{name: "same result", later: newestCoversAge + 1, served: []string{"c", "a"}, look: found("c", "a")},
		{name: "changed by motif", changed: true, served: []string{"c", "a"}, look: found("d"), event: 1},
		{name: "share dies", later: newestCoversAge + 1, served: []string{"d"}, look: fails},
		{name: "dead share", served: []string{"d"}},
		{name: "panic", later: newestCoversAge + 1, served: []string{"d"}, look: func() ([]string, error) { panic("boom") }},
		{name: "past the panic", served: []string{"d"}},
		{name: "covers removed", changed: true, served: []string{"d"}, look: found(), event: 1},
		{name: "none left"},
		{name: "covers back", changed: true, look: found("e"), event: 1},
		{name: "disks asleep", later: newestCoversAge + 1, served: []string{"e"}, look: fails},
		{name: "a minute later", later: newestCoversRetry, served: []string{"e"}},
		{name: "first retry", later: 1, served: []string{"e"}, look: fails},
		{name: "a minute after the retry", later: newestCoversRetry + 1, served: []string{"e"}},
		{name: "changed after the failure", changed: true, served: []string{"e"}, look: fails},
		{name: "still dead", later: newestCoversRetry + 1, served: []string{"e"}},
		{name: "awake", later: newestCoversAge, served: []string{"e"}, look: found("e")},
		{name: "change missed by a failed look", changed: true, served: []string{"e"}, look: fails},
		{name: "right after it", served: []string{"e"}},
		{name: "change found by the retry", later: newestCoversRetry + 1, served: []string{"e"}, look: found("f"), event: 1},
		{name: "retry settled it", later: newestCoversRetry + 1, served: []string{"f"}},
	} {
		p.clock.Advance(step.later)
		if step.changed {
			p.markChanged(lib.ID)
		}
		p.ask([]db.AudioLibrary{lib})
		if got := p.covers(lib); !slices.Equal(got, step.served) {
			t.Errorf("%s: served %v, want %v", step.name, got, step.served)
		}
		result = step.look
		if looked := p.lookNext(t.Context()); looked != (step.look != nil) {
			t.Fatalf("%s: a look = %v", step.name, looked)
		}
		if n := p.events(); n != step.event {
			t.Errorf("%s: %d events, want %d", step.name, n, step.event)
		}
	}
}

// Verifies: FR-AUDIO-021 (requests are answered while a look hangs; one
// library at a time; a change during a look leads to one more at the next
// request; the end of the server ends a look)
func TestNewestCoversRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newNewestProbe(t)
		one, two := p.library("/one"), p.library("/two")
		libs := []db.AudioLibrary{one, two}
		var looks []string
		running := 0
		release := make(chan struct{})
		p.result = func(ctx context.Context, l db.AudioLibrary) ([]string, error) {
			if running++; running > 1 {
				t.Error("two looks at once")
			}
			defer func() { running-- }()
			looks = append(looks, l.RootPath)
			select {
			case <-release:
				return []string{"a"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		wantLooks := func(step string, want ...string) {
			t.Helper()
			synctest.Wait()
			if !slices.Equal(looks, want) {
				t.Errorf("%s: looks %v, want %v", step, looks, want)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		ended := make(chan struct{})
		go func() { p.Run(ctx); close(ended) }()

		p.ask(libs)
		p.ask(libs)
		wantLooks("two requests", "/one")
		p.markChanged(one.ID)
		release <- struct{}{}
		wantLooks("the other library", "/one", "/two")
		if p.covers(one) == nil || p.covers(two) != nil {
			t.Errorf("covers = %v and %v, want only those of the first", p.covers(one), p.covers(two))
		}
		release <- struct{}{}
		wantLooks("no request since the change", "/one", "/two")
		p.ask(libs)
		wantLooks("changed during its look", "/one", "/two", "/one")

		// Nothing answers any more: the look ends at its deadline.
		begin := time.Now()
		p.markChanged(two.ID)
		p.ask(libs)
		time.Sleep(newestLookTime) // the bubble's clock
		wantLooks("after the deadline", "/one", "/two", "/one", "/two")
		if p.covers(one) == nil {
			t.Error("the look past its deadline dropped the last result")
		}

		cancel()
		<-ended
		if took := time.Since(begin); took != newestLookTime {
			t.Errorf("the end took %v", took-newestLookTime)
		}
	})
}

// Verifies: FR-AUDIO-021 (covers of a library's old place are never shown,
// whenever it is pointed elsewhere, and a deleted library leaves nothing)
func TestNewestCoversOfAnotherPlace(t *testing.T) {
	type state struct {
		*newestProbe
		lib, moved db.AudioLibrary
	}
	move := func(s *state) { s.stored[uuid.UUID(s.lib.ID.Bytes)] = s.moved }
	for _, tc := range []struct {
		name string
		// before runs between the request and the look, during inside it.
		before, during func(s *state)
		covers         []string // of the new place, after the look
		again          bool     // a look at it still waits
		gone           bool
	}{
		{name: "before the look", before: move, covers: []string{"/new"}},
		{name: "listed before the look", before: func(s *state) { move(s); s.ask([]db.AudioLibrary{s.moved}) }, covers: []string{"/new"}},
		{name: "during the look", during: move},
		{name: "listed during the look", during: func(s *state) { move(s); s.ask([]db.AudioLibrary{s.moved}) }, again: true},
		{name: "deleted before the look", before: func(s *state) { delete(s.stored, uuid.UUID(s.lib.ID.Bytes)) }, gone: true},
		{name: "forgotten while it waits", before: func(s *state) { s.forget(s.lib.ID) }, gone: true},
		{name: "forgotten during the look", during: func(s *state) { s.forget(s.lib.ID) }, gone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &state{newestProbe: newNewestProbe(t)}
			s.lib = s.library("/old")
			s.moved = s.lib
			s.moved.RootPath = "/new"
			s.result = func(_ context.Context, l db.AudioLibrary) ([]string, error) { return []string{l.RootPath}, nil }
			s.ask([]db.AudioLibrary{s.lib})
			s.lookNext(t.Context())
			if got := s.covers(s.moved); got != nil {
				t.Errorf("covers of the old place shown: %v", got)
			}

			s.markChanged(s.lib.ID)
			s.ask([]db.AudioLibrary{s.lib})
			if tc.before != nil {
				tc.before(s)
			}
			s.result = func(_ context.Context, l db.AudioLibrary) ([]string, error) {
				if tc.during != nil {
					tc.during(s)
				}
				return []string{l.RootPath}, nil
			}
			s.lookNext(t.Context())
			if got := s.covers(s.moved); !slices.Equal(got, tc.covers) {
				t.Errorf("covers of the new place = %v, want %v", got, tc.covers)
			}
			if len(s.libs) == 0 != tc.gone {
				t.Errorf("%d libraries known, want gone %v", len(s.libs), tc.gone)
			}
			tc.during = nil
			if again := s.lookNext(t.Context()); again != tc.again {
				t.Errorf("another look = %v, want %v", again, tc.again)
			}
		})
	}
}
