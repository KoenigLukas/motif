package playback

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// The real file source (ADR 0073 points 4 to 6): one Engine per server feeds
// the decoded PCM of each file session's current item into the session's
// snapserver FIFO, one writer goroutine per session, paced by the pipe. The
// heard media position and the natural end come from what the writer wrote
// and what is still in the FIFO and the stream buffer, not from the wall
// clock. The Engine has no database access and no snapserver control: the
// caller moves the clients to lobby around Play and Pause (internal/audio)
// and maps an ItemEnd to its advance (ADR 0066's rules).

// PCMStream is a decode in progress: raw PCM, signed 16-bit little-endian,
// interleaved stereo, 48 kHz (NFR-AUDIO-004). *decoder.Stream satisfies it.
// Read is used by one goroutine; Close may be called from any goroutine,
// also while Read blocks, and more than once.
type PCMStream interface {
	Read(p []byte) (int, error)
	Err() error
	Close() error
}

// ItemEnd reports that the heard audio of an item ended (Err nil: a clean end
// of file, after it played out) or that its source failed (Err the
// *decoder.Error of the stream, or a FIFO write failure; FR-AUDIO-017).
type ItemEnd struct {
	SessionID   uuid.UUID
	Incarnation int64
	// Token is the one Play returned for the item.
	Token uint64
	// PositionMs is the media position up to which the item was written: an
	// item opened again there goes on without a gap or a repeat.
	PositionMs int64
	Err        error
}

// EngineOptions configures an Engine.
type EngineOptions struct {
	// FIFOPath is the session's snapserver FIFO (ADR 0073 point 4).
	FIFOPath func(sessionID uuid.UUID) string
	// StreamBufferMs is snapserver's stream buffer: audio that left the
	// FIFO but is not heard yet.
	StreamBufferMs int
	// OnEnd is called once per Play token whose item ended or failed, on
	// its own goroutine. nil: ends are not reported.
	OnEnd func(ItemEnd)
	// Follow returns the stream to write right behind the item with token,
	// whose stream has just ended cleanly, so that no silence is heard
	// between them (ADR 0167); the engine owns it from then on, and Adopt
	// makes it the current item. false: nothing is ready. It must not block.
	// nil: nothing ever follows.
	Follow func(sessionID uuid.UUID, token uint64) (PCMStream, bool)
	// Now is the clock for logs; nil: time.Now.
	Now func() time.Time
	// Log receives the FIFO outages; nil: discarded.
	Log *slog.Logger
	// OpenFIFO opens the FIFO for writing. It must not block; on an error
	// (the FIFO does not exist yet, or an injected writer has no reader) the
	// writer retries with a backoff. nil: the real FIFO, opened
	// O_RDWR|O_NONBLOCK so it never waits for snapserver (see openFIFO), its
	// pipe set to FIFOPipeSize.
	OpenFIFO func(path string) (io.WriteCloser, error)
	// Backlog returns the bytes written to w that its reader has not read
	// yet. nil: FIONREAD on an *os.File, 0 for any other writer.
	Backlog func(w io.Writer) (int, error)
	// Discard reads and drops the bytes in w's pipe that its reader has not
	// read yet, without blocking, and returns how many it dropped. The
	// writer calls it when an item is replaced or paused, before it writes
	// again, so the next item is not heard behind the old one's tail. nil:
	// non-blocking reads on an *os.File until the pipe is empty (bounded),
	// nothing for any other writer.
	Discard func(w io.Writer) (int, error)
	// StallTimeout ends an item with an error (source_error, FR-AUDIO-017)
	// when its audio makes no progress this long: a write that stays parked
	// on a full pipe, or a backlog that does not shrink while the item plays
	// out (snapserver stopped reading). Only writers with a write deadline
	// (the real FIFO, an *os.File) are watched. 0: 10 s.
	StallTimeout time.Duration
}

// StartWait is the longest an item waits for its session's speakers (PlayWhen).
const StartWait = 5 * time.Second

// DefaultStallTimeout is EngineOptions.StallTimeout's default.
const DefaultStallTimeout = 10 * time.Second

