//go:build linux

package playback

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

// LivePipe on real FIFOs, into the engine's session FIFO (FEAT-066.5).

// liveWriter opens the FIFO as the other program does, once something reads it.
func liveWriter(t *testing.T, path string) *os.File {
	t.Helper()
	var w *os.File
	waitFor(t, "a reader of the live pipe", func() bool {
		var err error
		w, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		return err == nil
	})
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func makeFIFO(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

// openFiles is the number of this process's descriptors.
func openFiles(t *testing.T) int {
	t.Helper()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(fds)
}

// takeLive takes the pipe's sound and plays it in the session.
func takeLive(t *testing.T, e *Engine, id uuid.UUID, p *LivePipe) *LiveStream {
	t.Helper()
	s, err := p.Take()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.PlayLive(id, s); err != nil {
		t.Fatal(err)
	}
	return s
}

func waitClosed(t *testing.T, what string, s *LiveStream) {
	t.Helper()
	select {
	case <-s.Closed():
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: the stream was not closed", what)
	}
}

// Verifies: FR-AUDIO-004, NFR-AUDIO-004 (the sound of a receiver reaches the
// session pipe bit for bit: nothing written before the session took it, whole
// frames also when it took it in the middle of one, a pause longer than the
// stall timeout is no end, a service that restarts with the same or a new pipe
// goes on in the same session, and the end of the session drains again and
// leaves no goroutine and no descriptor)
func TestLivePipeIntoASessionBitForBit(t *testing.T) {
	const stall = 200 * time.Millisecond
	rec := newEndRecorder()
	e, session := fifoEngine(t, EngineOptions{OnEnd: rec.onEnd, StallTimeout: stall})
	r := openReader(t, session)
	goroutines, files := runtime.NumGoroutine(), openFiles(t)

	path := filepath.Join(t.TempDir(), "receiver.pcm")
	p := NewLivePipe(path, nil)
	defer p.Close()
	time.Sleep(2 * fifoCheckEvery) // no pipe yet
	makeFIFO(t, path)
	w := liveWriter(t, path)
	// Far more than a pipe holds, so it is read, and half a frame.
	mustWrite(t, w, pcmFrom(1_000_000, 4*FIFOPipeSize))
	mustWrite(t, w, []byte{1, 2})

	id := uuid.New()
	e.Add(id)
	s := takeLive(t, e, id, p)
	mustWrite(t, w, append([]byte{3, 4}, pcmFrom(0, 8192)...))
	waitFor(t, "the first write", func() bool { return itemWritten(e, id) > 0 })
	readFrames(t, r, 8192, 0)
	time.Sleep(3 * stall)
	mustWrite(t, w, pcmFrom(2048, 8192))
	readFrames(t, r, 8192, 2048)

	next := uint32(4096)
	for _, again := range []struct {
		what    string
		newPipe bool
	}{{"the same pipe", false}, {"a new pipe", true}} {
		mustWrite(t, w, []byte{9, 9, 9}) // the writer dies within a frame
		_ = w.Close()
		if again.newPipe {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			makeFIFO(t, path)
		}
		waitClosed(t, again.what, s)
		s = takeLive(t, e, id, p)
		w = liveWriter(t, path)
		mustWrite(t, w, pcmFrom(next, 8192))
		readFrames(t, r, 8192, next)
		next += 2048
	}

	// A pipe made again while the old writer lives.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	makeFIFO(t, path)
	waitClosed(t, "a pipe replaced under its writer", s)
	s = takeLive(t, e, id, p)
	_ = w.Close()
	w = liveWriter(t, path)
	mustWrite(t, w, pcmFrom(next, 8192))
	readFrames(t, r, 8192, next)

	e.Stop(id)
	waitClosed(t, "the end of the session", s)
	mustWrite(t, w, pcm(4*FIFOPipeSize)) // the drain reads again
	rec.none(t, 10*time.Millisecond)
	p.Close()
	if _, err := p.Take(); !errors.Is(err, ErrLivePipeClosed) {
		t.Errorf("Take after Close = %v", err)
	}
	_ = w.Close()
	waitFor(t, "no goroutine and no descriptor left", func() bool {
		return runtime.NumGoroutine() <= goroutines && openFiles(t) <= files
	})
}

// Verifies: FR-AUDIO-004, NFR-AUDIO-006 (while snapserver does not read, the
// writer is held back after what the two pipes hold; a stop and the close of
// the pipe end that at once)
func TestLivePipeHoldsItsWriterBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receiver.pcm")
	makeFIFO(t, path)
	p := NewLivePipe(path, nil)
	defer p.Close()
	w := liveWriter(t, path)
	e, _ := fifoEngine(t, EngineOptions{}) // no reader
	id := uuid.New()
	e.Add(id)
	s := takeLive(t, e, id, p)

	if err := w.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	n, err := w.Write(pcm(8 * FIFOPipeSize))
	if limit := 2*FIFOPipeSize + 4*engineChunk; !errors.Is(err, os.ErrDeadlineExceeded) || n > limit {
		t.Fatalf("wrote %d bytes, %v; want at most %d, then a wait", n, err, limit)
	}
	start := time.Now()
	e.Stop(id)
	waitClosed(t, "the stop", s)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the stop took %s", took)
	}
	if err := w.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, pcm(4*FIFOPipeSize))

	// A stream nobody reads: another Take, then Close, end it.
	unread, err := p.Take()
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, pcm(engineChunk))
	if _, err := p.Take(); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, "another Take", unread)
	mustWrite(t, w, pcm(engineChunk))
	p.Close()
}

// Verifies: FR-AUDIO-004, NFR-SEC-007 (only a pipe is read: a link or a file
// put in its place is not)
func TestLivePipeOpensOnlyAPipe(t *testing.T) {
	dir := t.TempDir()
	pipe, link, file := filepath.Join(dir, "pipe"), filepath.Join(dir, "link"), filepath.Join(dir, "file")
	makeFIFO(t, pipe)
	if err := os.Symlink(pipe, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, pcm(8), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{pipe: true, link: false, file: false, dir: false} {
		f, err := openLiveFIFO(path)
		if (err == nil) != want {
			t.Errorf("opening %s: %v, want opened %t", filepath.Base(path), err, want)
		}
		if f != nil {
			_ = f.Close()
		}
	}
}
