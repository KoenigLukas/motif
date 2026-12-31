//go:build integration

package httpapi

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Verifies: FR-PLAY-002 (a sleep timer lets the speakers get quieter without
// a change of the levels shown, and ends the session, also when the first try fails), FR-PLAY-007, BUG-008
func TestSleepTimerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.caraID, deck, false)
	v := f.volumeNodes(deck)
	s := decodeStarted(t, f.start("room", patio, f.bert))
	id := uuid.MustParse(s.ID)
	set := func(body string, d device, status int, code errcode.Code) {
		t.Helper()
		checkAnswer(t, f.send("PUT", "/playback/sessions/"+s.ID+"/sleep", body, d), status, code)
	}
	set(`{"minutes":30}`, f.cara, 404, errcode.NotFound) // Use on a member only
	set(`{"minutes":30}`, f.bert, 200, "")
	var view struct{ SleepAt *time.Time }
	f.read("/playback/sessions/"+s.ID, f.bert, &view)
	if view.SleepAt == nil {
		t.Fatal("the session does not tell its sleep timer")
	}
	set(`{"minutes":null}`, f.bert, 200, "")
	view.SleepAt = nil
	f.read("/playback/sessions/"+s.ID, f.bert, &view)
	if view.SleepAt != nil {
		t.Fatal("the timer taken away is still told")
	}

	v.take(deck)
	master, before := f.storedLevels(s.ID)
	f.app.quieten(t.Context(), id, 1, 4)
	if calls := v.take(deck); len(calls) != 1 || calls[0].Volume >= before[deck.String()]*master/100 || calls[0].Volume == 0 {
		t.Errorf("a quarter of %d at master %d: %+v", before[deck.String()], master, calls)
	}
	if m, after := f.storedLevels(s.ID); m != master || after[deck.String()] != before[deck.String()] {
		t.Errorf("the stored levels changed: %d %v", m, after)
	}

	// A timer taken away at the last moment ends nothing; an end that fails
	// half-way is finished, so the speakers are free again.
	r := f.endRetries()
	f.app.endAsleep(t.Context(), id, func() bool { return false })
	if lifecycle, _ := f.retained(s.ID); lifecycle != "active" {
		t.Fatalf("after a timer that was taken away the session is %s", lifecycle)
	}
	f.failEndOnce()
	f.app.endAsleep(t.Context(), id, func() bool { return true })
	f.runEndRetries(r)
	f.wantEndedAndReleased(r, s.ID, deck)
}
