package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Limits of the remembered phones (FR-AUDIO-024, data-model.md
// remembered_phones). The per-speaker limit is also the longest list
// CaptureSettings.phones takes.
const (
	MaxPhonesPerUserAndSpeaker = 5
	MaxPhonesPerSpeaker        = 100
)

// ErrPhoneOfAnotherUser is RememberPhone's refusal: the node's phone ID is
// remembered for another user on that speaker.
var ErrPhoneOfAnotherUser = errors.New("store: the phone is remembered for another user on this speaker")

// ErrPhoneOwnerGone is RememberPhone's refusal: the user is deleted or being
// deleted.
var ErrPhoneOwnerGone = errors.New("store: the phone's user is gone")

// ErrPhoneForgotten is RememberPhone's refusal: the phone connected without a
// comparison and is not remembered for the user, so it was forgotten since the
// session started.
var ErrPhoneForgotten = errors.New("store: the phone is not remembered")

// PhoneUse is one connection of a phone to a speaker in a user's session.
type PhoneUse struct {
	UserID, SpeakerID pgtype.UUID
	NodePhoneID       pgtype.UUID // SessionEvent.phone.phoneId
	Name              *string     // nil when the phone gives none; never log it
	At                time.Time
	Compared          bool // the starter accepted a comparison in this session
}

// RememberPhone inserts the phone of u after a comparison, or marks it as used at u.At when the
// user already has it, and then drops the least recently used phones over the
// limits, never the one it wrote (FR-AUDIO-024). A phone of another user
// gives ErrPhoneOfAnotherUser, a user who is gone or being deleted
// ErrPhoneOwnerGone, and an unknown phone without a comparison
// ErrPhoneForgotten; each changes nothing and leaves the transaction usable.
//
// Call it in the transaction of source_connected, under the session lock: a
// speaker is in one live session at most, so that lock also keeps two writers
// from counting the same speaker's phones at once.
func RememberPhone(ctx context.Context, q *db.Queries, u PhoneUse) error {
	if _, err := q.LockPhoneOwner(ctx, u.UserID); errors.Is(err, pgx.ErrNoRows) {
		return ErrPhoneOwnerGone
	} else if err != nil {
		return fmt.Errorf("store: lock the phone's user: %w", err)
	}
	if !u.Compared {
		n, err := q.TouchRememberedPhone(ctx, db.TouchRememberedPhoneParams{
			Name: u.Name, Now: u.At, SpeakerID: u.SpeakerID, NodePhoneID: u.NodePhoneID, UserID: u.UserID,
		})
		if err != nil {
			return fmt.Errorf("store: mark the phone as used: %w", err)
		}
		if n == 0 {
			return ErrPhoneForgotten
		}
		return nil
	}
	newID, err := NewID()
	if err != nil {
		return err
	}
	id, err := q.UpsertRememberedPhone(ctx, db.UpsertRememberedPhoneParams{
		ID: newID, UserID: u.UserID, SpeakerID: u.SpeakerID, NodePhoneID: u.NodePhoneID, Name: u.Name, Now: u.At,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPhoneOfAnotherUser
	}
	if err != nil {
		return fmt.Errorf("store: remember phone: %w", err)
	}
	if err := q.TrimUserPhonesOnSpeaker(ctx, db.TrimUserPhonesOnSpeakerParams{
		SpeakerID: u.SpeakerID, UserID: u.UserID, KeepID: id, KeepOthers: MaxPhonesPerUserAndSpeaker - 1,
	}); err != nil {
		return fmt.Errorf("store: trim the user's phones: %w", err)
	}
	if err := q.TrimPhonesOnSpeaker(ctx, db.TrimPhonesOnSpeakerParams{
		SpeakerID: u.SpeakerID, KeepID: id, KeepOthers: MaxPhonesPerSpeaker - 1,
	}); err != nil {
		return fmt.Errorf("store: trim the speaker's phones: %w", err)
	}
	return nil
}
