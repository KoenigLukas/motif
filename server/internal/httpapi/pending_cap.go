package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The pending-speaker cap (nodes.pending_max, NFR-SEC-001): registerNode
// refuses to create a new pending speaker while the cap is reached, so a
// LAN client cannot grow the pending list without limit. Known identities
// (pending, adopted, rejected) never meet the cap: only the insert of a new
// row is counted.

// pendingCapLockKey is the key of the transaction-level advisory lock that a
// registration takes before it counts the pending speakers and inserts a new
// one ("motifPEND"), so concurrent first contacts count one after the other
// and the cap is never overshot.
const pendingCapLockKey int64 = 0x4d52415350454e44

// Bounds of the Retry-After of a registration refused at the cap: the wait
// until the oldest pending speaker expires, at least a minute and at most an
// hour, because an administrator can free a place at any moment by adopting
// or rejecting a pending speaker.
const (
	pendingCapMinRetry = time.Minute
	pendingCapMaxRetry = time.Hour
)

// pendingCapLogEvery limits the log line of refusals at the cap, so a flood
// cannot fill the log.
const pendingCapLogEvery = time.Minute

// pendingTouchEvery is how often a contact of a pending speaker is written
// to its updated_at, the last contact the expiry sweep reads
// (TouchPendingSpeaker).
const pendingTouchEvery = time.Hour

// errPendingCapReached is a refusal at the cap before its Retry-After is set.
var errPendingCapReached = apiError{code: errcode.RateLimited, msg: "Too many speakers are waiting for adoption. Try again later."}

// pendingCapReached reports whether pending speakers already fill the cap.
func pendingCapReached(pending int64, maxPending int) bool {
	return pending >= int64(maxPending)
}

// pendingCapRetryAfter is the Retry-After of a refusal at the cap: the time
// until the oldest pending speaker, last seen at oldestSeen, reaches the
// expiry, within pendingCapMinRetry and pendingCapMaxRetry.
func pendingCapRetryAfter(oldestSeen, now time.Time, expiry time.Duration) time.Duration {
	return min(max(oldestSeen.Add(expiry).Sub(now), pendingCapMinRetry), pendingCapMaxRetry)
}

// logLimiter lets one log line through per interval and counts the events
// it held back, so a flood of refusals writes one line a minute.
type logLimiter struct {
	last atomic.Int64 // UnixNano of the last line; 0: none yet
	held atomic.Int64 // events since the last line
}

// allow records one event at now and reports whether a line may be written
// for it, with the number of events that line stands for (this one and the
// ones held back since the last line).
func (l *logLimiter) allow(now time.Time, every time.Duration) (bool, int64) {
	l.held.Add(1)
	t := now.UnixNano()
	for {
		prev := l.last.Load()
		if prev != 0 && t-prev < int64(every) {
			return false, 0
		}
		if l.last.CompareAndSwap(prev, t) {
			return true, l.held.Swap(0)
		}
	}
}

// newPendingSpeaker is the result of registerNew: the upsert's row, or none
// (found false) when another call inserted the identity meanwhile.
type newPendingSpeaker struct {
	row   db.RegisterPendingSpeakerRow
	found bool
}

// registerNew creates the pending speaker of an identity that had no row,
// under the cap: in one transaction it takes the cap lock, reads the
// identity again (found: no insert, the caller reads it as a known one),
// counts the pending speakers and, below the cap, runs the upsert. At the cap it
// answers 429 rate_limited with Retry-After (pendingCapRetryAfter) and logs
// at most one line a minute.
func (s *clientServer) registerNew(ctx context.Context, p db.RegisterPendingSpeakerParams) (newPendingSpeaker, *apiError) {
	return runTx(ctx, s.pool, s.queries, s.log, "registerNode", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (newPendingSpeaker, error) {
		if err := q.LockPendingSpeakerCap(ctx, pendingCapLockKey); err != nil {
			return newPendingSpeaker{}, err
		}
		// A concurrent first contact of the same identity may have inserted
		// it while this call waited for the lock: it is known now, so it is
		// read again and never counted against the cap.
		switch _, err := q.GetSpeakerByNodeIdentity(ctx, p.NodeIdentity); {
		case err == nil:
			return newPendingSpeaker{}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return newPendingSpeaker{}, err
		}
		st, err := q.PendingSpeakerCapState(ctx, p.Now)
		if err != nil {
			return newPendingSpeaker{}, err
		}
		if pendingCapReached(st.Pending, s.nodes.PendingMax) {
			if ok, n := s.capLog.allow(p.Now, pendingCapLogEvery); ok {
				s.log.LogAttrs(ctx, slog.LevelWarn, "pending speaker cap reached, registration refused",
					slog.Int("pending_max", s.nodes.PendingMax), slog.Int64("refused", n), slog.String("address", p.Address.String()))
			}
			refusal := errPendingCapReached
			refusal.retryAfter = pendingCapRetryAfter(st.OldestSeenAt, p.Now, s.nodes.PendingExpiry.Std())
			return newPendingSpeaker{}, txRefusal(refusal)
		}
		row, err := q.RegisterPendingSpeaker(ctx, p)
		switch {
		case err == nil:
			return newPendingSpeaker{row: row, found: true}, nil
		case errors.Is(err, pgx.ErrNoRows):
			return newPendingSpeaker{}, nil
		}
		return newPendingSpeaker{}, err
	})
}