// FIFOPipeSize is the pipe buffer the engine asks for on a real FIFO
// (F_SETPIPE_SZ; Linux's default, set so the backlog, and with it the delay
// between writing and hearing, is known): 64 KiB, about 341 ms of PCM.
const FIFOPipeSize = 64 << 10

const (
	// bytesPerMs is the PCM rate: 48 frames of 4 bytes per millisecond.
	bytesPerMs = decoder.SampleRate / 1000 * decoder.BytesPerFrame
	// engineChunk is the most the writer reads and writes at once (about
	// 21 ms), a multiple of the frame size and Linux's PIPE_BUF: such a
	// write to a FIFO is atomic, so no byte is in the pipe before it is
	// counted as written, and the backlog never hides a partial write.
	engineChunk = 4096
	// Waits of the writer: the FIFO reopen backoff and the shortest wait
	// for the backlog to play out.
	fifoRetryFirst    = 20 * time.Millisecond
	fifoRetryLongest  = 500 * time.Millisecond
	drainShortestWait = 5 * time.Millisecond
	drainLongestWait  = 250 * time.Millisecond
	// fifoCheckEvery is the longest a write parks on a full pipe before the
	// writer checks for a cancel, a replaced FIFO file and a stall.
	fifoCheckEvery = 250 * time.Millisecond
)

// ErrEngineClosed is Play's answer after Close.
var ErrEngineClosed = errors.New("playback engine closed")

// Engine feeds the sessions' FIFOs: file items (Play) and the Bluetooth
// capture (PlayLive). It is safe for concurrent use.
type Engine struct {
	fifoPath func(uuid.UUID) string
	bufferMs int64
	onEnd    func(ItemEnd)
	follow   func(uuid.UUID, uint64) (PCMStream, bool)
	now      func() time.Time
	log      *slog.Logger
	open     func(string) (io.WriteCloser, error)
	backlog  func(io.Writer) (int, error)
	discard  func(io.Writer) (int, error)
	stall    time.Duration
	check    time.Duration // the longest parked write, see fifoCheckEvery

	mu       sync.Mutex
	sessions map[uuid.UUID]*engineSession
	token    uint64
	closed   bool
}

// engineSession is one session's writer. Its fields after mu are guarded by
// mu; the writer goroutine reads and writes the FIFO without it.
type engineSession struct {
	id   uuid.UUID
	path string
	wake chan struct{} // a new current item (buffered, 1)
	quit chan struct{} // closed by Stop
	done chan struct{} // closed when the writer goroutine returned
	// drains are the play-outs that run beside the writer (startFollower).
	drains sync.WaitGroup

	mu  sync.Mutex
	cur *engineItem // the current item; nil while paused
	// after is written behind cur, whose stream has ended, until Adopt makes
	// it the current item.
	after   *engineItem
	paused  bool
	keptMs  int64 // the heard position at the pause
	w       io.WriteCloser
	stopped bool
	// flush: an item was replaced or paused before its audio played out;
	// the writer drops the FIFO's backlog before it writes again.
	flush bool
	// stale: the reader may still hold the last ms of such an item; the next
	// one starts with a lead (engine_lead.go).
	stale bool
}

// engineItem is one Play, or an item that follows one (Follow).
type engineItem struct {
	token       uint64
	incarnation int64
	s           PCMStream
	startMs     int64
	// ready, when set, is closed once the item may be written (PlayWhen).
	ready <-chan struct{}
	// live marks a live stream (PlayLive): its end is never reported and
	// its tail is not waited for.
	live bool
	// lead is the silence written before the item, in bytes; led is closed
	// once it was read, back by Back. Set before the item plays; 0 and nil
	// for an item without one (engine_lead.go).
	lead       int64
	led, back  chan struct{}
	backOnce   sync.Once
	cancel     chan struct{} // closed (cancelItem) when replaced, paused or stopped
	cancelOnce sync.Once
	closeOnce  sync.Once

	// Guarded by the session's mu.
	written int64 // bytes of this item written into the FIFO, its lead included
	lastMs  int64 // the last position reported, which never decreases
	fed     bool  // the writer is done with it
	ended   bool  // its end was decided (reported or not)
	endErr  error // why it ended before Adopt, which then reports it
}

func (it *engineItem) closeStream() { it.closeOnce.Do(func() { _ = it.s.Close() }) }

