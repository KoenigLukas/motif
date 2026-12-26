package httpapi

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// logNodeFailure logs a failed node call of operation op to speaker at
// Warn ("node call failed", with the failure's kind, status and node code)
// and returns it as a *nodes.CallError (nodes.CallErrorOf). A failed call does not
// change the online state (FR-DISC-004).
func (s *appServer) logNodeFailure(ctx context.Context, op string, speaker uuid.UUID, err error) *nodes.CallError {
	ce := nodes.CallErrorOf(op, err)
	s.log.LogAttrs(ctx, slog.LevelWarn, "node call failed",
		slog.String("operation", op), slog.String("speaker_id", speaker.String()),
		slog.String("kind", ce.Kind.String()), slog.Int("status", ce.Status), slog.String("code", ce.Code), slog.String("error", ce.Error()))
	return ce
}

// nodeFailures logs each failed call of op (logNodeFailure) and adds its
// speaker to speakers. It reports whether every failure was a timeout (true
// for none) and the node error code for the message, "" when no node sent
// one: the first code other than speaker_busy, else speaker_busy. So a busy
// member (which the coordinator may also refuse from its status before the
// prepare) never hides another member's real fault, such as output_unknown
// or media_client_version_mismatch (FEAT-053).
func (s *appServer) nodeFailures(ctx context.Context, op string, failed []playback.Result, speakers *[]pgtype.UUID) (allTimeouts bool, code string) {
	allTimeouts = true
	for _, r := range failed {
		ce := s.logNodeFailure(ctx, op, r.SpeakerID, r.Err)
		allTimeouts = allTimeouts && ce.Kind == nodes.FailTimeout
		if ce.Code != "" && (code == "" || code == string(errcode.SpeakerBusy)) {
			code = ce.Code
		}
		*speakers = append(*speakers, pgtype.UUID{Bytes: r.SpeakerID, Valid: true})
	}
	return allTimeouts, code
}
