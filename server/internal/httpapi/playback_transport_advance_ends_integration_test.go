//go:build integration

package httpapi

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The natural end of a file (FEAT-040.9, ADR 0073 point 5) against real
// PostgreSQL: a speaker that plays 1.wav, 2.wav and so on, the engine's item
// ends delivered by hand (end) or through the item-end job (endsFixture.job).
type endsFixture struct {
	*startFixture
	s    transportJSON
	sid  uuid.UUID
	deck pgtype.UUID
	dir  string
	lib  string
	job  *playback.ItemEnds
}

func newEndsFixture(t *testing.T, durations ...time.Duration) *endsFixture {
	t.Helper()
	return newEndsFixtureWith(t, func(*endsFixture) {}, durations...)
}

// newEndsFixtureWith calls setup before the playback starts.
func newEndsFixtureWith(t *testing.T, setup func(*endsFixture), durations ...time.Duration) *endsFixture {
	t.Helper()
	f := &endsFixture{startFixture: newStartFixture(t), dir: t.TempDir(), job: playback.NewItemEnds()}
	f.job.Bind(f.app.endItem, 2)
	f.app.itemEnds = f.job
	f.deck = f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, f.deck, false)
	for i, d := range durations {
		write(t, f.file(i), wavOf(d))
	}
	f.lib = f.fileLibrary("Music", f.dir)
	f.drain()
	setup(f)
	f.s = decodeTransportStarted(t, f.post(fileStartBody("speaker", f.deck, f.lib, itemIDOf("album")), f.bert))
	f.sid = uuid.MustParse(f.s.ID)
	received(f.bertSub)
	f.media.takeCalls()
	return f
}

func (f *endsFixture) file(i int) string {
	return filepath.Join(f.dir, "album", strconv.Itoa(i+1)+".wav")
}

// ended is the engine's report of the current item's end (err nil: clean).
func (f *endsFixture) ended(err error) playback.ItemEnd {
	return playback.ItemEnd{SessionID: f.sid, Token: f.media.currentToken(f.sid), Err: err}
}

// end delivers the current item's end to endItem.
func (f *endsFixture) end(err error) error {
	f.t.Helper()
	return f.app.endItem(f.t.Context(), f.ended(err), false)
}

// pass moves the clock by d and makes one pass of the job.
func (f *endsFixture) pass(d time.Duration, log *slog.Logger) {
	f.t.Helper()
	f.clock.Advance(d)
	f.job.Pass(f.t.Context(), f.clock.Now, log)
	f.job.Wait()
}

func (f *endsFixture) read() transportJSON {
	f.t.Helper()
	return decodeTransport(f.t, f.get("/playback/sessions/"+f.s.ID, f.bert))
}

func (f *endsFixture) want(name, status string, pos, ms int) {
	f.t.Helper()
	wantPosition(f.t, name, f.read(), status, pos, strconv.Itoa(pos+1)+".wav", ms)
}

func (f *endsFixture) control(op string) {
	f.t.Helper()
	decodeTransport(f.t, f.transport(op, f.s.ID, f.incarnation(f.s.ID), f.bert))
}

func (f *endsFixture) setRepeat(mode string) {
	f.t.Helper()
	decodeTransport(f.t, f.repeat(f.s.ID, f.incarnation(f.s.ID), mode, f.bert))
	received(f.bertSub)
}

// play is the media call of an item played from ms on.
func (f *endsFixture) play(ms int) string {
	return "play " + f.s.ID + " inc=" + strconv.Itoa(f.incarnation(f.s.ID)) + " at=" + strconv.Itoa(ms) + " stream=true"
}

