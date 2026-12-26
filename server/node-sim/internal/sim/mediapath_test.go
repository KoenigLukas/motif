package sim

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const pathTestID = "fedcba9876543210fedcba9876543210"

func pathTestBody(port int) string {
	return fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"mediaClientId":"%s"}`, port, pathTestID)
}

// mediaPort listens as a media server's stream port.
func mediaPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// Verifies: NFR-AUDIO-002 (each result of the node's media path test, and
// that its media client is ended before the answer)
func TestNodeMediaPathResults(t *testing.T) {
	hang := func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }
	unresolved := func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "media", IsNotFound: true}
	}
	for _, tc := range []struct {
		name       string
		noReceiver bool
		silent     bool
		version    string
		dial       func(context.Context, string, string) (net.Conn, error)
		closed     bool
		wantPort   string
		wantStream bool
		wantJoin   bool
	}{
		{name: "stream header received", wantPort: "reachable", wantStream: true, wantJoin: true},
		{name: "no stream header", silent: true, wantPort: "reachable", wantJoin: true},
		{name: "no receiver", noReceiver: true, wantPort: "reachable"},
		{name: "another media client release", version: "0.30.0", wantPort: "reachable"},
		{name: "port refused", closed: true, wantPort: "unreachable"},
		{name: "name does not resolve", dial: unresolved, wantPort: "unreachable"},
		{name: "nothing answers", dial: hang, wantPort: "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fr := newFakeReceiver(t)
			fr.silent = tc.silent
			base := fr.srv.URL
			if tc.noReceiver {
				base = ""
			}
			n, key, _ := recvNode(t, base, 3000, 400)
			n.mu.Lock()
			n.cfg.mediaDial, n.opts.MediaClientVersion = tc.dial, tc.version
			n.mu.Unlock()
			port := mediaPort(t)
			if tc.closed {
				port = freePort(t)
			}
			r := apiCall(t, n, key, "POST", "/media-path-test", pathTestBody(port))
			version := tc.version
			if version == "" {
				version = defaultMediaClientVersion
			}
			if r.status != 200 || r.body["mediaPort"] != tc.wantPort || r.body["streamReceived"] != tc.wantStream || r.body["mediaClientVersion"] != version {
				t.Errorf("answer %d %s, want %s, stream %t", r.status, r.raw, tc.wantPort, tc.wantStream)
			}
			joined := slices.ContainsFunc(fr.callsSeen(), func(c string) bool {
				return strings.HasPrefix(c, "POST /clients") && strings.Contains(c, pathTestID) && strings.Contains(c, fmt.Sprintf(`"port":%d`, port))
			})
			if joined != tc.wantJoin || fr.holds(pathTestID) {
				t.Errorf("joined %t, want %t; still held %t", joined, tc.wantJoin, fr.holds(pathTestID))
			}
		})
	}
}

// Verifies: NFR-AUDIO-002, NFR-AUDIO-003 (a test runs beside a playing
// session without touching it, one at a time; an injected fault answers it)
func TestNodeMediaPathBesideSession(t *testing.T) {
	fr := newFakeReceiver(t)
	n, key, _ := recvNode(t, fr.srv.URL, 3000, 400)
	n.mu.Lock()
	n.cfg.mediaTestRun = 500 * time.Millisecond
	n.mu.Unlock()
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	receiverGauge(t, n, fr, true, "the session's client joined")

	port := mediaPort(t)
	first := make(chan string, 1)
	go func() {
		r, err := apiCallErr(t, n, key, "POST", "/media-path-test", "application/json", pathTestBody(port), 5*time.Second, contracttest.Both)
		first <- fmt.Sprint(r.status, r.body["streamReceived"], err)
	}()
	eventually(t, "the test's client", func() bool { return fr.holds(pathTestID) })
	if r := apiCall(t, n, key, "POST", "/media-path-test", pathTestBody(port)); r.status != 409 || r.errCode() != "speaker_busy" {
		t.Errorf("second test: %d %s", r.status, r.raw)
	}
	if got := <-first; got != "200 true <nil>" {
		t.Errorf("first test: %s", got)
	}
	if st := n.State(); st.LocalSession == nil || st.LocalSession.State != simclient.SessionPlaying || !fr.holds(testMediaClientID) || fr.holds(pathTestID) {
		t.Errorf("after the test: session %+v", st.LocalSession)
	}

	if err := n.SetFault("testNodeMediaPath", simclient.Fault{Kind: simclient.FaultRefuse, Code: "speaker_busy"}); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "POST", "/media-path-test", pathTestBody(port)); r.status != 409 {
		t.Errorf("injected refusal: %d %s", r.status, r.raw)
	}
}

// Verifies: NFR-AUDIO-002 (a receiver that does not end the test's client at
// once is asked again, so no client stays behind)
func TestNodeMediaPathClientLeavesLate(t *testing.T) {
	fr := newFakeReceiver(t)
	n, key, _ := recvNode(t, fr.srv.URL, 3000, 400)
	port := mediaPort(t)
	answer := make(chan string, 1)
	go func() {
		r, err := apiCallErr(t, n, key, "POST", "/media-path-test", "application/json", pathTestBody(port), 5*time.Second, contracttest.Both)
		answer <- fmt.Sprint(r.status, err)
	}()
	fail := func(status int) {
		fr.mu.Lock()
		fr.status = status
		fr.mu.Unlock()
	}
	eventually(t, "the test's client", func() bool { return fr.holds(pathTestID) })
	fail(500)
	if got := <-answer; got != "200 <nil>" || !fr.holds(pathTestID) {
		t.Fatalf("answer %s, client held %t; want 200 while the receiver fails", got, fr.holds(pathTestID))
	}
	fail(0)
	eventually(t, "the client gone", func() bool { return !fr.holds(pathTestID) })
}
