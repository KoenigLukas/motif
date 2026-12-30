package httpapi

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Verifies: FR-AUDIO-004 (Spotify's slider and motif's level follow each other
// without echoes, also when reports are late or a slider is dragged)
func TestSpotifyVolumeWithoutEcho(t *testing.T) {
	const none = -1
	type step struct {
		after    time.Duration
		motif    int
		reported int
		want     string // "", "send N" or "take N"
	}
	for name, steps := range map[string][]step{
		"motif's level wins at the start": {
			{0, 40, 80, "send 40"}, {0, 40, 80, ""}, {0, 40, 40, ""}, {time.Minute, 40, 40, ""},
		},
		"the start's old level comes late": {
			{0, 40, none, "send 40"}, {0, 40, 80, ""}, {0, 40, 40, ""}, {0, 40, 60, "take 60"},
		},
		"equal at the start": {{0, 40, 40, ""}, {time.Minute, 40, 40, ""}},
		"the listener's slider": {
			{0, 40, 40, ""}, {0, 40, 55, "take 55"}, {0, 55, 55, ""}, {0, 55, 70, "take 70"}, {0, 70, 70, ""}, {time.Minute, 70, 70, ""},
		},
		"motif's slider, reported one by one": {
			{0, 40, 40, ""}, {0, 50, 40, "send 50"}, {0, 60, 40, "send 60"}, {0, 70, 50, "send 70"},
			{0, 70, 60, ""}, {0, 70, 70, ""}, {time.Minute, 70, 70, ""},
		},
		"motif's slider goes back before the report": {
			{0, 40, 40, ""}, {0, 60, 40, "send 60"}, {0, 40, 40, "send 40"}, {0, 40, 60, ""}, {0, 40, 40, ""},
		},
		"Spotify rounds":          {{0, 40, 40, ""}, {0, 50, 40, "send 50"}, {0, 50, 49, ""}, {time.Minute, 50, 49, ""}, {0, 50, 48, "take 48"}},
		"both move, Spotify last": {{0, 40, 40, ""}, {0, 50, 40, "send 50"}, {0, 50, 90, "take 90"}, {0, 90, 90, ""}},
		"a change that motif refused goes back": {
			{0, 40, 40, ""}, {0, 40, 90, "take 90"}, {0, 40, 90, "send 40"}, {0, 40, 40, ""},
		},
		"sent again twice at most": {
			{0, 40, 40, ""}, {0, 50, 40, "send 50"}, {4 * time.Second, 50, 40, ""}, {time.Second, 50, 40, "send 50"},
			{5 * time.Second, 50, 40, "send 50"}, {5 * time.Second, 50, 40, ""}, {time.Minute, 50, 40, ""}, {0, 50, 30, "take 30"},
		},
		"Spotify names no level": {{0, 40, none, "send 40"}, {0, 30, none, "send 30"}, {0, 30, none, ""}},
	} {
		t.Run(name, func(t *testing.T) {
			var v spotifyVolume
			var got, want []string
			now := time.Unix(0, 0)
			for _, s := range steps {
				now = now.Add(s.after)
				var reported *int
				if s.reported != none {
					reported = &s.reported
				}
				move, level := v.next(now, s.motif, reported)
				got = append(got, map[volumeMove]string{volumeToSpotify: fmt.Sprintf("send %d", level), volumeToMotif: fmt.Sprintf("take %d", level)}[move])
				want = append(want, s.want)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}
