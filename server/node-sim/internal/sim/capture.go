package sim

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The capture upload of a simulated capture node (client-api.yaml
// uploadCaptureAudio, ADR 0077, D-194, FR-AUDIO-001, NFR-AUDIO-006): a
// generated sine tone sent in real time while the node holds authority, only
// when the test asks ("Stream capture").

const (
	// captureChunk is the pacing of the generated audio.
	captureChunk = 20 * time.Millisecond
	// captureAmplitude is -12 dBFS of a 16-bit sample: 32767 * 10^(-12/20).
	captureAmplitude = 8231
	// captureDefaultHz is the default tone.
	captureDefaultHz = 1000
	// captureEndGrace is how long a stopped upload waits for the server's
	// answer before it abandons the request.
	captureEndGrace = 2 * time.Second
)

// captureUpload is one running or finished upload.
type captureUpload struct {
	startedAt time.Time
	rate      int
	freq      int
	pause     *simclient.CapturePause
	endAfter  time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed when the upload and its journal entry are complete
	bytes  atomic.Int64

	mu      sync.Mutex
	reason  string // the first reason given
	status  int    // the server's answer, 0 when none
	running bool
}

// end records why the upload ends (the first reason wins) and stops the tone.
func (u *captureUpload) end(reason string) {
	u.mu.Lock()
	if u.reason == "" {
		u.reason = reason
	}
	u.mu.Unlock()
	u.cancel()
}

func (u *captureUpload) snapshot() *simclient.CaptureUploadState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return &simclient.CaptureUploadState{
		Running: u.running, StartedAt: u.startedAt, BytesSent: u.bytes.Load(), Rate: u.rate,
		EndReason: u.reason, Status: u.status,
	}
}

// endUploadLocked ends a running capture upload with the given reason. The
// caller holds n.mu; it does not wait.
func (n *Node) endUploadLocked(reason string) {
	if n.upload != nil {
		n.upload.end(reason)
	}
}

// StreamCapture starts or stops the capture upload ("Stream capture").
func (n *Node) StreamCapture(req simclient.CaptureStreamRequest) error {
	switch req.Action {
	case simclient.CaptureStop:
		n.mu.Lock()
		u := n.upload
		n.endUploadLocked(simclient.UploadStopped)
		n.mu.Unlock()
		if u != nil {
			waitDone(u.done)
		}
		return nil
	case simclient.CaptureStart:
		return n.startCapture(req)
	}
	return newControlErr(http.StatusBadRequest, "action must be start or stop")
}

func waitDone(ch <-chan struct{}) {
	select {
	case <-ch:
	case <-time.After(captureEndGrace + 3*time.Second):
	}
}

func validateCaptureStart(req simclient.CaptureStreamRequest) (rate, freq int, err error) {
	rate, freq = req.Rate, req.FrequencyHz
	if rate == 0 {
		rate = 44100
	}
	if freq == 0 {
		freq = captureDefaultHz
	}
	switch {
	case rate != 44100 && rate != 48000:
		err = newControlErr(http.StatusBadRequest, "rate must be 44100 or 48000")
	case freq < 20 || freq > 20000 || freq*2 >= rate:
		err = newControlErr(http.StatusBadRequest, "frequencyHz must be between 20 and 20000 and below half the rate")
	case req.EndAfterMs < 0:
		err = newControlErr(http.StatusBadRequest, "endAfterMs must not be negative")
	case req.Pause != nil && (req.Pause.AfterMs < 0 || req.Pause.ForMs <= 0):
		err = newControlErr(http.StatusBadRequest, "pause needs afterMs >= 0 and forMs > 0")
	}
	return rate, freq, err
}

// checkCaptureStartLocked reports why the node cannot upload now.
func (n *Node) checkCaptureStartLocked() error {
	s := n.sess
	switch {
	case s == nil:
		return newControlErr(http.StatusConflict, "the node holds no session")
	case s.role != simclient.RoleCapture:
		return newControlErr(http.StatusConflict, "only a capture session uploads audio")
	case n.mode == modeOffline:
		return newControlErr(http.StatusConflict, "the node is offline")
	case n.credential == "":
		return newControlErr(http.StatusConflict, "the node has no credential")
	case s.authorityDeadline.IsZero() || !time.Now().Before(s.authorityDeadline) || s.state == simclient.SessionCleanupFailed:
		return newControlErr(http.StatusConflict, "the node holds no playback authority")
	case n.runCtx == nil || n.stopped || n.runCtx.Err() != nil:
		return newControlErr(http.StatusConflict, "the node is stopping")
	}
	return nil
}

