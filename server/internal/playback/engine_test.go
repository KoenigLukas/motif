package playback

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// errFakeClosed is a fake stream's answer to a Read after Close.
var errFakeClosed = errors.New("fake stream closed")

// fakeStream hands out data in chunks, then blocks until Close (end nil),
// ends cleanly (io.EOF) or fails with end, which Err then reports.
type fakeStream struct {
	mu     sync.Mutex
	data   []byte
	chunk  int
	end    error
	err    error
	closed chan struct{}
	once   sync.Once
}

func newFakeStream(data []byte, chunk int, end error) *fakeStream {
	return &fakeStream{data: data, chunk: chunk, end: end, closed: make(chan struct{})}
}

func (f *fakeStream) Read(p []byte) (int, error) {
	select {
	case <-f.closed:
		return 0, errFakeClosed
	default:
	}
	f.mu.Lock()
	if len(f.data) > 0 {
		n := copy(p[:min(len(p), f.chunk)], f.data)
		f.data = f.data[n:]
		f.mu.Unlock()
		return n, nil
	}
	f.mu.Unlock()
	switch {
	case f.end == nil:
		<-f.closed
		return 0, errFakeClosed
	case errors.Is(f.end, io.EOF):
		return 0, io.EOF
	default:
		f.mu.Lock()
		f.err = f.end
		f.mu.Unlock()
		return 0, f.end
	}
}

func (f *fakeStream) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeStream) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

func (f *fakeStream) isClosed() bool {
	select {
	case <-f.closed:
		return true
	default:
		return false
	}
}

// memFIFO is a FIFO that never fills: it counts what it got.
type memFIFO struct {
	mu     sync.Mutex
	n      int64
	closed bool
	err    error // returned by every Write when set
}

func (m *memFIFO) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, os.ErrClosed
	}
	if m.err != nil {
		return 0, m.err
	}
	m.n += int64(len(p))
	return len(p), nil
}

func (m *memFIFO) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *memFIFO) written() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}

// endRecorder collects the reported ends.
type endRecorder struct {
	ch chan ItemEnd
}

func newEndRecorder() *endRecorder { return &endRecorder{ch: make(chan ItemEnd, 256)} }

func (r *endRecorder) onEnd(e ItemEnd) { r.ch <- e }

func (r *endRecorder) wait(t *testing.T, d time.Duration) ItemEnd {
	t.Helper()
	select {
	case e := <-r.ch:
		return e
	case <-time.After(d):
		t.Fatal("no item end reported")
		return ItemEnd{}
	}
}

func (r *endRecorder) none(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case e := <-r.ch:
		t.Fatalf("unexpected item end %+v", e)
	case <-time.After(d):
	}
}

// waitForLimit bounds every condition wait. It is generous because a loaded
// machine (parallel packages, -race) can starve the engine goroutines for
// seconds; a passing run returns as soon as the condition holds.
const waitForLimit = 60 * time.Second

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitForLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// memEngine is an engine whose FIFO is fifo and whose backlog is backlog.
func memEngine(t *testing.T, fifo *memFIFO, backlog *atomic.Int64, bufferMs int, rec *endRecorder) *Engine {
	t.Helper()
	e := NewEngine(EngineOptions{
		FIFOPath:       func(id uuid.UUID) string { return "session-" + id.String() },
		StreamBufferMs: bufferMs,
		OnEnd:          rec.onEnd,
		OpenFIFO:       func(string) (io.WriteCloser, error) { return fifo, nil },
		Backlog:        func(io.Writer) (int, error) { return int(backlog.Load()), nil },
	})
	t.Cleanup(e.Close)
	return e
}

// pcm returns n bytes of PCM whose frame i holds the number i.
func pcm(n int) []byte {
	b := make([]byte, n)
	for i := 0; i+4 <= n; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], uint32(i/4))
	}
	return b
}

const oneSecondPCM = decoder.SampleRate * decoder.BytesPerFrame

