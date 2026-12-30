//go:build integration

package httpapi

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The next item opened ahead (ADR 0165) against real PostgreSQL and real
// files: prepareNext is called by hand, as playback.Preparations does.

// prepare looks at the session once and checks when it wants the next look.
func (f *endsFixture) prepare(what string, again time.Duration) {
	f.t.Helper()
	if got := f.app.prepareNext(f.t.Context(), f.sid); got != again {
		f.t.Errorf("%s: look again after %s, want %s", what, got, again)
	}
}

// opened returns the last stream the decoder gave.
func (f *endsFixture) opened() (last *fakePCM) {
	f.media.set(func(m *fakeMedia) { last = m.streams[len(m.streams)-1] })
	return last
}

// Verifies: FR-AUDIO-017 (ADR 0165: the item prepared while the current one
// plays is played at its end, by next and when it is chosen, without opening
// the file then)
func TestPreparedItemPlaysWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second, 4*time.Second)
	f.prepare("first", 0)
	f.wantMediaCalls("prepared", "open 2.wav at=0")
	f.prepare("second look", 0)
	f.wantMediaCalls("prepared already")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("natural end", f.play(0))
	f.want("natural end", "connected", 1, 0)

	f.prepare("for next", 0)
	f.wantMediaCalls("for next", "open 3.wav at=0")
	f.control("next")
	f.wantMediaCalls("next", "hold "+f.s.ID, f.play(0), "resume "+f.s.ID)
	f.want("next", "connected", 2, 0)

	f.prepare("for the choice", 0)
	f.wantMediaCalls("for the choice", "open 4.wav at=0")
	checkAnswer(t, f.playItemAt(f.s.ID, f.incarnation(f.s.ID), 0, 3, f.bert), 200, "")
	f.wantMediaCalls("chosen", "hold "+f.s.ID, f.play(0), "resume "+f.s.ID)
	f.prepare("nothing follows", 0)
	f.wantMediaCalls("nothing follows")
}

// Verifies: FR-AUDIO-017 (ADR 0167: the item heard since the end of the one
// before becomes current without another play and without a hop to lobby;
// when the queue changed in the last second, the clients leave it before the
// right one is opened; a control in that second gives it up)
func TestFollowingItemWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 4 * time.Second
	f := newEndsFixture(t, d, d, d, d, d)
	goesOn := func(what string) *fakePCM {
		t.Helper()
		f.prepare(what, 0)
		if !f.media.goOn(f.sid, f.app.ready.lend) {
			t.Fatalf("%s: nothing follows", what)
		}
		f.media.takeCalls()
		return f.opened()
	}
	goesOn("first")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("natural end", "adopt "+f.s.ID+" inc="+strconv.Itoa(f.incarnation(f.s.ID)))
	f.want("natural end", "connected", 1, 0)
	wantDuration(t, "natural end", f.read(), int(d.Milliseconds()))

	third := goesOn("the queue changes")
	checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), 0, removeEdit(2), f.bert), 200, "")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("the queue changed", "hold "+f.s.ID, "open 4.wav at=0", f.play(0), "resume "+f.s.ID)
	if !third.closed.Load() {
		t.Error("the removed item still plays")
	}

	fifth := goesOn("next")
	f.control("next")
	f.wantMediaCalls("next", "hold "+f.s.ID, "open 5.wav at=0", f.play(0), "resume "+f.s.ID)
	if !fifth.closed.Load() {
		t.Error("next: the item behind the old one still plays")
	}

	g := newEndsFixture(t, d, d)
	g.prepare("paused", 0)
	if !g.media.goOn(g.sid, g.app.ready.lend) {
		t.Fatal("paused: nothing follows")
	}
	g.control("pause")
	g.control("resume")
	if g.media.Following(g.sid) || !g.opened().closed.Load() && g.media.goOn(g.sid, g.app.ready.lend) {
		t.Error("the item behind the paused one is still there after the resume")
	}
	g.want("resumed", "connected", 0, 0)
}

