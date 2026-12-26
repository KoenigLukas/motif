package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The simulated phone of a capture session (contracts/node-sim.md, "Control
// of the phone", "Set phone", "Upload cover"; FR-AUDIO-023, ADR 0125).

const (
	// phoneConfirmTimeout is how long a control waits for the phone.
	phoneConfirmTimeout = 3 * time.Second
	// commandUnconfirmed is how long an unreported pause or resume keeps the
	// opposite command from being answered by the state already held, as in
	// the node agent.
	commandUnconfirmed = 10 * time.Second
	// coverTimeout bounds one uploadBluetoothCover (client-api.yaml).
	coverTimeout = 10 * time.Second
	// coverTooLargeBytes is one byte over the contract's 512 KiB.
	coverTooLargeBytes = 512<<10 + 1
)

func validPlayback(p simclient.Playback) bool {
	if !slices.Contains(clientapi.RuleSessionEventPlaybackStateEnum, p.State) {
		return false
	}
	for i, c := range p.Controls {
		if !slices.Contains(clientapi.RuleSessionEventPlaybackControlsItemEnum, c) || slices.Contains(p.Controls[:i], c) {
			return false
		}
	}
	return true
}

// clonePlayback copies p; the copy's controls are never null on the wire.
func clonePlayback(p *simclient.Playback) *simclient.Playback {
	if p == nil {
		return nil
	}
	return &simclient.Playback{State: p.State, Controls: append([]string{}, p.Controls...)}
}

func (n *Node) phoneModeLocked() string {
	if n.phoneSilent {
		return simclient.PhoneSilent
	}
	return simclient.PhoneObey
}

// SetPhone is "Set phone".
func (n *Node) SetPhone(mode string) error {
	if mode != simclient.PhoneObey && mode != simclient.PhoneSilent {
		return newControlErr(http.StatusBadRequest, "mode must be obey or silent")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.phoneSilent = mode == simclient.PhoneSilent
	n.logLocked("info", "phone set to "+mode)
	return nil
}

// ---- Node API: controlBluetoothPlayback ----

var bluetoothControls = []string{
	string(nodeapi.Pause), string(nodeapi.Resume), string(nodeapi.Next), string(nodeapi.Previous),
}

// phoneEvent is the event an obeying phone causes, sent before the answer.
type phoneEvent struct {
	ref  simclient.SessionRef
	typ  string
	body map[string]any
}

func (a *api) controlPlayback(r *http.Request) (any, *apiError) {
	sid := r.PathValue("sessionId")
	if !uuidPattern.MatchString(sid) {
		return nil, malformedPath("sessionId")
	}
	noteSession(r, simclient.SessionRef{SessionID: sid})
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "session", "action")
	var b binding
	if raw, ok := obj["session"]; !ok {
		problems = append(problems, fieldProblem{Field: "/session", Problem: "required"})
	} else if p := checkBinding(raw, "/session"); len(p) > 0 {
		problems = append(problems, p...)
	} else {
		b = parseBinding(raw)
		noteSession(r, b.ref())
	}
	action, p := enumField(obj, "action", bluetoothControls)
	if problems = append(problems, p...); len(problems) > 0 {
		return nil, invalid(problems)
	}
	answer := map[string]any{"action": action}

	n := a.n
	// Commands reach the phone, and their events the server, in order.
	n.phoneMu.Lock()
	locked := true
	unlock := func() {
		if locked {
			locked = false
			n.phoneMu.Unlock()
		}
	}
	defer unlock()

	s, ev, wait, aerr := n.commandPhone(sid, b, action)
	switch {
	case aerr != nil:
		return nil, aerr
	case wait > 0: // a silent phone: other commands must not queue behind it
		unlock()
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
		case <-s.done.Done():
		case <-r.Context().Done():
		case <-a.quit:
		}
		if s.done.Err() != nil {
			return nil, fail(errcode.SessionNotActive, "The session ended while the phone was asked.")
		}
		return nil, fail(errcode.PhoneNoResponse, "The phone did not confirm the command.")
	case ev != nil:
		n.sendPhoneEvent(s, ev)
		if s.done.Err() != nil {
			return nil, fail(errcode.SessionNotActive, "The session ended while the phone was asked.")
		}
	}
	return answer, nil
}

// commandPhone applies the state rules and lets the phone act. It returns the
// session, the event to send before the answer (nil when none) or how long to
// wait for a phone that does not react.
func (n *Node) commandPhone(sid string, b binding, action string) (*localSession, *phoneEvent, time.Duration, *apiError) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if b.sessionID != sid {
		return nil, nil, 0, fail(errcode.SessionNotActive, "The node holds no such session.")
	}
	if aerr := n.bindingProblemLocked(b); aerr != nil {
		return nil, nil, 0, aerr
	}
	s := n.sess
	switch {
	case s.state == simclient.SessionCleanupFailed:
		return nil, nil, 0, fail(errcode.SessionNotActive, "The session is being cleaned up.")
	case s.role != simclient.RoleCapture:
		return nil, nil, 0, fail(errcode.NotFound, "The node is not the capture node of this session.")
	case s.playback == nil || !slices.Contains(s.playback.Controls, action):
		return nil, nil, 0, fail(errcode.ControlUnavailable, "The phone does not take this control now.")
	}
	s.incarnation = b.incarnation // stored only for an accepted command
	n.logLocked("info", "phone control: "+action)
	want, opposite := "", "" // the states of a pause or resume
	switch action {
	case string(nodeapi.Pause):
		want, opposite = "paused", "playing"
	case string(nodeapi.Resume):
		want, opposite = "playing", "paused"
	}
	switch {
	case action == string(nodeapi.Previous), // a restarted song is not reported
		s.playback.State == want && time.Since(s.asked[opposite]) >= commandUnconfirmed:
		return s, nil, 0, nil
	case n.phoneSilent:
		wait := n.cfg.phoneTimeout
		if wait <= 0 {
			wait = phoneConfirmTimeout
		}
		if want != "" {
			if s.asked == nil {
				s.asked = map[string]time.Time{}
			}
			s.asked[want] = time.Now()
		}
		return s, nil, wait, nil
	}
	ev := &phoneEvent{ref: binding{s.sessionID, s.runtimeID, s.incarnation}.ref(), typ: "bluetooth_playback_changed"}
	ev.body = eventBody(newID(), ev.typ, 0, binding{s.sessionID, s.runtimeID, s.incarnation})
	if action == string(nodeapi.Next) {
		n.songs++
		s.trackID = newID()
		ev.typ = "bluetooth_track_changed"
		ev.body["type"] = ev.typ
		ev.body["track"] = map[string]string{
			"title": fmt.Sprintf("Simulated song %d", n.songs), "artist": "Simulated artist", "trackId": s.trackID,
		}
		return s, ev, 0, nil
	}
	s.playback.State = want
	delete(s.asked, want)
	ev.body["playback"] = clonePlayback(s.playback)
	return s, ev, 0, nil
}

