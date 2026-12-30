//go:build integration

package httpapi

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The Spotify sessions against real PostgreSQL, with the real engine on real
// FIFOs: the test writes a receiver's pipe as the Spotify service does and
// reads the session's as snapserver does.

type spotifySessionFixture struct {
	*captureFixture
	x      *SpotifySessions
	folder string
	ends   chan SpotifySessionEnd
}

func newSpotifySessionFixture(t *testing.T) *spotifySessionFixture {
	t.Helper()
	f := &spotifySessionFixture{captureFixture: newCaptureFixture(t), folder: t.TempDir(), ends: make(chan SpotifySessionEnd, 16)}
	f.x = NewSpotifySessions(SpotifySessionsOptions{Folder: f.folder, Media: f.cm, OnEnd: func(e SpotifySessionEnd) { f.ends <- e }, Logger: discard()})
	f.x.app, f.app.spotifySessions = f.app, f.x
	t.Cleanup(f.x.Close)
	return f
}

// visible makes a speaker or room visible to Spotify and returns its row.
func (f *spotifySessionFixture) visible(kind string, id pgtype.UUID) db.ListSpotifyTargetsRow {
	f.t.Helper()
	p := db.ShowSpotifyTargetParams{ID: newID(), SpeakerID: id}
	if kind == "room" {
		p = db.ShowSpotifyTargetParams{ID: p.ID, RoomID: id}
	}
	if err := f.app.queries.ShowSpotifyTarget(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
	rows, err := f.app.queries.ListSpotifyTargets(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, r := range rows {
		if r.TargetID == id {
			return r
		}
	}
	f.t.Fatalf("%s %s is not listed", kind, id)
	return db.ListSpotifyTargetsRow{}
}

// receiver makes the receiver's pipe and returns the service's end of it.
func (f *spotifySessionFixture) receiver(target db.ListSpotifyTargetsRow) *os.File {
	f.t.Helper()
	path := filepath.Join(f.folder, spotify.PCMName(store.UUIDOf(target.ID)))
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		f.t.Fatal(err)
	}
	var w *os.File
	waitFor(f.t, "a reader of the receiver's pipe", func() bool {
		var err error
		w, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		return err == nil
	})
	f.t.Cleanup(func() { _ = w.Close() })
	return w
}

func (f *spotifySessionFixture) play(target db.ListSpotifyTargetsRow) string {
	f.t.Helper()
	id, err := f.x.Start(f.t.Context(), target)
	if err != nil {
		f.t.Fatal(err)
	}
	return id.String()
}

// wantRefused checks that target cannot start now, and why.
func (f *spotifySessionFixture) wantRefused(what string, target db.ListSpotifyTargetsRow, code errcode.Code) {
	f.t.Helper()
	id, err := f.x.Start(f.t.Context(), target)
	var refused *SpotifySessionError
	if !errors.As(err, &refused) || refused.Code != code || id != uuid.Nil {
		f.t.Errorf("%s: start = %s, %v, want %s", what, id, err, code)
	}
}

// ended waits for the end of the session, which is told once.
func (f *spotifySessionFixture) ended(what, session string, target db.ListSpotifyTargetsRow) {
	f.t.Helper()
	want := SpotifySessionEnd{Session: uuid.MustParse(session), Receiver: store.UUIDOf(target.ID)}
	select {
	case got := <-f.ends:
		if got != want {
			f.t.Errorf("%s: told the end of %+v, want %+v", what, got, want)
		}
	case <-time.After(10 * time.Second):
		f.t.Fatalf("%s: the end was not told", what)
	}
}

func (f *spotifySessionFixture) read(session string, d device) sessionJSON {
	f.t.Helper()
	resp := f.sessionGet(session, d)
	checkAnswer(f.t, resp, 200, "")
	var s sessionJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// Verifies: FR-AUDIO-004 (a room plays from Spotify as one session of nobody,
// connected at once, and everyone with Use on it stops it), FR-PLAY-001,
// NFR-PERM-001 (hidden from and refused to a user without Use), FR-PLAY-006
// (an offline speaker is skipped), FR-PLAY-009 (no request starts one),
// IR-PLAY-003 (pause, with its deadline, and play), D-286 (no control while Spotify names none), NFR-AUDIO-004 (the sound
// arrives bit for bit and nothing old does)
func TestSpotifySessionOfARoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifySessionFixture(t)
	patio := f.rdb.room("Patio")
	deck, lamp := f.speaker("Deck", patio), f.speaker("Lamp", patio)
	grill := f.startFixture.speaker("Grill", patio, false)
	den := f.speaker("Den", pgtype.UUID{})
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.bertID, den, false)
	f.rdb.exec(`UPDATE speakers SET saved_volume = 25 WHERE id = $1`, lamp)
	target := f.visible("room", patio)
	f.x.Listen([]uuid.UUID{store.UUIDOf(target.ID)})
	w := f.receiver(target)
	if _, err := w.Write(pcmBytes(7, 256<<10)); err != nil { // more than a pipe holds
		t.Fatal(err)
	}
	checkAnswer(t, f.post(`{"target":{"kind":"room","id":"`+patio.String()+`"},"source":{"kind":"spotify"}}`, f.admin), 400, errcode.SourceUnsupported)

	id := f.play(target)
	tap := tapFIFO(t, filepath.Join(f.fifo, id))
	s := f.read(id, f.bert)
	if s.StartedBy != nil || s.Source.Kind != "spotify" || s.Source.DisplayName != "Patio" || s.Origin.ID != patio.String() ||
		s.Lifecycle != "active" || s.SourceStatus != "connected" || s.SourceDeadlineAt != nil || s.MasterVolume == nil || *s.MasterVolume != 100 ||
		s.CanControl == nil || !*s.CanControl || !slices.Equal(s.SkippedSpeakerIDs, []string{grill.String()}) {
		t.Errorf("session = %+v", s)
	}
	for sp, volume := range map[pgtype.UUID]int{deck: 40, lamp: 25} {
		if _, out := memberIn(s, sp); out != volume {
			t.Errorf("%s plays at %d, want its saved %d", sp, out, volume)
		}
		if p := f.nodes[sp].lastPrepare(); p["role"] != "output" || p["sourceKind"] != "spotify" || p["volume"] != float64(volume) {
			t.Errorf("prepare of %s = %v", sp, p)
		}
	}
	if c, _ := readJSON(t, f.sessionGet(id, f.bert))["controls"].([]any); c == nil || len(c) != 0 {
		t.Errorf("controls = %v, want an empty list", c)
	}
	var coordinator string
	var nobody bool
	if err := f.pool.QueryRow(t.Context(), `SELECT coordinator, started_by IS NULL AND capture_speaker_id IS NULL FROM playback_sessions WHERE id = $1`, id).Scan(&coordinator, &nobody); err != nil {
		t.Fatal(err)
	}
	if coordinator != "server" || !nobody {
		t.Errorf("coordinator %s, without starter and capture node %t", coordinator, nobody)
	}

	// The sound, across a pause.
	first, second := pcmBytes(20, 32<<10), pcmBytes(90, 32<<10)
	if _, err := w.Write(first); err != nil {
		t.Fatal(err)
	}
	tap.waitBytes(t, first)
	received(f.adminSub)
	paused := f.clock.Now()
	setPlaying := func(playing bool, want string, raised int) {
		t.Helper()
		before := f.state(id).incarnation
		if err := f.x.SetPlaying(t.Context(), uuid.MustParse(id), playing); err != nil {
			t.Fatal(err)
		}
		st := f.state(id)
		if st.source != want || st.incarnation != before+raised || (st.deadline == nil) != playing || !playing && !st.deadline.Equal(paused.Add(config.DefaultSpotifyPauseLimit)) {
			t.Errorf("playing %t: %+v, want %s and the incarnation raised by %d", playing, st, want, raised)
		}
		if got := received(f.adminSub); len(got) != raised {
			t.Errorf("playing %t: events %v, want %d", playing, got, raised)
		}
	}
	setPlaying(true, "connected", 0)
	setPlaying(false, "paused", 1)
	f.clock.Advance(time.Minute)
	setPlaying(false, "paused", 0) // the deadline stays
	setPlaying(true, "connected", 1)
	if _, err := w.Write(second); err != nil {
		t.Fatal(err)
	}
	tap.waitBytes(t, slices.Concat(first, second))

	// Spotify takes no control as long as it names none; nothing else but Stop and the volumes applies.
	inc := `{"incarnation":` + strconv.Itoa(f.state(id).incarnation)
	base := f.srv.URL + "/api/v1/playback/sessions/" + id
	for _, op := range phoneOps {
		checkAnswer(t, f.transport(op.op, id, f.state(id).incarnation, f.bert), 409, errcode.ControlUnavailable)
	}
	for _, op := range []struct{ method, path, body string }{
		{"POST", "/seek", inc + `,"positionMs":1}`}, {"POST", "/play-item", inc + `,"queueRevision":0,"position":0}`}, {"PUT", "/repeat", inc + `,"mode":"all"}`},
	} {
		if resp := do(t, f.startFixture.loose, op.method, base+op.path, op.body, stateChanging(access(f.bert.access))); resp.StatusCode != 409 {
			t.Errorf("%s = %d, want 409", op.path, resp.StatusCode)
		} else {
			wantError(t, resp, 409, errcode.WrongSource)
		}
	}
	checkAnswer(t, f.getQueue(id, f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.addTarget(id, "speaker", den, false, f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.removeTarget(id, "speaker", lamp, f.bert), 409, errcode.WrongSource)

	// Without Use on the room.
	checkAnswer(t, f.sessionGet(id, f.erin), 404, errcode.NotFound)
	if l := f.sessionList(f.erin); len(l) != 0 {
		t.Errorf("erin's sessions = %v", l)
	}
	checkAnswer(t, f.stop(id, "", f.erin), 404, errcode.NotFound)
	if l := f.sessionList(f.bert); len(l) != 1 {
		t.Errorf("bert's sessions = %v", l)
	}

	wantResults(t, decodeStop(t, f.stop(id, "", f.bert)), map[pgtype.UUID]string{deck: "confirmed", lamp: "confirmed"})
	f.ended("a stop", id, target)
	f.waitGone(id)
	if err := f.x.End(t.Context(), uuid.MustParse(id), appapi.PlaybackSessionEndReasonStopped); err != nil {
		t.Errorf("ending an ended session = %v", err)
	}
	if err := f.x.SetPlaying(t.Context(), uuid.MustParse(id), false); err != nil {
		t.Errorf("pausing an ended session = %v", err)
	}
	if _, err := w.Write(pcmBytes(3, 256<<10)); err != nil { // thrown away again
		t.Fatal(err)
	}
}

// Verifies: FR-PLAY-005 (a target that plays or overlaps is refused, and of
// starts at once exactly one wins and the others leave nothing behind),
// FR-PLAY-006 (offline), CON-AUDIO-001 (engine not ready), FR-AUDIO-004
func TestSpotifySessionRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifySessionFixture(t)
	patio, dark := f.rdb.room("Patio"), f.rdb.room("Dark")
	deck := f.speaker("Deck", patio)
	f.speaker("Lamp", patio)
	attic := f.startFixture.speaker("Attic", dark, false)
	room, speaker := f.visible("room", patio), f.visible("speaker", deck)

	f.wantRefused("an offline speaker", f.visible("speaker", attic), errcode.SpeakerOffline)
	f.wantRefused("a room without an online speaker", f.visible("room", dark), errcode.NoOnlineMember)
	f.wantRefused("a target that is gone", db.ListSpotifyTargetsRow{ID: newID(), Kind: "room", TargetID: newID()}, errcode.NotFound)
	f.media.set(func(m *fakeMedia) { m.readyErr = errors.New("snapserver is away") })
	f.wantRefused("no engine", speaker, errcode.AudioEngineUnavailable)
	f.media.set(func(m *fakeMedia) { m.readyErr = nil })
	f.nodes[deck].failPrepare(refuse(409, "output_unknown"))
	f.wantRefused("a node that refuses", speaker, errcode.NodeRefused)
	if n := f.sessionCount(); n != 0 || f.app.sessions.Len() != 0 {
		t.Fatalf("after the refusals: %d sessions, %d in memory", n, f.app.sessions.Len())
	}

	bound := NewSpotifySessions(SpotifySessionsOptions{})
	NewBrowser(BrowserOptions{Pool: f.pool, SpotifySessions: bound})
	if bound.app == nil {
		t.Error("NewBrowser did not bind the Spotify sessions")
	}
	bound.Close()

	busy := decodeStarted(t, f.start("speaker", deck, f.admin))
	f.wantRefused("a busy speaker", speaker, errcode.SpeakerBusy)
	f.wantRefused("a room with a busy speaker", room, errcode.SpeakerBusy)
	decodeStop(t, f.stop(busy.ID, "", f.admin))

	var mu sync.Mutex
	var won []uuid.UUID
	var wg sync.WaitGroup
	for i := range 6 {
		target := room
		if i%2 == 0 {
			target = speaker
		}
		wg.Go(func() {
			id, err := f.x.Start(t.Context(), target)
			var refused *SpotifySessionError
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won = append(won, id)
			} else if !errors.As(err, &refused) || refused.Code != errcode.SpeakerBusy {
				t.Errorf("a losing start = %v, want speaker_busy", err)
			}
		})
	}
	wg.Wait()
	if len(won) != 1 || f.sessionCount() != 1 || f.app.sessions.Len() != 1 {
		t.Fatalf("%d starts won, %d sessions, %d in memory, want 1 each", len(won), f.sessionCount(), f.app.sessions.Len())
	}
	if len(f.ends) != 0 {
		t.Error("a refused start told an end")
	}
	// A speaker starts at its saved volume and without a master.
	if err := f.x.End(t.Context(), won[0], appapi.PlaybackSessionEndReasonStopped); err != nil {
		t.Fatal(err)
	}
	s := f.read(f.play(speaker), f.admin)
	if _, out := memberIn(s, deck); s.MasterVolume != nil || out != 40 {
		t.Errorf("a speaker's session: master %v, output %d, want none and 40", s.MasterVolume, out)
	}
}

