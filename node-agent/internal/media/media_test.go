package media_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
)

// golden is one file of testdata/contact.
type golden struct {
	Relied map[string]json.RawMessage `json:"relied"`
	Info   map[string]json.RawMessage `json:"info"`
}

func load(t *testing.T, name string) golden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "contact", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func strs(t *testing.T, m map[string]json.RawMessage, key string) []string {
	t.Helper()
	var out []string
	if err := json.Unmarshal(m[key], &out); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return out
}

// lines turns a normalised golden log into text the way snapclient prints
// it: the "<time>" placeholder becomes a time stamp.
func lines(in []string) []string {
	out := make([]string, len(in))
	for i, l := range in {
		out[i] = strings.ReplaceAll(l, "<time>", "2026-01-01 00-00-00.000")
	}
	return out
}

// asound is a /proc/asound with the analog jack, the USB DAC and an HDMI
// port with a sink, as on the lab Pi.
func asound() fstest.MapFS {
	return fstest.MapFS{
		"card0/id": {Data: []byte("Headphones\n")}, "card0/pcm0p/info": {Data: []byte("x")},
		"card1/id": {Data: []byte("Audio\n")}, "card1/usbid": {Data: []byte("1852:7022\n")},
		"card1/usbbus": {Data: []byte("001/004\n")}, "card1/pcm0p/info": {Data: []byte("x")},
		"card2/id": {Data: []byte("vc4hdmi0\n")}, "card2/pcm0p/info": {Data: []byte("x")},
		"card2/eld#0": {Data: []byte("monitor_name\t\tTV\n")},
		"cards": {Data: []byte(" 0 [Headphones     ]: bcm2835_headpho - bcm2835 Headphones\n x\n" +
			" 1 [Audio          ]: USB-Audio - DigiHug USB Audio\n x\n" +
			" 2 [vc4hdmi0       ]: vc4-hdmi - vc4-hdmi-0\n x\n")},
	}
}

var spec = media.Spec{Host: "192.168.1.10", Port: 1704, HostID: "0123456789abcdef0123456789abcdef", Output: "analog"}

func wantArgs(t *testing.T, device string) []string {
	t.Helper()
	g := load(t, "args")
	want := strs(t, g.Relied, "args")
	for i, a := range want {
		switch a {
		case "<host-id>":
			want[i] = spec.HostID
		case "<host>":
			want[i] = spec.Host
		case "<port>":
			want[i] = "1704"
		case "<device>":
			want[i] = device
		}
	}
	return want
}

// Verifies: FR-AUDIO-005
func TestArgs(t *testing.T) {
	dev := "plughw:CARD=Headphones,DEV=0"
	got, err := media.Args(spec, dev)
	if err != nil {
		t.Fatal(err)
	}
	if want := wantArgs(t, dev); !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want the golden %v", got, want)
	}
	bad := map[string]func(*media.Spec, *string){
		"host option":       func(s *media.Spec, _ *string) { s.Host = "-h" },
		"host space":        func(s *media.Spec, _ *string) { s.Host = "a b" },
		"host shell":        func(s *media.Spec, _ *string) { s.Host = "a;rm" },
		"host empty":        func(s *media.Spec, _ *string) { s.Host = "" },
		"host IPv6":         func(s *media.Spec, _ *string) { s.Host = "fd00::2" },
		"port zero":         func(s *media.Spec, _ *string) { s.Port = 0 },
		"port high":         func(s *media.Spec, _ *string) { s.Port = 65536 },
		"hostID option":     func(s *media.Spec, _ *string) { s.HostID = "--user" },
		"hostID empty":      func(s *media.Spec, _ *string) { s.HostID = "" },
		"hostID quote":      func(s *media.Spec, _ *string) { s.HostID = `a"b` },
		"hostID free token": func(s *media.Spec, _ *string) { s.HostID = "node-7f3a" },
		"hostID upper case": func(s *media.Spec, _ *string) { s.HostID = "0123456789ABCDEF0123456789ABCDEF" },
		"hostID short":      func(s *media.Spec, _ *string) { s.HostID = "0123456789abcdef0123456789abcde" },
		"device free":       func(_ *media.Spec, d *string) { *d = "default" },
		"device by number":  func(_ *media.Spec, d *string) { *d = "hw:0,0" },
		"device empty":      func(_ *media.Spec, d *string) { *d = "" },
		"device option":     func(_ *media.Spec, d *string) { *d = "-s" },
		"device with extra": func(_ *media.Spec, d *string) { *d = "plughw:CARD=x --mixer none" },
	}
	for name, mod := range bad {
		s, d := spec, dev
		mod(&s, &d)
		if got, err := media.Args(s, d); err == nil {
			t.Errorf("%s accepted: %v", name, got)
		}
	}
}