// cancelItem cancels the item; it is safe to call more than once.
func (it *engineItem) cancelItem() { it.cancelOnce.Do(func() { close(it.cancel) }) }

func (it *engineItem) canceled() bool {
	select {
	case <-it.cancel:
		return true
	default:
		return false
	}
}

// NewEngine returns an engine with no sessions.
func NewEngine(opts EngineOptions) *Engine {
	e := &Engine{
		fifoPath: opts.FIFOPath,
		bufferMs: int64(max(opts.StreamBufferMs, 0)),
		onEnd:    opts.OnEnd,
		follow:   opts.Follow,
		now:      opts.Now,
		log:      opts.Log,
		open:     opts.OpenFIFO,
		backlog:  opts.Backlog,
		discard:  opts.Discard,
		stall:    opts.StallTimeout,
		sessions: map[uuid.UUID]*engineSession{},
	}
	if e.discard == nil {
		e.discard = fifoDiscard
	}
	if e.stall <= 0 {
		e.stall = DefaultStallTimeout
	}
	e.check = min(fifoCheckEvery, max(e.stall/4, time.Millisecond))
	if e.now == nil {
		e.now = time.Now
	}
	e.log = logging.OrDiscard(e.log)
	if e.open == nil {
		e.open = openFIFO
	}
	if e.backlog == nil {
		e.backlog = fifoBacklog
	}
	return e
}

// Play makes s the session's current item, heard from startMs on (FR-AUDIO-017:
// a resume passes the kept position). An item already playing is closed and
// replaced (next, previous, repeat; the caller moved the clients to lobby
// first): the writer drops what it left in the FIFO before it writes the new
// item (FEAT-040.18), so the new item is heard from its own first frame and
// its position counts only its own frames. The new item then waits until the
// caller moved the clients back (AwaitLead, Back). An item that already ended (its
// audio played out: the natural end) leaves nothing to drop. The engine owns
// s from here and closes it. The token names the item in its ItemEnd.
func (e *Engine) Play(sessionID uuid.UUID, incarnation int64, s PCMStream, startMs int64) (uint64, error) {
	return e.play(sessionID, incarnation, s, startMs, false, nil)
}

// PlayWhen is Play for an item whose first frame waits until ready is closed,
// StartWait at most: what is written before the speakers of a new session have
// joined is heard by nobody (ADR 0175). A nil ready does not wait.
func (e *Engine) PlayWhen(sessionID uuid.UUID, incarnation int64, s PCMStream, startMs int64, ready <-chan struct{}) (uint64, error) {
	return e.play(sessionID, incarnation, s, startMs, false, ready)
}

// PlayLive makes s the session's current item as a live stream: the
// Bluetooth capture of ADR 0077 point 6, or a LivePipe's sound, which has no
// queue, no position and no natural end. Unlike Play it never starts a session: the session must be
// known (Add), else ErrUnknownSession, so an upload that raced the session's
// Stop cannot bring back a writer for a session that ended (review D-3 of
// FEAT-044.6). It replaces a current file item as Play does, dropping what
// that item left in the FIFO. A live item it replaces keeps its backlog: that
// is the capture audio that reached the server just before, which still
// plays (client-api.yaml uploadCaptureAudio); in the capture upload's flow
// the old upload has also ended its stream before the new one plays. A live
// stream's end is never reported (no ItemEnd, so no advance and no source
// error, FR-AUDIO-016: the source state follows the capture node's events,
// not the upload): at the end of its input the writer stops at once and
// leaves what it wrote to play out; a decode or FIFO failure ends it the
// same way and is only logged. A stream that sends nothing (a paused phone)
// only keeps the writer waiting in Read: the stall watchdog watches writes
// and the play-out of a finished item, never the input. The caller learns of
// the end through its own stream (Read's error, Close).
func (e *Engine) PlayLive(sessionID uuid.UUID, s PCMStream) (uint64, error) {
	return e.play(sessionID, 0, s, 0, true, nil)
}

// ErrUnknownSession is PlayLive's answer for a session the engine does not
// know: never added, or stopped since.
var ErrUnknownSession = errors.New("playback engine: unknown session")

