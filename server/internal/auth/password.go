package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// Argon2id settings of ADR 0010: a 16-byte random salt per hash and a 32-byte
// derived key, stored as a PHC string.
const (
	SaltBytes = 16
	KeyBytes  = 32
)

// The OWASP Password Storage Cheat Sheet minimum that ADR 0010 sets: 19 MiB
// of memory, 2 iterations, parallelism 1. They are also the defaults. The
// configuration loader refuses lower values with the same constants.
const (
	MinMemoryKiB   = config.MinPasswordHashMemoryKiB // 19 MiB
	MinIterations  = config.MinPasswordHashIterations
	MinParallelism = 1
)

// Upper bounds of Params. A stored hash outside them is malformed, so a
// tampered row cannot make the server allocate unbounded memory.
const (
	MaxMemoryKiB   = 1024 * 1024 // 1 GiB
	MaxIterations  = 100
	MaxParallelism = 255
)

// Params are the Argon2id cost parameters.
type Params struct {
	// MemoryKiB is the memory cost in KiB.
	MemoryKiB uint32
	// Iterations is the time cost.
	Iterations uint32
	// Parallelism is the number of lanes.
	Parallelism uint8
}

// DefaultParams returns the parameters of ADR 0010.
func DefaultParams() Params {
	return Params{MemoryKiB: MinMemoryKiB, Iterations: MinIterations, Parallelism: MinParallelism}
}

// Validate refuses parameters below the ADR 0010 minimum or above the bounds.
func (p Params) Validate() error {
	switch {
	case p.MemoryKiB < MinMemoryKiB || p.MemoryKiB > MaxMemoryKiB:
		return fmt.Errorf("auth: Argon2id memory must be between %d and %d KiB, got %d", MinMemoryKiB, MaxMemoryKiB, p.MemoryKiB)
	case p.Iterations < MinIterations || p.Iterations > MaxIterations:
		return fmt.Errorf("auth: Argon2id iterations must be between %d and %d, got %d", MinIterations, MaxIterations, p.Iterations)
	case p.Parallelism < MinParallelism:
		return fmt.Errorf("auth: Argon2id parallelism must be at least %d, got %d", MinParallelism, p.Parallelism)
	}
	return nil
}

// below reports whether any parameter of p is lower than the one of q.
func (p Params) below(q Params) bool {
	return p.MemoryKiB < q.MemoryKiB || p.Iterations < q.Iterations || p.Parallelism < q.Parallelism
}

// Errors of Hasher. Neither carries a password or a hash.
var (
	// ErrMalformedHash means the stored value is not an Argon2id PHC string
	// this package accepts. Verification fails closed.
	ErrMalformedHash = errors.New("auth: malformed password hash")
	// ErrBusy means no hashing slot became free within the wait timeout, or
	// the context ended while waiting for one (ADR 0010; the App API answers
	// 429 rate_limited, NFR-SEC-001).
	ErrBusy = errors.New("auth: password hashing is busy")
)

// HasherOptions configures NewHasher.
type HasherOptions struct {
	// Params are the parameters of new hashes; the zero value means
	// DefaultParams.
	Params Params
	// MaxConcurrent bounds the Argon2id computations running at once
	// (ADR 0010); zero means 2.
	MaxConcurrent int
	// WaitTimeout bounds the wait for a free hashing slot (ADR 0010); it
	// does not limit the computation itself. Zero means DefaultWaitTimeout.
	WaitTimeout time.Duration
	// Rand is the source of salts; nil means crypto/rand.Reader.
	Rand io.Reader
}

// OptionsFromConfig returns the options of the configured Argon2id settings
// (auth.password_hash). The configuration loader has checked their ranges;
// NewHasher checks them again.
func OptionsFromConfig(c config.PasswordHash) HasherOptions {
	return HasherOptions{
		Params: Params{
			MemoryKiB:   uint32(min(max(c.MemoryKiB, 0), MaxMemoryKiB)),    // #nosec G115 -- clamped to the range.
			Iterations:  uint32(min(max(c.Iterations, 0), MaxIterations)),  // #nosec G115 -- clamped to the range.
			Parallelism: uint8(min(max(c.Parallelism, 0), MaxParallelism)), // #nosec G115 -- clamped to the range.
		},
		MaxConcurrent: c.MaxConcurrent,
		WaitTimeout:   c.WaitTimeout.Std(),
	}
}

// DefaultWaitTimeout is the wait for a hashing slot when HasherOptions sets
// none, the default of auth.password_hash.wait_timeout.
const DefaultWaitTimeout = 5 * time.Second

// Hasher hashes and verifies passwords with Argon2id (NFR-AUTH-001,
// ADR 0010). It is safe for concurrent use.
type Hasher struct {
	params Params
	slots  chan struct{}
	wait   time.Duration
	rand   io.Reader
	// dummy is a hash of a random password with the current parameters, for
	// DummyVerify.
	dummy string
}

