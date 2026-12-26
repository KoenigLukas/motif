package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// fakeTx records how runTx ends a transaction. Only Commit and Rollback are
// implemented; any other call panics on the nil embedded pgx.Tx.
type fakeTx struct {
	pgx.Tx
	commitErr error
	commits   int
	rollbacks int
	// rollbackCtxErr is the error of the context Rollback got, when it ran.
	rollbackCtxErr error
	// rollbackHasDeadline: the Rollback context is bounded (store.RollbackLive).
	rollbackHasDeadline bool
	// committedFirst: Commit ran before the (no-op) Rollback.
	committedFirst bool
}

func (t *fakeTx) Commit(context.Context) error {
	t.commits++
	return t.commitErr
}

func (t *fakeTx) Rollback(ctx context.Context) error {
	t.rollbacks++
	t.rollbackCtxErr = ctx.Err()
	_, t.rollbackHasDeadline = ctx.Deadline()
	t.committedFirst = t.commits > 0
	return nil
}

type fakeBeginner struct {
	tx      *fakeTx
	err     error
	gotOpts pgx.TxOptions
}

func (b *fakeBeginner) BeginTx(_ context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	b.gotOpts = opts
	if b.err != nil {
		return nil, b.err
	}
	return b.tx, nil
}

// TestRunTx covers the transaction scaffold of inTx and readTx (FEAT-069,
// audit A-05): the commit, the rollback after an error or an answer, the
// rollback on an ended context, and the store-failure answers.
func TestRunTx(t *testing.T) {
	dbDown := fmt.Errorf("dial: %w", context.DeadlineExceeded)
	tests := []struct {
		name string
		// cancelRequest cancels the request's context inside f.
		cancelRequest bool
		beginErr      error
		commitErr     error
		fErr          error
		wantCalled    bool
		wantResult    int
		wantAnswer    *apiError
		wantCode      errcode.Code // of a store-failure answer
		wantCommits   int
		wantRollbacks int
		wantLogged    bool
	}{
		{name: "success commits, then the rollback is a no-op", wantCalled: true, wantResult: 42, wantCommits: 1, wantRollbacks: 1},
		{name: "an error of f rolls back and answers the store failure", fErr: errors.New("boom"), wantCalled: true,
			wantCode: errcode.InternalError, wantRollbacks: 1, wantLogged: true},
		{name: "an answer of f rolls back and passes through unlogged", fErr: txRefusal(errNotFound), wantCalled: true,
			wantAnswer: &errNotFound, wantRollbacks: 1},
		{name: "a wrapped answer passes through too", fErr: fmt.Errorf("gate: %w", txRefusal(errQueueNotActive)), wantCalled: true,
			wantAnswer: &errQueueNotActive, wantRollbacks: 1},
		{name: "a failed commit answers the store failure", commitErr: dbDown, wantCalled: true,
			wantCode: errcode.DatabaseUnavailable, wantCommits: 1, wantRollbacks: 1, wantLogged: true},
		{name: "the rollback is sent on a live context after the request ended", cancelRequest: true, fErr: context.Canceled,
			wantCalled: true, wantCode: errcode.InternalError, wantRollbacks: 1, wantLogged: true},
		{name: "a failed begin answers the store failure and skips f", beginErr: dbDown,
			wantCode: errcode.DatabaseUnavailable, wantLogged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			tx := &fakeTx{commitErr: tt.commitErr}
			b := &fakeBeginner{tx: tx, err: tt.beginErr}
			called := false
			got, answer := runTx(ctx, b, db.New(nil), log, "testOp", readSnapshot, func(dctx context.Context, q *db.Queries) (int, error) {
				called = true
				if q == nil {
					t.Error("f got nil queries")
				}
				if _, ok := dctx.Deadline(); !ok {
					t.Error("f's context has no deadline, want store.QueryTimeout")
				}
				if tt.cancelRequest {
					cancel()
					if dctx.Err() == nil {
						t.Error("f's context is live after the request ended")
					}
				}
				return 42, tt.fErr
			})

			if b.gotOpts != readSnapshot {
				t.Errorf("BeginTx options = %+v, want %+v", b.gotOpts, readSnapshot)
			}
			if called != tt.wantCalled {
				t.Errorf("f called = %v, want %v", called, tt.wantCalled)
			}
			switch {
			case tt.wantAnswer != nil:
				if answer == nil || answer.code != tt.wantAnswer.code || answer.msg != tt.wantAnswer.msg {
					t.Errorf("answer = %+v, want %+v", answer, tt.wantAnswer)
				}
			case tt.wantCode != "":
				if answer == nil || answer.code != tt.wantCode {
					t.Errorf("answer = %+v, want code %s", answer, tt.wantCode)
				}
			default:
				if answer != nil {
					t.Errorf("answer = %+v, want none", answer)
				}
				if got != tt.wantResult {
					t.Errorf("result = %d, want %d", got, tt.wantResult)
				}
			}
			if answer != nil && got != 0 {
				t.Errorf("result = %d with an answer, want the zero value", got)
			}
			if tx.commits != tt.wantCommits || tx.rollbacks != tt.wantRollbacks {
				t.Errorf("commits, rollbacks = %d, %d, want %d, %d", tx.commits, tx.rollbacks, tt.wantCommits, tt.wantRollbacks)
			}
			if tx.rollbacks > 0 && tx.rollbackCtxErr != nil {
				t.Errorf("Rollback got an ended context (%v), want one that is still live", tx.rollbackCtxErr)
			}
			if tx.rollbacks > 0 && !tx.rollbackHasDeadline {
				t.Error("Rollback got a context without a deadline, want its own store.QueryTimeout")
			}
			if tt.wantCommits > 0 && tx.rollbacks > 0 && !tx.committedFirst {
				t.Error("Rollback ran before Commit")
			}
			logged := bytes.Contains(logs.Bytes(), []byte("database operation failed"))
			if logged != tt.wantLogged {
				t.Errorf("store failure logged = %v, want %v; log: %s", logged, tt.wantLogged, logs.String())
			}
			if logged && !bytes.Contains(logs.Bytes(), []byte("operation=testOp")) {
				t.Errorf("log lacks the operation: %s", logs.String())
			}
			if !tt.wantLogged && logs.Len() > 0 {
				t.Errorf("unexpected log: %s", logs.String())
			}
		})
	}
}
