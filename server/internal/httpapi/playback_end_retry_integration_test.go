//go:build integration

package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The retry of a normal ending whose database work failed after the session
// was recorded stopping (BUG-008), against real PostgreSQL.

// endRetries binds the app's end-retry job.
func (f *startFixture) endRetries() *playback.EndRetries {
	r := playback.NewEndRetries()
	r.Bind(f.app.retryEnd)
	f.app.endRetries = r
	return r
}

// runEndRetries runs the end-retry job r until the test ends.
func (f *startFixture) runEndRetries(r *playback.EndRetries) {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx, discard()) }()
	f.t.Cleanup(func() { stop(); <-done })
}

// failEndOnce makes the next delete of a playback session fail, once: the
// sequence counts outside the failing transaction, so the next delete
// passes. The end's step 3 is that delete, after the members were asked to
// stop.
func (f *startFixture) failEndOnce() {
	f.t.Helper()
	f.rdb.exec(`CREATE SEQUENCE end_fault`)
	f.rdb.exec(`CREATE FUNCTION fail_end_once() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF nextval('end_fault') = 1 THEN RAISE EXCEPTION 'end refused once by the test'; END IF; RETURN OLD; END $$`)
	f.rdb.exec(`CREATE TRIGGER fail_end_once BEFORE DELETE ON playback_sessions FOR EACH ROW EXECUTE FUNCTION fail_end_once()`)
}

// wantEndedAndReleased waits a few seconds for the session to be gone, also
// from the registry and from r, and speaker to hold no reservation any more.
func (f *startFixture) wantEndedAndReleased(r *playback.EndRetries, session string, speaker pgtype.UUID) {
	f.t.Helper()
	if lifecycle, _ := f.retained(session); lifecycle != "stopping" {
		f.t.Fatalf("after the failed ending the session is %s, want stopping", lifecycle)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var sessions, members int
		if err := f.pool.QueryRow(f.t.Context(), `SELECT (SELECT count(*) FROM playback_sessions WHERE id = $1),
			(SELECT count(*) FROM session_members WHERE speaker_id = $2)`, session, speaker).Scan(&sessions, &members); err != nil {
			f.t.Fatal(err)
		}
		// The registry and the job forget the session only after the commit
		// that the query sees (BUG-179).
		retries, registered := r.Len(), f.app.sessions.Len()
		if sessions == 0 && members == 0 && retries == 0 && registered == 0 {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("not ended within 5 s: %d sessions, %d reservations of the speaker, %d to retry, %d in the registry",
				sessions, members, retries, registered)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Verifies: FR-AUDIO-017, FR-PLAY-002, BUG-008 (the last file's natural end
// whose database work fails once after the session went stopping is tried
// again until the session ended and its speaker is released)
func TestNaturalEndRetriedAfterStoreFailureWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second)
	r := f.endRetries()
	f.failEndOnce()
	if err := f.end(nil); err == nil {
		t.Fatal("the natural end did not fail")
	}
	f.runEndRetries(r)
	f.wantEndedAndReleased(r, f.s.ID, f.deck)
}

// refusedStop starts a session on a speaker that then refuses its cleanup,
// so the session stays stopping with the speaker reserved.
func (f *authorityFixture) refusedStop() (session string, incarnation int, deck pgtype.UUID) {
	f.t.Helper()
	deck = f.speaker("Deck", pgtype.UUID{})
	s := decodeStarted(f.t, f.start("speaker", deck, f.admin))
	incarnation = f.granted(f.renew(deck, s.ID, f.runtime())).Incarnation
	f.nodes[deck].failStop(refuse(500, "cleanup_failed"))
	wantResults(f.t, decodeStop(f.t, f.stop(s.ID, "", f.admin)), map[pgtype.UUID]string{deck: "refused"})
	return s.ID, incarnation, deck
}

// Verifies: FR-PLAY-002 (a speaker that refused its cleanup and later reports
// that it cleared is asked again, which ends the session and frees it),
// BUG-088
func TestRefusedStopEndsAfterLateClearWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	session, incarnation, deck := f.refusedStop()
	// Another event of the stopping session changes nothing.
	checkAnswer(t, f.event(deck, session, incarnation, "output_fault", uuid.NewString(), ""), 409, errcode.SessionNotActive)
	if f.retries.Len() != 0 {
		t.Error("an output fault asked for another stop")
	}
	checkAnswer(t, f.event(deck, session, incarnation, "local_session_cleared", uuid.NewString(), ""), 409, errcode.SessionNotActive)
	if f.retries.Len() != 1 {
		t.Fatalf("%d sessions to end again, want 1", f.retries.Len())
	}
	f.runEndRetries(f.retries)
	f.wantEndedAndReleased(f.retries, session, deck)
}

// Verifies: FR-PLAY-002, FR-PLAY-011 (a late clear of a session of an earlier
// server run, kept because its speaker refused, ends it too), BUG-088
func TestLateClearOfEarlierRuntimeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	session, incarnation, deck := f.refusedStop()
	before := f.app.runtimeID
	f.rdb.exec(`UPDATE playback_sessions SET runtime_id = uuidv7() WHERE id = $1`, session)
	if err := f.pool.QueryRow(t.Context(), `SELECT runtime_id FROM playback_sessions WHERE id = $1`, session).Scan(&f.app.runtimeID); err != nil {
		t.Fatal(err)
	}
	resp := f.event(deck, session, incarnation, "local_session_cleared", uuid.NewString(), "")
	f.app.runtimeID = before
	checkAnswer(t, resp, 409, errcode.SessionNotActive)
	f.runEndRetries(f.retries)
	f.wantEndedAndReleased(f.retries, session, deck)
}

// Verifies: FR-PLAY-002 (a speaker that refused its cleanup and comes back,
// for example after a restart, is asked again), BUG-088
func TestReturningSpeakerCompletesRefusedStopWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	session, _, deck := f.refusedStop()
	id := uuid.UUID(deck.Bytes)
	node := &fakeReconcileCaller{status: nodeapi.NodeStatus{SpeakerId: &id, Paired: true, Volume: 40}}
	rec := jobs.NewNodeReconciler(jobs.ReconcileOptions{Pool: f.pool, Caller: node, Events: f.app.events, EndRetries: f.retries, Logger: discard()})
	rec.ReconcileNow(t.Context(), id)
	if f.retries.Len() != 1 {
		t.Fatalf("%d sessions to end again, want 1", f.retries.Len())
	}
	f.runEndRetries(f.retries)
	f.wantEndedAndReleased(f.retries, session, deck)
	rec.ReconcileNow(t.Context(), id)
	if f.retries.Len() != 0 {
		t.Error("a free speaker asked for another stop")
	}
}