// Add makes the session known to the engine, with an idle writer until its
// first item. A live stream needs it (PlayLive); Play adds a session itself.
// Adding a known session, or adding after Close, does nothing.
func (e *Engine) Add(sessionID uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if _, ok := e.sessions[sessionID]; !ok {
		e.addLocked(sessionID)
	}
}

// addLocked starts the session's writer; e.mu is held.
func (e *Engine) addLocked(sessionID uuid.UUID) *engineSession {
	ss := &engineSession{
		id:   sessionID,
		path: e.fifoPath(sessionID),
		wake: make(chan struct{}, 1),
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	e.sessions[sessionID] = ss
	go e.run(ss)
	return ss
}

// newItemLocked is an item with the next token; e.mu is held.
func (e *Engine) newItemLocked(incarnation int64, s PCMStream, startMs int64, live bool) *engineItem {
	e.token++
	return &engineItem{token: e.token, incarnation: incarnation, s: s, startMs: startMs, lastMs: startMs, live: live, cancel: make(chan struct{})}
}

func (e *Engine) play(sessionID uuid.UUID, incarnation int64, s PCMStream, startMs int64, live bool, ready <-chan struct{}) (uint64, error) {
	if s == nil {
		return 0, errors.New("playback engine: no stream")
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		_ = s.Close()
		return 0, ErrEngineClosed
	}
	if _, ok := e.sessions[sessionID]; live && !ok {
		e.mu.Unlock()
		_ = s.Close()
		return 0, ErrUnknownSession
	}
	it := e.newItemLocked(incarnation, s, max(startMs, 0), live)
	it.ready = ready
	ss, ok := e.sessions[sessionID]
	if !ok {
		ss = e.addLocked(sessionID)
	}
	ss.mu.Lock()
	// Play holds e.mu, and Stop and Close remove a session under e.mu before
	// they stop it, so a session found here is never stopped.
	old := ss.cur
	if old != nil {
		old.cancelItem()
		// A live item replacing a live one keeps the old capture's tail
		// (PlayLive).
		if keepTail := live && old.live; !old.ended && !keepTail {
			ss.replacedLocked()
		}
	}
	after := ss.dropAfterLocked()
	if ss.stale && !live {
		it.addLead()
	}
	ss.stale = false
	ss.cur, ss.paused, ss.keptMs = it, false, 0
	ss.mu.Unlock()
	e.mu.Unlock()
	if old != nil {
		old.closeStream()
	}
	if after != nil {
		after.closeStream()
	}
	select {
	case ss.wake <- struct{}{}:
	default:
	}
	return it.token, nil
}

// Pause closes the session's current stream (ending the decode), stops
// writing and returns the heard position at this moment; PositionMs keeps
// returning it until the next Play (FR-AUDIO-017). Pausing a paused session
// returns the kept position. false: the engine has no such session.
func (e *Engine) Pause(sessionID uuid.UUID) (int64, bool) {
	ss := e.session(sessionID)
	if ss == nil {
		return 0, false
	}
	return e.pause(ss)
}

// pause is Pause on a session found under e.mu, which may have been stopped
// since.
func (e *Engine) pause(ss *engineSession) (int64, bool) {
	ms, ok, it, after := e.pauseItem(ss)
	if it == nil {
		return ms, ok
	}
	it.closeStream()
	if after != nil {
		after.closeStream()
	}
	select {
	case ss.wake <- struct{}{}:
	default:
	}
	return ms, ok
}

// pauseItem is the part of pause under the session's lock: it stores the
// position and returns the item it paused and the one written behind it, whose
// streams the caller closes; nil when there was nothing to pause. The lock is released by defer, so no panic
// of the backlog reader leaves it held.
func (e *Engine) pauseItem(ss *engineSession) (ms int64, ok bool, it, after *engineItem) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.stopped {
		// A Stop or Close raced this Pause (session found before e.mu was
		// released, stopped since): the session is gone.
		return 0, false, nil, nil
	}
	if ss.paused || ss.cur == nil {
		return ss.keptMs, ss.paused, nil, nil
	}
	it = ss.cur
	ms = e.heardLocked(ss, it)
	it.cancelItem()
	if !it.ended {
		// What is still in the FIFO lies after the kept position: a resume
		// plays it again from there, so the writer drops it.
		ss.replacedLocked()
	}
	after = ss.dropAfterLocked()
	ss.cur, ss.paused, ss.keptMs = nil, true, ms
	return ms, true, it, after
}

