package httpapi

import (
	"testing"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-001 (a new upload of a session replaces the running
// one: the older is told to end, and the newer goes on only once the older
// released its decoder)
func TestCaptureUploadsReplace(t *testing.T) {
	c := newCaptureUploads()
	id := uuid.New()
	first, old, _ := c.take(id)
	if old != nil {
		t.Fatal("a first upload replaced something")
	}
	second, old, _ := c.take(id)
	if old != first {
		t.Fatal("the second upload did not replace the first")
	}
	select {
	case <-first.replaced:
	default:
		t.Fatal("the replaced upload was not told to end")
	}
	select {
	case <-old.done:
		t.Fatal("done before the replaced upload released")
	default:
	}
	c.release(id, first) // the replaced one ends: the newer stays registered
	<-old.done
	if c.running() != 1 {
		t.Fatalf("running = %d, want the newer upload", c.running())
	}
	c.release(id, second)
	<-second.done
	if c.running() != 0 {
		t.Fatalf("running = %d after both ended", c.running())
	}
}

// Verifies: FR-AUDIO-001 (review D-1 of FEAT-044.6: close tells the running
// uploads to end and refuses new ones, for the server's shutdown)
func TestCaptureUploadsClose(t *testing.T) {
	c := newCaptureUploads()
	if _, _, ok := c.take(uuid.New()); !ok {
		t.Fatal("take refused before close")
	}
	c.close()
	c.close() // twice is fine
	select {
	case <-c.closing:
	default:
		t.Fatal("closing not closed")
	}
	if _, _, ok := c.take(uuid.New()); ok {
		t.Fatal("take after close admitted an upload")
	}
}
