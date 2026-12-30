package server

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Verifies: FR-AUDIO-004, NFR-SEC-007 (the folder shared with the Spotify
// service is no library, and only while the experiment is set up)
func TestSpotifyFolderIsNoLibraryRoot(t *testing.T) {
	cfg := &config.Config{}
	cfg.SpeakerLogs.Directory, cfg.Audio.FIFODir, cfg.Audio.DecoderSocket = "/srv/logs", "/srv/audio", "/srv/decoder/decoder.sock"
	for _, socket := range []string{"", "/srv/spotify/service.sock"} {
		cfg.Spotify.Socket = socket
		refused := library.NewRefusedRoots(ownFolders(cfg)...)
		for path, want := range map[string]bool{
			"/srv/logs": true, "/srv/audio": true, "/srv/decoder/music": true, "/srv/music": false,
			"/srv/spotify": socket != "", "/srv/spotify/music": socket != "",
		} {
			if got := refused.Refuses(path); got != want {
				t.Errorf("socket %q: Refuses(%s) = %t, want %t", socket, path, got, want)
			}
		}
	}
}
