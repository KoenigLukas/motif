package identity

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The contract's KeyFingerprint pattern (contracts/openapi/common.yaml).
var fingerprintPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// A throwaway P-256 test key (not a secret) and the SHA-256 of its SPKI DER,
// computed independently with
// `openssl pkey -in k.pem -pubout -outform DER | sha256sum`.
const (
	vectorKeyPEM = `-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQg9NYZu+PawWbmZKgJ
W42lUeqtubQlfFr6U2dzPVXdv7ihRANCAATAcpTQhIvu7vaYNPTvYiRdswp0uzpY
0NkIi6PsNI9K4X6oMIv11DERuQabLbHBQEJIBOk2g2u8uZPdXxJumm5r
-----END PRIVATE KEY-----
`
	vectorFingerprint = "sha256:e6df0e63205b5f36069eed5bef58c81074c7658c42806f19fca95c4ed6bb58a7"
)

func vectorKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	b, _ := pem.Decode([]byte(vectorKeyPEM))
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k.(*ecdsa.PrivateKey)
}

func selfSigned(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "vector"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// Verifies: FR-DISC-001 (the node identity is the key fingerprint, ADR 0015)
func TestFingerprintKnownVector(t *testing.T) {
	key := vectorKey(t)
	id := &Identity{Key: key, CertDER: selfSigned(t, key)}
	if got := id.Fingerprint(); got != vectorFingerprint {
		t.Fatalf("Fingerprint() = %s, want %s", got, vectorFingerprint)
	}
	cert, err := x509.ParseCertificate(id.CertDER)
	if err != nil {
		t.Fatal(err)
	}
	if got := SPKIFingerprint(cert); got != vectorFingerprint {
		t.Fatalf("SPKIFingerprint() = %s, want %s", got, vectorFingerprint)
	}
	// Another certificate of the same key has the same identity.
	if got := (&Identity{Key: key, CertDER: selfSigned(t, key)}).Fingerprint(); got != vectorFingerprint {
		t.Fatalf("second certificate: %s, want %s", got, vectorFingerprint)
	}
}

// Verifies: FR-DISC-001, NFR-OPS-002 (identity survives a restart)
func TestGenerateSaveLoadRoundTrip(t *testing.T) {
	id, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	fp := id.Fingerprint()
	if !fingerprintPattern.MatchString(fp) {
		t.Fatalf("fingerprint %q does not match the contract pattern", fp)
	}
	cert, err := x509.ParseCertificate(id.CertDER)
	if err != nil {
		t.Fatal(err)
	}
	if !cert.NotAfter.Equal(noExpiry) {
		t.Errorf("NotAfter = %v, want %v", cert.NotAfter, noExpiry)
	}
	for _, u := range []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth} {
		found := false
		for _, have := range cert.ExtKeyUsage {
			found = found || have == u
		}
		if !found {
			t.Errorf("certificate lacks extended key usage %v", u)
		}
	}

	dir := t.TempDir()
	if err := id.Save(dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{KeyFile: 0o600, CertFile: 0o644} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != want {
			t.Errorf("%s mode = %v, want %v", name, got, want)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("dir holds %d entries, want 2 (no temporary files)", len(entries))
	}
	keyPEM, _ := os.ReadFile(filepath.Join(dir, KeyFile))
	if !strings.HasPrefix(string(keyPEM), "-----BEGIN PRIVATE KEY-----") {
		t.Errorf("%s is not PKCS#8 PEM", KeyFile)
	}

	back, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if back.Fingerprint() != fp {
		t.Fatalf("loaded fingerprint %s, want %s", back.Fingerprint(), fp)
	}
	// The loaded pair works as a TLS certificate.
	tc := back.TLSCertificate()
	if tc.Leaf == nil || SPKIFingerprint(tc.Leaf) != fp {
		t.Fatal("TLSCertificate has no matching leaf")
	}
	if _, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: back.CertDER}), keyPEM); err != nil {
		t.Fatalf("key pair: %v", err)
	}

	// A fresh identity is a new node (D-028).
	other, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if other.Fingerprint() == fp {
		t.Fatal("two generated identities share a fingerprint")
	}
}
