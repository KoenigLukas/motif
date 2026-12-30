package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeEngine records calls and moves its containers between states.
type fakeEngine struct {
	mu     sync.Mutex
	calls  []string
	states map[string]state
	err    error
	// polls is how many inspect calls still show the old state after an action.
	polls   int
	pending map[string]state
	left    map[string]int
}

func newFake() *fakeEngine {
	return &fakeEngine{
		states:  map[string]state{"db": {Running: true, Health: "healthy"}, "server": {Running: true, Health: "healthy"}},
		pending: map[string]state{}, left: map[string]int{},
	}
}

func (f *fakeEngine) move(service, name string, to state) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+service)
	if f.err != nil {
		return f.err
	}
	f.pending[service], f.left[service] = to, f.polls
	return nil
}

func (f *fakeEngine) stop(_ context.Context, s string) error {
	return f.move(s, "stop", state{})
}

func (f *fakeEngine) start(_ context.Context, s string) error {
	return f.move(s, "start", state{Running: true, Health: "healthy"})
}

func (f *fakeEngine) restart(_ context.Context, s string) error {
	return f.move(s, "restart", state{Running: true, Health: "starting"})
}

func (f *fakeEngine) inspect(_ context.Context, s string) (state, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.pending[s]; ok {
		if f.left[s] > 0 {
			f.left[s]--
		} else {
			f.states[s] = p
			delete(f.pending, s)
		}
	}
	return f.states[s], nil
}

func do(t *testing.T, h http.Handler, method, path string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil && rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
		t.Fatalf("%s %s: body %q is not JSON: %v", method, path, rec.Body.String(), err)
	}
	return rec.Code, body
}

func TestEndpoints(t *testing.T) {
	f := newFake()
	f.polls = 2
	h := newHandler(f, time.Millisecond, 5*time.Second)

	if code, body := do(t, h, "GET", "/health"); code != 200 || body["ok"] != true {
		t.Fatalf("health = %d %v", code, body)
	}
	if code, body := do(t, h, "POST", "/database/stop"); code != 200 || body["ok"] != true {
		t.Fatalf("stop = %d %v", code, body)
	}
	if f.states["db"].Running {
		t.Error("stop returned while the database still runs")
	}
	if code, body := do(t, h, "POST", "/database/start"); code != 200 || body["ok"] != true {
		t.Fatalf("start = %d %v", code, body)
	}
	if s := f.states["db"]; !s.Running || s.Health != "healthy" {
		t.Errorf("start returned before the database was healthy: %+v", s)
	}
	if code, body := do(t, h, "POST", "/server/restart"); code != 200 || body["ok"] != true {
		t.Fatalf("restart = %d %v", code, body)
	}
	// Readiness may still be pending: only running is promised.
	if s := f.states["server"]; !s.Running {
		t.Errorf("server state after restart = %+v, want running", s)
	}
	if got := strings.Join(f.calls, ","); got != "stop db,start db,restart server" {
		t.Errorf("engine calls = %s", got)
	}
}

// Verifies: FR-AUDIO-004 (the browser tests reach the phones of the fake Spotify service here, with the
// name of the device as it was sent)
func TestSpotifyPassedOn(t *testing.T) {
	var got string
	phones := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.EscapedPath()
		reply(w, http.StatusOK, nil)
	}))
	defer phones.Close()
	h, err := withSpotify(newHandler(newFake(), time.Millisecond, time.Second), phones.URL)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := do(t, h, "POST", "/spotify/devices/Lounge%20%2F%20east/play"); code != http.StatusOK || got != "POST /devices/Lounge%20%2F%20east/play" {
		t.Errorf("answer %d, passed on as %q", code, got)
	}
	if code, body := do(t, h, "GET", "/health"); code != http.StatusOK || body["ok"] != true {
		t.Errorf("health = %d %v", code, body)
	}
}
