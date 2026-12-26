package session

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

var phoneA, phoneB, phoneNew = bluetooth.PhoneID{1}, bluetooth.PhoneID{2}, bluetooth.PhoneID{3}

// prepareWith prepares sessA as the capture node with the remembered phones p
// and waits for the pairing window.
func (h *capHarness) prepareWith(p *bluetooth.Phones) common.SessionBinding {
	h.t.Helper()
	b := h.binding(sessA, rtA, 1)
	r := h.captureRequest(b)
	r.Capture.Phones = p
	if _, err := h.m.Prepare(r); err != nil {
		h.t.Fatal(err)
	}
	eventually(h.t, "pairing opened", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true}) })
	return b
}

func (h *capHarness) nextCall() pageCall {
	h.t.Helper()
	select {
	case c := <-h.bt.calls:
		return c
	case <-time.After(5 * time.Second):
		h.t.Fatal("the remembered phones are not called")
		return pageCall{}
	}
}

func bothPhones() *bluetooth.Phones {
	return &bluetooth.Phones{Known: []bluetooth.PhoneID{phoneA, phoneB}, Starter: []bluetooth.PhoneID{phoneB}}
}

// config is what the nth Start got.
func (h *capHarness) config(n int) bluetooth.Config {
	h.bt.mu.Lock()
	defer h.bt.mu.Unlock()
	return h.bt.starts[n]
}

// Verifies: FR-AUDIO-024 (the controller gets the prepare's phones and calls
// them while pairing is open; the calls end with the source's connection, the
// source wait, the stop and the loss of authority; without phones nobody is
// called).
func TestCaptureCallsRememberedPhones(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(h *capHarness, b common.SessionBinding)
	}{
		{"source connected", func(h *capHarness, _ common.SessionBinding) {
			h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
		}},
		{"source wait over", func(h *capHarness, _ common.SessionBinding) { h.clk.set(sourceWait) }},
		{"stop", func(h *capHarness, b common.SessionBinding) {
			if err := h.m.Stop(b.SessionId, nil); err != nil {
				h.t.Error(err)
			}
		}},
		{"authority refused", func(h *capHarness, _ common.SessionBinding) {
			h.answer(h.nextRenew(), renewReply{err: errNotActive})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCapHarness(t)
			b := h.prepareWith(bothPhones())
			if p := h.config(0).Phones; p == nil || !slices.Equal(p.Known, bothPhones().Known) || !slices.Equal(p.Starter, bothPhones().Starter) {
				t.Fatalf("the controller got %v", p)
			}
			call := h.nextCall()
			if call.ctx.Err() != nil {
				t.Fatal("the calls ended at once")
			}
			tc.end(h, b)
			select {
			case <-call.ctx.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("the calls go on")
			}
		})
	}
	t.Run("no phones", func(t *testing.T) {
		h := newCapHarness(t)
		b := h.prepareWith(nil)
		if err := h.m.Stop(b.SessionId, nil); err != nil { // waits for a caller, if any
			t.Fatal(err)
		}
		if h.config(0).Phones != nil || len(h.bt.calls) != 0 {
			t.Error("phones without any in the prepare")
		}
	})
}

// Verifies: FR-AUDIO-024, FR-AUDIO-016 (source_connected names the phone the
// controller names, on the return within the grace too, and none when the
// controller or the prepare gives none).
func TestSourceConnectedNamesPhone(t *testing.T) {
	phone := &bluetooth.Phone{ID: phoneNew, Name: "Lea's iPhone"}
	for _, tc := range []struct {
		name   string
		phones *bluetooth.Phones
		phone  *bluetooth.Phone
		want   bool
	}{
		{"named", bothPhones(), phone, true},
		{"not recorded", bothPhones(), nil, false},
		{"prepare without phones", nil, phone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCapHarness(t)
			h.prepareWith(tc.phones)
			h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected, Phone: tc.phone})
			h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
			h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected, Phone: tc.phone})
			h.waitTypes(EventSourceConnected, EventSourceDisconnected, EventSourceConnected)
			evs := h.captureEvents()
			for _, i := range []int{0, 2} {
				p := evs[i].ev.Phone
				if (p != nil) != tc.want || (p != nil && (p.PhoneID != common.Id(phoneNew) || p.Name != phone.Name)) {
					t.Errorf("event %d: phone %v, want one: %v", i, p, tc.want)
				}
			}
			if evs[1].ev.Phone != nil {
				t.Error("source_disconnected with a phone")
			}
		})
	}
}

// Verifies: FR-AUDIO-024, FR-AUDIO-008 (the start that repeats a failed
// cleanup names the known phones and the one first reported in this session,
// so their bonds stay, and lets none connect; without phones it keeps none).
func TestRetriedCleanupKeepsRememberedPhones(t *testing.T) {
	for _, tc := range []struct {
		name   string
		phones *bluetooth.Phones
		want   []bluetooth.PhoneID
	}{
		{"with phones", bothPhones(), []bluetooth.PhoneID{phoneA, phoneB, phoneNew}},
		{"without phones", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCapHarness(t)
			b := h.prepareWith(tc.phones)
			h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected, Phone: &bluetooth.Phone{ID: phoneNew}})
			h.waitTypes(EventSourceConnected)
			h.bt.mu.Lock()
			h.bt.stopErrs = []error{errors.New("power off: timeout")}
			h.bt.mu.Unlock()
			if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
				t.Fatalf("stop: %v", err)
			}
			h.clk.set(time.Second)
			eventually(t, "cleared after the retry", func() bool { return !h.m.Holds() })
			p := h.config(1).Phones
			if (p != nil) != (tc.phones != nil) {
				t.Fatalf("phones of the retry: %v", p)
			}
			if p != nil && (!slices.Equal(p.Known, tc.want) || len(p.Starter) != 0) {
				t.Errorf("known %v, starter %v, want %v and none", p.Known, p.Starter, tc.want)
			}
		})
	}
}

// Verifies: FR-AUDIO-024 (a repeated prepare keeps the phones of the first).
func TestRepeatedPrepareKeepsPhones(t *testing.T) {
	h := newCapHarness(t)
	b := h.prepareWith(bothPhones())
	r := h.captureRequest(b)
	r.Capture.Phones = &bluetooth.Phones{Known: []bluetooth.PhoneID{phoneNew}}
	if _, err := h.m.Prepare(r); err != nil {
		t.Fatal(err)
	}
	h.nextCall()
	if starts, stops, _ := h.bt.state(); starts != 1 || stops != 0 || len(h.config(0).Phones.Known) != 2 {
		t.Errorf("%d starts, %d stops", starts, stops)
	}
}