// Verifies: FR-AUDIO-017 (ADR 0167: the item behind the ending one is given up
// for good once another one is due, also when that one does not open, and
// then starts from its beginning)
func TestFollowingItemNotDueWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 4 * time.Second
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	for _, tc := range []struct {
		name  string
		edit  string // in the last second
		err   error  // the answer for 3.wav
		wants bool   // the advance answers that it tries again
		calls []string
	}{
		{"the due item gives no verdict", removeEdit(1), decoder.ErrBusy, true, []string{"hold", "open 3.wav at=0", "resume"}},
		{"the due item does not open", moveEdit(2, 1), slow, false, []string{"hold", "open 3.wav at=0", "open 2.wav at=0", "play", "resume"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newEndsFixture(t, d, d, d)
			f.prepare("second", 0)
			second := f.opened()
			if !f.media.goOn(f.sid, f.app.ready.lend) {
				t.Fatal("nothing follows")
			}
			checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), 0, tc.edit, f.bert), 200, "")
			f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"3.wav": tc.err} })
			f.media.takeCalls()
			if err := f.end(nil); (err != nil) != tc.wants {
				t.Fatalf("the end: %v, want an error %t", err, tc.wants)
			}
			calls := f.media.takeCalls()
			for i, c := range calls {
				if op, _, _ := strings.Cut(c, " "); op != "open" {
					calls[i] = op
				}
			}
			if !slices.Equal(calls, tc.calls) {
				t.Errorf("media calls %v, want %v", calls, tc.calls)
			}
			if !second.closed.Load() || f.media.Following(f.sid) {
				t.Error("the item that is not due still plays")
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: a prepared item that is no longer the
// next one, or whose session pauses or ends, is closed and never played)
func TestPreparedItemGivenUpWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second)
	f.prepare("first", 0)
	second := f.opened()
	checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), 0, removeEdit(1), f.bert), 200, "")
	f.media.takeCalls()
	f.prepare("after the edit", 0)
	f.wantMediaCalls("after the edit", "open 3.wav at=0")
	if !second.closed.Load() {
		t.Error("the removed item's decode is still open")
	}

	third := f.opened()
	f.control("pause")
	f.prepare("paused", 0)
	if !third.closed.Load() {
		t.Error("a paused session keeps a decode open")
	}
	f.control("resume")
	f.prepare("resumed", 0)
	last := f.opened()
	f.setRepeat("one")
	f.media.takeCalls()
	f.prepare("repeat one", 0)
	f.wantMediaCalls("repeat one", "open 1.wav at=0")
	if !last.closed.Load() {
		t.Error("repeat one keeps the item after it open")
	}
	again := f.opened()
	checkAnswer(t, f.stop(f.s.ID, "", f.bert), 200, "")
	if !again.closed.Load() {
		t.Error("an ended session keeps a decode open")
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: a file replaced after it was prepared is
// opened anew, and one deleted is skipped)
func TestPreparedItemChangedOnDiskWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second, 4*time.Second, 4*time.Second)
	f.prepare("first", 0)
	stale := f.opened()
	write(t, f.file(1), wavOf(3*time.Second))
	f.media.takeCalls()
	f.control("next")
	f.wantMediaCalls("replaced", "hold "+f.s.ID, "open 2.wav at=0", f.play(0), "resume "+f.s.ID)
	wantDuration(t, "replaced", f.read(), 3000)
	if !stale.closed.Load() {
		t.Error("the decode of the replaced file is still open")
	}

	f.prepare("second", 0)
	if err := os.Remove(f.file(2)); err != nil {
		t.Fatal(err)
	}
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("deleted", "connected", 3, 0)
	if e := f.read().File.LastItemError; e == nil || e.Position != 2 {
		t.Errorf("lastItemError %+v, want the deleted item", e)
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165, amends ADR 0159: two slow files and a
// broken one in a row are found while a song plays, tried again, and passed
// at its end without another wait; a file that was slow once plays)
func TestPreparationPassesBadItemsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 4 * time.Second
	f := newEndsFixture(t, d, d, d, d, d)
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	f.media.set(func(m *fakeMedia) {
		m.openErrs = map[string]error{"2.wav": slow, "3.wav": &decoder.Error{Kind: decoder.KindCorrupt}, "4.wav": slow}
	})
	f.prepare("first look", readyRecheck)
	f.wantMediaCalls("first look", "open 2.wav at=0", "open 3.wav at=0", "open 4.wav at=0", "open 5.wav at=0")
	f.prepare("too early for a second look", readyRecheck)
	f.wantMediaCalls("too early for a second look")
	f.clock.Advance(readyRecheck)
	f.prepare("second look", 0)
	f.wantMediaCalls("second look", "open 2.wav at=0", "open 4.wav at=0")
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("the end", f.play(0))
	f.want("the end", "connected", 4, 0)
	var codes string
	if err := f.pool.QueryRow(t.Context(), `SELECT string_agg(coalesce(item_error, '-'), ' ' ORDER BY position) FROM queue_items`).Scan(&codes); err != nil || codes != "- unreadable corrupt unreadable -" {
		t.Errorf("stored item errors %q (%v)", codes, err)
	}

	g := newEndsFixture(t, d, d, d)
	g.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"2.wav": slow} })
	g.prepare("slow once", readyRecheck)
	third := g.opened()
	g.media.set(func(m *fakeMedia) { m.openErrs = nil })
	g.clock.Advance(readyRecheck)
	g.prepare("tried again", 0)
	if !third.closed.Load() {
		t.Error("the later item stays open although the earlier one is ready")
	}
	g.media.takeCalls()
	if err := g.end(nil); err != nil {
		t.Fatal(err)
	}
	g.want("the file that was slow once", "connected", 1, 0)
}

