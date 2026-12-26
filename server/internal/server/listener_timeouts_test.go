package server

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// Verifies: NFR-SEC-001 (BUG-002: a client that sends its headers and then
// trickles the body past requests.read_timeout is cut; the configured bounds
// reach the listener)
func TestListenerCutsASlowBody(t *testing.T) {
	req := config.Requests{ReadTimeout: config.Duration(300 * time.Millisecond), WriteTimeout: config.Duration(5 * time.Second)}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := newHTTPServer(context.Background(), h, nil, req, log.New(io.Discard, "", 0))
	if srv.ReadTimeout != 300*time.Millisecond || srv.WriteTimeout != 5*time.Second || srv.ReadHeaderTimeout == 0 {
		t.Fatalf("timeouts = read %s write %s header %s", srv.ReadTimeout, srv.WriteTimeout, srv.ReadHeaderTimeout)
	}
	ts := httptest.NewUnstartedServer(nil)
	ts.Config = srv
	ts.Start()
	t.Cleanup(ts.Close)

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	hr, err := http.NewRequest(http.MethodPost, ts.URL, pr)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan *http.Response, 1)
	go func() {
		resp, err := ts.Client().Do(hr)
		if err != nil {
			done <- nil
			return
		}
		done <- resp
	}()
	_, _ = pw.Write([]byte("x")) // then the client goes quiet
	select {
	case resp := <-done:
		if resp != nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				t.Fatalf("status = %d, a body that never ends was accepted", resp.StatusCode)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the slow body was not cut by requests.read_timeout")
	}
}
