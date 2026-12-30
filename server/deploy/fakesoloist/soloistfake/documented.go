package soloistfake

import (
	"strconv"
	"strings"

	"github.com/coder/websocket"
)

// FROM SPOTIFY'S DOCUMENTATION, NOT FROM A RECORDING. Without a real key
// Soloist never has a listener, so everything in this file, and where a sign-in
// is stored, is what
// https://developer.spotify.com/personal/documentation/soloist/reference/websocket-api
// says (read 2026-12-27). Check it on the owner's Pi (FEAT-066.13):
//
//   - every field of playback_state, track_changed, playback_changed,
//     volume_changed and device_changed, and of the item in them;
//   - that available_actions names pause or play, skip_next and skip_prev, and
//     that skip_next and skip_prev do it;
//   - what an advertisement, an episode and "nothing" look like as an item;
//   - that auth_state and then playback_state come on connecting, and
//     auth_state after a sign-in and when another account takes over;
//   - that play, pause and deactivate are answered with command_result, and
//     what deactivate announces;
//   - that the sign-in lies in the data directory and survives a restart.

// EmptyItem is the item while nothing is chosen.
var EmptyItem = map[string]any{"uri": "", "entity_type": "", "decorations": map[string]any{}}

// PlaybackState is a playback_state message.
func PlaybackState(status string, item any, volume int, active bool) map[string]any {
	return map[string]any{
		"type": "playback_state", "status": status, "item": item, "volume": volume, "is_active": active,
		"audio_quality":     map[string]any{"tier": "very_high", "source_bit_depth": nil},
		"context":           map[string]any{"uri": "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", "entity_type": "playlist"},
		"position":          map[string]any{"position_ms": 45000, "timestamp_ms": 1747654321000, "speed": 1.0},
		"available_actions": actionsOf(status, titleOf(item) != ""),
	}
}

// actionsOf is the available_actions of a playback_state.
func actionsOf(status string, chosen bool) map[string]any {
	if !chosen {
		return map[string]any{}
	}
	toggle := "play"
	if status == "playing" || status == "buffering" {
		toggle = "pause"
	}
	return map[string]any{toggle: map[string]any{}, "seek": map[string]any{}, "seek_forward": map[string]any{"step_ms": 15000},
		"skip_next": map[string]any{}, "skip_prev": map[string]any{}}
}

// TrackChanged is a track_changed message.
func TrackChanged(item any) map[string]any {
	return map[string]any{"type": "track_changed", "item": item}
}

// PlaybackChanged is a playback_changed message.
func PlaybackChanged(status string) map[string]any {
	return map[string]any{"type": "playback_changed", "status": status}
}

// VolumeChanged is a volume_changed message.
func VolumeChanged(volume any) map[string]any {
	return map[string]any{"type": "volume_changed", "volume": volume}
}

// DeviceChanged is a device_changed message.
func DeviceChanged(active bool) map[string]any {
	return map[string]any{"type": "device_changed", "is_active": active, "device_name": "x"}
}

// PlayItem is a song, an episode or an advertisement. parent is its album or
// show.
func PlayItem(kind, uri, title, parent string, creators []string, covers ...map[string]any) map[string]any {
	named := func(name string) map[string]any {
		return map[string]any{"entity": map[string]any{"decorations": map[string]any{"identity": map[string]any{"name": name}}}}
	}
	list := []any{}
	for _, c := range creators {
		list = append(list, named(c))
	}
	return map[string]any{"uri": uri, "entity_type": kind, "decorations": map[string]any{
		"identity":        map[string]any{"name": title},
		"visual_identity": map[string]any{"cover": covers},
		"parent":          named(parent),
		"creators":        list,
		"playback":        map[string]any{"duration_ms": 210000, "content_ratings": []any{}},
	}}
}

// CoverOf is a cover in PlayItem.
func CoverOf(size, url string) map[string]any { return map[string]any{"size": size, "url": url} }

func titleOf(item any) string {
	for _, k := range []string{"decorations", "identity", "name"} {
		m, _ := item.(map[string]any)
		item = m[k]
	}
	title, _ := item.(string)
	return title
}

// announce sends the playback_state that follows another status or song.
func (s *Fake) announce() {
	status, _ := s.state["status"].(string)
	s.state["available_actions"] = actionsOf(status, titleOf(s.state["item"]) != "")
	s.all(s.state)
}

// signedIn answers a command while a listener is signed in.
func (s *Fake) signedIn(c *websocket.Conn, cmd serviceCommand) {
	switch cmd.Command {
	case "get_state":
		say(c, s.state)
		return
	case "pause", "play":
		status := map[string]string{"pause": "paused", "play": "playing"}[cmd.Command]
		s.state["status"] = status
		s.all(PlaybackChanged(status))
		s.announce()
	case "skip_next", "skip_prev":
		title := map[string]string{"skip_next": "Next song", "skip_prev": "Previous song"}[cmd.Command]
		s.state["item"] = PlayItem("track", "spotify:track:"+strings.Repeat("0", 21)+strconv.Itoa(len(title)%10), title, "Album", []string{"Artist"})
		s.all(TrackChanged(s.state["item"]))
		s.announce()
	case "deactivate":
		s.state["is_active"] = false
		s.all(DeviceChanged(false))
	case "set_volume":
		s.state["volume"] = *cmd.Volume
		s.all(VolumeChanged(*cmd.Volume))
	}
	say(c, map[string]any{"type": "command_result", "command": cmd.Command})
}
