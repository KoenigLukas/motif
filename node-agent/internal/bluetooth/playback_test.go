package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// The player, its Status values and the delays between a command and what
// the phone reports are those of the contact test of 2026-12-23
// (docs/research); the fake reports when a test says so.

func status(path dbus.ObjectPath, s string) *dbus.Signal {
	return propsChanged(path, mediaPlayerIface, "Status", s)
}

func transportState(s string) *dbus.Signal {
	return propsChanged(peerPath+"/fd0", transportIface, "State", s)
}

func transportUp(path dbus.ObjectPath, state string) *dbus.Signal {
	return ifacesAdded(path, transportIface, map[string]dbus.Variant{
		"Device": dbus.MakeVariant(peerPath), "UUID": dbus.MakeVariant(a2dpSink), "State": dbus.MakeVariant(state),
	})
}

// phone is a connected phone with a player that plays "One".
type phone struct {
	f    *fakeBus
	c    *Controller
	ev   <-chan Event
	sent chan string // the MediaPlayer1 members called, in order
}

func playingPhone(t *testing.T, opts Options) *phone {
	t.Helper()
	opts.Timing = fastTiming()
	return playingPhoneWith(t, newFakeBus(t), opts)
}

func playingPhoneWith(t *testing.T, f *fakeBus, opts Options) *phone {
	t.Helper()
	c, ev := startedWith(t, f, opts)
	bondPeer(t, f, c, ev)
	p := &phone{f: f, c: c, ev: ev, sent: make(chan string, 16)}
	f.player = func(_ context.Context, member string) error {
		p.sent <- member
		return nil
	}
	f.emit(propsChanged(peerPath, deviceIface, "Address", peerAddr),
		playerAdded(player0, peerPath), status(player0, "playing"), playerNamed(player0),
		trackSet(player0, "Title", "One", "ImgHandle", "0000001"), transportUp(peerPath+"/fd0", "active"))
	for _, k := range []EventKind{SourceConnected, SourceActive, TrackChanged, PlaybackChanged} {
		expectEvent(t, ev, k)
	}
	return p
}

// control runs a command in its own goroutine.
func (p *phone) control(ctx context.Context, a Action) <-chan error {
	res := make(chan error, 1)
	go func() { res <- p.c.Control(ctx, a) }()
	return res
}

func (p *phone) wasSent(t *testing.T, member string) {
	t.Helper()
	select {
	case got := <-p.sent:
		if got != member {
			t.Fatalf("sent %s, want %s", got, member)
		}
	case <-time.After(eventWait):
		t.Fatalf("%s not sent", member)
	}
}

func answered(t *testing.T, res <-chan error, want error) {
	t.Helper()
	select {
	case err := <-res:
		if !errors.Is(err, want) {
			t.Fatalf("Control: %v, want %v", err, want)
		}
	case <-time.After(eventWait):
		t.Fatal("Control did not return")
	}
}

func unanswered(t *testing.T, res <-chan error) {
	t.Helper()
	select {
	case err := <-res:
		t.Fatalf("Control returned %v without the phone's confirmation", err)
	case <-time.After(30 * time.Millisecond):
	}
}

func expectPlayback(t *testing.T, ev <-chan Event, state PlaybackState, hasPlayer bool) {
	t.Helper()
	e := expectEvent(t, ev, PlaybackChanged)
	if e.Playback != (Playback{State: state, HasPlayer: hasPlayer}) || e.At.IsZero() {
		t.Fatalf("playback %+v, want %s, player %v", e.Playback, state, hasPlayer)
	}
	want := 0
	if hasPlayer {
		want = 4
	}
	if got := e.Playback.Controls(); got == nil || len(got) != want {
		t.Fatalf("controls %v, want %d", got, want)
	}
}

