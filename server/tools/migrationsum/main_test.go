package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	one = "-- +goose Up\nCREATE TABLE a (id int);\n"
	two = "-- +goose Up\nCREATE TABLE b (id int);\n"
)

// Verifies: ADR 0029 migration checksum check (supports DR-SYS-001, FR-OPS-010)
func TestCheck(t *testing.T) {
	good := "# comment\n" + sumOf(one) + "  0001_initial.sql\n" + sumOf(two) + "  0002_more.sql\n"
	tests := []struct {
		name     string
		files    map[string]string
		wantCode int
		wantErr  string
	}{
		{
			name:     "all listed and unchanged",
			files:    map[string]string{"0001_initial.sql": one, "0002_more.sql": two, "migrations.sum": good, "embed.go": "package migrations\n"},
			wantCode: 0,
		},
		{
			name:     "changed file",
			files:    map[string]string{"0001_initial.sql": one + "-- edited\n", "0002_more.sql": two, "migrations.sum": good},
			wantCode: 1, wantErr: "0001_initial.sql changed",
		},
		{
			name:     "listed file missing",
			files:    map[string]string{"0001_initial.sql": one, "migrations.sum": good},
			wantCode: 1, wantErr: "0002_more.sql is listed but missing",
		},
		{
			name:     "file not listed",
			files:    map[string]string{"0001_initial.sql": one, "0002_more.sql": two, "0003_new.sql": two, "migrations.sum": good},
			wantCode: 1, wantErr: "0003_new.sql is not listed",
		},
		{
			name:     "no sum file",
			files:    map[string]string{"0001_initial.sql": one},
			wantCode: 1, wantErr: "0001_initial.sql is not listed",
		},
		{
			name:     "gap in numbers",
			files:    map[string]string{"0001_initial.sql": one, "0003_more.sql": two, "migrations.sum": sumOf(one) + "  0001_initial.sql\n" + sumOf(two) + "  0003_more.sql\n"},
			wantCode: 1, wantErr: "expected migration number 0002",
		},
		{
			name:     "bad file name",
			files:    map[string]string{"1_Initial.sql": one, "migrations.sum": sumOf(one) + "  1_Initial.sql\n"},
			wantCode: 1, wantErr: "NNNN_<lowercase_name>.sql",
		},
		{
			name:     "malformed line",
			files:    map[string]string{"0001_initial.sql": one, "migrations.sum": sumOf(one) + " 0001_initial.sql\n"},
			wantCode: 1, wantErr: "line 1 is malformed",
		},
		{
			name:     "duplicate entry",
			files:    map[string]string{"0001_initial.sql": one, "migrations.sum": sumOf(one) + "  0001_initial.sql\n" + sumOf(one) + "  0001_initial.sql\n"},
			wantCode: 1, wantErr: "listed twice",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, tt.files)
			var stdout, stderr bytes.Buffer
			if code := run(dir, false, &stdout, &stderr); code != tt.wantCode {
				t.Fatalf("exit %d, want %d (stderr: %s)", code, tt.wantCode, stderr.String())
			}
			if tt.wantErr != "" && !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr %q lacks %q", stderr.String(), tt.wantErr)
			}
		})
	}
}
