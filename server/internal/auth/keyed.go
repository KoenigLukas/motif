package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// KeyedHash stores high-entropy random secrets (access and refresh tokens,
// reset codes, link tokens, pairing codes) as HMAC-SHA-256 with the server's
// HMAC key (ADR 0010, NFR-AUTH-002). The key is keys.Material.HMACKey; it is
// never stored in the database, so a database copy alone reveals no usable
// secret. It is safe for concurrent use.
type KeyedHash struct {
	key []byte
}

// SumBytes is the length of a keyed hash, the bytea stored in the *_hmac
// columns.
const SumBytes = sha256.Size

// NewKeyedHash copies key, which must have at least keys.MinHMACKeyBytes.
func NewKeyedHash(key []byte) (*KeyedHash, error) {
	if len(key) < keys.MinHMACKeyBytes {
		return nil, fmt.Errorf("auth: the HMAC key must be at least %d bytes, it has %d", keys.MinHMACKeyBytes, len(key))
	}
	return &KeyedHash{key: append([]byte(nil), key...)}, nil
}

// Sum returns HMAC-SHA-256(key, secret). Reset codes are passed in the form
// NormalizeResetCode returns.
func (k *KeyedHash) Sum(secret string) []byte {
	m := hmac.New(sha256.New, k.key)
	m.Write([]byte(secret))
	return m.Sum(nil)
}

// Equal reports in constant time whether stored is the keyed hash of secret.
func (k *KeyedHash) Equal(secret string, stored []byte) bool {
	return hmac.Equal(k.Sum(secret), stored)
}

// String hides the key from accidental formatting.
func (*KeyedHash) String() string { return "auth.KeyedHash{…}" }

// GoString hides the key from %#v.
func (k *KeyedHash) GoString() string { return k.String() }
