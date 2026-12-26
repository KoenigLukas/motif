package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// The playback state of the phone and the commands to its player
// (FR-AUDIO-023, ADR 0125). Only what the phone reports changes the state;
// a command is confirmed by it and never sets it.

// PlaybackState is the phone's state, the values of the Client API's
// playback.state.
type PlaybackState string

// The states.
const (
	Playing PlaybackState = "playing"
	Paused  PlaybackState = "paused"
)

// Action is a command for the phone's player, the values of the Node API's
// BluetoothControl.
type Action string

// The commands.
const (
	ActionPause    Action = "pause"
	ActionResume   Action = "resume"
	ActionNext     Action = "next"
	ActionPrevious Action = "previous"
)

// methods are the MediaPlayer1 members of the commands.
var methods = map[Action]string{
	ActionPause: "Pause", ActionResume: "Play", ActionNext: "Next", ActionPrevious: "Previous",
}

// Playback is the whole playback state of the connected phone.
type Playback struct {
	State PlaybackState
	// HasPlayer: the phone offers a media player, which takes all four
	// commands.
	HasPlayer bool
}

// Controls are the commands the phone takes now; empty, not nil, without a
// player.
func (p Playback) Controls() []Action {
	if !p.HasPlayer {
		return []Action{}
	}
	return []Action{ActionPause, ActionResume, ActionNext, ActionPrevious}
}

// Errors of Control.
var (
	// ErrNoPlayer: no phone is connected, it offers no player, or BlueZ
	// refused the command. The phone got nothing (409
	// control_unavailable).
	ErrNoPlayer = errors.New("bluetooth: no player takes the command")
	// ErrNoResponse: the phone did not confirm before ctx's deadline (504
	// phone_no_response). The command is not sent again.
	ErrNoResponse = errors.New("bluetooth: the phone did not confirm the command")
	// ErrSourceGone: the phone disconnected while the command waited for
	// its confirmation.
	ErrSourceGone = errors.New("bluetooth: the phone disconnected")
)

// playbackLocked reports the phone's state when it changed. It runs after
// sourceLocked; a disconnect forgets the state without an event, so it is
// reported again after a reconnect. While the controls are reconnected for a
// cover (coverlink.go) the reported state stays. The caller holds c.mu.
func (c *Controller) playbackLocked(r *run, now time.Time) {
	if !r.srcUp {
		r.playback = Playback{}
		return
	}
	if r.refresh != nil {
		return
	}
	p := Playback{State: Paused}
	if player := c.objs.playerOf(r.device); player != "" {
		p.HasPlayer = true
		switch c.objs.strProp(player, mediaPlayerIface, "Status") {
		case "playing", "forward-seek", "reverse-seek":
			p.State = Playing
		}
	} else if r.srcState == "active" {
		p.State = Playing
	}
	if p == r.playback {
		return
	}
	if p.HasPlayer {
		// Counted, so a waiting command sees a state that already passed.
		if p.State == Paused {
			r.paused++
		} else {
			r.played++
		}
	}
	r.playback = p
	r.events.pushLatest(Event{Kind: PlaybackChanged, Playback: p, At: now})
}

// stateCommand is a pause or resume on its way to the phone.
type stateCommand struct {
	gen  uint64    // srcGen it belongs to
	at   time.Time // when it was asked for, then when it was sent
	sent bool
	seen uint64 // the counter of its state when it was sent
}

// unconfirmed reports whether s was asked for lately and the phone has not
// reported its state since. reported is the counter of that state. The
// caller holds c.mu.
func (c *Controller) unconfirmed(r *run, s *stateCommand, reported uint64) bool {
	return s != nil && s.gen == r.srcGen && time.Since(s.at) < c.tm.CommandPending &&
		(!s.sent || reported <= s.seen)
}

