package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
)

// Verifies: FR-AUDIO-023 (controlBluetoothPlayback: the action reaches the
// phone with a 3 s deadline, each answer of the controller has its refusal,
// and the binding is checked first).
func TestControlPlayback(t *testing.T) {
	var answer error
	var got bluetooth.Action
	var left time.Duration
	h := newCapHarnessWith(t, func(c *Config) {
		c.Bluetooth.(*fakeBT).control = func(ctx context.Context, a bluetooth.Action) error {
			at, _ := ctx.Deadline()
			got, left = a, time.Until(at)
			return answer
		}
	})
	b := h.prepareCapture()
	for _, c := range []struct {
		name     string
		bt, want error
	}{
		{"confirmed", nil, nil},
		{"no player", bluetooth.ErrNoPlayer, ErrControlUnavailable},
		{"source gone", bluetooth.ErrSourceGone, ErrControlUnavailable},
		{"no response", bluetooth.ErrNoResponse, ErrPhoneNoResponse},
		{"controller stopped", bluetooth.ErrStopped, ErrSessionNotActive},
	} {
		answer = c.bt
		if err := h.m.ControlPlayback(t.Context(), b.SessionId, b, nodeapi.Next); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if got != bluetooth.ActionNext || left > controlTimeout || left < controlTimeout-time.Second {
			t.Errorf("%s: action %q with %s left", c.name, got, left)
		}
	}
	got = ""
	old := b
	old.Incarnation = 0
	if err := h.m.ControlPlayback(t.Context(), b.SessionId, old, nodeapi.Next); !errors.Is(err, ErrStaleIncarnation) || got != "" {
		t.Errorf("stale binding: %v, sent %q", err, got)
	}
}

// Verifies: FR-AUDIO-023, FR-AUDIO-008 (the session lock is not held while
// the phone answers, and a stop or a newer prepare ends the wait).
func TestControlPlaybackEndedWhileWaiting(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(h *capHarness) error
		want error
	}{
		{"stop", func(h *capHarness) error { return h.m.Stop(mustID(h.t, sessA), nil) }, ErrSessionNotActive},
		{"newer prepare", func(h *capHarness) error {
			req := h.captureRequest(h.binding(sessA, rtA, 2))
			_, err := h.m.Prepare(req)
			return err
		}, ErrStaleIncarnation},
	} {
		t.Run(c.name, func(t *testing.T) {
			waiting := make(chan struct{})
			h := newCapHarnessWith(t, func(cfg *Config) {
				cfg.Bluetooth.(*fakeBT).control = func(ctx context.Context, _ bluetooth.Action) error {
					close(waiting)
					<-ctx.Done()
					return ctx.Err()
				}
			})
			b := h.prepareCapture()
			res := make(chan error, 1)
			go func() { res <- h.m.ControlPlayback(t.Context(), b.SessionId, b, nodeapi.Pause) }()
			<-waiting
			if err := c.end(h); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-res:
				if !errors.Is(err, c.want) {
					t.Fatalf("%v, want %v", err, c.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the command still waits")
			}
		})
	}
}
