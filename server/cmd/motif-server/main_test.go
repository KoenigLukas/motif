package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: FR-OPS-007 (exit codes and messages of the command line)
func TestRun(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "motif-server.yaml")
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
	}{
		{name: "version", args: []string{"-version"}, wantCode: 0, wantStdout: "motif-server dev\ncommit "},
		// Verifies: FR-OPS-007 (missing file)
		{name: "missing configuration", args: []string{"-config", missing}, wantCode: 2, wantStdout: missing},
		{name: "unknown flag", args: []string{"-nope"}, wantCode: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(t.Context(), tt.args, &stdout, &stderr)
			if got != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr: %q)", got, tt.wantCode, stderr.String())
			}
			if tt.wantStdout != "" && !strings.Contains(stdout.String(), strings.ReplaceAll(tt.wantStdout, `\`, `\\`)) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}
