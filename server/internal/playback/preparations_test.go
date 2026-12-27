package playback

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
)

// preparationLog records what the job asked for, with the time since start.
type preparationLog struct {
	mu       sync.Mutex
	start    time.Time
	looks    map[uuid.UUID][]time.Duration
	released map[uuid.UUID]int
	// wait is the answer to every look.
	wait time.Duration
	// hang makes a look last until its context ends.
	hang bool
}

func (l *preparationLog) prepare(ctx context.Context, id uuid.UUID) time.Duration {
	l.mu.Lock()
	l.looks[id] = append(l.looks[id], time.Since(l.start))
	wait, hang := l.wait, l.hang
	l.mu.Unlock()
	if hang {
		<-ctx.Done()
	}
	return wait
}

func (l *preparationLog) release(id uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.released[id]++
}

func (l *preparationLog) want(t *testing.T, what string, id uuid.UUID, released int, looks ...time.Duration) {
	t.Helper()
	synctest.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	got := l.looks[id]
	if !slices.Equal(got, looks) || l.released[id] != released {
		t.Errorf("%s: looks at %v, released %d times, want %v and %d", what, got, l.released[id], looks, released)
	}
}

func startPreparations(t *testing.T) (*Preparations, *preparationLog, context.CancelFunc) {
	t.Helper()
	l := &preparationLog{start: time.Now(), looks: map[uuid.UUID][]time.Duration{}, released: map[uuid.UUID]int{}}
	p := NewPreparations(time.Second)
	p.Bind(l.prepare, l.release)
	ctx, cancel := context.WithCancel(t.Context())
	go p.Run(ctx, quiet())
	synctest.Wait()
	return p, l, cancel
}

// Verifies: FR-AUDIO-017 (ADR 0165: changes in a row lead to one look at the
// next item, a look can ask for another one, and an ended session gives its
// item up)
func TestPreparationsLooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, l, cancel := startPreparations(t)
		defer cancel()
		id := uuid.New()
		p.Kick(id)
		time.Sleep(300 * time.Millisecond)
		p.Kick(id)
		time.Sleep(time.Second)
		l.want(t, "two changes", id, 0, time.Second)

		l.mu.Lock()
		l.wait = 10 * time.Second
		l.mu.Unlock()
		time.Sleep(700 * time.Millisecond) // at 2 s
		p.Kick(id)
		time.Sleep(13 * time.Second)
		l.want(t, "a look that asks for another", id, 0, time.Second, 3*time.Second, 14*time.Second)

		p.Forget(id)
		l.want(t, "ended", id, 1, time.Second, 3*time.Second, 14*time.Second)
		time.Sleep(time.Minute)
		l.want(t, "long after the end", id, 1, time.Second, 3*time.Second, 14*time.Second)
	})
}

// Verifies: FR-AUDIO-017 (ADR 0165: a file that hangs holds up no other
// session, and the end of its session or of the server ends the look)
func TestPreparationsHangingLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, l, cancel := startPreparations(t)
		defer cancel()
		l.hang = true
		a, b := uuid.New(), uuid.New()
		p.Kick(a)
		time.Sleep(5 * time.Second)
		p.Kick(b)
		time.Sleep(2 * time.Second)
		l.want(t, "the other session", b, 0, 6*time.Second)
		p.Forget(a)
		l.want(t, "the ended session", a, 1, time.Second)
		cancel()
		l.want(t, "the server ended", b, 1, 6*time.Second)
	})
}

// Verifies: FR-AUDIO-017 (ADR 0165: a session that starts before the job
// runs is served once it does; without a job nothing is prepared)
func TestPreparationsBeforeRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &preparationLog{start: time.Now(), looks: map[uuid.UUID][]time.Duration{}, released: map[uuid.UUID]int{}}
		p := NewPreparations(0)
		id, gone := uuid.New(), uuid.New()
		p.Kick(id)
		p.Kick(gone)
		p.Forget(gone)
		p.Bind(l.prepare, l.release)
		ctx, cancel := context.WithCancel(t.Context())
		go p.Run(ctx, quiet())
		l.want(t, "kicked before", id, 0, 0)
		l.want(t, "ended before", gone, 0)
		cancel()
		l.want(t, "after the server", id, 1, 0)
	})
	var none *Preparations
	none.Kick(uuid.New())
	none.Forget(uuid.New())
}

// Verifies: FR-AUDIO-017 (ADR 0165: a look at a session that ended, as after
// a Kick that came too late, ends its routine as well)
func TestPreparationsNothingToPrepare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, l, cancel := startPreparations(t)
		defer cancel()
		l.wait = NothingToPrepare
		id := uuid.New()
		p.Kick(id)
		time.Sleep(2 * time.Second)
		l.want(t, "the look", id, 1, time.Second)
		if len(p.m) != 0 {
			t.Errorf("%d sessions left, want none", len(p.m))
		}
	})
}