// Verifies: IR-PLAY-003, NFR-AUDIO-004 (the heard position is the start plus
// the 48 kHz stereo frames written, minus the FIFO backlog and the stream
// buffer; whole frames only; never decreasing, never below the start).
func TestEnginePositionCountsHeardFrames(t *testing.T) {
	fifo := &memFIFO{}
	var backlog atomic.Int64
	backlog.Store(oneSecondPCM / 10) // 100 ms
	e := memEngine(t, fifo, &backlog, 50, newEndRecorder())
	id := uuid.New()

	// One second and half a frame, then the decode stalls.
	if _, err := e.Play(id, 1, newFakeStream(pcm(oneSecondPCM+2), 1000, nil), 1000); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "one second written", func() bool { return fifo.written() == oneSecondPCM })
	steps := []struct {
		name    string
		backlog int64
		want    int64
	}{
		{"backlog 100 ms, buffer 50 ms", oneSecondPCM / 10, 1000 + 1000 - 100 - 50},
		{"backlog drained", 0, 1000 + 1000 - 50},
		{"never decreases", 10 * oneSecondPCM, 1000 + 1000 - 50},
	}
	for _, st := range steps {
		backlog.Store(st.backlog)
		if got, ok := e.PositionMs(id); !ok || got != st.want {
			t.Errorf("%s: PositionMs = %d, %v, want %d", st.name, got, ok, st.want)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if got := fifo.written(); got != oneSecondPCM {
		t.Errorf("written = %d, want %d: a partial frame was written", got, oneSecondPCM)
	}
	if _, ok := e.PositionMs(uuid.New()); ok {
		t.Error("PositionMs of an unknown session reported a position")
	}
}

// Verifies: FR-AUDIO-003 (BUG-164: nothing of a song is written before its
// speakers have joined, and a pause meanwhile keeps its beginning)
func TestEngineWaitsForTheSpeakers(t *testing.T) {
	fifo := &memFIFO{}
	e := memEngine(t, fifo, &atomic.Int64{}, 0, newEndRecorder())
	id, joined := uuid.New(), make(chan struct{})
	first := newFakeStream(pcm(oneSecondPCM), 1000, nil)
	if _, err := e.PlayWhen(id, 1, first, 0, joined); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if got := fifo.written(); got != 0 {
		t.Fatalf("%d bytes written before the speakers joined", got)
	}
	if ms, ok := e.Pause(id); !ok || ms != 0 || !first.isClosed() {
		t.Errorf("Pause = %d, %v, stream closed %v; want 0, true, true", ms, ok, first.isClosed())
	}
	if _, err := e.PlayWhen(id, 2, newFakeStream(pcm(oneSecondPCM), 1000, nil), 0, joined); err != nil {
		t.Fatal(err)
	}
	close(joined)
	e.Back(id)
	waitFor(t, "the song written from its beginning", func() bool { return fifo.written() == leadMs*bytesPerMs+oneSecondPCM })
}

// Verifies: FR-AUDIO-017 (pause keeps the position: the decode ends, the
// heard position at the pause is kept until the next Play, no end follows).
func TestEnginePauseKeepsPosition(t *testing.T) {
	fifo := &memFIFO{}
	var backlog atomic.Int64
	backlog.Store(oneSecondPCM / 10)
	rec := newEndRecorder()
	e := memEngine(t, fifo, &backlog, 50, rec)
	id := uuid.New()
	s := newFakeStream(pcm(oneSecondPCM), 4096, io.EOF)
	if _, err := e.Play(id, 1, s, 2000); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "written", func() bool { return fifo.written() == oneSecondPCM })

	got, ok := e.Pause(id)
	if want := int64(2000 + 1000 - 100 - 50); !ok || got != want {
		t.Fatalf("Pause = %d, %v, want %d", got, ok, want)
	}
	if !s.isClosed() {
		t.Error("Pause did not close the stream")
	}
	backlog.Store(0) // the FIFO plays out to the lobby clients
	if p, ok := e.PositionMs(id); !ok || p != got {
		t.Errorf("PositionMs after Pause = %d, %v, want %d", p, ok, got)
	}
	if p, ok := e.Pause(id); !ok || p != got {
		t.Errorf("second Pause = %d, %v, want %d", p, ok, got)
	}
	rec.none(t, 100*time.Millisecond)

	// Resume at the kept position.
	if _, err := e.Play(id, 1, newFakeStream(nil, 4096, nil), got); err != nil {
		t.Fatal(err)
	}
	if p, ok := e.PositionMs(id); !ok || p != got {
		t.Errorf("PositionMs after resume = %d, %v, want %d", p, ok, got)
	}
	if _, ok := e.Pause(uuid.New()); ok {
		t.Error("Pause of an unknown session succeeded")
	}
}

