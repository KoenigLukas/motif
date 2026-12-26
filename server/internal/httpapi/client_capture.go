package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The capture node's audio upload (uploadCaptureAudio; ADR 0077 point 6,
// D-194, FR-AUDIO-001): the phone's PCM, as BlueALSA decodes it, arrives in
// one long request body, goes through an os.Pipe into the decoder's raw mode
// (48 kHz out) and from there into the session's FIFO as a live stream of
// the engine, which snapserver plays to every member. See
// server/docs/internals.md, "Capture upload".

func init() {
	implement(operations.Client, clientImplemented, []string{captureUploadOperation})
}

const (
	// defaultCaptureCheck is how often a running upload checks again that it
	// may go on (clientServer.captureCheck).
	defaultCaptureCheck = time.Second
	// captureFlushWait bounds the wait for the decoder's flushed tail once
	// the input ended, before the stream is closed and the request answered.
	captureFlushWait = 5 * time.Second
	// captureReplaceWait bounds how long a new upload waits for the one it
	// replaces to release its decoder.
	captureReplaceWait = 5 * time.Second
)

func (e apiError) VisitUploadCaptureAudioResponse(w http.ResponseWriter) error { return e.write(w) }

var (
	errCaptureWrongSource = apiError{code: errcode.WrongSource, msg: "The session is not a Bluetooth session; it takes nothing from a phone."}
	errCaptureMedia       = apiError{code: errcode.InternalError, msg: "The audio engine could not take the capture stream; try again."}
)

// captureControllerKey holds the request's http.ResponseController, which
// the upload uses to end a body read that waits for the node.
type captureControllerKey struct{}

// captureController is the strict middleware of the Client API that gives
// uploadCaptureAudio its ResponseController (the strict handler only passes
// a context).
func captureController(f clientapi.StrictHandlerFunc, operationID string) clientapi.StrictHandlerFunc {
	if operationID != "UploadCaptureAudio" {
		return f
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		rc := http.NewResponseController(w)
		// The stream outlasts requests.read_timeout and requests.write_timeout, which
		// count from the request headers; a paused phone sends nothing for minutes
		// (D-194). The router has admitted the node by now.
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		return f(context.WithValue(ctx, captureControllerKey{}, rc), w, r, req)
	}
}

// clientParameterError answers a missing or malformed query parameter of a
// Client API operation (uploadCaptureAudio and uploadBluetoothCover) with 400
// validation_failed naming it.
func clientParameterError(w http.ResponseWriter, r *http.Request, err error) {
	var required *clientapi.RequiredParamError
	if errors.As(err, &required) {
		writeFieldErrors(w, errcode.ValidationFailed, "The query parameter "+required.ParamName+" is required.",
			FieldProblem{Field: required.ParamName, Problem: ProblemRequired})
		return
	}
	var bad *clientapi.InvalidParamFormatError
	if errors.As(err, &bad) {
		writeFieldErrors(w, errcode.ValidationFailed, "The query parameter "+bad.ParamName+" is malformed.",
			FieldProblem{Field: bad.ParamName, Problem: ProblemInvalidFormat})
		return
	}
	parameterError(w, r, err)
}

// captureUploads holds the running upload of each session. A new upload of
// a session replaces the running one, which ends and releases its decoder
// before the new one opens its own, so a session never holds more than one
// decode (and with it one -max-procs slot) for its capture. The uploads form
// a chain: an upload counts as released (done) only once it and every older
// upload of the session released, so an upload that gave up waiting, or was
// replaced while it waited, never lets a newer one open a decoder beside one
// still running (review D-2 of FEAT-044.6). close ends every upload, for the
// server's shutdown.
type captureUploads struct {
	mu      sync.Mutex
	m       map[uuid.UUID]*captureUpload
	closed  bool
	closing chan struct{} // closed by close
}

// captureUpload is one running upload.
type captureUpload struct {
	replaced chan struct{} // closed when a newer upload takes the session
	done     chan struct{} // closed once this and every older upload released
	once     sync.Once
	prev     *captureUpload // the upload it replaced; guarded by captureUploads.mu
}

func newCaptureUploads() *captureUploads {
	return &captureUploads{m: map[uuid.UUID]*captureUpload{}, closing: make(chan struct{})}
}

// take registers a new upload of the session and returns it with the one it
// replaces, which has been told to end (nil when none ran). false once the
// uploads were closed (the server shuts down).
func (c *captureUploads) take(id uuid.UUID) (u, old *captureUpload, ok bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, nil, false
	}
	old = c.m[id]
	u = &captureUpload{replaced: make(chan struct{}), done: make(chan struct{}), prev: old}
	c.m[id] = u
	c.mu.Unlock()
	if old != nil {
		old.replace()
	}
	return u, old, true
}

