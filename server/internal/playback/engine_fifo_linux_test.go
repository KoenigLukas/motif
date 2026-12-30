//go:build linux

package playback

import (
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// itemWritten is the bytes the current item of a session has written.
func itemWritten(e *Engine, id uuid.UUID) int64 {
	ss := e.session(id)
	if ss == nil {
		return 0
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.cur == nil {
		return 0
	}
	return ss.cur.written
}

// limitedPipe is the size Linux gives a new pipe in place of FIFOPipeSize, two
// pages, while the pipes of one user hold more than fs.pipe-user-pages-soft.
// Every container of root counts together, so a full gate reaches that limit;
// the engine cannot raise the size then and works with what it got (BUG-117).
const limitedPipe = 8 << 10

// pipeSize is the size of the FIFO's pipe, once the engine writes to it.
func pipeSize(t *testing.T, e *Engine, id uuid.UUID, path string) int64 {
	t.Helper()
	waitFor(t, "the first write", func() bool { return itemWritten(e, id) > 0 })
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n, err := unix.FcntlInt(f.Fd(), unix.F_GETPIPE_SZ, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n != FIFOPipeSize && n != limitedPipe {
		t.Fatalf("the pipe holds %d bytes, want %d, or %d at the kernel's limit", n, FIFOPipeSize, limitedPipe)
	}
	return int64(n)
}

// Verifies: IR-PLAY-003, FR-AUDIO-017 (a real FIFO: the writer fills the pipe
// before any reader, is paced by the pipe, counts the pipe's backlog as not
// heard, survives its reader going away and continues with whole frames for
// the next one, and reports the clean end once the reader read everything).
func TestEngineRealFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := newEndRecorder()
	e := NewEngine(EngineOptions{
		FIFOPath:       func(uuid.UUID) string { return path },
		StreamBufferMs: 20,
		OnEnd:          rec.onEnd,
	})
	t.Cleanup(e.Close)
	id := uuid.New()
	const total = 256 << 10
	tok, err := e.Play(id, 1, newFakeStream(pcm(total), 4096, io.EOF), 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // the writer fills the pipe without a reader
	if p, _ := e.PositionMs(id); p != 0 {
		t.Errorf("PositionMs without a reader = %d, want 0", p)
	}

	size := pipeSize(t, e, id, path)
	r1, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The pipe fills and the writer waits: all it wrote is backlog.
	waitFor(t, "a full pipe", func() bool { return itemWritten(e, id) >= size })
	if p, _ := e.PositionMs(id); p != 0 {
		t.Errorf("PositionMs with a full pipe = %d, want 0", p)
	}
	head := make([]byte, 8192)
	if _, err := io.ReadFull(r1, head); err != nil {
		t.Fatal(err)
	}
	// 8192 bytes heard (42 ms) minus the 20 ms buffer: writes of at most
	// PIPE_BUF are atomic, so what the writer adds meanwhile is backlog.
	waitFor(t, "the position to advance", func() bool {
		p, _ := e.PositionMs(id)
		return p == 22
	})
	_ = r1.Close()

	time.Sleep(30 * time.Millisecond)
	r2, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r2.Close() }()
	lastFrame := uint32(total/4 - 1)
	var got []byte
	buf := make([]byte, 16<<10)
	deadline := time.Now().Add(60 * time.Second)
	for len(got) < 4 || binary.LittleEndian.Uint32(got[len(got)-len(got)%4-4:]) != lastFrame {
		if time.Now().After(deadline) {
			t.Fatal("the second reader did not get the last frame")
		}
		n, err := r2.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			t.Fatalf("second reader: %v", err)
		}
	}
	if len(got)%4 != 0 {
		t.Fatalf("second reader got %d bytes, want whole frames", len(got))
	}
	first := binary.LittleEndian.Uint32(got)
	if first < uint32(len(head)/4) { //nolint:gosec // G115: small test numbers
		t.Errorf("second reader starts at frame %d, before what the first read", first)
	}
	for i := 0; i < len(got); i += 4 {
		if f := binary.LittleEndian.Uint32(got[i:]); f != first+uint32(i/4) {
			t.Fatalf("second reader frame %d holds %d, want %d", i/4, f, first+uint32(i/4))
		}
	}
	end := rec.wait(t, 30*time.Second)
	if end.Token != tok || end.Err != nil {
		t.Errorf("end = %+v, want a clean end of token %d", end, tok)
	}
	e.Stop(id)
	if n, err := r2.Read(buf); n != 0 || err != io.EOF {
		t.Errorf("after Stop the reader got %d, %v; want io.EOF", n, err)
	}
}

// pcmFrom is n bytes of PCM whose frames hold first, first+1, ...
func pcmFrom(first uint32, n int) []byte {
	b := make([]byte, n)
	for i := 0; i+4 <= n; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], first+uint32(i/4))
	}
	return b
}

// fifoEngine is an engine on a new real FIFO, which has no reader.
func fifoEngine(t *testing.T, opts EngineOptions) (*Engine, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	opts.FIFOPath = func(uuid.UUID) string { return path }
	e := NewEngine(opts)
	t.Cleanup(e.Close)
	return e, path
}

// openReader opens the FIFO as snapserver does: non-blocking, read-only.
func openReader(t *testing.T, path string) *os.File {
	t.Helper()
	r, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// silent makes readFrames expect silence.
const silent = math.MaxUint32

// readFrames reads n bytes from r within 5 s and checks they are the
// consecutive frames from want on, or all zero (silent).
func readFrames(t *testing.T, r *os.File, n int, want uint32) {
	t.Helper()
	if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatalf("reading %d bytes: %v", n, err)
	}
	for i := 0; i < n; i += 4 {
		w := uint32(0)
		if want != silent {
			w = want + uint32(i/4)
		}
		if f := binary.LittleEndian.Uint32(got[i:]); f != w {
			t.Fatalf("frame %d holds %d, want %d", i/4, f, w)
		}
	}
}

