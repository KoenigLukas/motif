package migrate

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

// Verifies: DR-SYS-001 (newer-database guard)
func TestCheckNotNewer(t *testing.T) {
	tests := []struct {
		name            string
		current, newest int64
		wantErr         bool
	}{
		{name: "empty database", current: 0, newest: 1},
		{name: "older database", current: 1, newest: 3},
		{name: "up to date", current: 3, newest: 3},
		{name: "newer database", current: 4, newest: 3, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkNotNewer(tt.current, tt.newest)
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkNotNewer(%d, %d) = %v, want error %v", tt.current, tt.newest, err, tt.wantErr)
			}
			if err == nil {
				return
			}
			var newer *NewerDatabaseError
			if !errors.As(err, &newer) || newer.DatabaseVersion != tt.current || newer.NewestKnown != tt.newest {
				t.Fatalf("error = %#v, want NewerDatabaseError{%d, %d}", err, tt.current, tt.newest)
			}
		})
	}
}

// Verifies: DR-SYS-001, FR-OPS-010 (errors name both versions and the failing file)
func TestErrorMessages(t *testing.T) {
	dbErr := errors.New(`relation "nope" does not exist`)
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{
			name: "newer database names both versions",
			err:  &NewerDatabaseError{DatabaseVersion: 7, NewestKnown: 5},
			want: []string{"version 7", "(5)"},
		},
		{
			name: "failed migration names file and database error",
			err:  &MigrationError{File: "0002_broken.sql", Version: 2, Err: dbErr},
			want: []string{"0002_broken.sql", "version 2", `relation "nope" does not exist`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := tt.err.Error()
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message %q lacks %q", msg, w)
				}
			}
		})
	}
	if !errors.Is(&MigrationError{Err: dbErr}, dbErr) {
		t.Error("MigrationError does not unwrap to the database error")
	}
}

func TestNewestMigration(t *testing.T) {
	v, err := newestMigration(fstest.MapFS{
		"0001_initial.sql": {}, "0012_more.sql": {}, "0003_x.sql": {}, "embed.go": {}, "migrations.sum": {},
	})
	if err != nil || v != 12 {
		t.Errorf("newestMigration = %d, %v; want 12", v, err)
	}
	if _, err := newestMigration(fstest.MapFS{"readme.md": {}}); err == nil {
		t.Error("no error without migrations")
	}
}
