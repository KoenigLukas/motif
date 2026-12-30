package httpapi

import (
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// spotifyCoverServer is an appServer whose Spotify service answers a cover
// with answer, and a session that plays a song with the cover.
func spotifyCoverServer(t *testing.T, logs *bytes.Buffer, answer http.HandlerFunc) (s *appServer, session, cover uuid.UUID) {
	t.Helper()
	// Not t.TempDir: its path is too long for a socket (TI-045).
	dir, err := os.MkdirTemp("", "sp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, spotify.SocketName)
	if answer != nil {
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: answer, ReadHeaderTimeout: time.Second}
		done := make(chan struct{})
		go func() { defer close(done); _ = srv.Serve(l) }()
		t.Cleanup(func() { _ = srv.Close(); <-done })
	}
	log := discard()
	if logs != nil {
		log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	s = &appServer{sessions: playback.NewRegistry(0), spotify: NewSpotifyService(socket, log), log: log,
		spotifyCovers: make(chan struct{}, maxSpotifyCoverReads)}
	session, cover = uuid.New(), uuid.New()
	s.sessions.SetSpotifyTrack(session, spotify.Track{Title: "Quiet", CoverID: cover})
	return s, session, cover
}

// Verifies: FR-AUDIO-004 (a cover is a JPEG or PNG of at most 512 KiB from a
// service that answers soon, and never one of a song that is over)
func TestSpotifyCoverRead(t *testing.T) {
	t.Parallel()
	sends := func(b []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(b) }
	}
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}
	full := append(bytes.Clone(jpeg), make([]byte, spotify.MaxCoverBytes-len(jpeg))...)
	for name, tc := range map[string]struct {
		answer    http.HandlerFunc
		meanwhile func(*playback.Registry, uuid.UUID) // while the service answers
		want      []byte
	}{
		"largest": {answer: sends(full), want: full},
		"larger":  {answer: sends(append(bytes.Clone(full), 0))},
		"a page":  {answer: sends([]byte("<html>"))},
		"unknown": {answer: http.NotFound},
		"away":    {},
		"silent":  {answer: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
		"stalls after the first bytes": {answer: func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(jpeg)
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		}},
		"the next song starts": {answer: sends(jpeg), meanwhile: func(r *playback.Registry, id uuid.UUID) {
			r.SetSpotifyTrack(id, spotify.Track{Title: "Next", CoverID: uuid.New()})
		}},
		"the session ends": {answer: sends(jpeg), meanwhile: func(r *playback.Registry, id uuid.UUID) { r.Forget(id) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var s *appServer
			var session uuid.UUID
			answer := tc.answer
			if tc.meanwhile != nil {
				answer = func(w http.ResponseWriter, r *http.Request) {
					tc.meanwhile(s.sessions, session)
					tc.answer(w, r)
				}
			}
			var logs bytes.Buffer
			s, session, cover := spotifyCoverServer(t, &logs, answer)
			began := time.Now()
			got, ok := s.spotifyCover(t.Context(), session, cover)
			if took := time.Since(began); took > spotifyCoverWait+3*time.Second {
				t.Errorf("held the request for %s", took)
			}
			if ok != (tc.want != nil) || (ok && (!bytes.Equal(got.Data, tc.want) || got.ID != cover || got.Media != library.MediaJPEG)) {
				t.Errorf("cover %v: %s, %d bytes", ok, got.Media, len(got.Data))
			}
			if strings.Contains(logs.String(), "Quiet") {
				t.Errorf("the log names the song: %s", logs.String())
			}
		})
	}
}

// Verifies: FR-AUDIO-004 (a rush of readers reaches the service a few at a
// time, and each still gets the picture)
func TestSpotifyCoverReadsAreBounded(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	running, most := 0, 0
	s, session, cover := spotifyCoverServer(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond) // lets the others arrive
		mu.Lock()
		running--
		mu.Unlock()
		_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0})
	})
	const readers = 3 * maxSpotifyCoverReads
	got := make(chan bool, readers)
	for range readers {
		go func() {
			_, ok := s.spotifyCover(t.Context(), session, cover)
			got <- ok
		}()
	}
	for range readers {
		if !<-got {
			t.Error("a reader got no cover")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if most > maxSpotifyCoverReads || len(s.spotifyCovers) != 0 {
		t.Errorf("%d reads at once, %d places still taken, want at most %d and 0", most, len(s.spotifyCovers), maxSpotifyCoverReads)
	}
}
