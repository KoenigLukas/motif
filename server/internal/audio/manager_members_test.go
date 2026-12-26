package audio

import (
	"context"
	"errors"
	"testing"
)

// playing is a started manager with session s1 whose speaker sp1 (clientA),
// and sp2 (clientB) when both, play on its stream.
func playing(t *testing.T, both bool) (*Manager, *fakeSnap) {
	t.Helper()
	m, f := started(t)
	members := map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 50}}
	f.connect(clientA)
	if both {
		members["sp2"] = Member{MediaClientID: clientB, VolumePercent: 60}
		f.connect(clientB)
	}
	addSession(t, m, "s1", members)
	m.reconcile(context.Background())
	f.takeCalls()
	return m, f
}

var secondSpeaker = map[string]Member{"sp2": {MediaClientID: clientB, VolumePercent: 60}}

// Verifies: FR-PLAY-013 (a removed speaker leaves the stream at once, the
// others play on; a removal that names the client of an earlier membership
// leaves the present one alone)
func TestRemoveMembers(t *testing.T) {
	m, f := playing(t, true)
	ctx := context.Background()
	for _, tc := range []struct{ session, speaker, client string }{{"nope", "sp1", clientA}, {"s1", "nobody", clientA}, {"s1", "sp2", foreign}} {
		if err := m.RemoveMembers(ctx, tc.session, map[string]string{tc.speaker: tc.client}); err != nil {
			t.Errorf("RemoveMembers(%v) = %v", tc, err)
		}
	}
	wantCalls(t, f)
	if !m.Admitted("s1", "sp2") {
		t.Error("a removal of another client took the member out")
	}
	if err := m.RemoveMembers(ctx, "s1", map[string]string{"sp2": clientB}); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientB+" lobby", "Server.DeleteClient "+clientB)
	// Its snapclient, still running, connects again and stays in lobby.
	f.connect(clientB)
	m.reconcile(ctx)
	wantCalls(t, f)
	if !m.Admitted("s1", "sp1") || m.Admitted("s1", "sp2") || f.groupStream(clientA) != "session-s1" || !f.hasStream("session-s1") {
		t.Error("the remaining member was disturbed or the removed one kept")
	}
}

// Verifies: FR-PLAY-013 (what snapserver missed is done by the reconcile; a
// speaker added again has a new media client ID, so its old client stays out)
func TestRemoveMembersEngineDown(t *testing.T) {
	m, f := playing(t, true)
	ctx := context.Background()
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if err := m.RemoveMembers(ctx, "s1", map[string]string{"sp2": clientB}); err == nil {
		t.Fatal("no error while snapserver is down")
	}
	if err := m.AddMembers("s1", map[string]Member{"sp2": {MediaClientID: foreign, VolumePercent: 20}}); err != nil {
		t.Fatal(err)
	}
	m.reconcile(ctx)
	f.mu.Lock()
	f.down = false
	f.mu.Unlock()
	f.takeCalls()
	m.reconcile(ctx)
	wantCalls(t, f, "Group.SetStream g-"+clientB+" lobby")
	if m.Admitted("s1", "sp2") {
		t.Error("the old client counts as the new one")
	}
	f.connect(foreign)
	m.reconcile(ctx)
	wantCalls(t, f, "Client.SetVolume "+foreign+" 20 false", "Group.SetStream g-"+foreign+" session-s1")
}

// Verifies: FR-PLAY-013, NFR-AUDIO-005 (a client that could not be moved off
// the stream keeps its record, so it is still moved later, also when a poll
// sees it disconnected)
func TestRemoveMembersMoveRefused(t *testing.T) {
	for _, tc := range []struct {
		name         string
		disconnected bool
		want         []string
	}{
		{"connected", false, []string{"Group.SetStream g-" + clientB + " lobby"}},
		{"looks disconnected", true, []string{"Group.SetStream g-" + clientB + " lobby", "Server.DeleteClient " + clientB}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f := playing(t, true)
			ctx := context.Background()
			f.mu.Lock()
			f.refuse = map[string]bool{"Group.SetStream": true}
			f.mu.Unlock()
			if err := m.RemoveMembers(ctx, "s1", map[string]string{"sp2": clientB}); err == nil {
				t.Fatal("no error for a refused move")
			}
			if !f.hasClient(clientB) {
				t.Fatal("record deleted while still on the stream")
			}
			f.mu.Lock()
			f.refuse = nil
			f.mu.Unlock()
			if tc.disconnected {
				f.disconnect(clientB)
			}
			f.takeCalls()
			m.reconcile(ctx)
			wantCalls(t, f, tc.want...)
		})
	}
}

// Verifies: FR-PLAY-013, NFR-AUDIO-006 (a speaker joins a playing session,
// volume first; the stream and the other member are left alone)
func TestAddMembers(t *testing.T) {
	m, f := playing(t, false)
	f.connect(clientB)
	if err := m.AddMembers("s1", secondSpeaker); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f)
	m.reconcile(context.Background())
	wantCalls(t, f, "Client.SetVolume "+clientB+" 60 false", "Group.SetStream g-"+clientB+" session-s1")
	if !m.Admitted("s1", "sp1") || !m.Admitted("s1", "sp2") {
		t.Error("not both admitted")
	}
}

// Verifies: FR-PLAY-013 (an add that lost the race against a release brings
// back neither the session nor its stream)
func TestAddMembersReleasedSession(t *testing.T) {
	m, f := playing(t, false)
	ctx := context.Background()
	if err := m.RemoveSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	if err := m.AddMembers("s1", secondSpeaker); !errors.Is(err, ErrUnknownSession) {
		t.Errorf("AddMembers = %v", err)
	}
	m.reconcile(ctx)
	wantCalls(t, f)
}

// Verifies: FR-PLAY-013, ADR 0073 point 6 (a speaker added to a held session
// waits in lobby until the last hold is released)
func TestAddMembersWhileHeld(t *testing.T) {
	m, f := playing(t, false)
	ctx := context.Background()
	var holds []HoldID
	for range 2 {
		h, err := m.Hold(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		holds = append(holds, h)
	}
	f.connect(clientB)
	if err := m.AddMembers("s1", secondSpeaker); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	m.reconcile(ctx)
	wantCalls(t, f, "Client.SetVolume "+clientB+" 60 false")
	if err := m.Resume(ctx, "s1", holds[0]); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f)
	if err := m.Resume(ctx, "s1", holds[1]); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" session-s1", "Group.SetStream g-"+clientB+" session-s1")
}

// Verifies: FR-PLAY-013 (a removal during a hold: the release moves back only
// who is still a member)
func TestRemoveMembersDuringHold(t *testing.T) {
	m, f := playing(t, true)
	ctx := context.Background()
	h, err := m.Hold(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	if err := m.RemoveMembers(ctx, "s1", map[string]string{"sp2": clientB}); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Server.DeleteClient "+clientB)
	if !m.Held("s1") {
		t.Fatal("the removal released the hold")
	}
	if err := m.Resume(ctx, "s1", h); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" session-s1")
}
