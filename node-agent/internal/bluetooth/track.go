package bluetooth

import (
	"time"

	"github.com/godbus/dbus/v5"
)

// BlueZ's view of the phone's media player (AVRCP).
const (
	mediaControlIface = "org.bluez.MediaControl1"
	mediaPlayerIface  = "org.bluez.MediaPlayer1"
)

// maxImgHandle bounds Track.ImgHandle; an AVRCP image handle has 7 digits.
const maxImgHandle = 16

// Track is the song the phone names, as BlueZ hands it over: Title and
// Artist are not checked or cut. A member the phone does not give is "".
// They are personal data and never go to a log.
type Track struct {
	Title  string
	Artist string
	// ImgHandle names the song's cover for the cover connection (ADR
	// 0125): 1 to 16 digits, else "". It is there only while that
	// connection is open and changes with every reconnect, so two Tracks
	// of one song may differ in it (SameSong).
	ImgHandle string
}

// String keeps the song out of logs and error texts.
func (Track) String() string { return "<track>" }

// SameSong reports whether both name the same song: the handle does not
// count.
func (t Track) SameSong(o Track) bool { return t.Title == o.Title && t.Artist == o.Artist }

// playerOf returns the player of a device: the one its MediaControl1 names,
// and only if that player is the device's own, else "". There is no guess
// among other players.
func (o objects) playerOf(dev dbus.ObjectPath) dbus.ObjectPath {
	v, _ := o.prop(dev, mediaControlIface, "Player")
	player, _ := v.(dbus.ObjectPath)
	v, _ = o.prop(player, mediaPlayerIface, "Device")
	if owner, _ := v.(dbus.ObjectPath); owner == "" || owner != dev {
		return ""
	}
	return player
}

// trackOf returns the song of a device's player. Without a player, without
// a Track and for values of the wrong type it is empty.
func (o objects) trackOf(dev dbus.ObjectPath) Track {
	v, _ := o.prop(o.playerOf(dev), mediaPlayerIface, "Track")
	meta, _ := v.(map[string]dbus.Variant)
	title, _ := meta["Title"].Value().(string)
	artist, _ := meta["Artist"].Value().(string)
	handle, _ := meta["ImgHandle"].Value().(string)
	return Track{Title: title, Artist: artist, ImgHandle: imgHandle(handle)}
}

// imgHandle is s when it is a plausible image handle, else "".
func imgHandle(s string) string {
	if len(s) > maxImgHandle {
		return ""
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return ""
		}
	}
	return s
}

// trackLocked reports the song of the connected source when it or its
// handle changed. It runs after sourceLocked, so the first song follows
// SourceConnected; a disconnect forgets the song without an event, so it is
// reported again after a reconnect. While the controls are reconnected for a
// cover (coverlink.go) a player without a title changes nothing. The caller
// holds c.mu.
func (c *Controller) trackLocked(r *run, now time.Time) {
	if !r.srcUp {
		r.track, r.lastSong = Track{}, Track{}
		return
	}
	t := c.objs.trackOf(r.device)
	if t == r.track || (r.refresh != nil && t.Title == "") {
		return
	}
	r.track = t
	r.countSong(t)
	r.events.pushLatest(Event{Kind: TrackChanged, Track: t, At: now})
}

// countSong counts the songs that confirm a next. The empty Track a change
// can pass through is none, and neither is a handle that only comes or
// goes.
func (r *run) countSong(t Track) {
	if t == (Track{}) {
		return
	}
	last := r.lastSong
	same := t.SameSong(last)
	if !same || (t.ImgHandle != "" && last.ImgHandle != "" && t.ImgHandle != last.ImgHandle) {
		r.songs++
	}
	if same && t.ImgHandle == "" {
		t.ImgHandle = last.ImgHandle
	}
	r.lastSong = t
}

// pushLatest is push for TrackChanged and PlaybackChanged, which carry a
// whole state: it drops the one of the same kind that still waits behind
// every other event, so a phone that changes faster than the session
// manager reads does not grow the queue.
func (q *eventQueue) pushLatest(e Event) {
	q.mu.Lock()
	for i := len(q.items) - 1; i >= 0; i-- {
		k := q.items[i].Kind
		if k == e.Kind {
			q.items = append(q.items[:i], q.items[i+1:]...)
			break
		}
		if k != TrackChanged && k != PlaybackChanged {
			break
		}
	}
	q.mu.Unlock()
	q.push(e)
}
