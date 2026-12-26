package main

import (
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/tools/internal/catalogue"
)

// Verifies: IR-SEC-002, IR-SEC-003
func TestCheck(t *testing.T) {
	entries := []catalogue.Entry{
		{Code: "invalid_request", Status: 400},
		{Code: "not_found", Status: 404},
		{Code: "internal_error", Status: 500},
	}
	declared := map[string]bool{"InvalidRequest": true, "NotFound": true, "InternalError": true, "Removed": true}
	reason := "not returned yet"

	tests := []struct {
		name  string
		allow []allowEntry
		used  map[string]string
		want  []string // substrings, one per expected problem, in order
	}{
		{
			name: "everything returned",
			used: map[string]string{"InvalidRequest": "a.go:1", "NotFound": "a.go:2", "InternalError": "a.go:3"},
		},
		{
			name:  "allow-listed codes need not be returned",
			allow: []allowEntry{{"invalid_request", reason}, {"not_found", reason}, {"internal_error", reason}},
		},
		{
			name: "catalogued but never returned",
			used: map[string]string{"InvalidRequest": "a.go:1"},
			want: []string{`code "not_found" (errcode.NotFound) is catalogued but never returned`, `code "internal_error" (errcode.InternalError) is catalogued but never returned`},
		},
		{
			name: "returned but not catalogued",
			used: map[string]string{"InvalidRequest": "a.go:1", "NotFound": "a.go:2", "InternalError": "a.go:3", "Removed": "b.go:9"},
			want: []string{"errcode.Removed is returned at b.go:9 but its code is not in the catalogue"},
		},
		{
			name: "functions and types of the package are not codes",
			used: map[string]string{"InvalidRequest": "a.go:1", "NotFound": "a.go:2", "InternalError": "a.go:3", "All": "b.go:1", "Code": "b.go:2"},
		},
		{
			name:  "allow-listed code that is now returned",
			allow: []allowEntry{{"not_found", reason}},
			used:  map[string]string{"InvalidRequest": "a.go:1", "NotFound": "h.go:7", "InternalError": "a.go:3"},
			want:  []string{`allow.yaml: code "not_found" is now returned at h.go:7`},
		},
		{
			name:  "allow-list entry not in the catalogue",
			allow: []allowEntry{{"gone", reason}},
			used:  map[string]string{"InvalidRequest": "a.go:1", "NotFound": "a.go:2", "InternalError": "a.go:3"},
			want:  []string{`allow.yaml: code "gone" is not in the catalogue`},
		},
		{
			name:  "allow-list entry without reason",
			allow: []allowEntry{{"not_found", "  "}},
			used:  map[string]string{"InvalidRequest": "a.go:1", "InternalError": "a.go:3"},
			want:  []string{`allow.yaml: code "not_found" has no reason`},
		},
		{
			name:  "allow-list entry without code and duplicate",
			allow: []allowEntry{{"", reason}, {"not_found", reason}, {"not_found", reason}},
			used:  map[string]string{"InvalidRequest": "a.go:1", "InternalError": "a.go:3"},
			want:  []string{"an entry has no code", `code "not_found" is listed twice`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := check(entries, tc.allow, declared, tc.used)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d problems, want %d:\n%s", len(got), len(tc.want), strings.Join(got, "\n"))
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("problem %d = %q, want containing %q", i, got[i], w)
				}
			}
		})
	}
}
