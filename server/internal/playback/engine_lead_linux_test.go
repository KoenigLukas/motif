package playback

import (
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-017 (BUG-181: a resume at the kept position has the silence before it too, the position
// stays there until the song itself is heard, and an item without a lead keeps nobody waiting)
func TestEngineLeadKeepsThePosition(t *testing.T) {
	e, path := fifoEngine(t, EngineOptions{})
	id := uuid.New()
	if _, err := e.Play(id, 1, newFakeStream(pcmFrom(0, 128<<10), 4096, io.EOF), 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a full pipe", func() bool { return itemWritten(e, id) >= pipeSize(t, e, id, path) })
	start := time.Now()
	e.AwaitLead(t.Context(), id)
	e.AwaitLead(t.Context(), uuid.New())
	if d := time.Since(start); d >= leadWait/2 {
		t.Errorf("AwaitLead took %s for an item without a lead", d)
	}
	if _, ok := e.Pause(id); !ok {
		t.Fatal("Pause failed")
	}
	const kept, ms = 4000, 30
	if _, err := e.Play(id, 2, newFakeStream(pcmFrom(7, ms*bytesPerMs), 4096, nil), kept); err != nil {
		t.Fatal(err)
	}
	r := openReader(t, path)
	readLead(t, e, id, r)
	if p, _ := e.PositionMs(id); p != kept {
		t.Errorf("position after the silence = %d, want %d", p, kept)
	}
	readFrames(t, r, ms*bytesPerMs, 7)
	// The writer counts a chunk after it wrote it, so it may still be about to.
	waitFor(t, "the song counted", func() bool { return itemWritten(e, id) == (leadMs+ms)*bytesPerMs })
	if p, _ := e.PositionMs(id); p != kept+ms {
		t.Errorf("position with the song read = %d, want %d", p, kept+ms)
	}
}

// Verifies: FR-AUDIO-017 (BUG-181: the next change comes before the clients are back: the item that waited is
// given up, and the one that comes has its own silence; with nobody to say that they are back a song starts anyway)
func TestEngineLeadGivenUp(t *testing.T) {
	e, path := fifoEngine(t, EngineOptions{})
	id := uuid.New()
	play := func(first uint32) *fakeStream {
		s := newFakeStream(pcmFrom(first, 1920), 4096, nil)
		if _, err := e.Play(id, 1, s, 0); err != nil {
			t.Fatal(err)
		}
		return s
	}
	play(0)
	second := play(1000)
	waitLead(t, e, id)
	play(2000)
	waitFor(t, "the second item closed", second.isClosed)
	r := openReader(t, path)
	readLead(t, e, id, r)
	readFrames(t, r, 1920, 2000)
	play(3000)
	waitLead(t, e, id)
	readFrames(t, r, leadMs*bytesPerMs, silent)
	readFrames(t, r, 1920, 3000) // after backWait, no Back
}
