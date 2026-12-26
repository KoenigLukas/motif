package httpapi

import (
	"testing"
	"time"
)

// Verifies: NFR-SEC-001 (the pending-speaker cap refuses only at the cap;
// its Retry-After is the wait until the oldest pending speaker expires,
// between a minute and an hour; refusals are logged once a minute with the
// count held back)
func TestPendingCapDecision(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	const week = 7 * 24 * time.Hour
	for _, tc := range []struct {
		name       string
		pending    int64
		maxPending int
		oldestSeen time.Time
		wantRefuse bool
		wantRetry  time.Duration
	}{
		{name: "below the cap", pending: 99, maxPending: 100, oldestSeen: now, wantRetry: time.Hour},
		{name: "at the cap, oldest is new", pending: 100, maxPending: 100, oldestSeen: now, wantRefuse: true, wantRetry: time.Hour},
		{name: "above the cap, oldest expires in 10 minutes", pending: 101, maxPending: 100, oldestSeen: now.Add(-week + 10*time.Minute), wantRefuse: true, wantRetry: 10 * time.Minute},
		{name: "oldest already expired, sweep pending", pending: 1, maxPending: 1, oldestSeen: now.Add(-2 * week), wantRefuse: true, wantRetry: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pendingCapReached(tc.pending, tc.maxPending); got != tc.wantRefuse {
				t.Errorf("pendingCapReached(%d, %d) = %v, want %v", tc.pending, tc.maxPending, got, tc.wantRefuse)
			}
			if got := pendingCapRetryAfter(tc.oldestSeen, now, week); got != tc.wantRetry {
				t.Errorf("pendingCapRetryAfter = %s, want %s", got, tc.wantRetry)
			}
		})
	}

	var l logLimiter
	steps := []struct {
		after     time.Duration
		wantLog   bool
		wantCount int64
	}{
		{0, true, 1},
		{time.Second, false, 0},
		{59 * time.Second, false, 0},
		{time.Minute, true, 3},
		{time.Minute + time.Second, false, 0},
	}
	for _, s := range steps {
		ok, n := l.allow(now.Add(s.after), time.Minute)
		if ok != s.wantLog || n != s.wantCount {
			t.Errorf("allow at +%s = %v, %d; want %v, %d", s.after, ok, n, s.wantLog, s.wantCount)
		}
	}
}
