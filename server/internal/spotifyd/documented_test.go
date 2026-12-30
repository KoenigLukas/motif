package spotifyd

import "github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"

// The messages of a signed-in Soloist come from Spotify's documentation, not
// from a recording. deploy/fakesoloist/soloistfake/documented.go lists what is
// to be checked on the owner's Pi (FEAT-066.13).

var (
	emptyItem       = soloistfake.EmptyItem
	playbackState   = soloistfake.PlaybackState
	trackChanged    = soloistfake.TrackChanged
	playbackChanged = soloistfake.PlaybackChanged
	volumeChanged   = soloistfake.VolumeChanged
	deviceChanged   = soloistfake.DeviceChanged
	playItem        = soloistfake.PlayItem
	coverOf         = soloistfake.CoverOf
)
