//go:build integration

package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// seekPlayback (FEAT-119, ADR 0103) against real PostgreSQL and the fake
// engine, every request and response validated against app-api.yaml.

// seek sends seekPlayback bound to incarnation.
func (f *startFixture) seek(sessionID string, incarnation, ms int, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/seek",
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"positionMs":`+strconv.Itoa(ms)+`}`, stateChanging(access(d.access)))
}

// heldClients is the number of outstanding client holds of a session.
func (f *startFixture) heldClients(sessionID string) int {
	f.t.Helper()
	f.media.mu.Lock()
	defer f.media.mu.Unlock()
	return len(f.media.holds[uuid.MustParse(sessionID)])
}

// wantOutOfRange checks a 400 validation_failed naming field.
func wantOutOfRange(t *testing.T, name, field string, resp *http.Response) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string
			Details struct {
				Fields []struct{ Field, Problem string } `json:"fields"`
			}
		}
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%s: status %d, want 400", name, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Code != string(errcode.ValidationFailed) ||
		len(e.Error.Details.Fields) != 1 || e.Error.Details.Fields[0].Field != field || e.Error.Details.Fields[0].Problem != ProblemOutOfRange {
		t.Errorf("%s: answer = %+v %v, want validation_failed on %s out_of_range", name, e, err, field)
	}
}

// Verifies: FR-AUDIO-017 (a paused session moved within its file stays
// paused at the new position, which the next resume plays from), FR-APP-016,
// IR-AUDIO-003 (one incarnation step, playbackSession changed), ADR 0103
// point 2 (no media work while paused)
func TestSeekWhilePausedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	sid := sessionUUID(t, f.s.ID)
	f.clock.Advance(time.Second)
	f.control("pause")
	received(f.bertSub)
	f.media.takeCalls()
	inc := f.incarnation(f.s.ID)

	s := decodeTransport(t, f.seek(f.s.ID, inc, 3000, f.bert))
	wantPosition(t, "seek while paused", s, "paused", 0, "1.wav", 3000)
	wantDuration(t, "seek while paused", s, 5000)
	if s.Incarnation != inc+1 || s.File.QueueRevision != 0 {
		t.Errorf("after the seek: incarnation %d (was %d), revision %d", s.Incarnation, inc, s.File.QueueRevision)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))
	if calls := f.media.takeCalls(); len(calls) != 0 {
		t.Errorf("a paused seek called the engine: %v", calls)
	}
	f.clock.Advance(10 * time.Second)
	f.want("paused later", "paused", 0, 3000)

	// The next resume plays from the stored position.
	f.control("resume")
	if !slices.Contains(f.media.takeCalls(), f.play(3000)) {
		t.Error("the resume did not play from the sought position")
	}
}

// Verifies: FR-AUDIO-017 (a connected session continues from the chosen
// position; the replaced item's end no longer advances; seeking to the same
// position again is a seek too), FR-APP-016, IR-AUDIO-003 (one incarnation
// step, playbackSession changed), ADR 0103 point 1 (clients held, the item
// opened again at the offset with a new engine token, the clients given
// back after the commit)
func TestSeekWhileConnectedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	sid := sessionUUID(t, f.s.ID)
	f.clock.Advance(time.Second)
	old := f.ended(nil)
	inc := f.incarnation(f.s.ID)

	s := decodeTransport(t, f.seek(f.s.ID, inc, 2500, f.bert))
	wantPosition(t, "seek while connected", s, "connected", 0, "1.wav", 2500)
	if s.Incarnation != inc+1 {
		t.Errorf("incarnation %d, want %d", s.Incarnation, inc+1)
	}
	want := []string{"hold " + f.s.ID, "open 1.wav at=2500", f.play(2500), "resume " + f.s.ID}
	if calls := f.media.takeCalls(); !slices.Equal(calls, want) {
		t.Errorf("media calls = %v, want %v", calls, want)
	}
	if f.media.currentToken(f.sid) == old.Token {
		t.Error("the sought item kept the old engine token")
	}
	if n := f.heldClients(f.s.ID); n != 0 {
		t.Errorf("holds left = %d", n)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))
	f.clock.Advance(500 * time.Millisecond)
	f.want("playing on", "connected", 0, 3000)

	// The end of the item the seek replaced is stale.
	if err := f.app.endItem(t.Context(), old, false); !errors.Is(err, playback.ErrItemEndDropped) {
		t.Errorf("the old item's end: %v, want dropped", err)
	}
	f.want("after the old end", "connected", 0, 3000)

	// The same position again is still a seek.
	again := decodeTransport(t, f.seek(f.s.ID, s.Incarnation, 2500, f.bert))
	wantPosition(t, "same position", again, "connected", 0, "1.wav", 2500)
	if again.Incarnation != s.Incarnation+1 {
		t.Errorf("a seek to the same position: incarnation %d, want %d", again.Incarnation, s.Incarnation+1)
	}
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003 (seek refusals change nothing: no Use
// 404, a stale incarnation 409 stale_incarnation, an unknown duration 409
// seek_unavailable, a position at or after the duration 400
// validation_failed, checks out of time 409 library_unavailable with the
// clients given back, a session that is not active 409 session_not_active,
// Bluetooth 409 wrong_source), NFR-PERM-001
func TestSeekRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, _ := f.fileRoomSession("a.wav", "b.wav")
	f.rdb.exec(`UPDATE playback_sessions SET media_duration_ms = 5000 WHERE id = $1`, s.ID)
	inc := f.incarnation(s.ID)
	f.media.takeCalls()

	checkAnswer(t, f.seek(s.ID, inc, 1000, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.seek("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", inc, 1000, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.seek(s.ID, inc-1, 1000, f.bert), 409, errcode.StaleIncarnation)
	wantOutOfRange(t, "at the duration", "/positionMs", f.seek(s.ID, inc, 5000, f.bert))
	wantOutOfRange(t, "after the duration", "/positionMs", f.seek(s.ID, inc, 6000, f.bert))

	timeout := f.app.library.Timeout
	f.app.library.Timeout = time.Nanosecond
	checkAnswer(t, f.seek(s.ID, inc, 1000, f.bert), 409, errcode.LibraryUnavailable)
	f.app.library.Timeout = timeout
	if n := f.heldClients(s.ID); n != 0 {
		t.Errorf("holds left after the timeout = %d", n)
	}
	for _, c := range f.media.takeCalls() {
		if c != "hold "+s.ID && c != "resume "+s.ID {
			t.Errorf("a refused seek called the engine: %s", c)
		}
	}

	f.rdb.exec(`UPDATE playback_sessions SET media_duration_ms = NULL WHERE id = $1`, s.ID)
	checkAnswer(t, f.seek(s.ID, inc, 1000, f.bert), 409, errcode.SeekUnavailable)
	got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	if got.Incarnation != inc || got.File.CurrentPosition != 0 {
		t.Errorf("a refused seek changed the session: incarnation %d, position %d", got.Incarnation, got.File.CurrentPosition)
	}

	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, s.ID)
	checkAnswer(t, f.seek(s.ID, inc, 1000, f.bert), 409, errcode.SessionNotActive)

	hall := f.speaker("Hall", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, hall, false)
	b := decodeStarted(t, f.start("speaker", hall, f.bert))
	checkAnswer(t, f.seek(b.ID, f.incarnation(b.ID), 1000, f.bert), 409, errcode.WrongSource)
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003 (a seek whose file no longer opens
// continues as a resume over it: the next item plays from its start, the
// item is the lastItemError, the clients are given back), FR-AUDIO-013
func TestSeekOverAFileThatNoLongerOpensWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, dir := f.fileRoomSession("a.wav", "b.wav")
	f.rdb.exec(`UPDATE playback_sessions SET media_duration_ms = 5000 WHERE id = $1`, s.ID)
	if err := os.Remove(filepath.Join(dir, "album", "a.wav")); err != nil {
		t.Fatal(err)
	}
	inc := f.incarnation(s.ID)

	n := decodeTransport(t, f.seek(s.ID, inc, 2000, f.bert))
	wantPosition(t, "over a.wav", n, "connected", 1, "b.wav", 0)
	if e := n.File.LastItemError; e == nil || e.Position != 0 || e.FileName != "a.wav" || e.Code != "unreadable" {
		t.Errorf("lastItemError = %+v", e)
	}
	if n.Incarnation != inc+1 || n.Lifecycle != "active" {
		t.Errorf("after the seek over: incarnation %d (was %d), %s", n.Incarnation, inc, n.Lifecycle)
	}
	if h := f.heldClients(s.ID); h != 0 {
		t.Errorf("holds left = %d", h)
	}
}

// Verifies: FR-AUDIO-017 (a connected seek whose commit fails answers 500
// internal_error, the media it started is undone, no client hold is left)
func TestSeekCommitFailureUndoesMediaWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	f.clock.Advance(time.Second)
	inc := f.incarnation(f.s.ID)
	f.rdb.exec(`CREATE FUNCTION refuse_seek() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.incarnation <> OLD.incarnation THEN RAISE EXCEPTION 'seek refused at commit'; END IF;
	RETURN NULL;
