package sim

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// coverFake scripts uploadBluetoothCover of the fake Client API (guarded by
// fakeServer.mu).
type coverFake struct {
	status int // 0 answers 204
	code   string
	reqs   []coverReq
}

type coverReq struct {
	query  url.Values
	bearer string
	expect string
	body   []byte
}

func (f *fakeServer) UploadBluetoothCover(w http.ResponseWriter, r *http.Request, _ clientapi.UploadBluetoothCoverParams) {
	f.enter(r, "uploadBluetoothCover")
	f.mu.Lock()
	declared := f.covers.status == http.StatusRequestEntityTooLarge
	f.mu.Unlock()
	var body []byte
	if !declared { // the server refuses a declared size without reading
		body, _ = io.ReadAll(r.Body)
	}
	f.mu.Lock()
	f.covers.reqs = append(f.covers.reqs, coverReq{query: r.URL.Query(), bearer: r.Header.Get("Authorization"), expect: r.Header.Get("Expect"), body: body})
	status, code := f.covers.status, f.covers.code
	f.mu.Unlock()
	if status == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": "x"}})
}

var allControls = []string{"pause", "resume", "next", "previous"}

const trackA = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a51"

func emitOK(t *testing.T, n *Node, ev simclient.Event) {
	t.Helper()
	if r, err := n.EmitEvent(ev); err != nil || r.Status != 204 {
		t.Fatalf("emit %s: %+v %v", ev.Type, r, err)
	}
}

func emitPhone(t *testing.T, n *Node, state string, controls ...string) {
	t.Helper()
	emitOK(t, n, simclient.Event{Type: "bluetooth_playback_changed", Playback: &simclient.Playback{State: state, Controls: controls}})
}

// pressPhone posts controlBluetoothPlayback for the held session of captureNode.
func pressPhone(call func(path, body string) apiResp, action string) apiResp {
	return call("/sessions/"+sidA+"/bluetooth-control", `{"session":`+bindJSON(sidA, rtA, 7)+`,"action":"`+action+`"}`)
}

// Verifies: FR-AUDIO-023 (an obeying phone reports the new state or song before the answer; previous and a state already held send nothing)
func TestPhoneObeysControls(t *testing.T) {
	n, f, call := captureNode(t, 3000, 300)
	emitPhone(t, n, "playing", allControls...)

	songs := map[string]bool{}
	for i, step := range []struct {
		action, event, state string
	}{
		{"resume", "", "playing"},
		{"pause", "bluetooth_playback_changed", "paused"},
		{"pause", "", "paused"},
		{"resume", "bluetooth_playback_changed", "playing"},
		{"previous", "", "playing"},
		{"next", "bluetooth_track_changed", "playing"},
		{"next", "bluetooth_track_changed", "playing"},
	} {
		before := len(f.eventsSeen())
		if r := pressPhone(call, step.action); r.status != 200 || r.body["action"] != step.action {
			t.Fatalf("step %d %s: %d %s", i, step.action, r.status, r.raw)
		}
		sent := f.eventsSeen()[before:]
		if step.event == "" && len(sent) != 0 || step.event != "" && (len(sent) != 1 || sent[0]["type"] != step.event) {
			t.Fatalf("step %d %s: events %+v, want %q", i, step.action, sent, step.event)
		}
		ls := n.State().LocalSession
		if ls.Playback.State != step.state || len(ls.Playback.Controls) != 4 {
			t.Fatalf("step %d %s: phone %+v", i, step.action, ls.Playback)
		}
		switch step.event {
		case "bluetooth_playback_changed":
			if p, _ := sent[0]["playback"].(map[string]any); p["state"] != step.state {
				t.Fatalf("step %d: playback %+v", i, p)
			}
		case "bluetooth_track_changed":
			song, _ := sent[0]["track"].(map[string]any)
			id, _ := song["trackId"].(string)
			if id == "" || id != ls.TrackID || songs[id] || song["title"] == "" {
				t.Fatalf("step %d: song %+v, remembered %q", i, song, ls.TrackID)
			}
			songs[id] = true
		}
	}
}

// Verifies: FR-AUDIO-023 (the 200 comes only after the server answered the event)
func TestPhoneAnswersAfterItsEvent(t *testing.T) {
	n, f, call := captureNode(t, 3000, 300)
	emitPhone(t, n, "playing", allControls...)
	const delay = 400 * time.Millisecond
	f.set(func() { f.auth.eventDelay = delay })
	start := time.Now()
	if r := pressPhone(call, "pause"); r.status != 200 || time.Since(start) < delay {
		t.Fatalf("pause answered %d after %s, before its event", r.status, time.Since(start))
	}
}

