package auth

import (
	"container/list"
	"sync"
	"time"
)

// The sign-in and recovery throttle of NFR-AUTH-005 (D-013).
const (
	// ThrottleFailures is the number of consecutive credential failures for
	// one username after which attempts are paused.
	ThrottleFailures = 5
	// ThrottleFirstPause is the first pause; each further failure doubles it.
	ThrottleFirstPause = 30 * time.Second
	// ThrottleMaxPause is the longest pause.
	ThrottleMaxPause = 15 * time.Minute
)

// throttleRetention is how long a username's failure streak is kept after
// the last attempt for it. It is longer than ThrottleMaxPause, so a running
// pause is never forgotten; a streak idle for that long is dropped, which
// only bounds memory: the next failures start a new streak.
const throttleRetention = 24 * time.Hour

// defaultThrottleKeys bounds the usernames a Throttle tracks.
const defaultThrottleKeys = 65536

// Throttle pauses sign-in and recovery attempts per username after repeated
// credential failures (NFR-AUTH-005). It lives in server memory
// (data-model.md: "Login throttle counters ... server memory") and is shared
// by every operation that checks a password or a reset code for a username,
// so their failures count together. Usernames are compared as UsernameKey
// compares them (FR-AUTH-002). It never looks at whether an account exists,
// so an unknown username is throttled exactly like a known one
// (NFR-SEC-003). It is safe for concurrent use.
//
// Rules: after ThrottleFailures consecutive failures the username is paused
// for ThrottleFirstPause; every further failure starts a pause twice as long
// as the previous one, at most ThrottleMaxPause. A success clears the streak.
// During a pause, Begin refuses every attempt, so its credential is never
// evaluated.
//
// Attempts running at the same time count as pending failures: at most
// ThrottleFailures minus the recorded failures (at least one) may be in
// flight for a username, so parallel requests cannot evaluate more guesses
// than the rule allows. A refused attempt waits a second.
//
// No library models this rule (golang.org/x/time/rate is a token bucket
// without failure streaks or growing pauses), so it is written here. Memory
// is bounded: at most maxKeys usernames are tracked, the least recently
// attempted dropped first (never one with an attempt in flight), and streaks
// idle for throttleRetention are dropped. Dropping a streak only makes the
// throttle more lenient for that username; filling the table from one
// address takes over 18 hours at the per-source rate limit (NFR-SEC-001).
type Throttle struct {
	now     func() time.Time
	maxKeys int

	mu      sync.Mutex
	entries map[string]*list.Element // of *throttleEntry
	lru     *list.List               // front: most recently touched
}

type throttleEntry struct {
	key        string
	failures   int
	pauseUntil time.Time
	lastPause  time.Duration
	touched    time.Time
	inFlight   int
}

// NewThrottle returns an empty throttle reading time from now (time.Now when
// nil).
func NewThrottle(now func() time.Time) *Throttle {
	if now == nil {
		now = time.Now
	}
	return &Throttle{now: now, maxKeys: defaultThrottleKeys, entries: map[string]*list.Element{}, lru: list.New()}
}

// Attempt is one admitted credential check. Exactly one of Fail, Succeed or
// Abort ends it; later calls do nothing, so `defer a.Abort()` is safe.
type Attempt struct {
	t    *Throttle
	key  string
	done bool
}

// Begin admits an attempt for username, or reports how long until one can be
// admitted. A refused attempt must be answered 429 throttled with that wait
// in Retry-After, without evaluating its credential.
func (t *Throttle) Begin(username string) (*Attempt, time.Duration, bool) {
	key := UsernameKey(username)
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.expire(now)
	e := t.entry(key, now)
	if now.Before(e.pauseUntil) {
		return nil, e.pauseUntil.Sub(now), false
	}
	if e.inFlight >= max(ThrottleFailures-e.failures, 1) {
		return nil, time.Second, false
	}
	e.inFlight++
	return &Attempt{t: t, key: key}, 0, true
}

// Fail records an evaluated credential failure.
func (a *Attempt) Fail() {
	a.finish(func(e *throttleEntry, now time.Time) {
		e.failures++
		if e.failures >= ThrottleFailures {
			pause := ThrottleFirstPause
			if e.lastPause > 0 {
				pause = min(2*e.lastPause, ThrottleMaxPause)
			}
			e.lastPause = pause
			e.pauseUntil = now.Add(pause)
		}
	})
}

// Succeed records a successful sign-in or recovery: the streak is cleared.
func (a *Attempt) Succeed() {
	a.finish(func(e *throttleEntry, _ time.Time) {
		e.failures, e.lastPause, e.pauseUntil = 0, 0, time.Time{}
	})
}

// Abort ends an attempt whose credential was not evaluated (for example the
// database or the password hashing was unavailable). It changes no count:
// only evaluated failures do (NFR-AUTH-005).
func (a *Attempt) Abort() {
	a.finish(func(*throttleEntry, time.Time) {})
}

// Clear clears the failure streak of username, as a successful attempt
// does, without an attempt of its own. It serves the successful recovery
// that names no username, the recovery link: the server clears the streak
// of the link's account after the recovery commits (NFR-AUTH-005).
// Attempts in flight keep their entry and finish normally.
func (t *Throttle) Clear(username string) {
	key := UsernameKey(username)
	t.mu.Lock()
	defer t.mu.Unlock()
	el, ok := t.entries[key]
	if !ok {
		return
	}
	e := el.Value.(*throttleEntry)
	e.failures, e.lastPause, e.pauseUntil = 0, 0, time.Time{}
	if e.inFlight == 0 {
		t.remove(el)
	}
}

func (a *Attempt) finish(f func(*throttleEntry, time.Time)) {
	if a == nil || a.done {
		return
	}
	a.done = true
	t := a.t
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	el, ok := t.entries[a.key]
	if !ok { // cannot happen: an entry with an attempt in flight is kept
		return
	}
	e := el.Value.(*throttleEntry)
	e.inFlight--
	f(e, now)
	e.touched = now
	t.lru.MoveToFront(el)
	if e.failures == 0 && e.inFlight == 0 {
		t.remove(el)
	}
}

// entry returns the entry of key, marked as touched now, creating it and
// making room when needed. The list stays ordered by touched.
func (t *Throttle) entry(key string, now time.Time) *throttleEntry {
	if el, ok := t.entries[key]; ok {
		t.lru.MoveToFront(el)
		e := el.Value.(*throttleEntry)
		e.touched = now
		return e
	}
	for el := t.lru.Back(); el != nil && len(t.entries) >= t.maxKeys; {
		prev := el.Prev()
		if el.Value.(*throttleEntry).inFlight == 0 {
			t.remove(el)
		}
		el = prev
	}
	e := &throttleEntry{key: key, touched: now}
	t.entries[key] = t.lru.PushFront(e)
	return e
}

// expire drops the streaks untouched for throttleRetention, oldest first.
func (t *Throttle) expire(now time.Time) {
	for el := t.lru.Back(); el != nil; {
		e := el.Value.(*throttleEntry)
		if now.Sub(e.touched) < throttleRetention {
			return // the list is ordered by touched
		}
		prev := el.Prev()
		if e.inFlight == 0 {
			t.remove(el)
		}
		el = prev
	}
}

func (t *Throttle) remove(el *list.Element) {
	delete(t.entries, el.Value.(*throttleEntry).key)
	t.lru.Remove(el)
}

// size returns the number of tracked usernames, for tests.
func (t *Throttle) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}
