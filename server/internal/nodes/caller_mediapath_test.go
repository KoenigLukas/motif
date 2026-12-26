package nodes

import (
	"strings"
	"testing"
)

// Verifies: NFR-AUDIO-002, IR-PLAY-002 (an answer of testNodeMediaPath that
// breaks MediaPathTestResult is refused)
func TestDecodeMediaPath(t *testing.T) {
	const ok = `{"mediaPort":"timeout","mediaClientVersion":null,"streamReceived":false}`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"no media client", ok, true},
		{"version missing", `{"mediaPort":"timeout","streamReceived":false}`, false},
		{"streamReceived missing", `{"mediaPort":"timeout","mediaClientVersion":null}`, false},
		{"unknown mediaPort", strings.Replace(ok, "timeout", "blocked", 1), false},
		{"empty version", strings.Replace(ok, "null", `""`, 1), false},
		{"version too long", strings.Replace(ok, "null", `"`+strings.Repeat("1", 65)+`"`, 1), false},
		{"unknown member", strings.Replace(ok, "{", `{"extra":1,`, 1), false},
	} {
		if _, err := decodeMediaPath([]byte(tc.body)); (err == nil) != tc.valid {
			t.Errorf("%s: %v, want valid %t", tc.name, err, tc.valid)
		}
	}
}
