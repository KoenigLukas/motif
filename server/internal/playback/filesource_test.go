package playback

import (
	"testing"

	"github.com/google/uuid"
)

// Verifies: IR-AUDIO-003 (the lastItemError of a file session: a copy, undone
// only while it is still the current value, forgotten with the session)
func TestRegistryLastItemError(t *testing.T) {
	r := NewRegistry(0)
	id := uuid.New()
	if _, ok := r.LastItemError(id); ok || r.Len() != 0 {
		t.Fatal("unknown session has an item error or state")
	}
	e := ItemError{Position: 2, FileName: "b.wav", Code: "corrupt"}
	undo := r.SetLastItemError(id, &e)
	e.Code = "changed" // the registry keeps its own copy
	if got, ok := r.LastItemError(id); !ok || got != (ItemError{Position: 2, FileName: "b.wav", Code: "corrupt"}) {
		t.Fatalf("LastItemError = %+v %v", got, ok)
	}
	undo()
	if _, ok := r.LastItemError(id); ok {
		t.Error("undo left the item error")
	}
	r.SetLastItemError(id, &ItemError{Position: 1, FileName: "a.wav", Code: "unreadable"})
	undo = r.SetLastItemError(id, nil) // an advance that skipped none
	if _, ok := r.LastItemError(id); ok {
		t.Error("a clean advance kept the item error")
	}
	undo()
	if got, ok := r.LastItemError(id); !ok || got.Position != 1 {
		t.Errorf("undoing the clear: %+v %v", got, ok)
	}
	r.Forget(id)
	if _, ok := r.LastItemError(id); ok {
		t.Error("Forget left the item error")
	}
}
