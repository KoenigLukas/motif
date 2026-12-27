//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// pausePlayback, resumePlayback and nextQueueItem (A6.7) against real
// PostgreSQL and the fake nodes of playback_start_integration_test.go, every
// request and response validated against app-api.yaml.

type transportJSON struct {
	sessionJSON
	File *struct {
		QueueRevision   int
		CurrentPosition int
		CurrentFileName string
		MediaPositionMs *int
		MediaDurationMs *int
		RepeatMode      string
		Shuffle         bool
		LastItemError   *struct {
			Position int
			FileName string
			Title    *string
			Code     string
		}
	}
}

// transport sends pause, resume, next or previous bound to incarnation.
func (f *startFixture) transport(op, sessionID string, incarnation int, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/"+op,
		`{"incarnation":`+strconv.Itoa(incarnation)+`}`, stateChanging(access(d.access)))
}

func decodeTransport(t *testing.T, resp *http.Response) transportJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var s transportJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.File == nil {
		t.Fatalf("no file view: %+v", s.sessionJSON)
	}
	return s
}

func wantPosition(t *testing.T, name string, s transportJSON, status string, pos int, file string, ms int) {
	t.Helper()
	if s.SourceStatus != status || s.File.CurrentPosition != pos || s.File.CurrentFileName != file ||
		s.File.MediaPositionMs == nil || *s.File.MediaPositionMs != ms {
		got := -1
		if s.File.MediaPositionMs != nil {
			got = *s.File.MediaPositionMs
		}
		t.Errorf("%s: status %s, item %d %q at %d ms; want %s, %d %q at %d ms", name, s.SourceStatus, s.File.CurrentPosition,
			s.File.CurrentFileName, got, status, pos, file, ms)
	}
}

