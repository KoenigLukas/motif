package playback

import (
	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// SetSpotifyTrack records what a Spotify session plays, the zero value for
// nothing, and reports whether that changed it. The undo func is as
// SetBluetoothTrack's. The picture stays in the Spotify service. An end drops
// the track with ClearPhone. Never log it.
func (r *Registry) SetSpotifyTrack(sessionID uuid.UUID, t spotify.Track) (bool, func()) {
	return setGiven(r, sessionID, func(p *phoneState) *spotify.Track { return &p.spotify }, t)
}

// SpotifyTrack returns what a Spotify session plays, the zero value when there
// is nothing. It never creates state.
func (r *Registry) SpotifyTrack(sessionID uuid.UUID) spotify.Track {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phone(sessionID).spotify
}