// PositionMs is the heard media position of the session's current item: its
// start position plus the frames written, minus the FIFO backlog and the
// stream buffer (ADR 0073 point 5). It is never below the start position
// (audio still in the FIFO or the buffer when an item starts is the previous
// item's, or silence) and never decreases for one item. It is the raw heard
// position: the caller clamps it at a known duration (FR-AUDIO-022). Paused:
// the position kept by Pause. false: the engine has no such session.
func (e *Engine) PositionMs(sessionID uuid.UUID) (int64, bool) {
	ss := e.session(sessionID)
	if ss == nil {
		return 0, false
	}
	return e.position(ss)
}

// position is PositionMs on a session found under e.mu, which may have been
// stopped since.
func (e *Engine) position(ss *engineSession) (int64, bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.stopped {
		return 0, false
	}
	if ss.paused {
		return ss.keptMs, true
	}
	if ss.cur == nil {
		return 0, false
	}
	return e.heardLocked(ss, ss.cur), true
}

// Stop ends the session's feed: it closes the stream and the FIFO writer and
// forgets the session, and returns once its writer goroutine has. No ItemEnd
// follows. Stopping an unknown session does nothing.
func (e *Engine) Stop(sessionID uuid.UUID) {
	e.mu.Lock()
	ss, ok := e.sessions[sessionID]
	if ok {
		delete(e.sessions, sessionID)
	}
	e.mu.Unlock()
	if ok {
		e.stop(ss)
	}
}

// Close stops every session; later Plays answer ErrEngineClosed.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	all := make([]*engineSession, 0, len(e.sessions))
	for id, ss := range e.sessions {
		all = append(all, ss)
		delete(e.sessions, id)
	}
	e.mu.Unlock()
	for _, ss := range all {
		e.stop(ss)
	}
}

func (e *Engine) stop(ss *engineSession) {
	ss.mu.Lock()
	ss.stopped = true
	it := ss.cur
	if it != nil {
		it.cancelItem()
	}
	after := ss.dropAfterLocked()
	// No current item stays behind: a Pause or PositionMs that found the
	// session before it was removed sees it stopped and empty.
	ss.cur, ss.paused, ss.keptMs = nil, false, 0
	w := ss.w
	ss.w = nil
	ss.mu.Unlock()
	close(ss.quit)
	if it != nil {
		it.closeStream()
	}
	if after != nil {
		after.closeStream()
	}
	if w != nil {
		_ = w.Close() // also ends a Write blocked on a full pipe
	}
	<-ss.done
}

func (e *Engine) session(id uuid.UUID) *engineSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions[id]
}

// heardLocked computes the current item's heard position; ss.mu is held. What
// was written behind the item counts too, up to the item's end.
func (e *Engine) heardLocked(ss *engineSession, it *engineItem) int64 {
	var backlog int64
	if ss.w != nil {
		if n, err := e.backlog(ss.w); err == nil && n > 0 {
			backlog = int64(n)
		}
	}
	behind := int64(0)
	if ss.after != nil {
		behind = ss.after.written
	}
	heard := max(it.soundLocked()+behind-backlog, 0)
	ms := it.startMs + min(heard/bytesPerMs-e.bufferMs, it.soundLocked()/bytesPerMs)
	ms = max(ms, it.startMs, it.lastMs)
	it.lastMs = ms
	return ms
}

// run is a session's writer goroutine: it feeds the current item, then waits
// for the next one.
func (e *Engine) run(ss *engineSession) {
	defer close(ss.done)
	defer ss.drains.Wait()
	for {
		it, w, flush := e.next(ss)
		if flush {
			// The replaced or paused item's writes are over (this goroutine
			// made them, each at most PIPE_BUF and atomic), so the pipe now
			// holds only its whole frames.
			_ = supervise.Recover(e.log, "playback engine backlog drop", func() error {
				if n, err := e.discard(w); n > 0 || err != nil {
					e.log.Debug("session FIFO backlog dropped", "session_id", ss.id, "bytes", n, "error", err)
				}
				return nil
			})
		}
		if it == nil {
			select {
			case <-ss.wake:
				continue
			case <-ss.quit:
				return
			}
		}
		e.feedRecovered(ss, it)
	}
}

