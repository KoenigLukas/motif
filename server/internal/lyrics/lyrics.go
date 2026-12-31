// Package lyrics asks LRCLIB (lrclib.net), a free service on the internet, for
// the words of songs (ADR 0188). It is asked only once an administrator
// switched it on; the callers see to that.
package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/music"
	"github.com/KoenigLukas/motif/server/internal/version"
)

// LRCLIB is the address of the service.
const LRCLIB = "https://lrclib.net"

// projectPage is what LRCLIB asks every client to name.
const projectPage = "https://github.com/KoenigLukas/motif"

const (
	requestTimeout = 10 * time.Second
	// between is the break LRCLIB asks for between two requests.
	between = 300 * time.Millisecond
	// afterFailure is how long nothing is asked after a failure that names
	// no time of its own, and longest the most a service can ask for.
	afterFailure = time.Minute
	longest      = 24 * time.Hour
	// keep is how long an answer counts, "none" included: LRCLIB gains words.
	keep     = 24 * time.Hour
	maxKept  = 500
	maxBytes = 2 << 20
	// The lengths of a song LRCLIB takes.
	minLength, maxLength = time.Second, time.Hour
)

// Song is what LRCLIB finds the words by, and all it is told.
type Song struct {
	Title, Artist string
	Length        time.Duration
}

type keptWords struct {
	words library.Lyrics
	until time.Time
}

// Finder asks for words, one request at a time, and keeps the answers in
// memory. It is safe for concurrent use.
type Finder struct {
	base string
	http *http.Client
	log  *slog.Logger
	now  func() time.Time
	turn chan struct{} // held by the one that asks

	mu    sync.Mutex
	kept  map[Song]keptWords
	next  time.Time // the next request goes out no sooner
	quiet time.Time // until then nothing is asked
}

// NewFinder returns a finder that asks the service at base (LRCLIB).
func NewFinder(base string, log *slog.Logger) *Finder {
	return &Finder{
		base: base, log: logging.OrDiscard(log), now: time.Now, turn: make(chan struct{}, 1), kept: map[Song]keptWords{},
		http: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Find returns the words of song; none when the service has none, does not
// answer or wants no requests now.
func (f *Finder) Find(ctx context.Context, song Song) library.Lyrics {
	song.Length = song.Length.Round(time.Second)
	if song.Title == "" || song.Artist == "" || song.Length < minLength || song.Length > maxLength {
		return library.Lyrics{}
	}
	if words, ok := f.known(song); ok {
		return words
	}
	select {
	case f.turn <- struct{}{}:
		defer func() { <-f.turn }()
	case <-ctx.Done():
		return library.Lyrics{}
	}
	// Another device may have asked for the same song meanwhile.
	if words, ok := f.known(song); ok {
		return words
	}
	artists := []string{song.Artist}
	if alone := music.MainArtist(song.Artist); alone != "" && alone != song.Artist {
		artists = append(artists, alone)
	}
	var words library.Lyrics
	for _, artist := range artists {
		if !f.wait(ctx) {
			return library.Lyrics{}
		}
		var err error
		words, err = f.ask(ctx, Song{Title: song.Title, Artist: artist, Length: song.Length})
		if err != nil {
			f.failed(ctx, err)
			return library.Lyrics{}
		}
		if len(words.Lines) > 0 {
			break
		}
	}
	f.keep(song, words)
	return words
}

// Forget drops all answers.
func (f *Finder) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.kept)
}

func (f *Finder) known(song Song) (library.Lyrics, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.kept[song]
	return a.words, ok && f.now().Before(a.until)
}

func (f *Finder) keep(song Song, words library.Lyrics) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.kept[song]; !ok && len(f.kept) >= maxKept {
		var oldest Song
		var until time.Time
		for s, a := range f.kept {
			if until.IsZero() || a.until.Before(until) {
				oldest, until = s, a.until
			}
		}
		delete(f.kept, oldest)
	}
	f.kept[song] = keptWords{words: words, until: f.now().Add(keep)}
}

// wait keeps the break between two requests; false: nothing may be asked now.
func (f *Finder) wait(ctx context.Context) bool {
	f.mu.Lock()
	now := f.now()
	quiet, pause := now.Before(f.quiet), f.next.Sub(now)
	f.mu.Unlock()
	if quiet {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(pause):
		return true
	}
}

// noWords is an answer that is neither words nor "not found".
type noWords struct {
	status int
	after  time.Duration // 0: the service named no time
}

func (r noWords) Error() string { return fmt.Sprintf("status %d", r.status) }

func (f *Finder) failed(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return // the caller has left; that says nothing about the service
	}
	pause := afterFailure
	var r noWords
	if errors.As(err, &r) && r.after > 0 {
		// Not all at the same moment again, as LRCLIB asks.
		pause = r.after + time.Duration(rand.Int64N(int64(r.after)*3/10+1)) //nolint:gosec // spreads requests, guards nothing
	}
	f.mu.Lock()
	f.quiet = f.now().Add(pause)
	f.mu.Unlock()
	// The address holds the title and the artist, so it stays out of the log.
	var at *url.Error
	if errors.As(err, &at) {
		err = at.Err
	}
	f.log.LogAttrs(ctx, slog.LevelInfo, "no answer about lyrics", slog.String("reason", err.Error()), slog.Duration("pause", pause))
}

// ask makes one request. No words are an answer, not an error.
func (f *Finder) ask(ctx context.Context, song Song) (library.Lyrics, error) {
	defer func() {
		f.mu.Lock()
		f.next = f.now().Add(between)
		f.mu.Unlock()
	}()
	query := url.Values{
		"track_name": {song.Title}, "artist_name": {song.Artist}, "duration": {strconv.Itoa(int(song.Length / time.Second))},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/api/get?"+query.Encode(), nil)
	if err != nil {
		return library.Lyrics{}, err //nolint:wrapcheck // logged by failed
	}
	req.Header.Set("User-Agent", "motif/"+strings.TrimPrefix(version.Version, "v")+" ("+projectPage+")")
	resp, err := f.http.Do(req)
	if err != nil {
		return library.Lyrics{}, err //nolint:wrapcheck // logged by failed
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest: // it has none, or cannot read the names
		return library.Lyrics{}, nil
	default:
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		seconds = min(max(seconds, 0), int(longest/time.Second))
		return library.Lyrics{}, noWords{status: resp.StatusCode, after: time.Duration(seconds) * time.Second}
	}
	var found struct {
		SyncedLyrics, PlainLyrics string
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBytes)).Decode(&found); err != nil {
		return library.Lyrics{}, fmt.Errorf("read the answer: %w", err)
	}
	if words := library.ParseLyrics(found.SyncedLyrics); words.Timed {
		return words, nil
	}
	return library.ParseLyrics(found.PlainLyrics), nil
}
