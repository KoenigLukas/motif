package catalogue

import (
	"strings"
	"testing"
)

// Verifies: IR-SEC-002
func TestGoName(t *testing.T) {
	tests := map[string]string{
		"invalid_request":  "InvalidRequest",
		"forbidden":        "Forbidden",
		"too_many_streams": "TooManyStreams",
		"a__b":             "AB",
	}
	for in, want := range tests {
		if got := GoName(in); got != want {
			t.Errorf("GoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func doc(entries string) []byte {
	return []byte("components:\n  schemas:\n    ErrorCode:\n      type: string\n      oneOf:\n" + entries)
}

// Verifies: IR-SEC-002, IR-SEC-003
func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      []byte
		want    int
		wantErr string
	}{
		{"ok", doc("        - const: a_b\n          x-motif-status: 400\n          description: d\n        - const: c\n          x-motif-status: 503\n"), 2, ""},
		{"no list", []byte("components: {}\n"), 0, "no components"},
		{"missing const", doc("        - x-motif-status: 400\n"), 0, "without const"},
		{"missing status", doc("        - const: a\n"), 0, "not an HTTP error status"},
		{"status out of range", doc("        - const: a\n          x-motif-status: 200\n"), 0, "not an HTTP error status"},
		{"duplicate", doc("        - const: a\n          x-motif-status: 400\n        - const: a\n          x-motif-status: 400\n"), 0, "duplicate"},
		{"same go name", doc("        - const: a_b\n          x-motif-status: 400\n        - const: a__b\n          x-motif-status: 400\n"), 0, "same Go name"},
		{"bad yaml", []byte("a: [\n"), 0, "parse catalogue"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d entries, want %d", len(got), tc.want)
			}
		})
	}
}
