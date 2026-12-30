package playback

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// ErrLivePipeClosed is Take's answer after Close.
var ErrLivePipeClosed = errors.New("live pipe closed")

// LivePipe reads the FIFO another program writes live sound into (s16le,
// 48 kHz, stereo; the Spotify service's, ADR 0168 point 4), from
// NewLivePipe until Close. What arrives is thrown away, so the writer never
// waits and no old sound is kept, unless a session took it (Take): then it goes
// to that LiveStream, chunk by chunk, and a stream that is not read holds the
// writer back. It never waits for the other program: the FIFO may not exist
// yet, have no writer, or be made again at any time. It is safe for concurrent
// use.
type LivePipe struct {
	path   string
	log    *slog.Logger
	cancel context.CancelFunc
	ctx    context.Context // ends with Close
	wake   chan struct{}   // a new stream waits (buffered, 1)
	done   chan struct{}   // closed when the reader returned

	mu     sync.Mutex
	f      *os.File    // the open FIFO; nil: none
	stream *LiveStream // the stream that gets the sound; nil: none
	taken  bool        // stream is new: the reader has not dropped the old sound yet
}

// LiveStream is the sound of a LivePipe from Take on, for Engine.PlayLive. Its
// end of file means that the writer went away or made the FIFO again; the
// caller may then take a new one.
type LiveStream struct {
	r         *io.PipeReader
	w         *io.PipeWriter
	ready     chan struct{} // closed once the old sound is dropped
	closed    chan struct{}
	closeOnce sync.Once
}

// Read waits while the writer sends nothing.
func (s *LiveStream) Read(p []byte) (int, error) { return s.r.Read(p) }

// Err is always nil: a live stream only ends.
func (*LiveStream) Err() error { return nil }

// Close gives the pipe back to the drain. It ends a waiting Read.
func (s *LiveStream) Close() error {
	s.closeOnce.Do(func() {
		_ = s.r.Close()
		close(s.closed)
	})
	return nil
}

// Closed is closed once Close was called, which the engine does at every end of
// the stream.
func (s *LiveStream) Closed() <-chan struct{} { return s.closed }

// NewLivePipe starts draining the FIFO at path, which need not exist yet.
func NewLivePipe(path string, log *slog.Logger) *LivePipe {
	ctx, cancel := context.WithCancel(context.Background())
	p := &LivePipe{
		path: path, log: logging.OrDiscard(log), ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		supervise.Loop(ctx, p.log, "live pipe", p.run)
	}()
	return p
}

// Take returns the sound that is written from now on, starting on a whole
// frame. A stream taken before ends. The error is ErrLivePipeClosed.
func (p *LivePipe) Take() (*LiveStream, error) {
	r, w := io.Pipe()
	s := &LiveStream{r: r, w: w, ready: make(chan struct{}), closed: make(chan struct{})}
	p.mu.Lock()
	old := p.stream
	p.stream, p.taken = s, true
	if p.f != nil {
		_ = p.f.SetReadDeadline(time.Unix(1, 0)) // ends the reader's wait
	}
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
	select {
	case <-s.ready:
	case <-s.closed: // another Take
	case <-p.done:
		return nil, ErrLivePipeClosed
	}
	return s, nil
}

// Close ends the reader and the stream taken, and returns once both have.
func (p *LivePipe) Close() {
	p.cancel()
	p.mu.Lock()
	if p.f != nil {
		_ = p.f.SetReadDeadline(time.Unix(1, 0))
	}
	s := p.stream
	p.mu.Unlock()
	if s != nil {
		_ = s.w.Close() // also ends a chunk that the stream has not read
	}
	<-p.done
}

// liveInput is the reader's own state of the open FIFO.
type liveInput struct {
	f *os.File
	// at counts the bytes of the frame that began, skip those still to be
	// dropped before a new stream starts on a whole frame.
	at, skip int
	// heard: the present writer sent something.
	heard bool
	// failed: the FIFO could not be read, which was logged.
	failed bool
}

