package controlclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/errcode"
)

// CodeWrongSource is the 409 answer of uploadCaptureAudio for a session
// that is not a Bluetooth session.
const CodeWrongSource = string(errcode.WrongSource)

// captureChunk bounds one read of the phone's audio, and so one chunk of
// the request body: about 23 ms of 44.1 kHz stereo s16le, so the audio
// leaves the node as it arrives.
const captureChunk = 4096

// CaptureFormat is the PCM format of an upload (the query of
// uploadCaptureAudio): SampleFormat "s16le", Rate 44100 or 48000,
// Channels 2. It has the fields of bluetooth.Format.
type CaptureFormat struct {
	Rate         int
	Channels     int
	SampleFormat string
}

// ErrCaptureRefused is matched (errors.Is) by a 409 answer to
// uploadCaptureAudio (session_not_active or wrong_source). It is not
// ErrSessionNotActive: the refusal of an upload never clears the node's
// session, only renewPlaybackAuthority decides that (client-api.yaml
// uploadCaptureAudio).
var ErrCaptureRefused = errors.New("capture upload refused")

// CaptureRefusedError is the detail of ErrCaptureRefused; API.Code says why.
type CaptureRefusedError struct{ API *APIError }

func (e *CaptureRefusedError) Error() string { return e.API.Error() }

// Unwrap gives errors.Is the sentinel and errors.As the *APIError.
func (e *CaptureRefusedError) Unwrap() []error { return []error{ErrCaptureRefused, e.API} }

// IsCaptureRefused reports a 409 answer to uploadCaptureAudio.
func IsCaptureRefused(err error) bool { return errors.Is(err, ErrCaptureRefused) }

// UploadCaptureAudio calls uploadCaptureAudio (FR-AUDIO-001, ADR 0077
// point 6): it streams body, the phone's raw interleaved PCM in format f,
// to the server in one chunked request body without Content-Length, chunk
// by chunk as body delivers it, with the node credential. Unlike every
// other call it has no time bound of its own (it lasts as long as the
// audio flows): it ends when body ends (io.EOF, answered 204, nil), when
// the server answers, or when ctx ends, which also ends the body. Ending
// ctx before body ends returns ctx's error even when the server's 204 to
// the broken-off body still arrives: net/http hands over an answer that
// races the cancellation, and that 204 is no completed upload.
//
// A 409 answers a *CaptureRefusedError, a 429 a *RateLimitedError, a 400,
// 401 or 5xx an *APIError. None of them is ErrSessionNotActive. The error
// never holds the credential or audio.
func (c *Client) UploadCaptureAudio(ctx context.Context, credential string, sessionID, runtimeID common.Id, f CaptureFormat, body io.Reader) error {
	if credential == "" {
		return errors.New("upload capture audio: no credential")
	}
	params := clientapi.UploadCaptureAudioParams{
		SessionId: sessionID, RuntimeId: runtimeID,
		Format:   clientapi.UploadCaptureAudioParamsFormat(f.SampleFormat),
		Rate:     clientapi.UploadCaptureAudioParamsRate(f.Rate),
		Channels: clientapi.UploadCaptureAudioParamsChannels(f.Channels),
	}
	if !params.Format.Valid() || !params.Rate.Valid() || !params.Channels.Valid() {
		return fmt.Errorf("upload capture audio: unsupported PCM (%q, %d Hz, %d channels)", f.SampleFormat, f.Rate, f.Channels)
	}
	if body == nil {
		return errors.New("upload capture audio: no audio")
	}
	// Ending the call (an early answer, a failure) ends the connection, so
	// the transport stops reading body.
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// chunks hides any WriterTo or length of body, so the transport sends it
	// chunked, one read per chunk, flushed after each.
	sent := &chunks{r: body}
	rsp, err := c.api.UploadCaptureAudioWithBody(callCtx, &params, "application/octet-stream", sent, bearerOf(credential))
	if err != nil {
		return callError("upload capture audio", err)
	}
	defer func() { _ = rsp.Body.Close() }()
	ans, err := io.ReadAll(io.LimitReader(rsp.Body, maxErrorBody))
	if err != nil && rsp.StatusCode != http.StatusNoContent {
		return callError("upload capture audio", err)
	}
	switch rsp.StatusCode {
	case http.StatusNoContent:
		if !sent.ended.Load() && ctx.Err() != nil {
			return callError("upload capture audio", context.Cause(ctx))
		}
		return nil
	case http.StatusConflict:
		return fmt.Errorf("upload capture audio: %w", &CaptureRefusedError{API: apiError(rsp.StatusCode, ans)})
	case http.StatusTooManyRequests:
		return fmt.Errorf("upload capture audio: %w", &RateLimitedError{
			API: apiError(rsp.StatusCode, ans), RetryAfter: retryAfter(rsp.Header.Get("Retry-After")),
		})
	}
	return answerError("upload capture audio", rsp.StatusCode, ans)
}

// chunks reads at most captureChunk bytes at a time and is nothing but an
// io.Reader. ended records that r reached io.EOF, so the whole body was
// sent; the transport reads it on its own goroutine.
type chunks struct {
	r     io.Reader
	ended atomic.Bool
}

func (c *chunks) Read(p []byte) (int, error) {
	if len(p) > captureChunk {
		p = p[:captureChunk]
	}
	n, err := c.r.Read(p)
	if errors.Is(err, io.EOF) {
		c.ended.Store(true)
	}
	return n, err
}
