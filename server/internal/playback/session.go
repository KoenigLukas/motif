package playback

import (
	"maps"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// Facts about a stored playback session row that the playback handlers and
// the background jobs share.

// LiveLifecycle reports whether a session in this lifecycle still takes
// renewals and events: stopping and ending are terminal (D-067).
func LiveLifecycle(l string) bool {
	return l == string(appapi.PlaybackSessionLifecycleStarting) || l == string(appapi.PlaybackSessionLifecycleActive)
}

// SessionOrigin is the Target a session started from (exactly one origin
// column is set).
func SessionOrigin(speaker, room, group pgtype.UUID) appapi.Target {
	switch {
	case room.Valid:
		return appapi.Target{Kind: appapi.TargetKindRoom, Id: openapi_types.UUID(room.Bytes)}
	case group.Valid:
		return appapi.Target{Kind: appapi.TargetKindSpeakerGroup, Id: openapi_types.UUID(group.Bytes)}
	}
	return appapi.Target{Kind: appapi.TargetKindSpeaker, Id: openapi_types.UUID(speaker.Bytes)}
}

// HasServerMedia reports whether a session of this source has server-side
// media: a snapserver stream and media clients, released at its end. Every
// source the server starts has.
func HasServerMedia(source string) bool {
	switch appapi.SourceKind(source) {
	case appapi.SourceKindFile, appapi.SourceKindBluetooth, appapi.SourceKindSpotify:
		return true
	}
	return false
}

// SessionTransport is the stored shape of playback_sessions.transport
// (contracts/data-model.md, D-184): the engine and one media client ID per
// member, keyed by speaker ID. It is written in the transaction that writes
// the member rows: the admission, and every later change of the members
// (FR-PLAY-013, D-245).
type SessionTransport struct {
	Engine         string            `json:"engine"`
	MediaClientIDs map[string]string `json:"mediaClientIds"`
}

// AddMembers issues a media client ID for each of the speakers with newID and
// stores it, distinct from every other ID of the session. A speaker that has
// one already gets a new one: it left and joins again. newID is the random
// source the start uses. On an error nothing is changed.
func (t *SessionTransport) AddMembers(newID func() (string, error), speakers ...uuid.UUID) error {
	ids := make(map[string]string, len(t.MediaClientIDs)+len(speakers))
	maps.Copy(ids, t.MediaClientIDs)
	used := make(map[string]bool, len(t.MediaClientIDs)+len(speakers))
	for _, id := range ids {
		used[id] = true
	}
	for _, sp := range speakers {
		id, err := newID()
		for err == nil && used[id] { // a repeat of 128 random bits is not expected; never store one
			id, err = newID()
		}
		if err != nil {
			return err
		}
		used[id] = true
		ids[sp.String()] = id
	}
	t.MediaClientIDs = ids
	return nil
}

// DropMembers removes the media client IDs of the speakers; one without an ID
// is ignored.
func (t *SessionTransport) DropMembers(speakers ...uuid.UUID) {
	for _, sp := range speakers {
		delete(t.MediaClientIDs, sp.String())
	}
}