END $$`)
	f.rdb.exec(`CREATE CONSTRAINT TRIGGER refuse_seek AFTER UPDATE ON playback_sessions
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_seek()`)
	f.media.takeCalls()
	resp := f.seek(f.s.ID, inc, 2500, f.bert)
	f.rdb.exec(`DROP TRIGGER refuse_seek ON playback_sessions`)
	checkAnswer(t, resp, http.StatusInternalServerError, errcode.InternalError)
	if !slices.Contains(f.media.takeCalls(), "stop "+f.s.ID) {
		t.Error("the media of the seek not stored was not undone (mediaLost)")
	}
	if got := f.incarnation(f.s.ID); got != inc {
		t.Errorf("incarnation %d, want %d", got, inc)
	}
	if n := f.heldClients(f.s.ID); n != 0 {
		t.Errorf("holds left = %d", n)
	}
}

// Verifies: FR-AUDIO-017 (a connected seek over a busy decoder answers 503
// audio_engine_unavailable and stores nothing, no client hold is left)
func TestSeekWithABusyDecoderStoresNothingWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	f.clock.Advance(time.Second)
	inc := f.incarnation(f.s.ID)
	f.media.set(func(m *fakeMedia) { m.openErr = decoder.ErrBusy })
	checkAnswer(t, f.seek(f.s.ID, inc, 2500, f.bert), http.StatusServiceUnavailable, errcode.AudioEngineUnavailable)
	f.media.set(func(m *fakeMedia) { m.openErr = nil })
	if got := f.incarnation(f.s.ID); got != inc {
		t.Errorf("incarnation %d, want %d", got, inc)
	}
	f.want("after the busy seek", "connected", 0, 1000)
	if n := f.heldClients(f.s.ID); n != 0 {
		t.Errorf("holds left = %d", n)
	}
}

// Verifies: FR-AUDIO-017 (BUG-086: a seek, a resume or a chosen item whose
// file gives no audio in time answers the retryable 503
// audio_engine_unavailable: nothing is stored, no good file is skipped or
// marked, no client hold is added), D-202
func TestSlowDecoderSkipsNoItemWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, status string
		do           func(f *endsFixture, inc int) *http.Response
	}{
		{"seek", "connected", func(f *endsFixture, inc int) *http.Response { return f.seek(f.s.ID, inc, 2500, f.bert) }},
		{"resume", "paused", func(f *endsFixture, inc int) *http.Response {
			return f.transport("resume", f.s.ID, inc, f.bert)
		}},
		{"chosen item", "connected", func(f *endsFixture, inc int) *http.Response { return f.playItemAt(f.s.ID, inc, 0, 1, f.bert) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEndsFixture(t, 5*time.Second, 3*time.Second)
			f.clock.Advance(time.Second)
			if tc.status == "paused" {
				f.control("pause")
			}
			inc, holds := f.incarnation(f.s.ID), f.heldClients(f.s.ID)
			f.media.set(func(m *fakeMedia) { m.openErr = &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true} })
			checkAnswer(t, tc.do(f, inc), http.StatusServiceUnavailable, errcode.AudioEngineUnavailable)
			f.media.set(func(m *fakeMedia) { m.openErr = nil })
			f.want("after the slow open", tc.status, 0, 1000)
			if got, n, errs := f.incarnation(f.s.ID), f.heldClients(f.s.ID), f.itemErrors(f.s.ID); got != inc || n != holds || errs != 0 {
				t.Errorf("incarnation %d (was %d), holds %d (were %d), item errors %d", got, inc, n, holds, errs)
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (BUG-095: on a host too slow to decode, an advance
// skips one file, refuses at the second in a row, also across its
// transactions, and ends no playback; nothing is stored)
func TestSlowDecoderAdvanceWithPostgreSQL(t *testing.T) {
	t.Parallel()
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	bad := &decoder.Error{Kind: decoder.KindCorrupt}
	for _, tc := range []struct {
		name string
		errs map[string]error
		want int // the new position, -1: refused
	}{
		{"one stuck file", map[string]error{"2.wav": slow}, 2},
		{"apart", map[string]error{"2.wav": slow, "3.wav": bad, "4.wav": slow}, 4},
		{"two in a row", map[string]error{"2.wav": slow, "3.wav": slow}, -1},
		{"two across transactions", map[string]error{"2.wav": bad, "3.wav": bad, "4.wav": slow, "5.wav": slow}, -1},
		{"slow, then corrupt to the end", map[string]error{"2.wav": slow, "3.wav": bad, "4.wav": bad, "5.wav": bad}, -1},
		{"the last file", map[string]error{"2.wav": bad, "3.wav": bad, "4.wav": bad, "5.wav": slow}, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEndsFixture(t, time.Second, time.Second, time.Second, time.Second, time.Second)
			inc, holds := f.incarnation(f.s.ID), f.heldClients(f.s.ID)
			f.media.set(func(m *fakeMedia) { m.openErrs = tc.errs })
			resp := f.transport("next", f.s.ID, inc, f.bert)
			if tc.want >= 0 {
				wantPosition(t, "next", decodeTransport(t, resp), "connected", tc.want, strconv.Itoa(tc.want+1)+".wav", 0)
				return
			}
			checkAnswer(t, resp, http.StatusServiceUnavailable, errcode.AudioEngineUnavailable)
			f.want("after the slow next", "connected", 0, 0)
			if got, n, errs := f.incarnation(f.s.ID), f.heldClients(f.s.ID), f.itemErrors(f.s.ID); got != inc || n != holds || errs != 0 {
				t.Errorf("incarnation %d (was %d), holds %d (were %d), item errors %d", got, inc, n, holds, errs)
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (BUG-095: the end of a file on a slow host is tried
// again without skipping the queue; files that stay stuck fail the source at
// the fifth try, so they do not hold the session for ever)
func TestNaturalEndOnASlowDecoderWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, time.Second, time.Second, time.Second)
	keepEndReasons(f.startFixture)
	f.media.set(func(m *fakeMedia) {
		m.openErr = &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	})
	f.job.Ended(f.ended(nil))
	for try := 1; try < slowEndTries; try++ {
		f.pass(playback.ItemEndRetryWait, slog.New(slog.DiscardHandler))
		if f.sessionCount() != 1 || f.read().File.CurrentPosition != 0 || f.itemErrors(f.s.ID) != 0 {
			t.Fatalf("try %d changed the queue", try)
		}
	}
	f.pass(playback.ItemEndRetryWait, slog.New(slog.DiscardHandler))
	if n := f.sessionCount(); n != 0 {
		t.Fatalf("sessions = %d, want the source failed and the session ended", n)
	}
	var reason *string
	if err := f.pool.QueryRow(t.Context(), `SELECT reason FROM ended_reasons`).Scan(&reason); err != nil || reason == nil || *reason != "source_error" {
		t.Errorf("end reason = %v (%v), want source_error", reason, err)
	}
}
