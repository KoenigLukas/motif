package sim

import (
	"crypto/tls"
	"net/http"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// queueNode is a node holding sidA with authority; unit is 100 ms, so the
// event retry runs from 100 ms to 3 s.
func queueNode(t *testing.T) (*Manager, *Node, *tls.Certificate, *fakeServer) {
	t.Helper()
	m, n, key, f := authNodeM(t, false, 100*time.Millisecond, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	waitSession(t, n, "unmuted", unmuted)
	return m, n, key, f
}

func enqueue(n *Node, typ string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.enqueueEventLocked(n.sess, typ, time.Now())
}

func eventAt(f *fakeServer, i int) (id string, inc float64, typ string) {
	ev := f.eventsSeen()[i]
	sess, _ := ev["session"].(map[string]any)
	id, _ = ev["eventId"].(string)
	inc, _ = sess["incarnation"].(float64)
	typ, _ = ev["type"].(string)
	return id, inc, typ
}

// Verifies: IR-PLAY-003, FR-PLAY-012 (the node's own events are sent in order, one at a time; an undelivered
// one is retried with the same eventId and a doubling delay, as the agent's event sender does)
func TestOwnEventsRetryInOrderWithSameEventID(t *testing.T) {
	_, n, _, f := queueNode(t)
	f.set(func() { f.auth.eventStatus = 500 })
	start := time.Now()
	enqueue(n, "output_fault")
	enqueue(n, "output_recovered")
	eventually(t, "three tries", func() bool { return len(f.eventsSeen()) >= 3 })
	f.set(func() { f.auth.eventStatus = 0 })
	eventually(t, "output_recovered", func() bool {
		return len(eventTypes(f)) > 0 && eventTypes(f)[len(eventTypes(f))-1] == "output_recovered"
	})
	time.Sleep(300 * time.Millisecond)

	got := f.eventsSeen()
	first, _, _ := eventAt(f, 0)
	for i := range len(got) - 1 {
		if id, _, typ := eventAt(f, i); id != first || typ != "output_fault" {
			t.Fatalf("try %d: %s %s, want output_fault %s; events %v", i, typ, id, first, eventTypes(f))
		}
	}
	if id, _, _ := eventAt(f, len(got)-1); id == first {
		t.Fatal("output_recovered carries the eventId of output_fault")
	}
	if len(sentWith(n, "reportSessionEvent")) != len(got) {
		t.Fatalf("journal: %+v", sentWith(n, "reportSessionEvent"))
	}
	// The delay doubles: the third try starts at least 1 + 2 units after the
	// first. The delay counts from a try's start and the journal has its end, so
	// the time before the first try is the only bound a slow host cannot break.
	j := sentWith(n, "reportSessionEvent")
	if gap := j[2].Time.Sub(start); gap < 290*time.Millisecond {
		t.Fatalf("three tries within %s, want a doubling delay from 100 ms", gap)
	}
}

// Verifies: IR-PLAY-003, FR-PLAY-012 (an event detected while offline is kept and sent once the node is back,
// with its age in detectedAgoMs)
func TestOwnEventsWaitWhileOffline(t *testing.T) {
	m, n, _, f := queueNode(t)
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	enqueue(n, "output_fault")
	time.Sleep(300 * time.Millisecond)
	if got := f.eventsSeen(); len(got) != 0 {
		t.Fatalf("events while offline: %v", got)
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOnline}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the event after the return", func() bool { return len(f.eventsSeen()) == 1 })
	if ago, _ := f.eventsSeen()[0]["detectedAgoMs"].(float64); ago < 300 {
		t.Fatalf("detectedAgoMs %v, want the time since detection", ago)
	}
	time.Sleep(200 * time.Millisecond)
	if got := eventTypes(f); len(got) != 1 || got[0] != "output_fault" {
		t.Fatalf("events: %v", got)
	}
}

// Verifies: IR-PLAY-003 (409 stale_incarnation rebinds the event to the newer incarnation and sends it again at
// once with the same eventId; a stale answer with no newer incarnation, like any final 4xx, drops it)
func TestOwnEventsRebindAfterStaleIncarnation(t *testing.T) {
	_, n, _, f := queueNode(t) // the grant's incarnation is 7
	cur := 9
	f.set(func() { f.auth.eventStatus, f.auth.eventErrorKey, f.auth.eventCurrent = 409, "stale_incarnation", &cur })
	enqueue(n, "output_fault")
	eventually(t, "the rebound try", func() bool { return len(f.eventsSeen()) == 2 })
	time.Sleep(400 * time.Millisecond)
	if got := f.eventsSeen(); len(got) != 2 {
		t.Fatalf("tries: %d, want 2 (the second is final)", len(got))
	}
	id0, inc0, _ := eventAt(f, 0)
	id1, inc1, _ := eventAt(f, 1)
	if id0 != id1 || inc0 != 7 || inc1 != 9 {
		t.Fatalf("tries: %s@%v, %s@%v; want one eventId at 7, then 9", id0, inc0, id1, inc1)
	}

	// session_not_active is final: one try, and the node keeps its session (the agent).
	f.set(func() { f.auth.eventErrorKey, f.auth.eventCurrent = "session_not_active", nil })
	enqueue(n, "output_recovered")
	eventually(t, "the refused try", func() bool { return len(f.eventsSeen()) == 3 })
	time.Sleep(400 * time.Millisecond)
	if got := f.eventsSeen(); len(got) != 3 || n.State().LocalSession == nil {
		t.Fatalf("tries: %d, session %+v", len(got), n.State().LocalSession)
	}
}

// Verifies: IR-PLAY-003, FR-PLAY-012 (a new hold of the same session drops the queued events of the earlier
// one; a reboot drops the whole queue, as the agent's shutdown does)
func TestOwnEventsDroppedByPrepareAndReboot(t *testing.T) {
	m, n, key, f := queueNode(t)
	f.set(func() { f.auth.eventStatus = 500 })
	enqueue(n, "output_fault")
	eventually(t, "a try", func() bool { return len(f.eventsSeen()) >= 1 })
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionCrash}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	afterCrash := len(n.events)
	n.mu.Unlock()
	if afterCrash != 0 {
		t.Fatalf("%d events queued after a crash", afterCrash)
	}

	// Events of an earlier hold of sidA and of another session are queued (the server still fails them).
	n.mu.Lock()
	n.events = append(n.events,
		queuedEvent{id: newID(), typ: "output_fault", b: binding{sidB, rtB, 2}, detected: time.Now()},
		queuedEvent{id: newID(), typ: "output_recovered", b: binding{sidA, rtA, 7}, detected: time.Now()})
	n.mu.Unlock()
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 8, "output")); r.status != 200 {
		t.Fatalf("prepare again: %s", r.raw)
	}
	n.mu.Lock()
	var left []string
	for _, e := range n.events {
		left = append(left, e.b.sessionID)
	}
	n.mu.Unlock()
	if len(left) != 1 || left[0] != sidB {
		t.Fatalf("queued after the new hold: %v, want only %s", left, sidB)
	}
}

