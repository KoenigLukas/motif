// Package migrate brings the server's PostgreSQL schema to the newest
// embedded migration at start (DR-SYS-001, FR-OPS-010, ADR 0029).
//
// It runs goose's provider with the PostgreSQL dialect and goose's session
// locker, a PostgreSQL advisory lock, so concurrent starts apply each
// migration once. Around the whole run it holds a second advisory lock of its
// own, so the newer-database guard and the pre-migration hook are serialized
// across concurrent starts too. Each migration runs in its own transaction together with
// its row in goose_db_version (DR-OPS-001). Before anything is applied it
// refuses a database that is newer than the server (DR-SYS-001).
package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/KoenigLukas/motif/server/migrations"
)

// Plan describes an upgrade about to happen: the database is at Current and
// will be migrated to Target. Current is 0 for an empty database.
type Plan struct {
	Current int64
	Target  int64
}

// BeforeApplyFunc runs once before pending migrations are applied, and only
// when there are any. The server passes none: in an installation install.sh
// makes the backup of FR-OPS-011 before it starts a new version (ADR 0147). An error stops the run before any migration is applied.
type BeforeApplyFunc func(ctx context.Context, plan Plan) error

// Options configures Up. The zero value applies the embedded migrations.
type Options struct {
	// FS holds the migration files at its root. Nil means the embedded
	// migrations of server/migrations. Tests pass their own files.
	FS fs.FS
	// BeforeApply is the pre-migration hook. Nil means none.
	BeforeApply BeforeApplyFunc
}

// Result reports what Up did.
type Result struct {
	// From is the schema version before the run, To the version after it.
	From, To int64
	// Applied lists the file names of the migrations applied in this run, in
	// order. It is empty when the database was already up to date.
	Applied []string
}

// NewerDatabaseError reports a database whose schema version is newer than
// the newest migration this server knows (DR-SYS-001).
type NewerDatabaseError struct {
	DatabaseVersion int64
	NewestKnown     int64
}

func (e *NewerDatabaseError) Error() string {
	return fmt.Sprintf("migrate: database schema version %d is newer than the newest migration this server knows (%d); use a server release that knows version %d",
		e.DatabaseVersion, e.NewestKnown, e.DatabaseVersion)
}

// MigrationError reports the migration that failed and the database error
// (FR-OPS-010). The recorded version stays at the last migration applied.
type MigrationError struct {
	File    string
	Version int64
	Err     error
}

func (e *MigrationError) Error() string {
	return fmt.Sprintf("migrate: migration %s (version %d) failed: %v", e.File, e.Version, e.Err)
}

func (e *MigrationError) Unwrap() error { return e.Err }

// Lock timing of goose's session locker: try every second for five minutes.
const (
	lockRetrySeconds = 1
	lockAttempts     = 300
)

// runLockID is the key of the PostgreSQL advisory lock that Up holds around
// the whole run (guard, hook and goose's Up), so concurrent starts run one
// after the other: only one takes the backup, and none passes the guard while
// another is migrating. It differs from goose's own lock key
// (lock.DefaultLockID), which goose takes inside its Up on another connection.
// The value is "motifMIGR" in ASCII.
const runLockID int64 = 0x4d5241534d494752

// runLockTimeout bounds the wait for another server's run to finish.
const runLockTimeout = 5 * time.Minute

// Up applies every pending migration to db, which must be a PostgreSQL
// database opened through pgx (store.SQLDB). It returns a
// *NewerDatabaseError when the database is newer than the newest migration,
// and a *MigrationError naming the file when a migration fails. In both cases
// the server must exit without serving requests (DR-SYS-001).
func Up(ctx context.Context, db *sql.DB, opts Options) (_ Result, retErr error) {
	fsys := opts.FS
	if fsys == nil {
		fsys = migrations.FS
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(lockRetrySeconds, lockAttempts))
	if err != nil {
		return Result{}, fmt.Errorf("migrate: create advisory locker: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, fsys,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return Result{}, fmt.Errorf("migrate: load migrations: %w", err)
	}
	sources := provider.ListSources()
	newest := sources[len(sources)-1].Version // NewProvider fails on an empty FS

	release, err := acquireRunLock(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if err := release(); err != nil && retErr == nil {
			retErr = err
		}
	}()

	current, err := provider.GetDBVersion(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("migrate: read database schema version: %w", err)
	}
	if err := checkNotNewer(current, newest); err != nil {
		return Result{From: current, To: current}, err
	}

	pending, err := provider.HasPending(ctx)
	if err != nil {
		return Result{From: current, To: current}, fmt.Errorf("migrate: check pending migrations: %w", err)
	}
	if !pending {
		return Result{From: current, To: current}, nil
	}
	if opts.BeforeApply != nil {
		if err := opts.BeforeApply(ctx, Plan{Current: current, Target: newest}); err != nil {
			return Result{From: current, To: current}, fmt.Errorf("migrate: before applying migrations: %w", err)
		}
	}

	results, err := provider.Up(ctx)
	res := Result{From: current, To: current, Applied: appliedNames(results)}
	var partial *goose.PartialError
	if errors.As(err, &partial) {
		res.Applied = appliedNames(partial.Applied)
		if n := len(partial.Applied); n > 0 {
			res.To = partial.Applied[n-1].Source.Version
		}
		return res, &MigrationError{
			File:    path.Base(partial.Failed.Source.Path),
			Version: partial.Failed.Source.Version,
			Err:     partial.Err,
		}
	}
	if err != nil {
		return res, fmt.Errorf("migrate: apply migrations: %w", err)
	}
	to, err := provider.GetDBVersion(ctx)
	if err != nil {
		return res, fmt.Errorf("migrate: read database schema version: %w", err)
	}
	res.To = to
	return res, nil
}

// acquireRunLock takes the run lock on a dedicated connection and returns the
// function that releases it. If the unlock fails, the connection is discarded
// instead of returned to the pool, which ends the session and so the lock.
func acquireRunLock(ctx context.Context, db *sql.DB) (func() error, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: connect to database: %w", err)
	}
	lockCtx, cancel := context.WithTimeout(ctx, runLockTimeout)
	defer cancel()
	if _, err := conn.ExecContext(lockCtx, "SELECT pg_advisory_lock($1)", runLockID); err != nil {
		discard(conn)
		return nil, fmt.Errorf("migrate: wait for other migration runs: %w", err)
	}
	return func() error {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		var released bool
		err := conn.QueryRowContext(unlockCtx, "SELECT pg_advisory_unlock($1)", runLockID).Scan(&released)
		if err == nil && !released {
			err = errors.New("lock was not held")
		}
		if err != nil {
			discard(conn)
			return fmt.Errorf("migrate: release migration lock: %w", err)
		}
		if err := conn.Close(); err != nil {
			return fmt.Errorf("migrate: release migration lock: %w", err)
		}
		return nil
	}, nil
}

// discard ends the connection's session instead of returning it to the pool.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// checkNotNewer is the newer-database guard of DR-SYS-001.
func checkNotNewer(current, newest int64) error {
	if current > newest {
		return &NewerDatabaseError{DatabaseVersion: current, NewestKnown: newest}
	}
	return nil
}

func appliedNames(results []*goose.MigrationResult) []string {
	names := make([]string, 0, len(results))
	for _, r := range results {
		names = append(names, path.Base(r.Source.Path))
	}
	return names
}
