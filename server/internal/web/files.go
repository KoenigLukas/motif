package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// bundleFile is one file of the bundle as it goes over the wire: its content
// tag and, for a text file that gets smaller, a gzip copy.
type bundleFile struct {
	etag        string // quoted, of the plain content
	contentType string // of the gzip copy; the file server finds the plain one's
	compressed  []byte // nil: always served plain
	gzipETag    string
}

// bundleFiles serves the files of an immutable bundle. The embedded files have
// no modification time, so the content tag is what a browser revalidates with.
type bundleFiles struct {
	plain http.Handler
	files map[string]func() bundleFile
}

func newBundleFiles(bundle fs.FS) bundleFiles {
	b := bundleFiles{plain: http.FileServerFS(bundle), files: map[string]func() bundleFile{}}
	_ = fs.WalkDir(bundle, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			// Made on the first request for the file, then kept.
			b.files[name] = sync.OnceValue(func() bundleFile { return loadBundleFile(bundle, name) })
		}
		return nil
	})
	return b
}

// gzipTypes are the file types worth compressing; fonts and pictures already are.
var gzipTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".json": "application/json",
}

func loadBundleFile(bundle fs.FS, name string) bundleFile {
	data, err := fs.ReadFile(bundle, name)
	if err != nil {
		return bundleFile{} // the file server answers for it
	}
	sum := sha256.Sum256(data)
	tag := base64.RawURLEncoding.EncodeToString(sum[:16])
	f := bundleFile{etag: `"` + tag + `"`}
	contentType, ok := gzipTypes[path.Ext(name)]
	if !ok {
		return f
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression) // fails only on an unknown level
	_, _ = zw.Write(data)                                    // a bytes.Buffer takes every write
	_ = zw.Close()
	if buf.Len() < len(data) {
		f.contentType, f.compressed, f.gzipETag = contentType, buf.Bytes(), `"`+tag+`-gzip"`
	}
	return f
}

// hashedName matches the files whose name the build makes from their content.
var hashedName = regexp.MustCompile(`^assets/[^/]+-[\w-]{8}\.\w+$`)

// serve answers a GET or HEAD for the bundle file name. A range request gets
// the plain file, so its offsets count uncompressed bytes.
func (b bundleFiles) serve(w http.ResponseWriter, r *http.Request, name string) {
	load, ok := b.files[name]
	if !ok {
		b.plain.ServeHTTP(w, r)
		return
	}
	f := load()
	h := w.Header()
	if hashedName.MatchString(name) {
		// Another content has another name (ADR 0171), so a browser need not ask.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if f.compressed != nil {
		h.Set("Vary", "Accept-Encoding")
	}
	if f.compressed == nil || r.Header.Get("Range") != "" || strings.HasSuffix(r.URL.Path, "/") || !AcceptsGzip(r.Header) {
		if f.etag != "" {
			h.Set("ETag", f.etag)
		}
		b.plain.ServeHTTP(w, r)
		return
	}
	h.Set("ETag", f.gzipETag)
	h.Set("Content-Type", f.contentType)
	h.Set("Content-Encoding", "gzip")
	h.Set("Content-Length", strconv.Itoa(len(f.compressed))) // net/http leaves it out for an encoded body
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(f.compressed))
}

// AcceptsGzip reports whether the client takes gzip: named (or "*") without a
// zero weight. The browsers of the web interface all name it.
func AcceptsGzip(h http.Header) bool {
	wildcard := false
	for _, part := range strings.Split(strings.Join(h.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(part, ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "*" {
			continue
		}
		key, value, _ := strings.Cut(strings.TrimSpace(params), "=")
		weight, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		refused := strings.EqualFold(strings.TrimSpace(key), "q") && (err != nil || weight <= 0)
		if coding == "gzip" {
			return !refused
		}
		wildcard = !refused
	}
	return wildcard
}
