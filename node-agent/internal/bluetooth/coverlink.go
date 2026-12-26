package bluetooth

import (
	"context"
	"net"
	"time"

	"github.com/godbus/dbus/v5"
)

// The controller's side of the cover connection (ADR 0125 point 2): it tells
// CoverLink about the phone as soon as it is connected and paired, so that
// the connection is open when BlueZ asks for the first song. BlueZ asks once;
// when that race is lost and the song stays without a handle, the phone's
// controls (AVRCP) are taken down and up, once per connection of the phone.
// The reconnect must never cost the user the controls: commands wait for it
// only while the reported state is held, and the connect is tried until the
// player is back.

// avrcpTarget is the profile of the phone's player.
const avrcpTarget = "0000110c-0000-1000-8000-00805f9b34fb"

const errAlreadyConnected = "org.bluez.Error.AlreadyConnected"

// connectTries is how many connects follow each other after CoverSettle
// before the tries slow down (connectDelay).
const connectTries = 5

// connectDelay is the pause after the failed connect number try, from 1:
// CoverSettle between the quick tries, then CoverRetry, three times and from
// then on twelve times it (5 s, 15 s, every minute).
func (t Timing) connectDelay(try int) time.Duration {
	switch {
	case try < connectTries:
		return t.CoverSettle
	case try == connectTries:
		return t.CoverRetry
	case try == connectTries+1:
		return 3 * t.CoverRetry
	}
	return 12 * t.CoverRetry
}

// CoverLink is told when the session's phone is connected and paired, so
// that the cover connection opens before BlueZ asks for the first song. The
// calls alternate, come in order and are made with the controller's lock
// held: they must return at once and must not call the Controller.
type CoverLink interface {
	// PhoneConnected names the phone's Bluetooth address, most significant
	// byte first as written. It is personal data and never goes to a log.
	// open reports each time whether the cover connection is open. It takes
	// the controller's lock: call it from an own goroutine that holds no
	// lock PhoneConnected or PhoneGone need. After PhoneGone it does nothing.
	PhoneConnected(phone net.HardwareAddr, open func(bool))
	// PhoneGone: the phone disconnected or was dropped, or Stop.
	PhoneGone()
}

// phoneLink is the phone between PhoneConnected and PhoneGone.
type phoneLink struct {
	ctx       context.Context // ends with PhoneGone and with Stop
	cancel    context.CancelFunc
	coverOpen bool
	// controls is the reconnect of its controls, nil before it; there is
	// never a second one.
	controls *coverRefresh
	// wait runs while song is without a cover, since since.
	wait  *time.Timer
	song  Track
	since time.Time
}

// coverRefresh is the reconnect of the controls. The reported song and state
// stay while run.refresh names it; the connects may go on longer.
type coverRefresh struct {
	dropped   bool // the player went
	refused   bool // BlueZ did not take the controls down
	connected bool // the latest ConnectProfile succeeded
}

// linkLocked tells CoverLink whether the session's phone is connected and
// paired. Bonded comes before Paired, and a dial before Paired disturbs the
// pairing. The caller holds c.mu.
func (c *Controller) linkLocked(r *run) {
	if r.device == "" || !r.bonded || !c.objs.boolProp(r.device, deviceIface, "Connected") ||
		!c.objs.boolProp(r.device, deviceIface, "Paired") {
		c.linkDownLocked(r)
		return
	}
	if r.link != nil || c.covers == nil {
		return
	}
	addr, err := net.ParseMAC(c.objs.strProp(r.device, deviceIface, "Address"))
	if err != nil || len(addr) != 6 {
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	l := &phoneLink{ctx: ctx, cancel: cancel}
	r.link = l
	c.covers.PhoneConnected(addr, func(open bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.run == r && r.link == l {
			l.coverOpen = open
			c.steerRefreshLocked(r)
		}
	})
}

// linkDownLocked ends the link and anything done for it. The caller holds
// c.mu.
func (c *Controller) linkDownLocked(r *run) {
	l := r.link
	if l == nil {
		return
	}
	l.cancel()
	if l.wait != nil {
		l.wait.Stop()
	}
	r.link, r.refresh = nil, nil
	c.covers.PhoneGone()
}

// lacksCoverLocked reports whether the controls should be reconnected once
// this has lasted: the song has a title and no handle although the cover
// connection is open, and no command is under way. The caller holds c.mu.
func (c *Controller) lacksCoverLocked(r *run) bool {
	l := r.link
	if l == nil || !l.coverOpen || l.controls != nil || r.commands > 0 || !r.srcUp || c.objs.playerOf(r.device) == "" {
		return false
	}
	t := c.objs.trackOf(r.device)
	return t.Title != "" && t.ImgHandle == ""
}

// steerRefreshLocked starts or stops the wait for a refresh. The caller
// holds c.mu.
func (c *Controller) steerRefreshLocked(r *run) {
	l := r.link
	if l == nil {
		return
	}
	switch {
	case !c.lacksCoverLocked(r):
		if l.wait != nil {
			l.wait.Stop()
			l.wait = nil
		}
	default:
		// The wait belongs to one song: another one starts it again.
		song := c.objs.trackOf(r.device)
		if l.wait != nil {
			if song.SameSong(l.song) {
				return
			}
			l.wait.Stop()
		}
		l.song, l.since = song, time.Now()
		l.wait = time.AfterFunc(c.tm.CoverWait, func() { c.startRefresh(r, l) })
	}
}

func (c *Controller) startRefresh(r *run, l *phoneLink) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// since: a timer that was stopped too late leaves it to the newer one.
	if c.run != r || r.ctx.Err() != nil || r.link != l || !c.lacksCoverLocked(r) || time.Since(l.since) < c.tm.CoverWait {
		return
	}
	h := &coverRefresh{}
	l.controls, l.wait, r.refresh = h, nil, h
	// A place in the chain of commands: one that arrives now is sent after.
	prev, mine := r.lastSend, make(chan struct{})
	r.lastSend = mine
	r.background.Add(1)
	go c.holdForRefresh(r, l, h, r.device, prev, mine)
}

