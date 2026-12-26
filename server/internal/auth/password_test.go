package auth

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

// failingReader is a random source that is unavailable.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("entropy source gone") }

func newTestHasher(t *testing.T, opts HasherOptions) *Hasher {
	t.Helper()
	h, err := NewHasher(opts)
	if err != nil {
		t.Fatalf("NewHasher: %v", err)
	}
	return h
}

var phcPattern = regexp.MustCompile(`^\$argon2id\$v=19\$m=19456,t=2,p=1\$([A-Za-z0-9+/]{22})\$([A-Za-z0-9+/]{43})$`)

// Verifies: NFR-AUTH-001 (salted slow server-side hash with the ADR 0010
// parameters, stored as a PHC string)
func TestHashUsesADR0010Parameters(t *testing.T) {
	t.Parallel()
	h := newTestHasher(t, HasherOptions{})
	if h.Params() != (Params{MemoryKiB: 19456, Iterations: 2, Parallelism: 1}) {
		t.Fatalf("default params = %+v, want m=19456 t=2 p=1 (ADR 0010)", h.Params())
	}
	encoded, err := h.Hash(t.Context(), "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	m := phcPattern.FindStringSubmatch(encoded)
	if m == nil {
		t.Fatalf("hash %q is not $argon2id$v=19$m=19456,t=2,p=1$<16-byte salt>$<32-byte key>", encoded)
	}
	// The hash is what argon2.IDKey computes for that salt.
	salt, _ := b64.DecodeString(m[1])
	key, _ := b64.DecodeString(m[2])
	if want := argon2.IDKey([]byte("correct horse"), salt, 2, 19456, 1, 32); !bytes.Equal(key, want) {
		t.Error("stored key is not Argon2id(password, salt) with the ADR 0010 parameters")
	}
}

// Verifies: NFR-AUTH-001 (Stored value is not a credential)
func TestStoredValueIsNotACredential(t *testing.T) {
	t.Parallel()
	h := newTestHasher(t, HasherOptions{})
	ctx := t.Context()
	first, err := h.Hash(ctx, "same-password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.Hash(ctx, "same-password")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two accounts with the same password got the same stored value; want a per-hash random salt")
	}
	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{"the password", "same-password", true},
		{"the stored value of the same account", first, false},
		{"the stored value of the other account", second, false},
		{"another password", "same-passwore", false},
		{"empty", "", false},
	}
	for _, tc := range tests {
		match, rehash, err := h.Verify(ctx, tc.password, first)
		if err != nil || match != tc.want || rehash {
			t.Errorf("Verify(%s) = %v, %v, %v; want %v, false, nil", tc.name, match, rehash, err, tc.want)
		}
	}
}

// Verifies: NFR-AUTH-001 (verification of a malformed stored hash fails closed)
func TestVerifyMalformedHashFailsClosed(t *testing.T) {
	t.Parallel()
	h := newTestHasher(t, HasherOptions{})
	valid, err := h.Hash(t.Context(), "password1")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(valid, "$")
	with := func(i int, v string) string {
		p := append([]string(nil), parts...)
		p[i] = v
		return strings.Join(p, "$")
	}
	tests := map[string]string{
		"empty":                "",
		"plain text":           "password1",
		"bcrypt":               "$2a$10$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234",
		"argon2i":              with(1, "argon2i"),
		"argon2d":              with(1, "argon2d"),
		"old version":          with(2, "v=16"),
		"missing version":      strings.Replace(valid, "$v=19", "", 1),
		"params out of order":  with(3, "t=2,m=19456,p=1"),
		"missing parallelism":  with(3, "m=19456,t=2"),
		"extra parameter":      with(3, "m=19456,t=2,p=1,k=1"),
		"zero iterations":      with(3, "m=19456,t=0,p=1"),
		"zero parallelism":     with(3, "m=19456,t=2,p=0"),
		"leading zero":         with(3, "m=019456,t=2,p=1"),
		"signed number":        with(3, "m=+19456,t=2,p=1"),
		"memory above bound":   with(3, "m=1048577,t=2,p=1"),
		"memory below 8*p":     with(3, "m=15,t=2,p=2"),
		"iterations too high":  with(3, "m=19456,t=101,p=1"),
		"parallelism too high": with(3, "m=19456,t=2,p=256"),
		"salt not base64":      with(4, "!!!!"),
		"salt padded":          with(4, parts[4]+"=="),
		"salt too short":       with(4, b64.EncodeToString([]byte("1234567"))),
		"key not base64":       with(5, "%%%%"),
		"key too short":        with(5, b64.EncodeToString(make([]byte, 15))),
		"key too long":         with(5, b64.EncodeToString(make([]byte, 65))),
		"trailing field":       valid + "$x",
		"leading text":         "x" + valid,
	}
	for name, encoded := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			match, rehash, err := h.Verify(t.Context(), "password1", encoded)
			if match || rehash || !errors.Is(err, ErrMalformedHash) {
				t.Errorf("Verify = %v, %v, %v; want false, false, ErrMalformedHash", match, rehash, err)
			}
		})
	}
}

