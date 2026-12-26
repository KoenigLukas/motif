package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("listPlaybackSessions", "getPlaybackSession") }

const (
	opListSessions = "listPlaybackSessions"
	opGetSession   = "getPlaybackSession"
)

func (e apiError) VisitListPlaybackSessionsResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitGetPlaybackSessionResponse(w http.ResponseWriter) error   { return e.write(w) }

// pairingViewStatus is the App API status of an attempt: a bond the node
// reported shows as accepted until the source connects (D-194).
func pairingViewStatus(st playback.PairingStatus) appapi.PlaybackSessionBluetoothPairingStatus {
	switch st {
	case playback.PairingAccepted, playback.PairingPaired:
		return appapi.Accepted
	case playback.PairingFailed:
		return appapi.Failed
	}
	return appapi.AwaitingAnswer
}

// withPairing adds the Bluetooth pairing attempt of the session when the
// caller is the user who started it (FR-AUDIO-002); everybody else, also
// with Use on the origin, does not see it.
func (s *appServer) withPairing(out appapi.PlaybackSession, c Caller) appapi.PlaybackSession {
	a, ok := s.sessions.Pairing(out.Id, s.now())
	if !ok || !c.UserID.Valid || a.StarterUserID != store.UUIDOf(c.UserID) {
		return out
	}
	out.BluetoothPairing = &struct {
		AttemptId      common.Id                                    `json:"attemptId"` //nolint:revive // the generated type's field name
		ComparisonCode string                                       `json:"comparisonCode"`
		ExpiresAt      common.Timestamp                             `json:"expiresAt"`
		Status         appapi.PlaybackSessionBluetoothPairingStatus `json:"status"`
	}{AttemptId: a.AttemptID, ComparisonCode: a.ComparisonCode, ExpiresAt: a.ExpiresAt.UTC(), Status: pairingViewStatus(a.Status)}
	return out
}

// ListPlaybackSessions lists the live sessions whose origin the caller can
// use, oldest first (listPlaybackSessions; FR-PLAY-007). A session on an
// origin the caller cannot use is not listed, so its identity stays hidden.
// All of it is read in one snapshot (see GetPlaybackSession).
func (s *appServer) ListPlaybackSessions(ctx context.Context, _ appapi.ListPlaybackSessionsRequestObject) (appapi.ListPlaybackSessionsResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	items, fail := readTx(ctx, s, opListSessions, func(ctx context.Context, q *db.Queries) ([]appapi.PlaybackSession, error) {
		rows, err := q.ListPlaybackSessions(ctx)
		if err != nil {
			return nil, err
		}
		items := make([]appapi.PlaybackSession, 0, len(rows))
		for _, r := range rows {
			p := r.PlaybackSession
			use, err := canUseOrigin(ctx, q, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
			if err != nil {
				return nil, err
			}
			if !use {
				continue
			}
			out, err := s.buildSession(ctx, q, p.ID)
			if err != nil {
				return nil, err
			}
			items = append(items, s.withPairing(out, c))
		}
		return items, nil
	})
	if fail != nil {
		return *fail, nil
	}
	return appapi.ListPlaybackSessions200JSONResponse{Items: items}, nil
}

// GetPlaybackSession reads one session (getPlaybackSession; FR-PLAY-007).
// The router admits every signed-in caller, so Use on the origin is checked
// here: no session, or none the caller can use, is 404 and does not tell the
// two apart. The session and its members are read in one snapshot: a member
// that changes in between would show with the old incarnation, and the
// caller's next change would be refused as stale (BUG-082, D-067).
func (s *appServer) GetPlaybackSession(ctx context.Context, req appapi.GetPlaybackSessionRequestObject) (appapi.GetPlaybackSessionResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	out, fail := readFound(ctx, s, opGetSession, func(ctx context.Context, q *db.Queries) (appapi.PlaybackSession, bool, error) {
		out, err := s.buildSession(ctx, q, pgtype.UUID{Bytes: req.SessionId, Valid: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return out, false, nil
		} else if err != nil {
			return out, false, err
		}
		use, err := canUseOrigin(ctx, q, c, out.Origin)
		return out, use, err
	})
	if fail != nil {
		return *fail, nil
	}
	return appapi.GetPlaybackSession200JSONResponse(s.withPairing(out, c)), nil
}