// replacedLocked notes that an item was replaced or paused while it played;
// ss.mu is held.
func (ss *engineSession) replacedLocked() { ss.flush, ss.stale = true, true }

// next takes the writer's next item (nil: none, or it is fed): the one behind
// the current item when there is one, else the current item; with it come
// its FIFO writer and whether to drop the backlog first. The lock is released
// by defer, so no panic leaves it held.
func (e *Engine) next(ss *engineSession) (it *engineItem, w io.WriteCloser, flush bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	it = ss.cur
	if ss.after != nil {
		it = ss.after
	}
	if it != nil && it.fed {
		it = nil
	}
	w = ss.w
	flush = ss.flush && w != nil
	ss.flush = false
	return it, w, flush
}

// feedRecovered feeds it. A panic in the feed (in the stream, the FIFO
// writer or the backlog reader) is logged and ends the item with an error
// wrapping supervise.ErrPanicked, reported like a source failure; its stream
// is closed and never resumed mid-way. The next item starts on a dropped
// backlog, so a partial frame of the failed item does not misalign it. The
// writer itself is never restarted: it goes on with the next item.
func (e *Engine) feedRecovered(ss *engineSession, it *engineItem) {
	err := supervise.Recover(e.log, "playback engine writer", func() error {
		e.feed(ss, it)
		return nil
	})
	if err == nil {
		return
	}
	ss.mu.Lock()
	ss.flush = true
	ss.mu.Unlock()
	e.finish(ss, it, err)
}

// feed writes one item into the FIFO until it ends, fails or is replaced.
func (e *Engine) feed(ss *engineSession, it *engineItem) {
	if !e.await(it) {
		e.release(ss, it)
		return
	}
	if it.lead > 0 {
		if err := e.leadIn(ss, it); err != nil {
			e.finish(ss, it, err)
			return
		}
	}
	buf := make([]byte, engineChunk)
	fill := 0
	for {
		if it.canceled() {
			e.release(ss, it)
			return
		}
		n, rerr := it.s.Read(buf[fill:])
		fill += n
		whole := fill - fill%decoder.BytesPerFrame
		if whole > 0 {
			if err := e.write(ss, it, buf[:whole]); err != nil {
				e.finish(ss, it, err)
				return
			}
			if it.canceled() {
				e.release(ss, it)
				return
			}
			fill = copy(buf, buf[whole:fill])
		}
		if rerr == nil {
			continue
		}
		if it.canceled() {
			e.release(ss, it)
			return
		}
		if errors.Is(rerr, io.EOF) && it.s.Err() == nil {
			// A clean end: a trailing partial frame is dropped.
			if it.live {
				// A live stream's tail plays out by itself; nothing waits
				// for it and nothing is reported (PlayLive).
				e.finish(ss, it, nil)
				return
			}
			if !e.startFollower(ss, it) {
				e.drain(ss, it)
			}
			return
		}
		err := it.s.Err()
		if err == nil {
			err = rerr
		}
		e.finish(ss, it, err)
		return
	}
}

// await waits until the item may be written (PlayWhen); false when it was
// canceled meanwhile.
func (e *Engine) await(it *engineItem) bool {
	if it.ready == nil {
		return true
	}
	t := time.NewTimer(StartWait)
	defer t.Stop()
	select {
	case <-it.ready:
	case <-t.C:
	case <-it.cancel:
		return false
	}
	return true
}

