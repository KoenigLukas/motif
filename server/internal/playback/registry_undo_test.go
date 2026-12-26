package playback

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: D-067 (a grant or pairing change that was not committed is
// undone, so the registry never runs ahead of the stored session)
func TestRegistryUndoGranted(t *testing.T) {
	r := NewRegistry(0)
	sid, spk := uuid.New(), uuid.New()

	undo := r.SetGranted(sid, spk, 3, time.Unix(3, 0))
	if got, ok := r.Granted(sid, spk); !ok || got != 3 {
		t.Fatalf("Granted = %d %v, want 3 true", got, ok)
	}
	undo()
	if got, ok := r.Granted(sid, spk); ok {
		t.Errorf("Granted after undo of the first grant = %d, want none", got)
	}

	r.SetGranted(sid, spk, 2, time.Unix(2, 0))
	undo = r.SetGranted(sid, spk, 5, time.Unix(5, 0))
	undo()
	if got, _ := r.Granted(sid, spk); got != 2 {
		t.Errorf("Granted after undo = %d, want the earlier 2", got)
	}

	// A lower grant changes nothing and its undo is harmless.
	undo = r.SetGranted(sid, spk, 1, time.Unix(1, 0))
	undo()
	if got, _ := r.Granted(sid, spk); got != 2 {
		t.Errorf("Granted after a lower grant and its undo = %d, want 2", got)
	}

	// An undo never overwrites a later grant.
	undo = r.SetGranted(sid, spk, 6, time.Unix(6, 0))
	r.SetGranted(sid, spk, 7, time.Unix(7, 0))
	undo()
	if got, _ := r.Granted(sid, spk); got != 7 {
		t.Errorf("Granted after a stale undo = %d, want 7", got)
	}
}

// Verifies: IR-PLAY-003 (D-237: only a real change counts, a change that was
// not committed is undone, and the song goes with the session)
func TestRegistryUndoBluetoothTrack(t *testing.T) {
	r := NewRegistry(0)
	sid := uuid.New()
	want := func(what string, w BluetoothTrack) {
		t.Helper()
		if got := r.BluetoothTrack(sid); got != w {
			t.Errorf("%s: track = %+v, want %+v", what, got, w)
		}
	}
	a, b, c := BluetoothTrack{Title: "A"}, BluetoothTrack{Title: "B", Artist: "Band"}, BluetoothTrack{Artist: "C"}

	if changed, undo := r.SetBluetoothTrack(sid, BluetoothTrack{}); changed || r.Len() != 0 {
		t.Errorf("clearing no song: changed %v, %d states", changed, r.Len())
	} else {
		undo()
	}
	if changed, _ := r.SetBluetoothTrack(sid, a); !changed {
		t.Error("the first song is no change")
	}
	changed, undo := r.SetBluetoothTrack(sid, a)
	if changed {
		t.Error("the same song is a change")
	}
	undo()
	want("undo of no change", a)
	_, undo = r.SetBluetoothTrack(sid, BluetoothTrack{})
	want("cleared", BluetoothTrack{})
	undo()
	want("undo of the clear", a)
	_, undo = r.SetBluetoothTrack(sid, b)
	r.SetBluetoothTrack(sid, c)
	undo()
	want("a stale undo", c)
	_, undo = r.SetBluetoothTrack(sid, a)
	r.Forget(sid)
	undo()
	want("after the session ended", BluetoothTrack{})
	if r.Len() != 0 {
		t.Error("an undo recreated state")
	}
}

// Verifies: FR-PLAY-013 (a member that leaves takes its grants and prepare
// time with it, and keeps them when the change was not committed)
func TestRegistryForgetMember(t *testing.T) {
	r := NewRegistry(0)
	sid, spk, other := uuid.New(), uuid.New(), uuid.New()
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	want := func(what string, speaker uuid.UUID, inc, granted, prepared int64) {
		t.Helper()
		i, okI := r.Granted(sid, speaker)
		g, okG := r.GrantedAt(sid, speaker)
		p, okP := r.PreparedAt(sid, speaker)
		if okI != (inc != 0) || i != inc || okG != (granted != 0) || okG && !g.Equal(at(granted)) ||
			okP != (prepared != 0) || okP && !p.Equal(at(prepared)) {
			t.Errorf("%s: granted %d %v at %v %v, prepared %v %v; want %d, %d, %d", what, i, okI, g, okG, p, okP, inc, granted, prepared)
		}
	}

	r.ForgetMember(sid, spk)()
	if r.Len() != 0 {
		t.Error("forgetting a member of an unknown session created state")
	}
	r.SetGranted(sid, other, 2, at(2))
	r.ForgetMember(sid, spk)()
	want("undo for a member without values", spk, 0, 0, 0)

	r.SetGranted(sid, spk, 3, at(3))
	r.SetPrepared(sid, spk, at(1))
	undo := r.ForgetMember(sid, spk)
	want("forgotten", spk, 0, 0, 0)
	want("the other member", other, 2, 2, 0)
	undo()
	want("undone", spk, 3, 3, 1)

	undo = r.ForgetMember(sid, spk)
	r.SetGranted(sid, spk, 4, at(4))
	undo()
	want("undone after a later grant", spk, 4, 4, 1)

	undo = r.ForgetMember(sid, spk)
	r.Forget(sid)
	undo()
	if r.Len() != 0 {
		t.Error("an undo recreated the state of an ended session")
	}
}

// Verifies: FR-PLAY-006, FR-PLAY-013 (added places change the skipped
// speakers of a live session; an undo takes back its own change only)
func TestRegistrySkippedChanges(t *testing.T) {
	r := NewRegistry(0)
	sid, a, b, c := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	want := func(what string, ids ...uuid.UUID) {
		t.Helper()
		if got := r.Skipped(sid); !slices.Equal(got, ids) {
			t.Errorf("%s: skipped = %v, want %v", what, got, ids)
		}
	}

	r.RemoveSkipped(sid, a)()
	if r.Len() != 0 {
		t.Error("removing from an unknown session created state")
	}
	r.SetSkipped(sid, []uuid.UUID{a})
	undo := r.AddSkipped(sid, a, b, b)
	want("added", a, b)
	undo()
	want("addition undone, the earlier one stays", a)

	r.AddSkipped(sid, b)
	undo = r.RemoveSkipped(sid, a, c)
	want("removed", b)
	undo()
	want("removal undone", b, a)

	undo = r.AddSkipped(sid, c)
	r.Forget(sid)
	undo()
	if r.Len() != 0 {
		t.Error("an undo recreated the state of an ended session")
	}
}

// Verifies: FR-PLAY-013 (the mark of a speaker whose node may still hold the
// session goes only with a confirmation that is about it, and stays when the
// speaker's state is forgotten)
func TestRegistryUncleared(t *testing.T) {
	r := NewRegistry(0)
	sid, spk, at := uuid.New(), uuid.New(), time.Unix(100, 0)
	if r.Uncleared(sid, spk) != 0 || r.Len() != 0 {
		t.Fatal("an unknown session has a mark or got state")
	}
	first, _ := r.SetUncleared(sid, spk, at)
	second, undo := r.SetUncleared(sid, spk, at.Add(time.Second))
	undo()
	if got := r.Uncleared(sid, spk); got != first || first == second {
		t.Errorf("mark after an undo = %d, want the first, %d", got, first)
	}
	third, _ := r.SetUncleared(sid, spk, at.Add(2*time.Second))
	for name, stale := range map[string]func(){
		"an older mark's confirmation": func() { r.ConfirmCleared(sid, spk, first) },
		"an older report":              func() { r.ReportCleared(sid, spk, at) },
		"an older mark's undo":         undo,
		"ForgetMember":                 func() { r.ForgetMember(sid, spk) },
	} {
		stale()
		if got := r.Uncleared(sid, spk); got != third {
			t.Errorf("mark after %s = %d, want %d", name, got, third)
		}
	}
	r.ConfirmCleared(sid, spk, third)
	if r.Uncleared(sid, spk) != 0 {
		t.Error("the confirmation left the mark")
	}
	r.SetUncleared(sid, spk, at)
	r.ReportCleared(sid, spk, at)
	if r.Uncleared(sid, spk) != 0 {
		t.Error("the node's report left the mark")
	}
	r.SetUncleared(sid, spk, at)
	r.Forget(sid)
	if r.Uncleared(sid, spk) != 0 {
		t.Error("the mark outlived its session")
	}
}
