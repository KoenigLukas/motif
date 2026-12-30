package httpapi

import (
	"compress/gzip"
	"net/http"
	"sync"

	"github.com/KoenigLukas/motif/server/internal/web"
)

// Long listings go out compressed (ADR 0169): a folder or a queue of thousands
// of songs is one to two megabytes of JSON, a tenth of it with gzip.

// gzipOperations are the operations whose long answers are compressed. An
// answer that carries a credential must not be among them: the size of a
// compressed answer tells something about its content.
var gzipOperations = map[string]bool{
	"browseLibrary":         true,
	"setLibraryFolderOrder": true,
	"getQueue":              true,
	"editQueue":             true,
}

// gzipMinBytes is the size from which an answer is compressed.
const gzipMinBytes = 8 << 10

var gzipWriters = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed) // fails only on an unknown level
	return zw
}}

// compressLong compresses the 200 answers of next from gzipMinBytes on, when
// the client takes gzip. It needs an answer written in one piece, as every JSON
// answer is; what a panic leaves unwritten is for recoverPanics.
func compressLong(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !web.AcceptsGzip(r.Header) {
			next.ServeHTTP(w, r)
			return
		}
		a := &gzipAnswer{ResponseWriter: w}
		next.ServeHTTP(a, r)
		if a.status != 0 && !a.sent { // an answer without a body
			w.WriteHeader(a.status)
		}
	})
}

// gzipAnswer holds the status back until the body shows whether it is long.
type gzipAnswer struct {
	http.ResponseWriter
	status int
	sent   bool
}

// Unwrap is for http.ResponseController.
func (a *gzipAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *gzipAnswer) WriteHeader(status int) {
	if a.status == 0 {
		a.status = status
	}
}

func (a *gzipAnswer) Write(b []byte) (int, error) {
	if a.sent {
		return a.ResponseWriter.Write(b)
	}
	a.sent = true
	if a.status == 0 {
		a.status = http.StatusOK
	}
	a.Header().Set("Vary", "Accept-Encoding")
	if a.status != http.StatusOK || len(b) < gzipMinBytes {
		a.ResponseWriter.WriteHeader(a.status)
		return a.ResponseWriter.Write(b)
	}
	a.Header().Set("Content-Encoding", "gzip")
	a.ResponseWriter.WriteHeader(a.status)
	zw := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(zw)
	zw.Reset(a.ResponseWriter)
	n, err := zw.Write(b)
	if err == nil {
		err = zw.Close()
	}
	return n, err
}
