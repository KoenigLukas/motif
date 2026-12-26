package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// QueryTimeout bounds the database work of one handler or one step of a
// background job, so an unreachable database answers 503 (or fails the
// step) instead of holding it (NFR-AUTH-006).
const QueryTimeout = 5 * time.Second

// RollbackLive rolls tx back on a context that the end of ctx (the request
// or the timeout) does not cancel, bounded by its own QueryTimeout, so the
// rollback is still sent but cannot hang. After a commit it is a no-op.
func RollbackLive(tx pgx.Tx, ctx context.Context) { //nolint:revive // the context follows the transaction it belongs to
	RollbackWithin(tx, ctx, QueryTimeout)
}

// RollbackWithin is RollbackLive bounded by timeout instead of QueryTimeout,
// for a background step with a database budget of its own.
func RollbackWithin(tx pgx.Tx, ctx context.Context, timeout time.Duration) { //nolint:revive // the context follows the transaction it belongs to
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	_ = tx.Rollback(rctx)
}
