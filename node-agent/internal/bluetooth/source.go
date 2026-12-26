package bluetooth

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/godbus/dbus/v5"
)

// sourceDevice returns the session's bonded phone.
func (c *Controller) sourceDevice() (*run, dbus.ObjectPath, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.run
	if r == nil {
		return nil, "", ErrNotStarted
	}
	if r.device == "" || !r.bonded {
		return nil, "", ErrNoSource
	}
	return r, r.device, nil
}

// Page brings the bonded phone back during the grace (ADR 0077 point 4):
// it connects the phone's audio again and again, each call bounded by
// ConnectBound and PagePause apart, until the phone's A2DP transport is
// back, ctx ends (the caller's grace deadline) or Stop. A connect that
// fails (Failed after about 21 s when the phone does not answer) or is
// refused because one is already running (InProgress, see connect) counts as
// "not yet". The phone may also come back on its own; Page then returns as
// soon as the transport is there.
func (c *Controller) Page(ctx context.Context) error {
	r, dev, err := c.sourceDevice()
	if err != nil {
		return err
	}
	ctx, done := sessionCtx(ctx, r)
	defer done()
	back := func() bool { return c.sourceUpLocked(dev) }
	backCh := make(chan struct{})
	go func() {
		if c.wait(ctx, back) == nil {
			close(backCh)
		}
	}()
	for {
		select {
		case <-backCh:
			return nil
		default:
		}
		ended, connErr := c.connect(ctx, dev, backCh)
		if ended {
			return nil
		}
		if err := sessionEnd(ctx, r); err != nil {
			return err
		}
		if connErr != nil {
			c.log.Info("bluetooth: paging the phone, not back yet", "error", errName(connErr))
		}
		select {
		case <-backCh:
			return nil
		case <-time.After(c.tm.PagePause):
		case <-ctx.Done():
			return sessionEnd(ctx, r)
		}
	}
}

// a2dpSource is the profile of a phone that sends audio.
const a2dpSource = "0000110a-0000-1000-8000-00805f9b34fb"

// connect makes one Device1.ConnectProfile of dev's audio, bounded by
// ConnectBound. Not Device1.Connect: for a phone that is bonded for classic
// Bluetooth and for LE, BlueZ 5.82 calls over LE when it has not seen the
// phone for 5 minutes or since bluetoothd started (select_conn_bearer in
// src/device.c), and LE carries no audio. ConnectProfile always takes classic
// Bluetooth, and BlueZ brings up the controls after the audio.
//
// It returns ended as soon as end closes, else the result of the call. After
// a connect that worked the transport follows within moments (it came with
// the reply in the recording); connect waits for end as long as a connect may
// take.
//
// InProgress for a phone that is not connected gets one Disconnect and a
// second call. A connect cut off while the audio opens (the radio went off,
// the phone went away) stays pending in BlueZ 5.82 and refuses every later
// call, also in the next session; only Disconnect clears it
// (device_request_disconnect in src/device.c).
func (c *Controller) connect(ctx context.Context, dev dbus.ObjectPath, end <-chan struct{}) (ended bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, c.tm.ConnectBound)
	defer cancel()
	res := make(chan error, 1)
	go func() {
		err := c.connectProfile(cctx, dev)
		if err != nil && errName(err) == errInProgress && !c.deviceConnected(dev) {
			if _, derr := c.call(cctx, bluezName, dev, deviceIface+".Disconnect"); derr != nil && errName(derr) != errNotConnected {
				c.log.Warn("bluetooth: clearing a pending connect failed", "error", errName(derr))
			} else {
				c.log.Info("bluetooth: cleared a connect left pending, calling again")
				err = c.connectProfile(cctx, dev)
			}
		}
		res <- err
	}()
	select {
	case <-end:
		return true, nil
	case err = <-res:
	}
	if err != nil {
		return false, err
	}
	select {
	case <-end:
		return true, nil
	case <-cctx.Done():
		return false, nil
	}
}

func (c *Controller) connectProfile(ctx context.Context, dev dbus.ObjectPath) error {
	_, err := c.bus.Call(ctx, bluezName, dev, deviceIface+".ConnectProfile", a2dpSource)
	return err
}

