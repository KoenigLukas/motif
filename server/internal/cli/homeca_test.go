package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// writeSelfSigned writes a self-signed browser pair of the organisation into dir.
func writeSelfSigned(t *testing.T, dir, organization string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "motif", Organization: []string{organization}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		keys.BrowserCertFile: {Type: "CERTIFICATE", Bytes: der}, keys.BrowserKeyFile: {Type: "PRIVATE KEY", Bytes: pkcs8},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Verifies: NFR-SEC-008 (Fingerprint verifiable: the command shows the certificate in use and, only with a home CA,
// the one that devices install), FR-OPS-002 (init says when it replaced the old pair)
func TestFingerprintOfTheHomeCA(t *testing.T) {
	const caLine = "home certificate authority SHA-256 (as devices show it): "
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "keys")
	cfgPath := writeConfig(t, dir, "")
	run := func(args ...string) string {
		t.Helper()
		code, out, errOut := runCLI(t, args...)
		if code != ExitOK {
			t.Fatalf("%v: exit %d, %s", args, code, errOut)
		}
		return out
	}
	browser := func() *x509.Certificate {
		t.Helper()
		cert, err := keys.ReadCertificate("", filepath.Join(keyDir, keys.BrowserCertFile))
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	run("init", "--dir", keyDir)

	writeSelfSigned(t, keyDir, "Example Hosting")
	if out := run("fingerprint", "--config", cfgPath); strings.Contains(out, caLine) || !strings.Contains(out, "browser certificate SHA-256: "+keys.CertFingerprint(browser())+"\n") {
		t.Errorf("fingerprint of a foreign pair:\n%s", out)
	}

	writeSelfSigned(t, keyDir, "motif")
	if out := run("init", "--dir", keyDir); strings.Count(out, "replaced ") != 2 || strings.Contains(out, "created") {
		t.Errorf("init over the old pair:\n%s", out)
	}
	ca := keys.CertFingerprint(browser())
	out := run("fingerprint", "--config", cfgPath)
	if !strings.Contains(out, caLine+keys.DisplayFingerprint(ca)+"\n") || strings.Contains(out, "browser certificate SHA-256: "+ca) {
		t.Errorf("fingerprint of a home CA:\n%s", out)
	}
	if again := run("fingerprint", "--config", cfgPath); again != out {
		t.Errorf("the fingerprint changed between two runs:\n%s%s", out, again)
	}
}

// Verifies: FR-OPS-008 (the health check accepts the certificate that the home CA signed and refuses a foreign one)
func TestHealthcheckPinsTheHomeCA(t *testing.T) {
	ownPEM, own := announcePair(t)
	_, foreign := announcePair(t)
	for _, tc := range []struct {
		name      string
		presented tls.Certificate
		want      int
	}{
		{"the derived certificate", own, ExitOK},
		{"one of another home CA", foreign, ExitFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := http.StatusOK
			srv := readinessServer(t, tc.presented, &status)
			dir := t.TempDir()
			cfgPath := writeConfig(t, dir, fmt.Sprintf("listen:\n  https: %s\n", srv.Listener.Addr()))
			if err := os.Mkdir(filepath.Join(dir, "keys"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "keys", keys.BrowserCertFile), ownPEM, 0o600); err != nil {
				t.Fatal(err)
			}
			if code, _, errOut := runCLI(t, "healthcheck", "--config", cfgPath); code != tc.want {
				t.Errorf("exit %d, want %d: %s", code, tc.want, errOut)
			}
		})
	}
}
