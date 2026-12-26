package sim

import (
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// uploadFake scripts uploadCaptureAudio of the fake Client API (guarded by
// fakeServer.mu).
type uploadFake struct {
	answer int // 0: read to the end and answer 204; else answer that status after the first bytes
	reqs   []*upReq
}

type upReq struct {
	query      url.Values
	bearer     string
	chunked    bool
	bytes      int64
	head       []byte // the first bytes of the body
	reads      []time.Time
	ended      bool // the body ended (EOF) or the request was abandoned
	endedClean bool
}

func (f *fakeServer) UploadCaptureAudio(w http.ResponseWriter, r *http.Request, _ clientapi.UploadCaptureAudioParams) {
	f.enter(r, "uploadCaptureAudio")
	req := &upReq{
		query: r.URL.Query(), bearer: r.Header.Get("Authorization"),
		chunked: r.ContentLength == -1 && len(r.TransferEncoding) > 0 && r.TransferEncoding[0] == "chunked",
	}
	f.mu.Lock()
	f.up.reqs = append(f.up.reqs, req)
	answer := f.up.answer
	f.mu.Unlock()
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Body.Read(buf)
		f.mu.Lock()
		if n > 0 {
			req.reads = append(req.reads, time.Now())
			if len(req.head) < 3528*5 {
				req.head = append(req.head, buf[:n]...)
			}
			req.bytes += int64(n)
		}
		f.mu.Unlock()
		if n > 0 && answer != 0 {
			f.mu.Lock()
			req.ended = true
			f.mu.Unlock()
			reply(w, answer, map[string]any{"error": map[string]any{"code": "session_not_active", "message": "x"}})
			return
		}
		if err != nil {
			f.mu.Lock()
			req.ended, req.endedClean = true, errors.Is(err, io.EOF)
			f.mu.Unlock()
			if errors.Is(err, io.EOF) {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
	}
}

func (f *fakeServer) uploads() []upReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []upReq
	for _, r := range f.up.reqs {
		c := *r
		c.reads = append([]time.Time(nil), r.reads...)
		out = append(out, c)
	}
	return out
}

// captureNode is a node with an unmuted capture session.
func captureNode(t *testing.T, valid, renew int) (*Node, *fakeServer, func(path, body string) apiResp) {
	t.Helper()
	n, key, f := authNode(t, true, time.Second, valid, renew)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "capture")); r.status != 200 {
		t.Fatalf("prepare: %d %s", r.status, r.raw)
	}
	waitSession(t, n, "unmuted", unmuted)
	return n, f, func(path, body string) apiResp { return apiCall(t, n, key, "POST", path, body) }
}

