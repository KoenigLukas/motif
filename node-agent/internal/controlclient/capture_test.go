package controlclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
)

var pcm44 = CaptureFormat{Rate: 44100, Channels: 2, SampleFormat: "s16le"}

// streamSeen is what a raw handler recorded of an upload.
type streamSeen struct {
	method, path, contentType, auth, clientFP string
	query                                     map[string][]string
	contentLength                             int64
	transferEncoding                          []string
	body                                      []byte
}

func recordStream(r *http.Request) streamSeen {
	s := streamSeen{method: r.Method, path: r.URL.Path, contentType: r.Header.Get("Content-Type"),
		auth: r.Header.Get("Authorization"), query: r.URL.Query(), contentLength: r.ContentLength,
		transferEncoding: r.TransferEncoding}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		s.clientFP = identity.SPKIFingerprint(r.TLS.PeerCertificates[0])
	}
	return s
}

// Verifies: FR-AUDIO-001, NFR-AUDIO-006 (uploadCaptureAudio streams the
// phone's PCM chunk by chunk as it arrives, chunked without Content-Length,
// with the exact query, the credential and the node certificate, and no
// per-call bound cuts a stream that outlasts the heartbeat-period timeout)
func TestUploadCaptureAudioStreams(t *testing.T) {
	ts := newServer(t, nil)
	node := newKey(t)
	// A call bound far shorter than the stream: the upload must outlive it.
	c, err := New(Options{BaseURL: ts.URL, Identity: node, PinnedFingerprint: ts.fingerprint(), Timeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	const chunks = 6
	got := make(chan int, 64) // bytes the server has received so far
	seenC := make(chan streamSeen, 1)
	ts.handleRaw(func(w http.ResponseWriter, r *http.Request) {
		s := recordStream(r)
		buf := make([]byte, 64)
		for {
			n, err := r.Body.Read(buf)
			s.body = append(s.body, buf[:n]...)
			if n > 0 {
				got <- len(s.body)
			}
			if err != nil {
				break
			}
		}
		seenC <- s
		w.WriteHeader(http.StatusNoContent)
	})

	pr, pw := io.Pipe()
	var want strings.Builder
	for i := range chunks {
		fmt.Fprintf(&want, "chunk-%d;", i)
	}
	go func() {
		received, sent := 0, 0
		for i := range chunks {
			chunk := fmt.Sprintf("chunk-%d;", i)
			sent += len(chunk)
			if _, err := pw.Write([]byte(chunk)); err != nil {
				return
			}
			// The next chunk is written only once the server holds this
			// one: nothing waits for more audio before sending.
			for received < sent {
				select {
				case received = <-got:
				case <-time.After(5 * time.Second):
					pw.CloseWithError(errors.New("chunk not delivered"))
					return
				}
			}
			time.Sleep(40 * time.Millisecond) // 6 x 40 ms outlasts the 100 ms bound
		}
		_ = pw.Close()
	}()
	b := binding(t)
	start := time.Now()
	if err := c.UploadCaptureAudio(t.Context(), credential, b.SessionId, b.RuntimeId, pcm44, pr); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Fatalf("the stream took only %v", d)
	}
	s := <-seenC
	if string(s.body) != want.String() {
		t.Fatalf("body %q, want %q", s.body, want.String())
	}
	if s.method != http.MethodPost || s.path != "/client/v1/capture-audio" || s.contentType != "application/octet-stream" ||
		s.auth != "Bearer "+credential || s.clientFP != node.Fingerprint() {
		t.Fatalf("request %s %s type %q auth %q fp %q", s.method, s.path, s.contentType, s.auth, s.clientFP)
	}
	if s.contentLength != -1 || len(s.transferEncoding) != 1 || s.transferEncoding[0] != "chunked" {
		t.Fatalf("content length %d, transfer encoding %v", s.contentLength, s.transferEncoding)
	}
	wantQuery := map[string]string{"sessionId": sessID, "runtimeId": rtID, "format": "s16le", "rate": "44100", "channels": "2"}
	if len(s.query) != len(wantQuery) {
		t.Fatalf("query %v", s.query)
	}
	for k, v := range wantQuery {
		if q := s.query[k]; len(q) != 1 || q[0] != v {
			t.Fatalf("query %s = %v, want %s", k, q, v)
		}
	}
}

// Verifies: FR-AUDIO-001, NFR-AUDIO-006 (a 409 refusal is typed and is not
// session_not_active's authority loss; 429 carries Retry-After; 400, 401 and
// 5xx are API errors; none holds the credential)
func TestUploadCaptureAudioAnswers(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)
	// endless is audio that never ends: only the answer ends the call.
	endless := func(t *testing.T) io.Reader {
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		go func() {
			for {
				if _, err := pw.Write(make([]byte, 512)); err != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		return pr
	}
	upload := func(t *testing.T) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		err := c.UploadCaptureAudio(ctx, credential, b.SessionId, b.RuntimeId, pcm44, endless(t))
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), credential) {
			t.Fatalf("credential in %q", err)
		}
		return err
	}

	for _, code := range []string{CodeSessionNotActive, CodeWrongSource} {
		t.Run("409 "+code+" at the start", func(t *testing.T) {
			ts.handleRaw(reply(http.StatusConflict, errBody(code)))
			err := upload(t)
			if !IsCaptureRefused(err) || IsSessionNotActive(err) {
				t.Fatalf("err = %v", err)
			}
			checkAPIError(t, err, http.StatusConflict, code)
		})
	}
	t.Run("409 while the stream runs", func(t *testing.T) {
		ts.handleRaw(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadFull(r.Body, make([]byte, 2048)); err != nil {
				return
			}
			reply(http.StatusConflict, errBody(CodeSessionNotActive))(w, r)
		})
		err := upload(t)
		if !IsCaptureRefused(err) || IsSessionNotActive(err) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("429", func(t *testing.T) {
		ts.handleRaw(replyRetry(http.StatusTooManyRequests, "7", errBody("rate_limited")))
		err := upload(t)
		if d, ok := RetryAfterOf(err); !ok || d != 7*time.Second || IsCaptureRefused(err) {
			t.Fatalf("err = %v, retry %v %v", err, d, ok)
		}
	})
	for _, st := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(st), func(t *testing.T) {
			ts.handleRaw(reply(st, errBody("x")))
			err := upload(t)
			if IsCaptureRefused(err) || IsSessionNotActive(err) {
				t.Fatalf("err = %v", err)
			}
			checkAPIError(t, err, st, "x")
		})
	}
}