// Verifies: FR-AUDIO-017 (the end of a file, as the source reports it: the
// next item, with repeat one the same, with repeat all around, with repeat
// off at the last a normal ending after the item played out, with end
// reason queue_finished, D-207), FR-PLAY-002,
// ADR 0073 points 3, 5 and 6 (each new item passes the decoder; the
// natural end needs no hop to lobby)
func TestNaturalEndWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 3*time.Second)
	sid := sessionUUID(t, f.s.ID)
	keepEndReasons(f.startFixture)
	f.clock.Advance(3999 * time.Millisecond)
	f.want("before the end", "connected", 0, 3999)
	f.clock.Advance(10 * time.Second) // the engine's position, clamped at the duration
	f.want("past the duration", "connected", 0, 4000)

	inc := f.incarnation(f.s.ID)
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("at the end", "connected", 1, 0)
	if got := f.incarnation(f.s.ID); got != inc+1 {
		t.Errorf("incarnation %d, want %d", got, inc+1)
	}
	f.wantMediaCalls("next item", "open 2.wav at=0", f.play(0))
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))

	f.setRepeat("one")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("repeat one", "connected", 1, 0)
	f.wantMediaCalls("repeat one", "open 2.wav at=0", f.play(0))
	f.setRepeat("all")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("repeat all", "connected", 0, 0)

	f.setRepeat("off")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("the last item", "connected", 1, 0)
	received(f.bertSub)
	f.nodes[f.deck].takeCalls()
	f.media.takeCalls()
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	if f.sessionCount() != 0 || !f.stopCalled(f.deck) {
		t.Errorf("the final end left %d sessions", f.sessionCount())
	}
	f.wantMediaCalls("exhausted", "stop "+f.s.ID, "remove "+f.s.ID)
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), deleted(events.ResourcePlaybackSession, sid),
		changed(events.ResourceSpeaker, f.deck))
	var reason *string
	if err := f.pool.QueryRow(t.Context(), `SELECT reason FROM ended_reasons`).Scan(&reason); err != nil || reason == nil || *reason != "queue_finished" {
		t.Errorf("end reason of the deleted session = %v (%v), want queue_finished", reason, err)
	}
}

// keepEndReasons records the end_reason of every deleted session in the
// table ended_reasons, so a test can read the reason of a session whose end
// deleted it (D-207).
func keepEndReasons(f *startFixture) {
	f.rdb.exec(`CREATE TABLE ended_reasons (reason text)`)
	f.rdb.exec(`CREATE FUNCTION keep_end_reason() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO ended_reasons VALUES (OLD.end_reason); RETURN OLD; END $$`)
	f.rdb.exec(`CREATE TRIGGER keep_end_reason BEFORE DELETE ON playback_sessions FOR EACH ROW EXECUTE FUNCTION keep_end_reason()`)
}

