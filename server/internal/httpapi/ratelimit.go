package httpapi

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// rateLimiter limits requests per key, in server memory (data-model.md "not
// in the database", NFR-SEC-001). Each key has a token bucket from
// golang.org/x/time/rate: it may send perMinute requests at once and regains
// one request every minute/perMinute. This type only keeps the buckets per
// key and bounds their memory.
//
// Memory is bounded: a bucket that is full again is the same as none, so it
// is deleted (a sweep at most once a minute), and at most maxKeys buckets
// are held. When a new key arrives while maxKeys buckets are held, a sweep
// runs at most once per forcedSweepInterval; otherwise, or when the sweep
// frees nothing, arbitrary buckets are dropped, which only ever makes the
// limit more lenient for them. So a flood of new keys costs no full sweep
// per request under the lock.
type rateLimiter struct {
	limit   rate.Limit
	burst   int
	maxKeys int
	now     func() time.Time

	mu              sync.Mutex
	buckets         map[string]*rate.Limiter
	lastSweep       time.Time
	lastForcedSweep time.Time
	sweeps          int // for tests
}

// rateWindow is the period the configured limits are counted in.
const rateWindow = time.Minute

// defaultMaxRateKeys bounds the buckets of one limiter (a few MiB).
const defaultMaxRateKeys = 65536

// forcedSweepInterval is the shortest time between two sweeps forced by a
// full map.
const forcedSweepInterval = time.Second

// newRateLimiter allows perMinute requests per key and minute; perMinute
// must be positive.
func newRateLimiter(perMinute int, now func() time.Time) *rateLimiter {
	return &rateLimiter{
		limit:   rate.Limit(float64(perMinute) / rateWindow.Seconds()),
		burst:   perMinute,
		maxKeys: defaultMaxRateKeys,
		now:     now,
		buckets: map[string]*rate.Limiter{},
	}
}

// allow takes one request for key. When none is left it reports false and
// how long until the next request is allowed.
func (l *rateLimiter) allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.take(l.bucket(key, now), now)
}

// check reports whether key could take a request now, without taking it.
func (l *rateLimiter) check(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, found := l.buckets[key]
	if !found {
		return true, 0
	}
	r := b.ReserveN(now, 1)
	if !r.OK() {
		return false, rateWindow
	}
	retryAfter = r.DelayFrom(now)
	r.CancelAt(now) // only a look: give the request back
	return retryAfter <= 0, max(retryAfter, 0)
}

func (l *rateLimiter) take(b *rate.Limiter, now time.Time) (bool, time.Duration) {
	r := b.ReserveN(now, 1)
	if !r.OK() {
		return false, rateWindow
	}
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now) // a refused request takes no token
		return false, d
	}
	return true, 0
}

// bucket returns key's bucket, creating it within the key bound.
func (l *rateLimiter) bucket(key string, now time.Time) *rate.Limiter {
	if now.Sub(l.lastSweep) >= rateWindow {
		l.sweep(now)
	}
	if b, found := l.buckets[key]; found {
		return b
	}
	if len(l.buckets) >= l.maxKeys {
		if now.Sub(l.lastForcedSweep) >= forcedSweepInterval {
			l.lastForcedSweep = now
			l.sweep(now)
		}
		for k := range l.buckets {
			if len(l.buckets) < l.maxKeys {
				break
			}
			delete(l.buckets, k)
		}
	}
	b := rate.NewLimiter(l.limit, l.burst)
	l.buckets[key] = b
	return b
}

// sweep deletes the buckets that are full again.
func (l *rateLimiter) sweep(now time.Time) {
	l.lastSweep = now
	l.sweeps++
	for k, b := range l.buckets {
		// The tolerance absorbs floating-point error in the refill.
		if b.TokensAt(now) >= float64(l.burst)-1e-6 {
			delete(l.buckets, k)
		}
	}
}

// size returns the number of buckets held, for tests.
func (l *rateLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// sweepCount returns the number of sweeps run, for tests.
func (l *rateLimiter) sweepCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sweeps
}
