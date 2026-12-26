package audio

import (
	"context"
	"testing"
)

// Verifies: ADR 0073 point 6, FR-AUDIO-017 (holds are owned: the clients go
// back to the session's stream only when the last hold is released, so a
// control that ends never moves back clients a pause or another control
// still holds), NFR-AUDIO-005
func TestOwnedHolds(t *testing.T) {
	m, f := started(t)
	ctx := context.Background()
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 50}})
	m.reconcile(ctx)
	f.takeCalls()

	a, err := m.Hold(ctx, "s1")
	if err != nil || a == 0 {
		t.Fatalf("Hold = %d, %v", a, err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" lobby")
	b, err := m.Hold(ctx, "s1")
	if err != nil || b == 0 || b == a {
		t.Fatalf("second Hold = %d, %v (first %d)", b, err, a)
	}
	f.takeCalls()

	// The first owner gives its hold back: the second still holds.
	if err := m.Resume(ctx, "s1", a); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f)
	if !m.Held("s1") || f.groupStream(clientA) != LobbyStream {
		t.Error("the clients left lobby while another hold remains")
	}
	// A reconcile keeps them in lobby too.
	m.reconcile(ctx)
	wantCalls(t, f)
	// Releasing a hold twice, or the zero hold, changes nothing.
	for _, id := range []HoldID{a, 0, 999} {
		if err := m.Resume(ctx, "s1", id); err != nil {
			t.Errorf("Resume(%d) = %v", id, err)
		}
	}
	wantCalls(t, f)
	if !m.Held("s1") {
		t.Fatal("a released hold released another")
	}

	// The last owner: back to the stream.
	if err := m.Resume(ctx, "s1", b); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" session-s1")
	if m.Held("s1") {
		t.Error("held after the last release")
	}

	// A hold of a session released meanwhile (a stop between two
	// transactions of an advance): releasing it is no error and calls nothing.
	c, err := m.Hold(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	if err := m.Resume(ctx, "s1", c); err != nil {
		t.Errorf("Resume after RemoveSession = %v", err)
	}
	wantCalls(t, f)
	if _, err := m.Hold(ctx, "s1"); err == nil {
		t.Error("Hold of a released session succeeded")
	}
}
