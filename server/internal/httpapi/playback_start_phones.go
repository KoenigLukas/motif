package httpapi

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The remembered phones of a Bluetooth start (FR-AUDIO-024, ADR 0143).

// capturePhones is CaptureSettings.phones of node-api.yaml: every phone
// remembered on the capture node's speaker, and those of the starter, last
// used first. Neither list is nil, since the contract takes no null.
type capturePhones = struct {
	Known   []common.Id `json:"known"`
	Starter []common.Id `json:"starter"`
}

// captureNode picks the member that receives the phone: the one that
// remembers the starter's last used phone, else the first (ADR 0143 point
// 8). members is not empty.
func captureNode(ctx context.Context, q *db.Queries, starter pgtype.UUID, members []pgtype.UUID) (pgtype.UUID, error) {
	id, err := q.SpeakerOfLastUsedPhone(ctx, db.SpeakerOfLastUsedPhoneParams{UserID: starter, SpeakerIds: members})
	if errors.Is(err, pgx.ErrNoRows) {
		return members[0], nil
	}
	return id, err
}

// readCapturePhones reads the phones the prepare of the capture node names.
func readCapturePhones(ctx context.Context, q *db.Queries, starter, speaker pgtype.UUID) (*capturePhones, error) {
	own, err := q.UserNodePhoneIDs(ctx, db.UserNodePhoneIDsParams{SpeakerID: speaker, UserID: starter})
	if err != nil {
		return nil, err
	}
	known, err := q.KnownNodePhoneIDs(ctx, speaker)
	if err != nil {
		return nil, err
	}
	return &capturePhones{Known: store.UUIDs(known), Starter: store.UUIDs(own)}, nil
}
