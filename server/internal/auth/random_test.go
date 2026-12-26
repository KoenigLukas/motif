package auth

import (
	"bytes"
	"encoding/base64"
	"errors"
	"regexp"
	"testing"
)

var (
	tokenPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	resetCodePattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){3}$`)
)

// ADR 0010, ADR 0011: tokens carry 256 random bits in URL-safe base64.
func TestNewToken(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 100 {
		tok, err := NewToken(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !tokenPattern.MatchString(tok) || len(tok) != TokenLength {
			t.Fatalf("token %q is not 43 characters of unpadded base64url", tok)
		}
		raw, err := base64.RawURLEncoding.DecodeString(tok)
		if err != nil || len(raw)*8 < 128 || len(raw) != TokenBytes {
			t.Fatalf("token %q decodes to %d bytes, %v; want %d (at least 128 bits)", tok, len(raw), err, TokenBytes)
		}
		if seen[tok] {
			t.Fatalf("token %q repeated", tok)
		}
		seen[tok] = true
	}
	// The token is exactly the bytes of the source.
	src := bytes.Repeat([]byte{0xfb}, TokenBytes)
	tok, err := NewToken(bytes.NewReader(src))
	if err != nil || tok != base64.RawURLEncoding.EncodeToString(src) {
		t.Errorf("NewToken(fixed source) = %q, %v", tok, err)
	}
}

// Verifies: FR-AUTH-012 (at least 64 bits from a secure random source,
// human-transcribable)
func TestNewResetCode(t *testing.T) {
	t.Parallel()
	if ResetCodeBytes*8 < 64 {
		t.Fatalf("reset codes carry %d bits, want at least 64", ResetCodeBytes*8)
	}
	seen := map[string]bool{}
	for range 100 {
		code, err := NewResetCode(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !resetCodePattern.MatchString(code) || len(code) != ResetCodeLength {
			t.Fatalf("reset code %q is not four dash-separated groups of four Crockford base32 characters", code)
		}
		// The contract's ResetCode schema: 13 to 64 characters.
		if len(code) < 13 || len(code) > 64 {
			t.Fatalf("reset code %q has %d characters, outside the contract's 13..64", code, len(code))
		}
		if norm, ok := NormalizeResetCode(code); !ok || norm != code {
			t.Fatalf("NormalizeResetCode(%q) = %q, %v; want the code itself", code, norm, ok)
		}
		if seen[code] {
			t.Fatalf("reset code %q repeated", code)
		}
		seen[code] = true
	}
	// All 80 bits reach the code: two sources differing in the last bit give
	// different codes.
	a, _ := NewResetCode(bytes.NewReader(make([]byte, ResetCodeBytes)))
	b, _ := NewResetCode(bytes.NewReader(append(make([]byte, ResetCodeBytes-1), 1)))
	if a != "0000-0000-0000-0000" || a == b {
		t.Errorf("codes of zero and one = %q, %q", a, b)
	}
}

// Verifies: FR-AUTH-012 (exception: an unavailable random source refuses the
// operation)
func TestRandomSourceFailure(t *testing.T) {
	t.Parallel()
	short := bytes.NewReader(make([]byte, 3)) // ends early
	tests := map[string]func() (string, error){
		"token":            func() (string, error) { return NewToken(failingReader{}) },
		"reset code":       func() (string, error) { return NewResetCode(failingReader{}) },
		"short token":      func() (string, error) { return NewToken(short) },
		"short reset code": func() (string, error) { return NewResetCode(bytes.NewReader(make([]byte, 9))) },
	}
	for name, f := range tests {
		if s, err := f(); !errors.Is(err, ErrRandom) || s != "" {
			t.Errorf("%s: got %q, %v; want \"\", ErrRandom", name, s, err)
		}
	}
}