// Verifies: IR-PLAY-003, FR-AUDIO-017 (FEAT-040.18: the writer drops the
// FIFO's backlog before it writes again after a replace or a pause of an item
// still playing, but not after the natural end, whose audio played out)
func TestEngineDropsBacklogOnlyOnASwitch(t *testing.T) {
	fifo := &memFIFO{}
	var discards atomic.Int32
	rec := newEndRecorder()
	e := NewEngine(EngineOptions{
		FIFOPath: func(uuid.UUID) string { return "fifo" },
		OnEnd:    rec.onEnd,
		OpenFIFO: func(string) (io.WriteCloser, error) { return fifo, nil },
		Backlog:  func(io.Writer) (int, error) { return 0, nil },
		Discard: func(io.Writer) (int, error) {
			discards.Add(1)
			return 0, nil
		},
	})
	t.Cleanup(e.Close)
	id := uuid.New()
	tok, err := e.Play(id, 1, newFakeStream(pcm(8192), 4096, io.EOF), 0)
	if err != nil {
		t.Fatal(err)
	}
	if end := rec.wait(t, 30*time.Second); end.Token != tok {
		t.Fatalf("end = %+v, want token %d", end, tok)
	}
	// The natural end: the next item follows with no drop.
	if _, err := e.Play(id, 1, newFakeStream(pcm(8192), 4096, nil), 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the next item written", func() bool { return fifo.written() == 2*8192 })
	if n := discards.Load(); n != 0 {
		t.Fatalf("discards after the natural end = %d, want 0", n)
	}
	// next while it plays: one drop before the new item.
	if _, err := e.Play(id, 1, newFakeStream(pcm(8192), 4096, nil), 0); err != nil {
		t.Fatal(err)
	}
	e.Back(id)
	waitFor(t, "the replacing item written", func() bool { return fifo.written() == leadMs*bytesPerMs+3*8192 })
	if n := discards.Load(); n != 1 {
		t.Fatalf("discards after a replace = %d, want 1", n)
	}
	// pause: one more.
	if _, ok := e.Pause(id); !ok {
		t.Fatal("Pause failed")
	}
	waitFor(t, "the drop after the pause", func() bool { return discards.Load() == 2 })
	rec.none(t, 50*time.Millisecond)
}

// Verifies: FR-AUDIO-017 (the natural end is the decoder's clean end of
// file, reported after the heard audio played out of the FIFO and buffer).
func TestEngineCleanEndAfterPlayOut(t *testing.T) {
	fifo := &memFIFO{}
	var backlog atomic.Int64
	backlog.Store(1000)
	rec := newEndRecorder()
	e := memEngine(t, fifo, &backlog, 30, rec)
	id := uuid.New()
	tok, err := e.Play(id, 7, newFakeStream(pcm(oneSecondPCM/10), 4096, io.EOF), 0)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "written", func() bool { return fifo.written() == oneSecondPCM/10 })
	rec.none(t, 100*time.Millisecond) // still in the FIFO
	cleared := time.Now()
	backlog.Store(0)
	end := rec.wait(t, 30*time.Second)
	if waited := time.Since(cleared); waited < 30*time.Millisecond {
		t.Errorf("the end came %v after the FIFO drained, before the 30 ms buffer", waited)
	}
	if end.Token != tok || end.Incarnation != 7 || end.Err != nil {
		t.Errorf("end = %+v, want token %d, incarnation 7, no error", end, tok)
	}
	rec.none(t, 50*time.Millisecond)
}

// Verifies: FR-AUDIO-017 (a read or decode failure in the middle of a file
// ends the item at once, with the decoder's error).
func TestEngineStreamErrorEndsPromptly(t *testing.T) {
	cases := []struct {
		name  string
		end   error
		write error
	}{
		{"decode failure", &decoder.Error{Kind: decoder.KindCorrupt, Reason: "bad frame"}, nil},
		{"FIFO write failure", nil, syscall.EIO},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fifo := &memFIFO{err: tc.write}
			var backlog atomic.Int64
			backlog.Store(oneSecondPCM) // never drains: the end must not wait for it
			rec := newEndRecorder()
			e := memEngine(t, fifo, &backlog, 1000, rec)
			id := uuid.New()
			s := newFakeStream(pcm(8192), 4096, tc.end)
			tok, err := e.Play(id, 1, s, 1000)
			if err != nil {
				t.Fatal(err)
			}
			end := rec.wait(t, 30*time.Second)
			if end.Token != tok || end.Err == nil {
				t.Fatalf("end = %+v, want token %d with an error", end, tok)
			}
			var de *decoder.Error
			if tc.end != nil && (!errors.As(end.Err, &de) || de.Kind != decoder.KindCorrupt) {
				t.Errorf("Err = %v, want the decoder's corrupt error", end.Err)
			}
			if want := int64(1000 + 8192/bytesPerMs); tc.end != nil && end.PositionMs != want {
				t.Errorf("PositionMs = %d, want %d, up to where it was written", end.PositionMs, want)
			}
			if tc.write != nil && !errors.Is(end.Err, syscall.EIO) {
				t.Errorf("Err = %v, want the write error", end.Err)
			}
			if !s.isClosed() {
				t.Error("the failed stream was not closed")
			}
			rec.none(t, 50*time.Millisecond)
		})
	}
}