// Verifies: NFR-AUDIO-006 (ending ctx, as the session does on pause,
// disconnect or authority loss, ends the request and its body at once)
func TestUploadCaptureAudioCancel(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)
	started := make(chan struct{})
	ended := make(chan struct{})
	ts.handleRaw(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		if _, err := io.ReadFull(r.Body, make([]byte, 100)); err != nil {
			return
		}
		close(started)
		_, _ = io.Copy(io.Discard, r.Body) // returns once the node's body ends
		w.WriteHeader(http.StatusNoContent)
	})
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	go func() {
		for {
			if _, err := pw.Write(make([]byte, 100)); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.UploadCaptureAudio(ctx, credential, b.SessionId, b.RuntimeId, pcm44, pr) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want cancelled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the upload did not end with ctx")
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the server's request body did not end")
	}
}

// answerAfter is a transport that reads the upload's body until read says
// stop, then answers 204 as the server does to a body that broke off: it
// stands in for net/http handing over an answer that races the
// cancellation, which a real connection does only now and then.
type answerAfter func(ctx context.Context, body io.Reader)

func (f answerAfter) RoundTrip(r *http.Request) (*http.Response, error) {
	f(r.Context(), r.Body)
	return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func clientOver(t *testing.T, tr http.RoundTripper) *Client {
	t.Helper()
	api, err := clientapi.NewClientWithResponses("https://server.invalid"+BasePath, clientapi.WithHTTPClient(&http.Client{Transport: tr}))
	if err != nil {
		t.Fatal(err)
	}
	return &Client{api: api}
}

// Verifies: NFR-AUDIO-006 (a 204 that answers a body ctx broke off is no
// completed upload: the call reports the cancellation; a 204 to a body that
// ended is success even when ctx ends after it)
func TestUploadCaptureAudioCancelRacesAnswer(t *testing.T) {
	b := binding(t)
	t.Run("cancelled before the body ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := clientOver(t, answerAfter(func(rctx context.Context, body io.Reader) {
			_, _ = io.ReadFull(body, make([]byte, 100))
			cancel()
			<-rctx.Done()
		}))
		pr, pw := io.Pipe()
		defer func() { _ = pw.Close() }()
		go func() { _, _ = pw.Write(make([]byte, 100)) }()
		err := c.UploadCaptureAudio(ctx, credential, b.SessionId, b.RuntimeId, pcm44, pr)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want cancelled", err)
		}
	})
	t.Run("cancelled after the body ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := clientOver(t, answerAfter(func(_ context.Context, body io.Reader) {
			_, _ = io.Copy(io.Discard, body)
			cancel()
		}))
		if err := c.UploadCaptureAudio(ctx, credential, b.SessionId, b.RuntimeId, pcm44, strings.NewReader("pcm")); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
	})
}

