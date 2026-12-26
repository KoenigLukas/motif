package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

var testKey = bytes.Repeat([]byte("k"), 32)

// Verifies: NFR-AUTH-002 (Data store copy does not contain usable codes:
// what is stored is a keyed one-way hash, never the secret)
func TestKeyedHash(t *testing.T) {
	t.Parallel()
	k, err := NewKeyedHash(testKey)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := NewToken(nil)
	code, _ := NewResetCode(nil)
	for _, secret := range []string{token, code} {
		sum := k.Sum(secret)
		if len(sum) != SumBytes {
			t.Fatalf("Sum length = %d, want %d", len(sum), SumBytes)
		}
		m := hmac.New(sha256.New, testKey)
		m.Write([]byte(secret))
		if !bytes.Equal(sum, m.Sum(nil)) {
			t.Error("Sum is not HMAC-SHA-256 with the server key (ADR 0010)")
		}
		if bytes.Contains(sum, []byte(secret)) || strings.Contains(fmt.Sprintf("%x", sum), secret) {
			t.Error("the stored value contains the secret in clear text")
		}
		plain := sha256.Sum256([]byte(secret))
		if bytes.Equal(sum, plain[:]) {
			t.Error("Sum equals an unkeyed SHA-256; a database copy alone would allow brute force")
		}
		if !k.Equal(secret, sum) {
			t.Error("Equal(secret, Sum(secret)) = false")
		}
	}
	tests := []struct {
		name   string
		secret string
		stored []byte
	}{
		{"other secret", token + "x", k.Sum(token)},
		{"truncated hash", token, k.Sum(token)[:16]},
		{"empty hash", token, nil},
		{"hash of another key", token, mustKeyed(t, bytes.Repeat([]byte("j"), 32)).Sum(token)},
	}
	for _, tc := range tests {
		if k.Equal(tc.secret, tc.stored) {
			t.Errorf("%s: Equal = true, want false", tc.name)
		}
	}
}

// The key is copied and never printed.
func TestKeyedHashKeepsKeyPrivate(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte("s"), 32)
	k := mustKeyed(t, key)
	before := k.Sum("x")
	key[0] = 'z'
	if !bytes.Equal(before, k.Sum("x")) {
		t.Error("changing the caller's key slice changed the hash")
	}
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(f, k); strings.Contains(out, "sss") {
			t.Errorf("Sprintf(%q) = %q reveals the key", f, out)
		}
	}
}

func mustKeyed(t *testing.T, key []byte) *KeyedHash {
	t.Helper()
	k, err := NewKeyedHash(key)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
