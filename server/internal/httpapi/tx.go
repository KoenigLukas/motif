package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The transaction scaffold of the handlers that run exactly one
// transaction and do nothing after its commit (FEAT-069, audit A-05). Go
// methods cannot have type parameters, so these are free functions.
//
// Transactions that publish after the commit, hold a session lock
// (LockPlaybackSession) or call a node stay explicit; they too roll back on
// store.RollbackLive on the context they began on, so every transaction of the
// package is cleaned up the same way.

// readSnapshot is the options of a read-only snapshot: every read of the
// body sees the same committed state.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// txBeginner starts a transaction: the *pgxpool.Pool of the server, or a
// fake in the unit tests.
type txBeginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// txAnswer is the error by which a transaction body ends with an answer of
// its operation (404, 403, a gate's refusal) instead of a store failure.
// Build it with txRefusal.
type txAnswer struct{ answer apiError }

func (a txAnswer) Error() string { return "answered " + string(a.answer.code) }

// txRefusal ends a transaction body with the answer e: the transaction rolls
// back, and inTx returns e as it is, without logging it.
func txRefusal(e apiError) error { return txAnswer{answer: e} }

// inTx runs f in one transaction of operation op on s's pool, begun with
// opts on a context bound by store.QueryTimeout, and returns f's result.
//
//   - f gets that bounded context and the queries on the transaction.
//   - When f returns a nil error, the transaction commits.
//   - When f returns txRefusal(e) (also wrapped), the transaction rolls back and
//     inTx returns e, unlogged: it is the operation's answer, not a fault.
//   - Any other error of f, a failed Begin and a failed Commit roll back
//     and return the store-failure answer (storeFailure on the request's
//     ctx: logged, 503 database_unavailable or 500 internal_error).
//
// The rollback (store.RollbackLive) runs on a context of its own, bounded by
// store.QueryTimeout and not cancelled with the bounded context, so it is still
// sent when the request or the timeout has ended; after a commit it is a
// no-op. A non-nil answer means f's result is the zero value.
func inTx[R any](ctx context.Context, s *appServer, op string, opts pgx.TxOptions, f func(ctx context.Context, q *db.Queries) (R, error)) (R, *apiError) {
	return runTx(ctx, s.pool, s.queries, s.log, op, opts, f)
}

// readTx is inTx in a read-only snapshot (readSnapshot).
func readTx[R any](ctx context.Context, s *appServer, op string, f func(ctx context.Context, q *db.Queries) (R, error)) (R, *apiError) {
	return inTx(ctx, s, op, readSnapshot, f)
}

// readFound is readTx for a reader of one item: load reports whether the
// item exists, and an item that does not is 404 not_found.
func readFound[R any](ctx context.Context, s *appServer, op string, load func(ctx context.Context, q *db.Queries) (R, bool, error)) (R, *apiError) {
	return readTx(ctx, s, op, func(ctx context.Context, q *db.Queries) (R, error) {
		r, ok, err := load(ctx, q)
		if err == nil && !ok {
			err = txRefusal(errNotFound)
		}
		return r, err
	})
}

// runTx is inTx on an explicit beginner, queries and logger.
func runTx[R any](ctx context.Context, b txBeginner, queries *db.Queries, log *slog.Logger, op string, opts pgx.TxOptions, f func(ctx context.Context, q *db.Queries) (R, error)) (R, *apiError) {
	var zero R
	fail := func(err error) (R, *apiError) {
		var a txAnswer
		if errors.As(err, &a) {
			return zero, &a.answer
		}
		e := storeFailure(ctx, log, op, err)
		return zero, &e
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := b.BeginTx(dctx, opts)
	if err != nil {
		return fail(err)
	}
	defer store.RollbackLive(tx, dctx)
	r, err := f(dctx, queries.WithTx(tx))
	if err == nil {
		err = tx.Commit(dctx)
	}
	if err != nil {
		return fail(err)
	}
	return r, nil
}