// Verifies: IR-PLAY-003 (which answers end an event and which are retried, as the agent's event sender decides)
func TestFinalEventAnswer(t *testing.T) {
	cases := []struct {
		name   string
		status int
		code   string
		final  bool
	}{
		{"401 is retried", http.StatusUnauthorized, "unauthenticated", false},
		{"408 is retried", http.StatusRequestTimeout, "", false},
		{"429 is retried", http.StatusTooManyRequests, "rate_limited", false},
		{"400 is final", http.StatusBadRequest, "validation_failed", true},
		{"404 is final", http.StatusNotFound, "not_found", true},
		{"403 is final", http.StatusForbidden, "forbidden", true},
		{"other 409 is final", http.StatusConflict, "speaker_busy", true},
		{"409 session_not_active is final", http.StatusConflict, "session_not_active", true},
		{"409 stale_incarnation without a newer one is final", http.StatusConflict, "stale_incarnation", true},
		{"500 is retried", http.StatusInternalServerError, "internal_error", false},
		{"503 is retried", http.StatusServiceUnavailable, "", false},
		{"no answer is retried", 0, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := finalEventAnswer(c.status, c.code); got != c.final {
				t.Fatalf("finalEventAnswer(%d, %q) = %v, want %v", c.status, c.code, got, c.final)
			}
		})
	}
}

// Verifies: IR-PLAY-003, FR-PLAY-012 (an event dropped while it is being sent, here by a new hold of its
// session, is not sent again once the failed answer arrives, and its failure delays no later event)
func TestOwnEventDroppedWhileSendingIsNotResent(t *testing.T) {
	// unit 1 s: a retry delay would hold the next event until 1 s after the failed try began.
	_, n, key, f := authNodeM(t, false, time.Second, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	waitSession(t, n, "unmuted", unmuted)
	f.set(func() { f.auth.eventStatus, f.auth.eventDelay = 500, 400*time.Millisecond })
	enqueue(n, "output_fault")
	eventually(t, "the event in flight", func() bool { return len(f.eventsSeen()) == 1 })
	tried := time.Now()
	// The server holds its 500: end the hold and take the session again, which drops the event.
	if r := apiCall(t, n, key, "POST", stopPath(sidA), ""); r.status != 200 {
		t.Fatalf("stop: %s", r.raw)
	}
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 8, "output")); r.status != 200 {
		t.Fatalf("prepare again: %s", r.raw)
	}
	n.mu.Lock()
	queued := len(n.events)
	n.mu.Unlock()
	if queued != 0 {
		t.Fatalf("%d events queued after the new hold", queued)
	}
	f.set(func() { f.auth.eventStatus, f.auth.eventDelay = 0, 0 })
	enqueue(n, "output_recovered")
	eventually(t, "the next event", func() bool { return len(f.eventsSeen()) == 2 })
	if took := time.Since(tried); took > 800*time.Millisecond {
		t.Fatalf("the next event went out %s after the dropped one's try, want right after its answer", took)
	}
	time.Sleep(300 * time.Millisecond)
	if got := len(f.eventsSeen()); got != 2 {
		t.Fatalf("%d events sent, want 2", got)
	}
	firstID, _, _ := eventAt(f, 0)
	secondID, inc, typ := eventAt(f, 1)
	if typ != "output_recovered" || secondID == firstID || inc != 8 {
		t.Fatalf("second event: %s %s inc %v, want a new output_recovered", typ, secondID, inc)
	}
}