// Verifies: FR-AUDIO-002, FR-AUDIO-016, IR-PLAY-003 (the capture events are
// sent with exactly the contract's payload: pairing for
// bluetooth_pairing_requested, pairingOutcome for bluetooth_pairing_ended)
func TestReportCaptureEvents(t *testing.T) {
	ts := newServer(t, reply(http.StatusNoContent, ""))
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)
	attempt := mustID(t, "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0004")
	base := SessionEvent{EventID: mustID(t, evID), DetectedAgo: 250 * time.Millisecond}

	decode := func(t *testing.T) clientapi.SessionEvent {
		t.Helper()
		dec := json.NewDecoder(strings.NewReader(ts.seen().body))
		dec.DisallowUnknownFields()
		var ev clientapi.SessionEvent
		if err := dec.Decode(&ev); err != nil {
			t.Fatalf("body %s: %v", ts.seen().body, err)
		}
		if ev.EventId != base.EventID || ev.Session != b || ev.DetectedAgoMs == nil || *ev.DetectedAgoMs != 250 {
			t.Fatalf("body %s", ts.seen().body)
		}
		return ev
	}
	for _, typ := range []SessionEventType{EventSourceConnected, EventSourceDisconnected, EventSourceFailed} {
		ev := base
		ev.Type = typ
		if err := c.ReportSessionEvent(t.Context(), credential, b, ev); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if got := decode(t); string(got.Type) != string(typ) || got.Pairing != nil || got.PairingOutcome != nil {
			t.Fatalf("%s: body %s", typ, ts.seen().body)
		}
	}

	req := base
	req.Type = EventBluetoothPairingRequested
	req.Pairing = &Pairing{AttemptID: attempt, ComparisonCode: "042917"}
	if err := c.ReportSessionEvent(t.Context(), credential, b, req); err != nil {
		t.Fatal(err)
	}
	if got := decode(t); got.Type != clientapi.BluetoothPairingRequested || got.Pairing == nil ||
		got.Pairing.AttemptId != attempt || got.Pairing.ComparisonCode != "042917" || got.PairingOutcome != nil {
		t.Fatalf("body %s", ts.seen().body)
	}

	for _, out := range []string{"paired", "failed", "expired"} {
		end := base
		end.Type = EventBluetoothPairingEnded
		end.Outcome = &PairingOutcome{AttemptID: attempt, Outcome: out}
		if err := c.ReportSessionEvent(t.Context(), credential, b, end); err != nil {
			t.Fatal(err)
		}
		if got := decode(t); got.Type != clientapi.BluetoothPairingEnded || got.PairingOutcome == nil ||
			got.PairingOutcome.AttemptId != attempt || string(got.PairingOutcome.Outcome) != out || got.Pairing != nil {
			t.Fatalf("body %s", ts.seen().body)
		}
	}

	t.Run("payload mismatches are not sent", func(t *testing.T) {
		before := ts.hits.Load()
		bad := []SessionEvent{
			{Type: EventBluetoothPairingRequested},
			{Type: EventBluetoothPairingEnded},
			{Type: EventSourceConnected, Pairing: req.Pairing},
			{Type: EventOutputFault, Outcome: &PairingOutcome{AttemptID: attempt, Outcome: "paired"}},
			{Type: EventBluetoothPairingRequested, Pairing: &Pairing{AttemptID: attempt, ComparisonCode: "12345"}},
			{Type: EventBluetoothPairingEnded, Outcome: &PairingOutcome{AttemptID: attempt, Outcome: "maybe"}},
		}
		for i, ev := range bad {
			ev.EventID = base.EventID
			err := c.ReportSessionEvent(t.Context(), credential, b, ev)
			if err == nil {
				t.Errorf("%d (%s): no error", i, ev.Type)
			} else if strings.Contains(err.Error(), "12345") {
				t.Errorf("%d: comparison code in %q", i, err)
			}
		}
		if n := ts.hits.Load(); n != before {
			t.Fatalf("%d calls sent", n-before)
		}
	})
}
