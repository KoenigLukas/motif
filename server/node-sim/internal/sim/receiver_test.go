package sim

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const testMediaClientID = "0123456789abcdef0123456789abcdef" // transportJSON's

// fakeReceiver is the software receiver's control interface (server/deploy/receiver).
type fakeReceiver struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []string // "POST /clients {...}", "DELETE /clients/<id>"
	status int      // 0 answers like the real receiver
	delay  time.Duration
	held   map[string]bool
	exited map[string]bool // held clients that ended on their own
	lists  int             // GET /clients reads
	silent bool            // no stream header reaches a client: its capture stays empty
}

func newFakeReceiver(t *testing.T) *fakeReceiver {
	t.Helper()
	fr := &fakeReceiver{held: map[string]bool{}, exited: map[string]bool{}}
	fr.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodGet && r.URL.Path == "/clients" {
			// The watch's reads are not calls a test counts.
			fr.mu.Lock()
			defer fr.mu.Unlock()
			fr.lists++
			list := []map[string]any{}
			for id := range fr.held {
				list = append(list, map[string]any{"hostId": id, "running": !fr.exited[id], "captureBytes": map[bool]int{false: 19200}[fr.silent]})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(list)
			return
		}
		fr.mu.Lock()
		d, st := fr.delay, fr.status
		fr.mu.Unlock()
		if d > 0 {
			select {
			case <-time.After(d):
			case <-r.Context().Done():
				noAnswer()
			}
		}
		fr.mu.Lock()
		defer fr.mu.Unlock()
		fr.calls = append(fr.calls, r.Method+" "+r.URL.Path+" "+string(raw))
		if st != 0 {
			w.WriteHeader(st)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/clients":
			var b struct {
				HostID string `json:"hostId"`
			}
			_ = json.Unmarshal(raw, &b)
			if fr.held[b.HostID] && !fr.exited[b.HostID] {
				w.WriteHeader(http.StatusOK)
				return
			}
			fr.held[b.HostID], fr.exited[b.HostID] = true, false
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/clients/"):
			id := strings.TrimPrefix(r.URL.Path, "/clients/")
			if !fr.held[id] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(fr.held, id)
			delete(fr.exited, id)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/captures/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(fr.srv.Close)
	return fr
}

func (fr *fakeReceiver) callsSeen() []string {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return append([]string(nil), fr.calls...)
}

// holds reports whether the receiver runs the client.
func (fr *fakeReceiver) holds(id string) bool {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return fr.held[id] && !fr.exited[id]
}

// exit ends a held client as a crash of snapclient would: it stays listed, not running.
func (fr *fakeReceiver) exit(id string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.exited[id] = true
}

// recvNode is an adopted online node whose fake server grants authority and
// whose manager has a media receiver (empty url: none).
func recvNode(t *testing.T, receiverURL string, valid, renew int) (*Node, *tls.Certificate, *fakeServer) {
	t.Helper()
	_, n, key, f := recvNodeM(t, receiverURL, valid, renew)
	return n, key, f
}

// recvNodeM is recvNode with its manager, whose output fault timings are short.
func recvNodeM(t *testing.T, receiverURL string, valid, renew int) (*Manager, *Node, *tls.Certificate, *fakeServer) {
	t.Helper()
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted"; f.auth = authFake{valid: valid, renew: renew, inc: 7} })
	m, err := NewManager(ManagerConfig{
		ServerURL: f.srv.URL, IntervalUnit: 200 * time.Millisecond, NodeAPIPortBase: -1,
		MediaReceiver: receiverURL, ReceiverBackoff: 5 * time.Millisecond,
		ReceiverWatch: 10 * time.Millisecond, OutputRestartFirst: 50 * time.Millisecond,
		OutputRestartMax: 200 * time.Millisecond, OutputStableAfter: 300 * time.Millisecond,
		MediaTestRun: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	n, err := m.Create(NodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, n, simclient.StateOnline)
	return m, n, f.cert.Load(), f
}

func joined(n *Node) bool {
	mr := n.State().MediaReceiver
	return mr != nil && mr.Joined
}

func receiverGauge(t *testing.T, n *Node, fr *fakeReceiver, wantJoined bool, what string) {
	t.Helper()
	eventually(t, what, func() bool { return joined(n) == wantJoined && fr.holds(testMediaClientID) == wantJoined })
}

// Verifies: FR-PLAY-002, IR-AUDIO-002 (join with the transport's host, port and mediaClientId, only after authority)
func TestReceiverJoinsOnlyAfterAuthority(t *testing.T) {
	fr := newFakeReceiver(t)
	n, key, f := recvNode(t, fr.srv.URL, 3000, 400)
	f.set(func() { f.auth.status = 500 }) // no grant yet
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	eventually(t, "a renewal attempt", func() bool { return len(f.authReqs()) > 0 })
	time.Sleep(100 * time.Millisecond)
	if c := fr.callsSeen(); len(c) != 0 {
		t.Fatalf("the receiver was called before authority: %v", c)
	}
	if mr := n.State().MediaReceiver; mr == nil || mr.Joined {
		t.Fatalf("state before authority: %+v", mr)
	}

	f.set(func() { f.auth.status = 0 })
	receiverGauge(t, n, fr, true, "join after the grant")
	c := fr.callsSeen()
	want := `POST /clients {"host":"192.168.10.5","hostId":"` + testMediaClientID + `","port":1704}`
	if len(c) != 1 || c[0] != want {
		t.Fatalf("calls: %v, want one %s", c, want)
	}
	if mr := n.State().MediaReceiver; mr.MediaClientID != testMediaClientID || mr.LastError != "" {
		t.Fatalf("state: %+v", mr)
	}
}

// eventTypes lists the types of the session events the fake server received, oldest first.
func eventTypes(f *fakeServer) []string {
	var out []string
	for _, e := range f.eventsSeen() {
		typ, _ := e["type"].(string)
		out = append(out, typ)
	}
	return out
}

// Verifies: FR-PLAY-012, FR-PLAY-007, IR-PLAY-003 (a media client that exits on its own is an output fault,
// as in the agent: the node mutes, reports output_fault once per episode, keeps renewing, starts the client
// again after a delay, also after a failed start, and reports output_recovered after a stable run)
func TestReceiverClientExitIsOutputFault(t *testing.T) {
	fr := newFakeReceiver(t)
	n, key, f := recvNode(t, fr.srv.URL, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	receiverGauge(t, n, fr, true, "join after the grant")

	// The restart fails at first: the node stays muted, and the failure is no new episode.
	fr.mu.Lock()
	fr.status = http.StatusInternalServerError
	fr.mu.Unlock()
	fr.exit(testMediaClientID)
	eventually(t, "output_fault reported", func() bool { return len(eventTypes(f)) == 1 })
	ev := f.eventsSeen()[0]
	sess, _ := ev["session"].(map[string]any)
	if ev["type"] != "output_fault" || sess["sessionId"] != sidA || sess["incarnation"] != float64(7) {
		t.Fatalf("event: %v", ev)
	}
	eventually(t, "the event journaled", func() bool { return len(sentWith(n, "reportSessionEvent")) == 1 })
	if j := sentWith(n, "reportSessionEvent"); j[0].Event != "output_fault" || j[0].Status != 204 {
		t.Fatalf("journal: %+v", j)
	}
	eventually(t, "a failed restart", func() bool { return len(fr.callsSeen()) >= 2 })
	renewals := len(f.authReqs())
	eventually(t, "renewals go on", func() bool { return len(f.authReqs()) > renewals })
	if ls := n.State().LocalSession; ls == nil || !ls.Muted || ls.State != simclient.SessionMuted {
		t.Fatalf("session while the client is down: %+v", ls)
	}
	if got := eventTypes(f); len(got) != 1 {
		t.Fatalf("events after a failed restart: %v, want only the first output_fault", got)
	}

	fr.mu.Lock()
	fr.status = 0
	fr.mu.Unlock()
	receiverGauge(t, n, fr, true, "the client started again")
	waitSession(t, n, "playing again", func(ls *simclient.LocalSession) bool {
		return ls != nil && !ls.Muted && ls.State == simclient.SessionPlaying
	})
	eventually(t, "output_recovered after a stable run", func() bool { return len(eventTypes(f)) == 2 })
	if got := eventTypes(f); got[1] != "output_recovered" {
		t.Fatalf("events: %v", got)
	}
}

// Verifies: FR-AUDIO-008, FR-PLAY-011, FR-PLAY-012 (the media client dies with its node, as with the agent's
// Pdeathsig: a crash, a delete or the end of node-sim ends it without an event; a graceful restart ends it
// too and reports local_session_cleared for the session it held, with that session's binding)
func TestNodeEndEndsMediaClient(t *testing.T) {
	cases := []struct {
		name    string
		end     func(m *Manager, n *Node) error
		events  []string
		reboots bool // the node lives on, without its session
	}{
		{"restart", func(m *Manager, n *Node) error {
			return n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionRestart}, m.NextAddress)
		}, []string{"local_session_cleared"}, true},
		{"crash", func(m *Manager, n *Node) error {
			return n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionCrash}, m.NextAddress)
		}, nil, true},
		{"delete", func(m *Manager, n *Node) error { return m.Delete(n.ID()) }, nil, false},
		{"close", func(m *Manager, _ *Node) error { m.Close(); return nil }, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fr := newFakeReceiver(t)
			m, n, key, f := recvNodeM(t, fr.srv.URL, 3000, 400)
			if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
				t.Fatalf("prepare: %s", r.raw)
			}
			receiverGauge(t, n, fr, true, "join after the grant")
			if err := c.end(m, n); err != nil {
				t.Fatal(err)
			}
			// The report is sent before the action answers.
			got := eventTypes(f)
			if len(got) != len(c.events) || (len(got) == 1 && got[0] != c.events[0]) {
				t.Fatalf("events: %v, want %v", got, c.events)
			}
			if len(got) == 1 {
				sess, _ := f.eventsSeen()[0]["session"].(map[string]any)
				if sess["sessionId"] != sidA || sess["runtimeId"] != rtA || sess["incarnation"] != float64(7) {
					t.Fatalf("binding: %v", sess)
				}
			}
			eventually(t, "the media client ended", func() bool { return !fr.holds(testMediaClientID) })
			if ls := n.State().LocalSession; c.reboots && ls != nil {
				t.Fatalf("session after %s: %+v", c.name, ls)
			}
			time.Sleep(50 * time.Millisecond)
			if got := eventTypes(f); len(got) != len(c.events) {
				t.Fatalf("events later: %v, want %v", got, c.events)
			}
		})
	}
}