// Verifies: FR-AUDIO-023 (without a reported player, or for a control it does not offer, nothing is sent)
func TestControlUnavailable(t *testing.T) {
	n, f, call := captureNode(t, 3000, 300)
	refused := func(when, action string) {
		t.Helper()
		before := len(f.eventsSeen())
		if r := pressPhone(call, action); r.status != 409 || r.errCode() != "control_unavailable" {
			t.Fatalf("%s: %d %s", when, r.status, r.raw)
		}
		if len(f.eventsSeen()) != before {
			t.Fatalf("%s: an event was sent", when)
		}
	}
	refused("before the phone reported", "pause")
	emitPhone(t, n, "playing", "pause", "next")
	refused("previous is not offered", "previous")
	emitPhone(t, n, "paused")
	refused("no player", "pause")
	emitPhone(t, n, "playing", allControls...)
	emitOK(t, n, simclient.Event{Type: "source_disconnected"})
	refused("after source_disconnected", "previous")
}

// Verifies: FR-AUDIO-023, IR-PLAY-003 (a silent phone times out; previous and a held state still answer; a stop ends the wait)
func TestSilentPhone(t *testing.T) {
	n, f, call := captureNode(t, 3000, 300)
	emitPhone(t, n, "playing", allControls...)
	if err := n.SetPhone(simclient.PhoneSilent); err != nil {
		t.Fatal(err)
	}
	const wait = 300 * time.Millisecond
	n.mu.Lock()
	n.cfg.phoneTimeout = wait
	n.mu.Unlock()

	before := len(f.eventsSeen())
	for _, action := range []string{"previous", "resume"} {
		if r := pressPhone(call, action); r.status != 200 {
			t.Fatalf("%s: %d %s", action, r.status, r.raw)
		}
	}
	for _, action := range []string{"pause", "next"} {
		start := time.Now()
		if r := pressPhone(call, action); r.status != 504 || r.errCode() != "phone_no_response" || time.Since(start) < wait {
			t.Fatalf("%s: %d %s after %s", action, r.status, r.raw, time.Since(start))
		}
	}
	if len(f.eventsSeen()) != before || n.State().LocalSession.Playback.State != "playing" {
		t.Fatalf("a silent phone reacted: %+v", f.eventsSeen()[before:])
	}

	n.mu.Lock()
	n.cfg.phoneTimeout = 4 * time.Second
	n.mu.Unlock()
	got := make(chan apiResp, 1)
	go func() { got <- pressPhone(call, "pause") }()
	time.Sleep(200 * time.Millisecond)
	if r := call("/sessions/"+sidA+"/stop", `{}`); r.status != 200 {
		t.Fatalf("stop: %d %s", r.status, r.raw)
	}
	if r := <-got; r.status != 409 || r.errCode() != "session_not_active" {
		t.Fatalf("control during a stop: %d %s", r.status, r.raw)
	}
}

// Verifies: FR-AUDIO-023 (a held state does not answer while the opposite command is unconfirmed; the phone's reports confirm both)
func TestSilentPhoneQuickSecondPress(t *testing.T) {
	n, _, call := captureNode(t, 3000, 300)
	emitPhone(t, n, "playing", allControls...)
	if err := n.SetPhone(simclient.PhoneSilent); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.cfg.phoneTimeout = 100 * time.Millisecond
	n.mu.Unlock()

	for _, action := range []string{"pause", "resume"} {
		if r := pressPhone(call, action); r.status != 504 || r.errCode() != "phone_no_response" {
			t.Fatalf("%s: %d %s", action, r.status, r.raw)
		}
	}
	emitPhone(t, n, "paused", allControls...)
	emitPhone(t, n, "playing", allControls...)
	if r := pressPhone(call, "resume"); r.status != 200 {
		t.Fatalf("resume after both reports: %d %s", r.status, r.raw)
	}
}

// Verifies: FR-AUDIO-023 (injected refusals apply to the control and the journal records it with its binding)
func TestControlFaultAndJournal(t *testing.T) {
	n, _, call := captureNode(t, 3000, 300)
	emitPhone(t, n, "playing", allControls...)
	if err := n.SetFault("controlBluetoothPlayback", simclient.Fault{Kind: simclient.FaultRefuse, Code: "speaker_busy"}); err != nil {
		t.Fatal(err)
	}
	if r := pressPhone(call, "pause"); r.status != 409 || r.errCode() != "speaker_busy" {
		t.Fatalf("refused: %d %s", r.status, r.raw)
	}
	if r := pressPhone(call, "pause"); r.status != 200 {
		t.Fatalf("after the one-shot fault: %d %s", r.status, r.raw)
	}
	var seen []simclient.JournalEntry
	for _, e := range n.State().ReceivedCalls {
		if e.Operation == "controlBluetoothPlayback" {
			seen = append(seen, e)
		}
	}
	if len(seen) != 2 || seen[0].Fault != simclient.FaultRefuse || seen[1].Status != 200 || seen[1].Session == nil || seen[1].Session.SessionID != sidA {
		t.Fatalf("journal: %+v", seen)
	}
}

