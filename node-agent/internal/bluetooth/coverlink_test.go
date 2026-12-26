package bluetooth

import (
	"context"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// coverLog is a CoverLink that records its calls; open says whether the
// cover connection is open, as the real client does.
type coverLog struct {
	mu    sync.Mutex
	calls []string
	open  func(bool)
}

func (l *coverLog) PhoneConnected(a net.HardwareAddr, open func(bool)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls, l.open = append(l.calls, "up "+a.String()), open
}

func (l *coverLog) PhoneGone() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, "gone")
}

func (l *coverLog) seen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

func (l *coverLog) report(open bool) {
	l.mu.Lock()
	f := l.open
	l.mu.Unlock()
	f(open)
}

var upCall = "up " + strings.ToLower(peerAddr)

// applied waits until the controller took every signal emitted so far.
func applied(t *testing.T, c *Controller, f *fakeBus) {
	t.Helper()
	// A marker behind them: a property nothing reacts to.
	mark := time.Now().String()
	f.emit(propsChanged(DefaultAdapter, adapterIface, "Mark", mark))
	waitFor(t, "the signals", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.objs.strProp(DefaultAdapter, adapterIface, "Mark") == mark
	})
}

// Verifies: FR-AUDIO-023, FR-AUDIO-002 (the cover client hears of the phone
// this session accepted once it is connected and paired, not at the bond
// alone, without a player or audio; a disconnect, the next connect and Stop
// follow; no other device is told of).
func TestCoverLinkFollowsPhone(t *testing.T) {
	f := newFakeBus(t)
	l := &coverLog{}
	c, ev := startedWith(t, f, Options{Timing: fastTiming(), Covers: l})
	f.addDevice(otherPath, true) // connected and paired, but nobody accepted it
	f.emit(propsChanged(otherPath, deviceIface, "Address", "AA:BB:CC:DD:EE:FF"))
	f.addDevice(peerPath, false)
	f.emit(propsChanged(peerPath, deviceIface, "Address", peerAddr))
	applied(t, c, f)
	res := confirm(f, peerPath, 1)
	if err := c.Answer(expectEvent(t, ev, PairingRequested).Attempt.ID, true); err != nil {
		t.Fatal(err)
	}
	if e := result(t, res); e != nil {
		t.Fatal(e)
	}
	for _, s := range []struct {
		name  string
		sigs  []*dbus.Signal
		calls []string
	}{
		{"bonded, not yet paired", []*dbus.Signal{propsChanged(peerPath, deviceIface, "Bonded", true)}, nil},
		{"paired", []*dbus.Signal{propsChanged(peerPath, deviceIface, "Paired", true)}, []string{upCall}},
		{"the transport comes and goes", []*dbus.Signal{
			transportUp(peerPath+"/fd0", "idle"), ifacesRemoved(peerPath+"/fd0", transportIface),
		}, []string{upCall}},
		{"disconnected", []*dbus.Signal{propsChanged(peerPath, deviceIface, "Connected", false)}, []string{upCall, "gone"}},
		{"back", []*dbus.Signal{propsChanged(peerPath, deviceIface, "Connected", true)}, []string{upCall, "gone", upCall}},
	} {
		f.emit(s.sigs...)
		applied(t, c, f)
		if got := l.seen(); !slices.Equal(got, s.calls) {
			t.Fatalf("%s: calls %q, want %q", s.name, got, s.calls)
		}
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if got, want := l.seen(), []string{upCall, "gone", upCall, "gone"}; !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
}

// bare is a phone whose song "Bare" has no cover handle, with the controls'
// profile calls recorded; the cover connection is not open yet.
type bare struct {
	*phone
	l     *coverLog
	log   *syncBuffer
	calls chan string
}

// refreshTiming: the wait is short, the hold long enough for a loaded host.
func refreshTiming() Timing {
	tm := fastTiming()
	tm.CoverWait, tm.CoverReturn, tm.CoverSettle = 50*time.Millisecond, 30*time.Second, 20*time.Millisecond
	return tm
}

func barePhone(t *testing.T, tm Timing) *bare {
	t.Helper()
	b := &bare{l: &coverLog{}, log: &syncBuffer{}, calls: make(chan string, 32)}
	f := newFakeBus(t)
	b.phone = playingPhoneWith(t, f, Options{Timing: tm, Covers: b.l, Log: slog.New(slog.NewTextHandler(b.log, nil))})
	f.profile = func(_ context.Context, member, uuid string) error {
		if uuid != avrcpTarget {
			t.Errorf("%s of %s", member, uuid)
		}
		b.calls <- member
		return nil
	}
	f.emit(trackSet(player0, "Title", "Bare"))
	expectEvent(t, b.ev, TrackChanged)
	return b
}

func (b *bare) profileCall(t *testing.T, member string) {
	t.Helper()
	select {
	case got := <-b.calls:
		if got != member {
			t.Fatalf("called %s, want %s", got, member)
		}
	case <-time.After(eventWait):
		t.Fatalf("%s not called", member)
	}
}

// noRefresh drops the connects of the refresh before: a loaded host may see
// the player gone before the first connect counts, and tries another. A new
// refresh starts with a disconnect.
func (b *bare) noRefresh(t *testing.T) {
	t.Helper()
	quiet := time.After(150 * time.Millisecond)
	for {
		select {
		case got := <-b.calls:
			if got != "ConnectProfile" {
				t.Fatalf("%s called", got)
			}
		case <-quiet:
			return
		}
	}
}

// refreshing opens the cover connection and waits for both calls.
func (b *bare) refreshing(t *testing.T) {
	t.Helper()
	b.l.report(true)
	b.profileCall(t, "DisconnectProfile")
	b.profileCall(t, "ConnectProfile")
}

// playerGoes and playerReturns are what BlueZ reports while the profile is
// taken down and up.
func (b *bare) playerGoes() {
	b.f.emit(ifacesRemoved(player0, mediaPlayerIface), propsChanged(peerPath, mediaControlIface, "Player", dbus.ObjectPath("")))
}

func (b *bare) playerReturns(kv ...any) {
	b.f.emit(playerAdded(player0, peerPath), playerNamed(player0), trackSet(player0),
		status(player0, "stopped"), status(player0, "playing"), trackSet(player0, kv...))
}

func (b *bare) ended(t *testing.T) {
	t.Helper()
	waitFor(t, "the end of the refresh", func() bool {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		return b.c.run.refresh == nil
	})
}

// Verifies: FR-PLAY-007, FR-AUDIO-023 (a song that stays without a handle
// has the controls reconnected after the wait; the reported song and state
// stay, and the handle then comes as one change of the same song; once per
// connection of the phone, again after a reconnect).
func TestCoverRefreshBringsHandle(t *testing.T) {
	tm := refreshTiming()
	tm.CoverWait = 300 * time.Millisecond
	b := barePhone(t, tm)
	counts := func() []uint64 {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		return []uint64{b.c.run.songs, b.c.run.paused, b.c.run.played}
	}
	before := counts()
	from := time.Now()
	b.refreshing(t)
	if d := time.Since(from); d < tm.CoverWait {
		t.Fatalf("after %v", d)
	}
	b.playerGoes()
	applied(t, b.c, b.f)
	expectNoEvent(t, b.ev, 20*time.Millisecond)
	b.playerReturns("Title", "Bare", "ImgHandle", "0000009")
	e := expectEvent(t, b.ev, TrackChanged)
	if e.Track.ImgHandle != "0000009" || !e.Track.SameSong(Track{Title: "Bare"}) {
		t.Fatalf("handle %q", e.Track.ImgHandle)
	}
	b.ended(t)
	expectNoEvent(t, b.ev, 50*time.Millisecond)
	if got := b.l.seen(); len(got) != 1 {
		t.Fatalf("cover client calls %q", got)
	}
	if after := counts(); !slices.Equal(after, before) {
		t.Fatalf("songs, paused, played %v, before %v", after, before)
	}

	b.f.emit(trackSet(player0, "Title", "Two"))
	expectEvent(t, b.ev, TrackChanged)
	time.Sleep(tm.CoverWait)
	b.noRefresh(t)

	b.f.emit(propsChanged(peerPath, deviceIface, "Connected", false))
	expectEvent(t, b.ev, SourceDisconnected)
	b.f.emit(propsChanged(peerPath, deviceIface, "Connected", true))
	expectEvent(t, b.ev, SourceConnected)
	b.l.report(true)
	b.profileCall(t, "DisconnectProfile")
	if n := strings.Count(b.log.String(), "no cover"); n != 2 || strings.Contains(b.log.String(), "did not come back") {
		t.Fatalf("log: %s", b.log.String())
	}
}

// Verifies: FR-AUDIO-023 (the controls stay up while the song has a handle,
// no title, or the cover connection is not or no longer open).
func TestCoverRefreshNotNeeded(t *testing.T) {
	for _, s := range []struct {
		name string
		wait time.Duration // of the refresh
		set  func(b *bare)
	}{
		{"no cover connection", 20 * time.Millisecond, func(*bare) {}},
		{"a handle", 20 * time.Millisecond, func(b *bare) {
			b.f.emit(trackSet(player0, "Title", "Bare", "ImgHandle", "1"))
			expectEvent(t, b.ev, TrackChanged)
			b.l.report(true)
		}},
		{"no title", 20 * time.Millisecond, func(b *bare) {
			b.f.emit(trackSet(player0))
			expectEvent(t, b.ev, TrackChanged)
			b.l.report(true)
		}},
		// A wait no loaded host passes between the two reports.
		{"the connection closed again", time.Second, func(b *bare) {
			b.l.report(true)
			b.l.report(false)
			time.Sleep(time.Second)
		}},
	} {
		t.Run(s.name, func(t *testing.T) {
			tm := refreshTiming()
			tm.CoverWait = s.wait
			b := barePhone(t, tm)
			s.set(b)
			b.noRefresh(t)
		})
	}
}

// Verifies: FR-AUDIO-023 (no refresh while a command waits for the phone; it
// follows the command's end).
func TestCoverRefreshWaitsForCommand(t *testing.T) {
	b := barePhone(t, refreshTiming())
	res := b.control(context.Background(), ActionPause)
	b.wasSent(t, "Pause")
	b.l.report(true)
	b.noRefresh(t)
	b.f.emit(status(player0, "paused"))
	answered(t, res, nil)
	b.profileCall(t, "DisconnectProfile")
}

// Verifies: FR-AUDIO-023 (a command during the refresh is sent once the
// player is back, and the phone confirms it).
func TestCommandDuringCoverRefresh(t *testing.T) {
	b := barePhone(t, refreshTiming())
	b.refreshing(t)
	b.playerGoes()
	applied(t, b.c, b.f)
	res := b.control(context.Background(), ActionPause)
	unanswered(t, res)
	if len(b.sent) != 0 {
		t.Fatal("sent without a player")
	}
	b.playerReturns("Title", "Bare")
	b.wasSent(t, "Pause")
	b.f.emit(status(player0, "paused"))
	answered(t, res, nil)
}

// Verifies: FR-AUDIO-023 (the connect follows the disconnect although BlueZ
// or a lost source came in between, and is tried again when it fails; only
// Stop, which removes the phone, and the phone's disconnect drop it).
func TestCoverRefreshConnects(t *testing.T) {
	for _, s := range []struct {
		name       string
		during     func(b *bare) // while DisconnectProfile runs
		disconnect error
		failures   int // of ConnectProfile
		connects   int
	}{
		{"a failed disconnect", func(*bare) {}, context.DeadlineExceeded, 0, 1},
		{"a refused disconnect", func(*bare) {}, dbusErr("org.bluez.Error.NotConnected"), 0, 1},
		{"failing connects", func(*bare) {}, nil, 2, 3},
		{"the source lost", func(b *bare) {
			b.f.emit(ifacesRemoved(peerPath+"/fd0", transportIface))
			expectEvent(t, b.ev, SourceDisconnected)
		}, nil, 0, 1},
		{"the phone disconnected", func(b *bare) {
			b.f.emit(propsChanged(peerPath, deviceIface, "Connected", false))
			expectEvent(t, b.ev, SourceDisconnected)
		}, nil, 0, 0},
		{"stop", func(b *bare) {
			go func() { _ = b.c.Stop() }()
			waitFor(t, "Stop", b.stopping)
		}, nil, 0, 0},
	} {
		t.Run(s.name, func(t *testing.T) {
			tm := refreshTiming()
			tm.CoverSettle = time.Millisecond
			b := barePhone(t, tm)
			release := make(chan struct{})
			connects := make(chan struct{}, 32)
			n := 0
			b.f.profile = func(_ context.Context, member, _ string) error {
				if member == "DisconnectProfile" {
					b.calls <- member
					<-release
					return s.disconnect
				}
				connects <- struct{}{}
				if n++; n <= s.failures {
					return dbusErr("org.bluez.Error.InProgress")
				}
				return nil
			}
			b.l.report(true)
			b.profileCall(t, "DisconnectProfile")
			s.during(b)
			close(release)
			waitFor(t, "the connects", func() bool { return len(connects) >= s.connects })
			time.Sleep(50 * time.Millisecond)
			if len(connects) != s.connects {
				t.Fatalf("%d connects, want %d", len(connects), s.connects)
			}
			if err := b.c.Stop(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func (b *bare) stopping() bool {
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	return b.c.run == nil || b.c.run.ctx.Err() != nil
}

// Verifies: FR-AUDIO-023 (a player that does not come back is reported gone
// after the time limit, as without a refresh, with one log line).
func TestCoverRefreshPlayerLost(t *testing.T) {
	tm := refreshTiming()
	tm.CoverReturn = 500 * time.Millisecond
	b := barePhone(t, tm)
	from := time.Now() // before the hold begins
	b.refreshing(t)
	b.playerGoes()
	expectEvent(t, b.ev, TrackChanged)
	expectPlayback(t, b.ev, Playing, false)
	if d := time.Since(from); d < tm.CoverReturn {
		t.Fatalf("reported after %v", d)
	}
	waitFor(t, "the log", func() bool { return strings.Count(b.log.String(), "did not come back") == 1 })
	answered(t, b.control(context.Background(), ActionPause), ErrNoPlayer)
	if s := b.log.String(); strings.Contains(s, "Bare") || strings.Contains(s, "11:22") || strings.Contains(s, "11_22") {
		t.Fatalf("log: %s", s)
	}
}

// Verifies: FR-AUDIO-023 (a profile call BlueZ does not answer holds no
// command back beyond the hold on the reported state; Stop ends the call and
// waits for it).
func TestCoverRefreshUnansweredCall(t *testing.T) {
	for _, s := range []struct {
		hang string
		ret  time.Duration // of the hold
	}{
		{"DisconnectProfile", 200 * time.Millisecond}, // the hold ends at its limit
		{"ConnectProfile", 30 * time.Second},          // the player returns meanwhile
	} {
		t.Run(s.hang, func(t *testing.T) {
			tm := refreshTiming()
			tm.CoverReturn, tm.CallTimeout = s.ret, time.Minute
			b := barePhone(t, tm)
			var ended atomic.Bool
			b.f.profile = func(ctx context.Context, member, _ string) error {
				b.calls <- member
				if member != s.hang {
					return nil
				}
				<-ctx.Done()
				time.Sleep(50 * time.Millisecond)
				ended.Store(true)
				return ctx.Err()
			}
			b.l.report(true)
			b.profileCall(t, "DisconnectProfile")
			if s.hang == "ConnectProfile" {
				b.profileCall(t, "ConnectProfile")
				b.playerGoes()
				b.playerReturns("Title", "Bare", "ImgHandle", "7")
			}
			b.ended(t)
			res := b.control(context.Background(), ActionNext)
			b.wasSent(t, "Next")
			b.f.emit(trackSet(player0, "Title", "Two"))
			answered(t, res, nil)
			if err := b.c.Stop(); err != nil {
				t.Fatal(err)
			}
			if !ended.Load() {
				t.Fatal("Stop did not wait for the call")
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (connects that keep failing go on after the quick
// ones until the player is back, by a connect or by itself; a command
// meanwhile finds no player at once, and Stop ends a long pause).
func TestCoverRefreshKeepsTrying(t *testing.T) {
	for _, s := range []struct {
		name  string
		retry time.Duration
		tries int // failed connects before the end
		end   string
	}{
		{"a connect works at last", time.Millisecond, connectTries + 3, "connect"},
		{"the player returns by itself", time.Millisecond, connectTries + 3, "player"},
		{"stop in a long pause", time.Hour, connectTries, "stop"},
	} {
		t.Run(s.name, func(t *testing.T) {
			tm := refreshTiming()
			tm.CoverReturn, tm.CoverSettle, tm.CoverRetry = 100*time.Millisecond, time.Millisecond, s.retry
			b := barePhone(t, tm)
			var works atomic.Bool
			var connects atomic.Int32
			b.f.profile = func(_ context.Context, member, _ string) error {
				if member == "DisconnectProfile" {
					b.playerGoes()
					return nil
				}
				connects.Add(1)
				if !works.Load() {
					return dbusErr("org.bluez.Error.InProgress")
				}
				b.playerReturns("Title", "Bare")
				return nil
			}
			b.l.report(true)
			expectEvent(t, b.ev, TrackChanged)
			expectPlayback(t, b.ev, Playing, false)
			waitFor(t, "the connects", func() bool { return int(connects.Load()) >= s.tries })
			answered(t, b.control(context.Background(), ActionPause), ErrNoPlayer)
			switch s.end {
			case "stop":
				done := make(chan error, 1)
				go func() { done <- b.c.Stop() }()
				answered(t, done, nil)
				return
			case "connect":
				works.Store(true)
			case "player":
				b.playerReturns("Title", "Bare")
			}
			waitFor(t, "the player", func() bool {
				b.c.mu.Lock()
				defer b.c.mu.Unlock()
				return b.c.run.playback.HasPlayer && b.c.run.track.Title == "Bare"
			})
			time.Sleep(50 * time.Millisecond) // a try under way ends
			n := connects.Load()
			time.Sleep(100 * time.Millisecond)
			if got := connects.Load(); got != n {
				t.Fatalf("%d connects after the player was back", got-n)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (the pace of the connects: quick ones first, then
// after 5 s, 15 s and every minute).
func TestConnectDelay(t *testing.T) {
	tm := Timing{}.withDefaults()
	for _, s := range []struct {
		try  int
		want time.Duration
	}{
		{1, 500 * time.Millisecond}, {4, 500 * time.Millisecond}, {5, 5 * time.Second},
		{6, 15 * time.Second}, {7, time.Minute}, {100, time.Minute},
	} {
		if got := tm.connectDelay(s.try); got != s.want {
			t.Errorf("after try %d: %v, want %v", s.try, got, s.want)
		}
	}
}

// Verifies: FR-PLAY-007 (the wait for a refresh belongs to one song: another
// one without a handle starts it again).
func TestCoverWaitRestartsWithSong(t *testing.T) {
	tm := refreshTiming()
	tm.CoverWait = time.Second
	b := barePhone(t, tm)
	b.l.report(true)
	time.Sleep(tm.CoverWait / 4)
	from := time.Now()
	b.f.emit(trackSet(player0, "Title", "Two"))
	expectEvent(t, b.ev, TrackChanged)
	b.profileCall(t, "DisconnectProfile")
	if d := time.Since(from); d < tm.CoverWait {
		t.Fatalf("%v after the other song", d)
	}
}

// Verifies: FR-AUDIO-023, FR-PLAY-007 (while the state is held, another song
// is reported at once, and a pause of the phone when the hold ends).
func TestSongAndPauseDuringCoverRefresh(t *testing.T) {
	b := barePhone(t, refreshTiming())
	b.refreshing(t)
	// The player has not gone yet, so the hold goes on.
	b.f.emit(trackSet(player0, "Title", "Other"), status(player0, "paused"))
	if e := expectEvent(t, b.ev, TrackChanged); e.Track.Title != "Other" {
		t.Fatal("not the other song")
	}
	applied(t, b.c, b.f)
	expectNoEvent(t, b.ev, 20*time.Millisecond)
	b.playerGoes()
	b.f.emit(playerAdded(player0, peerPath), playerNamed(player0), trackSet(player0, "Title", "Other"))
	expectPlayback(t, b.ev, Paused, true)
	b.ended(t)
}
