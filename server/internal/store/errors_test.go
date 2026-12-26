package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsUniqueViolation(t *testing.T) {
	const name = "rooms_name_lower_key"
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain error", errors.New("boom"), false},
		{"the constraint", &pgconn.PgError{Code: UniqueViolation, ConstraintName: name}, true},
		{"wrapped", fmt.Errorf("insert: %w", &pgconn.PgError{Code: UniqueViolation, ConstraintName: name}), true},
		{"another constraint", &pgconn.PgError{Code: UniqueViolation, ConstraintName: "users_username_lower_key"}, false},
		{"another SQLSTATE", &pgconn.PgError{Code: "23503", ConstraintName: name}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsUniqueViolation(tt.err, name); got != tt.want {
				t.Fatalf("IsUniqueViolation = %v, want %v", got, tt.want)
			}
		})
	}
}
