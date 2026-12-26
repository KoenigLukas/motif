// Package store connects the server to its PostgreSQL database through pgx
// (ADR 0008, CON-SYS-003). The schema itself is created by the migrations in
// server/migrations, applied at start by store/migrate (ADR 0029).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

// Open creates a pgx connection pool for dsn (a PostgreSQL URL or key/value
// connection string) and checks it with a ping. The caller closes the pool.
func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// The parse error may contain the password, so it is not wrapped.
		return nil, errors.New("store: invalid database connection string")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: connect to database: %w", err)
	}
	return pool, nil
}

// SQLDB returns a database/sql handle that borrows its connections from
// pool, for libraries that need *sql.DB such as the migration tool goose.
// Closing the handle does not close the pool.
func SQLDB(pool *pgxpool.Pool) *sql.DB {
	return stdlib.OpenDBFromPool(pool)
}