// Verifies: FR-AUDIO-017 (checks that run out of time and a busy decoder
// change and skip nothing and are tried again after one second, logged
// once), ADR 0066
func TestNaturalEndRetryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second)
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	f.app.log = log
	timeout := f.app.library.Timeout
	f.app.library.Timeout = time.Nanosecond
	inc := f.incarnation(f.s.ID)
	f.job.Ended(f.ended(nil))
	for range 3 {
		f.pass(time.Second, log)
	}
	f.want("unavailable", "connected", 0, 3000)
	if got := f.incarnation(f.s.ID); got != inc {
		t.Errorf("a failed end changed the incarnation to %d", got)
	}
	expect(t, "bert", f.bertSub)
	f.app.library.Timeout = timeout
	f.media.set(func(m *fakeMedia) { m.openErr = decoder.ErrBusy })
	f.pass(time.Second, log)
	f.pass(time.Second, log)
	if got := f.read(); got.Incarnation != inc || got.File.LastItemError != nil {
		t.Errorf("busy: incarnation %d (was %d), lastItemError %+v", got.Incarnation, inc, got.File.LastItemError)
	}
	f.media.set(func(m *fakeMedia) { m.openErr = nil })
	f.pass(999*time.Millisecond, log)
	if got := f.read().File.CurrentPosition; got != 0 {
		t.Errorf("tried again within the second: position %d", got)
	}
	f.pass(time.Millisecond, log)
	f.want("available again", "connected", 1, 0)
	if got := strings.Count(buf.String(), "not checked in time"); got != 1 {
		t.Errorf("the failing check was logged %d times:\n%s", got, buf.String())
	}
	if got := strings.Count(buf.String(), "ended file not advanced"); got != 2 {
		t.Errorf("want the failure and its change logged:\n%s", buf.String())
	}
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003, ADR 0073 points 3, 5 and 6 (the
// controls act on the real source: pause hops to lobby, then the engine
// pauses and its heard position is kept; resume opens the item at that
// position, plays it, then moves the clients back; next hops, opens, plays
// and moves back; a busy decoder is 503 and skips nothing; a refused item is
// skipped with its kind; a paused next stays paused; a resume whose item no
// longer opens goes on as next)
func TestFileTransportMediaWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second)
	id := f.s.ID
	f.clock.Advance(1500 * time.Millisecond)
	f.control("pause")
	f.wantMediaCalls("pause", "hold "+id, "pause "+id)
	f.want("paused", "paused", 0, 1500)
	f.clock.Advance(time.Minute)
	f.want("still paused", "paused", 0, 1500)

	f.control("resume")
	f.wantMediaCalls("resume", "open 1.wav at=1500", f.play(1500), "resume "+id)
	f.clock.Advance(time.Second)
	f.want("resumed", "connected", 0, 2500)

	f.control("next")
	f.wantMediaCalls("next", "hold "+id, "open 2.wav at=0", f.play(0), "resume "+id)
	f.want("next", "connected", 1, 0)

	// A busy decoder: 503 audio_engine_unavailable (D-202), nothing skipped,
	// the clients back on the old item.
	inc := f.incarnation(id)
	f.media.set(func(m *fakeMedia) { m.openErr = decoder.ErrBusy })
	checkAnswer(t, f.transport("next", id, inc, f.bert), 503, errcode.AudioEngineUnavailable)
	f.wantMediaCalls("busy", "hold "+id, "open 3.wav at=0", "resume "+id)
	if got := f.read(); got.Incarnation != inc || got.File.CurrentPosition != 1 || got.File.LastItemError != nil {
		t.Errorf("busy: %+v", got.File)
	}
	f.media.set(func(m *fakeMedia) { m.openErr = nil })

	// A refused item is skipped with its kind.
	f.media.set(func(m *fakeMedia) {
		m.openErrs = map[string]error{"3.wav": &decoder.Error{Kind: decoder.KindUnsupported}}
	})
	f.setRepeat("all")
	f.control("next")
	f.want("skipped", "connected", 0, 0)
	if e := f.read().File.LastItemError; e == nil || e.Position != 2 || e.Code != "unsupported" {
		t.Errorf("lastItemError = %+v", e)
	}
	f.media.set(func(m *fakeMedia) { m.openErrs = nil })

	// Paused, next checks the item but plays nothing; resume plays it from 0.
	f.control("pause")
	f.media.takeCalls()
	f.control("next")
	f.wantMediaCalls("paused next", "open 2.wav at=0")
	f.want("paused next", "paused", 1, 0)
	if n := f.media.openStreams(); n != 0 {
		t.Errorf("open streams after a paused next = %d", n)
	}
	// A resume over a busy decoder: 503 with Retry-After, still paused.
	f.media.set(func(m *fakeMedia) { m.openErr = decoder.ErrBusy })
	resp := f.transport("resume", id, f.incarnation(id), f.bert)
	checkAnswer(t, resp, 503, errcode.AudioEngineUnavailable)
	if got := resp.Header.Get("Retry-After"); got != "2" {
		t.Errorf("busy resume: Retry-After = %q, want 2", got)
	}
	f.wantMediaCalls("busy resume", "open 2.wav at=0")
	f.want("busy resume", "paused", 1, 0)
	f.media.set(func(m *fakeMedia) { m.openErr = nil })
	f.control("resume")
	f.wantMediaCalls("resume after next", "open 2.wav at=0", f.play(0), "resume "+id)

	// A resume whose item no longer opens goes on as next over it.
	f.control("pause")
	f.media.takeCalls()
	f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"2.wav": &decoder.Error{Kind: decoder.KindCorrupt}} })
	got := decodeTransport(t, f.transport("resume", id, f.incarnation(id), f.bert))
	wantPosition(t, "resume over a refused item", got, "connected", 2, "3.wav", 0)
	if e := got.File.LastItemError; e == nil || e.Position != 1 || e.Code != "corrupt" {
		t.Errorf("lastItemError = %+v", e)
	}
	f.wantMediaCalls("resume over", "open 2.wav at=0", "open 3.wav at=0", f.play(0), "resume "+id)
}
