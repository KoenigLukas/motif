package auth

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fail runs one admitted attempt for username that fails.
func fail(t *testing.T, th *Throttle, username string) {
	t.Helper()
	a, wait, ok := th.Begin(username)
	if !ok {
		t.Fatalf("Begin(%q) refused, wait %s", username, wait)
	}
	a.Fail()
}

func wantPaused(t *testing.T, th *Throttle, username string, wait time.Duration) {
	t.Helper()
	if _, got, ok := th.Begin(username); ok || got != wait {
		t.Fatalf("Begin(%q) = ok %v, wait %s; want refused for %s", username, ok, got, wait)
	}
}

// Verifies: NFR-AUTH-005 (Throttling after repeated failures: five
// consecutive failures pause the username for 30 seconds, other usernames are
// unaffected, a correct attempt after the pause succeeds and clears the
// streak; usernames compare case-insensitively)
func TestThrottlePausesAfterFiveFailures(t *testing.T) {
	clock := newFakeClock()
	th := NewThrottle(clock.Now)
	for range ThrottleFailures - 1 {
		fail(t, th, "Anna")
	}
	// The fifth failure may come from recovery: same throttle, same key.
	fail(t, th, "ANNA")
	wantPaused(t, th, "anna", 30*time.Second)
	clock.Advance(10 * time.Second)
	wantPaused(t, th, "Anna", 20*time.Second)

	// Another account is not affected.
	a, _, ok := th.Begin("bert")
	if !ok {
		t.Fatal("another username is throttled")
	}
	a.Succeed()

	clock.Advance(20 * time.Second)
	a, _, ok = th.Begin("Anna")
	if !ok {
		t.Fatal("still throttled after 30 seconds")
	}
	a.Succeed()
	// The streak is cleared: four failures do not pause.
	for range ThrottleFailures - 1 {
		fail(t, th, "anna")
	}
	if _, _, ok := th.Begin("anna"); !ok {
		t.Error("a success did not clear the streak")
	}
}

// Verifies: NFR-AUTH-005 (a successful recovery clears the failure streak,
// also one through a recovery link, which names no username: Clear ends a
// running pause and resets the pause length; usernames compare
// case-insensitively; other usernames are unaffected)
func TestThrottleClear(t *testing.T) {
	clock := newFakeClock()
	th := NewThrottle(clock.Now)
	th.Clear("nobody") // no entry: nothing to do
	for range ThrottleFailures {
		fail(t, th, "Anna")
		fail(t, th, "bert")
	}
	wantPaused(t, th, "anna", ThrottleFirstPause)
	th.Clear("ANNA")
	// Evaluated again, and the next pause starts at 30 s, not 60 s.
	for range ThrottleFailures {
		fail(t, th, "anna")
	}
	wantPaused(t, th, "anna", ThrottleFirstPause)
	wantPaused(t, th, "bert", ThrottleFirstPause)

	// An attempt in flight keeps its entry and finishes normally.
	th.Clear("anna")
	a, _, ok := th.Begin("anna")
	if !ok {
		t.Fatal("Begin refused after Clear")
	}
	th.Clear("anna")
	a.Fail()
	if th.size() != 2 { // anna (one failure) and bert
		t.Errorf("tracked usernames = %d, want 2", th.size())
	}
}

// Verifies: NFR-AUTH-005 (Further failures increase the pause up to fifteen
// minutes: 60, 120, 240, 480 and 900 seconds, then 900 until a success)
func TestThrottlePauseDoubles(t *testing.T) {
	clock := newFakeClock()
	th := NewThrottle(clock.Now)
	for range ThrottleFailures {
		fail(t, th, "anna")
	}
	wantPaused(t, th, "anna", 30*time.Second)
	pause := 30 * time.Second
	for _, want := range []time.Duration{60, 120, 240, 480, 900, 900, 900} {
		clock.Advance(pause)
		fail(t, th, "anna")
		pause = want * time.Second
		wantPaused(t, th, "anna", pause)
	}
	clock.Advance(pause)
	a, _, ok := th.Begin("anna")
	if !ok {
		t.Fatal("throttled after the pause")
	}
	a.Succeed()
	for range ThrottleFailures {
		fail(t, th, "anna")
	}
	wantPaused(t, th, "anna", 30*time.Second) // a new streak starts at 30 s
}

// Parallel attempts cannot evaluate more guesses than the rule allows.
//
// Verifies: NFR-AUTH-005 (at most five evaluated failures before the pause)
func TestThrottleBoundsAttemptsInFlight(t *testing.T) {
	clock := newFakeClock()
	th := NewThrottle(clock.Now)
	var running []*Attempt
	for range ThrottleFailures {
		a, _, ok := th.Begin("anna")
		if !ok {
			t.Fatal("refused below the limit")
		}
		running = append(running, a)
	}
	if _, wait, ok := th.Begin("anna"); ok || wait != time.Second {
		t.Fatalf("sixth parallel attempt = ok %v, wait %s; want refused for 1s", ok, wait)
	}
	for _, a := range running[:4] {
		a.Fail()
	}
	// Four failures recorded, one attempt still running: none admitted.
	if _, _, ok := th.Begin("anna"); ok {
		t.Fatal("an attempt beyond the fifth was admitted")
	}
	running[4].Fail()
	wantPaused(t, th, "anna", 30*time.Second)
	clock.Advance(30 * time.Second)
	// After a pause only one attempt at a time.
	a, _, ok := th.Begin("anna")
	if !ok {
		t.Fatal("refused after the pause")
	}
	if _, _, ok := th.Begin("anna"); ok {
		t.Fatal("two attempts in flight after a pause")
	}
	a.Succeed()
}

// Memory stays bounded: idle streaks expire and at most maxKeys usernames
// are tracked, never dropping one with an attempt in flight.
func TestThrottleMemoryIsBounded(t *testing.T) {
	clock := newFakeClock()
	th := NewThrottle(clock.Now)
	th.maxKeys = 10
	held, _, ok := th.Begin("held")
	if !ok {
		t.Fatal("refused")
	}
	for i := range 100 {
		fail(t, th, fmt.Sprintf("user-%d", i))
	}
	if n := th.size(); n != th.maxKeys {
		t.Errorf("tracked usernames = %d, want %d", n, th.maxKeys)
	}
	if _, ok := th.entries["held"]; !ok {
		t.Error("an entry with an attempt in flight was dropped")
	}
	held.Abort()

	clock.Advance(throttleRetention)
	if _, _, ok := th.Begin("someone"); !ok {
		t.Fatal("refused")
	}
	if n := th.size(); n != 1 {
		t.Errorf("tracked usernames after the retention = %d, want 1 (the new attempt)", n)
	}
}