// Verifies: FR-AUDIO-017 (ADR 0165: with a busy decoder, or when no item
// opens, nothing is prepared and nothing is held against the items)
func TestPreparationWithoutVerdictWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second)
	for _, err := range []error{decoder.ErrBusy, &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}} {
		f.media.set(func(m *fakeMedia) { m.openErr = err })
		for range readyTries + 1 {
			f.prepare(err.Error(), readyRetry)
			f.clock.Advance(readyRetry)
		}
	}
	f.media.set(func(m *fakeMedia) { m.openErr = nil })
	f.media.takeCalls()
	f.control("next")
	f.wantMediaCalls("next", "hold "+f.s.ID, "open 2.wav at=0", f.play(0), "resume "+f.s.ID)
}

// Verifies: FR-AUDIO-014, FR-AUDIO-017 (ADR 0165: with shuffle and repeat
// all, the order of the next lap is drawn ahead once and is the one the end
// takes, so the item prepared is the one that plays)
func TestPreparedLapWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 4 * time.Second
	f := newEndsFixture(t, d, d, d, d)
	draws := 0
	f.app.shuffle = func(n int, swap func(i, j int)) { // another order at every draw
		draws++
		for i := range n - 1 {
			swap(i, (i+draws)%n)
		}
	}
	f.setRepeat("all")
	checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), 0, `{"op":"shuffle","enabled":true}`, f.bert), 200, "")
	for range 3 {
		if err := f.end(nil); err != nil {
			t.Fatal(err)
		}
	}
	f.media.takeCalls()
	f.prepare("last of the lap", 0)
	calls := f.media.takeCalls()
	f.prepare("again", 0)
	f.wantMediaCalls("again")
	if len(calls) != 1 {
		t.Fatalf("prepared %v, want one item", calls)
	}
	drawn := draws
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.wantMediaCalls("the new lap", f.play(0))
	if first := f.queueOf(f.s.ID)[0]; draws != drawn || !strings.Contains(first, strings.Fields(calls[0])[1]) {
		t.Errorf("the lap starts with %q after %d more draws, want the item of %q", first, draws-drawn, calls[0])
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: an item prepared long ago is opened anew
// shortly before the current one ends)
func TestPreparedItemRenewedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 7*time.Minute, 4*time.Second)
	f.prepare("at the start", 7*time.Minute-readyLead)
	old := f.opened()
	f.clock.Advance(7*time.Minute - readyLead)
	f.media.takeCalls()
	f.prepare("before the end", 0)
	f.wantMediaCalls("before the end", "open 2.wav at=0")
	if !old.closed.Load() {
		t.Error("the old decode is still open")
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165, ADR 0159: after a time in which the host
// was too slow for every file, the files that failed then are tried at the
// end of the song and play)
func TestPreparationAfterSlowHostWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 2 * time.Minute
	f := newEndsFixture(t, d, d, d)
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	f.media.set(func(m *fakeMedia) { m.openErr = slow })
	f.prepare("slow host", readyRetry)
	f.clock.Advance(readyRetry)
	f.media.set(func(m *fakeMedia) { m.openErr, m.openErrs = nil, map[string]error{"2.wav": slow} })
	f.prepare("the host recovers", readyRecheck)
	f.media.set(func(m *fakeMedia) { m.openErrs = nil })
	f.media.takeCalls()
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("the end", "connected", 1, 0)
}

