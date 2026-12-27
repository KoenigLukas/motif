//go:build integration && linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// uploadCaptureAudio against real PostgreSQL, through the real HTTP stacks
// of both listeners with every request (its line and headers; the body
// streams) and response validated against the contracts. The decoder's raw
// mode is a pass-through fake that records the rate it was given; the
// engine is the real one (with its stall watchdog) on a real FIFO, read by
// the test as snapserver would.

// captureMedia is fakeMedia (the App API's media) with the capture side:
// OpenRaw passes the pipe through unchanged (as if the node sent 48 kHz)
// and records the rate, PlayLive and StopFeed use a real engine.
type captureMedia struct {
	*fakeMedia
	engine *playback.Engine
	ends   chan playback.ItemEnd

	cmu     sync.Mutex
	rates   []int
	open    int // raw decodes not closed yet
	maxOpen int
}

func (m *captureMedia) OpenRaw(_ context.Context, src *os.File, rate int) (playback.PCMStream, error) {
	// The decoder holds a duplicate of the read end, as the helper does.
	rc, err := src.SyscallConn()
	if err != nil {
		return nil, err
	}
	var fd int
	var derr error
	if err := rc.Control(func(s uintptr) { fd, derr = syscall.Dup(int(s)) }); err != nil {
		return nil, err
	}
	if derr != nil {
		return nil, derr
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, err
	}
	m.cmu.Lock()
	m.rates = append(m.rates, rate)
	m.open++
	m.maxOpen = max(m.maxOpen, m.open)
	m.cmu.Unlock()
	return &rawFake{f: os.NewFile(uintptr(fd), "capture"), m: m}, nil
}

func (m *captureMedia) PlayLive(id uuid.UUID, s playback.PCMStream) (uint64, error) {
	m.record("live %s", id)
	return m.engine.PlayLive(id, s)
}

// AddSession makes the session known to the real engine, as MediaBridge
// does, so PlayLive takes it.
func (m *captureMedia) AddSession(ctx context.Context, id uuid.UUID, members map[uuid.UUID]audio.Member) error {
	m.engine.Add(id)
	return m.fakeMedia.AddSession(ctx, id, members)
}

func (m *captureMedia) StopFeed(id uuid.UUID) {
	m.fakeMedia.StopFeed(id)
	m.engine.Stop(id)
}

func (m *captureMedia) stats() (rates []int, open, maxOpen int) {
	m.cmu.Lock()
	defer m.cmu.Unlock()
	return append([]int(nil), m.rates...), m.open, m.maxOpen
}

// rawFake is the fake raw decode: the pipe's bytes unchanged.
type rawFake struct {
	f    *os.File
	m    *captureMedia
	once sync.Once
}

func (r *rawFake) Read(p []byte) (int, error) { return r.f.Read(p) }
func (*rawFake) Err() error                   { return nil }
func (r *rawFake) Close() error {
	r.once.Do(func() {
		_ = r.f.Close()
		r.m.cmu.Lock()
		r.m.open--
		r.m.cmu.Unlock()
	})
	return nil
}

// fifoTap reads a session FIFO as snapserver does and keeps what it read.
type fifoTap struct {
	mu   sync.Mutex
	got  []byte
	stop chan struct{}
	done chan struct{}
}

func tapFIFO(t *testing.T, path string) *fifoTap {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	tap := &fifoTap{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(tap.done)
		buf := make([]byte, 64<<10)
		for {
			select {
			case <-tap.stop:
				return
			default:
			}
			_ = r.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			n, err := r.Read(buf)
			tap.mu.Lock()
			tap.got = append(tap.got, buf[:n]...)
			tap.mu.Unlock()
			if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
				time.Sleep(10 * time.Millisecond) // no writer yet (EOF)
			}
		}
	}()
	t.Cleanup(func() {
		close(tap.stop)
		<-tap.done
		_ = r.Close()
	})
	return tap
}

func (f *fifoTap) bytes() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.got...)
}

// waitBytes waits until the tap read want, and checks it is exactly that.
func (f *fifoTap) waitBytes(t *testing.T, want []byte) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(f.bytes()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := f.bytes(); !bytes.Equal(got, want) {
		t.Fatalf("FIFO read %d bytes, want the %d sent (equal: %t)", len(got), len(want), bytes.Equal(got, want))
	}
}

