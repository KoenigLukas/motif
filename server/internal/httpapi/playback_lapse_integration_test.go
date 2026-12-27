//go:build integration

package httpapi

import (
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The authority-lapse job (ADR 0078 point 1) against real PostgreSQL, on the
// authority fixture of client_playback_integration_test.go.

const testLapseTick = time.Second

func (f *authorityFixture) lapses(onLapse func(sessionID, speakerID uuid.UUID)) *playback.Lapses {
	return jobs.NewPlaybackLapse(jobs.LapseOptions{
		Pool: f.pool, RuntimeID: f.app.runtimeID, PlaybackSessions: f.app.sessions,
		Playback: config.Playback{AuthorityValidity: config.Duration(testValidity)},
		Events:   f.app.events, Deadlines: f.deadlines, Tick: testLapseTick, Now: f.clock.Now, OnLapse: onLapse, Logger: discard(),
	})
}

// Verifies: BUG-001 and NFR-AUDIO-006 (a member whose node stopped renewing
// leaves playing within the validity plus one tick, published as a
// playbackSession change; a renewing member stays playing), FR-PLAY-011 (a
// receiver's lapse keeps the session and its source deadline; the capture
// node's lapse ends the session), FR-PLAY-012 (the member plays again with
// its next grant); the stale-clear fence of ADR 0078 point 4 is in
// TestRejoinStaleClearWithPostgreSQL
func TestAuthorityLapseWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	party := f.rdb.speakerGroup("Party", deck, grill)
	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	sid := uuid.MustParse(s.ID)
	capture := f.capture(s.ID)
	receiver := grill
	if capture == grill {
		receiver = deck
	}
	var hooked []uuid.UUID
	l := f.lapses(func(session, speaker uuid.UUID) {
		if session == sid {
			hooked = append(hooked, speaker)
		}
	})
	ctx := t.Context()
	f.granted(f.renew(capture, s.ID, f.runtime()))
	f.granted(f.renew(receiver, s.ID, f.runtime()))
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	wait := f.state(s.ID)
	received(f.adminSub)
	f.clock.Advance(2 * time.Second)

	// The capture node renews every 5 s, the receiver no more. Up to the
	// validity plus one tick after its grant the receiver still plays.
	for elapsed := 2 * time.Second; elapsed < testValidity+testLapseTick; elapsed += testLapseTick {
		f.clock.Advance(testLapseTick)
		if (elapsed+testLapseTick)%(5*time.Second) == 0 {
			f.granted(f.renew(capture, s.ID, f.runtime()))
		}
		if err := l.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		if st := f.state(s.ID); st.members[receiver] != "playing" {
			t.Fatalf("the receiver lapsed %v after its grant", elapsed+testLapseTick)
		}
	}
	received(f.adminSub)
	f.clock.Advance(testLapseTick)
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	st := f.state(s.ID)
	if st.members[receiver] != "recovering" || st.members[capture] != "playing" || st.lifecycle != "active" ||
		st.source != wait.source || st.deadline == nil || !st.deadline.Equal(*wait.deadline) {
		t.Fatalf("after the receiver's lapse: %+v (before %+v)", st, wait)
	}
	if got := received(f.adminSub); len(got) == 0 {
		t.Error("no playbackSession change was published for the lapse")
	}
	if len(hooked) != 1 || hooked[0] != store.UUIDOf(receiver) {
		t.Errorf("lapse hook calls = %v, want the receiver once", hooked)
	}

	// Its node renews again: playing (the renewal path, FR-PLAY-012).
	f.online(receiver)
	f.granted(f.renew(receiver, s.ID, f.runtime()))
	if st = f.state(s.ID); st.members[receiver] != "playing" {
		t.Fatalf("the renewing member is %s", st.members[receiver])
	}

	// A local_session_cleared detected after its latest grant still counts.
	f.clock.Advance(3 * time.Second)
	checkAnswer(t, f.event(receiver, s.ID, f.state(s.ID).incarnation, "local_session_cleared", uuid.NewString(), `,"detectedAgoMs":1000`), 204, "")
	if st = f.state(s.ID); st.members[receiver] != "recovering" {
		t.Fatalf("a current local_session_cleared left the receiver %s", st.members[receiver])
	}

	// The capture node stops renewing: its lapse ends the session.
	f.clock.Advance(testValidity + 2*testLapseTick)
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if st = f.state(s.ID); st.members[capture] != "recovering" || st.source != "source_error" || st.deadline == nil || st.deadline.After(f.clock.Now()) {
		t.Fatalf("after the capture node's lapse: %+v", st)
	}
	f.deadlines.Pass(ctx, f.clock.Now, discard())
	f.waitGone(s.ID)
	if err := l.Pass(ctx); err != nil {
		t.Errorf("a pass after the end: %v", err)
	}
	if f.app.sessions.Len() != 0 {
		t.Error("the lapse job recreated registry state of an ended session")
	}
}