// Verifies: NFR-AUTH-001 (a hash with an outdated configuration is re-hashed
// at the next successful login)
func TestVerifyReportsOutdatedParameters(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := newTestHasher(t, HasherOptions{})
	salt := bytes.Repeat([]byte{7}, SaltBytes)
	weak := Params{MemoryKiB: 8192, Iterations: 1, Parallelism: 1}
	old := encodePHC(weak, salt, argon2.IDKey([]byte("password1"), salt, weak.Iterations, weak.MemoryKiB, weak.Parallelism, KeyBytes))

	if match, rehash, err := h.Verify(ctx, "password1", old); !match || !rehash || err != nil {
		t.Errorf("Verify(old parameters, right password) = %v, %v, %v; want true, true, nil", match, rehash, err)
	}
	if match, rehash, err := h.Verify(ctx, "password2", old); match || rehash || err != nil {
		t.Errorf("Verify(old parameters, wrong password) = %v, %v, %v; want false, false, nil", match, rehash, err)
	}

	current, err := h.Hash(ctx, "password1")
	if err != nil {
		t.Fatal(err)
	}
	stronger := newTestHasher(t, HasherOptions{Params: Params{MemoryKiB: MinMemoryKiB, Iterations: 3, Parallelism: 1}})
	if match, rehash, err := stronger.Verify(ctx, "password1", current); !match || !rehash || err != nil {
		t.Errorf("raised iterations: Verify = %v, %v, %v; want true, true, nil", match, rehash, err)
	}
	if match, rehash, err := h.Verify(ctx, "password1", current); !match || rehash || err != nil {
		t.Errorf("current parameters: Verify = %v, %v, %v; want true, false, nil", match, rehash, err)
	}
}

// ADR 0010: concurrent Argon2id computations are bounded; a caller that
// waits past its deadline gets ErrBusy.
func TestHashingIsBounded(t *testing.T) {
	t.Parallel()
	h := newTestHasher(t, HasherOptions{MaxConcurrent: 1})
	if cap(h.slots) != 1 {
		t.Fatalf("slots = %d, want 1", cap(h.slots))
	}
	encoded, err := h.Hash(t.Context(), "password1")
	if err != nil {
		t.Fatal(err)
	}
	h.slots <- struct{}{} // the only slot is taken
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Hash(ctx, "password1"); !errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
		t.Errorf("Hash while busy = %v, want ErrBusy wrapping context.Canceled", err)
	}
	if match, _, err := h.Verify(ctx, "password1", encoded); match || !errors.Is(err, ErrBusy) {
		t.Errorf("Verify while busy = %v, %v; want false, ErrBusy", match, err)
	}
	if err := h.DummyVerify(ctx, "password1"); !errors.Is(err, ErrBusy) {
		t.Errorf("DummyVerify while busy = %v, want ErrBusy", err)
	}
	<-h.slots
	if match, _, err := h.Verify(t.Context(), "password1", encoded); !match || err != nil {
		t.Errorf("Verify after the slot is free = %v, %v; want true, nil", match, err)
	}
	if def := newTestHasher(t, HasherOptions{}); cap(def.slots) != 2 || def.wait != DefaultWaitTimeout {
		t.Errorf("default concurrency = %d, wait %s; want 2 and 5s (ADR 0010)", cap(def.slots), def.wait)
	}
}

// Verifies: NFR-SEC-003 (building block: an unknown user costs one
// verification with the current parameters, like a known one)
func TestDummyVerify(t *testing.T) {
	t.Parallel()
	h := newTestHasher(t, HasherOptions{})
	p, _, _, err := decodePHC(h.dummy)
	if err != nil || p != h.Params() {
		t.Fatalf("dummy hash params = %+v, %v; want the current parameters", p, err)
	}
	for _, pw := range []string{"", "password1", h.dummy} {
		if err := h.DummyVerify(t.Context(), pw); err != nil {
			t.Errorf("DummyVerify(%q) = %v, want nil", pw, err)
		}
		if match, _, _ := h.Verify(t.Context(), pw, h.dummy); match {
			t.Errorf("password %q matches the dummy hash", pw)
		}
	}
}
