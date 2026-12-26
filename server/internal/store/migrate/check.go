package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

var migrationName = regexp.MustCompile(`^(\d+)_[^/]*\.sql$`)

// newestMigration returns the highest version among the migration files.
func newestMigration(fsys fs.FS) (int64, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return 0, err
	}
	var newest int64
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, err
		}
		newest = max(newest, v)
	}
	if newest == 0 {
		return 0, errors.New("no migrations embedded")
	}
	return newest, nil
}

// Check refuses a database whose schema version (goose's version table,
// ADR 0029) differs from the newest migration in fsys. Unlike Up it only
// reads: the command line tools run next to a running server, which migrates.
func Check(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	newest, err := newestMigration(fsys)
	if err != nil {
		return err
	}
	var current int64
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('goose_db_version') IS NOT NULL").Scan(&exists); err != nil {
		return fmt.Errorf("read database schema version: %w", err)
	}
	if exists {
		if err := pool.QueryRow(ctx, "SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&current); err != nil {
			return fmt.Errorf("read database schema version: %w", err)
		}
	}
	switch {
	case current < newest:
		return fmt.Errorf("refused: the database schema is at version %d but this motif-server needs version %d; start the server once so it migrates the database, then run the command again", current, newest)
	case current > newest:
		return fmt.Errorf("refused: the database schema version %d is newer than this motif-server knows (%d); use the matching motif-server release", current, newest)
	}
	return nil
}
