// Package playback holds the server's playback session state that is not in
// the database: the runtime ID of this server process and, per live session,
// the state that never outlives the process (owner decision 2026-11-21:
// sessions never survive a restart, so this state needs no table). The
// session rows themselves are in playback_sessions and session_members
// (internal/store/db, queries/playback.sql; DR-PLAY-001). The package has no
// HTTP code; the handlers of A5 use it.
package playback

import (
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store"
)

// NewRuntimeID returns a new runtime ID for this server process, a UUIDv7.
// The server calls it once at start and records it in every session it
// creates (playback_sessions.runtime_id); sessions with another runtime ID
// were left by an earlier process and are ended at startup (FR-PLAY-011,
// D-067).
func NewRuntimeID() (pgtype.UUID, error) { return store.NewID() }
