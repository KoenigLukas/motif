//go:build integration

package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// The pairing attempts of a Bluetooth session through the Client API events
// and the App API view (FR-AUDIO-002, IR-PLAY-003, D-194).

func pairingRequest(f *authorityFixture, speaker pgtype.UUID, session string, attempt uuid.UUID, agoMs string) {
	f.t.Helper()
	checkAnswer(f.t, f.event(speaker, session, 1, "bluetooth_pairing_requested", uuid.NewString(),
		`,"detectedAgoMs":`+agoMs+`,"pairing":{"attemptId":"`+attempt.String()+`","comparisonCode":"123456"}`), 204, "")
}

func pairingEnd(f *authorityFixture, speaker pgtype.UUID, session string, attempt uuid.UUID, outcome string) {
	f.t.Helper()
	checkAnswer(f.t, f.event(speaker, session, 1, "bluetooth_pairing_ended", uuid.NewString(),
		`,"pairingOutcome":{"attemptId":"`+attempt.String()+`","outcome":"`+outcome+`"}`), 204, "")
}

// viewStatus is the starter's view of bluetoothPairing: its status and
// attempt ID, empty when there is none.
func (f *authorityFixture) viewStatus(session string) (status, attempt string) {
	f.t.Helper()
	bp, _ := readJSON(f.t, f.sessionGet(session, f.admin))["bluetoothPairing"].(map[string]any)
	if bp == nil {
		return "", ""
	}
	status, _ = bp["status"].(string)
	attempt, _ = bp["attemptId"].(string)
	return status, attempt
}

// Verifies: FR-AUDIO-002 (an attempt lasts 30 seconds from the node's
// detection and never past the source deadline; a newer request replaces it
// and an answer to the replaced or expired one is 409 pairing_attempt_expired,
// one never reported 404; the status follows the node's outcome events),
// IR-PLAY-003 (the source connecting ends pairing), D-194
func TestPairingAttemptsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	s := decodeStarted(t, f.start("speaker", deck, f.admin))
	sid := uuid.MustParse(s.ID)
	var pgSid pgtype.UUID
	_ = pgSid.Scan(s.ID)
	inc := f.incarnation(s.ID)
	received(f.adminSub)

	// Validation: the outcome belongs to bluetooth_pairing_ended only.
	wantError(t, f.event(deck, s.ID, 1, "bluetooth_pairing_ended", uuid.NewString(), ""), 400, errcode.ValidationFailed)
	wantError(t, f.event(deck, s.ID, 1, "source_connected", uuid.NewString(),
		`,"pairingOutcome":{"attemptId":"`+uuid.NewString()+`","outcome":"paired"}`), 400, errcode.ValidationFailed)
	wantError(t, f.event(deck, s.ID, 1, "bluetooth_pairing_requested", uuid.NewString(),
		`,"pairing":{"attemptId":"`+uuid.NewString()+`","comparisonCode":"123456"},"pairingOutcome":{"attemptId":"`+uuid.NewString()+`","outcome":"failed"}`), 400, errcode.ValidationFailed)
	expect(t, "anna", f.adminSub)

	// An attempt detected longer ago than its 30 seconds is not recorded.
	old := uuid.New()
	pairingRequest(f, deck, s.ID, old, "31000")
	if st, _ := f.viewStatus(s.ID); st != "" {
		t.Errorf("an attempt already over is shown: %q", st)
	}
	checkAnswer(t, f.answerPairing(s.ID, old, inc, true, f.admin), 404, errcode.NotFound)

	// A request: awaiting the answer, 30 seconds from detection.
	a := uuid.New()
	pairingRequest(f, deck, s.ID, a, "5000")
	if st, id := f.viewStatus(s.ID); st != "awaiting_answer" || id != a.String() {
		t.Fatalf("view = %q %q, want awaiting_answer", st, id)
	}
	if p, _ := f.app.sessions.Pairing(sid, f.clock.Now()); !p.ExpiresAt.Equal(f.clock.Now().Add(25 * time.Second)) {
		t.Errorf("expiresAt = %v, want 25 s from now", p.ExpiresAt)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgSid))

	// A newer request replaces it: the replaced one is over (409), an
	// attempt never reported is 404, no node call is made for either.
	b := uuid.New()
	pairingRequest(f, deck, s.ID, b, "0")
	checkAnswer(t, f.answerPairing(s.ID, a, inc, true, f.admin), 409, errcode.PairingAttemptExpired)
	checkAnswer(t, f.answerPairing(s.ID, uuid.New(), inc, true, f.admin), 404, errcode.NotFound)
	if st, id := f.viewStatus(s.ID); st != "awaiting_answer" || id != b.String() {
		t.Errorf("view after the newer request = %q %q", st, id)
	}
	received(f.adminSub)

	// The outcomes of the node: an unknown attempt and the replaced one are
	// acknowledged without effect; a repeated event ID is idempotent.
	pairingEnd(f, deck, s.ID, uuid.New(), "failed")
	pairingEnd(f, deck, s.ID, a, "failed")
	expect(t, "anna", f.adminSub)
	if st, _ := f.viewStatus(s.ID); st != "awaiting_answer" {
		t.Errorf("an unknown outcome changed the status to %q", st)
	}
	repeat := uuid.NewString()
	body := `,"pairingOutcome":{"attemptId":"` + b.String() + `","outcome":"failed"}`
	checkAnswer(t, f.event(deck, s.ID, 1, "bluetooth_pairing_ended", repeat, body), 204, "")
	checkAnswer(t, f.event(deck, s.ID, 1, "bluetooth_pairing_ended", repeat, body), 204, "")
	if st, id := f.viewStatus(s.ID); st != "failed" || id != b.String() {
		t.Errorf("view after failed = %q %q, want failed", st, id)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgSid)) // once

	// A failed attempt is not answerable; a newer one starts again, and the
	// node's paired outcome shows accepted (even after the 30 seconds) until
	// the source connects, which ends pairing.
	checkAnswer(t, f.answerPairing(s.ID, b, inc, true, f.admin), 409, errcode.PairingAttemptExpired)
	c := uuid.New()
	pairingRequest(f, deck, s.ID, c, "0")
	pairingEnd(f, deck, s.ID, c, "paired")
	f.clock.Advance(40 * time.Second)
	if st, id := f.viewStatus(s.ID); st != "accepted" || id != c.String() {
		t.Errorf("view after paired = %q %q, want accepted", st, id)
	}
	received(f.adminSub)
	checkAnswer(t, f.event(deck, s.ID, 1, "source_connected", uuid.NewString(), ""), 204, "")
	if st, _ := f.viewStatus(s.ID); st != "" {
		t.Errorf("view after source_connected = %q, want none", st)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgSid))
	checkAnswer(t, f.answerPairing(s.ID, c, inc, true, f.admin), 409, errcode.SessionNotActive)
}

