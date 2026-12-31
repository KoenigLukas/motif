package lyrics

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// service is LRCLIB as it answered on 2026-12-30, with words of our own.
type service struct {
	*httptest.Server
	mu      sync.Mutex
	artists []string // asked for
	agent   string
	answer  func(w http.ResponseWriter, artist string)
}

func newService(t *testing.T) *service {
	s := &service{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/get" || q.Get("track_name") != "Moon" || q.Get("duration") != "201" || q.Has("album_name") {
			t.Errorf("asked %s", r.URL)
		}
		s.mu.Lock()
		s.artists, s.agent = append(s.artists, q.Get("artist_name")), r.UserAgent()
		s.mu.Unlock()
		s.answer(w, q.Get("artist_name"))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *service) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.artists)
}

func words(body string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(body)) }
}

func refuse(status int, after string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Retry-After", after)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"no","statusCode":0}`))
	}
}

var moon = Song{Title: "Moon", Artist: "Ada", Length: 200_600 * time.Millisecond}

// Verifies: FR-APP-016 (words with times win; what the service lacks or
// cannot read is no words, and is not asked again for a day)
func TestFind(t *testing.T) {
	t.Parallel()
	const found = `{"id":1,"instrumental":false,"plainLyrics":"One\nTwo\n","syncedLyrics":"[00:01.50] One\n[00:03.00] Two\n[00:05.00] "}`
	for name, c := range map[string]struct {
		song   Song
		answer func(http.ResponseWriter, string)
		lines  int
		timed  bool
		asked  []string
	}{
		"with times":    {moon, words(found), 3, true, []string{"Ada"}},
		"without times": {moon, words(`{"plainLyrics":"One\nTwo\n","syncedLyrics":null}`), 2, false, []string{"Ada"}},
		"instrumental":  {moon, words(`{"instrumental":true,"plainLyrics":null,"syncedLyrics":null}`), 0, false, []string{"Ada"}},
		"not there":     {moon, refuse(404, ""), 0, false, []string{"Ada"}},
		"with a guest": {Song{"Moon", "Ada feat. Bo", moon.Length}, func(w http.ResponseWriter, artist string) {
			if artist != "Ada" {
				refuse(404, "")(w, artist)
				return
			}
			words(found)(w, artist)
		}, 3, true, []string{"Ada feat. Bo", "Ada"}},
		"no artist": {Song{"Moon", "", moon.Length}, nil, 0, false, nil},
		"no length": {Song{"Moon", "Ada", 0}, nil, 0, false, nil},
		"too long":  {Song{"Moon", "Ada", 2 * time.Hour}, nil, 0, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newService(t)
			s.answer = c.answer
			f := NewFinder(s.URL, nil)
			for range 2 {
				if got := f.Find(t.Context(), c.song); len(got.Lines) != c.lines || got.Timed != c.timed {
					t.Errorf("words = %+v", got)
				}
			}
			if !slices.Equal(s.asked(), c.asked) {
				t.Errorf("asked for %q, want %q", s.asked(), c.asked)
			}
			if len(c.asked) == 0 {
				return
			}
			if s.agent != "motif/dev (https://github.com/KoenigLukas/motif)" {
				t.Errorf("agent %q", s.agent)
			}
			f.now = func() time.Time { return time.Now().Add(keep + time.Minute) }
			f.Find(t.Context(), c.song)
			if len(s.asked()) != 2*len(c.asked) {
				t.Errorf("a day later asked %d times", len(s.asked()))
			}
		})
	}
}

// Verifies: FR-APP-016 (a service that refuses is left alone as long as it
// says, and the log names no song)
func TestFindAfterRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer      func(http.ResponseWriter, string)
		quiet, over time.Duration
	}{
		"too many":   {refuse(429, "600"), 599 * time.Second, 790 * time.Second},
		"overloaded": {refuse(503, ""), 59 * time.Second, 61 * time.Second},
		"a redirect": {refuse(302, "x"), 59 * time.Second, 61 * time.Second},
		"no JSON":    {words("<html>"), 59 * time.Second, 61 * time.Second},
		"no answer":  {func(http.ResponseWriter, string) { panic(http.ErrAbortHandler) }, 59 * time.Second, 61 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newService(t)
			s.answer = c.answer
			var log bytes.Buffer
			f := NewFinder(s.URL, slog.New(slog.NewTextHandler(&log, nil)))
			at := time.Now()
			f.now = func() time.Time { return at }
			f.Find(t.Context(), moon)
			at = at.Add(c.quiet)
			f.Find(t.Context(), moon)
			if len(s.asked()) != 1 {
				t.Errorf("asked %d times while it wants none", len(s.asked()))
			}
			at = at.Add(c.over - c.quiet)
			f.Find(t.Context(), moon)
			if len(s.asked()) != 2 {
				t.Errorf("asked %d times after the wait, want 2", len(s.asked()))
			}
			if l := log.String(); !strings.Contains(l, "no answer about lyrics") || strings.Contains(l, "Moon") || strings.Contains(l, "Ada") {
				t.Errorf("log: %s", l)
			}
		})
	}
}

// Verifies: FR-APP-016 (a caller that left is no failure of the service; the
// oldest answer makes room)
func TestFindKeepsToItself(t *testing.T) {
	t.Parallel()
	s := newService(t)
	s.answer = words(`{"plainLyrics":"One"}`)
	f := NewFinder(s.URL, nil)
	left, cancel := context.WithCancel(t.Context())
	cancel()
	if got := f.Find(left, moon); len(got.Lines) != 0 {
		t.Errorf("words = %+v", got)
	}
	for i := range maxKept {
		f.kept[Song{Title: "x", Length: time.Duration(i)}] = keptWords{until: time.Now().Add(time.Hour + time.Duration(i)*time.Second)}
	}
	if got := f.Find(t.Context(), moon); len(got.Lines) != 1 {
		t.Errorf("words = %+v", got)
	}
	if _, ok := f.kept[Song{Title: "x"}]; ok || len(f.kept) != maxKept {
		t.Errorf("%d kept, the oldest: %v", len(f.kept), ok)
	}
	if f.Forget(); len(f.kept) != 0 {
		t.Error("still kept")
	}
}
