//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/spotify/spotifytest"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The song and cover of a Spotify session against real PostgreSQL and the fake
// Spotify service, through the real HTTP stack.

type spotifyTrackFixture struct {
	*spotifySessionFixture
	service *spotifytest.Service
	target  db.ListSpotifyTargetsRow // the room Patio
	deck    pgtype.UUID              // its speaker
	session string
	volume  int
}

func newSpotifyTrackFixture(t *testing.T) *spotifyTrackFixture {
	t.Helper()
	f := &spotifyTrackFixture{spotifySessionFixture: newSpotifySessionFixture(t), service: spotifytest.New(t)}
	svc := NewSpotifyService(f.service.SocketPath(), discard())
	f.app.spotify = svc
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); svc.Watcher.Run(ctx) }()
	t.Cleanup(func() { stop(); <-done })

	patio := f.rdb.room("Patio")
	f.deck = f.speaker("Deck", patio)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.target = f.visible("room", patio)
	f.service.Ready()
	f.session = f.play(f.target)
	if err := svc.Watcher.SetReceivers([]spotify.WantedReceiver{{ID: store.UUIDOf(f.target.ID), Name: "Patio"}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the receiver", func() bool { _, ok := f.reported(); return ok })
	return f
}

func (f *spotifyTrackFixture) reported() (spotify.Receiver, bool) {
	return f.app.spotify.Watcher.Latest().Snapshot.Receiver(store.UUIDOf(f.target.ID))
}

// sing makes the receiver play track and hands on what the server's side of
// the service then reports, as the reconcile job does.
func (f *spotifyTrackFixture) sing(track spotify.Track) {
	f.t.Helper()
	receiver := store.UUIDOf(f.target.ID)
	f.service.SetTrack(receiver, track)
	f.volume++ // marks the snapshot that has the track
	f.service.SetVolume(receiver, f.volume)
	var r spotify.Receiver
	waitFor(f.t, "the track", func() bool {
		r, _ = f.reported()
		return r.Volume != nil && *r.Volume == f.volume
	})
	f.tell(f.session, r.Track)
}

func (f *spotifyTrackFixture) tell(session string, track *spotify.Track) {
	f.t.Helper()
	if err := f.x.SetTrack(f.t.Context(), uuid.MustParse(session), track, spotify.Controls{}); err != nil {
		f.t.Fatal(err)
	}
}

// want checks spotifyTrack in both reads of the session; nil means absent.
func (f *spotifyTrackFixture) want(what string, want map[string]any) {
	f.t.Helper()
	views := []any{readJSON(f.t, f.sessionGet(f.session, f.bert))}
	views = append(views, f.sessionList(f.bert)...)
	if len(views) != 2 {
		f.t.Fatalf("%s: bert's list has %d sessions", what, len(views)-1)
	}
	for _, v := range views {
		view, _ := v.(map[string]any)
		got, there := view["spotifyTrack"].(map[string]any)
		if there != (want != nil) || !maps.EqualFunc(got, want, func(a, b any) bool { return reflect.DeepEqual(a, b) }) {
			f.t.Errorf("%s: spotifyTrack = %v, want %v", what, view["spotifyTrack"], want)
		}
		if view["bluetoothTrack"] != nil {
			f.t.Errorf("%s: a phone's song in a Spotify session", what)
		}
	}
}

func (f *spotifyTrackFixture) cover(session string, id uuid.UUID, d device) (status int, body []byte) {
	f.t.Helper()
	resp := f.get("/playback/sessions/"+session+"/covers/"+id.String(), d)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, body
}

// Verifies: FR-AUDIO-023, FR-AUDIO-004 (the session offers what Spotify takes, and each control goes to its
// receiver as Spotify's own command), NFR-PERM-001 (without Use 404, and nothing is sent), IR-AUDIO-003 (a
// control that is not offered, a stale one and one that the service refuses change nothing)
func TestSpotifyControlsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyTrackFixture(t)
	receiver, id := store.UUIDOf(f.target.ID), uuid.MustParse(f.session)
	offer := func(c spotify.Controls, want ...any) {
		t.Helper()
		if err := f.x.SetTrack(t.Context(), id, nil, c); err != nil {
			t.Fatal(err)
		}
		view := readJSON(t, f.sessionGet(f.session, f.bert))
		if got, _ := view["controls"].([]any); !slices.Equal(got, want) {
			t.Errorf("controls = %v, want %v", view["controls"], want)
		}
	}
	sent := func() (names []spotify.CommandName) {
		for _, c := range f.service.Calls() {
			if c.Request == "Command" && c.Receiver == receiver {
				names = append(names, c.Command.Name)
			}
		}
		return names
	}
	press := func(op string, d device) *http.Response {
		return f.transport(op, f.session, f.state(f.session).incarnation, d)
	}
	chosen := func(want bool) {
		t.Helper()
		waitFor(t, "the listener", func() bool { r, _ := f.reported(); return r.Active == want })
	}
	f.service.Play(receiver)
	chosen(true)
	received(f.bertSub)
	offer(spotify.Controls{Toggle: true, Next: true}, "pause", "resume", "next")
	expect(t, "new controls", f.bertSub, changed(events.ResourcePlaybackSession, pgID(f.session)))
	checkAnswer(t, press("previous", f.bert), 409, errcode.ControlUnavailable)
	checkAnswer(t, press("next", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.transport("next", f.session, f.state(f.session).incarnation+1, f.bert), 409, errcode.StaleIncarnation)
	if got := sent(); len(got) != 0 {
		t.Errorf("refused controls reached Spotify: %v", got)
	}

	offer(spotify.Controls{Toggle: true, Next: true, Previous: true}, "pause", "resume", "next", "previous")
	for _, op := range phoneOps {
		checkAnswer(t, press(op.op, f.bert), 200, "")
	}
	want := []spotify.CommandName{spotify.CommandPause, spotify.CommandPlay, spotify.CommandNext, spotify.CommandPrevious}
	if got := sent(); !slices.Equal(got, want) {
		t.Errorf("Spotify got %v, want %v", got, want)
	}

	// Without a listener nothing goes to the receiver.
	f.service.Crash(receiver)
	chosen(false)
	checkAnswer(t, press("next", f.bert), 409, errcode.ControlUnavailable)
	if got := sent(); !slices.Equal(got, want) {
		t.Errorf("Spotify got %v without a listener", got[len(want):])
	}
	f.service.Restart(receiver)
	f.service.Play(receiver)
	chosen(true)
	f.service.Stop()
	checkAnswer(t, press("pause", f.bert), 409, errcode.ControlUnavailable)
	if err := f.x.End(t.Context(), id, appapi.PlaybackSessionEndReasonStopped); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.transport("pause", f.session, 1, f.bert), 404, errcode.NotFound)
}

