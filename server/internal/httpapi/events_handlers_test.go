package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// The streamEvents handler (ADR 0012, CON-APP-002) through the real HTTP
// stack over TLS, on a real event hub, with a fake session store. Answers
// that end are validated against app-api.yaml by the validating transport;
// the frames of open streams are validated against the ChangeEvent schema
// one by one (checkFrame).

func init() {
	// kin-openapi has no decoder for text/event-stream; the contract's
	// schema of the 200 body is a plain string.
	openapi3filter.RegisterBodyDecoder("text/event-stream", openapi3filter.PlainBodyDecoder)
}

// streamWait bounds every wait for a frame or the end of a stream. It equals
// the 5 seconds of FR-PLAY-010.
const streamWait = 5 * time.Second

// streamFixture serves the real streamEvents handler.
type streamFixture struct {
	t   *testing.T
	hub *events.Hub
	srv *httptest.Server
	c   *http.Client // validates requests and responses; buffers the body
	raw *http.Client // no validation, for open streams
}

type streamOptions struct {
	hub      *events.Hub
	requests config.Requests
	http2    bool
	// readTimeout and writeTimeout, when set, are the listener's whole-request
	// bounds (requests.read_timeout, requests.write_timeout).
	readTimeout, writeTimeout time.Duration
}

func newStreamFixture(t *testing.T, o streamOptions) *streamFixture {
	t.Helper()
	if o.hub == nil {
		o.hub = events.New(events.Options{})
	}
	keyed := testKeyed(t)
	now := time.Now()
	sessions := &fakeSessions{byHMAC: map[string]Session{
		string(keyed.Sum(aliceAccess)):  {ID: aliceSessionID, UserID: aliceID, AccessExpiresAt: now.Add(time.Hour)},
		string(keyed.Sum(aliceExpired)): {ID: otherSessionID, UserID: aliceID, AccessExpiresAt: now.Add(-time.Second)},
		string(keyed.Sum(adminAccess)):  {ID: adminSessionID, UserID: adminID, AccessExpiresAt: now.Add(time.Hour), IsAdmin: true},
	}}
	opts := BrowserOptions{
		DB: fakePinger{}, Sessions: sessions, Keyed: keyed, Origin: testOrigin,
		Requests: o.requests, Events: o.hub, Logger: discard(),
	}
	h := newBrowser(opts, appImplemented, func(s *appServer) appapi.StrictServerInterface { return s })
	if o.readTimeout > 0 || o.writeTimeout > 0 {
		f := &streamFixture{t: t, hub: o.hub}
		ts := httptest.NewUnstartedServer(h)
		ts.Config.ReadTimeout, ts.Config.WriteTimeout = o.readTimeout, o.writeTimeout
		ts.StartTLS()
		t.Cleanup(ts.Close)
		f.srv, f.c, f.raw = ts, newClient(t, ts, "app-api.yaml"), newClient(t, ts, "")
		return f
	}
	return startStreamServer(t, h, o.hub, o.http2)
}

// startStreamServer serves h over TLS, over HTTP/2 when http2 is set.
func startStreamServer(t *testing.T, h http.Handler, hub *events.Hub, http2 bool) *streamFixture {
	t.Helper()
	f := &streamFixture{t: t, hub: hub}
	if http2 {
		f.srv = httptest.NewUnstartedServer(h)
		f.srv.EnableHTTP2 = true
		f.srv.StartTLS()
		t.Cleanup(f.srv.Close)
		f.raw = f.srv.Client()
		f.c = &http.Client{Transport: contracttest.Load(t, "app-api.yaml").Transport(t, f.srv.Client().Transport, contracttest.Both)}
		return f
	}
	f.srv, f.c = tlsServer(t, h, "app-api.yaml", nil)
	f.raw = newClient(t, f.srv, "")
	return f
}

func (f *streamFixture) url() string { return f.srv.URL + "/api/v1/events" }

// sseFrame is one parsed frame: an event or a comment.
type sseFrame struct {
	id      string
	hasID   bool
	event   string
	data    string
	comment string
}

// sseStream is an open stream read frame by frame.
type sseStream struct {
	t      *testing.T
	resp   *http.Response
	frames chan sseFrame
	cancel context.CancelFunc
	// cursor is the ID of the cursor frame open read, if any.
	cursor string
}

