package httpapi

import (
	"context"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
)

// captureUploadRun is one admitted upload while its stream runs (see
// streamCapture). Only streamCapture's goroutine writes it; the body copy
// and the gate's watcher only read fields set before they start (pw, copied,
// u, s, gctx).
type captureUploadRun struct {
	s          *clientServer
	ctx        context.Context // the request's context
	gctx       context.Context // the checks', cancelled by watchInterrupt
	sid        uuid.UUID
	speakerID  pgtype.UUID
	u          *captureUpload
	pw         *os.File // the write end of the pipe into the decoder
	live       *captureStream
	copied     chan captureCopy
	copying    bool // the body copy still runs (copied not yet received)
	logSession slog.Attr
}

// startCopy copies the request body into the decoder's pipe in a goroutine
// of its own, which reports its end on c.copied.
func (c *captureUploadRun) startCopy(r io.Reader) {
	c.copied = make(chan captureCopy, 1)
	go func() {
		body := &captureBody{r: r}
		_, err := io.Copy(c.pw, body)
		c.copied <- captureCopy{err: err, readErr: body.err}
	}()
	c.copying = true
}

// endInput ends the body copy and the decoder's input: the audio that
// arrived plays out. A read that waits for the node is ended through the
// read deadline, a write that waits for the decoder by closing the pipe.
func (c *captureUploadRun) endInput() {
	if c.copying {
		endBody(c.ctx)
	}
	_ = c.pw.Close()
	if c.copying {
		if cp := <-c.copied; cp.err != nil {
			c.s.log.LogAttrs(context.WithoutCancel(c.ctx), slog.LevelDebug, "capture body copy ended", c.logSession, slog.String("error", cp.err.Error()))
		}
		c.copying = false
	}
}

// flush waits for the decoder's flushed tail (bounded), then closes the
// stream, so the decode is over before the upload releases its slot.
// It does not watch the request's context (ending the input cancels
// it), but a replacement and the server's shutdown end it at once.
func (c *captureUploadRun) flush() {
	t := time.NewTimer(captureFlushWait)
	select {
	case <-c.live.ended:
	case <-t.C:
	case <-c.u.replaced:
	case <-c.s.captures.closing:
	}
	t.Stop()
	_ = c.live.Close()
}

// answer returns a's answer, or closes the connection without one when
// a newer upload replaced this one meanwhile (client-api.yaml).
func (c *captureUploadRun) answer(a clientapi.UploadCaptureAudioResponseObject) (clientapi.UploadCaptureAudioResponseObject, error) {
	if c.u.isReplaced() {
		abortCapture()
	}
	return a, nil
}

// quit ends a replaced upload, or one the server's shutdown ends: no
// flush; a replaced one gets no answer, the shutdown's 409
// session_not_active (this runtime's sessions end with it).
func (c *captureUploadRun) quit() (clientapi.UploadCaptureAudioResponseObject, error) {
	c.endInput()
	_ = c.live.Close()
	return c.answer(errSessionNotActive)
}

// watchInterrupt cancels the checks' context on a replacement or the
// server's shutdown; it ends with that context.
func (c *captureUploadRun) watchInterrupt(cancelGate context.CancelFunc) {
	select {
	case <-c.u.replaced:
	case <-c.s.captures.closing:
	case <-c.gctx.Done():
	}
	cancelGate()
}

// interrupted reports whether the upload was replaced or the server shuts
// down.
func (c *captureUploadRun) interrupted() bool {
	select {
	case <-c.u.replaced:
		return true
	case <-c.s.captures.closing:
		return true
	default:
		return false
	}
}

// gate runs captureGate on the checks' context; stop is true when the
// upload was interrupted meanwhile.
func (c *captureUploadRun) gate() (a clientapi.UploadCaptureAudioResponseObject, stop bool) {
	if e := c.s.captureCheckNow(c.gctx, c.sid, c.speakerID); e != nil {
		a = *e
	}
	return a, c.interrupted()
}

// onCopied ends the upload after the body copy ended.
func (c *captureUploadRun) onCopied(cp captureCopy) (clientapi.UploadCaptureAudioResponseObject, error) {
	c.copying = false
	_ = c.pw.Close()
	switch {
	case cp.err == nil || c.ctx.Err() != nil:
		// The node ended the body, or went away (a failed read of
		// its connection cancels the context; nobody reads the
		// answer): what arrived plays out.
		if cp.err != nil {
			c.s.log.LogAttrs(c.ctx, slog.LevelDebug, "capture stream broke off", c.logSession, slog.String("error", cp.err.Error()))
		}
		c.flush()
		return c.answer(clientapi.UploadCaptureAudio204Response{})
	case cp.readErr != nil:
		// The body itself is broken (its chunked framing) while the
		// connection holds: the node's fault, not the decoder's.
		// What arrived plays out.
		c.s.log.LogAttrs(c.ctx, slog.LevelDebug, "capture body malformed", c.logSession, slog.String("error", cp.readErr.Error()))
		c.flush()
		return c.answer(errCaptureBody)
	}
	// The decoder's input failed while the node still sends.
	_ = c.live.Close()
	a, stop := c.gate()
	if stop {
		return c.answer(errSessionNotActive)
	}
	if a != nil {
		return a, nil
	}
	c.s.log.LogAttrs(c.ctx, slog.LevelWarn, "capture stream not taken by the decoder any more", c.logSession, slog.String("error", cp.err.Error()))
	return errCaptureMedia, nil
}

// onTick runs the periodic check; a nil answer means the stream goes on.
func (c *captureUploadRun) onTick() (clientapi.UploadCaptureAudioResponseObject, error) {
	a, stop := c.gate()
	if stop {
		return c.quit()
	}
	if a != nil {
		c.endInput()
		c.flush()
		return c.answer(a)
	}
	return nil, nil
}

// onEngineEnded ends the upload after the engine dropped the stream: the
// session's feed stopped, or the decode or the FIFO failed. The gate is
// checked before the input ends, which cancels the request's context.
func (c *captureUploadRun) onEngineEnded() (clientapi.UploadCaptureAudioResponseObject, error) {
	a, stop := c.gate()
	c.endInput()
	_ = c.live.Close()
	if stop {
		return c.answer(errSessionNotActive)
	}
	if a != nil {
		return a, nil
	}
	c.s.log.LogAttrs(context.WithoutCancel(c.ctx), slog.LevelWarn, "capture stream ended by the audio engine", c.logSession)
	return errCaptureMedia, nil
}
