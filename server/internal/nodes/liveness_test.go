package nodes

import (
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type change struct {
	id     uuid.UUID
	online bool
}

type recorder struct {
	mu  sync.Mutex
	got []change
}

func (r *recorder) record(id uuid.UUID, online bool) {
	r.mu.Lock()
	r.got = append(r.got, change{id, online})
	r.mu.Unlock()
}

func (r *recorder) take() []change {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := r.got
	r.got = nil
	return got
}

func newTracker(timeout time.Duration) (*Liveness, *fakeClock, *recorder) {
	c := &fakeClock{t: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)}
	r := &recorder{}
	return NewLiveness(Options{Timeout: timeout, Now: c.Now, Changed: r.record}), c, r
}

var addr = netip.MustParseAddr("192.0.2.10")

// Verifies: FR-DISC-004, NFR-DISC-001 (online on a heartbeat, offline after
// the timeout and not before), NFR-DISC-002 (elapsed time of the injected
// monotonic clock only).
func TestOnlineAndOfflineAfterTimeout(t *testing.T) {
	l, c, r := newTracker(30 * time.Second)
	id := uuid.New()

	if l.Online(id) {
		t.Fatal("a speaker without a heartbeat is online")
	}
	l.Beat(id, addr, true)
	if !l.Online(id) {
		t.Fatal("not online after a heartbeat")
	}
	if got := r.take(); len(got) != 1 || got[0] != (change{id, true}) {
		t.Fatalf("events after the first heartbeat = %v, want one online", got)
	}

	c.Advance(29 * time.Second)
	if gone := l.Sweep(); len(gone) != 0 || !l.Online(id) {
		t.Fatalf("before the timeout: swept %v, online %v", gone, l.Online(id))
	}
	l.Beat(id, addr, false) // a heartbeat restarts the timeout and publishes nothing
	c.Advance(29 * time.Second)
	if !l.Online(id) || len(l.Sweep()) != 0 || len(r.take()) != 0 {
		t.Fatal("a heartbeat did not restart the timeout")
	}

	c.Advance(time.Second)
	if l.Online(id) {
		t.Fatal("still online at the timeout")
	}
	if gone := l.Sweep(); len(gone) != 1 || gone[0] != id {
		t.Fatalf("swept %v, want the speaker", gone)
	}
	if got := r.take(); len(got) != 1 || got[0] != (change{id, false}) {
		t.Fatalf("events after the timeout = %v, want one offline", got)
	}
	if len(l.Sweep()) != 0 || len(r.take()) != 0 {
		t.Fatal("offline published twice")
	}

	l.Beat(id, addr, true)
	if !l.Online(id) {
		t.Fatal("not online again after a heartbeat")
	}
	if got := r.take(); len(got) != 1 || got[0] != (change{id, true}) {
		t.Fatalf("events after returning = %v, want one online", got)
	}
}

func TestForgetPublishesNothingAndMakesOffline(t *testing.T) {
	l, _, r := newTracker(30 * time.Second)
	id := uuid.New()
	l.Beat(id, addr, true)
	r.take()
	l.Forget(id)
	if l.Online(id) || len(l.Sweep()) != 0 || len(r.take()) != 0 {
		t.Fatal("Forget left the speaker online or published")
	}
}

func TestConcurrentUse(_ *testing.T) {
	l, _, _ := newTracker(30 * time.Second)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			id := uuid.New()
			for range 100 {
				l.Beat(id, addr, false)
				l.Online(id)
				l.NeedsPersist(id, addr)
				l.Sweep()
			}
			l.Forget(id)
		})
	}
	wg.Wait()
}
