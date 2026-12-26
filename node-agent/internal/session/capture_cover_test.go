package session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// fakeCovers is the phone's cover connection: the picture of a handle is
// "picture " and the entry of pictures, else the handle itself.
type fakeCovers struct {
	mu       sync.Mutex
	pictures map[string]string
	hold     map[string]bool // Fetch of the handle waits for the end of ctx
	noCover  bool
	asked    []string
	ended    []string // fetches ended by ctx
}

func (c *fakeCovers) Fetch(ctx context.Context, handle string) ([]byte, error) {
	c.mu.Lock()
	c.asked = append(c.asked, handle)
	hold, noCover := c.hold[handle], c.noCover
	picture, ok := c.pictures[handle]
	c.mu.Unlock()
	if hold {
		<-ctx.Done()
		c.mu.Lock()
		c.ended = append(c.ended, handle)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
	if noCover {
		return nil, bluetooth.ErrNoCover
	}
	if !ok {
		picture = handle
	}
	return []byte("picture " + picture), nil
}

func (c *fakeCovers) calls() (asked, ended string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.asked, " "), strings.Join(c.ended, " ")
}

type upload struct {
	sessionID, runtimeID, track common.Id
	picture                     string
}

// coverAuth is a Client API side that also takes covers.
type coverAuth struct {
	*fakeAuth
	mu      sync.Mutex
	uploads []upload
	errs    []error // answers of the next uploads; nil afterwards
	hold    bool    // an upload waits for the end of ctx
	ended   int     // uploads ended by ctx
}

func (a *coverAuth) UploadBluetoothCover(ctx context.Context, _ string, sessionID, runtimeID, trackID common.Id, picture []byte) error {
	a.mu.Lock()
	a.uploads = append(a.uploads, upload{sessionID, runtimeID, trackID, string(picture)})
	var err error
	if len(a.errs) > 0 {
		err, a.errs = a.errs[0], a.errs[1:]
	}
	hold := a.hold
	a.mu.Unlock()
	if hold {
		<-ctx.Done()
		a.mu.Lock()
		a.ended++
		a.mu.Unlock()
		return ctx.Err()
	}
	return err
}

func (a *coverAuth) made() (uploads []upload, ended int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]upload(nil), a.uploads...), a.ended
}

type coverHarness struct {
	*capHarness
	covers *fakeCovers
	up     *coverAuth
	at     time.Duration // the fake clock
}

// newCoverHarness is a connected phone on a node that fetches covers.
func newCoverHarness(t *testing.T, mod ...func(*Config)) *coverHarness {
	t.Helper()
	h := &coverHarness{covers: &fakeCovers{pictures: map[string]string{}, hold: map[string]bool{}}}
	h.capHarness = newCapHarnessWith(t, func(c *Config) {
		h.up = &coverAuth{fakeAuth: c.Authority.(*fakeAuth)}
		c.Authority, c.Covers = h.up, h.covers
		for _, m := range mod {
			m(c)
		}
	})
	h.connect()
	return h
}

func (h *coverHarness) play(title, handle string) {
	h.bt.push(bluetooth.Event{Kind: bluetooth.TrackChanged, Track: bluetooth.Track{Title: title, ImgHandle: handle}})
}

func (h *coverHarness) advance(d time.Duration) {
	h.at += d
	h.clk.set(h.at)
}

// settling waits until the fetched picture of the handle waits its 500 ms.
func (h *coverHarness) settling() {
	h.t.Helper()
	at := h.clk.Now().Add(coverSettle)
	eventually(h.t, "the picture settling", func() bool {
		h.clk.mu.Lock()
		defer h.clk.mu.Unlock()
		for timer := range h.clk.timers {
			if timer.at.Equal(at) {
				return true
			}
		}
		return false
	})
}

// uploaded waits for n uploads and returns their pictures.
func (h *coverHarness) uploaded(n int) string {
	h.t.Helper()
	eventually(h.t, "the uploads", func() bool { u, _ := h.up.made(); return len(u) >= n })
	u, _ := h.up.made()
	var out []string
	for _, x := range u {
		out = append(out, strings.TrimPrefix(x.picture, "picture "))
	}
	return strings.Join(out, " ")
}