// Verifies: FR-PLAY-012 (an output_fault member is never lapsed; a starting
// member that never got authority lapses), FR-PLAY-011 (lapsed receivers
// never count as offline: the session is not ended though no receiver
// plays; only the capture node keeps playing),
// NFR-AUDIO-006 (a stopping session is untouched)
func TestAuthorityLapseRulesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	shed := f.speaker("Shed", pgtype.UUID{})
	party := f.rdb.speakerGroup("Party", deck, grill, shed)
	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	capture := f.capture(s.ID)
	var receivers []pgtype.UUID
	for _, id := range []pgtype.UUID{deck, grill, shed} {
		if id != capture {
			receivers = append(receivers, id)
		}
	}
	faulted, starting := receivers[0], receivers[1]
	l := f.lapses(nil) // a nil hook is safe
	ctx := t.Context()
	f.granted(f.renew(capture, s.ID, f.runtime()))
	checkAnswer(t, f.event(faulted, s.ID, 1, "output_fault", uuid.NewString(), ""), 204, "")
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	wait := f.state(s.ID)
	if wait.members[starting] != "starting" || wait.members[faulted] != "output_fault" {
		t.Fatalf("members before the lapse: %v", wait.members)
	}

	// The capture node keeps renewing; the others never renew.
	for range int((testValidity + 2*testLapseTick) / testLapseTick) {
		f.clock.Advance(testLapseTick)
		f.granted(f.renew(capture, s.ID, f.runtime()))
		if err := l.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	st := f.state(s.ID)
	if st.members[starting] != "recovering" || st.members[faulted] != "output_fault" || st.members[capture] != "playing" ||
		st.lifecycle != "active" || st.deadline == nil || !st.deadline.Equal(*wait.deadline) {
		t.Fatalf("after the lapse: %+v (before %+v)", st, wait)
	}

	// A stop the capture node refuses leaves the session stopping: no member
	// of it lapses any more, though none renews.
	f.nodes[capture].failStop(refuse(500, "cleanup_failed"))
	decodeStop(t, f.stop(s.ID, "", f.admin))
	lc, before := f.retained(s.ID)
	if lc != "stopping" {
		t.Fatalf("lifecycle after a refused stop = %s", lc)
	}
	f.clock.Advance(time.Minute)
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if lc2, after := f.retained(s.ID); lc2 != "stopping" || !maps.Equal(after, before) {
		t.Errorf("the lapse job changed a stopping session: %s %v (before %v)", lc2, after, before)
	}
}

// Verifies: FR-PLAY-013 and NFR-AUDIO-006 (a speaker taken out and added again
// does not lapse for its earlier membership, whether that happens between two
// passes or while one waits for the session)
func TestAuthorityLapseOfReaddedMemberWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck, grill := f.speaker("Deck", pgtype.UUID{}), f.speaker("Grill", pgtype.UUID{})
	s := decodeStarted(t, f.start("speakerGroup", f.rdb.speakerGroup("Party", deck, grill), f.admin))
	capture, receiver := f.capture(s.ID), grill
	if capture == grill {
		receiver = deck
	}
	l := f.lapses(nil)
	pass := func() {
		t.Helper()
		if err := l.Pass(t.Context()); err != nil {
			t.Error(err)
		}
	}
	overdue := func() { // only the capture node renews
		f.clock.Advance(testValidity + 2*testLapseTick)
		f.granted(f.renew(capture, s.ID, f.runtime()))
	}
	f.granted(f.renew(capture, s.ID, f.runtime()))
	pass()
	overdue()
	f.putMember(s.ID, receiver)
	pass()
	if st := f.state(s.ID).members[receiver]; st != "starting" {
		t.Fatalf("added again between two passes the member is %s", st)
	}

	overdue()
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM playback_sessions WHERE id = $1 FOR UPDATE`, s.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); pass() }()
	f.waitForLockWait()
	if _, err := tx.Exec(t.Context(), `UPDATE session_members SET joined_at = joined_at + interval '1 minute' WHERE speaker_id = $1`, receiver); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-done
	if st := f.state(s.ID).members[receiver]; st != "starting" {
		t.Errorf("added again while the pass waited the member is %s", st)
	}
}
