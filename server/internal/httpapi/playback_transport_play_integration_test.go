//go:build integration

package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// playQueueItem (FEAT-153, D-238) against real PostgreSQL and the fake
// engine, every request and response validated against app-api.yaml.

// playItemAt sends playQueueItem bound to incarnation and revision.
func (f *startFixture) playItemAt(sessionID string, incarnation, revision, position int, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/play-item",
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"queueRevision":`+strconv.Itoa(revision)+`,"position":`+strconv.Itoa(position)+`}`,
		stateChanging(access(d.access)))
}

// itemErrors is the number of queue items of a session with a stored error.
func (f *startFixture) itemErrors(sessionID string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM queue_items WHERE session_id = $1 AND item_error IS NOT NULL`, sessionID)
}

// Verifies: FR-AUDIO-017 (a chosen item behind or ahead of the current one,
// or the current one, plays from its start on a connected session; the order
// of the queue stays; the replaced item's end no longer advances; its stored
// error and the lastItemError are cleared), IR-AUDIO-003 (one incarnation
// step, playbackSession changed)
func TestPlayQueueItemWhileConnectedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second, 4*time.Second)
	sid := sessionUUID(t, f.s.ID)
	for _, c := range []struct {
		name string
		pos  int
	}{{"forward", 2}, {"back", 0}, {"the current item again", 0}} {
		f.rdb.exec(`UPDATE queue_items SET item_error = 'unreadable' WHERE session_id = $1 AND position = $2`, f.s.ID, c.pos)
		f.app.sessions.SetLastItemError(f.sid, &playback.ItemError{Position: c.pos, FileName: "x.wav", Code: "unreadable"})
		f.clock.Advance(time.Second)
		old := f.ended(nil)
		inc := f.incarnation(f.s.ID)

		s := decodeTransport(t, f.playItemAt(f.s.ID, inc, 0, c.pos, f.bert))
		file := strconv.Itoa(c.pos+1) + ".wav"
		wantPosition(t, c.name, s, "connected", c.pos, file, 0)
		if s.Incarnation != inc+1 || s.File.QueueRevision != 0 || s.File.LastItemError != nil {
			t.Errorf("%s: incarnation %d (was %d), revision %d, lastItemError %+v", c.name, s.Incarnation, inc, s.File.QueueRevision, s.File.LastItemError)
		}
		f.wantMediaCalls(c.name, "open "+file+" at=0", "hold "+f.s.ID, f.play(0), "resume "+f.s.ID)
		if n, errs := f.heldClients(f.s.ID), f.itemErrors(f.s.ID); n != 0 || errs != 0 {
			t.Errorf("%s: holds left = %d, item errors = %d", c.name, n, errs)
		}
		expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))
		if err := f.app.endItem(t.Context(), old, false); !errors.Is(err, playback.ErrItemEndDropped) {
			t.Errorf("%s: the old item's end: %v, want dropped", c.name, err)
		}
		f.want(c.name+" after the old end", "connected", c.pos, 0)
	}
}

// Verifies: FR-AUDIO-017 (a chosen item of a paused session plays and the
// pause's hold is given back)
func TestPlayQueueItemWhilePausedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	f.clock.Advance(time.Second)
	f.control("pause")
	f.media.takeCalls()

	s := decodeTransport(t, f.playItemAt(f.s.ID, f.incarnation(f.s.ID), 0, 1, f.bert))
	wantPosition(t, "chosen while paused", s, "connected", 1, "2.wav", 0)
	wantDuration(t, "chosen while paused", s, 3000)
	f.wantMediaCalls("chosen while paused", "open 2.wav at=0", f.play(0), "resume "+f.s.ID)
	if n := f.heldClients(f.s.ID); n != 0 {
		t.Errorf("holds left = %d", n)
	}
}