// Verifies: FR-AUDIO-017 (pause keeps item, position and reservations;
// resume continues at the retained position; next advances; next at the
// final item ends the session normally), IR-AUDIO-003 (incarnation binding,
// per-item errors without host paths), FR-AUDIO-013 and FR-AUDIO-014 (an
// item is checked again when it becomes current; a deleted or corrupt one is
// skipped), D-243 (no file transport for Bluetooth), NFR-PERM-001 (no Use: 404;
// no session: 401)
func TestFileTransportWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	den := f.speaker("Den", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	f.rdb.speakerGrant(f.bertID, den, false)
	dir := t.TempDir()
	for _, n := range []string{"1.wav", "2.wav", "3.wav", "4.wav", "5.wav"} {
		write(t, filepath.Join(dir, "album", n), minimalWAV())
	}
	lib := f.fileLibrary("Music", dir)
	f.drain()

	s := decodeFileSession(t, f.post(fileStartBody("speaker", deck, lib, itemIDOf("album")), f.bert), 201)
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	received(f.bertSub)
	received(f.adminSub)
	f.nodes[deck].takeCalls()
	inc := f.incarnation(s.ID)

	// Refusals change nothing.
	checkAnswer(t, f.transport("pause", s.ID, inc, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.transport("next", s.ID, inc, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.transport("resume", s.ID, inc, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.transport("pause", s.ID, inc, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.transport("pause", "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", inc, f.bert), 404, errcode.NotFound)
	for _, op := range []string{"pause", "resume", "next", "previous"} {
		resp := f.transport(op, s.ID, inc-1, f.bert)
		var e struct {
			Error struct {
				Code    string
				Details struct{ CurrentIncarnation int }
			}
		}
		if resp.StatusCode != 409 {
			t.Fatalf("%s with a stale incarnation: %d", op, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Code != string(errcode.StaleIncarnation) ||
			e.Error.Details.CurrentIncarnation != inc {
			t.Errorf("%s: stale answer = %+v %v", op, e, err)
		}
	}
	if f.incarnation(s.ID) != inc {
		t.Fatal("a refused control changed the session")
	}
	f.noNodeCalls(deck)

	// Pause after 2 s: the position is retained, also while time passes.
	f.clock.Advance(2 * time.Second)
	p := decodeTransport(t, f.transport("pause", s.ID, inc, f.bert))
	wantPosition(t, "paused", p, "paused", 0, "1.wav", 2000)
	if p.Incarnation != inc+1 || p.Lifecycle != "active" || len(p.Members) != 1 {
		t.Errorf("paused session = %+v", p.sessionJSON)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, sid))
	f.clock.Advance(10 * time.Second)
	got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	wantPosition(t, "paused later", got, "paused", 0, "1.wav", 2000)
	// Pausing again changes nothing.
	again := decodeTransport(t, f.transport("pause", s.ID, p.Incarnation, f.bert))
	if again.Incarnation != p.Incarnation {
		t.Errorf("a second pause changed the incarnation to %d", again.Incarnation)
	}
	received(f.bertSub)

	// Resume continues at the retained position.
	r := decodeTransport(t, f.transport("resume", s.ID, p.Incarnation, f.bert))
	wantPosition(t, "resumed", r, "connected", 0, "1.wav", 2000)
	f.clock.Advance(500 * time.Millisecond)
	got = decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	wantPosition(t, "resumed later", got, "connected", 0, "1.wav", 2500)
	if again := decodeTransport(t, f.transport("resume", s.ID, r.Incarnation, f.bert)); again.Incarnation != r.Incarnation {
		t.Errorf("a second resume changed the incarnation to %d", again.Incarnation)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))

	// Paused, the next items fail on open: 2.wav is gone, 3.wav corrupt.
	// They are skipped; 4.wav becomes current at 0 and the session stays
	// paused; the last skipped item is the lastItemError, without paths.
	p = decodeTransport(t, f.transport("pause", s.ID, r.Incarnation, f.bert))
	if err := os.Remove(filepath.Join(dir, "album", "2.wav")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "album", "3.wav"), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	n := decodeTransport(t, f.transport("next", s.ID, p.Incarnation, f.bert))
	wantPosition(t, "next with skips", n, "paused", 3, "4.wav", 0)
	if e := n.File.LastItemError; e == nil || e.Position != 2 || e.FileName != "3.wav" || e.Code != "corrupt" {
		t.Errorf("lastItemError = %+v", e)
	}
	if n.Incarnation != p.Incarnation+1 || n.File.QueueRevision != 0 {
		t.Errorf("after next: incarnation %d, revision %d", n.Incarnation, n.File.QueueRevision)
	}
	r = decodeTransport(t, f.transport("resume", s.ID, n.Incarnation, f.bert))
	if r.File.LastItemError == nil {
		t.Error("resume cleared the lastItemError")
	}
	f.clock.Advance(300 * time.Millisecond)
	got = decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	wantPosition(t, "next item playing", got, "connected", 3, "4.wav", 300)

	// A clean advance clears the error and plays the next item from now.
	n = decodeTransport(t, f.transport("next", s.ID, r.Incarnation, f.bert))
	wantPosition(t, "clean next", n, "connected", 4, "5.wav", 0)
	if n.File.LastItemError != nil {
		t.Errorf("lastItemError after a clean advance = %+v", n.File.LastItemError)
	}
	f.noNodeCalls(deck)
	received(f.bertSub)

	// Next at the final item ends the session normally.
	end := decodeTransport(t, f.transport("next", s.ID, n.Incarnation, f.bert))
	// endSession's first step: the lifecycle and the member change.
	if end.Lifecycle != "stopping" || end.Incarnation != n.Incarnation+2 || end.File.LastItemError != nil {
		t.Errorf("ended session = %+v", end.sessionJSON)
	}
	for _, m := range end.Members {
		if m.Status != "stopping" {
			t.Errorf("member %s is %s", m.Speaker.Name, m.Status)
		}
	}
	if !f.stopCalled(deck) {
		t.Error("the member was not stopped")
	}
	if c := f.sessionCount(); c != 0 {
		t.Errorf("sessions after the end = %d", c)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), deleted(events.ResourcePlaybackSession, sid),
		changed(events.ResourceSpeaker, deck))
	checkAnswer(t, f.transport("next", s.ID, end.Incarnation, f.bert), 404, errcode.NotFound)

	// A Bluetooth session's controls go to its phone (D-243), which is not
	// connected yet.
	b := decodeStarted(t, f.start("speaker", den, f.bert))
	for _, op := range []string{"pause", "resume", "next", "previous"} {
		checkAnswer(t, f.transport(op, b.ID, f.incarnation(b.ID), f.bert), 409, errcode.ControlUnavailable)
	}
	checkAnswer(t, f.transport("pause", b.ID, f.incarnation(b.ID), f.erin), 404, errcode.NotFound)
}

// fileRoomSession starts a file session on a new room with Deck and Den,
// started by the administrator; bert has Use on the room, erin only on Deck.
func (f *startFixture) fileRoomSession(files ...string) (s fileSessionJSON, deck, den pgtype.UUID, dir string) {
	f.t.Helper()
	room := f.rdb.room("Patio")
	deck = f.speaker("Deck", room, true)
	den = f.speaker("Den", room, true)
	f.rdb.roomGrant(f.bertID, room, false)
	f.rdb.speakerGrant(f.erinID, deck, false)
	dir = f.t.TempDir()
	for _, n := range files {
		write(f.t, filepath.Join(dir, "album", n), minimalWAV())
	}
	lib := f.fileLibrary("Music", dir)
	f.drain()
	s = decodeFileSession(f.t, f.post(fileStartBody("room", room, lib, itemIDOf("album")), f.admin), 201)
	f.nodes[deck].takeCalls()
	f.nodes[den].takeCalls()
	return s, deck, den, dir
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003 (controls of a session that is not
// active or whose source failed are refused; checks that run out of time
// change nothing; an end raced by a queue edit advances again, one by an
// old incarnation is refused)
func TestFileTransportRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, deck, _, _ := f.fileRoomSession("a.wav", "b.wav")
	inc := f.incarnation(s.ID)

	// The item checks run out of time: 409 library_unavailable, nothing changes.
	timeout := f.app.library.Timeout
	f.app.library.Timeout = time.Nanosecond
	checkAnswer(t, f.transport("next", s.ID, inc, f.bert), 409, errcode.LibraryUnavailable)
	f.app.library.Timeout = timeout
	if got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert)); got.Incarnation != inc || got.File.CurrentPosition != 0 {
		t.Errorf("after the timeout: incarnation %d, position %d", got.Incarnation, got.File.CurrentPosition)
	}

	// The end gate: a queue edit (revision only) retries; another change
	// (a new incarnation) refuses; nothing ends either way.
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	bert := Caller{UserID: f.bertID}
	if _, retry := f.app.endExhausted(t.Context(), sid, advanceRequest{op: opNext, trigger: playback.TriggerNext, caller: &bert, incarnation: inc}, exhausted{incarnation: int64(inc), revision: 7}); !retry {
		t.Error("a changed queue revision did not retry")
	}
	answer, retry := f.app.endExhausted(t.Context(), sid, advanceRequest{op: opNext, trigger: playback.TriggerNext, caller: &bert, incarnation: inc}, exhausted{incarnation: int64(inc) - 1, revision: 0})
	if stale, ok := answer.(staleIncarnation); retry || !ok || stale.current != inc {
		t.Errorf("an old incarnation: %v %v", answer, retry)
	}
	if f.incarnation(s.ID) != inc || f.stopCalled(deck) {
		t.Error("a refused end changed the session")
	}

	for _, tc := range []struct{ name, change string }{
		{"source error", `UPDATE playback_sessions SET source_status = 'source_error' WHERE id = $1`},
		{"stopping", `UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`},
	} {
		f.rdb.exec(tc.change, s.ID)
		for _, op := range []string{"pause", "resume", "next", "previous"} {
			checkAnswer(t, f.transport(op, s.ID, inc, f.bert), 409, errcode.SessionNotActive)
		}
	}
}