// waitLead waits until the pipe holds the current item's silence and nothing of
// the item before. A small pipe, which the kernel gives a user with many of
// them, holds only a part of it until somebody reads.
func waitLead(t *testing.T, e *Engine, id uuid.UUID) {
	t.Helper()
	waitFor(t, "the silence before the item", func() bool { return itemWritten(e, id) > 0 })
}

// readLead reads the silence before an item that replaced one still playing,
// checks that nothing of the item comes before Back, and calls it.
func readLead(t *testing.T, e *Engine, id uuid.UUID, r *os.File) {
	t.Helper()
	const lead = leadMs * bytesPerMs
	waitLead(t, e, id)
	waited := make(chan struct{})
	go func() { e.AwaitLead(t.Context(), id); close(waited) }()
	readFrames(t, r, lead/2, silent)
	select {
	case <-waited:
		t.Error("AwaitLead returned with half of the lead unread")
	case <-time.After(3 * leadCheckEvery):
	}
	readFrames(t, r, lead/2, silent)
	<-waited
	time.Sleep(3 * leadCheckEvery)
	if n, _ := fifoBacklog(r); n != 0 {
		t.Errorf("%d bytes of the item written before the clients were back", n)
	}
	e.Back(id)
}

// Verifies: IR-PLAY-003, FR-AUDIO-017 (FEAT-040.18: next, previous and
// repeat replace an item whose audio is still in the FIFO; the old item's
// backlog is dropped, so the reader's next frame is the new item's first and
// the new item's position starts clean)
func TestEngineSwitchDropsTheOldBacklog(t *testing.T) {
	e, path := fifoEngine(t, EngineOptions{})
	id := uuid.New()
	if _, err := e.Play(id, 1, newFakeStream(pcmFrom(0, 128<<10), 4096, io.EOF), 0); err != nil {
		t.Fatal(err)
	}
	size := pipeSize(t, e, id, path)
	waitFor(t, "a full pipe", func() bool { return itemWritten(e, id) >= size })
	const second = 1 << 20
	half := int(size / 2) // of a 64 KiB pipe 32 KiB, which is 170 ms
	if _, err := e.Play(id, 1, newFakeStream(pcmFrom(second, half), 4096, nil), 5000); err != nil {
		t.Fatal(err)
	}
	r := openReader(t, path)
	readLead(t, e, id, r)
	waitFor(t, "the new item written", func() bool { return itemWritten(e, id) == int64(leadMs*bytesPerMs+half) })
	if p, _ := e.PositionMs(id); p != 5000 {
		t.Errorf("PositionMs = %d, want 5000 (nothing of the new item read yet)", p)
	}
	if n, _ := fifoBacklog(r); n != half {
		t.Errorf("backlog = %d, want only the new item's %d bytes", n, half)
	}
	readFrames(t, r, half, second)
	want := int64(5000 + half/bytesPerMs)
	if p, _ := e.PositionMs(id); p != want {
		t.Errorf("PositionMs after the read = %d, want %d", p, want)
	}
}

// Verifies: FR-AUDIO-017 (FEAT-040.18: a pause drops what is still in the
// FIFO, which lies after the kept position; the resume is heard from it)
func TestEnginePauseDropsTheBacklog(t *testing.T) {
	e, path := fifoEngine(t, EngineOptions{})
	id := uuid.New()
	if _, err := e.Play(id, 1, newFakeStream(pcmFrom(0, 128<<10), 4096, io.EOF), 0); err != nil {
		t.Fatal(err)
	}
	size := pipeSize(t, e, id, path)
	waitFor(t, "a full pipe", func() bool { return itemWritten(e, id) >= size })
	kept, ok := e.Pause(id)
	if !ok || kept != 0 {
		t.Fatalf("Pause = %d, %v, want 0 (nothing read)", kept, ok)
	}
	r := openReader(t, path)
	waitFor(t, "the backlog dropped", func() bool {
		n, err := fifoBacklog(r)
		return err == nil && n == 0
	})
	if _, err := e.Play(id, 1, newFakeStream(pcmFrom(7, 8192), 4096, nil), kept); err != nil {
		t.Fatal(err)
	}
	readLead(t, e, id, r)
	readFrames(t, r, 8192, 7)
}

// Verifies: FR-AUDIO-017 (FEAT-040.18, review D-1: a reader that stops
// reading leaves the write parked on a full pipe; after the stall timeout
// the item ends with an error, which the caller reports as source_error)
func TestEngineStalledFIFOEndsTheItem(t *testing.T) {
	rec := newEndRecorder()
	e, path := fifoEngine(t, EngineOptions{OnEnd: rec.onEnd, StallTimeout: 300 * time.Millisecond})
	id := uuid.New()
	tok, err := e.Play(id, 1, newFakeStream(pcmFrom(0, 128<<10), 4096, io.EOF), 0)
	if err != nil {
		t.Fatal(err)
	}
	size := pipeSize(t, e, id, path)
	end := rec.wait(t, 30*time.Second)
	if end.Token != tok || end.Err == nil {
		t.Fatalf("end = %+v, want an error end of token %d", end, tok)
	}
	if w := itemWritten(e, id); w < size {
		t.Errorf("written = %d, want a full pipe first", w)
	}
}
