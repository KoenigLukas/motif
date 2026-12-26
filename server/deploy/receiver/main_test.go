package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const id1 = "0123456789abcdef0123456789abcdef"

type fakeProc struct {
	done   chan struct{}
	once   sync.Once
	killed bool
}

func (p *fakeProc) Kill() error {
	p.killed = true
	p.once.Do(func() { close(p.done) })
	return nil
}
func (p *fakeProc) Done() <-chan struct{} { return p.done }

type fixture struct {
	s     *Server
	h     http.Handler
	dir   string
	procs []*fakeProc
	calls [][]any
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{dir: t.TempDir()}
	f.s = NewServer(f.dir, func(hostID, host string, port int, file string) (Process, error) {
		p := &fakeProc{done: make(chan struct{})}
		f.procs = append(f.procs, p)
		f.calls = append(f.calls, []any{hostID, host, port, file})
		return p, nil
	})
	f.h = f.s.Handler()
	return f
}

func (f *fixture) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func body(id string) string {
	return `{"hostId":"` + id + `","host":"audio","port":1704}`
}

// Verifies: FR-AUDIO-003, IR-AUDIO-002 (test receiver: start, idempotent start)
func TestStartAndIdempotentStart(t *testing.T) {
	f := newFixture(t)
	if w := f.do("POST", "/clients", body(id1)); w.Code != 201 {
		t.Fatalf("first start %d", w.Code)
	}
	if w := f.do("POST", "/clients", body(id1)); w.Code != 200 {
		t.Fatalf("second start %d", w.Code)
	}
	if len(f.calls) != 1 || f.calls[0][0] != id1 || f.calls[0][1] != "audio" || f.calls[0][2] != 1704 ||
		f.calls[0][3] != filepath.Join(f.dir, id1+".pcm") {
		t.Fatalf("calls %v", f.calls)
	}
	// Not running any more: a new POST starts it again.
	_ = f.procs[0].Kill()
	if w := f.do("POST", "/clients", body(id1)); w.Code != 201 || len(f.calls) != 2 {
		t.Fatalf("restart %d, calls %d", w.Code, len(f.calls))
	}
}

// Verifies: IR-AUDIO-002 (test receiver: only a contract host and port reach
// snapclient, never one that reads as an option)
func TestStartRefusesBadTransport(t *testing.T) {
	for _, req := range []string{
		`{"hostId":"` + id1 + `","host":"-h","port":1704}`,
		`{"hostId":"` + id1 + `","host":".audio","port":1704}`,
		`{"hostId":"` + id1 + `","host":"fd00::2","port":1704}`,
		`{"hostId":"` + id1 + `","host":"` + strings.Repeat("a", 254) + `","port":1704}`,
		`{"hostId":"` + id1 + `","host":"audio","port":65536}`,
		`{"hostId":"ABC","host":"audio","port":1704}`,
	} {
		f := newFixture(t)
		if w := f.do("POST", "/clients", req); w.Code != http.StatusBadRequest || len(f.calls) != 0 {
			t.Errorf("%s: %d, calls %d", req, w.Code, len(f.calls))
		}
	}
}