// write writes p, whole frames, into the FIFO, opening it first. A write
// parked on a full pipe wakes every e.check (on a writer with a write
// deadline, the real FIFO) to check for a cancel, for a FIFO file replaced
// or deleted under the open descriptor (then it reopens the path and writes
// the frames not written into the new FIFO) and for a stall: no byte written
// for e.stall ends the item with an error. An injected writer whose reader
// went away (EPIPE, io.ErrClosedPipe; the real FIFO, opened O_RDWR, never
// reports it) is reopened and the frames not written are written again, from
// the frame boundary. It returns nil also when the item was canceled
// meanwhile, and an error the writer cannot recover from.
func (e *Engine) write(ss *engineSession, it *engineItem, p []byte) error {
	off := 0
	progress := time.Now()
	for off < len(p) {
		w := e.writer(ss, it)
		if w == nil {
			return nil // canceled or stopped
		}
		timed := false
		if d, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
			timed = d.SetWriteDeadline(time.Now().Add(e.check)) == nil
		}
		n, err := w.Write(p[off:])
		off += n
		ss.mu.Lock()
		it.written += int64(n)
		ss.mu.Unlock()
		if n > 0 {
			progress = time.Now()
		}
		if err == nil {
			continue
		}
		if it.canceled() {
			return nil
		}
		if timed && errors.Is(err, os.ErrDeadlineExceeded) {
			if fifoReplaced(ss.path, w) {
				e.log.Warn("session FIFO file replaced, reopening", "session_id", ss.id)
				off -= e.dropWriter(ss, it, w)
				progress = time.Now()
				continue
			}
			if time.Since(progress) >= e.stall {
				return fmt.Errorf("writing the session FIFO: no progress for %s (its reader stopped reading)", e.stall)
			}
			continue
		}
		if !readerGone(err) {
			return fmt.Errorf("writing the session FIFO: %w", err)
		}
		// Only an injected writer gets here.
		e.log.Warn("session FIFO writer's reader gone, reopening", "session_id", ss.id)
		// The frames still in the dead pipe and in the reader's buffer are
		// lost with it and are not sent again, so they stay counted in
		// it.written: the position then jumps ahead by that much, which is
		// right, because the next reader's first frame is the one after them
		// (review D-7, accepted; subtracting the backlog would make the
		// position lag the audio).
		off -= e.dropWriter(ss, it, w)
	}
	return nil
}

// dropWriter closes w and forgets it, so the next write opens the FIFO path
// again. A partial frame written to w is taken back from it.written (the
// next FIFO gets that frame whole); dropWriter returns its length.
func (e *Engine) dropWriter(ss *engineSession, it *engineItem, w io.WriteCloser) int {
	ss.mu.Lock()
	if ss.w == w {
		ss.w = nil
	}
	part := it.written % decoder.BytesPerFrame
	it.written -= part
	ss.mu.Unlock()
	_ = w.Close()
	return int(part)
}

