//go:build unix

package decoder

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

// ErrBusy is Open's answer when the helper is at its -max-procs limit. It is
// a capacity problem, not the file's: the caller must not skip or mark the
// item for it (errors.Is).
var ErrBusy = errors.New("decoder: busy, at its process limit")

// maxDurationMs bounds the duration the client takes from the helper: a
// duration of zero, below or over 24 hours is dropped (nil).
const maxDurationMs = 24 * 60 * 60 * 1000

// Client opens decodes on the helper. The zero value with a SocketPath is
// usable; it is safe for concurrent use.
type Client struct {
	// SocketPath is the helper's Unix socket.
	SocketPath string
	// FirstPCMTimeout bounds Open: from the dial to the first PCM frame (the
	// server passes library.check_timeout, ADR 0073 point 2). Zero means no
	// bound other than the context.
	FirstPCMTimeout time.Duration
	// IdleTimeout bounds each Stream.Read after the first PCM frame: a decode
	// that sends nothing for that long (a share hanging in the middle of a
	// file, ADR 0073 "Consequences") fails with KindUnreadable "share
	// unavailable". The bound starts when Read is called, so a consumer that
	// reads slowly (the FIFO is full) never trips it. Zero means
	// FirstPCMTimeout; both zero, no bound.
	IdleTimeout time.Duration
	// Dial connects to the helper. Nil dials SocketPath. The connection must be
	// a *net.UnixConn, since the descriptor goes as SCM_RIGHTS.
	Dial func(ctx context.Context) (net.Conn, error)
}

// Open hands f to the helper with the start position startMs, reads the
// analysis, checks it against the input profile (CheckProfile) and waits for
// the first PCM frame. f may come from os.Root; the helper gets its own
// duplicate of the descriptor, so the caller may close f once Open returns.
//
// A refusal or a failure of the file is an *Error: KindUnsupported for an
// analysis outside the profile, the helper's kind for a refusal before
// decoding, KindUnreadable with Timeout when no PCM came within
// FirstPCMTimeout. Other
// errors (the helper is not reachable, the context ended) are plain errors,
// and a helper at its -max-procs limit is ErrBusy, never an *Error: the file
// may be fine. On any error the connection is closed, which kills the helper's process.
func (c *Client) Open(ctx context.Context, f *os.File, startMs int64) (*Stream, error) {
	if f == nil {
		return nil, errors.New("decoder: no file")
	}
	if startMs < 0 {
		startMs = 0
	}
	return c.start(ctx, f, request{StartMs: startMs})
}

// OpenRaw starts a decode in the raw mode (ADR 0077 point 6): src is the read
// end of a pipe (os.Pipe) carrying raw PCM, signed 16-bit little-endian
// interleaved stereo at rate (44100 or 48000 Hz), and the Stream gives it
// back as Open's do: s16le stereo 48 kHz. The helper gets its own duplicate
// of the descriptor, so the caller may close src once OpenRaw returns. The
// caller writes the PCM into the pipe's write end and closes it at the end of
// the capture; the Stream then ends with io.EOF after ffmpeg's flushed tail.
//
// FirstPCMTimeout bounds OpenRaw until the helper has started ffmpeg and
// accepted the stream (its analysis frame, which Analysis returns); OpenRaw
// does not wait for audio, since a live source may send none for a while.
// For the same reason the Stream has no idle bound: a pipe that stays open
// without data (a paused phone, ADR 0077 point 3) keeps Read waiting, not
// failing. Close ends the stream and with it the ffmpeg process, which counts
// against the helper's -max-procs like a file decode.
//
// A rate outside the raw mode is *Error{KindUnsupported} before any
// connection. The other errors are Open's: a refusal (src is not the read end
// of a pipe, a malformed request) or an ffmpeg that does not start is an
// *Error, a helper at its limit ErrBusy, an unreachable helper or an ended
// context a plain error. An ffmpeg that exits with an error ends the Stream
// with the *Error that Read returns and Err reports.
func (c *Client) OpenRaw(ctx context.Context, src *os.File, rate int) (*Stream, error) {
	if src == nil {
		return nil, errors.New("decoder: no input")
	}
	in := rawInput{Format: rawFormat, Rate: rate, Channels: Channels}
	if !validRaw(in) {
		return nil, &Error{Kind: KindUnsupported, Reason: fmt.Sprintf("raw input at %d Hz is not supported", rate)}
	}
	return c.start(ctx, src, request{Raw: &in})
}