// pcmBytes is n bytes of a recognizable pattern starting at seed.
func pcmBytes(seed byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i%251)
	}
	return b
}

type captureFixture struct {
	*authorityFixture
	cm   *captureMedia
	fifo string // the FIFO directory
	mux  *Mux   // the Client API handler (Close)
}

const testCaptureCheck = 50 * time.Millisecond

func newCaptureFixture(t *testing.T) *captureFixture {
	t.Helper()
	a := newAuthorityFixture(t)
	f := &captureFixture{authorityFixture: a, fifo: t.TempDir()}
	f.cm = &captureMedia{fakeMedia: a.media, ends: make(chan playback.ItemEnd, 16)}
	f.cm.engine = playback.NewEngine(playback.EngineOptions{
		FIFOPath: func(id uuid.UUID) string { return filepath.Join(f.fifo, id.String()) },
		OnEnd:    func(e playback.ItemEnd) { f.cm.ends <- e },
		Log:      discard(),
	})
	t.Cleanup(f.cm.engine.Close)
	a.app.media = f.cm // the App API's ends stop the real engine too
	h := NewClient(ClientOptions{
		Pool: f.pool, Keyed: f.keyed, Liveness: f.app.liveness, Events: f.app.events, Now: f.clock.Now,
		RuntimeID: f.app.runtimeID, PlaybackSessions: f.app.sessions, Deadlines: f.deadlines,
		Playback: config.Playback{AuthorityValidity: config.Duration(testValidity), AuthorityRenewWithin: config.Duration(testRenewWithin)},
		Nodes:    config.Nodes{AdoptedPerMinute: 1_000_000}, Media: f.cm, CaptureCheck: testCaptureCheck, Logger: lockedTextLogger(&a.logMu, &a.logs),
	})
	f.mux = h
	a.client, _ = tlsServer(t, h, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	return f
}

// bluetoothSession starts a Bluetooth session on a group of two speakers and
// returns it with its capture node and the other member.
func (f *captureFixture) bluetoothSession() (session string, capture, other pgtype.UUID) {
	f.t.Helper()
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	s := decodeStarted(f.t, f.start("speakerGroup", f.rdb.speakerGroup("Party", deck, grill), f.admin))
	capture, other = f.capture(s.ID), deck
	if other == capture {
		other = grill
	}
	return s.ID, capture, other
}

func (f *captureFixture) query(session string) string {
	return "/client/v1/capture-audio" + captureQuery(session, f.runtime())
}

// captureCall is an upload whose body the test writes while it runs.
type captureCall struct {
	w    *io.PipeWriter
	done chan captureResult
}

type captureResult struct {
	resp *http.Response
	err  error
}

// upload starts an upload as the node of speaker; an empty credential sends
// none.
func (f *captureFixture) upload(speaker pgtype.UUID, path, credential string) *captureCall {
	f.t.Helper()
	pr, pw := io.Pipe()
	// The validating client passes the capture stream on unread and checks its
	// request line, headers and every answer against client-api.yaml.
	c := newClient(f.t, f.client, "client-api.yaml", f.nodes[speaker].srv.TLS.Certificates[0])
	req, err := http.NewRequestWithContext(f.t.Context(), http.MethodPost, f.client.URL+path, pr)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	call := &captureCall{w: pw, done: make(chan captureResult, 1)}
	go func() {
		resp, err := c.Do(req)
		_ = pr.CloseWithError(errors.New("request over"))
		call.done <- captureResult{resp, err}
	}()
	f.t.Cleanup(func() { _ = pw.Close() })
	return call
}

func (c *captureCall) send(t *testing.T, b []byte) {
	t.Helper()
	if _, err := c.w.Write(b); err != nil {
		t.Fatalf("sending %d bytes: %v", len(b), err)
	}
}

// result waits for the upload's answer.
func (c *captureCall) result(t *testing.T) captureResult {
	t.Helper()
	select {
	case r := <-c.done:
		if r.resp != nil {
			t.Cleanup(func() { _ = r.resp.Body.Close() })
		}
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("the upload did not end")
		return captureResult{}
	}
}

// wantCapture waits for the upload's answer and checks it.
func (c *captureCall) want(t *testing.T, status int, code errcode.Code) {
	t.Helper()
	r := c.result(t)
	if r.err != nil {
		t.Fatalf("upload failed: %v", r.err)
	}
	if code == "" {
		checkAnswer(t, r.resp, status, "")
		return
	}
	wantError(t, r.resp, status, code)
}

// refused sends an upload with no body that the server refuses at once.
func (f *captureFixture) refused(speaker pgtype.UUID, path, credential string, status int, code errcode.Code) {
	f.t.Helper()
	c := f.upload(speaker, path, credential)
	c.want(f.t, status, code)
}

func (f *captureFixture) noEnds() {
	f.t.Helper()
	select {
	case e := <-f.cm.ends:
		f.t.Errorf("the engine reported an item end for a capture stream: %+v", e)
	default:
	}
}

// Verifies: FR-AUDIO-001 (the capture node's audio reaches the session FIFO
// through the raw decode at the rate it names, 204 once it ended; bodies far
// over 16 KiB), FR-PLAY-004 (only the session's capture node streams; a
// Bluetooth start registers the session's stream and every member's media
// client, and its end releases them), NFR-AUDIO-006 (only with current
// authority, for this runtime, on a live session), IR-PLAY-003 (wrong_source
// for a session that is not Bluetooth), NFR-PERM-001 (denials: no
// credential, a member that is not the capture node)
func TestUploadCaptureAudioWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	session, capture, other := f.bluetoothSession()
	calls := f.media.takeCalls()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "add "+session+" ") || strings.Count(calls[0], "=") != 2 {
		t.Errorf("media calls of the Bluetooth start = %v, want the session added with both members", calls)
	}
	tap := tapFIFO(t, filepath.Join(f.fifo, session))
	path := f.query(session)

	// No authority yet, then denials and refusals before any audio.
	f.refused(capture, path, testCredential, 409, errcode.SessionNotActive)
	f.granted(f.renew(capture, session, f.runtime()))
	f.granted(f.renew(other, session, f.runtime()))
	f.refused(capture, path, "", 401, errcode.Unauthenticated)
	f.refused(other, path, testCredential, 409, errcode.SessionNotActive)
	f.refused(capture, "/client/v1/capture-audio"+captureQuery(session, uuid.NewString()), testCredential, 409, errcode.SessionNotActive)
	f.refused(capture, "/client/v1/capture-audio"+captureQuery(uuid.NewString(), f.runtime()), testCredential, 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET source = 'file' WHERE id = $1`, session)
	f.refused(capture, path, testCredential, 409, errcode.WrongSource)
	// A member that is not the capture node learns nothing of the source
	// (review D-6 of FEAT-044.6).
	f.refused(other, path, testCredential, 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET source = 'bluetooth', lifecycle = 'stopping' WHERE id = $1`, session)
	f.refused(capture, path, testCredential, 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, session)
	f.rdb.exec(`UPDATE playback_sessions SET runtime_id = uuidv7() WHERE id = $1`, session)
	f.refused(capture, path, testCredential, 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET runtime_id = $2 WHERE id = $1`, session, f.app.runtimeID)
	if rates, _, _ := f.cm.stats(); len(rates) != 0 {
		t.Fatalf("a refused upload opened a decode (rates %v)", rates)
	}

	// The capture node streams 256 KiB at 44.1 kHz in chunks: it reaches the
	// FIFO whole and in order, through one raw decode at that rate, and the
	// answer is 204 once the node ended the body.
	before := f.state(session)
	c := f.upload(capture, path, testCredential)
	sent := pcmBytes(7, 256<<10)
	for off := 0; off < len(sent); off += 4096 {
		c.send(t, sent[off:off+4096])
	}
	tap.waitBytes(t, sent)
	_ = c.w.Close()
	c.want(t, 204, "")
	if rates, open, _ := f.cm.stats(); len(rates) != 1 || rates[0] != 44100 || open != 0 {
		t.Errorf("raw decodes: rates %v, %d open, want one at 44100, closed", rates, open)
	}
	// The session stays as it was: the upload drives no source state.
	if after := f.state(session); after.lifecycle != "active" || after.source != before.source || after.incarnation != before.incarnation {
		t.Errorf("session after the upload = %+v, before %+v", after, before)
	}
	f.noEnds()

	// The end releases the session's media, as for a file.
	f.media.takeCalls()
	decodeStop(t, f.stop(session, "", f.admin))
	if calls := f.media.takeCalls(); len(calls) != 2 || calls[0] != "stop "+session || calls[1] != "remove "+session {
		t.Errorf("media calls of the end = %v, want stop and remove", calls)
	}
}

// Verifies: FR-AUDIO-001 (a new upload of the same node replaces the running
// one, which is closed without an answer; the session never holds more than
// one raw decode; the new upload's audio is heard next), NFR-AUDIO-006
func TestUploadCaptureAudioReplacesTheRunningOne(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	session, capture, _ := f.bluetoothSession()
	tap := tapFIFO(t, filepath.Join(f.fifo, session))
	f.granted(f.renew(capture, session, f.runtime()))
	path := f.query(session)

	first := f.upload(capture, path, testCredential)
	a := pcmBytes(1, 8192)
	first.send(t, a)
	tap.waitBytes(t, a)

	// The second upload opens its decode only once the first released its
	// own, while the first node still holds its body open.
	second := f.upload(capture, path, testCredential)
	waitFor(t, "the second upload's decode", func() bool { rates, _, _ := f.cm.stats(); return len(rates) == 2 })
	// Go's client returns a connection error only once its body writer
	// stopped, so the node stops writing now; the server closed the
	// connection without an answer before.
	_ = first.w.CloseWithError(errors.New("the node stops this upload"))
	if r := first.result(t); r.err == nil {
		t.Fatalf("the replaced upload was answered %d; want its connection closed without an answer", r.resp.StatusCode)
	}
	b := pcmBytes(100, 8192)
	second.send(t, b)
	tap.waitBytes(t, append(a, b...))
	_ = second.w.Close()
	second.want(t, 204, "")
	if rates, open, maxOpen := f.cm.stats(); len(rates) != 2 || open != 0 || maxOpen != 1 {
		t.Errorf("raw decodes: %d opened, %d open, at most %d at once; want 2, 0, 1", len(rates), open, maxOpen)
	}
	f.noEnds()
}

// Verifies: NFR-AUDIO-006 (the stream runs only while the node's authority
// is current: a lapse mid-stream ends the request with 409
// session_not_active, and the audio that arrived still played),
// FR-AUDIO-008, FR-PLAY-002 (a stop ends a running upload with 409
// session_not_active)
func TestUploadCaptureAudioEndsOnLapseAndStop(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	session, capture, _ := f.bluetoothSession()
	tap := tapFIFO(t, filepath.Join(f.fifo, session))
	path := f.query(session)

	f.granted(f.renew(capture, session, f.runtime()))
	c := f.upload(capture, path, testCredential)
	a := pcmBytes(3, 16384)
	c.send(t, a)
	tap.waitBytes(t, a)
	f.clock.Advance(testValidity) // the grant is now as old as its validity
	c.want(t, 409, errcode.SessionNotActive)
	if st := f.state(session); st.lifecycle != "active" {
		t.Errorf("lifecycle after the lapse = %s; the upload's 409 must not end the session", st.lifecycle)
	}

	f.granted(f.renew(capture, session, f.runtime()))
	c = f.upload(capture, path, testCredential)
	b := pcmBytes(9, 16384)
	c.send(t, b)
	tap.waitBytes(t, append(a, b...))
	decodeStop(t, f.stop(session, "", f.admin))
	c.want(t, 409, errcode.SessionNotActive)
	if _, open, maxOpen := f.cm.stats(); open != 0 || maxOpen != 1 {
		t.Errorf("raw decodes: %d open, at most %d at once", open, maxOpen)
	}
	f.noEnds()
}

// captureQuery is a valid query of uploadCaptureAudio.
func captureQuery(session, runtime string) string {
	return "?sessionId=" + session + "&runtimeId=" + runtime + "&format=s16le&rate=44100&channels=2"
}
