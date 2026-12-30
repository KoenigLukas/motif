package httpapi

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-AUDIO-004 (a target is offered only with a usable receiver,
// while no session uses it or one of its speakers, and while one of its
// speakers is online)
func TestSpotifyTargetState(t *testing.T) {
	near, far := uuid.New(), uuid.New()
	online := func(id uuid.UUID) bool { return id == near }
	ids := func(speakers ...uuid.UUID) (out []pgtype.UUID) {
		for _, id := range speakers {
			out = append(out, pgtype.UUID{Bytes: id, Valid: true})
		}
		return out
	}
	view := func(available, key bool, state spotify.SoloistState) spotify.View {
		return spotify.View{Available: available, Snapshot: spotify.Snapshot{Soloist: spotify.Soloist{KeySet: key, State: state}}}
	}
	ready := view(true, true, spotify.SoloistReady)
	ready.Snapshot.Receivers = []spotify.Receiver{{Running: true}} // of the target without an ID
	crashed := view(true, true, spotify.SoloistReady)
	crashed.Snapshot.Receivers = []spotify.Receiver{{}}
	for _, tc := range []struct {
		name   string
		view   spotify.View
		target db.ListSpotifyTargetsRow
		want   appapi.SpotifySettingsTargetsState
	}{
		{"free and one speaker online", ready, db.ListSpotifyTargetsRow{SpeakerIds: ids(far, near)}, "visible"},
		{"its receiver is missing", view(true, true, spotify.SoloistReady), db.ListSpotifyTargetsRow{SpeakerIds: ids(near)}, "stopped"},
		{"its receiver does not run", crashed, db.ListSpotifyTargetsRow{SpeakerIds: ids(near)}, "stopped"},
		{"every speaker offline", ready, db.ListSpotifyTargetsRow{SpeakerIds: ids(far)}, "offline"},
		{"room without speakers", ready, db.ListSpotifyTargetsRow{}, "offline"},
		{"another session", ready, db.ListSpotifyTargetsRow{SpeakerIds: ids(near), InUse: true}, "busy"},
		{"another session while offline", ready, db.ListSpotifyTargetsRow{SpeakerIds: ids(far), InUse: true}, "busy"},
		{"its own Spotify session", ready, db.ListSpotifyTargetsRow{SpeakerIds: ids(near), InUse: true, Playing: true}, "playing"},
		{"service not reachable", view(false, true, spotify.SoloistReady), db.ListSpotifyTargetsRow{SpeakerIds: ids(near), InUse: true, Playing: true}, "stopped"},
		{"no key", view(true, false, spotify.SoloistReady), db.ListSpotifyTargetsRow{SpeakerIds: ids(near)}, "stopped"},
		{"still downloading", view(true, true, spotify.SoloistDownloading), db.ListSpotifyTargetsRow{SpeakerIds: ids(near)}, "stopped"},
		{"build expired", view(true, true, spotify.SoloistExpired), db.ListSpotifyTargetsRow{SpeakerIds: ids(near), InUse: true}, "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := spotifyTargetState(tc.view, tc.target, online); got != tc.want {
				t.Errorf("state = %s, want %s", got, tc.want)
			}
		})
	}
}