// Verifies: FR-AUDIO-005
func TestStartMapsOutputToDevice(t *testing.T) {
	for out, dev := range map[string]string{
		"analog":        "plughw:CARD=Headphones,DEV=0",
		"usb-1852-7022": "plughw:CARD=Audio,DEV=0",
		"hdmi0":         "hdmi:CARD=vc4hdmi0,DEV=0",
	} {
		f := mediatest.NewFakeStarter(mediatest.FakeScript{})
		s := media.New(media.Config{Asound: asound(), Starter: f.Start})
		sp := spec
		sp.Output = out
		c, err := s.Start(sp)
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		if c.Device() != dev || !reflect.DeepEqual(f.Starts()[0], wantArgs(t, dev)) {
			t.Errorf("%s: device %q args %v", out, c.Device(), f.Starts()[0])
		}
		_ = c.Kill()
	}
	f := mediatest.NewFakeStarter(mediatest.FakeScript{})
	s := media.New(media.Config{Asound: asound(), Starter: f.Start})
	sp := spec
	sp.Output = "hdmi1"
	if _, err := s.Start(sp); !errors.Is(err, media.ErrNoOutput) {
		t.Errorf("unlisted output: %v", err)
	}
	sp = spec
	sp.Host = "-x"
	if _, err := s.Start(sp); err == nil {
		t.Error("bad host started")
	}
	if len(f.Starts()) != 0 {
		t.Errorf("rejected specs reached the starter: %v", f.Starts())
	}
	f = mediatest.NewFakeStarter(mediatest.FakeScript{StartErr: errors.New("exec: not found")})
	s = media.New(media.Config{Asound: asound(), Starter: f.Start})
	if _, err := s.Start(spec); err == nil {
		t.Error("start error swallowed")
	}
}