func (u *captureUpload) replace() { u.once.Do(func() { close(u.replaced) }) }

// isReplaced reports whether a newer upload took the session.
func (u *captureUpload) isReplaced() bool {
	select {
	case <-u.replaced:
		return true
	default:
		return false
	}
}

// release marks u's own decoder as released. u is done, and forgotten unless
// a newer upload replaced it, once the upload it replaced is done too; until
// then it stays registered, so the next upload waits for the whole chain.
func (c *captureUploads) release(id uuid.UUID, u *captureUpload) {
	c.mu.Lock()
	prev := u.prev
	u.prev = nil
	c.mu.Unlock()
	finish := func() {
		c.mu.Lock()
		if c.m[id] == u {
			delete(c.m, id)
		}
		c.mu.Unlock()
		close(u.done)
	}
	if prev == nil {
		finish()
		return
	}
	select {
	case <-prev.done:
		finish()
	default:
		go func() {
			<-prev.done // the older upload ends by itself: replaced, or the server's close
			finish()
		}()
	}
}

// close tells every running upload to end and refuses new ones (the server's
// shutdown, Mux.Close): the graceful shutdown then need not wait for bodies
// that may run for hours.
func (c *captureUploads) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.closing)
	}
}

// running reports how many uploads run (tests).
func (c *captureUploads) running() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

// captureStream is the decoded capture as the engine plays it; ended is
// closed once the engine read its end (the decoder's flushed tail), dropped
// it (a stop, a replacement, a failure) or the upload closed it. Every Close
// is the upload's deliberate end (a replacement, a shutdown, the flush
// bound), so from then on the engine reads a clean end, not the error of a
// closed decode: it then neither logs a live stream failure nor reports
// anything (review D-4 of FEAT-044.6).
type captureStream struct {
	s      playback.PCMStream
	once   sync.Once
	ended  chan struct{}
	closed atomic.Bool
}

func newCaptureStream(s playback.PCMStream) *captureStream {
	return &captureStream{s: s, ended: make(chan struct{})}
}

func (c *captureStream) Read(p []byte) (int, error) {
	n, err := c.s.Read(p)
	if err != nil {
		if c.closed.Load() {
			err = io.EOF
		}
		c.end()
	}
	return n, err
}

func (c *captureStream) Err() error {
	if c.closed.Load() {
		return nil
	}
	return c.s.Err()
}

func (c *captureStream) Close() error {
	c.closed.Store(true)
	err := c.s.Close()
	c.end()
	return err
}

func (c *captureStream) end() { c.once.Do(func() { close(c.ended) }) }

// UploadCaptureAudio takes the capture node's audio stream for its Bluetooth
// session (uploadCaptureAudio; FR-AUDIO-001, FR-PLAY-004, NFR-AUDIO-006,
// FR-AUDIO-016, D-067). The query must name the s16le stereo format at 44.1
// or 48 kHz, else 400 validation_failed. The stream is accepted only from
// the session's capture node, for the current runtime, on a Bluetooth
// session (else 409 wrong_source) that is starting or active, while the
// node's playback authority is current (granted and not older than
// playback.authority_validity on the server's clock); anything else is 409
// session_not_active (captureGate). The gate is checked again every
// captureCheck while the stream runs, and whenever the engine drops the
// stream (a stop releases the feed); once it fails, the request ends with
// 409 session_not_active. A new upload of the session replaces this one,
// which is closed without an answer. When the node ends the body, the
// answer is 204 once the decoder flushed its tail (at most
// captureFlushWait); the session stays, since its source state follows the
// node's events, not the upload. A body whose chunked framing breaks while
// the connection holds is 400 validation_failed (what arrived plays). A
// session whose feed stopped since the gate (playback.ErrUnknownSession) is
// 409 session_not_active. The server's shutdown (Mux.Close) ends a running
// upload at once with 409 session_not_active and refuses new ones the same
// way. A decoder or engine failure is 500 internal_error.
func (s *clientServer) UploadCaptureAudio(ctx context.Context, req clientapi.UploadCaptureAudioRequestObject) (clientapi.UploadCaptureAudioResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return errNodeUnauthenticated, nil
	}
	p := req.Params
	var fields []FieldProblem
	if !p.Format.Valid() {
		fields = append(fields, FieldProblem{Field: "format", Problem: ProblemUnknownValue})
	}
	if !p.Rate.Valid() {
		fields = append(fields, FieldProblem{Field: "rate", Problem: ProblemUnknownValue})
	}
	if !p.Channels.Valid() {
		fields = append(fields, FieldProblem{Field: "channels", Problem: ProblemUnknownValue})
	}
	if len(fields) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The capture stream must be s16le, stereo, at 44100 or 48000 Hz.", fields...), nil
	}
	if !s.runtimeID.Valid || p.RuntimeId != store.UUIDOf(s.runtimeID) {
		return errSessionNotActive, nil
	}
	if answer := s.captureCheckNow(ctx, p.SessionId, node.SpeakerID); answer != nil {
		return *answer, nil
	}
	if s.media == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "capture stream refused: no media pipeline", slog.String("session_id", p.SessionId.String()))
		return errCaptureMedia, nil
	}
	u, old, ok := s.captures.take(p.SessionId)
	if !ok {
		return errSessionNotActive, nil // the server shuts down
	}
	defer s.captures.release(p.SessionId, u)
	if old != nil {
		// The older uploads end and release their decoders first (one
		// decode per session). One that does not in time stays registered,
		// so the next upload waits for it too.
		t := time.NewTimer(captureReplaceWait)
		select {
		case <-old.done:
			t.Stop()
		case <-t.C:
			s.log.LogAttrs(ctx, slog.LevelError, "replaced capture stream did not end", slog.String("session_id", p.SessionId.String()))
			return errCaptureMedia, nil
		case <-u.replaced:
			t.Stop()
			abortCapture()
		case <-s.captures.closing:
			t.Stop()
			return errSessionNotActive, nil
		case <-ctx.Done():
			t.Stop()
			return clientapi.UploadCaptureAudio204Response{}, nil // nobody reads the answer
		}
	}
	return s.streamCapture(ctx, req, node, u)
}

