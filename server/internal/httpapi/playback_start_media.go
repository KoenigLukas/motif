package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// mediaEngine is the media engine every session uses (ADR 0069).
const mediaEngine = "snapcast"

// newMediaClientID returns 128 bits from the cryptographic random source as
// 32 lowercase hex digits (IR-AUDIO-002). The ID lets a LAN host receive the
// session's audio, so it is never logged.
func newMediaClientID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("media client ID: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// issueMediaClientIDs issues a distinct media client ID for every member and
// returns them by speaker ID with the transport document that stores them.
func issueMediaClientIDs(members []db.LockSessionCandidatesRow) (map[pgtype.UUID]string, []byte, error) {
	speakers := make([]uuid.UUID, len(members))
	for i, m := range members {
		speakers[i] = store.UUIDOf(m.ID)
	}
	doc := playback.SessionTransport{Engine: mediaEngine}
	if err := doc.AddMembers(newMediaClientID, speakers...); err != nil {
		return nil, nil, err
	}
	ids := make(map[pgtype.UUID]string, len(members))
	for i, m := range members {
		ids[m.ID] = doc.MediaClientIDs[speakers[i].String()]
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("session transport: %w", err)
	}
	return ids, raw, nil
}

// coordinator returns the node-side coordinator, telling every prepared node
// the configured media endpoint (audio.media_host, audio.media_port).
func (s *appServer) coordinator() *playback.Coordinator {
	return playback.NewCoordinator(s.nodeCaller, playback.WithMedia(s.audio.MediaHost, s.audio.MediaPort))
}
