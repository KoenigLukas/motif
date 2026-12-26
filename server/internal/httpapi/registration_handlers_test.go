package httpapi

import (
	"bytes"
	"errors"
	"regexp"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/auth"
)

var pairingCodeFormat = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

// Verifies: ADR 0015 point 4 (8 Crockford Base32 characters from the secure
// random source), D-019, client-api.yaml PairingCode
func TestNewPairingCode(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		code, err := newPairingCode(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !pairingCodeFormat.MatchString(code) {
			t.Fatalf("code %q does not match the contract pattern", code)
		}
		seen[code] = true
	}
	if len(seen) < 199 {
		t.Errorf("only %d distinct codes in 200", len(seen))
	}
	if code, err := newPairingCode(bytes.NewReader([]byte{0, 0, 0, 0, 0})); err != nil || code != "0000-0000" {
		t.Errorf("zero bytes = %q, %v", code, err)
	}
	if code, err := newPairingCode(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff, 0xff})); err != nil || code != "ZZZZ-ZZZZ" {
		t.Errorf("all-ones bytes = %q, %v", code, err)
	}
	if _, err := newPairingCode(bytes.NewReader([]byte{1, 2})); !errors.Is(err, auth.ErrRandom) {
		t.Errorf("short random source: err = %v, want auth.ErrRandom", err)
	}
	k := testKeyed(t)
	if !bytes.Equal(pairingCodeHMAC(k, "7KQ2-M9XD"), k.Sum("7KQ2-M9XD")) {
		t.Error("pairingCodeHMAC is not the keyed hash of the canonical code")
	}
}
