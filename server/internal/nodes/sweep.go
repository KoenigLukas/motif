package nodes

import (
	"context"
	"time"
)

// SweepInterval returns how often to call Sweep for the timeout: a tenth of
// it, between 100 ms and 1 s, so a speaker is reported offline soon after
// the timeout without busy work.
func SweepInterval(timeout time.Duration) time.Duration {
	return min(max(timeout/10, 100*time.Millisecond), time.Second)
}

// Run sweeps every interval until ctx ends (NFR-DISC-001).
func (l *Liveness) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.Sweep()
		}
	}
}