// songID is the trackId of the last song the server took with that title.
func (h *coverHarness) songID(title string) common.Id {
	h.t.Helper()
	var id common.Id
	for _, e := range h.auth.delivered() {
		if e.ev.Track != nil && e.ev.Track.Title == title {
			id = e.ev.Track.TrackID
		}
	}
	if id == (common.Id{}) {
		h.t.Fatalf("no trackId of %q", title)
	}
	return id
}

// Verifies: FR-AUDIO-023, FR-PLAY-007 (the cover follows the acknowledged
// song by 500 ms with its trackId; a handle later than the title fetches
// then; a new handle of the same song keeps the trackId, sends no song and
// uploads only a picture that differs).
func TestCoverFollowsSong(t *testing.T) {
	h := newCoverHarness(t)
	h.play("One", "")
	h.waitTold("source_connected [One/]")
	h.play("One", "1")
	h.settling()
	h.advance(499 * time.Millisecond)
	if u, _ := h.up.made(); len(u) != 0 {
		t.Fatal("uploaded before 500 ms")
	}
	h.advance(time.Millisecond)
	if got := h.uploaded(1); got != "1" {
		t.Fatalf("uploaded %q", got)
	}
	u, _ := h.up.made()
	if b := h.binding(sessA, rtA, 1); u[0].track != h.songID("One") || u[0].sessionID != b.SessionId || u[0].runtimeID != b.RuntimeId {
		t.Fatalf("upload for %+v", u[0])
	}

	h.covers.pictures["2"] = "1" // the same picture under a new handle
	h.play("One", "2")
	h.settling()
	h.advance(coverSettle)
	h.play("One", "3")
	h.settling()
	h.advance(coverSettle)
	if got := h.uploaded(2); got != "1 3" {
		t.Fatalf("uploaded %q, want the same picture once", got)
	}
	if u, _ := h.up.made(); u[1].track != u[0].track || told(h.auth.delivered()) != "source_connected [One/]" {
		t.Fatalf("a new handle changed the song: %s", told(h.auth.delivered()))
	}
}

// Verifies: FR-AUDIO-023 (a cover never reaches another song: a change of
// song or handle during the fetch, the 500 ms or the upload cancels it).
func TestCoverDroppedOnChange(t *testing.T) {
	for _, c := range []struct {
		name, title, handle string
		during              string // "fetch", "settle" or "upload"
		want                string
	}{
		{"song during the fetch", "Two", "2", "fetch", "2"},
		{"song during the settle time", "Two", "2", "settle", "2"},
		{"wrong picture, handle during the settle time", "One", "2", "settle", "2"},
		{"song during the upload", "Two", "2", "upload", "1 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newCoverHarness(t)
			h.covers.hold["1"] = c.during == "fetch"
			h.up.hold = c.during == "upload"
			// The next song may be sent a second after this one: that second
			// passes before the picture, whose settle time must not pass.
			h.play("One", "")
			h.waitTold("source_connected [One/]")
			h.advance(trackInterval)
			h.play("One", "1")
			switch c.during {
			case "fetch":
				eventually(t, "fetching", func() bool { a, _ := h.covers.calls(); return a == "1" })
			case "settle":
				h.settling()
			default:
				h.settling()
				h.advance(coverSettle)
				h.uploaded(1)
				h.up.mu.Lock()
				h.up.hold = false
				h.up.mu.Unlock()
			}
			h.play(c.title, c.handle)
			eventually(t, "the second fetch", func() bool { a, _ := h.covers.calls(); return a == "1 2" })
			h.settling()
			h.advance(coverSettle)
			if got := h.uploaded(len(strings.Fields(c.want))); got != c.want {
				t.Fatalf("uploaded %q, want %q", got, c.want)
			}
			u, ended := h.up.made()
			if last := u[len(u)-1]; last.track != h.songID(c.title) {
				t.Fatal("the last cover has another song's trackId")
			}
			if _, fetchEnded := h.covers.calls(); (c.during == "fetch") != (fetchEnded == "1") || (c.during == "upload") != (ended == 1) {
				t.Fatalf("fetch ended %q, uploads ended %d", fetchEnded, ended)
			}
		})
	}
}