func next(t *testing.T, c *media.Client) media.Event {
	t.Helper()
	select {
	case e, ok := <-c.Events():
		if !ok {
			return nil
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

// Verifies: NFR-AUDIO-006
func TestMissingDeviceIsAFault(t *testing.T) {
	g := load(t, "missing_device")
	var code int
	if err := json.Unmarshal(g.Relied["exit_code"], &code); err != nil {
		t.Fatal(err)
	}
	f := mediatest.NewFakeStarter(mediatest.FakeScript{Lines: lines(strs(t, g.Info, "stderr")), Exits: true, ExitCode: code})
	s := media.New(media.Config{Asound: asound(), Starter: f.Start})
	c, err := s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	dm, ok := next(t, c).(media.DeviceMissing)
	if !ok || dm.Source != "stderr" || !strings.Contains(dm.Detail, "not found") || dm.Device != c.Device() {
		t.Fatalf("first event = %+v", dm)
	}
	ex, ok := next(t, c).(media.Exited)
	if !ok || ex.Code != 1 || !strings.Contains(ex.LastFatal, "[Fatal]") || !strings.Contains(ex.LastFatal, "Can't open") {
		t.Fatalf("second event = %+v", ex)
	}
	if e := next(t, c); e != nil {
		t.Fatalf("extra event %+v", e)
	}
	_ = c.Kill() // after the exit: no-op
}

// Verifies: NFR-AUDIO-006
func TestServerDownOrRestartIsNoFault(t *testing.T) {
	for _, name := range []string{"server_unreachable", "server_restart"} {
		g := load(t, name)
		f := mediatest.NewFakeStarter(mediatest.FakeScript{Lines: lines(strs(t, g.Info, "log"))})
		s := media.New(media.Config{Asound: asound(), Starter: f.Start, PollInterval: 5 * time.Millisecond})
		c, err := s.Start(spec)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-c.Events():
			t.Fatalf("%s: event %+v for a client that keeps running", name, e)
		case <-time.After(100 * time.Millisecond):
		}
		if err := c.Kill(); err != nil {
			t.Fatal(err)
		}
		if e, ok := <-c.Events(); ok {
			t.Errorf("%s: event %+v after kill", name, e)
		}
	}
}

// Verifies: NFR-AUDIO-006
func TestCardLeavingIsDeviceMissing(t *testing.T) {
	fsys := asound()
	f := mediatest.NewFakeStarter(mediatest.FakeScript{})
	s := media.New(media.Config{Asound: fsys, Starter: f.Start, PollInterval: 5 * time.Millisecond})
	c, err := s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-c.Events():
		t.Fatalf("event %+v while the card is there", e)
	case <-time.After(50 * time.Millisecond):
	}
	// The card goes: the cards file no longer lists it. MapFS is read by the
	// poller concurrently, so swap the file through a fresh Start instead.
	fsys2 := asound()
	fsys2["cards"] = &fstest.MapFile{Data: []byte(" 1 [Audio          ]: USB-Audio - x\n x\n")}
	s2 := media.New(media.Config{Asound: fsys2, Starter: f.Start, PollInterval: 5 * time.Millisecond})
	_ = c.Kill()
	c2, err := s2.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	dm, ok := next(t, c2).(media.DeviceMissing)
	if !ok || dm.Source != "asound" || dm.Detail != "Headphones" {
		t.Fatalf("event = %+v", dm)
	}
	select {
	case e := <-c2.Events():
		t.Fatalf("second event %+v, want only one", e)
	case <-time.After(50 * time.Millisecond):
	}
	_ = c2.Kill()
}

// Verifies: FR-AUDIO-008
func TestKillIsIdempotentAndReaps(t *testing.T) {
	f := mediatest.NewFakeStarter(mediatest.FakeScript{Lines: []string{"2026 [Info] (Snapclient) Version 0.31.0"}})
	s := media.New(media.Config{Asound: asound(), Starter: f.Start})
	c, err := s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	for range 3 {
		go func() { _ = c.Kill(); done <- struct{}{} }()
	}
	for range 3 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Kill did not return")
		}
	}
	select {
	case <-c.Done():
	default:
		t.Error("Kill returned before the process was reaped")
	}
	if f.Killed() != 1 {
		t.Errorf("killed %d times, want 1", f.Killed())
	}
	if _, ok := <-c.Events(); ok {
		t.Error("event after kill")
	}
}

// Verifies: NFR-AUDIO-006 (ADR 0121: the client is killed at its deadline, not
// before one that was moved on, and that is no exit of its own)
func TestDeadlineEndsTheClient(t *testing.T) {
	f := mediatest.NewFakeStarter(mediatest.FakeScript{})
	s := media.New(media.Config{Asound: asound(), Starter: f.Start})
	sp := spec
	sp.Deadline = time.Now().Add(300 * time.Millisecond)
	c, err := s.Start(sp)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(800 * time.Millisecond)
	c.SetDeadline(until)
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the client outlives its deadline")
	}
	if late := time.Since(until); late < 0 || late > 2*time.Second {
		t.Errorf("the client ended %v after its deadline", late)
	}
	if e := next(t, c); e != nil {
		t.Errorf("event %+v", e)
	}
}

// Verifies: FR-AUDIO-008: a client that survives SIGKILL makes Kill fail
// within the kill wait instead of blocking; once it is gone, Kill succeeds.
func TestKillOfAStuckClientIsBounded(t *testing.T) {
	f := mediatest.NewFakeStarter(mediatest.FakeScript{Stuck: true})
	t.Cleanup(f.Unstick)
	s := media.New(media.Config{Asound: asound(), Starter: f.Start, KillWait: 50 * time.Millisecond})
	c, err := s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		start := time.Now()
		if err := c.Kill(); !errors.Is(err, media.ErrStillRunning) {
			t.Fatalf("Kill = %v, want ErrStillRunning", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("Kill took %v", d)
		}
	}
	f.Unstick()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("not reaped after unstick")
	}
	if err := c.Kill(); err != nil {
		t.Errorf("Kill after the exit: %v", err)
	}
	if _, ok := <-c.Events(); ok {
		t.Error("Exited sent for a killed client")
	}
}
