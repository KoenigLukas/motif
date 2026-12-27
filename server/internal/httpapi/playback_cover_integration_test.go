//go:build integration

package httpapi

import (
	"bytes"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptrace"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The phone's state and cover against real PostgreSQL, through the real HTTP
// stacks of both APIs (reportSessionEvent, uploadBluetoothCover,
// getSessionCover, PlaybackSession).

type coverFixture struct {
	*captureFixture
	session        string
	capture, other pgtype.UUID
	inc            int
}

func newCoverFixture(t *testing.T) *coverFixture {
	t.Helper()
	f := &coverFixture{captureFixture: newCaptureFixture(t)}
	f.session, f.capture, f.other = f.bluetoothSession()
	f.inc = f.granted(f.renew(f.capture, f.session, f.runtime())).Incarnation
	return f
}

// report sends an event of the capture node and checks it was acknowledged.
func (f *coverFixture) report(typ, extra string) {
	f.t.Helper()
	checkAnswer(f.t, f.event(f.capture, f.session, f.inc, typ, uuid.NewString(), extra), 204, "")
}

func (f *coverFixture) phone(state string, controls ...string) {
	f.t.Helper()
	list := ""
	if len(controls) > 0 {
		list = `"` + strings.Join(controls, `","`) + `"`
	}
	f.report("bluetooth_playback_changed", `,"playback":{"state":"`+state+`","controls":[`+list+`]}`)
}

// song reports a song and returns its trackId.
func (f *coverFixture) song(title string) string {
	f.t.Helper()
	id := uuid.NewString()
	f.track(f.capture, f.session, f.inc, `{"title":"`+title+`","trackId":"`+id+`"}`)
	return id
}

func (f *coverFixture) coverPath(runtime, trackID string) string {
	return f.client.URL + "/client/v1/bluetooth-cover?sessionId=" + f.session + "&runtimeId=" + runtime + "&trackId=" + trackID
}

// coverRequest is an upload as the node of speaker. Its answer is checked
// against client-api.yaml.
func (f *coverFixture) coverRequest(speaker pgtype.UUID, url string, body io.Reader, credential string) (*http.Client, *http.Request) {
	f.t.Helper()
	c := newClient(f.t, f.client, "", f.nodes[speaker].srv.TLS.Certificates[0])
	c.Transport = contracttest.Load(f.t, "client-api.yaml").Transport(f.t, c.Transport, contracttest.Answers)
	req, err := http.NewRequestWithContext(f.t.Context(), http.MethodPost, url, body)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	return c, req
}

func (f *coverFixture) send(c *http.Client, req *http.Request) *http.Response {
	f.t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (f *coverFixture) upload(trackID string, body []byte) *http.Response {
	f.t.Helper()
	return f.send(f.coverRequest(f.capture, f.coverPath(f.runtime(), trackID), bytes.NewReader(body), testCredential))
}

func (f *coverFixture) view(d device) map[string]any {
	f.t.Helper()
	return readJSON(f.t, f.sessionGet(f.session, d))
}

func (f *coverFixture) coverID() string {
	f.t.Helper()
	track, _ := f.view(f.admin)["bluetoothTrack"].(map[string]any)
	id, _ := track["coverId"].(string)
	return id
}

func (f *coverFixture) wantControls(what string, want ...any) {
	f.t.Helper()
	if want == nil {
		want = []any{}
	}
	if got := f.view(f.admin)["controls"]; !reflect.DeepEqual(got, any(want)) {
		f.t.Errorf("%s: controls = %v, want %v", what, got, want)
	}
}

func (f *coverFixture) cover(coverID string, d device) *http.Response {
	f.t.Helper()
	return f.get("/playback/sessions/"+f.session+"/covers/"+coverID, d)
}

var testJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3, 4}

// Verifies: FR-AUDIO-023 (the cover of the current song is served to everyone
// with Use and to nobody else, a new song drops it, a late, too large or other
// picture is refused), FR-PLAY-007, NFR-PERM-001 (denial)
func TestBluetoothCoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newCoverFixture(t)
	png := pngBytes()

	// Only a connected phone's current song takes a cover.
	wantError(t, f.upload(uuid.NewString(), png), 409, errcode.SessionNotActive)
	f.report("source_connected", "")
	wantError(t, f.upload(uuid.NewString(), png), 409, errcode.StaleTrack)
	song := f.song("Quiet One")
	if got := f.coverID(); got != "" {
		t.Errorf("a cover before any upload: %s", got)
	}
	before := f.state(f.session).incarnation
	checkAnswer(t, f.upload(song, png), 204, "")
	id := f.coverID()
	if id == "" || f.state(f.session).incarnation != before {
		t.Fatalf("coverId %q, incarnation %d -> %d", id, before, f.state(f.session).incarnation)
	}

	resp := f.cover(id, f.admin)
	checkAnswer(t, resp, 200, "")
	got, err := io.ReadAll(resp.Body)
	etag := resp.Header.Get("ETag")
	if err != nil || !bytes.Equal(got, png) || resp.Header.Get("Content-Type") != "image/png" || etag == "" ||
		resp.Header.Get("Cache-Control") != coverCacheControl || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("cover answer: %d bytes, %v, %v", len(got), resp.Header, err)
	}
	headers := map[string]string{"Cookie": access(f.admin.access), "If-None-Match": etag}
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/playback/sessions/"+f.session+"/covers/"+id, "", headers), 304, "")
	wantError(t, f.cover(id, f.cara), 404, errcode.NotFound)
	wantError(t, f.cover(uuid.NewString(), f.admin), 404, errcode.NotFound)

	// Use on the origin is enough; the cover belongs to its session alone.
	f.rdb.speakerGroupGrant(f.bertID, f.rdb.id(`SELECT origin_group_id FROM playback_sessions WHERE id = $1`, f.session), false)
	checkAnswer(t, f.cover(id, f.bert), 200, "")
	other := decodeStarted(t, f.start("speaker", f.speaker("Lamp", pgtype.UUID{}), f.admin)).ID
	wantError(t, f.get("/playback/sessions/"+other+"/covers/"+id, f.admin), 404, errcode.NotFound)

	// A repeat of the same song keeps the cover; a new picture gets a new ID.
	f.track(f.capture, f.session, f.inc, `{"title":"Quiet One","trackId":"`+song+`"}`)
	if f.coverID() != id {
		t.Error("the same song again dropped the cover")
	}
	checkAnswer(t, f.upload(song, testJPEG), 204, "")
	next := f.coverID()
	if next == id || next == "" {
		t.Errorf("coverId of the second picture = %q", next)
	}
	wantError(t, f.cover(id, f.admin), 404, errcode.NotFound)
	if ct := f.cover(next, f.admin).Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q", ct)
	}

	// The next song has no cover, and the old song's picture is stale.
	second := f.song("Quiet Two")
	if f.coverID() != "" {
		t.Error("the next song kept the cover")
	}
	wantError(t, f.cover(next, f.admin), 404, errcode.NotFound)
	wantError(t, f.upload(song, png), 409, errcode.StaleTrack)

	// Refused pictures and callers.
	full := append(bytes.Clone(png), make([]byte, maxCoverUploadBytes-len(png))...)
	tooLarge := append(bytes.Clone(full), 0)
	for name, body := range map[string][]byte{"empty": nil, "gif": []byte("GIF89a...")} {
		resp := f.upload(second, body)
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 400 || !strings.Contains(string(raw), ProblemUnsupportedImage) || !strings.Contains(string(raw), `"/"`) {
			t.Errorf("%s = %d %s", name, resp.StatusCode, raw)
		}
	}
	wantError(t, f.upload(second, tooLarge), 413, errcode.BodyTooLarge)
	// Without a Content-Length.
	wantError(t, f.send(f.coverRequest(f.capture, f.coverPath(f.runtime(), second), io.MultiReader(bytes.NewReader(tooLarge)), testCredential)), 413, errcode.BodyTooLarge)
	wantError(t, f.send(f.coverRequest(f.other, f.coverPath(f.runtime(), second), bytes.NewReader(png), testCredential)), 409, errcode.SessionNotActive)
	wantError(t, f.send(f.coverRequest(f.capture, f.coverPath(uuid.NewString(), second), bytes.NewReader(png), testCredential)), 409, errcode.SessionNotActive)
	wantError(t, f.send(f.coverRequest(f.capture, f.coverPath(f.runtime(), second), bytes.NewReader(png), "")), 401, errcode.Unauthenticated)
	c, req := f.coverRequest(f.capture, f.coverPath(f.runtime(), second), bytes.NewReader(png), testCredential)
	req.Header.Set("Content-Type", "image/png")
	wantError(t, f.send(c, req), 400, errcode.InvalidContentType)
	if f.coverID() != "" {
		t.Error("a refused upload left a cover")
	}
	checkAnswer(t, f.upload(second, full), 204, "")

	// The song changes while the body is being read.
	third := f.song("Quiet Three")
	pr, pw := io.Pipe()
	c, req = f.coverRequest(f.capture, f.coverPath(f.runtime(), third), pr, testCredential)
	tr := f.client.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.Certificates = []tls.Certificate{f.nodes[f.capture].srv.TLS.Certificates[0]}
	tr.ExpectContinueTimeout = time.Minute
	c.Transport = tr
	req.Header.Set("Expect", "100-continue")
	reading := make(chan struct{})
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{Got100Continue: func() { close(reading) }}))
	answer := make(chan *http.Response, 1)
	go func() {
		resp, err := c.Do(req)
		if err != nil {
			t.Error(err)
		}
		answer <- resp
	}()
	select {
	case <-reading:
	case <-time.After(20 * time.Second):
		t.Fatal("the server did not start to read the body")
	}
	f.song("Quiet Four") // needs no lock of the running upload
	_, _ = pw.Write(png)
	_ = pw.Close()
	if resp := <-answer; resp != nil {
		defer resp.Body.Close()
		wantError(t, resp, 409, errcode.StaleTrack)
	}
	if f.coverID() != "" {
		t.Error("the late cover sits on the next song")
	}

	f.logMu.Lock()
	defer f.logMu.Unlock()
	if out := f.logs.String(); out == "" || strings.Contains(out, "Quiet") {
		t.Errorf("log = %q, want lines without a song", out)
	}
}

