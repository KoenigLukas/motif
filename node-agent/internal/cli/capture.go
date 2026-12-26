package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

// captureUpload is the capture session's sink: it sends the phone's audio
// to the server through uploadCaptureAudio (FR-AUDIO-001, ADR 0077 point
// 6). The session runs it only while the node holds authority and the
// phone's transport is active (NFR-AUDIO-006), and opens it again after
// its retry pause when it returns while those conditions still hold.
type captureUpload struct {
	auth       *authority
	credential func() string
	log        *slog.Logger
}

var _ session.CaptureSink = (*captureUpload)(nil)

// errNoCredential fails an upload while the node is not paired.
var errNoCredential = errors.New("the node has no credential")

// Stream implements session.CaptureSink. It returns when the upload ends:
// nil when the PCM ended or ctx ended, else the failure. A 409 refusal is
// returned like any failure; it never clears the session (only renewal
// does). After a 429 it reads and drops the audio until Retry-After has
// passed or ctx ends before it returns, so the reopened upload honours the
// server's budget and the phone's audio never backs up meanwhile.
func (u *captureUpload) Stream(ctx context.Context, b common.SessionBinding, f bluetooth.Format, pcm io.Reader) error {
	c, err := u.auth.client()
	if err != nil {
		return err
	}
	cred := u.credential()
	if cred == "" {
		return errNoCredential
	}
	sid := b.SessionId.String()
	u.log.Info("capture: uploading the phone's audio", "session", sid, "rate", f.Rate, "channels", f.Channels)
	err = c.UploadCaptureAudio(ctx, cred, b.SessionId, b.RuntimeId,
		controlclient.CaptureFormat{Rate: f.Rate, Channels: f.Channels, SampleFormat: f.SampleFormat}, pcm)
	if ctx.Err() != nil {
		u.log.Info("capture: upload ended", "session", sid)
		return nil
	}
	if err == nil {
		u.log.Info("capture: upload ended, the audio stopped", "session", sid)
		return nil
	}
	if d, ok := controlclient.RetryAfterOf(err); ok {
		u.log.Warn("capture: upload rate limited; dropping the audio until the server's retry time", "session", sid, "retryAfter", d)
		drain(ctx, pcm, d)
	}
	return err
}

// drain reads and drops pcm until d has passed or ctx ends. Its reader
// ends when the session closes pcm after Stream returns.
func drain(ctx context.Context, pcm io.Reader, d time.Duration) {
	go func() { _, _ = io.Copy(io.Discard, pcm) }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