func (n *Node) startCapture(req simclient.CaptureStreamRequest) error {
	rate, freq, err := validateCaptureStart(req)
	if err != nil {
		return err
	}
	n.mu.Lock()
	if err := n.checkCaptureStartLocked(); err != nil {
		n.mu.Unlock()
		return err
	}
	// A new start replaces a running upload: the old one is closed first.
	old := n.upload
	n.endUploadLocked(simclient.UploadReplaced)
	n.mu.Unlock()
	if old != nil {
		waitDone(old.done)
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.checkCaptureStartLocked(); err != nil {
		return err
	}
	s := n.sess
	sid, _ := uuid.Parse(s.sessionID)
	rid, _ := uuid.Parse(s.runtimeID)
	params := &clientapi.UploadCaptureAudioParams{
		SessionId: sid, RuntimeId: rid, Format: clientapi.S16le,
		Rate: clientapi.UploadCaptureAudioParamsRate(rate), Channels: 2,
	}
	ctx, cancel := context.WithCancel(n.runCtx)
	u := &captureUpload{
		startedAt: time.Now().UTC(), rate: rate, freq: freq, pause: req.Pause,
		endAfter: time.Duration(req.EndAfterMs) * time.Millisecond,
		ctx:      ctx, cancel: cancel, done: make(chan struct{}), running: true,
	}
	n.upload = u
	ref := binding{s.sessionID, s.runtimeID, s.incarnation}.ref()
	client, epoch, credential, runCtx := n.client, n.epoch, n.credential, n.runCtx
	n.logLocked("info", fmt.Sprintf("capture upload started: %d Hz tone at %d Hz sample rate", freq, rate))
	n.authWG.Add(1)
	go func() {
		defer n.authWG.Done()
		n.runUpload(runCtx, u, client, epoch, credential, params, &ref)
	}()
	return nil
}

// runUpload sends the body and records the upload in the call journal when it
// ends. The upload's own 409 stops the streaming and nothing else: only the
// authority renewal clears the session (client-api.yaml uploadCaptureAudio).
func (n *Node) runUpload(runCtx context.Context, u *captureUpload, client *clientapi.ClientWithResponses, epoch int,
	credential string, params *clientapi.UploadCaptureAudioParams, ref *simclient.SessionRef,
) {
	defer close(u.done)
	bearer, fault := n.bearer("uploadCaptureAudio", credential)
	pr, pw := io.Pipe()
	reqCtx, cancelReq := context.WithCancel(runCtx)
	defer cancelReq()

	genDone := make(chan struct{})
	go func() {
		defer close(genDone)
		u.generate(pw)
		_ = pw.Close() // a clean end of the body
	}()
	// Once the tone has ended, the server has a short while to answer.
	go func() {
		select {
		case <-u.ctx.Done():
			t := time.NewTimer(captureEndGrace)
			defer t.Stop()
			select {
			case <-t.C:
				cancelReq()
			case <-reqCtx.Done():
			}
		case <-reqCtx.Done():
		}
	}()

	resp, err := client.UploadCaptureAudioWithBodyWithResponse(reqCtx, params, "application/octet-stream", pr, bearer)
	status := 0
	switch {
	case err == nil:
		status = resp.StatusCode()
		u.end(simclient.UploadAnswered)
	case runCtx.Err() != nil:
		u.end(simclient.UploadNodeStopped)
	default:
		u.end(simclient.UploadError)
	}
	_ = pr.CloseWithError(io.ErrClosedPipe)
	<-genDone

	u.mu.Lock()
	u.running, u.status = false, status
	reason := u.reason
	u.mu.Unlock()
	info := &simclient.UploadInfo{StartedAt: u.startedAt, BytesSent: u.bytes.Load(), EndReason: reason}
	n.recordEntry(epoch, "uploadCaptureAudio", fault, status, err, ref, info, "")
	n.mu.Lock()
	n.logLocked("info", fmt.Sprintf("capture upload ended: %s, %d bytes", reason, info.BytesSent))
	n.mu.Unlock()
}

// generate writes the tone in real time until the upload ends. During a
// pause it writes nothing and keeps the body open.
func (u *captureUpload) generate(w io.Writer) {
	perChunk := u.rate * int(captureChunk/time.Millisecond) / 1000
	buf := make([]byte, perChunk*4)
	step := 2 * math.Pi * float64(u.freq) / float64(u.rate)
	phase := 0.0
	tick := time.NewTicker(captureChunk)
	defer tick.Stop()
	start := time.Now()
	for {
		select {
		case <-u.ctx.Done():
			return
		case <-tick.C:
		}
		el := time.Since(start)
		if u.endAfter > 0 && el >= u.endAfter {
			u.end(simclient.UploadEndedAfter)
			return
		}
		if p := u.pause; p != nil {
			from := time.Duration(p.AfterMs) * time.Millisecond
			if el >= from && el < from+time.Duration(p.ForMs)*time.Millisecond {
				continue
			}
		}
		for i := range perChunk {
			v := uint16(int16(math.Round(captureAmplitude * math.Sin(phase)))) //nolint:gosec // within int16
			binary.LittleEndian.PutUint16(buf[i*4:], v)
			binary.LittleEndian.PutUint16(buf[i*4+2:], v)
			phase += step
			if phase > 2*math.Pi {
				phase -= 2 * math.Pi
			}
		}
		nw, err := w.Write(buf)
		u.bytes.Add(int64(nw))
		if err != nil {
			return
		}
	}
}