// holdForRefresh starts the reconnect of the controls and ends the hold on the
// reported song and state: once the player is back, or after CoverReturn. A
// source loss, a disconnect or Stop end it earlier. Its place in the chain of
// commands ends with the hold, whether BlueZ has answered or not.
func (c *Controller) holdForRefresh(r *run, l *phoneLink, h *coverRefresh, dev dbus.ObjectPath, prev, mine chan struct{}) {
	defer r.background.Done()
	defer close(mine)
	if prev != nil {
		<-prev // no command is under way, so it is closed or about to be
	}
	c.log.Info("bluetooth: the song has no cover, reconnecting the phone's controls")
	ctx, cancel := context.WithTimeout(l.ctx, c.tm.CoverReturn)
	defer cancel()
	r.background.Add(1) // Stop waits for the calls
	go func() {
		defer r.background.Done()
		c.reconnectControls(l, h, dev)
	}()
	over := false
	err := c.wait(ctx, func() bool {
		over = r.refresh != h
		return over || ((h.dropped || h.refused) && c.objs.trackOf(dev).Title != "")
	})
	if err == nil && !over {
		_ = sleepCtx(l.ctx, c.tm.CoverSettle) // cut short only by the link's end
	}
	c.mu.Lock()
	lost := false
	if r.refresh == h && r.ctx.Err() == nil {
		r.refresh = nil
		lost = c.objs.playerOf(dev) == ""
		c.reactLocked(r)
		c.bumpLocked()
	}
	c.mu.Unlock()
	if lost {
		c.log.Info("bluetooth: the phone's controls did not come back")
	}
}

// reconnectControls takes the profile of the phone's player down and up. The
// connect is tried whatever the disconnect answered, and again until the
// player is back, so that the phone is not left without controls; only a
// disconnected phone and Stop, which removes the phone anyway, end the tries
// before that. No command waits for them beyond the hold.
func (c *Controller) reconnectControls(l *phoneLink, h *coverRefresh, dev dbus.ObjectPath) {
	_, err := c.call(l.ctx, bluezName, dev, deviceIface+".DisconnectProfile", avrcpTarget)
	if errName(err) != "" {
		c.mu.Lock()
		h.refused = true
		c.bumpLocked()
		c.mu.Unlock()
	}
	// A player that neither went nor was kept is back only once a connect
	// succeeded: it may still be about to go.
	back := func() bool {
		return (h.dropped || h.refused || h.connected) && c.objs.playerOf(dev) != ""
	}
	for try := 1; l.ctx.Err() == nil; try++ {
		_, err = c.call(l.ctx, bluezName, dev, deviceIface+".ConnectProfile", avrcpTarget)
		c.mu.Lock()
		h.connected = err == nil || errName(err) == errAlreadyConnected
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(l.ctx, c.tm.connectDelay(try))
		err = c.wait(ctx, back)
		cancel()
		if err == nil {
			return
		}
	}
}

// commandDone ends a Control call that took a place in the chain.
func (c *Controller) commandDone(r *run) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.commands--
	if c.run == r {
		c.steerRefreshLocked(r)
	}
}