// Verifies: IR-PLAY-003 (Stop closes the stream and the FIFO, reports no
// end, leaves no writer goroutine, and may be repeated).
func TestEngineStopLeavesNothing(t *testing.T) {
	var backlog atomic.Int64
	backlog.Store(1000)
	rec := newEndRecorder()
	fifos := map[string]*memFIFO{}
	var mu sync.Mutex
	e := NewEngine(EngineOptions{
		FIFOPath:       func(id uuid.UUID) string { return id.String() },
		StreamBufferMs: 10,
		OnEnd:          rec.onEnd,
		OpenFIFO: func(p string) (io.WriteCloser, error) {
			mu.Lock()
			defer mu.Unlock()
			f := &memFIFO{}
			fifos[p] = f
			return f, nil
		},
		Backlog: func(io.Writer) (int, error) { return int(backlog.Load()), nil },
	})
	t.Cleanup(e.Close)

	// One session decoding, one draining its end.
	decoding, draining := uuid.New(), uuid.New()
	ds := newFakeStream(pcm(4096), 4096, nil)
	if _, err := e.Play(decoding, 1, ds, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Play(draining, 1, newFakeStream(pcm(4096), 4096, io.EOF), 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both written", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(fifos) == 2 && fifos[decoding.String()].written() == 4096 && fifos[draining.String()].written() == 4096
	})
	for _, id := range []uuid.UUID{decoding, draining} {
		ss := e.session(id)
		stopped := make(chan struct{})
		go func() { e.Stop(id); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			t.Fatal("Stop did not return")
		}
		select {
		case <-ss.done:
		default:
			t.Error("the writer goroutine is still running after Stop")
		}
		mu.Lock()
		f := fifos[id.String()]
		mu.Unlock()
		if !f.closed {
			t.Error("Stop did not close the FIFO")
		}
		if _, ok := e.PositionMs(id); ok {
			t.Error("the session is still known after Stop")
		}
		e.Stop(id) // idempotent
	}
	if !ds.isClosed() {
		t.Error("Stop did not close the stream")
	}
	backlog.Store(0)
	rec.none(t, 100*time.Millisecond)

	e.Close()
	s := newFakeStream(nil, 1, nil)
	if _, err := e.Play(uuid.New(), 1, s, 0); !errors.Is(err, ErrEngineClosed) || !s.isClosed() {
		t.Errorf("Play after Close = %v, closed %v; want ErrEngineClosed and the stream closed", err, s.isClosed())
	}
}

// Verifies: IR-PLAY-003 (after the reader went away the writer reopens the
// FIFO and continues the same item, whole frames, from the frames not
// written).
func TestEngineReopensAfterReaderGone(t *testing.T) {
	readers := make(chan *io.PipeReader, 4)
	rec := newEndRecorder()
	e := NewEngine(EngineOptions{
		FIFOPath: func(uuid.UUID) string { return "fifo" },
		OnEnd:    rec.onEnd,
		OpenFIFO: func(string) (io.WriteCloser, error) {
			r, w := io.Pipe()
			readers <- r
			return w, nil
		},
	})
	t.Cleanup(e.Close)
	const total = 64 << 10
	tok, err := e.Play(uuid.New(), 1, newFakeStream(pcm(total), 4096, io.EOF), 0)
	if err != nil {
		t.Fatal(err)
	}
	r1 := <-readers
	head := make([]byte, 1002) // 250 frames and half of the next
	if _, err := io.ReadFull(r1, head); err != nil {
		t.Fatal(err)
	}
	_ = r1.Close()

	r2 := <-readers
	rest := make([]byte, total-1000)
	if _, err := io.ReadFull(r2, rest); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(rest); i += 4 {
		if got, want := binary.LittleEndian.Uint32(rest[i:]), uint32(250+i/4); got != want {
			t.Fatalf("second reader frame %d holds %d, want %d", i/4, got, want)
		}
	}
	end := rec.wait(t, 30*time.Second)
	if end.Token != tok || end.Err != nil {
		t.Errorf("end = %+v, want a clean end of token %d", end, tok)
	}
}