// Verifies: FR-AUDIO-017 (ADR 0165, ADR 0159: an item found slow ahead is no
// reason to end the playback when the one after it is gone by then)
func TestSlowItemAheadEndsNothingWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 2 * time.Minute
	f := newEndsFixture(t, d, d, d)
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"2.wav": slow} })
	f.prepare("first look", readyRecheck)
	f.clock.Advance(readyRecheck)
	f.prepare("second look", d-readyRecheck-readyLead)
	if err := os.Remove(f.file(2)); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.transport("next", f.s.ID, f.incarnation(f.s.ID), f.bert), 503, "audio_engine_unavailable")
	f.want("next", "connected", 0, int(readyRecheck.Milliseconds()))
}

// Verifies: FR-AUDIO-017 (BUG-125, ADR 0165, ADR 0159: two stuck files behind a
// song that ends before they were tried twice only delay the change of song:
// the preparation goes on while the end is tried again)
func TestStuckFilesBehindAShortSongWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := 4 * time.Second
	f := newEndsFixture(t, d, d, d, d)
	slow := &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true}
	f.media.set(func(m *fakeMedia) { m.openErrs = map[string]error{"2.wav": slow, "3.wav": slow} })
	f.prepare("first look", readyRecheck)
	f.clock.Advance(d)
	if err := f.end(nil); err == nil {
		t.Fatal("the end went on over two files tried once")
	}
	f.want("the end that came too early", "connected", 0, int(d.Milliseconds()))
	f.clock.Advance(readyRecheck)
	f.prepare("second look", 0)
	if err := f.end(nil); err != nil {
		t.Fatal(err)
	}
	f.want("the end tried again", "connected", 3, 0)
}

// Verifies: FR-AUDIO-017 (ADR 0165: the job prepares the next item after a
// start, a change of song and a change of the queue without being asked, and
// a stop closes what it holds)
func TestPreparationsRunWithPostgreSQL(t *testing.T) {
	t.Parallel()
	job := playback.NewPreparations(10 * time.Millisecond)
	f := newEndsFixtureWith(t, func(f *endsFixture) {
		f.app.next = job
		job.Bind(f.app.prepareNext, f.app.ready.drop)
		ctx, cancel := context.WithCancel(t.Context())
		ran := make(chan struct{})
		go func() { defer close(ran); job.Run(ctx, discard()) }()
		t.Cleanup(func() { cancel(); <-ran })
	}, time.Minute, time.Minute, time.Minute, time.Minute)
	lib := sessionUUID(t, f.lib)
	prepared := func(what string, i int) {
		t.Helper()
		waitFor(t, what, func() bool {
			return f.app.ready.ready(f.sid, itemKey{library: lib, ref: itemIDOf("album/" + strconv.Itoa(i) + ".wav")})
		})
	}
	prepared("the second item after the start", 2)
	f.control("next")
	prepared("the third item after next", 3)
	checkAnswer(t, f.editQueue(f.s.ID, f.incarnation(f.s.ID), 0, removeEdit(2), f.bert), 200, "")
	prepared("the fourth item after the edit", 4)
	checkAnswer(t, f.stop(f.s.ID, "", f.bert), 200, "")
	waitFor(t, "every prepared decode closed after the stop", func() (closed bool) {
		f.media.set(func(m *fakeMedia) { closed = m.streams[len(m.streams)-1].closed.Load() })
		return closed
	})
}
