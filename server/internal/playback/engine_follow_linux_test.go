package playback

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The items of these tests are short: a loaded host may give a pipe of one
// page, and nothing reads it at first.

// secondItem numbers the frames of the item that follows from here on.
const secondItem = 1 << 20

// followEngine is an engine on a real FIFO without a reader whose first item,
// tail bytes long, has ended and is followed by after.
func followEngine(t *testing.T, bufferMs, tail int, after PCMStream) (e *Engine, id uuid.UUID, path string, rec *endRecorder) {
	t.Helper()
	rec = newEndRecorder()
	var first uint64
	id = uuid.New()
	ready := make(chan struct{})
	e, path = fifoEngine(t, EngineOptions{StreamBufferMs: bufferMs, OnEnd: rec.onEnd, Follow: func(got uuid.UUID, token uint64) (PCMStream, bool) {
		<-ready
		if got != id || token != first {
			return nil, false // nothing follows the second item
		}
		return after, true
	}})
	var err error
	if first, err = e.Play(id, 1, newFakeStream(pcmFrom(0, tail), 4096, io.EOF), 0); err != nil {
		t.Fatal(err)
	}
	close(ready)
	waitFor(t, "the second item behind the first", func() bool { return e.Following(id) })
	return e, id, path, rec
}

// Verifies: FR-AUDIO-017, IR-PLAY-003 (ADR 0167: the next item's frames
// follow the last ones of the item before; that one stays current, with its
// position up to its end, until it was heard; then the next one is adopted
// with its own position and its own end)
func TestEngineFollowerLeavesNoSilence(t *testing.T) {
	const tail, next = 1920, 19200 // 10 and 100 ms
	e, id, path, rec := followEngine(t, 100, tail, newFakeStream(pcmFrom(secondItem, next), 4096, io.EOF))
	r := openReader(t, path)
	rec.none(t, 50*time.Millisecond)
	if p, _ := e.PositionMs(id); p != 0 {
		t.Errorf("position with nothing read = %d, want 0", p)
	}
	if _, ok := e.Adopt(id, 2); ok {
		t.Fatal("adopted before the first item was heard")
	}
	readFrames(t, r, tail, 0)
	readFrames(t, r, next, secondItem)
	// The writer counts a chunk after it wrote it, so the last one may still be missing.
	waitFor(t, "the position at the first item's end", func() bool { p, _ := e.PositionMs(id); return p == 10 })
	end := rec.wait(t, 30*time.Second)
	if end.Incarnation != 1 || end.Err != nil {
		t.Fatalf("end = %+v, want a clean one of the first item", end)
	}
	token, ok := e.Adopt(id, 2)
	if !ok || token == end.Token || e.Following(id) {
		t.Fatalf("Adopt = %d, %t (following %t), want a new token", token, ok, e.Following(id))
	}
	if p, _ := e.PositionMs(id); p != 0 {
		t.Errorf("position of the second item = %d, want 0 (all of it is in the buffer)", p)
	}
	if end = rec.wait(t, 30*time.Second); end.Token != token || end.Incarnation != 2 || end.Err != nil {
		t.Errorf("end = %+v, want a clean one of the second item, token %d", end, token)
	}
	rec.none(t, 50*time.Millisecond)
}

// Verifies: FR-AUDIO-017 (ADR 0167: a failure of the next item is reported
// once it is the current one, and never before)
func TestEngineFollowerFailsBeforeItsTurn(t *testing.T) {
	broken := errors.New("bad frame")
	after := newFakeStream(pcmFrom(secondItem, 1920), 4096, broken)
	e, id, path, rec := followEngine(t, 0, 1920, after)
	waitFor(t, "the failed stream closed", after.isClosed)
	rec.none(t, 50*time.Millisecond)
	readFrames(t, openReader(t, path), 1920, 0)
	if end := rec.wait(t, 30*time.Second); end.Err != nil {
		t.Fatalf("end = %+v, want a clean one of the first item", end)
	}
	rec.none(t, 50*time.Millisecond)
	token, ok := e.Adopt(id, 1)
	if end := rec.wait(t, 30*time.Second); !ok || end.Token != token || !errors.Is(end.Err, broken) {
		t.Errorf("end = %+v (adopted %t), want the failure of token %d", end, ok, token)
	}
}

// Verifies: FR-AUDIO-017 (ADR 0167: another item, a pause, a stop and
// Unfollow give up the item behind the current one; nothing more of it is
// heard, and Unfollow leaves the current one its end)
func TestEngineFollowerGivenUp(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, e *Engine, id uuid.UUID, path string){
		"play": func(t *testing.T, e *Engine, id uuid.UUID, path string) {
			if _, err := e.Play(id, 2, newFakeStream(pcmFrom(7, 1920), 4096, nil), 0); err != nil {
				t.Fatal(err)
			}
			r := openReader(t, path)
			readLead(t, e, id, r)
			waitFor(t, "only the new item in the pipe", func() bool { n, _ := fifoBacklog(r); return n == 1920 })
			readFrames(t, r, 1920, 7)
		},
		"pause": func(t *testing.T, e *Engine, id uuid.UUID, path string) {
			if p, ok := e.Pause(id); !ok || p != 0 {
				t.Errorf("Pause = %d, %t, want 0", p, ok)
			}
			r := openReader(t, path)
			waitFor(t, "an empty pipe", func() bool { n, _ := fifoBacklog(r); return n == 0 })
		},
		"unfollow": func(t *testing.T, e *Engine, id uuid.UUID, path string) {
			e.Unfollow(id)
			r := openReader(t, path)
			waitFor(t, "an empty pipe", func() bool { n, _ := fifoBacklog(r); return n == 0 })
		},
		"stop": func(_ *testing.T, e *Engine, id uuid.UUID, _ string) { e.Stop(id) },
	} {
		t.Run(name, func(t *testing.T) {
			after := newFakeStream(pcmFrom(secondItem, 1920), 4096, nil)
			e, id, path, rec := followEngine(t, 0, 1920, after)
			change(t, e, id, path)
			if !after.isClosed() || e.Following(id) {
				t.Errorf("the item behind: closed %t, following %t, want it gone", after.isClosed(), e.Following(id))
			}
			if name == "unfollow" {
				if end := rec.wait(t, 30*time.Second); end.Err != nil {
					t.Errorf("end = %+v, want a clean one of the first item", end)
				}
			}
			rec.none(t, 50*time.Millisecond)
		})
	}
}
