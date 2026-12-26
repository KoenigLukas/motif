package session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

func (h *capHarness) song(title, artist string) {
	h.bt.push(bluetooth.Event{Kind: bluetooth.TrackChanged, Track: bluetooth.Track{Title: title, Artist: artist}})
}

// connect prepares the session and connects the phone.
func (h *capHarness) connect() {
	h.t.Helper()
	h.prepareCapture()
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.waitTypes(EventSourceConnected)
}

// told lists what the server was told, in order: the event types, and for a
// song its title and artist.
func told(recs []eventRec) string {
	var out []string
	for _, e := range recs {
		s := string(e.ev.Type)
		if t := e.ev.Track; t != nil {
			s = "[" + t.Title + "/" + t.Artist + "]"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (h *capHarness) waitTold(want string) {
	h.t.Helper()
	eventually(h.t, want, func() bool { return told(h.auth.delivered()) == want })
}

// waitQueued waits until the song is the one queued event.
func (h *capHarness) waitQueued(title string) {
	h.t.Helper()
	eventually(h.t, "the song queued", func() bool {
		q := h.m.events
		q.mu.Lock()
		defer q.mu.Unlock()
		return len(q.queue) == 1 && q.queue[0].ev.Track != nil && q.queue[0].ev.Track.Title == title
	})
}

func onlySongs(err error) func(int, controlclient.SessionEvent) error {
	return func(_ int, ev controlclient.SessionEvent) error {
		if ev.Track != nil {
			return err
		}
		return nil
	}
}

// Verifies: FR-PLAY-007, IR-PLAY-003, FR-AUDIO-016 (the song follows
// source_connected, at most one a second and the latest wins; a pause and
// an unchanged song say nothing, a song that is gone is reported once, and
// after a reconnect the same song is reported again).
func TestSongReported(t *testing.T) {
	h := newCapHarness(t)
	h.connect()
	h.song("One", "A")
	want := "source_connected [One/A]"
	h.waitTold(want)

	h.song("Two", "A")
	h.waitQueued("Two")
	h.song("Three", "")
	h.waitQueued("Three")
	h.clk.set(999 * time.Millisecond)
	h.waitQueued("Three")
	h.clk.set(time.Second)
	want += " [Three/]"
	h.waitTold(want)

	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceIdle})
	h.song(" Three\n", "\x00") // the same once cleaned
	h.clk.set(3 * time.Second)
	h.song("", "")
	want += " [/]"
	h.waitTold(want)
	h.song("\t", "")

	h.clk.set(5 * time.Second)
	h.song("Four", "")
	want += " [Four/]"
	h.waitTold(want)
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
	want += " source_disconnected"
	h.waitTold(want)
	h.song("Offline", "")
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.song("Four", "")
	want += " source_connected"
	h.waitTold(want)
	h.waitQueued("Four")
	h.clk.set(6 * time.Second)
	want += " [Four/]"
	h.waitTold(want)
}

// slowSongs is the Client API of a server that does not answer a song: the
// call ends with its context.
type slowSongs struct {
	*fakeAuth
	calls chan controlclient.SessionEvent
}

func (a *slowSongs) ReportCaptureEvent(ctx context.Context, cred string, b common.SessionBinding, ev CaptureEvent) error {
	if ev.Track == nil {
		return a.fakeAuth.ReportCaptureEvent(ctx, cred, b, ev)
	}
	a.calls <- ev.SessionEvent
	<-ctx.Done()
	return ctx.Err()
}

func (a *slowSongs) next(t *testing.T) controlclient.SessionEvent {
	t.Helper()
	select {
	case ev := <-a.calls:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no song sent")
		return controlclient.SessionEvent{}
	}
}

// Verifies: IR-PLAY-003, FR-AUDIO-016 (a song that waits, is retried or is
// being sent holds up no other event; a disconnect drops it, any other
// event only goes first).
func TestSongGivesWay(t *testing.T) {
	t.Run("retried", func(t *testing.T) {
		h := newCapHarness(t)
		h.auth.setEventErr(onlySongs(errors.New("down")))
		h.connect()
		h.song("One", "")
		eventually(t, "the song tried", func() bool { return len(h.auth.attempts()) == 2 })
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected}) // the clock stands still
		h.waitTold("source_connected source_disconnected")
		h.auth.setEventErr(nil)
		h.clk.set(5 * time.Second)
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
		h.waitTold("source_connected source_disconnected source_connected")
		eventually(t, "nothing queued", func() bool { return h.m.events.pending() == 0 })
		if len(h.auth.attempts()) != 4 {
			t.Fatalf("the dropped song was sent: %s", told(h.auth.attempts()))
		}
	})
	t.Run("in flight", func(t *testing.T) {
		var slow *slowSongs
		h := newCapHarnessWith(t, func(c *Config) {
			slow = &slowSongs{fakeAuth: c.Authority.(*fakeAuth), calls: make(chan controlclient.SessionEvent, 8)}
			c.Authority = slow
		})
		h.connect()
		h.song("One", "")
		first := slow.next(t)
		h.m.events.enqueue(controlclient.EventOutputFault, h.binding(sessA, rtA, 1), h.clk.Now())
		h.waitTold("source_connected output_fault")
		h.clk.set(time.Second)
		if again := slow.next(t); again.EventID != first.EventID || again.Track.Title != "One" {
			t.Fatal("not the same song event after the other event")
		}
		h.song("Two", "") // waits for the one in flight, which is not tried again
		h.waitQueued("Two")
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
		h.waitTold("source_connected output_fault source_disconnected")
		h.clk.set(4 * time.Second)
		eventually(t, "nothing queued", func() bool { return h.m.events.pending() == 0 })
		if len(slow.calls) != 0 {
			t.Fatalf("a song outlived the disconnect: %d sent", len(slow.calls))
		}
	})
}

