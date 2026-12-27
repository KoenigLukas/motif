//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// txTestServer is an appServer on a new migrated database whose pool holds
// one connection, so a test sees whether inTx gave it back alive.
func txTestServer(t *testing.T) (*appServer, *bytes.Buffer) {
	t.Helper()
	_, dsn := storetest.MigratedDSN(t)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns, cfg.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return &appServer{pool: pool, queries: db.New(pool), log: log}, &logs
}

func backendPID(t *testing.T, pool *pgxpool.Pool) int32 {
	t.Helper()
	var pid int32
	if err := pool.QueryRow(t.Context(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return pid
}

// TestInTxWithPostgreSQL runs the transaction helper against real
// PostgreSQL (FEAT-069, audit A-05).
func TestInTxWithPostgreSQL(t *testing.T) {
	t.Parallel()
	t.Run("commit on success", func(t *testing.T) {
		s, logs := txTestServer(t)
		id := mustID(t)
		g, fail := inTx(t.Context(), s, "testCommit", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (db.InsertUserGroupRow, error) {
			g, err := q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: id, Name: "Committed"})
			if err != nil {
				return g, err
			}
			return g, q.InsertUserGroupPermissionSet(ctx, db.InsertUserGroupPermissionSetParams{ID: mustID(t), GroupID: id})
		})
		if fail != nil {
			t.Fatalf("answer = %+v, want none; log: %s", fail, logs.String())
		}
		if g.Name != "Committed" {
			t.Errorf("result = %+v", g)
		}
		if _, err := s.queries.ReadUserGroup(t.Context(), id); err != nil {
			t.Errorf("group after the commit: %v, want it stored", err)
		}
		if logs.Len() > 0 {
			t.Errorf("unexpected log: %s", logs.String())
		}
	})

	t.Run("a failed commit answers the store failure", func(t *testing.T) {
		s, logs := txTestServer(t)
		id := mustID(t)
		// A group without its permission set breaks a deferred constraint,
		// which PostgreSQL checks at the commit.
		_, fail := inTx(t.Context(), s, "testCommitFails", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (db.InsertUserGroupRow, error) {
			return q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: id, Name: "Unfinished"})
		})
		if fail == nil || fail.code != errcode.InternalError {
			t.Fatalf("answer = %+v, want internal_error", fail)
		}
		if _, err := s.queries.ReadUserGroup(t.Context(), id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("group after the failed commit: %v, want none", err)
		}
		if !bytes.Contains(logs.Bytes(), []byte("operation=testCommitFails")) {
			t.Errorf("store failure not logged: %s", logs.String())
		}
	})

	t.Run("an answer from f rolls back unlogged", func(t *testing.T) {
		s, logs := txTestServer(t)
		id := mustID(t)
		_, fail := inTx(t.Context(), s, "testRefuse", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (struct{}, error) {
			if _, err := q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: id, Name: "Refused"}); err != nil {
				return struct{}{}, err
			}
			return struct{}{}, txRefusal(errUserGroupNameTaken)
		})
		if fail == nil || fail.code != errUserGroupNameTaken.code {
			t.Fatalf("answer = %+v, want %+v", fail, errUserGroupNameTaken)
		}
		if _, err := s.queries.ReadUserGroup(t.Context(), id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("group after the answer: %v, want it rolled back", err)
		}
		if logs.Len() > 0 {
			t.Errorf("an answer was logged: %s", logs.String())
		}
	})

	t.Run("a store error rolls back and answers the store failure", func(t *testing.T) {
		s, logs := txTestServer(t)
		id := mustID(t)
		_, fail := inTx(t.Context(), s, "testError", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (struct{}, error) {
			if _, err := q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: id, Name: "Failed"}); err != nil {
				return struct{}{}, err
			}
			_, err := q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: id, Name: "Failed again"}) // duplicate key
			return struct{}{}, err
		})
		if fail == nil || fail.code != errcode.InternalError {
			t.Fatalf("answer = %+v, want internal_error", fail)
		}
		if _, err := s.queries.ReadUserGroup(t.Context(), id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("group after the error: %v, want it rolled back", err)
		}
		if !bytes.Contains(logs.Bytes(), []byte("operation=testError")) {
			t.Errorf("store failure not logged: %s", logs.String())
		}
	})

	t.Run("the rollback is sent after the request's context ended", func(t *testing.T) {
		s, _ := txTestServer(t)
		before := backendPID(t, s.pool)
		ctx, cancel := context.WithCancel(t.Context())
		id := mustID(t)
		_, fail := inTx(ctx, s, "testCancelled", pgx.TxOptions{}, func(dctx context.Context, q *db.Queries) (struct{}, error) {
			if _, err := q.InsertUserGroup(dctx, db.InsertUserGroupParams{ID: id, Name: "Abandoned"}); err != nil {
				return struct{}{}, err
			}
			cancel() // the client goes away; dctx ends with it
			return struct{}{}, txRefusal(errNotFound)
		})
		if fail == nil || fail.code != errcode.NotFound {
			t.Fatalf("answer = %+v, want not_found", fail)
		}
		// A rollback on the ended context would fail, and pgx would close
		// the connection; the same backend means the rollback went through.
		if after := backendPID(t, s.pool); after != before {
			t.Errorf("backend PID %d after the transaction, want %d: the rollback was not sent", after, before)
		}
		if _, err := s.queries.ReadUserGroup(t.Context(), id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("group after the ended request: %v, want it rolled back", err)
		}
	})

	t.Run("a failed begin answers database_unavailable", func(t *testing.T) {
		s, logs := txTestServer(t)
		s.pool.Close()
		called := false
		_, fail := readTx(t.Context(), s, "testBegin", func(context.Context, *db.Queries) (struct{}, error) {
			called = true
			return struct{}{}, nil
		})
		if fail == nil || fail.code != errcode.DatabaseUnavailable {
			t.Fatalf("answer = %+v, want database_unavailable", fail)
		}
		if called {
			t.Error("f ran without a transaction")
		}
		if !bytes.Contains(logs.Bytes(), []byte("operation=testBegin")) {
			t.Errorf("store failure not logged: %s", logs.String())
		}
	})

	t.Run("readFound answers not_found for a missing item, in a read-only snapshot", func(t *testing.T) {
		s, logs := txTestServer(t)
		missing := mustID(t)
		_, fail := readFound(t.Context(), s, "getUserGroup", func(ctx context.Context, q *db.Queries) (appapi.UserGroupDetail, bool, error) {
			return userGroupDetail(ctx, q, missing)
		})
		if fail == nil || fail.code != errcode.NotFound {
			t.Fatalf("answer = %+v, want not_found", fail)
		}
		_, fail = readTx(t.Context(), s, "testReadOnly", func(ctx context.Context, q *db.Queries) (db.InsertUserGroupRow, error) {
			return q.InsertUserGroup(ctx, db.InsertUserGroupParams{ID: mustID(t), Name: "Read only"})
		})
		if fail == nil || fail.code != errcode.InternalError {
			t.Errorf("write in a snapshot: answer = %+v, want internal_error (read-only transaction)", fail)
		}
		if !bytes.Contains(logs.Bytes(), []byte("read-only")) {
			t.Errorf("log lacks the read-only refusal: %s", logs.String())
		}
	})
}

func mustID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