// start dials the helper and runs the open of req on f.
func (c *Client) start(ctx context.Context, f *os.File, req request) (*Stream, error) {
	parent := ctx
	if c.FirstPCMTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.FirstPCMTimeout)
		defer cancel()
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("decoder: connect: %w", err)
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("decoder: connection is not a Unix socket")
	}
	s, err := c.open(parent, ctx, uc, f, req)
	if err != nil {
		_ = uc.Close()
		return nil, err
	}
	return s, nil
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	if c.Dial != nil {
		return c.Dial(ctx)
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", c.SocketPath)
}

func (c *Client) open(parent, ctx context.Context, conn *net.UnixConn, f *os.File, req request) (*Stream, error) {
	// The context bounds every read and write of the open: its deadline is the
	// connection's, and its end (cancel or timeout) unblocks a pending read.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	if err := sendRequest(conn, f, req); err != nil {
		return nil, c.openErr(parent, ctx, req.Raw != nil, fmt.Errorf("decoder: send request: %w", err))
	}
	br := bufio.NewReaderSize(conn, MaxPayload+headerSize)
	s := &Stream{conn: conn, r: br, idle: c.IdleTimeout}
	if s.idle <= 0 {
		s.idle = c.FirstPCMTimeout
	}

	typ, payload, err := readFrame(br)
	if err != nil {
		return nil, c.openErr(parent, ctx, req.Raw != nil, fmt.Errorf("decoder: read analysis: %w", err))
	}
	switch typ {
	case frameTrailer:
		return nil, trailerError(payload, true)
	case frameAnalysis:
	default:
		return nil, fmt.Errorf("%w: frame type %q before the analysis", errProtocol, typ)
	}
	if err := json.Unmarshal(payload, &s.analysis); err != nil {
		return nil, fmt.Errorf("%w: analysis: %w", errProtocol, err)
	}
	if d := s.analysis.DurationMs; d != nil && (*d <= 0 || *d > maxDurationMs) {
		s.analysis.DurationMs = nil // not a duration to show or clamp at
	}
	if req.Raw != nil {
		// The raw mode's analysis is the helper's acceptance of the stream it
		// was described; it must repeat the description.
		a := s.analysis
		if a.Format != req.Raw.Format || a.SampleRate != req.Raw.Rate || a.Channels != req.Raw.Channels {
			return nil, fmt.Errorf("%w: raw analysis does not match the request", errProtocol)
		}
		s.idle = 0 // a live source may pause: no idle bound
		if !stop() {
			return nil, c.openErr(parent, ctx, req.Raw != nil, ctx.Err())
		}
		_ = conn.SetDeadline(time.Time{})
		return s, nil
	}
	if err := CheckProfile(s.analysis); err != nil {
		return nil, err
	}

	// Wait for the first PCM frame; a clean trailer before it is a file with
	// no audio after the start position, which ends at once.
	typ, n, err := readHeader(br)
	if err != nil {
		return nil, c.openErr(parent, ctx, req.Raw != nil, fmt.Errorf("decoder: wait for audio: %w", unexpected(err)))
	}
	switch typ {
	case framePCM:
		s.left = n
	case frameTrailer:
		payload := make([]byte, n)
		if _, err := io.ReadFull(br, payload); err != nil {
			return nil, c.openErr(parent, ctx, req.Raw != nil, fmt.Errorf("decoder: read trailer: %w", unexpected(err)))
		}
		if err := trailerError(payload, false); err != nil {
			return nil, err
		}
		s.done = true
	default:
		return nil, fmt.Errorf("%w: frame type %q after the analysis", errProtocol, typ)
	}

	if !stop() {
		// The context ended just now; the deadline it set may already hold.
		return nil, c.openErr(parent, ctx, req.Raw != nil, ctx.Err())
	}
	_ = conn.SetDeadline(time.Time{})
	return s, nil
}

// openErr maps an error of the open: past FirstPCMTimeout it is an *Error with
// Timeout (a hung share, a stuck decode or a slow host); the end of the caller's context
// (parent) stays itself. In the raw mode (raw) the bound covers only the
// helper's acceptance, not the first audio.
func (c *Client) openErr(parent, ctx context.Context, raw bool, err error) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if dl, ok := parent.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded // the connection deadline came first
	}
	// The connection's deadline is the bound's, so it may fire a moment
	// before the bounded context reports it.
	if c.FirstPCMTimeout > 0 && (ctx.Err() != nil || errors.Is(err, os.ErrDeadlineExceeded)) {
		if raw {
			return &Error{Kind: KindUnreadable, Reason: "decoder did not answer within the time bound", Timeout: true}
		}
		return &Error{Kind: KindUnreadable, Reason: "no audio within the time bound", Timeout: true}
	}
	return err
}

