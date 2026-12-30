package web

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

// embeddedLike is a bundle like the embedded one: no modification times.
func embeddedLike() fstest.MapFS {
	return fstest.MapFS{
		"index.html":      {Data: []byte(page)},
		"assets/app.js":   {Data: []byte(strings.Repeat("console.log(1);\n", 200))},
		"assets/tiny.js":  {Data: []byte("1")},
		"assets/font.bin": {Data: []byte(strings.Repeat("a", 4000))},
	}
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Verifies: FR-APP-001 (a text file goes out compressed to a client that takes it)
func TestBundleFileCompressed(t *testing.T) {
	bundle := embeddedLike()
	h := Handler(bundle, notAllowed())
	plain := string(bundle["assets/app.js"].Data)

	resp := serve(t, h, http.MethodGet, "/assets/app.js", map[string]string{"Accept-Encoding": "br, gzip"})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "gzip" || resp.Header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if resp.Header.Get("Content-Security-Policy") != filePolicy || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("security headers %v", resp.Header)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(zr); err != nil || string(got) != plain {
		t.Errorf("decompressed %d bytes (%v), want %d", len(got), err, len(plain))
	}

	resp = serve(t, h, http.MethodHead, "/assets/app.js", map[string]string{"Accept-Encoding": "gzip"})
	if got := body(t, resp); got != "" || resp.Header.Get("Content-Length") == "" {
		t.Errorf("HEAD: body %q, headers %v", got, resp.Header)
	}

	for name, hdr := range map[string]map[string]string{
		"no Accept-Encoding": nil,
		"gzip refused":       {"Accept-Encoding": "*, gzip;q=0"},
		"other coding":       {"Accept-Encoding": "br"},
	} {
		resp := serve(t, h, http.MethodGet, "/assets/app.js", hdr)
		if resp.Header.Get("Content-Encoding") != "" || body(t, resp) != plain {
			t.Errorf("%s: not the plain file, headers %v", name, resp.Header)
		}
	}
	for _, p := range []string{"/assets/tiny.js", "/assets/font.bin"} {
		if resp := serve(t, h, http.MethodGet, p, map[string]string{"Accept-Encoding": "gzip"}); resp.Header.Get("Content-Encoding") != "" {
			t.Errorf("GET %s compressed", p)
		}
	}

	resp = serve(t, h, http.MethodGet, "/assets/app.js", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-6"})
	if got := body(t, resp); resp.StatusCode != http.StatusPartialContent || got != plain[:7] {
		t.Errorf("range = %d %q", resp.StatusCode, got)
	}
}

// Verifies: FR-APP-001 (an unchanged file is not sent again, although embedded files have no modification time)
func TestBundleFileRevalidates(t *testing.T) {
	h := Handler(embeddedLike(), notAllowed())
	tags := map[string]bool{}
	for _, enc := range []string{"", "gzip"} {
		for _, p := range []string{"/assets/app.js", "/assets/font.bin"} {
			hdr := map[string]string{"Accept-Encoding": enc}
			tag := serve(t, h, http.MethodGet, p, hdr).Header.Get("ETag")
			if tag == "" {
				t.Fatalf("GET %s (%q) without ETag", p, enc)
			}
			tags[tag] = true
			hdr["If-None-Match"] = `"other", W/` + tag
			resp := serve(t, h, http.MethodGet, p, hdr)
			if resp.StatusCode != http.StatusNotModified || body(t, resp) != "" {
				t.Errorf("conditional GET %s (%q) = %d", p, enc, resp.StatusCode)
			}
			hdr["If-None-Match"] = `"other"`
			if resp := serve(t, h, http.MethodGet, p, hdr); resp.StatusCode != http.StatusOK {
				t.Errorf("GET %s (%q) with another tag = %d", p, enc, resp.StatusCode)
			}
		}
	}
	if len(tags) != 3 { // app.js plain and gzip, font.bin plain
		t.Errorf("tags %v, want 3 different ones", tags)
	}
}

// Verifies: FR-APP-001 (a file named after its content is not asked for again; every other one is)
func TestHashedFilesStayInTheBrowser(t *testing.T) {
	bundle := embeddedLike()
	for _, name := range []string{"assets/index-DZc503Rr.js", "assets/grain-CYKp_t9i.svg", "assets/index-main.js", "early-read.js"} {
		bundle[name] = &fstest.MapFile{Data: []byte(strings.Repeat("a", 2000))}
	}
	h := Handler(bundle, notAllowed())
	const keep = "public, max-age=31536000, immutable"
	for p, want := range map[string]string{
		"/assets/index-DZc503Rr.js": keep, "/assets/grain-CYKp_t9i.svg": keep,
		"/assets/app.js": "", "/assets/index-main.js": "", "/early-read.js": "", "/assets/index-DZc503Rx.js": "no-store",
	} {
		for _, coding := range []string{"gzip", "identity"} {
			resp := serve(t, h, http.MethodGet, p, map[string]string{"Accept-Encoding": coding})
			if got := resp.Header.Get("Cache-Control"); got != want {
				t.Errorf("GET %s (%s): Cache-Control %q, want %q", p, coding, got, want)
			}
		}
	}
}
