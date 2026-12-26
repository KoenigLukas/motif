package bluetooth

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// The order and shape of the player signals are the recorded ones (steps e
// and g). The recording's player gave only empty texts, so the songs, a
// second player and a player with no Track are made up here.

const (
	player0 = peerPath + "/player0"
	player1 = peerPath + "/player1"
)

func playerAdded(path, dev dbus.ObjectPath) *dbus.Signal {
	return ifacesAdded(path, mediaPlayerIface, map[string]dbus.Variant{
		"Device": dbus.MakeVariant(dev), "Position": dbus.MakeVariant(uint32(0)),
	})
}

func playerNamed(path dbus.ObjectPath) *dbus.Signal {
	return propsChanged(peerPath, mediaControlIface, "Connected", true, "Player", path)
}

// trackSet is a new Track of a player; kv are its members.
func trackSet(path dbus.ObjectPath, kv ...any) *dbus.Signal {
	m := map[string]dbus.Variant{"Duration": dbus.MakeVariant(uint32(1000))}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = dbus.MakeVariant(kv[i+1])
	}
	return propsChanged(path, mediaPlayerIface, "Track", m)
}

func expectTrack(t *testing.T, ev <-chan Event, title, artist string) {
	t.Helper()
	if e := expectEvent(t, ev, TrackChanged); e.Track != (Track{Title: title, Artist: artist}) || e.At.IsZero() {
		t.Fatalf("track %q by %q, want %q by %q", e.Track.Title, e.Track.Artist, title, artist)
	}
}

// Verifies: FR-PLAY-007, IR-PLAY-003 (the song is the one of the player the
// session's own device names: each change is reported once, a song that is
// gone as an empty one, and no other player is guessed at).
func TestTrackFollowsNamedPlayer(t *testing.T) {
	f, _, ev := connectedPeer(t, fastTiming())
	none := &Track{}
	for _, s := range []struct {
		name string
		sigs []*dbus.Signal
		want *Track // nil: no event
	}{
		{"the player of the recording has no song", nil, nil},
		{"a song", []*dbus.Signal{trackSet(player0, "Title", "One", "Artist", "A")}, &Track{Title: "One", Artist: "A"}},
		{"the same song again", []*dbus.Signal{trackSet(player0, "Title", "One", "Artist", "A", "Album", "x")}, nil},
		{"paused", []*dbus.Signal{propsChanged(player0, mediaPlayerIface, "Status", "paused")}, nil},
		{"no artist", []*dbus.Signal{trackSet(player0, "Title", "Two")}, &Track{Title: "Two", Artist: ""}},
		{"no title", []*dbus.Signal{trackSet(player0, "Artist", "B")}, &Track{Artist: "B"}},
		{"values of the wrong type", []*dbus.Signal{trackSet(player0, "Title", uint32(7), "Artist", []string{"B"})}, none},
		{"a song after them", []*dbus.Signal{trackSet(player0, "Title", "Three")}, &Track{Title: "Three", Artist: ""}},
		{"a Track that is no map", []*dbus.Signal{propsChanged(player0, mediaPlayerIface, "Track", "Three")}, none},
		{"a second player nobody named", []*dbus.Signal{playerAdded(player1, peerPath), trackSet(player1, "Title", "Four")}, nil},
		{"another app", []*dbus.Signal{playerNamed(player1)}, &Track{Title: "Four", Artist: ""}},
		{"the player vanishes", []*dbus.Signal{ifacesRemoved(player1, mediaPlayerIface)}, none},
		{"a named path without a player", []*dbus.Signal{playerNamed(peerPath + "/player9")}, nil},
		{"the player comes back", []*dbus.Signal{playerAdded(player1, peerPath), trackSet(player1, "Title", "Five"), playerNamed(player1)}, &Track{Title: "Five", Artist: ""}},
		{"a player of another device", []*dbus.Signal{
			playerAdded(otherPath+"/player0", otherPath), trackSet(otherPath+"/player0", "Title", "Foreign"),
			playerNamed(otherPath + "/player0"),
		}, none},
		{"no player named", []*dbus.Signal{{Sender: bluezUniq, Path: peerPath, Name: sigPropsChanged,
			Body: []any{mediaControlIface, map[string]dbus.Variant{}, []string{"Player"}}}}, nil},
	} {
		t.Run(s.name, func(t *testing.T) {
			f.emit(s.sigs...)
			if s.want == nil {
				expectNoEvent(t, ev, 20*time.Millisecond)
				return
			}
			expectTrack(t, ev, s.want.Title, s.want.Artist)
		})
	}
}