// Verifies: FR-AUDIO-017 (a chosen item that cannot be opened is refused
// with 400 item_unsupported; the current item keeps playing or stays paused,
// no client is held, no other item is tried and nothing is stored)
func TestPlayQueueItemThatDoesNotOpenWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"connected", "paused"} {
		t.Run(status, func(t *testing.T) {
			f := newEndsFixture(t, 5*time.Second, 3*time.Second, 4*time.Second)
			if status == "paused" {
				f.control("pause")
			}
			f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"2.wav": &decoder.Error{Kind: decoder.KindCorrupt}} })
			f.media.takeCalls()
			received(f.bertSub)
			inc, holds := f.incarnation(f.s.ID), f.heldClients(f.s.ID)

			checkAnswer(t, f.playItemAt(f.s.ID, inc, 0, 1, f.bert), 400, errcode.ItemUnsupported)
			if calls := f.media.takeCalls(); !slices.Equal(calls, []string{"open 2.wav at=0"}) {
				t.Errorf("media calls = %q", calls)
			}
			f.want("after the refusal", status, 0, 0)
			if got, n, errs := f.incarnation(f.s.ID), f.heldClients(f.s.ID), f.itemErrors(f.s.ID); got != inc || n != holds || errs != 0 {
				t.Errorf("incarnation %d (was %d), holds %d (were %d), item errors %d", got, inc, n, holds, errs)
			}
			if ev := received(f.bertSub); len(ev) != 0 {
				t.Errorf("events = %v", ev)
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (a choice while paused whose commit fails answers
// 500 internal_error, the media it started is undone and the pause keeps its
// one hold)
func TestPlayQueueItemCommitFailureKeepsThePauseHoldWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 5*time.Second, 3*time.Second)
	f.control("pause")
	inc, holds := f.incarnation(f.s.ID), f.heldClients(f.s.ID)
	f.rdb.exec(`CREATE FUNCTION refuse_choice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.incarnation <> OLD.incarnation THEN RAISE EXCEPTION 'choice refused at commit'; END IF;
	RETURN NULL;
END $$`)
	f.rdb.exec(`CREATE CONSTRAINT TRIGGER refuse_choice AFTER UPDATE ON playback_sessions
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_choice()`)
	f.media.takeCalls()
	resp := f.playItemAt(f.s.ID, inc, 0, 1, f.bert)
	f.rdb.exec(`DROP TRIGGER refuse_choice ON playback_sessions`)
	checkAnswer(t, resp, http.StatusInternalServerError, errcode.InternalError)
	if calls := f.media.takeCalls(); !slices.Contains(calls, "stop "+f.s.ID) || slices.Contains(calls, "resume "+f.s.ID) {
		t.Errorf("media calls = %q, want the media stopped and no client given back", calls)
	}
	if got, n := f.incarnation(f.s.ID), f.heldClients(f.s.ID); got != inc || n != holds {
		t.Errorf("incarnation %d (was %d), holds %d (were %d)", got, inc, n, holds)
	}
}

// Verifies: IR-AUDIO-003 (a choice from a changed queue, an old incarnation
// or outside the queue changes nothing, as do no Use on the origin and
// checks out of time), FR-AUDIO-017, NFR-PERM-001
func TestPlayQueueItemRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, _ := f.fileRoomSession("a.wav", "b.wav")
	inc := f.incarnation(s.ID)
	f.media.takeCalls()

	checkAnswer(t, f.playItemAt(s.ID, inc, 0, 1, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.playItemAt(s.ID, inc-1, 0, 1, f.bert), 409, errcode.StaleIncarnation)
	wantStaleRevision(t, "another revision", f.playItemAt(s.ID, inc, 1, 1, f.bert), 0)
	wantOutOfRange(t, "past the queue", "/position", f.playItemAt(s.ID, inc, 0, 2, f.bert))

	timeout := f.app.library.Timeout
	f.app.library.Timeout = time.Nanosecond
	checkAnswer(t, f.playItemAt(s.ID, inc, 0, 1, f.bert), 409, errcode.LibraryUnavailable)
	f.app.library.Timeout = timeout

	if calls := f.media.takeCalls(); len(calls) != 0 {
		t.Errorf("a refused choice called the engine: %v", calls)
	}
	got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	if got.Incarnation != inc || got.File.CurrentPosition != 0 {
		t.Errorf("a refused choice changed the session: incarnation %d, position %d", got.Incarnation, got.File.CurrentPosition)
	}
}
