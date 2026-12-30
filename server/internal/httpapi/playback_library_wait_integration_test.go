//go:build integration

package httpapi

import (
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// A file session whose library or decoder is away for a while (FEAT-232,
// D-282, ADR 0181).

var errBrokeOff = &decoder.Error{Kind: decoder.KindUnreadable, Reason: "read error"}

// setAway takes the library's folder away, or puts it back.
func (f *endsFixture) setAway(away bool) {
	f.t.Helper()
	from, to := f.dir, f.dir+".away"
	if !away {
		from, to = to, from
	}
	if err := os.Rename(from, to); err != nil {
		f.t.Fatal(err)
	}
}

// brokenOff is the engine's report of the current item breaking off at ms.
func (f *endsFixture) brokenOff(ms int64) playback.ItemEnd {
	e := f.ended(errBrokeOff)
	e.PositionMs = ms
	return e
}

// passes makes n passes of the job, a second apart.
func (f *endsFixture) passes(n int) {
	f.t.Helper()
	for range n {
		f.pass(time.Second, slog.New(slog.DiscardHandler))
	}
}

// Verifies: FR-AUDIO-017, D-282 (at a change of song the library is away: the
// session waits, says so after three seconds with the time it ends, skips
// nothing, takes no control, and plays the next song once the library is back)
func TestLibraryAwayAtTheEndOfASong(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second)
	f.setAway(true)
	begun := f.clock.Now().Add(time.Second)
	f.job.Ended(f.ended(nil))
	f.passes(3)
	if got := f.read(); got.SourceStatus != "connected" {
		t.Errorf("after two seconds the source is %q", got.SourceStatus)
	}
	expect(t, "bert", f.bertSub)
	f.passes(1)
	f.want("waits", "reconnect_wait", 0, 4000)
	got := f.read()
	if at := got.SourceDeadlineAt; at == nil || !at.Equal(begun.Add(libraryWait)) {
		t.Errorf("deadline = %v, want %s", at, begun.Add(libraryWait))
	}
	if got.File.LastItemError != nil {
		t.Errorf("lastItemError = %+v, want none", got.File.LastItemError)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sessionUUID(t, f.s.ID)))
	checkAnswer(t, f.transport("next", f.s.ID, got.Incarnation, f.bert), 409, errcode.SessionNotActive)

	f.passes(6)
	if inc := f.incarnation(f.s.ID); inc != got.Incarnation {
		t.Errorf("a further try changed the incarnation from %d to %d", got.Incarnation, inc)
	}
	f.setAway(false)
	f.passes(4) // the next try, ten seconds after the wait was shown
	f.want("back", "connected", 1, 0)
	if got := f.read(); got.SourceDeadlineAt != nil || got.File.LastItemError != nil {
		t.Errorf("back: deadline %v, lastItemError %+v, want neither", got.SourceDeadlineAt, got.File.LastItemError)
	}
}

// Verifies: FR-AUDIO-017, D-282 (the wait ends the session after ten minutes
// with source_lost)
func TestLibraryAwayForTooLong(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second)
	keepEndReasons(f.startFixture)
	f.setAway(true)
	f.job.Ended(f.ended(nil))
	f.passes(4)
	f.clock.Advance(libraryWait - 4*time.Second)
	if err := f.app.endDue(t.Context(), f.sid); err != nil || f.sessionCount() != 1 {
		t.Fatalf("before the deadline: %v, %d sessions", err, f.sessionCount())
	}
	f.clock.Advance(time.Second)
	if err := f.app.endDue(t.Context(), f.sid); err != nil || f.sessionCount() != 0 {
		t.Fatalf("at the deadline: %v, %d sessions", err, f.sessionCount())
	}
	var reason *string
	if err := f.pool.QueryRow(t.Context(), `SELECT reason FROM ended_reasons`).Scan(&reason); err != nil || reason == nil || *reason != "source_lost" {
		t.Errorf("end reason = %v (%v), want source_lost", reason, err)
	}
}

