package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// Verifies: NFR-SEC-008 (ADR 0191: a browser that asks for the public name gets its certificate; one that asks for a
// home name, and the health check and speakers' announcer, which name nothing, get motif's own as before; plain HTTP
// at the public name leads to the public name)
func TestPublicNameHasItsOwnCertificate(t *testing.T) {
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{PublicOrigin: "https://motif.local"}
	cfg.Keys.BrowserCertFile = filepath.Join(dir, keys.BrowserCertFile)
	cfg.Keys.BrowserKeyFile = filepath.Join(dir, keys.BrowserKeyFile)
	pair, err := keys.LoadBrowser(cfg)
	if err != nil {
		t.Fatal(err)
	}
	certs, err := keys.NewBrowserCertificates(cfg, pair, nil)
	if err != nil {
		t.Fatal(err)
	}
	presented := func(c *tls.Config, name string) *x509.Certificate {
		t.Helper()
		client, server := net.Pipe()
		defer func() { _ = client.Close() }()
		go func() { _ = tls.Server(server, c).HandshakeContext(t.Context()) }()
		conn := tls.Client(client, &tls.Config{ServerName: name, InsecureSkipVerify: true}) // #nosec G402 -- the test looks at the certificate itself.
		if err := conn.HandshakeContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		return conn.ConnectionState().PeerCertificates[0]
	}
	log := slog.New(slog.DiscardHandler)
	if publicCertificate(cfg, log) != nil || publicOrigin(nil) != "" {
		t.Fatal("a server without a public name has one")
	}

	const host = "my-motif.duckdns.org"
	cfg.PublicCertificate = config.PublicCertificate{DuckDNSName: "my-motif", Directory: t.TempDir()}
	if got := presented(browserTLS(certs, publicCertificate(cfg, log)), host); !keys.Presents(pair.Leaf, got) {
		t.Error("before the first public certificate the server presents another one than its own")
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	if err := os.WriteFile(filepath.Join(cfg.PublicCertificate.Directory, "certificate.pem"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	public := publicCertificate(cfg, log)
	if got := publicOrigin(public); got != "https://"+host {
		t.Errorf("origin %q", got)
	}
	for name, want := range map[string]bool{host: true, "motif.local": false, "": false, "evil.example": false} {
		if got := string(presented(browserTLS(certs, public), name).Raw) == string(der); got != want {
			t.Errorf("name %q: public certificate %v, want %v", name, got, want)
		}
	}

	for asked, want := range map[string]string{
		host: "https://" + host + "/x?y=1", "My-Motif.DuckDNS.org:80": "https://" + host + "/x?y=1",
		"motif.local": "https://motif.local/x?y=1", "evil.example": "https://motif.local/x?y=1",
	} {
		req := httptest.NewRequest(http.MethodGet, "/x?y=1", nil)
		req.Host = asked
		rec := httptest.NewRecorder()
		plainHandler(certs.CA(), cfg.Origin(), public.Host()).ServeHTTP(rec, req)
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("http://%s leads to %q, want %q", asked, got, want)
		}
	}
}