// NewHasher checks the options and prepares the hash DummyVerify uses (one
// Argon2id computation).
func NewHasher(opts HasherOptions) (*Hasher, error) {
	if opts.Params == (Params{}) {
		opts.Params = DefaultParams()
	}
	if err := opts.Params.Validate(); err != nil {
		return nil, err
	}
	if opts.MaxConcurrent == 0 {
		opts.MaxConcurrent = 2
	}
	if opts.MaxConcurrent < 1 {
		return nil, fmt.Errorf("auth: at least one concurrent password hash is needed, got %d", opts.MaxConcurrent)
	}
	if opts.WaitTimeout == 0 {
		opts.WaitTimeout = DefaultWaitTimeout
	}
	if opts.WaitTimeout < 0 {
		return nil, fmt.Errorf("auth: the hashing wait timeout must be positive, got %s", opts.WaitTimeout)
	}
	if opts.Rand == nil {
		opts.Rand = rand.Reader
	}
	h := &Hasher{params: opts.Params, slots: make(chan struct{}, opts.MaxConcurrent), wait: opts.WaitTimeout, rand: opts.Rand}
	pw, err := NewToken(h.rand)
	if err != nil {
		return nil, err
	}
	if h.dummy, err = h.Hash(context.Background(), pw); err != nil {
		return nil, err
	}
	return h, nil
}

// Params returns the parameters of new hashes.
func (h *Hasher) Params() Params { return h.params }

// Hash returns the PHC string of password with a fresh random salt:
// $argon2id$v=19$m=<KiB>,t=<iterations>,p=<parallelism>$<salt>$<key>, salt
// and key in unpadded standard base64. It returns ErrBusy when no hashing
// slot becomes free within the wait timeout or ctx ends first, and an error wrapping ErrRandom when the
// random source fails (FR-AUTH-012).
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, SaltBytes)
	if err := readRandom(h.rand, salt); err != nil {
		return "", err
	}
	key, err := h.derive(ctx, password, salt, h.params, KeyBytes)
	if err != nil {
		return "", err
	}
	return encodePHC(h.params, salt, key), nil
}

// Verify reports whether password matches the PHC string encoded, and
// whether encoded uses parameters below the current ones, so the caller
// stores a new hash after a successful login (ADR 0010, NFR-AUTH-001). A
// malformed encoded value never matches and returns ErrMalformedHash.
func (h *Hasher) Verify(ctx context.Context, password, encoded string) (match, needsRehash bool, err error) {
	p, salt, want, err := decodePHC(encoded)
	if err != nil {
		return false, false, err
	}
	got, err := h.derive(ctx, password, salt, p, uint32(len(want))) // #nosec G115 -- decodePHC bounds the key length.
	if err != nil {
		return false, false, err
	}
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false, nil
	}
	return true, p.below(h.params), nil
}

// DummyVerify runs one verification with the current parameters against a
// hash no password matches. Callers run it when the username is unknown, so
// the response time does not reveal whether an account exists (NFR-SEC-003).
// It returns only ErrBusy.
func (h *Hasher) DummyVerify(ctx context.Context, password string) error {
	_, _, err := h.Verify(ctx, password, h.dummy)
	return err
}

func (h *Hasher) derive(ctx context.Context, password string, salt []byte, p Params, keyLen uint32) ([]byte, error) {
	select {
	case h.slots <- struct{}{}: // a free slot, without starting a timer
	default:
		timer := time.NewTimer(h.wait)
		defer timer.Stop()
		select {
		case h.slots <- struct{}{}:
		case <-timer.C:
			return nil, fmt.Errorf("%w: no hashing slot within %s", ErrBusy, h.wait)
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", ErrBusy, ctx.Err())
		}
	}
	defer func() { <-h.slots }()
	return argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, keyLen), nil
}

var b64 = base64.RawStdEncoding.Strict()

func encodePHC(p Params, salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Iterations, p.Parallelism, b64.EncodeToString(salt), b64.EncodeToString(key))
}

// decodePHC parses an Argon2id PHC string strictly: algorithm argon2id,
// version 19, parameters in the order m, t, p within the bounds, a salt of
// 8 to 64 bytes and a key of 16 to 64 bytes.
func decodePHC(s string) (Params, []byte, []byte, error) {
	var p Params
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, ErrMalformedHash
	}
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return p, nil, nil, ErrMalformedHash
	}
	m, okM := param(fields[0], "m=", MaxMemoryKiB)
	t, okT := param(fields[1], "t=", MaxIterations)
	par, okP := param(fields[2], "p=", MaxParallelism)
	if !okM || !okT || !okP || m < 8*par {
		return p, nil, nil, ErrMalformedHash
	}
	p = Params{MemoryKiB: m, Iterations: t, Parallelism: uint8(par)} // #nosec G115 -- param bounds it to MaxParallelism.
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return p, nil, nil, ErrMalformedHash
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 64 {
		return p, nil, nil, ErrMalformedHash
	}
	return p, salt, key, nil
}

// param parses "<prefix><decimal>" with a value from 1 to limit.
func param(field, prefix string, limit uint32) (uint32, bool) {
	digits, ok := strings.CutPrefix(field, prefix)
	if !ok || digits == "" || (len(digits) > 1 && digits[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || n < 1 || n > uint64(limit) {
		return 0, false
	}
	return uint32(n), true
}