// open opens a stream with the access token and Last-Event-ID ("" for
// none) and fails unless it answers 200 text/event-stream. Without
// Last-Event-ID it reads the stream's first frame, which must be the cursor
// (an id-only frame), into cursor.
func (f *streamFixture) open(token, lastEventID string) *sseStream {
	f.t.Helper()
	s := f.openRaw(token, lastEventID)
	if lastEventID == "" {
		s.cursor = s.cursorFrame()
	}
	return s
}

// cursorFrame reads the next frame, which must be an id-only frame, and
// returns its ID.
func (s *sseStream) cursorFrame() string {
	s.t.Helper()
	fr := s.next()
	if !fr.hasID || fr.id == "" || fr.event != "" || fr.data != "" || fr.comment != "" {
		s.t.Fatalf("frame %+v, want the id-only cursor frame", fr)
	}
	if _, err := strconv.ParseUint(fr.id, 10, 64); err != nil {
		s.t.Fatalf("cursor %q is not an event ID", fr.id)
	}
	return fr.id
}

// openRaw opens a stream like open but reads no frame.
func (f *streamFixture) openRaw(token, lastEventID string) *sseStream {
	f.t.Helper()
	h := map[string]string{}
	if token != "" {
		h["Cookie"] = access(token)
	}
	if lastEventID != "" {
		h["Last-Event-ID"] = lastEventID
	}
	return f.openWith(h)
}

// openWith opens a stream with these request headers but reads no frame.
func (f *streamFixture) openWith(header map[string]string) *sseStream {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url(), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := f.raw.Do(req)
	if err != nil {
		cancel()
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { cancel(); _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		f.t.Fatalf("status %d %s, want 200", resp.StatusCode, body)
	}
	checkStreamHeaders(f.t, resp)
	s := &sseStream{t: f.t, resp: resp, frames: make(chan sseFrame, 64), cancel: cancel}
	go readFrames(resp.Body, s.frames)
	return s
}

func checkStreamHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if resp.Header.Get("Content-Length") != "" {
		t.Errorf("a stream has no Content-Length: %v", resp.Header)
	}
}

// readFrames parses SSE frames from r into out and closes out at the end.
func readFrames(r io.Reader, out chan<- sseFrame) {
	defer close(out)
	sc := bufio.NewScanner(r)
	var fr sseFrame
	empty := true
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if !empty {
				out <- fr
			}
			fr, empty = sseFrame{}, true
			continue
		}
		empty = false
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch name {
		case "":
			fr.comment = value
		case "id":
			fr.id, fr.hasID = value, true
		case "event":
			fr.event = value
		case "data":
			fr.data = value
		default:
			fr.event = "unexpected field " + name
		}
	}
	if !empty {
		out <- sseFrame{event: "unterminated frame"}
	}
}

// next returns the next frame, failing after streamWait or at the end.
func (s *sseStream) next() sseFrame {
	s.t.Helper()
	select {
	case fr, ok := <-s.frames:
		if !ok {
			s.t.Fatal("the stream ended, want a frame")
		}
		return fr
	case <-time.After(streamWait):
		s.t.Fatalf("no frame within %s", streamWait)
	}
	return sseFrame{}
}

// event returns the next frame, which must be a valid event of type want.
func (s *sseStream) event(want events.Type) (sseFrame, events.ChangeEvent) {
	s.t.Helper()
	fr := s.next()
	ev := checkFrame(s.t, fr)
	if ev.Type != want {
		s.t.Fatalf("frame %+v, want event %s", fr, want)
	}
	return fr, ev
}

// ends waits for the end of the stream; no frame may come before it.
func (s *sseStream) ends() {
	s.t.Helper()
	select {
	case fr, ok := <-s.frames:
		if ok {
			s.t.Fatalf("frame %+v, want the end of the stream", fr)
		}
	case <-time.After(streamWait):
		s.t.Fatalf("the stream is still open after %s", streamWait)
	}
}

// quiet checks that no frame arrives for a short while.
func (s *sseStream) quiet() {
	s.t.Helper()
	select {
	case fr, ok := <-s.frames:
		s.t.Fatalf("frame %+v (open %v), want none", fr, ok)
	case <-time.After(100 * time.Millisecond):
	}
}