// panicStream panics on every Read.
type panicStream struct{ closed atomic.Bool }

func (*panicStream) Read([]byte) (int, error) { panic("decoder boom") }
func (*panicStream) Err() error               { return nil }
func (p *panicStream) Close() error           { p.closed.Store(true); return nil }

// Verifies: NFR-OPS-004 (a panic in the engine's writer is logged and ends
// the item with an error instead of the process; the writer goes on with
// the next item and Stop still returns)
func TestEngineWriterPanicEndsItem(t *testing.T) {
	cases := []struct {
		name          string
		stream        func() PCMStream
		backlogPanics bool
	}{
		{"stream read panics", func() PCMStream { return &panicStream{} }, false},
		{"backlog read panics after the item was fed", func() PCMStream { return newFakeStream(pcm(8192), 4096, io.EOF) }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fifo := &memFIFO{}
			rec := newEndRecorder()
			var panics atomic.Bool
			panics.Store(tc.backlogPanics)
			e := NewEngine(EngineOptions{
				FIFOPath: func(id uuid.UUID) string { return "session-" + id.String() },
				OnEnd:    rec.onEnd,
				OpenFIFO: func(string) (io.WriteCloser, error) { return fifo, nil },
				Backlog: func(io.Writer) (int, error) {
					if panics.Load() {
						panic("backlog boom")
					}
					return 0, nil
				},
				Discard: func(io.Writer) (int, error) { return 0, nil },
			})
			t.Cleanup(e.Close)
			id := uuid.New()
			s := tc.stream()
			tok, err := e.Play(id, 1, s, 0)
			if err != nil {
				t.Fatal(err)
			}
			end := rec.wait(t, 30*time.Second)
			if end.Token != tok || !errors.Is(end.Err, supervise.ErrPanicked) {
				t.Fatalf("end = %+v, want token %d with a panic error", end, tok)
			}
			if ps, ok := s.(*panicStream); ok && !ps.closed.Load() || !ok && !s.(*fakeStream).isClosed() {
				t.Error("the failed stream was not closed")
			}
			rec.none(t, 50*time.Millisecond)

			panics.Store(false)
			tok2, err := e.Play(id, 1, newFakeStream(pcm(4096), 4096, io.EOF), 0)
			if err != nil {
				t.Fatal(err)
			}
			if end := rec.wait(t, 30*time.Second); end.Token != tok2 || end.Err != nil {
				t.Fatalf("next end = %+v, want token %d clean", end, tok2)
			}
			stopped := make(chan struct{})
			go func() { e.Stop(id); close(stopped) }()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("Stop did not return after a writer panic")
			}
		})
	}
}

// Verifies: NFR-OPS-004 (BUG-078: a panic in the backlog reader on a request
// path, a pause or a position read, leaves no lock held: the session answers
// again, plays to its end and stops)
func TestEngineRequestPanicReleasesTheSession(t *testing.T) {
	calls := map[string]func(*Engine, uuid.UUID) (int64, bool){
		"pause":    (*Engine).Pause,
		"position": (*Engine).PositionMs,
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			fifo, rec := &memFIFO{}, newEndRecorder()
			var panics atomic.Bool
			e := NewEngine(EngineOptions{
				FIFOPath: func(id uuid.UUID) string { return "session-" + id.String() },
				OnEnd:    rec.onEnd,
				OpenFIFO: func(string) (io.WriteCloser, error) { return fifo, nil },
				Backlog: func(io.Writer) (int, error) {
					if panics.Load() {
						panic("backlog boom")
					}
					return 0, nil
				},
				Discard: func(io.Writer) (int, error) { return 0, nil },
			})
			id := uuid.New()
			// The stream stays open without more data, so once it is written
			// only the request reads the backlog.
			s := newFakeStream(pcm(oneSecondPCM), 4096, nil)
			if _, err := e.Play(id, 1, s, 1500); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "written", func() bool { return fifo.written() == oneSecondPCM })
			panics.Store(true)
			func() {
				defer func() {
					if recover() == nil {
						t.Error("the backlog reader's panic did not reach the caller")
					}
				}()
				_, _ = call(e, id)
			}()
			panics.Store(false)

			done := make(chan struct{})
			go func() {
				defer close(done)
				if ms, ok := call(e, id); !ok || ms != 2500 {
					t.Errorf("after the panic = %d, %v, want 2500", ms, ok)
				}
				e.Stop(id)
				e.Close()
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the session's lock is still held after the panic")
			}
			if !s.isClosed() {
				t.Error("the stream was not closed")
			}
		})
	}
}