// captureBody is the request body as the upload copies it; err is the
// body's own read error (not io.EOF), apart from a failed write into the
// decoder's pipe.
type captureBody struct {
	r   io.Reader
	err error
}

func (b *captureBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.err = err
	}
	return n, err
}

// captureCopy is the end of the body copy.
type captureCopy struct {
	err     error // io.Copy's error
	readErr error // the body's read error, when that ended it
}

var errCaptureBody = apiError{code: errcode.ValidationFailed, msg: "The capture stream's body is malformed (its chunked framing)."}

// abortCapture closes the request's connection without an answer: the
// upload was replaced by a newer one of the same node (client-api.yaml).
func abortCapture() { panic(http.ErrAbortHandler) }

// endBody ends any read of the request body, at once and for good, through
// the read deadline of its connection. The server then also cancels the
// request's context (its connection read failed), so whatever runs after it
// uses a context of its own.
func endBody(ctx context.Context) {
	if rc, ok := ctx.Value(captureControllerKey{}).(*http.ResponseController); ok {
		_ = rc.SetReadDeadline(time.Unix(1, 0))
	}
}

// cutBodyWriter is the ResponseWriter of uploadCaptureAudio (the router
// wraps it before any check): an answer other than 204, which comes before
// the stream's end (a refusal, a 409 mid-stream), first cuts the body off
// through the read deadline. Otherwise the server would wait to discard up
// to 256 KiB of a body that a paused node may not send for minutes before it
// answers. The connection is then closed after the answer.
type cutBodyWriter struct{ http.ResponseWriter }