// sendPhoneEvent sends the event of an obeyed command and returns once the
// server answered it (or the call bound passed).
func (n *Node) sendPhoneEvent(s *localSession, ev *phoneEvent) {
	status, raw, err := n.postEvent(ev.ref, ev.typ, ev.body, 0)
	if err != nil || status != http.StatusConflict || errCodeOf(raw) != string(errcode.SessionNotActive) {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sess == s {
		n.muteAndClearLocked(s, "the server answered session_not_active to an event")
	}
}

// ---- "Upload cover" ----

// coverPicture is the built-in body of an "Upload cover" picture.
func coverPicture(name string) ([]byte, bool) {
	var buf bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.RGBA{R: 200, A: 255}, color.RGBA{B: 200, A: 255}})
	for i := range 8 {
		img.SetColorIndex(i, i, 1)
	}
	var err error
	switch name {
	case simclient.CoverJPEG:
		err = jpeg.Encode(&buf, img, nil)
	case simclient.CoverPNG:
		err = png.Encode(&buf, img)
	case simclient.CoverGIF:
		err = gif.Encode(&buf, img, nil)
	case simclient.CoverTooLarge: // a JPEG start: only its size is wrong
		if err = jpeg.Encode(&buf, img, nil); err == nil {
			buf.Write(make([]byte, coverTooLargeBytes-buf.Len()))
		}
	default:
		return nil, false
	}
	return buf.Bytes(), err == nil
}

// expectContinue holds the body back until the server asks for it: it refuses
// a declared size without reading, and a body still being written then would
// lose that answer to a connection reset.
func expectContinue(_ context.Context, req *http.Request) error {
	req.Header.Set("Expect", "100-continue")
	return nil
}

// UploadCover sends uploadBluetoothCover for the given or the last trackId.
// The server's answer is in the result; it changes nothing on the node.
func (n *Node) UploadCover(req simclient.CoverRequest) (simclient.CoverResult, error) {
	var res simclient.CoverResult
	body, ok := coverPicture(req.Picture)
	switch {
	case !ok:
		return res, newControlErr(http.StatusBadRequest, "picture must be jpeg, png, gif or too_large")
	case req.TrackID != "" && !uuidPattern.MatchString(req.TrackID):
		return res, newControlErr(http.StatusBadRequest, "trackId is not a UUID")
	}
	n.mu.Lock()
	s := n.sess
	var err error
	switch {
	case s == nil:
		err = newControlErr(http.StatusConflict, "the node holds no session")
	case s.role != simclient.RoleCapture:
		err = newControlErr(http.StatusConflict, "only a capture session uploads a cover")
	case n.mode == modeOffline:
		err = newControlErr(http.StatusConflict, "the node is offline")
	case n.credential == "":
		err = newControlErr(http.StatusConflict, "the node has no credential")
	case req.TrackID == "" && s.trackID == "":
		err = newControlErr(http.StatusConflict, "the node has sent no trackId")
	}
	if err != nil {
		n.mu.Unlock()
		return res, err
	}
	res.TrackID = req.TrackID
	if res.TrackID == "" {
		res.TrackID = s.trackID
	}
	ref := binding{s.sessionID, s.runtimeID, s.incarnation}.ref()
	client, epoch, credential, runCtx := n.client, n.epoch, n.credential, n.runCtx
	n.mu.Unlock()
	if runCtx == nil {
		runCtx = context.Background()
	}

	sid, _ := uuid.Parse(ref.SessionID)
	rid, _ := uuid.Parse(ref.RuntimeID)
	tid, _ := uuid.Parse(res.TrackID)
	bearer, fault := n.bearer("uploadBluetoothCover", credential)
	ctx, cancel := context.WithTimeout(runCtx, coverTimeout)
	defer cancel()
	resp, err := client.UploadBluetoothCoverWithBodyWithResponse(ctx,
		&clientapi.UploadBluetoothCoverParams{SessionId: sid, RuntimeId: rid, TrackId: tid},
		"application/octet-stream", bytes.NewReader(body), bearer, expectContinue)
	if err == nil {
		res.Status = resp.StatusCode()
		if len(resp.Body) > 0 && json.Valid(resp.Body) {
			res.Code = errCodeOf(resp.Body)
		}
	} else {
		res.Error = err.Error()
	}
	n.recordEntry(epoch, "uploadBluetoothCover", fault, res.Status, err, &ref, nil, "")
	return res, nil
}