// Verifies: FR-PLAY-012, NFR-AUDIO-006 (the node plays only while its media client runs: after the grant it is
// muted until the join succeeds, as the agent reports playing only with a client handle)
func TestPlayingOnlyOnceTheClientRuns(t *testing.T) {
	fr := newFakeReceiver(t)
	fr.delay = 400 * time.Millisecond
	n, key, _ := recvNode(t, fr.srv.URL, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	ls := waitSession(t, n, "the grant", func(ls *simclient.LocalSession) bool { return ls != nil && !ls.AuthorityDeadline.IsZero() })
	if joined(n) || !ls.Muted || ls.State != simclient.SessionMuted {
		t.Fatalf("session before the join: %+v, joined %v", ls, joined(n))
	}
	receiverGauge(t, n, fr, true, "the join")
	waitSession(t, n, "playing", func(ls *simclient.LocalSession) bool {
		return ls != nil && !ls.Muted && ls.State == simclient.SessionPlaying
	})
}

// Verifies: FR-PLAY-012, FR-PLAY-007, IR-PLAY-003 (a first start of the media client that fails after the grant
// is an output fault, as the agent's startLocked: output_fault once, then a restart with backoff)
func TestFirstClientStartFailureIsOutputFault(t *testing.T) {
	fr := newFakeReceiver(t)
	fr.status = http.StatusInternalServerError
	n, key, f := recvNode(t, fr.srv.URL, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	eventually(t, "output_fault reported", func() bool { return len(eventTypes(f)) == 1 })
	if got := eventTypes(f); got[0] != "output_fault" {
		t.Fatalf("events: %v", got)
	}
	if ls := n.State().LocalSession; ls == nil || !ls.Muted || ls.State != simclient.SessionMuted {
		t.Fatalf("session after the failed start: %+v", ls)
	}
	tries := len(fr.callsSeen())
	eventually(t, "a restart", func() bool { return len(fr.callsSeen()) > tries })

	fr.mu.Lock()
	fr.status = 0
	fr.mu.Unlock()
	receiverGauge(t, n, fr, true, "the client started")
	eventually(t, "output_recovered", func() bool { return len(eventTypes(f)) == 2 })
	if got := eventTypes(f); got[1] != "output_recovered" {
		t.Fatalf("events: %v", got)
	}
}

// Verifies: FR-AUDIO-008, FR-PLAY-011, FR-PLAY-012 (a graceful restart ends the media client first and reports
// local_session_cleared afterwards, bounded by 1 s like the agent's close report)
func TestRestartEndsClientBeforeReport(t *testing.T) {
	fr := newFakeReceiver(t)
	m, n, key, f := recvNodeM(t, fr.srv.URL, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	receiverGauge(t, n, fr, true, "join after the grant")
	fr.mu.Lock()
	fr.delay = 300 * time.Millisecond // a slow leave
	fr.mu.Unlock()
	var heldAtReport, reported atomic.Bool
	f.set(func() {
		f.auth.eventDelay = 3 * time.Second // a server that does not answer in time
		f.auth.onEvent = func() { heldAtReport.Store(fr.holds(testMediaClientID)); reported.Store(true) }
	})
	start := time.Now()
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionRestart}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if got := eventTypes(f); len(got) != 1 || got[0] != "local_session_cleared" {
		t.Fatalf("events: %v", got)
	}
	if !reported.Load() || heldAtReport.Load() {
		t.Fatal("local_session_cleared was sent while the media client still ran")
	}
	if took > 2*time.Second {
		t.Fatalf("restart took %s, want the report bounded by 1 s", took)
	}
	if j := sentWith(n, "reportSessionEvent"); len(j) != 1 || j[0].Error == "" {
		t.Fatalf("journal: %+v, want one call that timed out", j)
	}
}

// Verifies: FR-PLAY-012, NFR-AUDIO-006 (the first grant of a new session plays only with that session's media
// client: while the worker still leaves the client of the session before, the node stays muted)
func TestNewSessionMutedWhileOldClientLeaves(t *testing.T) {
	const otherClient = "fedcba9876543210fedcba9876543210"
	fr := newFakeReceiver(t)
	n, key, _ := recvNode(t, fr.srv.URL, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare A: %s", r.raw)
	}
	receiverGauge(t, n, fr, true, "join of A's client")
	fr.mu.Lock()
	fr.delay = 600 * time.Millisecond // a slow leave of A's client (and a slow join of B's)
	fr.mu.Unlock()
	if r := apiCall(t, n, key, "POST", stopPath(sidA), ""); r.status != 200 {
		t.Fatalf("stop A: %s", r.raw)
	}
	bodyB := strings.Replace(prepareBody(sidB, rtB, 1, "output"), testMediaClientID, otherClient, 1)
	if r := apiCall(t, n, key, "POST", "/sessions", bodyB); r.status != 200 {
		t.Fatalf("prepare B: %s", r.raw)
	}
	ls := waitSession(t, n, "B's grant", func(ls *simclient.LocalSession) bool {
		return ls != nil && ls.SessionID == sidB && !ls.AuthorityDeadline.IsZero()
	})
	if !fr.holds(testMediaClientID) {
		t.Fatal("A's client already left: the test missed the window it pins")
	}
	if !ls.Muted || ls.State != simclient.SessionMuted {
		t.Fatalf("B plays while A's client is still being left: %+v", ls)
	}
	eventually(t, "B's client joined", func() bool { return fr.holds(otherClient) && !fr.holds(testMediaClientID) })
	waitSession(t, n, "B playing", func(ls *simclient.LocalSession) bool {
		return ls != nil && ls.SessionID == sidB && !ls.Muted && ls.State == simclient.SessionPlaying
	})
}

// Verifies: FR-AUDIO-008, FR-PLAY-011 (a restart whose node goes offline or is deleted while it ends the media
// client and reports the cleared session does not open the Node API listener again)
func TestRestartKeepsListenerClosedAfterOfflineOrDelete(t *testing.T) {
	cases := []struct {
		name   string
		during func(t *testing.T, m *Manager, n *Node)
	}{
		{"offline", func(t *testing.T, m *Manager, n *Node) {
			if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, m.NextAddress); err != nil {
				t.Error(err)
			}
		}},
		{"deleted", func(t *testing.T, m *Manager, n *Node) {
			if err := m.Delete(n.id); err != nil {
				t.Error(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fr := newFakeReceiver(t)
			m, n, key, f := recvNodeM(t, fr.srv.URL, 3000, 400)
			if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
				t.Fatalf("prepare: %s", r.raw)
			}
			receiverGauge(t, n, fr, true, "join after the grant")
			fr.mu.Lock()
			fr.delay = 300 * time.Millisecond // a slow leave
			fr.mu.Unlock()
			f.set(func() { f.auth.eventDelay = 3 * time.Second }) // the report runs into its 1 s bound
			done := make(chan error, 1)
			go func() {
				done <- n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionRestart}, m.NextAddress)
			}()
			// The session is cleared and the listener closed before the lock is
			// released: from then on the restart waits for the receiver and the report.
			eventually(t, "the restart's window", func() bool {
				n.mu.Lock()
				defer n.mu.Unlock()
				return n.sess == nil && n.srv == nil
			})
			c.during(t, m, n)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			n.mu.Lock()
			listening := n.srv != nil
			n.mu.Unlock()
			if listening {
				t.Fatal("the restart opened the Node API listener again")
			}
		})
	}
}