// Verifies: FR-PLAY-002, FR-PLAY-011 (every way a Spotify session ends tells
// the receiver's side once, and a restart leaves none), FR-PLAY-003 (a removed
// speaker), FR-PLAY-013 (a takeover), FR-AUDIO-004, D-207
func TestSpotifySessionEndIsToldOnceWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifySessionFixture(t)
	deck, den := f.speaker("Deck", pgtype.UUID{}), f.speaker("Den", pgtype.UUID{})
	target, other := f.visible("speaker", deck), f.visible("speaker", den)

	for _, end := range []struct {
		what string
		do   func(session string)
	}{
		{"the caller's end", func(session string) {
			f.nodes[deck].failStop(refuse(500, "cleanup_failed")) // stays, so its reason can be read
			if err := f.x.End(t.Context(), uuid.MustParse(session), appapi.PlaybackSessionEndReasonWaitExpired); err != nil {
				t.Fatal(err)
			}
			if got := readJSON(t, f.sessionGet(session, f.admin)); got["lifecycle"] != "stopping" || got["endReason"] != "wait_expired" {
				t.Errorf("after End: %v %v", got["lifecycle"], got["endReason"])
			}
			decodeStop(t, f.stop(session, "", f.admin))
		}},
		{"every speaker offline", func(string) {
			f.app.liveness.Forget(store.UUIDOf(deck))
			f.presence.Changed(store.UUIDOf(deck), false)
			f.deadlines.Pass(t.Context(), f.clock.Now, discard())
			f.online(deck)
		}},
		{"a takeover", func(string) {
			file := decodeStarted(t, f.start("speaker", den, f.admin))
			checkAnswer(t, f.addTarget(file.ID, "speaker", deck, true, f.admin), 200, "")
			decodeStop(t, f.stop(file.ID, "", f.admin))
		}},
	} {
		session := f.play(target)
		end.do(session)
		f.ended(end.what, session, target)
		f.waitGone(session)
	}

	session := f.play(target)
	checkAnswer(t, f.plain("DELETE", "/speakers/"+deck.String(), "", f.admin), 200, "")
	f.ended("a removed speaker", session, target)

	// The server stops: the row stays, and the next runtime ends it.
	session = f.play(other)
	f.x.Close()
	f.ended("a server that stops", session, other)
	if len(f.ends) != 0 {
		t.Error("an end was told twice")
	}
	next, err := playback.NewRuntimeID()
	if err != nil {
		t.Fatal(err)
	}
	if res, err := playback.EndOldRuntimeSessions(t.Context(), playback.CleanupOptions{Pool: f.pool, Nodes: f.app.nodeCaller, RuntimeID: next}); err != nil || res.Deleted != 1 {
		t.Errorf("cleanup = %+v, %v, want one deleted", res, err)
	}
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after a restart = %d", n)
	}
}