// Verifies: FR-AUDIO-002 (BUG-094: a phone that asks to pair while the start
// still prepares the nodes is not lost: the starter sees the attempt once the
// session waits for its phone, for 30 seconds from its detection, and can
// answer it)
func TestPairingRequestedWhileStartingWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	node := f.nodes[deck]
	attempt := uuid.New()
	var lifecycle string
	node.mu.Lock()
	node.prepareFault = func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b struct {
			Session struct {
				SessionID string `json:"sessionId"`
			} `json:"session"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Error(err)
		}
		lifecycle = f.state(b.Session.SessionID).lifecycle
		pairingRequest(f, deck, b.Session.SessionID, attempt, "2000")
		r.Body = io.NopCloser(bytes.NewReader(raw))
		node.prepare(w, r)
	}
	node.mu.Unlock()

	s := decodeStarted(t, f.start("speaker", deck, f.admin))
	if lifecycle != "starting" {
		t.Fatalf("the phone asked while the session was %q, want starting", lifecycle)
	}
	if st, id := f.viewStatus(s.ID); st != "awaiting_answer" || id != attempt.String() {
		t.Fatalf("view after the start = %q %q, want the attempt awaiting its answer", st, id)
	}
	if p, _ := f.app.sessions.Pairing(uuid.MustParse(s.ID), f.clock.Now()); !p.ExpiresAt.Equal(f.clock.Now().Add(28 * time.Second)) {
		t.Errorf("expiresAt = %v, want 28 s from now", p.ExpiresAt)
	}
	f.clock.Advance(28 * time.Second)
	checkAnswer(t, f.answerPairing(s.ID, attempt, f.incarnation(s.ID), true, f.admin), 409, errcode.PairingAttemptExpired)
}
