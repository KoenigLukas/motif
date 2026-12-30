package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/operations"
)

// Verifies: FR-APP-017, ADR 0169 (a long answer goes out compressed to a client
// that takes it; a short one, an error and an answer without a body stay as
// they are)
func TestCompressLong(t *testing.T) {
	long := `{"items":["` + strings.Repeat("song ", gzipMinBytes) + `"]}`
	for name, tc := range map[string]struct {
		accept string
		status int
		body   string
		packed bool
	}{
		"long":              {"br, gzip", http.StatusOK, long, true},
		"status not set":    {"gzip", 0, long, true},
		"short":             {"gzip", http.StatusOK, `{"items":[]}`, false},
		"error":             {"gzip", http.StatusConflict, long, false},
		"no body":           {"gzip", http.StatusNoContent, "", false},
		"plain client":      {"", http.StatusOK, long, false},
		"client refuses it": {"gzip;q=0", http.StatusOK, long, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := compressLong(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				if tc.body != "" {
					if n, err := io.WriteString(w, tc.body); n != len(tc.body) || err != nil {
						t.Errorf("wrote %d of %d: %v", n, len(tc.body), err)
					}
				}
			}))
			// Twice: the second answer comes from a used compressor.
			for range 2 {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
				if tc.accept != "" {
					req.Header.Set("Accept-Encoding", tc.accept)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if want := max(tc.status, http.StatusOK); rec.Code != want {
					t.Errorf("status = %d, want %d", rec.Code, want)
				}
				if packed := rec.Header().Get("Content-Encoding") == "gzip"; packed != tc.packed {
					t.Fatalf("compressed = %v, want %v", packed, tc.packed)
				}
				var body io.Reader = rec.Body
				if tc.packed {
					if rec.Body.Len() > len(tc.body)/10 {
						t.Errorf("%d bytes of %d", rec.Body.Len(), len(tc.body))
					}
					zr, err := gzip.NewReader(rec.Body)
					if err != nil {
						t.Fatal(err)
					}
					body = zr
				}
				if got, err := io.ReadAll(body); err != nil || string(got) != tc.body {
					t.Errorf("body of %d bytes (%v), want %d", len(got), err, len(tc.body))
				}
			}
		})
	}
}

// Verifies: NFR-SEC-001, ADR 0169 (only operations of the contract that read or
// order songs are compressed, none that answers with a credential)
func TestGzipOperationsAreInTheContract(t *testing.T) {
	for id := range gzipOperations {
		if _, ok := operations.App.ByID(id); !ok {
			t.Errorf("%s is no operation", id)
		}
	}
}