// Control sends one command to the phone's player and waits until the phone
// confirms it: pause and resume by its state, next by another song.
// previous returns once it was sent, because a phone that starts the same
// song again reports nothing (ADR 0125). pause for a paused phone and resume
// for a playing one return at once and send nothing, unless the opposite
// command is still unconfirmed: then the command is sent and only a new report
// of the phone confirms it before the deadline. At the deadline the state the
// phone still reports is enough: an iPhone that gets a resume right behind a
// pause plays on and reports neither. Commands go out in the order of the
// calls. ctx's deadline bounds the whole call; the errors are ErrNoPlayer,
// ErrNoResponse, ErrSourceGone, ErrStopped and ctx's own when it was
// cancelled.
func (c *Controller) Control(ctx context.Context, a Action) error {
	method, known := methods[a]
	if !known {
		return fmt.Errorf("bluetooth: unknown command %q", string(a))
	}
	c.mu.Lock()
	r := c.run
	if r == nil || r.ctx.Err() != nil || !r.playback.HasPlayer {
		c.mu.Unlock()
		return ErrNoPlayer
	}
	matches := (a == ActionPause && r.playback.State == Paused) || (a == ActionResume && r.playback.State == Playing)
	if matches {
		opposite, reported := r.resuming, r.played
		if a == ActionResume {
			opposite, reported = r.pausing, r.paused
		}
		if !c.unconfirmed(r, opposite, reported) {
			c.mu.Unlock()
			return nil
		}
	}
	gen := r.srcGen
	// Under way from now: a later opposite command must not be answered from
	// the reported state while this one still waits to be sent.
	var mineState, before *stateCommand
	var slot **stateCommand
	switch a {
	case ActionPause:
		slot = &r.pausing
	case ActionResume:
		slot = &r.resuming
	}
	if slot != nil {
		mineState, before = &stateCommand{gen: gen, at: time.Now()}, *slot
		*slot = mineState
	}
	// notSent takes it back.
	notSent := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if slot != nil && *slot == mineState {
			*slot = before
		}
	}
	// A chain, not a mutex: each call sends after the one before it.
	prev, mine := r.lastSend, make(chan struct{})
	r.lastSend = mine
	// No cover refresh starts while this call is under way.
	r.commands++
	c.steerRefreshLocked(r)
	c.mu.Unlock()
	defer c.commandDone(r)

	ctx, done := sessionCtx(ctx, r)
	defer done()
	if prev != nil {
		select {
		case <-prev:
		case <-ctx.Done():
			notSent()
			go func() { <-prev; close(mine) }()
			return controlEnd(ctx, r)
		}
	}
	// What the confirmation is compared with is read before the call: the
	// phone's signals may overtake the reply.
	c.mu.Lock()
	var player dbus.ObjectPath
	if r.srcGen == gen && r.srcUp {
		player = c.objs.playerOf(r.device)
	}
	songs, paused, played := r.songs, r.paused, r.played
	if mineState != nil && player != "" {
		mineState.at, mineState.sent, mineState.seen = time.Now(), true, paused
		if a == ActionResume {
			mineState.seen = played
		}
	}
	c.mu.Unlock()
	err := ErrNoPlayer
	if player != "" {
		_, err = c.call(ctx, bluezName, player, mediaPlayerIface+"."+method)
		err = c.sendError(ctx, r, gen, err)
	}
	close(mine)
	if errors.Is(err, ErrNoPlayer) {
		notSent()
	}
	if err != nil || a == ActionPrevious {
		return err
	}
	gone := false
	err = c.wait(ctx, func() bool {
		if r.srcGen != gen {
			gone = true
			return true
		}
		switch a {
		case ActionPause:
			return r.paused > paused || (!matches && r.playback.HasPlayer && r.playback.State == Paused)
		case ActionResume:
			return r.played > played || (!matches && r.playback.HasPlayer && r.playback.State == Playing)
		}
		return r.songs > songs
	})
	switch {
	case r.ctx.Err() != nil:
		return ErrStopped
	case gone:
		return ErrSourceGone
	case err == nil:
		return nil
	}
	err = controlEnd(ctx, r)
	if matches && errors.Is(err, ErrNoResponse) && c.stateStays(r, gen, a) {
		return nil
	}
	return err
}

// stateStays reports whether the phone that got the pause or resume a is
// still connected and in the state a asks for.
func (c *Controller) stateStays(r *run, gen uint64, a Action) bool {
	want := Playing
	if a == ActionPause {
		want = Paused
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return r.srcGen == gen && r.playback.HasPlayer && r.playback.State == want
}

// sendError is the error of a MediaPlayer1 call, nil for none. A D-Bus
// error name holds nothing of the song.
func (c *Controller) sendError(ctx context.Context, r *run, gen uint64, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return controlEnd(ctx, r)
	}
	c.mu.Lock()
	gone := r.srcGen != gen
	c.mu.Unlock()
	switch name := errName(err); {
	case gone:
		return ErrSourceGone
	case errors.Is(err, context.DeadlineExceeded):
		return ErrNoResponse
	case name != "":
		return fmt.Errorf("%w: %s", ErrNoPlayer, name)
	}
	return fmt.Errorf("bluetooth: send a command: %w", err)
}

// controlEnd is the error of a command whose ctx ended.
func controlEnd(ctx context.Context, r *run) error {
	err := sessionEnd(ctx, r)
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrNoResponse
	}
	return err
}