// Verifies: FR-PLAY-007, FR-AUDIO-016 (whichever comes first, the player or
// the transport, the song follows source_connected; a disconnect ends it
// without an event of its own, and the same song is reported again after a
// reconnect, also when BlueZ kept the player).
func TestTrackOrderAroundConnection(t *testing.T) {
	var log bytes.Buffer
	f := newFakeBus(t)
	c, ev := started(t, f, fastTiming())
	c.log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	bondPeer(t, f, c, ev)
	transport := func(path dbus.ObjectPath) *dbus.Signal {
		return ifacesAdded(path, transportIface, map[string]dbus.Variant{
			"Device": dbus.MakeVariant(peerPath), "UUID": dbus.MakeVariant(a2dpSink), "State": dbus.MakeVariant("idle"),
		})
	}
	f.emit(playerAdded(player0, peerPath), playerNamed(player0), trackSet(player0, "Title", "Early"))
	expectNoEvent(t, ev, 20*time.Millisecond)
	f.emit(transport(peerPath + "/fd0"))
	expectEvent(t, ev, SourceConnected)
	expectTrack(t, ev, "Early", "")

	f.emit(ifacesRemoved(peerPath+"/fd0", transportIface))
	expectEvent(t, ev, SourceDisconnected)
	f.emit(trackSet(player0, "Title", "Offline"), trackSet(player0, "Title", "Early"))
	expectNoEvent(t, ev, 20*time.Millisecond)
	f.emit(transport(peerPath + "/fd1"))
	expectEvent(t, ev, SourceConnected)
	expectTrack(t, ev, "Early", "")

	f.emit(ifacesRemoved(peerPath+"/fd1", transportIface), ifacesRemoved(player0, mediaPlayerIface))
	expectEvent(t, ev, SourceDisconnected)
	f.emit(transport(peerPath + "/fd2"))
	expectEvent(t, ev, SourceConnected)
	expectNoEvent(t, ev, 20*time.Millisecond)
	f.emit(playerAdded(player0, peerPath), playerNamed(player0), trackSet(player0, "Title", "Late"))
	expectTrack(t, ev, "Late", "")
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Early", "Offline", "Late"} {
		if strings.Contains(log.String(), s) {
			t.Errorf("the controller logged the song %s", s)
		}
	}
	if s := fmt.Sprintf("%v %+v", Event{Track: Track{Title: "Early"}}, Track{Artist: "Early"}); strings.Contains(s, "Early") {
		t.Error("a printed event shows the song")
	}
}

// Verifies: IR-PLAY-003 (songs nobody reads yet take one place in the
// queue, the latest wins, and no other event is lost or reordered).
func TestTrackQueueKeepsLatest(t *testing.T) {
	q := &eventQueue{wake: make(chan struct{}, 1)} // no reader
	song := func(s string) Event { return Event{Kind: TrackChanged, Track: Track{Title: s}} }
	q.push(Event{Kind: SourceConnected})
	for i := range 100 {
		q.pushLatest(song(fmt.Sprint(i)))
	}
	q.push(Event{Kind: SourceDisconnected})
	q.pushLatest(song("next"))
	want := []Event{{Kind: SourceConnected}, song("99"), {Kind: SourceDisconnected}, song("next")}
	if len(q.items) != len(want) {
		t.Fatalf("%d events queued, want %d", len(q.items), len(want))
	}
	for i := range want {
		if q.items[i] != want[i] {
			t.Errorf("event %d is %v", i, q.items[i].Kind)
		}
	}
}