// Verifies: FR-AUDIO-023, IR-PLAY-003 (of five quick songs only the one the
// server acknowledged gets a cover: the last).
func TestCoverAfterQuickSkips(t *testing.T) {
	h := newCoverHarness(t)
	h.play("One", "1")
	h.settling()
	for i, title := range []string{"Two", "Three", "Four", "Five"} {
		h.play(title, string(rune('2'+i)))
	}
	h.waitQueued("Five")
	h.advance(time.Second)
	eventually(t, "the last fetched", func() bool { a, _ := h.covers.calls(); return a == "1 5" })
	h.settling()
	h.advance(coverSettle)
	if got := h.uploaded(1); got != "5" {
		t.Fatalf("uploaded %q", got)
	}
}

// Verifies: FR-AUDIO-023, FR-AUDIO-016 (after a reconnect song, state and
// cover are sent again, the song with a new trackId; a song without a cover
// uploads nothing).
func TestCoverAfterReconnect(t *testing.T) {
	h := newCoverHarness(t)
	state := bluetooth.Event{Kind: bluetooth.PlaybackChanged, Playback: bluetooth.Playback{State: bluetooth.Paused, HasPlayer: true}}
	h.bt.push(state)
	h.waitTold("source_connected bluetooth_playback_changed")
	h.play("One", "1")
	h.settling()
	h.advance(coverSettle)
	h.uploaded(1)
	first := h.songID("One")

	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.bt.push(state)
	h.advance(time.Second)
	h.play("One", "9")
	h.waitTold("source_connected bluetooth_playback_changed [One/] source_disconnected source_connected bluetooth_playback_changed [One/]")
	h.settling()
	h.advance(coverSettle)
	if got := h.uploaded(2); got != "1 9" {
		t.Fatalf("uploaded %q", got)
	}
	if h.songID("One") == first {
		t.Fatal("the trackId survived the reconnect")
	}

	h.covers.mu.Lock()
	h.covers.noCover = true
	h.covers.mu.Unlock()
	h.advance(time.Second)
	h.play("Two", "2")
	eventually(t, "asked", func() bool { a, _ := h.covers.calls(); return a == "1 9 2" })
	h.advance(time.Second)
	if u, _ := h.up.made(); len(u) != 2 {
		t.Fatalf("%d uploads", len(u))
	}
}

// Verifies: FR-AUDIO-023 (the upload is tried once more after a network
// failure or a 5xx only; a refusal, as of an old server's 404, is dropped;
// no log line names the song, the handle or the picture, and the capture
// goes on).
func TestCoverUploadAnswers(t *testing.T) {
	down := errors.New("connection reset")
	for _, c := range []struct {
		name  string
		errs  []error
		tries int
	}{
		{"network failure", []error{down}, 2},
		{"5xx twice", []error{&controlclient.APIError{Status: 503}, &controlclient.APIError{Status: 500}}, 2},
		{"400", []error{&controlclient.APIError{Status: 400, Code: "validation_failed"}}, 1},
		{"409", []error{&controlclient.APIError{Status: 409, Code: "stale_track"}}, 1},
		{"413", []error{&controlclient.APIError{Status: 413}}, 1},
		{"an old server", []error{&controlclient.APIError{Status: 404}}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var buf bytes.Buffer
			h := newCoverHarness(t, func(cfg *Config) {
				cfg.Log = slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
					mu.Lock()
					defer mu.Unlock()
					return buf.Write(p)
				}), &slog.HandlerOptions{Level: slog.LevelDebug}))
			})
			h.up.errs = c.errs
			h.play("SecretTitle", "7777777")
			h.settling()
			h.advance(coverSettle)
			h.uploaded(c.tries)
			// The next song's cover goes out after the dropped one.
			h.advance(time.Second)
			h.play("Next", "8888888")
			eventually(t, "asked", func() bool { a, _ := h.covers.calls(); return a == "7777777 8888888" })
			h.settling()
			h.advance(coverSettle)
			h.uploaded(c.tries + 1)
			if u, _ := h.up.made(); len(u) != c.tries+1 {
				t.Fatalf("%d uploads", len(u))
			}
			mu.Lock()
			defer mu.Unlock()
			if s := buf.String(); strings.Contains(s, "Secret") || strings.Contains(s, "7777777") || strings.Contains(s, "picture 7") {
				t.Errorf("the log holds the song or cover:\n%s", s)
			}
		})
	}
}

