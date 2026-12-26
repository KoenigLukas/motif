// Package identity is the node's key pair and self-signed certificate
// (ADR 0015, ADR 0072 point 4). The node identity is "sha256:" plus the
// lowercase hex SHA-256 of the key's SubjectPublicKeyInfo (the contract's
// KeyFingerprint). The same certificate is the TLS client certificate on the
// Client API and the TLS server certificate of the Node API; peers pin the
// key, so the certificate's dates and chain carry no meaning.
package identity

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/atomicfile"
)

// The files of an identity in the state directory (ADR 0072 point 4).
const (
	// KeyFile holds the private key, PKCS#8 PEM, mode 0600.
	KeyFile = "node.key"
	// CertFile holds the self-signed certificate, PEM, mode 0644.
	CertFile = "node.crt"
)

// commonName names the certificate's subject; nothing checks it.
const commonName = "motif-node"

// noExpiry is RFC 5280's "no well-defined expiration date" (4.1.2.5).
var noExpiry = time.Date(9999, time.December, 31, 23, 59, 59, 0, time.UTC)

// Identity is the node key and its certificate.
type Identity struct {
	// Key is the node's private key (ECDSA P-256).
	Key crypto.Signer
	// CertDER is the DER-encoded self-signed certificate of Key.
	CertDER []byte
}

// Generate makes a fresh P-256 key and a self-signed certificate for it,
// valid as both a TLS client and a TLS server certificate. A fresh identity
// is a new node to the server (D-028).
func Generate() (*Identity, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate node key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, fmt.Errorf("certificate serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		// A day back, so a clock that is behind does not matter.
		NotBefore:             time.Now().Add(-24 * time.Hour).UTC(),
		NotAfter:              noExpiry,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("node certificate: %w", err)
	}
	return &Identity{Key: key, CertDER: der}, nil
}

// SPKIFingerprint returns "sha256:" plus the lowercase hex SHA-256 of the
// certificate's SubjectPublicKeyInfo: the identity of a node, or the pin of
// a server control key (ADR 0015).
func SPKIFingerprint(cert *x509.Certificate) string {
	return fingerprintSPKI(cert.RawSubjectPublicKeyInfo)
}

func fingerprintSPKI(spki []byte) string {
	sum := sha256.Sum256(spki)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Fingerprint returns the node identity, or "" when CertDER is not a
// certificate (an Identity from Generate or Load always is).
func (id *Identity) Fingerprint() string {
	cert, err := x509.ParseCertificate(id.CertDER)
	if err != nil {
		return ""
	}
	return SPKIFingerprint(cert)
}

// String, GoString and LogValue show only the fingerprint, so the private
// key never reaches a log line or an error string (NFR-OPS-002).
func (id *Identity) String() string {
	if id == nil {
		return "<nil>"
	}
	return "Identity{" + id.Fingerprint() + "}"
}

// GoString is String, for %#v.
func (id *Identity) GoString() string { return id.String() }

// LogValue logs the fingerprint only.
func (id *Identity) LogValue() slog.Value {
	if id == nil {
		return slog.StringValue("<nil>")
	}
	return slog.GroupValue(slog.String("fingerprint", id.Fingerprint()))
}

// TLSCertificate returns the identity as a TLS certificate, for the Client
// API's client side and the Node API's server side alike.
func (id *Identity) TLSCertificate() tls.Certificate {
	c := tls.Certificate{Certificate: [][]byte{id.CertDER}, PrivateKey: id.Key}
	if leaf, err := x509.ParseCertificate(id.CertDER); err == nil {
		c.Leaf = leaf
	}
	return c
}

// Save writes the key (0600) and the certificate (0644) into dir, each
// atomically but not as a pair, so it is only called on a wiped directory
// (fresh setup, D-028); a crash between the two writes then leaves no
// identity, not a mismatched one. dir must exist; the state package checks
// its mode.
func (id *Identity) Save(dir string) error {
	keyDER, err := x509.MarshalPKCS8PrivateKey(id.Key)
	if err != nil {
		return fmt.Errorf("encode node key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: id.CertDER})
	if err := atomicfile.WriteFile(filepath.Join(dir, KeyFile), keyPEM, 0o600); err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dir, CertFile), certPEM, 0o644)
}

// Load reads the identity Save wrote into dir. A missing file gives an error
// that matches fs.ErrNotExist; a key that is not P-256 or does not belong to
// the certificate is an error.
func Load(dir string) (*Identity, error) {
	keyPEM, err := os.ReadFile(filepath.Join(dir, KeyFile)) //nolint:gosec // the agent's own state directory
	if err != nil {
		return nil, fmt.Errorf("read node key: %w", err)
	}
	certPEM, err := os.ReadFile(filepath.Join(dir, CertFile)) //nolint:gosec // the agent's own state directory
	if err != nil {
		return nil, fmt.Errorf("read node certificate: %w", err)
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil || kb.Type != "PRIVATE KEY" {
		return nil, errors.New(KeyFile + ": no PRIVATE KEY PEM block")
	}
	cb, _ := pem.Decode(certPEM)
	if cb == nil || cb.Type != "CERTIFICATE" {
		return nil, errors.New(CertFile + ": no CERTIFICATE PEM block")
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", KeyFile, err)
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New(KeyFile + ": not a P-256 key")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", CertFile, err)
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return nil, errors.New(KeyFile + " does not belong to " + CertFile)
	}
	return &Identity{Key: key, CertDER: cb.Bytes}, nil
}
