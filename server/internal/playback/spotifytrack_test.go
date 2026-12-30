package playback

import (
	"testing"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// Verifies: FR-AUDIO-004, FR-PLAY-007 (a Spotify track is kept apart from a
// phone's song, only a difference is a change, an undone change is gone, and
// the end drops it)
func TestSpotifyTrackOfASession(t *testing.T) {
	r, sid := NewRegistry(0), uuid.New()
	first := spotify.Track{Title: "One", Artist: "Band"}
	covered := first
	covered.CoverID = uuid.New()
	want := func(what string, w spotify.Track) {
		t.Helper()
		if got := r.SpotifyTrack(sid); got != w {
			t.Errorf("%s: track %+v, want %+v", what, got, w)
		}
	}

	if changed, undo := r.SetSpotifyTrack(sid, spotify.Track{}); changed || undo == nil || r.Len() != 0 {
		t.Error("no track at all is a change or created state")
	}
	if changed, _ := r.SetSpotifyTrack(sid, first); !changed {
		t.Error("the first track is no change")
	}
	if changed, _ := r.SetSpotifyTrack(sid, first); changed {
		t.Error("the same track again is a change")
	}
	changed, undo := r.SetSpotifyTrack(sid, covered)
	if !changed {
		t.Error("the cover is no change")
	}
	undo()
	want("undone", first)
	if _, ok := r.Cover(sid); ok || r.BluetoothTrack(sid) != (BluetoothTrack{}) {
		t.Error("the track shows up as a phone's song or cover")
	}

	_, undo = r.SetSpotifyTrack(sid, covered)
	r.ClearPhone(sid)
	undo()
	want("after the end", spotify.Track{})
	r.Forget(sid)
	undo()
	if r.Len() != 0 {
		t.Error("an undo created state")
	}
}
