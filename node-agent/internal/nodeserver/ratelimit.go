package nodeserver

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Default request rates per source address and minute (NFR-SEC-001,
// node-api.yaml "Request rules"): the pinned server control key gets the
// rate of an authenticated caller, every other caller that of an
// unauthenticated one.
const (
	DefaultControllerPerMinute = 600
	DefaultOthersPerMinute     = 60
)

// rateWindow is the period the limits are counted in.
const rateWindow = time.Minute

// maxRateSources bounds the buckets one limiter holds.
const maxRateSources = 4096

// sourceLimiter limits requests per source address with one token bucket
// each: a source may send perMinute requests at once and regains one every
// minute/perMinute. A bucket that is full again is the same as none, so a
// sweep at most once a minute deletes it; at the bound, arbitrary buckets
// are dropped, which only makes the limit more lenient for them.
type sourceLimiter struct {
	limit rate.Limit
	burst int
	now   func() time.Time

	mu        sync.Mutex
	buckets   map[string]*rate.Limiter
	lastSweep time.Time
}

func newSourceLimiter(perMinute int, now func() time.Time) *sourceLimiter {
	return &sourceLimiter{
		limit:   rate.Limit(float64(perMinute) / rateWindow.Seconds()),
		burst:   perMinute,
		now:     now,
		buckets: map[string]*rate.Limiter{},
	}
}

// allow takes one request for source. When none is left it reports false
// and how long until the next request is allowed; a refused request takes
// no token.
func (l *sourceLimiter) allow(source string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) >= rateWindow {
		l.lastSweep = now
		for k, b := range l.buckets {
			if b.TokensAt(now) >= float64(l.burst)-1e-6 {
				delete(l.buckets, k)
			}
		}
	}
	b, found := l.buckets[source]
	if !found {
		for k := range l.buckets {
			if len(l.buckets) < maxRateSources {
				break
			}
			delete(l.buckets, k)
		}
		b = rate.NewLimiter(l.limit, l.burst)
		l.buckets[source] = b
	}
	r := b.ReserveN(now, 1)
	if !r.OK() {
		return false, rateWindow
	}
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// sourceOf is the caller's IP address without the port.
func sourceOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limit answers 429 rate_limited with Retry-After (whole seconds, at least
// one) once the caller's source address has used its rate: the controller
// rate for the pinned server control key, the others' rate for any other
// caller, counted before authentication so a flood of refused calls is
// limited too.
func (s *Server) limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l := s.others
		if s.controllerAllowed(r) {
			l = s.controller
		}
		if ok, wait := l.allow(sourceOf(r)); !ok {
			secs := max(int(math.Ceil(wait.Seconds())), 1)
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			s.writeError(w, codeRateLimited, "Too many requests from this address; retry later.", false)
			return
		}
		next.ServeHTTP(w, r)
	})
}
