//go:build linux

package playback

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The live streams of PlayLive (the Bluetooth capture, ADR 0077 point 6,
// FEAT-044.6) on a real FIFO.

// pipeStream is a live PCMStream over the read end of an os.Pipe, as the
// capture upload feeds the decoder: Read waits while the writer sends
// nothing.
type pipeStream struct {
	r      *os.File
	closed atomic.Bool
}

func (p *pipeStream) Read(b []byte) (int, error) { return p.r.Read(b) }
func (*pipeStream) Err() error                   { return nil }
func (p *pipeStream) Close() error {
	p.closed.Store(true)
	return p.r.Close()
}

// livePipe returns a live stream and the write end that feeds it.
func livePipe(t *testing.T) (*pipeStream, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return &pipeStream{r: r}, w
}

func mustWrite(t *testing.T, w *os.File, b []byte) {
	t.Helper()
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
}

// Verifies: FR-AUDIO-016, NFR-AUDIO-006 (a paused phone sends nothing: the
// live stream's input idles far past the stall timeout and no end, so no
// source_error, is reported; the watchdog watches the pipe's drain, not the
// input), FR-AUDIO-001 (the capture's PCM reaches the FIFO in order)
func TestEngineLiveIdleInputRaisesNoEnd(t *testing.T) {
	rec := newEndRecorder()
	e, path := fifoEngine(t, EngineOptions{OnEnd: rec.onEnd, StallTimeout: 200 * time.Millisecond})
	r := openReader(t, path)
	id := uuid.New()
	s, w := livePipe(t)
	e.Add(id)
	if _, err := e.PlayLive(id, s); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, pcmFrom(0, 8192))
	// The engine opens the FIFO with its first write; before that the
	// reader would see no writer (EOF).
	waitFor(t, "the first frames written", func() bool { return itemWritten(e, id) == 8192 })
	readFrames(t, r, 8192, 0)
	// Five stall timeouts without input, then a backlog that nobody reads
	// for as long: neither is a stall of a live stream.
	rec.none(t, time.Second)
	mustWrite(t, w, pcmFrom(2048, 8192))
	rec.none(t, time.Second)
	readFrames(t, r, 8192, 2048)
	// The end of the input ends the item at once, unreported, and leaves its
	// tail in the FIFO to play out.
	mustWrite(t, w, pcmFrom(4096, 4096))
	waitFor(t, "the tail written", func() bool { return itemWritten(e, id) >= 3*8192-4096 })
	_ = w.Close()
	waitFor(t, "the stream closed", s.closed.Load)
	rec.none(t, time.Second)
	if n, err := fifoBacklog(r); err != nil || n != 4096 {
		t.Errorf("backlog after the end = %d, %v, want the tail of 4096 bytes", n, err)
	}
	if p, ok := e.PositionMs(id); ok && p < 0 {
		t.Errorf("PositionMs = %d", p)
	}
}
