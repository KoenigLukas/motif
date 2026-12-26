// Package web serves the web interface bundle embedded in the server binary
// (ADR 0007) from the browser listener. Until milestone C delivers the
// bundle, dist/ holds a placeholder page.
//
// Files of the bundle are served with a content tag and, where the client
// takes it, compressed; every other GET or HEAD path gets index.html, so the single-page app can route on the client (SPA
// fallback). The API paths never reach this handler.
//
// index.html is served through a small template step (ADR 0048): every
// response carries a fresh style nonce in its Content-Security-Policy and in
// a <meta property="csp-nonce"> tag, which React Aria applies to the style
// elements it injects.
package web

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed dist
var dist embed.FS

// Bundle is the embedded bundle with index.html at its root.
var Bundle = mustSub(dist, "dist")

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// filePolicy is the Content-Security-Policy of every bundle file other than
// the HTML document.
const filePolicy = "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// nonceBytes is the nonce's entropy: 144 bits, 24 base64 characters without
// padding (ADR 0048 asks for at least 128 bits).
const nonceBytes = 18

// Handler serves bundle for GET and HEAD requests. Other methods are answered
// by notAllowed. index.html is read once here; the bundle is immutable.
func Handler(bundle fs.FS, notAllowed http.Handler) http.Handler {
	files := newBundleFiles(bundle)
	index := loadIndex(bundle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			notAllowed.ServeHTTP(w, r)
			return
		}
		setHeaders(w.Header())
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(bundle, name); err == nil && !st.IsDir() {
				files.serve(w, r, name)
				return
			}
		}
		// index.html for "/", unknown paths and directories (SPA fallback).
		index.serve(w, r)
	})
}

// indexPage is index.html split where the nonce meta tag goes: right after
// the <head> start tag. A document without one is served unchanged (the
// policy still carries the nonce).
type indexPage struct {
	found        bool
	before, rest []byte
	hasHead      bool
}

func loadIndex(bundle fs.FS) indexPage {
	data, err := fs.ReadFile(bundle, "index.html")
	if err != nil {
		return indexPage{}
	}
	at := headEnd(data)
	if at < 0 {
		return indexPage{found: true, before: data}
	}
	return indexPage{found: true, before: data[:at], rest: data[at:], hasHead: true}
}

// headEnd returns the offset just after the first <head> start tag (any case,
// with or without attributes), or -1 when there is none.
func headEnd(data []byte) int {
	// ASCII-only case folding on the original bytes: bytes.ToLower can change
	// the length of non-ASCII input and would shift the offsets.
	const tag = "<head"
	for i := 0; i+len(tag) <= len(data); i++ {
		if !bytes.EqualFold(data[i:i+len(tag)], []byte(tag)) || !isASCII(data[i:i+len(tag)]) {
			continue
		}
		end := i + len(tag)
		if end < len(data) && (data[end] == '>' || data[end] == ' ' || data[end] == '\t' || data[end] == '\n' || data[end] == '\r' || data[end] == '/') {
			if j := bytes.IndexByte(data[end:], '>'); j >= 0 {
				return end + j + 1
			}
			return -1
		}
		// "<header" and the like: keep scanning
	}
	return -1
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// serve writes the document with a fresh nonce. It sets no ETag or
// Last-Modified and ignores conditional and range headers, so every GET is a
// 200 with a new nonce and no cache can hand out an old one.
func (p indexPage) serve(w http.ResponseWriter, r *http.Request) {
	if !p.found {
		http.NotFound(w, r)
		return
	}
	nonce := newNonce()
	var body []byte
	if p.hasHead {
		meta := `<meta property="csp-nonce" content="` + nonce + `">`
		body = make([]byte, 0, len(p.before)+len(meta)+len(p.rest))
		body = append(body, p.before...)
		body = append(body, meta...)
		body = append(body, p.rest...)
	} else {
		body = p.before
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'nonce-"+nonce+"'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

// newNonce returns nonceBytes random bytes in standard base64. crypto/rand.Read
// never fails (it crashes the program instead).
func newNonce() string {
	b := make([]byte, nonceBytes)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// setHeaders adds the security headers of every bundle response. No HSTS:
// with a self-signed certificate it would stop users from accepting the
// certificate warning (ADR 0005). The HTML document replaces the policy with
// its nonce variant.
func setHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", filePolicy)
}
