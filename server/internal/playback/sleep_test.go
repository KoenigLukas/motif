package playback

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: FR-PLAY-002 (a sleep timer goes with its session)
func TestSleep(t *testing.T) {
	t.Parallel()
	r, id := NewRegistry(0), uuid.New()
	if _, ok := r.Sleep(id); ok || r.Len() != 0 {
		t.Fatal("a session without a timer has one, or a read made a state")
	}
	at := time.Now()
	r.SetSleep(id, at)
	if got, ok := r.Sleep(id); !ok || !got.Equal(at) {
		t.Fatalf("Sleep = %v, %v", got, ok)
	}
	r.SetSleep(id, time.Time{})
	if _, ok := r.Sleep(id); ok {
		t.Fatal("the timer taken away is still there")
	}
	r.SetSleep(id, at)
	r.Forget(id)
	if _, ok := r.Sleep(id); ok {
		t.Fatal("the timer outlived its session")
	}
}