// Verifies: FR-AUDIO-023 (the session follows the phone's state: a pause keeps
// the session, its members, song and cover, and takes audio; controls follow
// the phone), FR-AUDIO-016 (a paused phone that disconnects gets the grace and
// may come back paused; song, cover and controls go with it and at the end),
// IR-PLAY-003 (the event is refused without playback and has no effect in
// another status)
func TestBluetoothPlaybackStateWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newCoverFixture(t)

	f.phone("paused", "resume") // the source still waits: no effect
	if st := f.state(f.session); st.source != "waiting" || f.app.sessions.PhoneControls(uuid.MustParse(f.session)) != (playback.PhoneControls{}) {
		t.Errorf("an event while waiting changed the session: %+v", st)
	}
	f.wantControls("while waiting")
	f.report("source_connected", "")
	f.wantControls("connected, before any report")
	f.phone("playing", "pause", "next", "previous")
	f.wantControls("playing", "pause", "next", "previous")
	song := f.song("Quiet Song")
	checkAnswer(t, f.upload(song, pngBytes()), 204, "")
	cover := f.coverID()

	before := f.state(f.session)
	f.phone("paused", "resume", "next")
	st := f.state(f.session)
	if st.source != "paused" || st.lifecycle != "active" || st.deadline != nil || st.incarnation != before.incarnation+1 || !reflect.DeepEqual(st.members, before.members) {
		t.Errorf("after the pause: %+v, before %+v", st, before)
	}
	f.wantControls("paused", "resume", "next")
	if f.coverID() != cover {
		t.Error("the pause dropped the cover")
	}
	f.phone("paused", "resume") // other controls alone: no new incarnation
	f.wantControls("other controls", "resume")
	if again := f.state(f.session); again.incarnation != st.incarnation {
		t.Errorf("controls moved the incarnation %d -> %d", st.incarnation, again.incarnation)
	}
	checkAnswer(t, f.upload(song, testJPEG), 204, "")
	// Audio may flow just before the event says that the phone plays.
	audio := f.captureFixture.upload(f.capture, f.query(f.session), testCredential)
	_ = audio.w.Close()
	audio.want(t, 204, "")

	// A receiver's report and a broken event change nothing.
	checkAnswer(t, f.event(f.other, f.session, 1, "bluetooth_playback_changed", uuid.NewString(), `,"playback":{"state":"playing","controls":[]}`), 204, "")
	f.loose = true
	for _, tc := range []struct{ typ, extra, field string }{
		{"bluetooth_playback_changed", ``, "/playback"},
		{"output_recovered", `,"playback":{"state":"playing","controls":[]}`, "/playback"},
		{"bluetooth_playback_changed", `,"playback":{"state":"stopped","controls":[]}`, "/playback/state"},
		{"bluetooth_playback_changed", `,"playback":{"state":"playing","controls":["seek"]}`, "/playback/controls/0"},
		{"bluetooth_playback_changed", `,"playback":{"state":"playing","controls":["next","next"]}`, "/playback/controls/1"},
	} {
		resp := f.event(f.capture, f.session, f.inc, tc.typ, uuid.NewString(), tc.extra)
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 400 || !strings.Contains(string(raw), `"`+tc.field+`"`) {
			t.Errorf("%s %s = %d %s, want 400 %s", tc.typ, tc.extra, resp.StatusCode, raw, tc.field)
		}
	}
	f.loose = false
	if st := f.state(f.session); st.source != "paused" {
		t.Errorf("source = %s, want paused", st.source)
	}

	// Disconnect while paused: the grace, without song, cover or controls.
	f.report("source_disconnected", "")
	if st := f.state(f.session); st.source != "reconnect_wait" || st.deadline == nil {
		t.Fatalf("after the loss of a paused phone: %+v", st)
	}
	f.wantControls("during the grace")
	if _, kept := f.app.sessions.Cover(uuid.MustParse(f.session)); kept || f.app.sessions.BluetoothTrack(uuid.MustParse(f.session)).Title != "" {
		t.Error("the lost phone's song or cover is kept")
	}
	f.phone("playing", "pause")
	if st := f.state(f.session); st.source != "reconnect_wait" {
		t.Errorf("a state during the grace moved the source to %s", st.source)
	}
	f.report("source_connected", "")
	f.phone("paused", "resume")
	if st := f.state(f.session); st.source != "paused" || st.deadline != nil {
		t.Errorf("back paused: %+v", st)
	}

	// A stop releases everything, also when the session stays stopping.
	song = f.song("Quiet Last")
	checkAnswer(t, f.upload(song, pngBytes()), 204, "")
	cover = f.coverID()
	f.nodes[f.other].failStop(refuse(500, "cleanup_failed"))
	decodeStop(t, f.stop(f.session, "", f.admin))
	if _, kept := f.app.sessions.Cover(uuid.MustParse(f.session)); kept || f.app.sessions.PhoneControls(uuid.MustParse(f.session)) != (playback.PhoneControls{}) {
		t.Error("a stopping session keeps the phone's data")
	}
	f.wantControls("while stopping")
	wantError(t, f.cover(cover, f.admin), 404, errcode.NotFound)
	wantError(t, f.upload(song, pngBytes()), 409, errcode.SessionNotActive)
	decodeStop(t, f.stop(f.session, "", f.admin))
	wantError(t, f.cover(cover, f.admin), 404, errcode.NotFound)
	if f.app.sessions.Len() != 0 {
		t.Errorf("an ended session left registry state (%d)", f.app.sessions.Len())
	}
}
