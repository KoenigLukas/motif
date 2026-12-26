package trustpage

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

const (
	iPhone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.0 Mobile/15E148 Safari/604.1"
	pixel   = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36"
	macBook = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.0 Safari/605.1.15"
	foxWin  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0"
	edge    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0"
)

func homeCA(t *testing.T) *x509.Certificate {
	t.Helper()
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir, Hostname: "attic"}); err != nil {
		t.Fatal(err)
	}
	ca, err := keys.ReadCertificate("", filepath.Join(dir, keys.BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func request(t *testing.T, ca *x509.Certificate, target string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "evil.example"
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	Wrap(ca, "https://192.168.1.10", http.NotFoundHandler()).ServeHTTP(rec, req)
	return rec
}

func checkHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for name, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store", "Strict-Transport-Security": "",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if csp := h.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "default-src 'none'; style-src 'sha256-") ||
		!strings.HasSuffix(csp, "; base-uri 'none'; form-action 'none'; frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy = %q", csp)
	}
}

// Verifies: NFR-APP-001 (the page is in English or German, by choice or by the browser's language), NFR-SEC-008
// (instructions only: no script, no fingerprint, nothing of the Host header)
func TestSetupPage(t *testing.T) {
	ca := homeCA(t)
	opened := regexp.MustCompile(`<details id="([a-z]+)" open>`)
	style := regexp.MustCompile(`(?s)<style>(.*)</style>`)
	for _, tc := range []struct {
		name, target, accept, agent string
		lang, open                  string
	}{
		{"nothing known", "/trust", "", "", "en", ""},
		{"German iPhone", "/trust", "de-AT,de;q=0.9,en;q=0.8", iPhone, "de", ios},
		{"English before German", "/trust", "fr, en-GB;q=0.8, de;q=0.5", pixel, "en", android},
		{"another language", "/trust", "fr-FR,fr;q=0.9", macBook, "en", mac},
		{"chosen English", "/trust?lang=en", "de", foxWin, "en", firefox},
		{"chosen German", "/trust?lang=de", "en", edge, "de", windows},
		{"an unknown choice", "/trust?lang=<script>", "de;q=x, de;q=0.1", "", "de", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, ca, tc.target, map[string]string{"Accept-Language": tc.accept, "User-Agent": tc.agent})
			body := rec.Body.String()
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Language") != tc.lang || !strings.Contains(body, `<html lang="`+tc.lang+`">`) {
				t.Errorf("%d in %q, want 200 in %q", rec.Code, rec.Header().Get("Content-Language"), tc.lang)
			}
			var open []string
			for _, m := range opened.FindAllStringSubmatch(body, -1) {
				open = append(open, m[1])
			}
			if got := strings.Join(open, ","); got != tc.open {
				t.Errorf("open instructions %q, want %q", got, tc.open)
			}
			checkHeaders(t, rec.Header())
			css := style.FindStringSubmatch(body)
			if css == nil {
				t.Fatal("no style element")
			}
			if sum := sha256.Sum256([]byte(css[1])); !strings.Contains(rec.Header().Get("Content-Security-Policy"), base64.StdEncoding.EncodeToString(sum[:])) {
				t.Error("the policy does not allow the page's own style")
			}
			fp := keys.CertFingerprint(ca)
			for _, bad := range []string{"<script", "evil.example", keys.DisplayFingerprint(fp), strings.TrimPrefix(fp, "sha256:"), "ZgotmplZ"} {
				if strings.Contains(body, bad) {
					t.Errorf("the page contains %q", bad)
				}
			}
			for _, want := range []string{`href="/trust/motif.crt"`, `href="https://192.168.1.10"`, ca.Subject.CommonName, "/motif-server fingerprint"} {
				if !strings.Contains(body, want) {
					t.Errorf("the page lacks %q", want)
				}
			}
		})
	}
	// Both languages explain the same devices, step by step.
	en, de := texts["en"].Devices, texts["de"].Devices
	for i := range en {
		if en[i].ID != de[i].ID || len(en[i].Steps) != len(de[i].Steps) {
			t.Errorf("%s and %s differ", en[i].ID, de[i].ID)
		}
	}
}

// Verifies: NFR-SEC-008 (the file is the public certificate of the authority and nothing else)
func TestCertificateDownload(t *testing.T) {
	ca := homeCA(t)
	rec := request(t, ca, "/trust/motif.crt", nil)
	checkHeaders(t, rec.Header())
	if rec.Header().Get("Content-Type") != "application/x-x509-ca-cert" || rec.Header().Get("Content-Disposition") != `attachment; filename="motif.crt"` {
		t.Errorf("headers %v", rec.Header())
	}
	// ParseCertificate refuses trailing data, so nothing follows the certificate.
	got, err := x509.ParseCertificate(rec.Body.Bytes())
	if err != nil || !bytes.Equal(got.Raw, ca.Raw) || bytes.Contains(rec.Body.Bytes(), []byte("PRIVATE")) {
		t.Errorf("not the certificate of the authority: %v", err)
	}
	if rec := request(t, nil, "/trust/motif.crt", nil); rec.Code != http.StatusNotFound {
		t.Errorf("without a home CA = %d, want the next handler", rec.Code)
	}
}