func waitUpload(t *testing.T, n *Node, what string, pred func(*simclient.CaptureUploadState) bool) *simclient.CaptureUploadState {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) {
		if u := n.State().CaptureUpload; u != nil && pred(u) {
			return u
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("upload not %s: %+v", what, n.State().CaptureUpload)
	return nil
}

func ended(u *simclient.CaptureUploadState) bool { return !u.Running }

// Verifies: FR-AUDIO-001, NFR-AUDIO-006 (a real-time chunked 1 kHz tone at -12 dBFS, stopped on request)
func TestStreamCaptureTone(t *testing.T) {
	n, f, _ := captureNode(t, 3000, 300)
	if err := n.StreamCapture(simclient.CaptureStreamRequest{Action: simclient.CaptureStart}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if err := n.StreamCapture(simclient.CaptureStreamRequest{Action: simclient.CaptureStop}); err != nil {
		t.Fatal(err)
	}
	u := waitUpload(t, n, "ended", ended)
	if u.EndReason != simclient.UploadStopped || u.Status != 204 {
		t.Fatalf("upload: %+v", u)
	}
	// Real time: about 0.6 s of 44.1 kHz stereo s16le, never a burst.
	want := int64(44100 * 4 * 6 / 10)
	if u.BytesSent < want/2 || u.BytesSent > want*3/2 || u.BytesSent%3528 != 0 {
		t.Fatalf("bytes = %d, want about %d in 20 ms chunks", u.BytesSent, want)
	}
	reqs := f.uploads()
	if len(reqs) != 1 {
		t.Fatalf("uploads: %d", len(reqs))
	}
	r := reqs[0]
	q := r.query
	if q.Get("sessionId") != sidA || q.Get("runtimeId") != rtA || q.Get("format") != "s16le" || q.Get("rate") != "44100" || q.Get("channels") != "2" {
		t.Fatalf("query: %v", q)
	}
	if r.bearer != "Bearer "+testCred || !r.chunked || !r.endedClean || r.bytes != u.BytesSent {
		t.Fatalf("request: bearer=%q chunked=%v clean=%v bytes=%d", r.bearer, r.chunked, r.endedClean, r.bytes)
	}
	// The tone: both channels equal, peak at -12 dBFS, about 40 zero crossings in 20 ms * 10.
	head := r.head[:3528*5]
	peak, crossings := 0, 0
	prev := int16(0)
	for i := 0; i < len(head); i += 4 {
		l, rr := int16(binary.LittleEndian.Uint16(head[i:])), int16(binary.LittleEndian.Uint16(head[i+2:])) //nolint:gosec // reading signed samples
		if l != rr {
			t.Fatalf("channels differ at frame %d", i/4)
		}
		peak = max(peak, int(max(l, -l)))
		if (prev < 0) != (l < 0) {
			crossings++
		}
		prev = l
	}
	frames := len(head) / 4
	if peak < 8150 || peak > 8231 {
		t.Fatalf("peak = %d, want 8231 (-12 dBFS)", peak)
	}
	if wantC := 2 * frames * 1000 / 44100; crossings < wantC-2 || crossings > wantC+2 {
		t.Fatalf("zero crossings = %d, want about %d (1 kHz)", crossings, wantC)
	}
	// The journal records the upload.
	sent := sentWith(n, "uploadCaptureAudio")
	if len(sent) != 1 || sent[0].Status != 204 || sent[0].Upload == nil || sent[0].Upload.EndReason != simclient.UploadStopped ||
		sent[0].Upload.BytesSent != u.BytesSent || sent[0].Upload.StartedAt.IsZero() || sent[0].Session == nil || sent[0].Session.SessionID != sidA {
		t.Fatalf("journal: %+v", sent)
	}
	if n.State().LocalSession == nil {
		t.Fatal("stopping the upload cleared the session")
	}
}

// Verifies: FR-AUDIO-001 (denials: only a capture session with authority uploads; bad options)
func TestStreamCaptureRefusals(t *testing.T) {
	n, key, f := authNode(t, true, time.Second, 3000, 300)
	status := func(err error) int {
		var ce *ControlError
		if errors.As(err, &ce) {
			return ce.Status
		}
		return 0
	}
	start := simclient.CaptureStreamRequest{Action: simclient.CaptureStart}
	if s := status(n.StreamCapture(start)); s != 409 {
		t.Fatalf("no session: %d", s)
	}
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "output"))
	waitSession(t, n, "unmuted", unmuted)
	if s := status(n.StreamCapture(start)); s != 409 {
		t.Fatalf("output session: %d", s)
	}
	apiCall(t, n, key, "POST", stopPath(sidA), `{}`)
	f.set(func() { f.auth.status = 500 }) // no grant: the session stays prepared
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidB, rtB, 1, "capture"))
	if s := status(n.StreamCapture(start)); s != 409 {
		t.Fatalf("no authority: %d", s)
	}
	f.set(func() { f.auth = authFake{valid: 3000, renew: 300, inc: 7} })
	waitSession(t, n, "unmuted", unmuted)
	bad := []simclient.CaptureStreamRequest{
		{Action: "pause"}, {Action: "start", Rate: 22050}, {Action: "start", FrequencyHz: 19},
		{Action: "start", Rate: 44100, FrequencyHz: 22050}, {Action: "start", EndAfterMs: -1},
		{Action: "start", Pause: &simclient.CapturePause{AfterMs: 0, ForMs: 0}},
	}
	for _, b := range bad {
		if s := status(n.StreamCapture(b)); s != 400 {
			t.Fatalf("%+v: %d", b, s)
		}
	}
	if len(f.uploads()) != 0 {
		t.Fatal("a refused start reached the server")
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, nil); err != nil {
		t.Fatal(err)
	}
	if s := status(n.StreamCapture(start)); s != 409 {
		t.Fatalf("offline: %d", s)
	}
}
