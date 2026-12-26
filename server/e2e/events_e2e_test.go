//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sseFrame is one Server-Sent Events frame; comments (keep-alives) are not
// frames.
type sseFrame struct {
	id, event, data string
}

// change decodes the data line as a ChangeEvent.
func (f sseFrame) change(t *testing.T) (typ, resourceType, resourceID string) {
	t.Helper()
	var ev struct {
		Type         string `json:"type"`
		ResourceType string `json:"resourceType"`
		ResourceID   string `json:"resourceId"`
	}
	if err := json.Unmarshal([]byte(f.data), &ev); err != nil {
		t.Fatalf("frame data %q is not a ChangeEvent: %v", f.data, err)
	}
	if ev.Type != f.event {
		t.Fatalf("frame event %q differs from the data type %q", f.event, ev.Type)
	}
	return ev.Type, ev.ResourceType, ev.ResourceID
}

// parseSSE reads frames from r until it ends: lines "field: value", a blank
// line closing a frame, lines starting with ":" being comments. onComment is
// called for each comment. It returns the error that ended the read (io.EOF
// for a clean end).
func parseSSE(r io.Reader, frames chan<- sseFrame, onComment func()) error {
	br := bufio.NewReader(r)
	var cur sseFrame
	var have bool
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if have {
				frames <- cur
			}
			cur, have = sseFrame{}, false
		case strings.HasPrefix(line, ":"):
			onComment()
		default:
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			have = true
			switch field {
			case "id":
				cur.id = value
			case "event":
				cur.event = value
			case "data":
				if cur.data != "" {
					cur.data += "\n"
				}
				cur.data += value
			}
		}
	}
}

// stream is one open streamEvents request.
type stream struct {
	t        *testing.T
	cancel   context.CancelFunc
	resp     *http.Response
	frames   chan sseFrame
	ended    chan struct{} // closed when the body ended
	endErr   error         // valid after ended is closed
	comments atomic.Int64
	lastID   string // id of the last frame taken with an id
}

// streamClient returns a client for streams: the cookie jar and certificate
// trust of the browser, HTTP/2 allowed, keep-alive connections, and no overall
// timeout (each stream is bounded by its context).
func (b *browser) streamClient() *http.Client {
	tr := b.client.Transport.(*http.Transport).Clone()
	tr.DisableKeepAlives = false
	tr.ForceAttemptHTTP2 = true
	return &http.Client{Jar: b.client.Jar, Transport: tr}
}

// openRaw sends streamEvents and returns the response and its cancel function.
func (b *browser) openRaw(lastEventID string) (*http.Response, context.CancelFunc) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), 3*time.Minute)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://localhost/api/v1/events", nil)
	if err != nil {
		cancel()
		b.t.Fatal(err)
	}
	req.Header.Set("Origin", b.origin)
	req.Header.Set("Accept", "text/event-stream")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := b.streamClient().Do(req)
	if err != nil {
		cancel()
		b.t.Fatalf("streamEvents: %v", err)
	}
	return resp, cancel
}

// openStream opens an event stream that must answer 200 text/event-stream.
func (b *browser) openStream(lastEventID string) *stream {
	b.t.Helper()
	resp, cancel := b.openRaw(lastEventID)
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		b.t.Fatalf("streamEvents answered %d: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		cancel()
		b.t.Fatalf("streamEvents Content-Type = %q, want text/event-stream", ct)
	}
	st := &stream{t: b.t, cancel: cancel, resp: resp, frames: make(chan sseFrame, 256), ended: make(chan struct{})}
	go func() {
		st.endErr = parseSSE(resp.Body, st.frames, func() { st.comments.Add(1) })
		close(st.ended)
	}()
	b.t.Cleanup(st.close)
	return st
}

// close ends the stream from the client's side.
func (st *stream) close() {
	st.cancel()
	_ = st.resp.Body.Close()
}

// next returns the next event frame, failing the test after the timeout or
// when the stream ended first. An id-only frame (a cursor that sets the last
// event ID and carries no event) is recorded in lastID and skipped.
func (st *stream) next(within time.Duration, what string) sseFrame {
	st.t.Helper()
	deadline := time.Now().Add(within)
	for {
		f := st.nextRaw(time.Until(deadline), what)
		if f.event == "" && f.data == "" {
			continue
		}
		return f
	}
}

func (st *stream) nextRaw(within time.Duration, what string) sseFrame {
	st.t.Helper()
	select {
	case f := <-st.frames:
		if f.id != "" {
			st.lastID = f.id
		}
		return f
	case <-st.ended:
		// Frames written before the end are already queued.
		select {
		case f := <-st.frames:
			if f.id != "" {
				st.lastID = f.id
			}
			return f
		default:
		}
		st.t.Fatalf("%s: the stream ended (%v) before a frame arrived", what, st.endErr)
	case <-time.After(within):
		st.t.Fatalf("%s: no frame within %s", what, within)
	}
	return sseFrame{}
}

// waitFor polls until cond holds or the timeout passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no %s within %s", what, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