// checkFrame validates an event frame: its data is a ChangeEvent of the
// contract, its event field equals the type, and every type but signed_out
// carries an id.
func checkFrame(t *testing.T, fr sseFrame) events.ChangeEvent {
	t.Helper()
	if fr.comment != "" {
		t.Fatalf("comment %q, want an event", fr.comment)
	}
	var v any
	if err := json.Unmarshal([]byte(fr.data), &v); err != nil {
		t.Fatalf("data %q is not JSON: %v", fr.data, err)
	}
	schema := contracttest.Load(t, "app-api.yaml").OpenAPI().Components.Schemas["ChangeEvent"].Value
	if err := schema.VisitJSON(v); err != nil {
		t.Errorf("data %s violates ChangeEvent: %v", fr.data, err)
	}
	var ev events.ChangeEvent
	if err := json.Unmarshal([]byte(fr.data), &ev); err != nil {
		t.Fatal(err)
	}
	if fr.event != string(ev.Type) {
		t.Errorf("event field %q, data type %q", fr.event, ev.Type)
	}
	withID := ev.Type != events.TypeSignedOut // resync carries the cursor (D-209)
	if fr.hasID != withID || (withID && fr.id == "") {
		t.Errorf("frame %+v: id present %v, want %v", fr, fr.hasID, withID)
	}
	return ev
}

