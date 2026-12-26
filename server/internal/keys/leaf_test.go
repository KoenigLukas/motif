package keys

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// Verifies: NFR-SEC-005 (the development-certificate check does not depend on
// tls.X509KeyPair filling Leaf). Go 1.27 removed GODEBUG x509keypairleaf, so
// the old behavior (Leaf nil) cannot be switched on any more; loadPair sets
// Leaf itself, from the certificate it parsed and checked, so the guarantee
// holds on every Go version.
func TestLoadPairSetsLeafAndDevCertIsRefused(t *testing.T) {
	dir, cfg := devDir(t)
	certPath := filepath.Join(dir, BrowserCertFile)

	pair, err := loadPair("keys.browser_cert_file", certPath, "keys.browser_key_file", filepath.Join(dir, BrowserKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if pair.Leaf == nil {
		t.Fatal("loadPair left Leaf nil")
	}
	if len(pair.Certificate) == 0 || !bytes.Equal(pair.Leaf.Raw, pair.Certificate[0]) {
		t.Error("Leaf is not the first certificate of the pair")
	}
	if !IsDevelopmentCertificate(pair.Leaf) {
		t.Error("Leaf does not carry the development mark")
	}

	cfg.Mode = config.ModeProduction
	_, err = Load(cfg)
	if err == nil || !strings.Contains(err.Error(), "development secret") {
		t.Fatalf("Load() = %v, want a refusal of the development certificate", err)
	}
}