// finishedJob is a run of its own on the harness's node, not looping, whose
// song "One" with handle "1" is acknowledged: what the loop holds when a
// transfer ends.
func (h *coverHarness) finishedJob() *captureRun {
	ctx, cancel := context.WithCancel(context.Background())
	wg := &sync.WaitGroup{}
	h.t.Cleanup(func() { cancel(); wg.Wait() })
	id := newEventID()
	return &captureRun{
		m: h.m, s: &local{}, c: &capRun{ackedTrack: id}, ctx: ctx, wg: wg, connected: true,
		track: controlclient.Track{Title: "One"}, trackID: id, handle: "1",
	}
}

// Verifies: FR-AUDIO-023 (a change of song or handle that waits beside a
// fetched picture is taken first: that picture is not uploaded).
func TestCoverChangeBesideFetchedPicture(t *testing.T) {
	for _, c := range []struct {
		name, title, handle string
		uploads             bool
	}{
		{"nothing changed", "One", "1", true},
		{"another song", "Two", "2", false},
		{"another handle of the song", "One", "2", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newCoverHarness(t)
			r := h.finishedJob()
			events := make(chan bluetooth.Event, 1)
			events <- bluetooth.Event{Kind: bluetooth.TrackChanged, Track: bluetooth.Track{Title: c.title, ImgHandle: c.handle}}
			r.events = events
			r.job = &coverJob{key: r.wantedCover(), cancel: func() {}}
			r.onCover([]byte("picture 1"))
			if (r.job != nil) != c.uploads {
				t.Fatalf("an upload started: %v", r.job != nil)
			}
			if c.uploads {
				<-r.job.done
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a picture the server did not take is uploaded under
// the next handle of the song, and its own handle is not tried again).
func TestCoverFailedUploadIsNotSent(t *testing.T) {
	h := newCoverHarness(t)
	r := h.finishedJob()
	down := errors.New("connection reset")
	h.up.errs = []error{down, down}
	end := func() {
		r.onCover([]byte("picture 1")) // the fetch
		if r.job == nil {
			t.Fatal("no upload started for the handle")
		}
		r.onCover(<-r.job.done) // the upload
	}
	r.job = &coverJob{key: r.wantedCover(), cancel: func() {}}
	end()
	if r.coverDone != r.wantedCover() {
		t.Fatal("the failed handle would be tried again")
	}
	r.handle = "2"
	r.job = &coverJob{key: r.wantedCover(), cancel: func() {}}
	end()
	if u, _ := h.up.made(); len(u) != 3 || r.sent.track != r.trackID {
		t.Fatalf("%d uploads", len(u))
	}
}

// Verifies: FR-AUDIO-023, FR-PLAY-007 (the phone's state goes out after
// source_connected, each change once and the latest; a pause on the phone is
// reported and no player means no controls; a failure is retried without
// holding up a song, and an old server's 400 drops it).
func TestPlaybackReported(t *testing.T) {
	h := newCapHarness(t)
	var fail error
	var mu sync.Mutex
	h.auth.setEventErr(func(_ int, ev controlclient.SessionEvent) error {
		mu.Lock()
		defer mu.Unlock()
		if ev.Playback != nil {
			return fail
		}
		return nil
	})
	setFail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		fail = err
	}
	push := func(state bluetooth.PlaybackState, player bool) {
		h.bt.push(bluetooth.Event{Kind: bluetooth.PlaybackChanged, Playback: bluetooth.Playback{State: state, HasPlayer: player}})
	}
	states := func() string {
		var out []string
		for _, e := range h.auth.delivered() {
			if p := e.ev.Playback; p != nil {
				out = append(out, p.State+":"+strings.Join(p.Controls, ","))
			}
		}
		return strings.Join(out, " ")
	}
	h.prepareCapture()
	push(bluetooth.Playing, true) // before the source connected: nothing
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.waitTypes(EventSourceConnected)
	push(bluetooth.Playing, true)
	push(bluetooth.Playing, true)
	want := "playing:pause,resume,next,previous"
	eventually(t, "playing", func() bool { return states() == want })
	push(bluetooth.Paused, false)
	h.clk.set(playbackInterval)
	want += " paused:"
	eventually(t, "paused", func() bool { return states() == want })

	setFail(errors.New("down"))
	push(bluetooth.Playing, false)
	h.clk.set(2 * playbackInterval)
	eventually(t, "tried", func() bool { return len(h.auth.attempts()) == 4 })
	h.song("One", "") // not held up by the state that waits for its retry
	eventually(t, "the song", func() bool { return strings.Contains(told(h.auth.delivered()), "[One/]") })
	setFail(nil)
	h.clk.set(2 * time.Second)
	want += " playing:"
	eventually(t, "retried", func() bool { return states() == want })

	setFail(&controlclient.APIError{Status: 400, Code: "validation_failed"})
	push(bluetooth.Paused, true)
	h.clk.set(3 * time.Second)
	eventually(t, "refused and dropped", func() bool { return len(h.auth.attempts()) == 7 && h.m.events.pending() == 0 })
}

// Verifies: FR-AUDIO-023, IR-PLAY-003 (a phone that flips its state sends at
// most one per 250 ms: the first change at once, then the latest, and the
// final one always).
func TestPlaybackPaced(t *testing.T) {
	h := newCapHarness(t)
	h.connect()
	var at time.Duration
	// The last of a burst has a player, so controls: that tells it from an
	// earlier one of the same state.
	push := func(state bluetooth.PlaybackState, last bool) {
		h.bt.push(bluetooth.Event{Kind: bluetooth.PlaybackChanged, Playback: bluetooth.Playback{State: state, HasPlayer: last}})
	}
	sent := func() (out []string) {
		for _, e := range h.auth.delivered() {
			if p := e.ev.Playback; p != nil {
				out = append(out, p.State)
			}
		}
		return out
	}
	lastWaiting := func() {
		t.Helper()
		eventually(t, "the last state queued", func() bool {
			q := h.m.events
			q.mu.Lock()
			defer q.mu.Unlock()
			return len(q.queue) == 1 && q.queue[0].ev.Playback != nil && len(q.queue[0].ev.Playback.Controls) > 0
		})
	}
	push(bluetooth.Playing, false)
	eventually(t, "the first at once", func() bool { return len(sent()) == 1 })
	for _, c := range []struct {
		flips []bluetooth.PlaybackState
		want  string
	}{
		{[]bluetooth.PlaybackState{bluetooth.Paused, bluetooth.Playing, bluetooth.Paused}, "playing paused"},
		{[]bluetooth.PlaybackState{bluetooth.Playing, bluetooth.Paused, bluetooth.Playing}, "playing paused playing"},
	} {
		for i, s := range c.flips {
			push(s, i == len(c.flips)-1)
		}
		lastWaiting()
		at += playbackInterval - time.Millisecond
		h.clk.set(at)
		if n := len(sent()); n != len(strings.Fields(c.want))-1 {
			t.Fatalf("%d states sent before 250 ms", n)
		}
		at += time.Millisecond
		h.clk.set(at)
		eventually(t, c.want, func() bool { return strings.Join(sent(), " ") == c.want })
	}
}

// Verifies: IR-PLAY-003 (song and state never overtake source_connected,
// even while that one waits for its retry).
func TestSongAndStateFollowSourceConnected(t *testing.T) {
	h := newCapHarness(t)
	h.auth.setEventErr(func(n int, _ controlclient.SessionEvent) error {
		if n == 0 {
			return errors.New("down")
		}
		return nil
	})
	h.prepareCapture()
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	eventually(t, "the first try", func() bool { return len(h.auth.attempts()) == 1 })
	h.bt.push(bluetooth.Event{Kind: bluetooth.PlaybackChanged, Playback: bluetooth.Playback{State: bluetooth.Paused}})
	h.song("One", "")
	eventually(t, "all queued", func() bool { return h.m.events.pending() == 3 })
	h.clk.set(time.Second)
	eventually(t, "all sent", func() bool { return len(h.auth.delivered()) == 3 })
	if first := h.auth.delivered()[0].ev.Type; first != EventSourceConnected || len(h.auth.attempts()) != 4 {
		t.Fatalf("first delivered %s after %d tries", first, len(h.auth.attempts()))
	}
}
