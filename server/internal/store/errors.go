package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// UniqueViolation is PostgreSQL's SQLSTATE unique_violation: an insert or
// update broke a unique constraint or index.
const UniqueViolation = "23505"

// IsUniqueViolation reports whether err, or an error it wraps, is a
// unique_violation of the named constraint (for example
// "rooms_name_lower_key"). A violation of another constraint is false.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == UniqueViolation && pgErr.ConstraintName == constraint
}
