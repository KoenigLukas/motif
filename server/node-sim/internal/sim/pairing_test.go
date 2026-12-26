package sim

import (
	"testing"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Verifies: FR-AUDIO-002 (an answered, ended or replaced attempt answers 409; one never reported 404)
func TestPairingAttemptLifecycle(t *testing.T) {
	n, f, call := captureNode(t, 3000, 300)
	emit := func(id string) {
		t.Helper()
		if r, err := n.EmitEvent(simclient.Event{Type: "bluetooth_pairing_requested", AttemptID: id}); err != nil || r.Status != 204 {
			t.Fatalf("emit: %+v %v", r, err)
		}
	}
	answer := func(id, accept string) apiResp {
		return call(pairingPath(sidA, id), answerBody(sidA, rtA, 7, accept))
	}
	const attemptC = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a33"

	// Never reported: 404.
	if r := answer(attemptA, "true"); r.status != 404 || r.errCode() != "not_found" {
		t.Fatalf("never reported: %d %s", r.status, r.raw)
	}
	// A newer attempt replaces the pending one: the old answers 409, the new one is answerable.
	emit(attemptA)
	emit(attemptB)
	if r := answer(attemptA, "true"); r.status != 409 || r.errCode() != "pairing_attempt_expired" {
		t.Fatalf("replaced: %d %s", r.status, r.raw)
	}
	if pa := n.State().LocalSession.PendingPairing; pa == nil || pa.AttemptID != attemptB || pa.Result != "" {
		t.Fatalf("pending: %+v", pa)
	}
	if r := answer(attemptB, "true"); r.status != 200 || r.body["result"] != "accepted" {
		t.Fatalf("accept: %d %s", r.status, r.raw)
	}
	// The sim sends no outcome by itself.
	for _, ev := range f.eventsSeen() {
		if ev["type"] != "bluetooth_pairing_requested" {
			t.Fatalf("the sim sent %v by itself", ev["type"])
		}
	}
	// Answered: 409; and the replaced one stays 409 (not 404).
	if r := answer(attemptB, "false"); r.status != 409 {
		t.Fatalf("answered twice: %d %s", r.status, r.raw)
	}
	if r := answer(attemptA, "false"); r.status != 409 {
		t.Fatalf("replaced, again: %d %s", r.status, r.raw)
	}
	// Decline of a pending attempt.
	emit(attemptC)
	if r := answer(attemptC, "false"); r.status != 200 || r.body["result"] != "declined" {
		t.Fatalf("decline: %d %s", r.status, r.raw)
	}
	// Resending the same attempt does not reopen it.
	emit(attemptC)
	if r := answer(attemptC, "true"); r.status != 409 {
		t.Fatalf("resent attempt reopened: %d %s", r.status, r.raw)
	}
}