// Verifies: FR-AUDIO-023 (the state is what the named player of the phone
// reports, else the transport's; each change is told once as a whole).
func TestPlaybackFollowsPhone(t *testing.T) {
	p := playingPhone(t, Options{})
	for _, s := range []struct {
		name   string
		sigs   []*dbus.Signal
		state  PlaybackState // "": no event
		player bool
	}{
		{"pause on the phone", []*dbus.Signal{status(player0, "paused")}, Paused, true},
		{"the transport goes idle later", []*dbus.Signal{transportState("idle")}, "", false},
		{"resume on the phone", []*dbus.Signal{status(player0, "playing")}, Playing, true},
		{"seeking forward", []*dbus.Signal{status(player0, "forward-seek")}, "", false},
		{"stopped", []*dbus.Signal{status(player0, "stopped")}, Paused, true},
		{"seeking back", []*dbus.Signal{status(player0, "reverse-seek")}, Playing, true},
		{"error", []*dbus.Signal{status(player0, "error")}, Paused, true},
		{"a foreign player", []*dbus.Signal{playerAdded(otherPath+"/player0", otherPath), status(otherPath+"/player0", "playing")}, "", false},
		{"a second player nobody named", []*dbus.Signal{playerAdded(player1, peerPath), status(player1, "playing")}, "", false},
		{"the player is replaced", []*dbus.Signal{playerNamed(player1)}, Playing, true},
		{"the old one has no say", []*dbus.Signal{status(player0, "paused")}, "", false},
		{"a foreign player named", []*dbus.Signal{playerNamed(otherPath + "/player0")}, Paused, false},
		{"no player, audio flows", []*dbus.Signal{transportState("active")}, Playing, false},
		{"pending is no change", []*dbus.Signal{transportState("pending")}, "", false},
		{"connected but not playing", []*dbus.Signal{transportState("idle")}, Paused, false},
	} {
		t.Run(s.name, func(t *testing.T) {
			p.f.emit(s.sigs...)
			for {
				if s.state == "" {
					select {
					case e := <-p.ev:
						if e.Kind == PlaybackChanged {
							t.Fatalf("unexpected state %+v", e.Playback)
						}
						continue
					case <-time.After(20 * time.Millisecond):
						return
					}
				}
				// Other events of the same signals are not this table's.
				if e := nextEvent(t, p.ev); e.Kind == PlaybackChanged {
					if e.Playback != (Playback{State: s.state, HasPlayer: s.player}) {
						t.Fatalf("playback %+v", e.Playback)
					}
					return
				}
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a lost source forgets the state without an event;
// after the reconnect it is told again).
func TestPlaybackSentAgainAfterReconnect(t *testing.T) {
	p := playingPhone(t, Options{})
	p.f.emit(status(player0, "paused"))
	expectPlayback(t, p.ev, Paused, true)
	p.f.emit(ifacesRemoved(peerPath+"/fd0", transportIface))
	expectEvent(t, p.ev, SourceDisconnected)
	expectNoEvent(t, p.ev, 20*time.Millisecond)
	p.f.emit(transportUp(peerPath+"/fd1", "idle"))
	expectEvent(t, p.ev, SourceConnected)
	expectEvent(t, p.ev, TrackChanged)
	expectPlayback(t, p.ev, Paused, true)
}

// Verifies: FR-PLAY-007 (a cover handle that changes alone is told as the
// same song; a handle that is no short number is left out).
func TestTrackCoverHandle(t *testing.T) {
	p := playingPhone(t, Options{})
	for _, s := range []struct{ name, handle, want string }{
		{"another handle", "0000002", "0000002"},
		{"not digits", "1/../x", ""},
		{"the longest", strings.Repeat("9", 16), strings.Repeat("9", 16)},
		{"too long", strings.Repeat("9", 17), ""},
	} {
		t.Run(s.name, func(t *testing.T) {
			p.f.emit(trackSet(player0, "Title", "One", "ImgHandle", s.handle))
			e := expectEvent(t, p.ev, TrackChanged)
			if e.Track.ImgHandle != s.want || !e.Track.SameSong(Track{Title: "One"}) {
				t.Fatalf("handle %q, want %q of the same song", e.Track.ImgHandle, s.want)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (pause and resume answer once the phone reports the
// new state, and at once without sending when it already has it).
func TestControlPauseAndResume(t *testing.T) {
	p := playingPhone(t, Options{})
	ctx := context.Background()
	answered(t, p.control(ctx, ActionResume), nil)

	res := p.control(ctx, ActionPause)
	p.wasSent(t, "Pause")
	unanswered(t, res)
	p.f.emit(status(player0, "paused"))
	answered(t, res, nil)
	answered(t, p.control(ctx, ActionPause), nil)

	res = p.control(ctx, ActionResume)
	p.wasSent(t, "Play")
	unanswered(t, res)
	p.f.emit(status(player0, "playing"))
	answered(t, res, nil)
	if len(p.sent) != 0 {
		t.Fatalf("%d commands too many", len(p.sent))
	}
}

// Verifies: FR-AUDIO-023 (next is confirmed by another song, not by the
// empty track or a handle that only goes; one song confirms every next sent
// before it).
func TestControlNext(t *testing.T) {
	p := playingPhone(t, Options{})
	ctx := context.Background()
	var all []<-chan error
	for range 5 {
		all = append(all, p.control(ctx, ActionNext))
		p.wasSent(t, "Next")
	}
	p.f.emit(trackSet(player0), trackSet(player0, "Title", "One"))
	unanswered(t, all[0])
	p.f.emit(trackSet(player0, "Title", "Two"), trackSet(player0, "Title", "Three"))
	for _, res := range all {
		answered(t, res, nil)
	}
	for _, kv := range [][]any{{"Title", "Three", "Artist", "A"}, {"Title", "Three", "Artist", "A", "ImgHandle", "1"}} {
		p.f.emit(trackSet(player0, kv...))
	}
	// Applied before the next command: the last Track is told.
	waitFor(t, "the last Track", func() bool {
		p.c.mu.Lock()
		defer p.c.mu.Unlock()
		return p.c.run.track == (Track{Title: "Three", Artist: "A", ImgHandle: "1"})
	})
	res := p.control(ctx, ActionNext)
	p.wasSent(t, "Next")
	unanswered(t, res)
	p.f.emit(trackSet(player0, "Title", "Three", "Artist", "A", "ImgHandle", "2"))
	answered(t, res, nil)
}

// Verifies: FR-AUDIO-023 (previous answers when it was sent: the phone may
// report nothing).
func TestControlPreviousWithoutReport(t *testing.T) {
	p := playingPhone(t, Options{})
	answered(t, p.control(context.Background(), ActionPrevious), nil)
	p.wasSent(t, "Previous")
}

// Verifies: FR-AUDIO-023 (a command the phone does not confirm in time, or
// that BlueZ refuses, ends with its error and is sent once).
func TestControlNotConfirmed(t *testing.T) {
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	for _, s := range []struct {
		name   string
		answer func(ctx context.Context) error
		want   error
	}{
		{"no report", func(context.Context) error { return nil }, ErrNoResponse},
		{"BlueZ does not reply", hang, ErrNoResponse},
		{"BlueZ refuses", func(context.Context) error { return dbusErr("org.bluez.Error.NotSupported") }, ErrNoPlayer},
	} {
		t.Run(s.name, func(t *testing.T) {
			p := playingPhone(t, Options{})
			p.f.player = func(ctx context.Context, _ string) error { return s.answer(ctx) }
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			answered(t, p.control(ctx, ActionPause), s.want)
			if n := p.f.called(mediaPlayerIface + "."); n != 1 {
				t.Fatalf("sent %d times", n)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (without a connected phone with a player nothing is
// sent).
func TestControlUnavailable(t *testing.T) {
	for _, s := range []struct {
		name string
		sigs []*dbus.Signal
	}{
		{"disconnected", []*dbus.Signal{ifacesRemoved(peerPath+"/fd0", transportIface)}},
		{"no player", []*dbus.Signal{ifacesRemoved(player0, mediaPlayerIface)}},
		{"only a foreign player", []*dbus.Signal{
			playerAdded(otherPath+"/player0", otherPath), playerNamed(otherPath + "/player0"),
		}},
	} {
		t.Run(s.name, func(t *testing.T) {
			p := playingPhone(t, Options{})
			p.f.emit(s.sigs...)
			nextEvent(t, p.ev) // applied
			for _, a := range []Action{ActionPause, ActionResume, ActionNext, ActionPrevious} {
				answered(t, p.control(context.Background(), a), ErrNoPlayer)
			}
			if n := p.f.called(mediaPlayerIface + "."); n != 0 {
				t.Fatalf("sent %d commands", n)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a phone or session that goes away ends a waiting
// command at once).
func TestControlEndsWithSource(t *testing.T) {
	for _, s := range []struct {
		name string
		end  func(p *phone)
		want error
	}{
		{"disconnect", func(p *phone) { p.f.emit(ifacesRemoved(peerPath+"/fd0", transportIface)) }, ErrSourceGone},
		{"stop", func(p *phone) { _ = p.c.Stop() }, ErrStopped},
	} {
		t.Run(s.name, func(t *testing.T) {
			p := playingPhone(t, Options{})
			res := p.control(context.Background(), ActionNext)
			p.wasSent(t, "Next")
			s.end(p)
			answered(t, res, s.want)
		})
	}
}

// Verifies: FR-AUDIO-023 (commands reach the phone in the order they arrive,
// also while BlueZ is slow to return).
func TestControlOrder(t *testing.T) {
	p := playingPhone(t, Options{})
	release := make(chan struct{})
	p.f.player = func(_ context.Context, member string) error {
		p.sent <- member
		if member == "Pause" {
			<-release
		}
		return nil
	}
	first := p.control(context.Background(), ActionPause)
	p.wasSent(t, "Pause")
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	answered(t, p.control(short, ActionNext), ErrNoResponse) // gave up unsent
	second := p.control(context.Background(), ActionPrevious)
	select {
	case got := <-p.sent:
		t.Fatalf("%s overtook Pause", got)
	case <-time.After(30 * time.Millisecond):
	}
	p.f.emit(status(player0, "paused"))
	close(release)
	answered(t, first, nil)
	answered(t, second, nil)
	p.wasSent(t, "Previous")
}

// Verifies: IR-PLAY-003 (a phone that changes faster than the session
// manager reads takes one place each for song and state).
func TestPlaybackQueueKeepsSongAndState(t *testing.T) {
	q := &eventQueue{wake: make(chan struct{}, 1)} // no reader
	q.push(Event{Kind: SourceConnected})
	for i := range 50 {
		q.pushLatest(Event{Kind: TrackChanged, Track: Track{Title: fmt.Sprint(i)}})
		q.pushLatest(Event{Kind: PlaybackChanged, Playback: Playback{State: Paused}})
	}
	want := []Event{
		{Kind: SourceConnected},
		{Kind: TrackChanged, Track: Track{Title: "49"}},
		{Kind: PlaybackChanged, Playback: Playback{State: Paused}},
	}
	if !slices.Equal(q.items, want) {
		t.Fatalf("%d events queued", len(q.items))
	}
}

// Verifies: FR-AUDIO-023 (a second press that takes back a pause or resume
// the phone has not reported yet is sent, also after its caller gave up, and
// only a new report confirms it).
func TestControlQuickSecondPress(t *testing.T) {
	for _, s := range []struct {
		name          string
		start         string
		first, second Action
		sends         [2]string
		reports       [2]string
		giveUp        bool // the first caller's time runs out
	}{
		{"pause then resume", "playing", ActionPause, ActionResume, [2]string{"Pause", "Play"}, [2]string{"paused", "playing"}, false},
		{"resume then pause", "paused", ActionResume, ActionPause, [2]string{"Play", "Pause"}, [2]string{"playing", "paused"}, false},
		{"after no response", "playing", ActionPause, ActionResume, [2]string{"Pause", "Play"}, [2]string{"paused", "playing"}, true},
	} {
		t.Run(s.name, func(t *testing.T) {
			p := playingPhone(t, Options{})
			if s.start != "playing" {
				p.f.emit(status(player0, s.start))
				expectPlayback(t, p.ev, Paused, true)
			}
			ctx := context.Background()
			if s.giveUp {
				short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				ctx = short
			}
			first := p.control(ctx, s.first)
			p.wasSent(t, s.sends[0])
			if s.giveUp {
				answered(t, first, ErrNoResponse)
			}
			second := p.control(context.Background(), s.second)
			p.wasSent(t, s.sends[1])
			unanswered(t, second)
			p.f.emit(status(player0, s.reports[0]), status(player0, s.reports[1]))
			answered(t, second, nil)
			if !s.giveUp {
				answered(t, first, nil)
			}
			// Both are reported: the state answers again.
			answered(t, p.control(context.Background(), s.second), nil)
			if len(p.sent) != 0 {
				t.Fatalf("%d commands too many", len(p.sent))
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a phone that takes a pause and the resume right
// behind it without reporting either is in the state the second press asked
// for: that one succeeds at its deadline, the first did not happen).
func TestControlSilentPairKeepsState(t *testing.T) {
	for _, s := range []struct {
		name          string
		start         string
		first, second Action
		late          string // reported before the second one's deadline
		want          error
	}{
		{"pause then resume", "playing", ActionPause, ActionResume, "", nil},
		{"resume then pause", "paused", ActionResume, ActionPause, "", nil},
		{"only the pause worked", "playing", ActionPause, ActionResume, "paused", ErrNoResponse},
	} {
		t.Run(s.name, func(t *testing.T) {
			p := playingPhone(t, Options{})
			if s.start != "playing" {
				p.f.emit(status(player0, s.start))
				expectPlayback(t, p.ev, Paused, true)
			}
			short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			first := p.control(short, s.first)
			p.wasSent(t, methods[s.first])
			answered(t, first, ErrNoResponse)
			deadline := 200 * time.Millisecond
			if s.late != "" {
				deadline = 2 * time.Second // the report must come first
			}
			longer, cancelLonger := context.WithTimeout(context.Background(), deadline)
			defer cancelLonger()
			second := p.control(longer, s.second)
			p.wasSent(t, methods[s.second])
			unanswered(t, second)
			if s.late != "" {
				p.f.emit(status(player0, s.late))
			}
			answered(t, second, s.want)
		})
	}
}

// Verifies: FR-AUDIO-023 (an unconfirmed command counts only for a while,
// and one BlueZ refused not at all).
func TestControlUnconfirmedExpires(t *testing.T) {
	for _, s := range []struct {
		name    string
		pending time.Duration
		refuse  error
		want    error // of the pause
	}{
		{"expired", time.Millisecond, nil, ErrNoResponse},
		{"refused", time.Minute, dbusErr("org.bluez.Error.Failed"), ErrNoPlayer},
	} {
		t.Run(s.name, func(t *testing.T) {
			tm := fastTiming()
			tm.CommandPending = s.pending
			f := newFakeBus(t)
			p := playingPhoneWith(t, f, Options{Timing: tm})
			f.player = func(context.Context, string) error { return s.refuse }
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			answered(t, p.control(ctx, ActionPause), s.want)
			answered(t, p.control(context.Background(), ActionResume), nil)
			if n := f.called(mediaPlayerIface + "."); n != 1 {
				t.Fatalf("sent %d times", n)
			}
		})
	}
}
