package server

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// Verifies: NFR-SEC-008 (Plain HTTP: only the two paths of the setup page are served, and only with a home CA;
// everything else redirects to the configured origin, whatever the Host header says)
func TestPlainHTTPServesOnlyTheSetupPage(t *testing.T) {
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	ca, err := keys.ReadCertificate("", filepath.Join(dir, keys.BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://motif.local"
	for _, tc := range []struct {
		ca             *x509.Certificate
		method, target string
		want           int
	}{
		{ca, http.MethodGet, "/trust", http.StatusOK},
		{ca, http.MethodHead, "/trust?lang=de", http.StatusOK},
		{ca, http.MethodGet, "/trust/motif.crt", http.StatusOK},
		{ca, http.MethodPost, "/trust", http.StatusPermanentRedirect},
		{ca, http.MethodGet, "/", http.StatusPermanentRedirect},
		{ca, http.MethodGet, "/trust/", http.StatusPermanentRedirect},
		{ca, http.MethodGet, "/trust/browser.key", http.StatusPermanentRedirect},
		{ca, http.MethodGet, "/api/v1/health/ready?x=1", http.StatusPermanentRedirect},
		{nil, http.MethodGet, "/trust", http.StatusPermanentRedirect},
		{nil, http.MethodGet, "/trust/motif.crt", http.StatusPermanentRedirect},
	} {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		req.Host = "evil.example"
		rec := httptest.NewRecorder()
		plainHandler(tc.ca, origin, "").ServeHTTP(rec, req)
		location := ""
		if tc.want == http.StatusPermanentRedirect {
			location = origin + tc.target
		}
		if rec.Code != tc.want || rec.Header().Get("Location") != location {
			t.Errorf("CA %v, %s %s = %d to %q, want %d to %q", tc.ca != nil, tc.method, tc.target, rec.Code, rec.Header().Get("Location"), tc.want, location)
		}
	}
}