// sendRequest writes the request frame req and f's descriptor in one sendmsg.
func sendRequest(conn *net.UnixConn, f *os.File, req request) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	frame := appendFrame(nil, frameRequest, payload)
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var werr error
	cerr := raw.Control(func(fd uintptr) {
		var n int
		n, _, werr = conn.WriteMsgUnix(frame, syscall.UnixRights(int(fd)), nil)
		if werr == nil && n != len(frame) {
			werr = io.ErrShortWrite
		}
	})
	if cerr != nil {
		return cerr
	}
	return werr
}

// trailerError decodes a trailer and returns nil for a clean end. refusal
// says that no analysis came before it: then even a trailer claiming success
// is a refusal.
func trailerError(payload []byte, refusal bool) error {
	var t trailer
	if err := json.Unmarshal(payload, &t); err != nil {
		return &Error{Kind: KindCorrupt, Reason: "invalid trailer from the decoder"}
	}
	if t.Busy && refusal {
		return ErrBusy
	}
	if t.ExitOK && !refusal {
		return nil
	}
	kind := t.Kind
	if !kind.valid() {
		kind = KindCorrupt
	}
	reason := t.Reason
	if !reasonPattern.MatchString(reason) {
		reason = "decoding failed"
	}
	return &Error{Kind: kind, Reason: reason}
}

// Stream is one running decode. Read and Err are for one goroutine; Close may
// be called from any goroutine, also while Read blocks.
type Stream struct {
	conn     *net.UnixConn
	r        *bufio.Reader
	analysis Analysis
	idle     time.Duration // the bound of one Read; 0: none

	left int  // bytes left in the current PCM frame
	done bool // the trailer was read or the stream failed
	err  error

	closeOnce sync.Once
	closeErr  error
}

// Analysis is the helper's analysis of the file, already in the profile.
func (s *Stream) Analysis() Analysis { return s.analysis }

// Read reads raw PCM: signed 16-bit little-endian, interleaved stereo,
// 48 kHz. It returns io.EOF only after a clean trailer; a failed trailer or a
// broken connection returns the *Error that Err then reports. With an idle
// bound (Client.IdleTimeout), a Read that gets nothing from the helper within
// it fails with KindUnreadable "share unavailable"; the bound runs only while
// Read is called, so time between Reads never counts.
func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.idle > 0 && !s.done {
		// Set at the call, not continuously: a consumer that waits on a full
		// FIFO between Reads leaves a stale deadline that no read sees.
		_ = s.conn.SetReadDeadline(time.Now().Add(s.idle))
	}
	for s.left == 0 {
		if s.done {
			if s.err != nil {
				return 0, s.err
			}
			return 0, io.EOF
		}
		s.next()
	}
	if len(p) > s.left {
		p = p[:s.left]
	}
	n, err := s.r.Read(p)
	s.left -= n
	if err != nil {
		s.fail(err)
		if n > 0 {
			return n, nil
		}
		return 0, s.err
	}
	return n, nil
}

// next reads the next frame header (and a trailer's payload).
func (s *Stream) next() {
	typ, n, err := readHeader(s.r)
	if err != nil {
		s.fail(err)
		return
	}
	switch typ {
	case framePCM:
		s.left = n
	case frameTrailer:
		payload := make([]byte, n)
		if _, err := io.ReadFull(s.r, payload); err != nil {
			s.fail(err)
			return
		}
		s.done = true
		s.err = trailerError(payload, false)
		_ = s.Close()
	default:
		s.fail(fmt.Errorf("%w: frame type %q in the stream", errProtocol, typ))
	}
}

// fail ends the stream after a read error: a broken connection or protocol
// error is the source's failure (FR-AUDIO-017).
func (s *Stream) fail(err error) {
	s.done = true
	s.left = 0
	reason := "decoder connection lost"
	switch {
	case errors.Is(err, errProtocol):
		reason = "decoder protocol error"
	case errors.Is(err, os.ErrDeadlineExceeded):
		reason = "share unavailable" // the idle bound: nothing came from the decode
	}
	s.err = &Error{Kind: KindUnreadable, Reason: reason}
	_ = s.Close()
}

// Err reports how the stream ended: nil before the end and after a clean
// trailer, otherwise the *Error (KindCorrupt or KindUnreadable as the helper
// reported, KindUnreadable for a broken connection, and KindUnreadable
// "share unavailable" past the idle bound).
func (s *Stream) Err() error { return s.err }

// Close ends the stream; the helper kills its ffmpeg when the connection
// closes. It is safe to call more than once.
func (s *Stream) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.conn.Close() })
	return s.closeErr
}