// waitStreams waits until the session has n open streams.
func (f *streamFixture) waitStreams(session uuid.UUID, n int) {
	f.t.Helper()
	deadline := time.Now().Add(streamWait)
	for f.hub.OpenStreams(session) != n {
		if time.Now().After(deadline) {
			f.t.Fatalf("open streams of the session = %d, want %d", f.hub.OpenStreams(session), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *streamFixture) publish(ev events.ChangeEvent, aud events.Audience) uint64 {
	f.t.Helper()
	id, err := f.hub.Publish(ev, aud)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

var (
	aliceUser    = uuid.UUID(aliceID.Bytes)
	aliceSession = uuid.UUID(aliceSessionID.Bytes)
	adminSession = uuid.UUID(adminSessionID.Bytes)
)

// Verifies: CON-APP-002, ADR 0012 (SSE framing of the 200 answer, validated
// against app-api.yaml: id, event and data lines, signed_out at the end)
func TestStreamEventsFramingAndContract(t *testing.T) {
	f := newStreamFixture(t, streamOptions{})
	// The first validation of a run is slow (kin-openapi prepares the
	// document); do it outside the timed part.
	checkAnswer(t, do(t, f.c, http.MethodGet, f.url(), "", nil), 401, errcode.Unauthenticated)
	type answer struct {
		resp *http.Response
		body string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, f.url(), nil)
		req.Header.Set("Cookie", access(aliceAccess))
		resp, err := f.c.Do(req) // the validating transport reads the whole stream
		if err != nil {
			got <- answer{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		got <- answer{resp: resp, body: string(b), err: err}
	}()
	f.waitStreams(aliceSession, 1)
	id := f.publish(events.Changed(events.ResourceUser, aliceUser), events.SelfOrAdmin(aliceUser))
	f.hub.EndSessions(aliceSession)

	var a answer
	select {
	case a = <-got:
	case <-time.After(time.Minute): // includes the response validation
		t.Fatal("the stream did not end with the session")
	}
	if a.err != nil {
		t.Fatal(a.err)
	}
	if a.resp.StatusCode != 200 {
		t.Fatalf("status %d", a.resp.StatusCode)
	}
	checkStreamHeaders(t, a.resp)
	// The hub had no event: the cursor is boot-1, the ID before the first.
	want := "id: " + events.Event{ID: id - 1}.IDString() + "\n\n" +
		"id: " + events.Event{ID: id}.IDString() + "\nevent: resource_changed\n" +
		`data: {"resourceId":"` + aliceUser.String() + `","resourceType":"user","type":"resource_changed"}` + "\n\n" +
		"event: signed_out\n" + `data: {"type":"signed_out"}` + "\n\n"
	if a.body != want {
		t.Errorf("body\n%q\nwant\n%q", a.body, want)
	}
	if n := f.hub.OpenStreams(aliceSession); n != 0 {
		t.Errorf("open streams after the end = %d", n)
	}
}

// Verifies: CON-APP-002, ADR 0012 (Last-Event-ID replays the missed events,
// then live events follow; the newest ID replays nothing; an unusable ID
// gets resync with the cursor as its id, D-209)
func TestStreamEventsReplay(t *testing.T) {
	f := newStreamFixture(t, streamOptions{})
	room := uuid.New()
	first := f.publish(events.Changed(events.ResourceRoom, room), events.SignedIn())
	second := f.publish(events.Deleted(events.ResourceRoom, room), events.SignedIn())
	f.publish(events.Changed(events.ResourceInvitation, uuid.New()), events.Administrators()) // hidden from alice
	third := f.publish(events.Changed(events.ResourceUser, aliceUser), events.SelfOrAdmin(aliceUser))

	s := f.open(aliceAccess, events.Event{ID: first}.IDString())
	for _, want := range []struct {
		id  uint64
		typ events.Type
	}{{second, events.TypeResourceDeleted}, {third, events.TypeResourceChanged}} {
		fr, _ := s.event(want.typ)
		if fr.id != (events.Event{ID: want.id}).IDString() {
			t.Errorf("replayed id %s, want %d", fr.id, want.id)
		}
	}
	live := f.publish(events.Changed(events.ResourceRoom, room), events.SignedIn())
	if fr, _ := s.event(events.TypeResourceChanged); fr.id != (events.Event{ID: live}).IDString() {
		t.Errorf("live id %s, want %d", fr.id, live)
	}

	// Up to date: nothing is replayed, live events follow.
	s2 := f.open(aliceAccess, events.Event{ID: live}.IDString())
	s2.quiet()
	last := f.publish(events.Deleted(events.ResourceRoom, room), events.SignedIn())
	s2.event(events.TypeResourceDeleted)

	// An ID of no use (D-209): resync carries the cursor as its id, and no
	// id-only frame follows it.
	s3 := f.open(aliceAccess, "1")
	if fr, _ := s3.event(events.TypeResync); fr.id != (events.Event{ID: last}).IDString() {
		t.Errorf("resync id %s, want the cursor %d", fr.id, last)
	}
	next := f.publish(events.Changed(events.ResourceRoom, room), events.SignedIn())
	if fr, _ := s3.event(events.TypeResourceChanged); fr.id != (events.Event{ID: next}).IDString() {
		t.Errorf("after resync: id %s, want the live event %d", fr.id, next)
	}
}

// Verifies: CON-APP-002 (Scenario: No events about hidden resources)
func TestStreamEventsNoHiddenResources(t *testing.T) {
	f := newStreamFixture(t, streamOptions{})
	alice := f.open(aliceAccess, "")
	admin := f.open(adminAccess, "")
	f.waitStreams(aliceSession, 1)
	f.waitStreams(adminSession, 1)

	hidden := uuid.New()
	f.publish(events.Changed(events.ResourceInvitation, hidden), events.Administrators())
	f.publish(events.Changed(events.ResourceUser, aliceUser), events.SelfOrAdmin(aliceUser))

	if _, ev := alice.event(events.TypeResourceChanged); *ev.ResourceType != events.ResourceUser {
		t.Errorf("alice received %+v, want only her user", ev)
	}
	alice.quiet()
	if _, ev := admin.event(events.TypeResourceChanged); *ev.ResourceType != events.ResourceInvitation || *ev.ResourceId != hidden {
		t.Errorf("admin received %+v first, want the invitation", ev)
	}
	admin.event(events.TypeResourceChanged)
}

// Verifies: CON-APP-002 (Scenario: Stream ends with the session; signed_out,
// then the stream closes)
func TestStreamEventsEndWithSession(t *testing.T) {
	t.Run("EndSessions", func(t *testing.T) {
		f := newStreamFixture(t, streamOptions{})
		s := f.open(aliceAccess, "")
		admin := f.open(adminAccess, "")
		f.waitStreams(aliceSession, 1)
		f.hub.EndSessions(aliceSession)
		s.event(events.TypeSignedOut)
		s.ends()
		f.waitStreams(aliceSession, 0)
		// The administrator's stream stays open.
		f.publish(events.Changed(events.ResourceRoom, uuid.New()), events.SignedIn())
		admin.event(events.TypeResourceChanged)
	})
	t.Run("EndUserSessions", func(t *testing.T) {
		f := newStreamFixture(t, streamOptions{})
		a, b := f.open(aliceAccess, ""), f.open(aliceAccess, "")
		f.waitStreams(aliceSession, 2)
		f.hub.EndUserSessions(aliceUser)
		for _, s := range []*sseStream{a, b} {
			s.event(events.TypeSignedOut)
			s.ends()
		}
	})
	t.Run("ended just before the stream opened", func(t *testing.T) {
		f := newStreamFixture(t, streamOptions{})
		f.hub.EndSessions(aliceSession)
		s := f.open(aliceAccess, "")
		s.event(events.TypeSignedOut)
		s.ends()
	})
}