func (p *LivePipe) run(ctx context.Context) {
	in := &liveInput{}
	defer p.closeInput(in)
	buf := make([]byte, engineChunk)
	for {
		s, isNew, ok := p.next()
		if !ok {
			return
		}
		if isNew {
			p.dropOld(in)
			close(s.ready)
		}
		data, ended, wait := p.read(in, buf)
		if len(data) > 0 {
			p.deliver(s, data)
		}
		if ended {
			p.end(s)
		}
		if wait {
			select {
			case <-time.After(fifoCheckEvery):
			case <-p.wake:
			case <-ctx.Done():
			}
		}
	}
}

// next returns the stream to feed (nil: none) and whether it is new. It sets
// how long the next read waits, before a Take or Close can shorten that. ok is
// false once the pipe is closed.
func (p *LivePipe) next() (s *LiveStream, isNew, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return nil, false, false
	}
	if p.f != nil {
		_ = p.f.SetReadDeadline(time.Now().Add(fifoCheckEvery))
	}
	s, isNew = p.stream, p.taken
	p.taken = false
	return s, isNew, true
}

// dropOld drops what the FIFO holds, and marks the rest of a frame of which a
// part is gone.
func (p *LivePipe) dropOld(in *liveInput) {
	if in.f == nil {
		return
	}
	n, err := fifoDiscard(in.f)
	if err != nil {
		p.log.Warn("live pipe not emptied", "path", p.path, "error", err)
	}
	in.count(n)
	in.skip = (decoder.BytesPerFrame - in.at) % decoder.BytesPerFrame
}

// count notes n bytes read.
func (in *liveInput) count(n int) {
	in.at = (in.at + n) % decoder.BytesPerFrame
	in.heard = in.heard || n > 0
}

// read reads once, opening the FIFO first. ended: a writer that sent something
// went away, or the FIFO at the path is another one now. wait: there is nothing
// to read for the moment.
func (p *LivePipe) read(in *liveInput, buf []byte) (data []byte, ended, wait bool) {
	if in.f == nil {
		f, err := openLiveFIFO(p.path)
		if err != nil {
			if !in.failed && !errors.Is(err, fs.ErrNotExist) {
				in.failed = true
				p.log.Warn("live pipe not opened; trying again", "path", p.path, "error", err)
			}
			return nil, false, true
		}
		*in = liveInput{f: f}
		p.mu.Lock()
		p.f = f
		p.mu.Unlock()
		return nil, false, false // next sets the deadline of its first read
	}
	n, err := in.f.Read(buf)
	if n > 0 {
		skip := min(in.skip, n)
		in.count(n)
		in.skip -= skip
		return buf[skip:n], false, false
	}
	ended = in.heard
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		if !fifoReplaced(p.path, in.f) {
			return nil, false, false
		}
		p.closeInput(in)
		return nil, ended, false
	case errors.Is(err, io.EOF):
		// No writer. The next one starts on a whole frame.
		in.at, in.skip, in.heard = 0, 0, false
		if fifoReplaced(p.path, in.f) {
			p.closeInput(in)
			return nil, ended, false
		}
		return nil, ended, true
	}
	p.log.Warn("live pipe not read; opening it again", "path", p.path, "error", err)
	p.closeInput(in)
	return nil, ended, true
}

func (p *LivePipe) closeInput(in *liveInput) {
	if in.f == nil {
		return
	}
	p.mu.Lock()
	p.f = nil
	p.mu.Unlock()
	_ = in.f.Close()
	*in = liveInput{}
}

// deliver hands data to s and returns once s read all of it or is closed.
// Without a stream, and for a stream that another has replaced since the read,
// data is thrown away.
func (p *LivePipe) deliver(s *LiveStream, data []byte) {
	p.mu.Lock()
	current := s != nil && p.stream == s
	p.mu.Unlock()
	if !current {
		return
	}
	if _, err := s.w.Write(data); err != nil {
		p.end(s)
	}
}

// end ends s, if it is not nil, and drains again.
func (p *LivePipe) end(s *LiveStream) {
	if s == nil {
		return
	}
	_ = s.w.Close()
	p.mu.Lock()
	if p.stream == s {
		p.stream = nil
	}
	p.mu.Unlock()
}