func (c *Controller) deviceConnected(dev dbus.ObjectPath) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.objs.boolProp(dev, deviceIface, "Connected")
}

// sessionEnd is the error that ends a wait of the session: ErrStopped when
// Stop ended it, else the caller's context error; nil while both run.
func sessionEnd(ctx context.Context, r *run) error {
	if r.ctx.Err() != nil {
		return ErrStopped
	}
	return ctx.Err()
}

// OpenPCM waits for BlueALSA's capture PCM of the bonded phone, checks its
// format and opens it (org.bluealsa.PCM1.Open, which hands over the PCM and
// a control descriptor). The reader delivers interleaved S16_LE samples as
// negotiated; it delivers nothing while the phone pauses (the read blocks,
// no end of file), and io.EOF when the phone disconnects. After a reconnect
// the PCM is a new object and must be opened again. Close closes both
// descriptors and ends a blocked Read.
func (c *Controller) OpenPCM(ctx context.Context) (io.ReadCloser, Format, error) {
	r, dev, err := c.sourceDevice()
	if err != nil {
		return nil, Format{}, err
	}
	ctx, done := sessionCtx(ctx, r)
	defer done()
	var path dbus.ObjectPath
	var mode string
	var format uint16
	var channels uint8
	var rate uint32
	err = c.wait(ctx, func() bool {
		path = c.objs.pcmOf(dev)
		if path == "" {
			return false
		}
		mode = c.objs.strProp(path, pcmIface, "Mode")
		v, _ := c.objs.prop(path, pcmIface, "Format")
		format, _ = v.(uint16)
		v, _ = c.objs.prop(path, pcmIface, "Channels")
		channels, _ = v.(uint8)
		v, _ = c.objs.prop(path, pcmIface, "Sampling")
		rate, _ = v.(uint32)
		return true
	})
	if err != nil {
		if e := sessionEnd(ctx, r); e != nil {
			return nil, Format{}, e
		}
		return nil, Format{}, err
	}
	if mode != "source" || format != formatS16LE || channels != 2 || (rate != 44100 && rate != 48000) {
		return nil, Format{}, &FormatError{Mode: mode, Format: format, Channels: channels, Rate: rate}
	}
	body, err := c.openCall(ctx, r, path)
	if err != nil {
		return nil, Format{}, err
	}
	fds := unixFDs(body)
	if len(fds) != 2 || len(body) != 2 {
		closeFDs(fds)
		return nil, Format{}, errors.New("bluetooth: PCM1.Open did not return a PCM and a control descriptor")
	}
	rc, err := newPCM(fds[0], fds[1])
	if err != nil {
		return nil, Format{}, err
	}
	return rc, Format{Rate: int(rate), Channels: int(channels), SampleFormat: "s16le"}, nil
}

// openBound bounds one PCM1.Open, apart from the caller's context.
const openBound = 30 * time.Second

// openCall makes the PCM1.Open call. godbus drops a reply that comes after
// its call's context ended, and the descriptors in it would leak. So the
// call does not end with the caller's context or Stop: it runs on its own
// for up to openBound (or CallTimeout when longer), and when the caller
// has given up by the time the reply comes, its descriptors are closed.
// What can still leak is the two descriptors of a reply later than that
// bound, once per such Open.
func (c *Controller) openCall(ctx context.Context, r *run, path dbus.ObjectPath) ([]any, error) {
	type reply struct {
		body []any
		err  error
	}
	got := make(chan reply)
	gaveUp := make(chan struct{})
	go func() {
		octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(openBound, c.tm.CallTimeout))
		defer cancel()
		body, err := c.bus.Call(octx, alsaName, path, pcmIface+".Open")
		select {
		case got <- reply{body, err}:
		case <-gaveUp:
			closeFDs(unixFDs(body))
		}
	}()
	select {
	case res := <-got:
		return res.body, res.err
	case <-ctx.Done():
		close(gaveUp)
		if e := sessionEnd(ctx, r); e != nil {
			return nil, e
		}
		return nil, ctx.Err()
	}
}

func unixFDs(body []any) []dbus.UnixFD {
	var fds []dbus.UnixFD
	for _, b := range body {
		if fd, ok := b.(dbus.UnixFD); ok {
			fds = append(fds, fd)
		}
	}
	return fds
}
