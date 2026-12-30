package httpapi

import (
	"slices"
	"time"
)

const (
	// spotifyVolumeConfirm is how long Spotify may take to report a level that
	// motif sent, before motif sends it again.
	spotifyVolumeConfirm = 5 * time.Second
	// spotifyVolumeResends is how often it does. Then the two may differ until
	// either moves.
	spotifyVolumeResends = 2
)

// spotifyVolume keeps Spotify's slider and motif's level of one session equal
// without echoes. The zero value belongs to a session, or a listener, that just
// began: motif's level wins then. Only the newest values count.
type spotifyVolume struct {
	began   bool
	motif   int   // motif's level as last handled
	heard   int   // Spotify's last report plus one; 0: none yet
	sent    []int // sent and not reported yet, oldest first
	sentAt  time.Time
	resends int
}

// volumeMove is what a difference asks for.
type volumeMove int

const (
	volumeStays volumeMove = iota
	volumeToSpotify
	volumeToMotif
)

// next takes motif's level and the one Spotify reports (nil: none) and returns
// the change to make now. The caller makes it before it calls next again.
//
// A report counts as the listener's only when it is new and motif did not send
// it: reports come late, so while a sent level is unconfirmed the slider's
// earlier position and the steps of a quick change in motif still arrive.
// Spotify may round a level it was sent by one.
func (v *spotifyVolume) next(now time.Time, motif int, reported *int) (volumeMove, int) {
	differs, silent := true, v.heard == 0
	fresh := false
	if reported != nil {
		differs = *reported != motif
		fresh = v.heard != *reported+1
		v.heard = *reported + 1
	}
	if !v.began {
		v.began, v.motif = true, motif
		if !differs {
			return volumeStays, 0
		}
		return v.send(now)
	}
	echo := false
	if fresh {
		for i, level := range slices.Backward(v.sent) {
			if d := level - *reported; d >= -1 && d <= 1 {
				v.sent, echo = v.sent[i+1:], true
				break
			}
		}
		// The first report after a send tells where the slider stood before.
		echo = echo || silent && len(v.sent) > 0
	}
	switch {
	case motif != v.motif:
		v.motif, v.resends = motif, 0
		if differs || len(v.sent) > 0 {
			return v.send(now)
		}
	case fresh && !echo:
		v.sent = nil
		if differs {
			v.motif = *reported
			return volumeToMotif, *reported
		}
	case len(v.sent) > 0 && !now.Before(v.due()):
		if differs && v.resends < spotifyVolumeResends {
			v.resends++
			return v.send(now)
		}
		v.sent = nil
	}
	return volumeStays, 0
}

// due is when a sent level is to be reported at the latest.
func (v *spotifyVolume) due() time.Time { return v.sentAt.Add(spotifyVolumeConfirm) }

func (v *spotifyVolume) send(now time.Time) (volumeMove, int) {
	v.sent, v.sentAt = append(v.sent, v.motif), now
	return volumeToSpotify, v.motif
}