// fifoReplaced reports that the FIFO file at path is no longer the one w has
// open (its device and inode differ, or path does not exist any more). false
// for a writer that is no *os.File, and when either stat fails otherwise.
func fifoReplaced(path string, w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	open, err := f.Stat()
	if err != nil {
		return false
	}
	cur, err := os.Stat(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return !os.SameFile(open, cur)
}

// writer returns the open FIFO writer, opening it while the item stays
// current; nil once the item was canceled.
func (e *Engine) writer(ss *engineSession, it *engineItem) io.WriteCloser {
	wait := fifoRetryFirst
	var since time.Time
	for {
		ss.mu.Lock()
		w := ss.w
		ss.mu.Unlock()
		if w != nil {
			return w
		}
		if it.canceled() {
			return nil
		}
		w, err := e.open(ss.path)
		if err == nil {
			ss.mu.Lock()
			if ss.stopped || it.canceled() {
				ss.mu.Unlock()
				_ = w.Close()
				return nil
			}
			ss.w = w
			ss.mu.Unlock()
			if !since.IsZero() {
				e.log.Info("session FIFO open", "session_id", ss.id, "waited", e.now().Sub(since).Round(time.Millisecond).String())
			}
			return w
		}
		if since.IsZero() {
			since = e.now()
			e.log.Info("waiting for the session FIFO reader", "session_id", ss.id, "error", err)
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-it.cancel:
			t.Stop()
			return nil
		}
		wait = min(wait*2, fifoRetryLongest)
	}
}

// drain waits until the item's audio left the FIFO and the stream buffer
// (ADR 0073 point 5), then reports its clean end. A canceled item reports
// nothing. A FIFO file replaced or deleted meanwhile holds the item's tail in
// a pipe nobody reads: the writer reopens the path (the tail is lost) and the
// item ends. A backlog that does not shrink for e.stall on a writer with a
// write deadline (snapserver stopped reading) ends the item with an error.
// While another item is written behind this one, the writer reopens a
// replaced FIFO, and only the bytes before that item's count here.
func (e *Engine) drain(ss *engineSession, it *engineItem) {
	ss.mu.Lock()
	it.fed = true
	ss.mu.Unlock()
	least, since := -1, time.Now()
	for {
		w, backlog, followed := e.backlogOf(ss, it)
		if backlog <= 0 {
			break
		}
		if !followed && fifoReplaced(ss.path, w) {
			e.log.Warn("session FIFO file replaced, reopening", "session_id", ss.id)
			e.dropWriter(ss, it, w)
			if nw, err := e.open(ss.path); err == nil {
				ss.mu.Lock()
				if ss.stopped || ss.w != nil {
					ss.mu.Unlock()
					_ = nw.Close()
				} else {
					ss.w = nw
					ss.mu.Unlock()
				}
			}
			continue
		}
		if least < 0 || backlog < least {
			least, since = backlog, time.Now()
		} else if _, timed := w.(interface{ SetWriteDeadline(time.Time) error }); timed && time.Since(since) >= e.stall {
			e.finish(ss, it, fmt.Errorf("playing out the session FIFO: no progress for %s (its reader stopped reading)", e.stall))
			return
		}
		wait := time.Duration(backlog/bytesPerMs) * time.Millisecond
		if !e.sleep(it, min(max(wait, drainShortestWait), drainLongestWait)) {
			e.release(ss, it)
			return
		}
	}
	if e.bufferMs > 0 && !e.sleep(it, time.Duration(e.bufferMs)*time.Millisecond) {
		e.release(ss, it)
		return
	}
	e.finish(ss, it, nil)
}

// backlogOf returns the FIFO writer, the bytes in its pipe up to the item's
// last one (0 when unknown) and whether another item is written behind it.
// The injected backlog reader runs under ss.mu, released by defer.
func (e *Engine) backlogOf(ss *engineSession, it *engineItem) (w io.WriteCloser, backlog int, followed bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	followed = ss.after != nil && ss.after != it
	w = ss.w
	if w == nil {
		return nil, 0, followed
	}
	n, err := e.backlog(w)
	if err != nil {
		return w, 0, followed
	}
	if followed {
		n -= int(min(ss.after.written, int64(n)))
	}
	return w, n, followed
}

// sleep waits d; false when the item was canceled meanwhile.
func (e *Engine) sleep(it *engineItem, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-it.cancel:
		return false
	}
}

// release marks a canceled item as done without reporting it.
func (e *Engine) release(ss *engineSession, it *engineItem) {
	ss.mu.Lock()
	it.fed, it.ended = true, true
	ss.mu.Unlock()
	it.closeStream()
}

// finish ends the item and reports it, unless it was replaced, paused or
// stopped meanwhile. An item still behind the current one keeps its end for
// Adopt. A live item's end is never reported; its failure is logged.
func (e *Engine) finish(ss *engineSession, it *engineItem, err error) {
	ss.mu.Lock()
	report := !it.ended && ss.cur == it && !ss.stopped && !it.canceled()
	it.fed, it.ended, it.endErr = true, true, err
	ss.mu.Unlock()
	it.closeStream()
	if it.live {
		if report && err != nil {
			e.log.Warn("live stream ended with an error", "session_id", ss.id, "error", err)
		}
		return
	}
	if report {
		e.report(ss, it, err)
	}
}

// report hands the item's end to OnEnd, on a goroutine of its own.
func (e *Engine) report(ss *engineSession, it *engineItem, err error) {
	if e.onEnd == nil {
		return
	}
	ss.mu.Lock()
	reached := it.startMs + it.soundLocked()/bytesPerMs
	ss.mu.Unlock()
	end := ItemEnd{SessionID: ss.id, Incarnation: it.incarnation, Token: it.token, PositionMs: reached, Err: err}
	go func() {
		_ = supervise.Recover(e.log, "playback item end", func() error { e.onEnd(end); return nil })
	}()
}

// readerGone reports a write error that means the reader of an injected
// writer went away (the real FIFO, opened O_RDWR, never reports it).
func readerGone(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe)
}