// Verifies: FR-AUDIO-004, FR-PLAY-007, FR-APP-016 (everyone who may read the
// session sees its song, which appears, changes and goes with one event each
// and no new incarnation), NFR-PERM-001 (a user without Use sees and hears
// nothing), CON-APP-002
func TestSpotifyTrackWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyTrackFixture(t)
	incarnation := f.state(f.session).incarnation
	event := changed(events.ResourcePlaybackSession, pgID(f.session))
	announced := func(what string, want ...change) {
		t.Helper()
		expect(t, what+": anna", f.adminSub, want...)
		expect(t, what+": bert", f.bertSub, want...)
		expect(t, what+": cara", f.caraSub)
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	f.want("at the start", nil)

	const page = "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC"
	song := spotify.Track{Title: "Quiet One", Artist: "Ann, Bob", Album: "Rooms", URL: page}
	f.sing(song)
	f.want("a song", map[string]any{"title": "Quiet One", "artist": "Ann, Bob", "album": "Rooms", "url": page})
	announced("a song", event)
	f.sing(song) // the volume changed
	announced("the same song")

	song.CoverID = f.service.AddCover(testJPEG)
	f.sing(song)
	f.want("its cover", map[string]any{"title": "Quiet One", "artist": "Ann, Bob", "album": "Rooms", "url": page, "coverId": song.CoverID.String()})
	announced("its cover", event)
	if got := f.state(f.session).incarnation; got != incarnation {
		t.Errorf("the song raised the incarnation from %d to %d", incarnation, got)
	}
	if err := f.x.SetPlaying(t.Context(), uuid.MustParse(f.session), false); err != nil {
		t.Fatal(err)
	}
	f.want("paused", map[string]any{"title": "Quiet One", "artist": "Ann, Bob", "album": "Rooms", "url": page, "coverId": song.CoverID.String()})
	announced("paused", event)
	paused := f.state(f.session).incarnation

	f.sing(spotify.Track{Title: "\u202e\x00 " + strings.Repeat("ä", 300), Artist: "\u200b\n", Album: "A\x1bB", URL: "https://open.spotify.com.evil.test/track/4uLU6hMCjMI75M1A2tKUQC"})
	f.want("hostile text", map[string]any{"title": strings.Repeat("ä", 200), "album": "AB"})
	announced("hostile text", event)
	f.sing(spotify.Track{Title: "\u200b \n", Artist: "Somebody"})
	f.want("no usable title", nil)
	announced("no usable title", event)
	f.sing(song)
	f.tell(f.session, nil)
	f.want("nothing plays", nil)
	announced("a song and nothing", event, event)
	f.tell(f.session, nil)
	announced("still nothing")
	if got := f.state(f.session).incarnation; got != paused {
		t.Errorf("songs raised the incarnation from %d to %d", paused, got)
	}
	if got := f.sessionGet(f.session, f.cara).StatusCode; got != 404 {
		t.Errorf("cara reads the session: %d", got)
	}

	// Another source and an unknown session take no Spotify track.
	other := decodeStarted(t, f.start("speaker", f.speaker("Den", pgtype.UUID{}), f.admin)).ID
	known := f.app.sessions.Len()
	for _, id := range []string{other, uuid.NewString()} {
		f.tell(id, &song)
		if got := f.app.sessions.SpotifyTrack(uuid.MustParse(id)); got != (spotify.Track{}) || f.app.sessions.Len() != known {
			t.Errorf("session %s keeps %+v", id, got)
		}
	}

	// A session that stays stopping has none and takes none.
	f.sing(song)
	f.nodes[f.deck].failStop(refuse(500, "cleanup_failed"))
	decodeStop(t, f.stop(f.session, "", f.admin))
	f.want("stopping", nil)
	received(f.bertSub)
	f.tell(f.session, &song)
	f.want("told while stopping", nil)
	if status, _ := f.cover(f.session, song.CoverID, f.admin); status != 404 {
		t.Errorf("the cover of a stopping session = %d", status)
	}
	decodeStop(t, f.stop(f.session, "", f.admin))
	decodeStop(t, f.stop(other, "", f.admin))
	received(f.bertSub)
	f.tell(f.session, &song)
	expect(t, "after the end: bert", f.bertSub)
	if n := f.app.sessions.Len(); n != 0 {
		t.Errorf("%d ended sessions are in memory", n)
	}
}