// Verifies: FR-PLAY-012, NFR-AUDIO-006 (a member of a Spotify session that
// lost its authority or went offline comes back as in a file session, with its
// media volume; the others play on), FR-AUDIO-004
func TestSpotifySessionMemberComesBackWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifySessionFixture(t)
	patio := f.rdb.room("Patio")
	deck, lamp := f.speaker("Deck", patio), f.speaker("Lamp", patio)
	id := f.play(f.visible("room", patio))
	for _, sp := range []pgtype.UUID{deck, lamp} {
		f.granted(f.renew(sp, id, f.runtime()))
	}
	lapses := f.lapses(nil)
	node := &fakeRejoinCaller{status: map[uuid.UUID]nodeapi.NodeStatus{}}
	rejoiner := f.rejoiner(node)

	for i, lose := range []func(){
		func() { // Lamp stops renewing
			f.clock.Advance(testValidity + 2*testLapseTick)
			f.granted(f.renew(deck, id, f.runtime()))
			if err := lapses.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.online(lamp)
		},
		func() { // Lamp goes offline and returns
			f.app.liveness.Forget(store.UUIDOf(lamp))
			f.presence.Changed(store.UUIDOf(lamp), false)
			f.online(lamp)
		},
	} {
		lose()
		if st := f.state(id); st.members[lamp] != "recovering" || st.members[deck] != "playing" || st.lifecycle != "active" || st.source != "connected" {
			t.Fatalf("loss %d: %+v", i, st)
		}
		f.media.takeCalls()
		rejoiner.AttemptNow(t.Context(), store.UUIDOf(lamp))
		if _, prepares, _, _ := node.calls(); len(prepares) != i+1 || prepares[i].SourceKind != nodeapi.Spotify || prepares[i].Role != nodeapi.Output {
			t.Fatalf("loss %d: prepares %+v", i, prepares)
		}
		f.granted(f.renew(lamp, id, f.runtime()))
		if st := f.state(id); st.members[lamp] != "playing" {
			t.Errorf("loss %d: after its grant the member is %s", i, st.members[lamp])
		}
		if c := f.media.takeCalls(); !slices.ContainsFunc(c, func(c string) bool { return strings.HasPrefix(c, "volume "+id+" "+lamp.String()) }) {
			t.Errorf("loss %d: no media volume was set: %v", i, c)
		}
	}
	if len(f.ends) != 0 {
		t.Error("the session's end was told")
	}
}
