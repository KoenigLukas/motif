package auth

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// TokenBytes is the entropy of every token: access and refresh credentials
// (ADR 0011) and signup and recovery link tokens, 256 bits (ADR 0010 asks for
// at least 128).
const TokenBytes = 32

// TokenLength is the length of a token: TokenBytes in unpadded base64url.
const TokenLength = 43

// Reset codes (FR-AUTH-012, at least 64 bits): 80 random bits written as 16
// characters of Crockford's base32 alphabet (digits and upper-case letters
// without I, L, O and U) in four groups of four, for example
// "7K3M-Q9TB-X2HD-4WNE". The format is fixed here, as the contract's
// ResetCode schema leaves it to the implementation.
const (
	ResetCodeBytes = 10
	// ResetCodeLength is the length of a reset code with its dashes.
	ResetCodeLength = 19
	resetCodeChars  = 16
	resetCodeGroup  = 4
)

// crockford is Crockford's base32 alphabet.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var resetCodeEncoding = base32.NewEncoding(crockford).WithPadding(base32.NoPadding)

// ErrRandom wraps a failure of the random source. The operation that needed
// the secret must be refused and leave the stored state unchanged
// (FR-AUTH-012).
var ErrRandom = errors.New("auth: secure random source unavailable")

// readRandom fills b from rnd, or from crypto/rand.Reader when rnd is nil.
// The standard library's source never fails on supported platforms (the Go
// runtime aborts instead), so the error path serves other sources and tests.
func readRandom(rnd io.Reader, b []byte) error {
	if rnd == nil {
		rnd = rand.Reader
	}
	if _, err := io.ReadFull(rnd, b); err != nil {
		return fmt.Errorf("%w: %w", ErrRandom, err)
	}
	return nil
}

// NewToken returns TokenBytes random bytes from rnd (crypto/rand.Reader when
// nil) in unpadded base64url, safe in cookies and URLs.
func NewToken(rnd io.Reader) (string, error) {
	b := make([]byte, TokenBytes)
	if err := readRandom(rnd, b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewResetCode returns a reset code of ResetCodeBytes random bytes from rnd
// (crypto/rand.Reader when nil) in the format described at ResetCodeBytes.
func NewResetCode(rnd io.Reader) (string, error) {
	b := make([]byte, ResetCodeBytes)
	if err := readRandom(rnd, b); err != nil {
		return "", err
	}
	return group(resetCodeEncoding.EncodeToString(b)), nil
}

// NormalizeResetCode turns a reset code as a user typed it into its
// canonical form, the form NewResetCode returns and the form to hash: it
// ignores case, dashes and spaces and reads O as 0 and I and L as 1. It
// reports false when the input cannot be a reset code.
func NormalizeResetCode(s string) (string, bool) {
	if len(s) > appapi.RuleResetCodeRecoveryRequestResetCodeMaxLength {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		switch {
		case c == '-' || c == ' ':
			continue
		case c == 'O':
			c = '0'
		case c == 'I' || c == 'L':
			c = '1'
		case strings.IndexByte(crockford, c) < 0: // also every non-ASCII byte
			return "", false
		}
		b.WriteByte(c)
	}
	if b.Len() != resetCodeChars {
		return "", false
	}
	return group(b.String()), true
}

func group(s string) string {
	parts := make([]string, 0, len(s)/resetCodeGroup)
	for i := 0; i < len(s); i += resetCodeGroup {
		parts = append(parts, s[i:i+resetCodeGroup])
	}
	return strings.Join(parts, "-")
}