// Verifies: FR-AUDIO-017, D-282 (songs of another library go on playing; the
// ones of the library that is away keep a visible error, each without a try of
// its own)
func TestOtherLibraryPlaysWhileOneIsAway(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second, 4*time.Second, 4*time.Second, 4*time.Second)
	f.setAway(true)
	f.job.Ended(f.ended(nil))
	f.passes(4)
	other := t.TempDir()
	write(t, other+"/there.wav", wavOf(3*time.Second))
	lib := f.fileLibrary("Other", other)
	checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), f.queueRevisionOf(f.s.ID), appendEdit(lib, "there.wav"), f.bert), 200, "")
	f.media.takeCalls()
	f.passes(5)
	wantPosition(t, "the other library", f.read(), "connected", 6, "there.wav", 0)
	f.wantMediaCalls("one try", "open there.wav at=0", f.play(0))
	if e := f.read().File.LastItemError; e == nil || e.Position != 5 || e.Code != "unreadable" {
		t.Errorf("lastItemError = %+v, want the last song skipped", e)
	}
}

// Verifies: FR-AUDIO-017, D-282 (a control that finds the library away changes
// nothing: the song goes on, a paused session stays paused)
func TestControlsWhileTheLibraryIsAway(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second)
	f.setAway(true)
	refused := func(name, op, status string) {
		t.Helper()
		inc := f.incarnation(f.s.ID)
		checkAnswer(t, f.transport(op, f.s.ID, inc, f.bert), 409, errcode.LibraryUnavailable)
		if got := f.read(); got.Incarnation != inc || got.SourceStatus != status || got.File.LastItemError != nil {
			t.Errorf("%s: %q, incarnation %d (was %d), lastItemError %+v", name, got.SourceStatus, got.Incarnation, inc, got.File.LastItemError)
		}
	}
	refused("next", "next", "connected")
	f.control("pause")
	refused("next while paused", "next", "paused")
	refused("resume", "resume", "paused")
	f.setAway(false)
	f.control("resume")
	f.want("resumed", "connected", 0, 0)
}

// Verifies: FR-AUDIO-017, D-282 (a song that breaks off goes on where it
// stopped: at once when the decoder is back, or once its library is)
func TestSongGoesOnAfterItBrokeOff(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 40*time.Second, 40*time.Second)
	if err := f.app.endItem(t.Context(), f.brokenOff(12_000), false); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("at once", "open 1.wav at=12000", f.play(12_000))
	f.want("at once", "connected", 0, 12_000)

	f.setAway(true)
	f.job.Ended(f.brokenOff(30_000))
	f.passes(4)
	f.want("waits", "reconnect_wait", 0, 30_000)
	f.setAway(false)
	f.media.takeCalls()
	f.passes(5)
	f.wantMediaCalls("back", "open 1.wav at=30000", f.play(30_000))
	f.want("back", "connected", 0, 30_000)

	// The decoder does not answer: nothing is known about the file.
	f.media.set(func(m *fakeMedia) { m.openErr = errors.New("connection refused") })
	f.job.Ended(f.brokenOff(31_000))
	f.passes(1)
	f.media.set(func(m *fakeMedia) { m.openErr = nil })
	f.passes(1)
	f.want("decoder back", "connected", 0, 31_000)
}

// Verifies: FR-AUDIO-017, D-282 (a song that cannot be read on although its
// library is there, or that breaks off three times without getting on, is
// skipped with a visible error, also with repeat one; a damaged song still
// fails the source)
func TestSongThatCannotGoOnIsSkipped(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 40*time.Second, 40*time.Second, 40*time.Second)
	skipped := func(name string, pos int, file string) {
		t.Helper()
		got := f.read()
		wantPosition(t, name, got, "connected", pos, file, 0)
		if e := got.File.LastItemError; e == nil || e.Position != pos-1 || e.Code != "unreadable" {
			t.Errorf("%s: lastItemError = %+v", name, e)
		}
	}
	f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"1.wav": errBrokeOff} })
	if err := f.app.endItem(t.Context(), f.brokenOff(12_000), false); err != nil {
		t.Fatal(err)
	}
	skipped("the bad spot", 1, "2.wav")

	f.setRepeat("one")
	for i, ms := range []int64{20_000, 21_000, 29_000} {
		f.want("before the break", "connected", 1, []int{0, 20_000, 21_000}[i])
		if err := f.app.endItem(t.Context(), f.brokenOff(ms), false); err != nil {
			t.Fatal(err)
		}
	}
	skipped("three breaks", 2, "3.wav")

	if err := f.end(&decoder.Error{Kind: decoder.KindCorrupt}); err != nil {
		t.Fatal(err)
	}
	if n := f.sessionCount(); n != 0 {
		t.Errorf("a damaged song left %d sessions", n)
	}
}