// Verifies: FR-AUDIO-023, IR-PLAY-003 (phone mode, playback event and cover upload through the control interface)
func TestPhoneControlInterface(t *testing.T) {
	m, n, key, f := authNodeM(t, true, time.Second, 3000, 300)
	ts := httptest.NewServer(ControlHandler(m))
	t.Cleanup(ts.Close)
	c := simclient.New(ts.URL, nil)
	ctx := context.Background()
	id := n.State().SimID
	refusedWith := func(err error, status int, what string) {
		t.Helper()
		var se *simclient.StatusError
		if !errors.As(err, &se) || se.Status != status {
			t.Fatalf("%s: %v, want %d", what, err, status)
		}
	}
	jpegPicture := simclient.CoverRequest{Picture: simclient.CoverJPEG}

	_, err := c.UploadCover(ctx, id, jpegPicture)
	refusedWith(err, http.StatusConflict, "cover without a session")
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "capture")); r.status != 200 {
		t.Fatalf("prepare: %d %s", r.status, r.raw)
	}
	waitSession(t, n, "unmuted", unmuted)
	_, err = c.UploadCover(ctx, id, jpegPicture)
	refusedWith(err, http.StatusConflict, "cover without a trackId")

	for what, ev := range map[string]simclient.Event{
		"playback missing":     {Type: "bluetooth_playback_changed"},
		"playback on a track":  {Type: "bluetooth_track_changed", Playback: &simclient.Playback{State: "paused"}},
		"state not known":      {Type: "bluetooth_playback_changed", Playback: &simclient.Playback{State: "stopped"}},
		"control twice":        {Type: "bluetooth_playback_changed", Playback: &simclient.Playback{State: "paused", Controls: []string{"next", "next"}}},
		"trackId on a connect": {Type: "source_connected", TrackID: trackA},
		"trackId not an id":    {Type: "bluetooth_track_changed", TrackID: "x"},
	} {
		_, err := c.EmitEvent(ctx, id, ev)
		refusedWith(err, http.StatusBadRequest, what)
	}
	_, err = c.SetPhone(ctx, id, "deaf")
	refusedWith(err, http.StatusBadRequest, "phone mode")
	if st, err := c.SetPhone(ctx, id, simclient.PhoneSilent); err != nil || st.Phone != simclient.PhoneSilent {
		t.Fatalf("silent: %q %v", st.Phone, err)
	}
	if st, err := c.SetPhone(ctx, id, simclient.PhoneObey); err != nil || st.Phone != simclient.PhoneObey {
		t.Fatalf("obey: %q %v", st.Phone, err)
	}

	if r, err := c.EmitEvent(ctx, id, simclient.Event{Type: "bluetooth_track_changed", Title: "A", TrackID: trackA}); err != nil || r.Status != 204 {
		t.Fatalf("track: %+v %v", r, err)
	}
	upload := func(req simclient.CoverRequest) (simclient.CoverResult, coverReq) {
		t.Helper()
		res, err := c.UploadCover(ctx, id, req)
		if err != nil {
			t.Fatalf("upload %s: %v", req.Picture, err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		return res, f.covers.reqs[len(f.covers.reqs)-1]
	}
	pictures := map[string][]byte{}
	for _, name := range []string{simclient.CoverJPEG, simclient.CoverPNG, simclient.CoverGIF, simclient.CoverTooLarge} {
		res, req := upload(simclient.CoverRequest{Picture: name})
		if res.Status != 204 || res.TrackID != trackA || req.query.Get("trackId") != trackA ||
			req.query.Get("sessionId") != sidA || req.query.Get("runtimeId") != rtA || req.bearer != "Bearer "+testCred {
			t.Fatalf("%s: %+v %v %q", name, res, req.query, req.bearer)
		}
		pictures[name] = req.body
	}
	for name, format := range map[string]string{simclient.CoverJPEG: "jpeg", simclient.CoverPNG: "png", simclient.CoverGIF: "gif"} {
		if _, got, err := image.Decode(bytes.NewReader(pictures[name])); err != nil || got != format || len(pictures[name]) > 512<<10 {
			t.Fatalf("%s: %s %v, %d bytes", name, got, err, len(pictures[name]))
		}
	}
	if len(pictures[simclient.CoverTooLarge]) != 524289 {
		t.Fatalf("too_large has %d bytes", len(pictures[simclient.CoverTooLarge]))
	}

	const other = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a52"
	f.set(func() { f.covers.status, f.covers.code = 409, "stale_track" })
	res, req := upload(simclient.CoverRequest{Picture: simclient.CoverPNG, TrackID: other})
	if res.Status != 409 || res.Code != "stale_track" || req.query.Get("trackId") != other || n.State().LocalSession == nil {
		t.Fatalf("refused upload: %+v", res)
	}
	sent := sentWith(n, "uploadBluetoothCover")
	if last := sent[len(sent)-1]; last.Status != 409 || last.Session == nil || last.Session.SessionID != sidA {
		t.Fatalf("journal: %+v", last)
	}
	f.set(func() { f.covers.status, f.covers.code = 413, "body_too_large" })
	// The body waits for the server, so a reset cannot take the answer.
	if res, req := upload(simclient.CoverRequest{Picture: simclient.CoverTooLarge}); res.Status != 413 || res.Code != "body_too_large" || req.expect != "100-continue" {
		t.Fatalf("too large: %+v, Expect %q", res, req.expect)
	}
	_, err = c.UploadCover(ctx, id, simclient.CoverRequest{Picture: "bmp"})
	refusedWith(err, http.StatusBadRequest, "unknown picture")
}
