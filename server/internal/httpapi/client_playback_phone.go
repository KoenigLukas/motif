package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// validatePhone checks the phone member of a session event: only on
// source_connected, and optional there; the name within the contract's
// length (FR-AUDIO-024).
func validatePhone(ev *clientapi.SessionEvent) []FieldProblem {
	switch {
	case ev.Phone == nil:
		return nil
	case ev.Type != clientapi.SourceConnected:
		return []FieldProblem{{Field: "/phone", Problem: ProblemNotAllowed}}
	}
	return lengthProblem("/phone/name", ev.Phone.Name, clientapi.RuleSessionEventPhoneNameMinLength, clientapi.RuleSessionEventPhoneNameMaxLength)
}

// rememberPhone remembers the phone of a source_connected for the session's
// starter, in the event's transaction (FR-AUDIO-024, ADR 0143). A starter
// whose account is gone, a phone of another user, and one that connected
// without a comparison (compared) and is forgotten since the start are logged
// and leave the event as it is. The name is personal data and never reaches a log line.
func (s *clientServer) rememberPhone(ctx context.Context, q *db.Queries, p db.PlaybackSession, speakerID pgtype.UUID, ev *clientapi.SessionEvent, compared bool, now time.Time) error {
	skipped := func(reason string) {
		s.log.LogAttrs(ctx, slog.LevelWarn, "connected phone not remembered", slog.String("reason", reason),
			slog.String("speaker_id", store.UUIDOf(speakerID).String()), slog.String("session_id", store.UUIDOf(p.ID).String()))
	}
	if !p.StartedBy.Valid {
		skipped("the starter's account is deleted")
		return nil
	}
	use := store.PhoneUse{UserID: p.StartedBy, SpeakerID: speakerID, NodePhoneID: pgtype.UUID{Bytes: ev.Phone.PhoneId, Valid: true}, At: now, Compared: compared}
	// Never longer than the validated name; nothing left counts as no name.
	if name := library.TagText(storedText(ev.Phone.Name)); name != "" {
		use.Name = &name
	}
	err := store.RememberPhone(ctx, q, use)
	switch {
	case errors.Is(err, store.ErrPhoneOfAnotherUser):
		skipped("the phone is remembered for another user")
		return nil
	case errors.Is(err, store.ErrPhoneForgotten):
		skipped("the phone was not compared and is not remembered")
		return nil
	case errors.Is(err, store.ErrPhoneOwnerGone):
		skipped("the starter's account is deleted")
		return nil
	}
	return err
}
