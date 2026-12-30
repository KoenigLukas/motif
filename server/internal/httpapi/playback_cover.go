package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The cover of the song a phone plays (FR-AUDIO-023, ADR 0125): the capture
// node hands it over (uploadBluetoothCover) and everyone with Use on the
// session's origin reads it (getSessionCover). One picture per session, in
// memory, never decoded. Neither the picture nor its size is logged (D-243).
// The cover of a Spotify session stays in the Spotify service (spotifyCover).

func init() {
	implement(operations.Client, clientImplemented, []string{coverUploadOperation})
	implementApp(opSessionCover)
}

const opSessionCover = "getSessionCover"

var (
	errStaleTrack       = apiError{code: errcode.StaleTrack, msg: "The cover belongs to a song that is no longer the current one."}
	errUnsupportedCover = fieldErrors(errcode.ValidationFailed, "The cover must be a JPEG or PNG picture.",
		FieldProblem{Field: "/", Problem: ProblemUnsupportedImage})
)

func (e apiError) VisitUploadBluetoothCoverResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitGetSessionCoverResponse(w http.ResponseWriter) error      { return e.write(w) }

func (c coverNotModified) VisitGetSessionCoverResponse(w http.ResponseWriter) error {
	return c.VisitGetLibraryCoverResponse(w)
}

func (c coverImageResponse) VisitGetSessionCoverResponse(w http.ResponseWriter) error {
	return c.VisitGetLibraryCoverResponse(w)
}

// coverGate is captureGate plus what a cover needs: a connected phone (else
// 409 session_not_active) whose current song is trackID (else 409
// stale_track). A nil answer when the picture may be taken.
func (s *clientServer) coverGate(ctx context.Context, q *db.Queries, p clientapi.UploadBluetoothCoverParams, speakerID pgtype.UUID) *apiError {
	row, answer := s.captureGate(ctx, q, coverUploadOperation, p.SessionId, speakerID)
	switch {
	case answer != nil:
		return answer
	case !phoneConnected(row):
		return &errSessionNotActive.apiError
	case p.TrackId == uuid.Nil || s.sessions.BluetoothTrack(p.SessionId).ID != p.TrackId:
		return &errStaleTrack
	}
	return nil
}

// UploadBluetoothCover takes the cover of the current song from the capture
// node (uploadBluetoothCover; FR-AUDIO-023, FR-PLAY-007, D-243). The checks
// run before the body is read, so a refused node sends nothing into memory,
// and again under the session lock once it has arrived: a song that changed
// meanwhile never gets the picture. No lock is held while the body is read.
// Its size is bounded by the router (maxCoverUploadBytes).
func (s *clientServer) UploadBluetoothCover(ctx context.Context, req clientapi.UploadBluetoothCoverRequestObject) (clientapi.UploadBluetoothCoverResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return errNodeUnauthenticated.apiError, nil
	}
	p := req.Params
	if s.pool == nil || !s.runtimeID.Valid || p.RuntimeId != store.UUIDOf(s.runtimeID) {
		return errSessionNotActive.apiError, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	answer := s.coverGate(dctx, s.queries, p, node.SpeakerID)
	cancel()
	if answer != nil {
		return *answer, nil
	}
	var data []byte
	if req.Body != nil {
		var err error
		if data, err = io.ReadAll(req.Body); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return apiError{code: errcode.BodyTooLarge, msg: "The request body is too large."}, nil
			}
			return apiError{code: errcode.InvalidRequest, msg: "The request body could not be read."}, nil
		}
	}
	media := library.ImageType(data)
	if media == "" {
		return errUnsupportedCover, nil
	}
	if answer := s.storeCover(ctx, p, node.SpeakerID, playback.Cover{ID: uuid.New(), Media: media, Data: bytes.Clone(data)}); answer != nil {
		return *answer, nil
	}
	s.publishSession(ctx, p.SessionId)
	return clientapi.UploadBluetoothCover204Response{}, nil
}

// storeCover keeps the picture under the session lock, after the checks
// passed again; the lock orders it against every event and end of the
// session. Nothing is written to the database.
func (s *clientServer) storeCover(ctx context.Context, p clientapi.UploadBluetoothCoverParams, speakerID pgtype.UUID, c playback.Cover) *apiError {
	failed := func(err error) *apiError {
		e := s.storeFailure(ctx, coverUploadOperation, err)
		return &e
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return failed(err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	switch _, err := q.LockPlaybackSession(dctx, pgtype.UUID{Bytes: p.SessionId, Valid: true}); {
	case errors.Is(err, pgx.ErrNoRows):
		return &errSessionNotActive.apiError
	case err != nil:
		return failed(err)
	}
	if answer := s.coverGate(dctx, q, p, speakerID); answer != nil {
		return answer
	}
	if !s.sessions.SetCover(p.SessionId, p.TrackId, c) {
		return &errStaleTrack
	}
	return nil
}

// GetSessionCover serves the cover named by bluetoothTrack.coverId or
// spotifyTrack.coverId (getSessionCover; FR-AUDIO-023, FR-AUDIO-004,
// FR-PLAY-007). A session that is not live, a caller without Use on its
// origin, a phone that is not connected, a coverId that is not the current one
// and a picture the Spotify service does not give are all 404 not_found.
func (s *appServer) GetSessionCover(ctx context.Context, req appapi.GetSessionCoverRequestObject) (appapi.GetSessionCoverResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	r, err := s.queries.GetPlaybackSession(dctx, pgtype.UUID{Bytes: req.SessionId, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, opSessionCover, err), nil
	}
	p := r.PlaybackSession
	use, err := canUseOrigin(dctx, s.queries, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	if err != nil {
		return s.storeFailure(ctx, opSessionCover, err), nil
	}
	if !use || !playback.LiveLifecycle(p.Lifecycle) {
		return errNotFound, nil
	}
	fromSpotify := p.Source == string(appapi.SourceKindSpotify)
	cover, found := s.sessions.Cover(req.SessionId)
	if fromSpotify {
		found = s.spotifyCoverCurrent(req.SessionId, req.CoverId)
	} else {
		found = found && cover.ID == req.CoverId && phoneConnected(p)
	}
	if !found {
		return errNotFound, nil
	}
	etag := `"` + req.CoverId.String() + `"`
	if inm := requestInfoFrom(ctx).ifNoneMatch; inm != "" && etagMatches(inm, etag) {
		return coverNotModified{etag: etag}, nil
	}
	if fromSpotify {
		if cover, found = s.spotifyCover(ctx, req.SessionId, req.CoverId); !found {
			return errNotFound, nil
		}
	}
	ct := "image/jpeg"
	if cover.Media == library.MediaPNG {
		ct = "image/png"
	}
	return coverImageResponse{op: opSessionCover, media: ct, length: int64(len(cover.Data)), etag: etag,
		body: io.NopCloser(bytes.NewReader(cover.Data)), log: s.log, ctx: ctx}, nil
}
