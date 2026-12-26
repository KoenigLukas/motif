package bluetooth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// connectedPeer is a session whose recorded laptop is bonded and connected
// (steps d and e).
func connectedPeer(t *testing.T, tm Timing) (*fakeBus, *Controller, <-chan Event) {
	t.Helper()
	f := newFakeBus(t)
	c, ev := started(t, f, tm)
	bondPeer(t, f, c, ev)
	replay(t, f, stepEvents(t, "e"), func(recorded) {})
	expectEvent(t, ev, SourceConnected)
	expectEvent(t, ev, SourceActive)
	return f, c, ev
}

// disconnectedPeer goes on with the recorded disconnect (step g, up to the
// first reconnect) and returns the recorded reconnect: Connected=true, the
// new transport and the new PCM.
func disconnectedPeer(t *testing.T, tm Timing) (*fakeBus, *Controller, <-chan Event, []*dbus.Signal) {
	t.Helper()
	f, c, ev := connectedPeer(t, tm)
	down, rest := until(stepEvents(t, "g"), func(r recorded) bool {
		return r.Name == sigPropsChanged && strings.Contains(string(r.Args[1]), `"Connected":{"sig":"b","v":true}`)
	})
	replay(t, f, down, nil)
	expectEvent(t, ev, SourceDisconnected)
	var back []*dbus.Signal
	for _, r := range rest {
		if r.Kind != "signal" {
			continue
		}
		back = append(back, toSignal(t, r))
		if r.Name == sigIfacesAdded && r.Path == string(alsaRoot) {
			break
		}
	}
	return f, c, ev, back
}

// Verifies: FR-AUDIO-016, ADR 0077 point 4 (the node pages the bonded phone
// again and again; Failed and InProgress are "not yet"; the transport comes
// back), reconnect.json and absent.json.
func TestPageUntilBack(t *testing.T) {
	f, c, ev, back := disconnectedPeer(t, fastTiming())
	f.mu.Lock()
	f.connects = []connectResult{
		{Delay: 20 * time.Millisecond, Err: "org.bluez.Error.Failed"}, // reconnect.json connect_errors
		{Err: errInProgress}, // absent.json connect_error
		{Delay: 5 * time.Millisecond, Then: back},
	}
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), eventWait)
	defer cancel()
	if err := c.Page(ctx); err != nil {
		t.Fatalf("Page: %v", err)
	}
	if n := f.called(connectAudio); n != 3 {
		t.Errorf("connects %d, want 3", n)
	}
	expectEvent(t, ev, SourceConnected)
}

// Verifies: FR-AUDIO-016 (InProgress while the phone is connected is its own
// return under way: the node does not cut it off).
func TestPageLeavesConnectedPhone(t *testing.T) {
	f, c, _, back := disconnectedPeer(t, fastTiming())
	f.emit(propsChanged(peerPath, deviceIface, "Connected", true))
	waitFor(t, "the phone connected", func() bool { return c.deviceConnected(peerPath) })
	f.mu.Lock()
	f.connects = []connectResult{{Err: errInProgress}, {Then: back}}
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), eventWait)
	defer cancel()
	if err := c.Page(ctx); err != nil {
		t.Fatalf("Page: %v", err)
	}
	if n := f.called(deviceIface + ".Disconnect"); n != 0 {
		t.Errorf("%d Disconnect calls, want none", n)
	}
}

// Verifies: FR-AUDIO-016 (paging ends at the grace deadline, at Stop, and
// returns at once when the phone reconnects by itself).
func TestPageEnds(t *testing.T) {
	t.Run("grace deadline", func(t *testing.T) {
		_, c, _, _ := disconnectedPeer(t, fastTiming())
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if err := c.Page(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Page: %v", err)
		}
	})
	t.Run("stop", func(t *testing.T) {
		f, c, _, _ := disconnectedPeer(t, fastTiming())
		f.mu.Lock()
		f.connects = []connectResult{{Delay: time.Minute}}
		f.mu.Unlock()
		done := make(chan error, 1)
		go func() { done <- c.Page(context.Background()) }()
		waitFor(t, "a connect running", func() bool { return f.called(connectAudio) == 1 })
		go func() { _ = c.Stop() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrStopped) {
				t.Errorf("Page: %v", err)
			}
		case <-time.After(eventWait):
			t.Fatal("Page did not end at Stop")
		}
	})
	t.Run("phone back by itself", func(t *testing.T) {
		f, c, _, back := disconnectedPeer(t, fastTiming())
		f.mu.Lock()
		f.connects = []connectResult{{Delay: time.Minute}}
		f.mu.Unlock()
		done := make(chan error, 1)
		go func() { done <- c.Page(context.Background()) }()
		waitFor(t, "a connect running", func() bool { return f.called(connectAudio) == 1 })
		f.emit(back...)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Page: %v", err)
			}
		case <-time.After(eventWait):
			t.Fatal("Page did not see the transport")
		}
	})
	t.Run("no bond", func(t *testing.T) {
		f := newFakeBus(t)
		c, _ := started(t, f, fastTiming())
		if err := c.Page(context.Background()); !errors.Is(err, ErrNoSource) {
			t.Errorf("Page: %v", err)
		}
		if _, _, err := c.OpenPCM(context.Background()); !errors.Is(err, ErrNoSource) {
			t.Errorf("OpenPCM: %v", err)
		}
	})
}
