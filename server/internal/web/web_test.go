package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var (
	policyNonce = regexp.MustCompile(`^default-src 'self'; style-src 'self' 'nonce-([A-Za-z0-9+/]+={0,2})'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'$`)
	metaNonce   = regexp.MustCompile(`<meta property="csp-nonce" content="([^"]*)">`)
)

const page = "<!doctype html>\n<html>\n<HEAD>\n<title>t</title>\n</head>\n<body><header>x</header></body>\n</html>\n"

func testBundle() fstest.MapFS {
	mod := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return fstest.MapFS{
		"index.html":       {Data: []byte(page), ModTime: mod},
		"assets/app.js":    {Data: []byte("console.log(1)"), ModTime: mod},
		"assets/app.css":   {Data: []byte("body{}"), ModTime: mod},
		"assets/sub/x.txt": {Data: []byte("x"), ModTime: mod},
	}
}

func serve(t *testing.T, h http.Handler, method, target string, hdr map[string]string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func notAllowed() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
}

// checkHTML checks one HTML response and returns its nonce.
func checkHTML(t *testing.T, resp *http.Response, wantBody bool) string {
	t.Helper()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	m := policyNonce.FindStringSubmatch(resp.Header.Get("Content-Security-Policy"))
	if m == nil {
		t.Fatalf("Content-Security-Policy = %q", resp.Header.Get("Content-Security-Policy"))
	}
	if len(m[1]) < 22 { // 128 bits in base64
		t.Errorf("nonce %q too short", m[1])
	}
	for k, want := range map[string]string{
		"Cache-Control":             "no-store",
		"Content-Type":              "text/html; charset=utf-8",
		"X-Content-Type-Options":    "nosniff",
		"Referrer-Policy":           "no-referrer",
		"ETag":                      "",
		"Last-Modified":             "",
		"Strict-Transport-Security": "",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if !wantBody {
		if len(body) != 0 {
			t.Errorf("HEAD body %q", body)
		}
		return m[1]
	}
	metas := metaNonce.FindAllStringSubmatch(string(body), -1)
	if len(metas) != 1 {
		t.Fatalf("%d csp-nonce meta tags in %q", len(metas), body)
	}
	if metas[0][1] != m[1] {
		t.Errorf("meta nonce %q != header nonce %q", metas[0][1], m[1])
	}
	want := strings.Replace(page, "<HEAD>", "<HEAD>"+metas[0][0], 1)
	if string(body) != want {
		t.Errorf("body = %q, want %q", body, want)
	}
	return m[1]
}

// Verifies: NFR-APP-001, ADR 0048 (per-response style nonce)
func TestIndexNonceIsFreshAndMatchesMeta(t *testing.T) {
	h := Handler(testBundle(), notAllowed())
	seen := map[string]bool{}
	for _, p := range []string{"/", "/", "/index.html", "/rooms/123", "/assets/", "/assets/sub", "/deep/link?x=1"} {
		n := checkHTML(t, serve(t, h, http.MethodGet, p, nil), true)
		if seen[n] {
			t.Errorf("GET %s reused nonce %q", p, n)
		}
		seen[n] = true
	}
}

// Verifies: FR-APP-001 (bundle files keep their policy and caching)
func TestAssetsKeepFilePolicy(t *testing.T) {
	h := Handler(testBundle(), notAllowed())
	for p, want := range map[string]string{"/assets/app.js": "console.log(1)", "/assets/app.css": "body{}"} {
		resp := serve(t, h, http.MethodGet, p, nil)
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != want {
			t.Errorf("GET %s = %d %q", p, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Content-Security-Policy"); got != filePolicy {
			t.Errorf("GET %s policy %q", p, got)
		}
		if resp.Header.Get("Last-Modified") == "" || resp.Header.Get("Cache-Control") != "" {
			t.Errorf("GET %s caching: Last-Modified %q, Cache-Control %q", p, resp.Header.Get("Last-Modified"), resp.Header.Get("Cache-Control"))
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("GET %s security headers %v", p, resp.Header)
		}
		// Conditional requests for files still answer 304.
		resp = serve(t, h, http.MethodGet, p, map[string]string{"If-Modified-Since": resp.Header.Get("Last-Modified")})
		if resp.StatusCode != http.StatusNotModified {
			t.Errorf("conditional GET %s = %d", p, resp.StatusCode)
		}
	}
}

func TestMissingIndex(t *testing.T) {
	h := Handler(fstest.MapFS{}, notAllowed())
	if resp := serve(t, h, http.MethodGet, "/", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET / = %d", resp.StatusCode)
	}
}