// Verifies: FR-PLAY-007, IR-PLAY-003 (D-237: an older server refuses the
// song with 400: it is tried once more without its trackId, then dropped,
// and the capture goes on; an unreachable server gets a growing pause between two tries; no log
// line of either names the song).
func TestSongRefusedNotRetriedNorLogged(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	h := newCapHarnessWith(t, func(c *Config) {
		c.Log = slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			return buf.Write(p)
		}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	h.connect()
	h.grant()
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceActive})
	eventually(t, "the capture runs", func() bool { _, n := h.sink.counts(); return n == 1 })

	tries := func() int { return len(h.auth.attempts()) - 1 } // without source_connected
	h.auth.setEventErr(onlySongs(&controlclient.APIError{Status: 400, Code: "validation_failed"}))
	h.song("SecretTitle", "SecretArtist")
	eventually(t, "first try refused", func() bool { return tries() == 1 })
	h.clk.set(time.Second)
	eventually(t, "the refused song dropped", func() bool { return tries() == 2 && h.m.events.pending() == 0 })
	if with, without := h.auth.attempts()[1].ev.Track, h.auth.attempts()[2].ev.Track; with.TrackID == (common.Id{}) || without.TrackID != (common.Id{}) {
		t.Fatal("want a try with a trackId and one without")
	}
	h.clk.set(2 * time.Second)
	h.song("SecretTitle2", "SecretArtist")
	eventually(t, "the next song tried", func() bool { return tries() == 3 })
	h.clk.set(3 * time.Second)
	eventually(t, "the next song dropped", func() bool { return tries() == 4 && h.m.events.pending() == 0 })
	if started, running := h.sink.counts(); started != 1 || running != 1 {
		t.Fatalf("the refused song touched the capture: %d started, %d running", started, running)
	}

	h.auth.setEventErr(onlySongs(errors.New("down")))
	h.clk.set(4 * time.Second)
	h.song("SecretTitle3", "")
	eventually(t, "first try", func() bool { return tries() == 5 })
	h.clk.set(5 * time.Second)
	eventually(t, "retried after 1 s", func() bool { return tries() == 6 })
	h.clk.set(6 * time.Second)
	h.waitQueued("SecretTitle3")
	h.clk.set(7 * time.Second)
	eventually(t, "retried after 2 s more", func() bool { return tries() == 7 })
	if at := h.auth.attempts()[7].ev.DetectedAgo; at < 2900*time.Millisecond {
		t.Errorf("the third try came %s after the change, before its pause ended", at)
	}

	mu.Lock()
	defer mu.Unlock()
	if s := buf.String(); strings.Contains(s, "Secret") || !strings.Contains(s, "bluetooth_track_changed") {
		t.Errorf("the log names the song, or not the event:\n%s", s)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Verifies: IR-PLAY-003 (a song sent with an old incarnation goes out again
// at once with the one the server names).
func TestSongRebound(t *testing.T) {
	h := newCapHarness(t)
	cur := 4
	h.auth.setEventErr(func(_ int, ev controlclient.SessionEvent) error {
		if ev.Track != nil && cur > 0 {
			err := &controlclient.APIError{Status: 409, Code: controlclient.CodeStaleIncarnation, CurrentIncarnation: ptr(cur)}
			cur = 0
			return err
		}
		return nil
	})
	h.connect()
	h.song("One", "")
	h.waitTold("source_connected [One/]")
	if b := h.auth.delivered()[1].binding; b.Incarnation != 4 {
		t.Fatalf("sent again with incarnation %d", b.Incarnation)
	}
}

// Verifies: FR-PLAY-007, IR-PLAY-003 (the text is valid, trimmed, without
// control characters and cut to the contract's limit in characters).
func TestCleanTrack(t *testing.T) {
	const limit = clientapi.RuleSessionEventTrackTitleMaxLength
	long := strings.Repeat("ü", limit)
	for _, c := range []struct{ name, in, want string }{
		{"plain", "Für Elise", "Für Elise"},
		{"empty", "", ""},
		{"only space and controls", " \t\x00\u0085\n", ""},
		{"controls and margins", " a\x07b\n c\u009f\u00a0", "ab c"},
		{"invalid UTF-8", "a\xff\xfeb", "a\uFFFDb"},
		{"joined emoji", "👩\u200d🎤", "👩\u200d🎤"},
		{"at the limit", long, long},
		{"over the limit", long + "x", long},
		{"four-byte characters", strings.Repeat("🎵", limit+1), strings.Repeat("🎵", limit)},
		{"cut after a space", strings.Repeat("a", limit-1) + " b", strings.Repeat("a", limit-1)},
		{"margins do not count", "  " + long + " ", long},
	} {
		if got := cleanTrack(bluetooth.Track{Title: c.in, Artist: c.in}); got != (controlclient.Track{Title: c.want, Artist: c.want}) {
			t.Errorf("%s: %q by %q, want %q", c.name, got.Title, got.Artist, c.want)
		}
	}
}
