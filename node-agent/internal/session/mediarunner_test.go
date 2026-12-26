package session

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

// usbDAC is the /proc/asound tree of a Pi with a USB DAC: analog and one USB output.
var usbDAC = os.DirFS("../outputs/testdata/pi4-trixie-usb-dac/asound")

// lineNotFound is the stderr line of a missing card
// (testdata/contact/missing_device.json); lineFatal a fatal line that says
// nothing about the device.
const (
	lineNotFound = `2026-11-27 10:00:00.000 [Error] (Snapclient) PCM device "plughw:CARD=Headphones,DEV=0" not found`
	lineFatal    = `2026-11-27 10:00:00.100 [Fatal] (Snapclient) Exception: boom`
)

func testParams() MediaParams {
	return MediaParams{Host: "10.0.0.2", Port: 1704, MediaClientID: "0123456789abcdef0123456789abcdef", OutputID: "analog"}
}

func newMediaRunner(f *mediatest.FakeStarter) *MediaRunner {
	return NewMediaRunner(media.New(media.Config{
		Asound: usbDAC, Starter: f.Start, PollInterval: time.Hour, KillWait: time.Second,
	}))
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// Verifies: FR-AUDIO-005, ADR 0076 point 2: the runner starts snapclient
// with the request's parameters on the output's card, and refuses what
// cannot start.
func TestMediaRunnerStart(t *testing.T) {
	f := mediatest.NewFakeStarter(mediatest.FakeScript{})
	r := newMediaRunner(f)
	h, err := r.Start(context.Background(), testParams(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	args := f.Starts()[0]
	for _, want := range [][]string{{"--hostID", "0123456789abcdef0123456789abcdef"}, {"-h", "10.0.0.2"}, {"-p", "1704"}, {"-s", "plughw:CARD=Headphones,DEV=0"}} {
		if i := slices.Index(args, want[0]); i < 0 || i+1 >= len(args) || args[i+1] != want[1] {
			t.Errorf("args %v lack %v", args, want)
		}
	}
	if isClosed(h.Exited()) {
		t.Fatal("exited at once")
	}
	// Kill ends the client with no fault.
	if err := h.Kill(); err != nil {
		t.Fatal(err)
	}
	if !isClosed(h.Exited()) || f.Killed() != 1 {
		t.Fatalf("after Kill: exited %v, killed %d", isClosed(h.Exited()), f.Killed())
	}
	select {
	case err := <-h.Faults():
		t.Fatalf("fault %v after Kill", err)
	case <-time.After(30 * time.Millisecond):
	}

	bad := map[string]func(*MediaParams){
		"unlisted output":   func(p *MediaParams) { p.OutputID = "hdmi0" },
		"free media ID":     func(p *MediaParams) { p.MediaClientID = "node-7f3a" },
		"host as an option": func(p *MediaParams) { p.Host = "-h" },
	}
	for name, mod := range bad {
		p := testParams()
		mod(&p)
		if _, err := r.Start(context.Background(), p, time.Minute); err == nil {
			t.Errorf("%s: started", name)
		}
	}
	if len(f.Starts()) != 1 {
		t.Errorf("refused parameters reached the starter: %v", f.Starts())
	}
	f2 := mediatest.NewFakeStarter(mediatest.FakeScript{StartErr: errors.New("exec: snapclient not found")})
	if _, err := newMediaRunner(f2).Start(context.Background(), testParams(), time.Minute); err == nil {
		t.Error("a spawn error was swallowed")
	}
}

// mediaHarness is the session harness with the real runner over a fake
// snapclient.
func mediaHarness(t *testing.T, script mediatest.FakeScript, mods ...func(*Config)) (*harness, *mediatest.FakeStarter) {
	t.Helper()
	f := mediatest.NewFakeStarter(script)
	clk := newFakeClock()
	h := &harness{
		t: t, clk: clk,
		auth: &fakeAuth{clk: clk, renews: make(chan *renewCall)},
		vol:  &fakeVolumes{cur: settings.Settings{SelectedOutputID: "analog", Volume: 40}},
	}
	cfg := Config{
		Runner: newMediaRunner(f), Authority: h.auth, Volumes: h.vol, Clock: clk,
		Credential: func() string { return testCredential },
	}
	for _, mod := range mods {
		mod(&cfg)
	}
	h.m = New(cfg)
	h.m.onRenewed = func() { h.renewed.Add(1) }
	t.Cleanup(h.m.Close)
	return h, f
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008, ADR 0076 point 5: with the real
// runner, a missing card and an exit each end up as output_fault, with the
// client killed by the Manager, and the node muted until the restart.
func TestMediaRunnerFaultsThroughManager(t *testing.T) {
	cases := map[string]struct {
		script mediatest.FakeScript
		killed int // SIGKILLs sent: none to a client that already exited
	}{
		"device missing": {mediatest.FakeScript{Lines: []string{lineNotFound}}, 1},
		"exited":         {mediatest.FakeScript{Lines: []string{lineFatal}, Exits: true, ExitCode: 1}, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h, f := mediaHarness(t, tc.script)
			h.prepare()
			c := h.nextRenew()
			h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
			eventually(t, "client started", func() bool { return len(f.Starts()) == 1 })
			eventually(t, "client ended after the fault", func() bool {
				h.m.mu.Lock()
				defer h.m.mu.Unlock()
				return h.m.sess != nil && h.m.sess.handle == nil
			})
			if f.Killed() != tc.killed {
				t.Errorf("killed %d, want %d", f.Killed(), tc.killed)
			}
			eventually(t, "output_fault sent", func() bool {
				return slices.Contains(h.eventTypes(), controlclient.EventOutputFault)
			})
			if st := h.state(); st != nodeapi.Muted {
				t.Errorf("state %s, want muted", st)
			}
			if len(f.Starts()) != 1 {
				t.Errorf("restarted before the backoff: %d starts", len(f.Starts()))
			}
		})
	}
}

// Verifies: FR-AUDIO-008, FR-PLAY-002, NFR-PLAY-001: a client that survives
// SIGKILL makes Stop fail with ErrCleanupFailed within the kill wait, the
// node stays in cleanup_failed and refuses another session, and a later
// Stop clears it once the client is gone.
func TestMediaRunnerStuckClientIsCleanupFailed(t *testing.T) {
	h, f := mediaHarness(t, mediatest.FakeScript{Stuck: true})
	t.Cleanup(f.Unstick)
	b := h.prepare()
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
	start := time.Now()
	if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
		t.Fatalf("Stop = %v, want ErrCleanupFailed", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Stop took %v", d)
	}
	if st := h.state(); st != nodeapi.CleanupFailed {
		t.Fatalf("state %s, want cleanup_failed", st)
	}
	other := h.request(h.binding(sessB, rtA, 1))
	if _, err := h.m.Prepare(other); !errors.Is(err, ErrSpeakerBusy) {
		t.Fatalf("Prepare during cleanup_failed = %v, want ErrSpeakerBusy", err)
	}
	f.Unstick()
	eventually(t, "cleared once the client is gone", func() bool {
		return h.m.Stop(b.SessionId, nil) == nil && !h.m.Holds()
	})
}

// Verifies: NFR-AUDIO-006 (ADR 0121: the media client ends with the last
// renewed authority on the real clock while the manager cannot end it, because
// its lock is held or its loop is stuck; that is an expiry and no output fault)
func TestMediaClientEndsWhileTheManagerIsStuck(t *testing.T) {
	const validFor = time.Second
	for _, loop := range []bool{false, true} {
		t.Run("loop stuck "+strconv.FormatBool(loop), func(t *testing.T) {
			h, f := mediaHarness(t, mediatest.FakeScript{}, func(c *Config) { c.Clock = nil })
			stuck := make(chan struct{})
			h.m.onRenewed = func() {
				if h.renewed.Add(1) == 2 && loop {
					<-stuck
				}
			}
			release := sync.OnceFunc(func() {
				close(stuck)
				if !loop {
					h.m.mu.Unlock()
				}
			})
			h.prepare()
			c := h.nextRenew()
			// Long enough for a slow start; the next renewal moves the deadline
			// of the running client.
			h.answer(c, grantFor(c, 20*time.Second, 100*time.Millisecond))
			c = h.nextRenew()
			renewed := time.Now()
			h.answer(c, grantFor(c, validFor, 10*time.Second))
			if !loop {
				h.m.mu.Lock()
			}
			t.Cleanup(release) // before the harness closes the manager
			eventually(t, "the client's end", func() bool { return f.Killed() == 1 })
			took := time.Since(renewed)
			t.Logf("client ended %v after the last renewal, valid for %v", took, validFor)
			if took < validFor-100*time.Millisecond || took > validFor+2*time.Second {
				t.Errorf("client ended %v after the last renewal, valid for %v", took, validFor)
			}
			release()
			eventually(t, "the session cleared", func() bool { return len(h.eventTypes()) > 0 })
			if got := h.eventTypes(); !slices.Equal(got, []controlclient.SessionEventType{controlclient.EventLocalSessionCleared}) {
				t.Errorf("events %v", got)
			}
		})
	}
}