func (w cutBodyWriter) WriteHeader(code int) {
	if code != http.StatusNoContent {
		_ = http.NewResponseController(w.ResponseWriter).SetReadDeadline(time.Unix(1, 0))
	}
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w cutBodyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// streamCapture runs an admitted upload: the pipe into the decoder's raw
// mode, the engine's live stream, the body copy and the checks while it
// runs. See UploadCaptureAudio.
func (s *clientServer) streamCapture(ctx context.Context, req clientapi.UploadCaptureAudioRequestObject, node Node, u *captureUpload) (clientapi.UploadCaptureAudioResponseObject, error) {
	sid := req.Params.SessionId
	logSession := slog.String("session_id", sid.String())
	select {
	case <-u.replaced:
		abortCapture()
	default:
	}
	pw, live, refused := s.openCaptureMedia(ctx, req, logSession)
	if refused != nil {
		return refused, nil
	}
	c := &captureUploadRun{
		s:          s,
		ctx:        ctx,
		sid:        sid,
		speakerID:  node.SpeakerID,
		u:          u,
		pw:         pw,
		live:       live,
		logSession: logSession,
	}
	c.startCopy(req.Body)
	// The checks while the stream runs end early on a replacement or the
	// shutdown (a slow database read does not hold them up).
	gctx, cancelGate := context.WithCancel(ctx)
	defer cancelGate()
	c.gctx = gctx
	go c.watchInterrupt(cancelGate)

	tick := time.NewTicker(s.captureCheck)
	defer tick.Stop()
	for {
		select {
		case cp := <-c.copied:
			return c.onCopied(cp)
		case <-tick.C:
			if a, err := c.onTick(); a != nil {
				return a, err
			}
		case <-live.ended:
			return c.onEngineEnded()
		case <-u.replaced:
			return c.quit()
		case <-s.captures.closing:
			return c.quit()
		case <-ctx.Done():
			c.endInput()
			c.flush()
			return c.answer(clientapi.UploadCaptureAudio204Response{}) // nobody reads the answer
		}
	}
}

// openCaptureMedia opens the pipe into the decoder's raw mode and hands the
// decoded stream to the engine as the session's live stream. It returns the
// pipe's write end and the live stream, or the answer when either refuses.
func (s *clientServer) openCaptureMedia(ctx context.Context, req clientapi.UploadCaptureAudioRequestObject, logSession slog.Attr) (*os.File, *captureStream, clientapi.UploadCaptureAudioResponseObject) {
	sid := req.Params.SessionId
	pr, pw, err := os.Pipe()
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "capture pipe not created", logSession, slog.String("error", err.Error()))
		return nil, nil, errCaptureMedia
	}
	stream, err := s.media.OpenRaw(ctx, pr, int(req.Params.Rate))
	_ = pr.Close() // the decoder holds its own duplicate
	if err != nil {
		_ = pw.Close()
		level := slog.LevelError
		switch {
		case errors.Is(err, decoder.ErrBusy):
			level = slog.LevelWarn // capacity, never the node's fault
		case ctx.Err() != nil:
			level = slog.LevelDebug // the node went away
		}
		s.log.LogAttrs(ctx, level, "capture stream not taken by the decoder", logSession, slog.String("error", err.Error()))
		return nil, nil, errCaptureMedia
	}
	live := newCaptureStream(stream)
	if _, err := s.media.PlayLive(sid, live); err != nil {
		_ = pw.Close()
		_ = live.Close()
		if errors.Is(err, playback.ErrUnknownSession) {
			// The session's feed stopped since the gate (its end released
			// the media): the engine starts nothing for it (review D-3).
			s.log.LogAttrs(ctx, slog.LevelDebug, "capture stream refused: the session's feed stopped", logSession)
			return nil, nil, errSessionNotActive
		}
		s.log.LogAttrs(ctx, slog.LevelError, "capture stream not taken by the audio engine", logSession, slog.String("error", err.Error()))
		return nil, nil, errCaptureMedia
	}
	return pw, live, nil
}

// captureGate checks that the node of speakerID may hand the phone's audio
// or cover to the session now: a live session of this runtime with the node
// as its capture node, a Bluetooth source (else 409 wrong_source), and the
// node's authority current (granted within playback.authority_validity, as
// the server's clock sees it, NFR-AUDIO-006). Every other failure is 409
// session_not_active; a nil answer when it may, with the session row. The
// capture node is checked before the source, so a node that is not the
// capture node learns nothing of the session's source (review D-6 of
// FEAT-044.6); wrong_source is left for a capture node of a session that is
// not Bluetooth, which only a changed row can make.
func (s *clientServer) captureGate(ctx context.Context, q *db.Queries, op string, sessionID uuid.UUID, speakerID pgtype.UUID) (db.PlaybackSession, *apiError) {
	refused := func(e apiError) (db.PlaybackSession, *apiError) { return db.PlaybackSession{}, &e }
	r, err := q.GetPlaybackSession(ctx, pgtype.UUID{Bytes: sessionID, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return refused(errSessionNotActive.apiError)
	case err != nil:
		return refused(s.storeFailure(ctx, op, err))
	}
	p := r.PlaybackSession
	switch {
	case p.RuntimeID != s.runtimeID || !playback.LiveLifecycle(p.Lifecycle):
		return refused(errSessionNotActive.apiError)
	case !p.CaptureSpeakerID.Valid || p.CaptureSpeakerID != speakerID:
		return refused(errSessionNotActive.apiError)
	case p.Source != string(appapi.SourceKindBluetooth):
		return refused(errCaptureWrongSource)
	}
	at, ok := s.sessions.GrantedAt(sessionID, store.UUIDOf(speakerID))
	if !ok || s.now().Sub(at) >= s.playbackCfg.AuthorityValidity.Std() {
		return refused(errSessionNotActive.apiError)
	}
	return p, nil
}

// captureCheckNow is captureGate for the audio upload, on a query of its own.
func (s *clientServer) captureCheckNow(ctx context.Context, sessionID uuid.UUID, speakerID pgtype.UUID) *apiError {
	if s.pool == nil {
		return &errSessionNotActive.apiError
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	_, answer := s.captureGate(dctx, s.queries, captureUploadOperation, sessionID, speakerID)
	return answer
}
