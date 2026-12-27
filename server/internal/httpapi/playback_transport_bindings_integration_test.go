//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// FEAT-026: resume re-reads a duration left unknown, Next bound to the queue
// revision (D-230), and a failed transport commit judged by the outcome of
// its own transaction, against real PostgreSQL.

// nextBound sends nextQueueItem bound to incarnation and queue revision.
func (f *startFixture) nextBound(sessionID string, incarnation, revision int, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/next",
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"queueRevision":`+strconv.Itoa(revision)+`}`, stateChanging(access(d.access)))
}

// wantStaleRevision checks a 409 stale_queue_revision naming current.
func wantStaleRevision(t *testing.T, name string, resp *http.Response, current int) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string
			Details struct{ CurrentQueueRevision *int }
		}
	}
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("%s: status %d, want 409", name, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Code != string(errcode.StaleQueueRevision) ||
		e.Error.Details.CurrentQueueRevision == nil || *e.Error.Details.CurrentQueueRevision != current {
		t.Errorf("%s: answer = %+v %v, want stale_queue_revision with %d", name, e, err, current)
	}
}

// Verifies: FR-AUDIO-022 (a resume stores the duration its open read when
// the stored one is not known, and keeps the position within it; a file
// whose duration cannot be read stays null), FR-AUDIO-017 (resume at the
// retained position), IR-AUDIO-003 (playbackSession changed)
func TestResumeReadsAnUnknownDurationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, dir := f.fileRoomSession("a.wav", "b.wav")
	write(t, filepath.Join(dir, "album", "a.wav"), wavOf(5*time.Second))
	sid := sessionUUID(t, s.ID)
	unknown := func() int {
		return f.count(`SELECT count(*) FROM playback_sessions WHERE id = $1 AND media_duration_ms IS NULL`, s.ID)
	}

	// Paused at 2 s with the duration not known (the first open was slow).
	f.clock.Advance(2 * time.Second)
	p := decodeTransport(t, f.transport("pause", s.ID, f.incarnation(s.ID), f.bert))
	f.rdb.exec(`UPDATE playback_sessions SET media_duration_ms = NULL WHERE id = $1`, s.ID)
	received(f.bertSub)
	r := decodeTransport(t, f.transport("resume", s.ID, p.Incarnation, f.bert))
	wantPosition(t, "resumed", r, "connected", 0, "a.wav", 2000)
	wantDuration(t, "resumed", r, 5000)
	if d := f.count(`SELECT media_duration_ms FROM playback_sessions WHERE id = $1`, s.ID); d != 5000 {
		t.Errorf("stored duration = %d, want 5000", d)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))

	// A retained position above the duration read is kept within it.
	p = decodeTransport(t, f.transport("pause", s.ID, r.Incarnation, f.bert))
	f.rdb.exec(`UPDATE playback_sessions SET media_duration_ms = NULL, media_position_ms = 9000 WHERE id = $1`, s.ID)
	r = decodeTransport(t, f.transport("resume", s.ID, p.Incarnation, f.bert))
	wantPosition(t, "clamped", r, "connected", 0, "a.wav", 5000)
	wantDuration(t, "clamped", r, 5000)

	// A file whose duration cannot be read stays null.
	n := f.step("next", s.ID)
	wantDuration(t, "b.wav", n, -1)
	p = decodeTransport(t, f.transport("pause", s.ID, n.Incarnation, f.bert))
	r = decodeTransport(t, f.transport("resume", s.ID, p.Incarnation, f.bert))
	wantPosition(t, "b.wav resumed", r, "connected", 1, "b.wav", 0)
	wantDuration(t, "b.wav resumed", r, -1)
	if unknown() != 1 {
		t.Error("the unknown duration was stored")
	}
}

// Verifies: IR-AUDIO-003 (a Next bound to an old queue revision answers 409
// stale_queue_revision with the current one and changes nothing; without a
// revision it is bound to the incarnation only), FR-AUDIO-017 (a Next sent
// before the caller saw its pending items removed does not end the session;
// one bound to the current revision does), NFR-PERM-001 (no Use: 404)
func TestNextBoundToQueueRevisionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, deck, _, _ := f.fileRoomSession("a.wav", "b.wav", "c.wav", "d.wav", "e.wav")

	// Without queueRevision: as before.
	wantPosition(t, "unbound next", f.step("next", s.ID), "connected", 1, "b.wav", 0)

	inc := f.incarnation(s.ID)
	checkAnswer(t, f.nextBound(s.ID, inc, 0, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.editQueue(s.ID, inc, 0, removeEdit(4), f.bert), 200, "")
	received(f.bertSub)
	wantStaleRevision(t, "old revision", f.nextBound(s.ID, inc, 0, f.bert), 1)
	got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	wantPosition(t, "after the refusal", got, "connected", 1, "b.wav", 0)
	if got.Incarnation != inc || got.File.QueueRevision != 1 || len(f.queueOf(s.ID)) != 4 {
		t.Errorf("refused next changed the session: incarnation %d, revision %d, queue %v", got.Incarnation, got.File.QueueRevision, f.queueOf(s.ID))
	}
	expect(t, "bert", f.bertSub)

	// Bound to the current revision, it advances.
	n := decodeTransport(t, f.nextBound(s.ID, inc, 1, f.bert))
	wantPosition(t, "bound next", n, "connected", 2, "c.wav", 0)

	// Every pending item removed: the old revision does not end the session.
	checkAnswer(t, f.editQueue(s.ID, n.Incarnation, 1, removeEdit(3), f.bert), 200, "")
	wantStaleRevision(t, "after removing all pending", f.nextBound(s.ID, n.Incarnation, 1, f.bert), 2)
	got = decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	if got.Lifecycle != "active" || got.Incarnation != n.Incarnation || f.sessionCount() != 1 || f.stopCalled(deck) {
		t.Errorf("the session ended on an old revision: %+v", got.sessionJSON)
	}

	// Bound to the revision the caller now saw, it ends the session.
	end := decodeTransport(t, f.nextBound(s.ID, n.Incarnation, 2, f.bert))
	if end.Lifecycle != "stopping" {
		t.Errorf("bound next at the last item: lifecycle %s", end.Lifecycle)
	}
}

// Verifies: IR-AUDIO-003 (a queue edit between two transactions of a bound
// Next answers stale_queue_revision instead of advancing again over the
// edited queue), FR-AUDIO-017
func TestNextBoundAcrossTransactionsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, dir := f.fileRoomSession("a.wav", "b.wav", "c.wav", "d.wav", "e.wav", "f.wav")
	for _, n := range []string{"b.wav", "c.wav", "d.wav"} { // the first transaction's cap
		write(t, filepath.Join(dir, "album", n), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	}
	inc := f.incarnation(s.ID)
	edited := 0
	f.app.betweenAdvanceTx = func() {
		edited = f.editQueue(s.ID, inc, 0, removeEdit(5), f.bert).StatusCode
	}
	resp := f.nextBound(s.ID, inc, 0, f.bert)
	f.app.betweenAdvanceTx = nil
	if edited != 200 {
		t.Fatalf("edit between the transactions: %d", edited)
	}
	wantStaleRevision(t, "edited between transactions", resp, 1)
	got := decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert))
	wantPosition(t, "after the refusal", got, "connected", 0, "a.wav", 0)
	if got.Incarnation != inc || got.File.LastItemError != nil {
		t.Errorf("refused next changed the session: %+v", got.sessionJSON)
	}
	f.media.mu.Lock()
	held := len(f.media.holds[uuid.UUID(sessionUUID(t, s.ID).Bytes)])
	f.media.mu.Unlock()
	if held != 0 {
		t.Errorf("holds left = %d", held)
	}
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003 (a transport change whose commit
// failed counts as stored only when its own transaction committed: another
// control that commits after the rollback does not make it stored, so the
// change is undone and not answered; a commit that stored counts, one still
// under way is waited for)
func TestTransportCommitJudgedByOutcomeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, _, _, _ := f.fileRoomSession("a.wav", "b.wav")
	inc := f.incarnation(s.ID)

	// The lookup itself, on the live session row: committed counts,
	// rolled back does not, a commit under way is waited for.
	t2 := lockedFile{id: sessionUUID(t, s.ID)}
	ctx := t.Context()
	xidOf := func() (int64, func(commit bool)) {
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		q := f.app.queries.WithTx(tx)
		if _, err := q.LockPlaybackSession(ctx, t2.id); err != nil {
			t.Fatal(err)
		}
		xid, err := q.CurrentTxID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return xid, func(commit bool) {
			if commit {
				err = tx.Commit(ctx)
			} else {
				err = tx.Rollback(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	xid, end := xidOf()
	end(true)
	if !f.app.transportStored(ctx, t2, xid) {
		t.Error("a committed transaction counts as not stored")
	}
	xid, end = xidOf()
	end(false)
	if f.app.transportStored(ctx, t2, xid) {
		t.Error("a rolled back transaction counts as stored")
	}
	// A commit still under way (the row lock held) is waited for.
	xid, end = xidOf()
	stored := make(chan bool, 1)
	go func() { stored <- f.app.transportStored(context.WithoutCancel(ctx), t2, xid) }()
	f.waitForLockWait()
	end(true)
	if !<-stored {
		t.Error("a commit under way counts as not stored")
	}
	// Verifies: FR-AUDIO-017, IR-AUDIO-003 (a known outcome answers at
	// once: a committed or rolled back transaction is judged while another
	// change holds the session row lock, without waiting for it)
	committedXid, end := xidOf()
	end(true)
	abortedXid, end := xidOf()
	end(false)
	_, holder := xidOf()
	start := time.Now()
	if !f.app.transportStored(ctx, t2, committedXid) {
		t.Error("a committed transaction counts as not stored while the row lock is held")
	}
	if f.app.transportStored(ctx, t2, abortedXid) {
		t.Error("a rolled back transaction counts as stored while the row lock is held")
	}
	if waited := time.Since(start); waited >= store.QueryTimeout/2 {
		t.Errorf("a known outcome waited %v for the row lock", waited)
	}
	holder(false)

	// The pause fails at its commit; the admin's repeat change, which
	// waited, commits the next incarnation before the lookup.
	f.rdb.exec(`CREATE FUNCTION refuse_pause() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.source_status = 'paused' THEN RAISE EXCEPTION 'pause refused at commit'; END IF;
	RETURN NULL;
END $$`)
	f.rdb.exec(`CREATE CONSTRAINT TRIGGER refuse_pause AFTER UPDATE ON playback_sessions
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_pause()`)
	repeated := 0
	f.app.afterFailedCommit = func() { repeated = f.repeat(s.ID, inc, "all", f.admin).StatusCode }
	f.media.takeCalls()
	resp := f.transport("pause", s.ID, inc, f.bert)
	f.app.afterFailedCommit = nil
	if repeated != 200 {
		t.Fatalf("repeat change before the lookup: %d", repeated)
	}
	if resp.StatusCode == http.StatusOK {
		t.Fatal("a pause that was rolled back was answered 200")
	}
	checkAnswer(t, resp, http.StatusInternalServerError, errcode.InternalError)
	if !slices.Contains(f.media.takeCalls(), "stop "+s.ID) {
		t.Error("the media of the change not stored was not undone (mediaLost)")
	}
	if n := f.count(`SELECT count(*) FROM playback_sessions WHERE id = $1 AND source_status = 'paused'`, s.ID); n != 0 {
		t.Error("the session is paused")
	}
	f.rdb.exec(`DROP TRIGGER refuse_pause ON playback_sessions`)
}