// Verifies: FR-AUDIO-004, FR-APP-016 (the cover of the current song is served
// to everyone with Use, an old, foreign or unknown one and one the service
// does not give is not found), NFR-PERM-001 (denial)
func TestSpotifyCoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyTrackFixture(t)
	png := pngBytes()
	first := spotify.Track{Title: "Quiet One", CoverID: f.service.AddCover(png)}
	second := spotify.Track{Title: "Quiet Two", CoverID: f.service.AddCover(testJPEG)}
	missing := func(what, session string, id uuid.UUID, d device) {
		t.Helper()
		if status, body := f.cover(session, id, d); status != 404 || !strings.Contains(string(body), string(errcode.NotFound)) {
			t.Errorf("%s: cover = %d %s, want 404", what, status, body)
		}
	}
	missing("before the song", f.session, first.CoverID, f.admin)

	f.sing(first)
	path := "/playback/sessions/" + f.session + "/covers/" + first.CoverID.String()
	resp := f.get(path, f.bert)
	checkAnswer(t, resp, 200, "")
	got, err := io.ReadAll(resp.Body)
	etag := resp.Header.Get("ETag")
	if err != nil || !bytes.Equal(got, png) || resp.Header.Get("Content-Type") != "image/png" || etag == "" ||
		resp.Header.Get("Cache-Control") != coverCacheControl || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("cover answer: %d bytes, %v, %v", len(got), resp.Header, err)
	}
	conditional := map[string]string{"Cookie": access(f.bert.access), "If-None-Match": etag}
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1"+path, "", conditional), 304, "")
	missing("without Use", f.session, first.CoverID, f.cara)
	missing("an unknown cover", f.session, uuid.New(), f.admin)
	missing("the zero ID", f.session, uuid.Nil, f.admin)

	// The service still has the first picture when the song changes.
	f.sing(second)
	missing("the old cover", f.session, first.CoverID, f.admin)
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1"+path, "", conditional), 404, errcode.NotFound)
	if status, body := f.cover(f.session, second.CoverID, f.admin); status != 200 || !bytes.Equal(body, testJPEG) {
		t.Errorf("the new cover = %d, %d bytes", status, len(body))
	}

	// A cover belongs to its session alone, and a song without one has none.
	other := f.play(f.visible("speaker", f.speaker("Den", pgtype.UUID{})))
	missing("no song yet", other, uuid.Nil, f.admin)
	f.tell(other, &first)
	missing("another session's cover", f.session, first.CoverID, f.admin)
	missing("the other way round", other, second.CoverID, f.admin)
	f.tell(other, &spotify.Track{Title: "Quiet Three"})
	missing("a song without a cover", other, uuid.Nil, f.admin)

	f.service.Stop()
	missing("the service is away", f.session, second.CoverID, f.admin)
	f.want("the service is away", map[string]any{"title": "Quiet Two", "coverId": second.CoverID.String()})
	f.service.Start()
	if status, _ := f.cover(f.session, second.CoverID, f.admin); status != 200 {
		t.Errorf("the service is back: cover = %d", status)
	}
}

// Verifies: FR-AUDIO-004, FR-PLAY-003 (songs that arrive while the session
// ends leave nothing in memory)
func TestSpotifyTrackAgainstTheEndWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyTrackFixture(t)
	id := uuid.MustParse(f.session)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := f.x.SetTrack(t.Context(), id, &spotify.Track{Title: strings.Repeat("x", 1+i%2)}, spotify.Controls{}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	waitFor(t, "a song", func() bool { return f.app.sessions.SpotifyTrack(id) != (spotify.Track{}) })
	if err := f.x.End(t.Context(), id, appapi.PlaybackSessionEndReasonStopped); err != nil {
		t.Error(err)
	}
	close(stop)
	<-done
	if n := f.app.sessions.Len(); n != 0 {
		t.Errorf("%d sessions are in memory after the end", n)
	}
}
