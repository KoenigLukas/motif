package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("listPendingSpeakers", "adoptSpeaker", "rejectSpeaker")
}

// Adoption of pending speakers (FR-DISC-001, FR-DISC-002, DR-SPKR-001,
// IR-DISC-001, FR-APP-009). The router has applied the operations' rule
// (admin): other callers never reach these handlers (403 forbidden).

func (e apiError) VisitListPendingSpeakersResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitAdoptSpeakerResponse(w http.ResponseWriter) error        { return e.write(w) }
func (e apiError) VisitRejectSpeakerResponse(w http.ResponseWriter) error       { return e.write(w) }

func (a jsonOK) VisitListPendingSpeakersResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitAdoptSpeakerResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a noContent) VisitRejectSpeakerResponse(w http.ResponseWriter) error { return a.write(w) }

var (
	errPairingCodeInvalid = apiError{code: errcode.PairingCodeInvalid, msg: "The pairing code is wrong or has expired."}
	errSpeakerNotPending  = apiError{code: errcode.SpeakerNotPending, msg: "The speaker is no longer pending."}
	errSpeakerNameTaken   = apiError{code: errcode.NameTaken, msg: "Another speaker already has this name."}
)

// ListPendingSpeakers lists the pending speakers, oldest first, with the
// server control key fingerprint (listPendingSpeakers; FR-DISC-001,
// FR-APP-009). pairingCodeExpiresAt is null when no code was requested or it
// has expired.
func (s *appServer) ListPendingSpeakers(ctx context.Context, _ appapi.ListPendingSpeakersRequestObject) (appapi.ListPendingSpeakersResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListPendingSpeakers(dctx)
	if err != nil {
		return s.storeFailure(ctx, "listPendingSpeakers", err), nil
	}
	now := s.now()
	items := make([]appapi.PendingSpeaker, 0, len(rows))
	for _, r := range rows {
		it := appapi.PendingSpeaker{
			Id: openapi_types.UUID(r.ID.Bytes), PlaceholderName: r.Name, NodeIdentity: r.NodeIdentity,
			Address: r.Address.String(), FirstSeenAt: r.FirstSeenAt.UTC(),
		}
		if exp := r.PairingCodeExpiresAt; exp != nil && exp.After(now) {
			t := exp.UTC()
			it.PairingCodeExpiresAt = &t
		}
		items = append(items, it)
	}
	return jsonOK{body: appapi.ListPendingSpeakers200JSONResponse{Items: items, ServerControlFingerprint: s.controlFingerprint}}, nil
}

// normalizePairingCode turns what an administrator typed into the canonical
// form of newPairingCode ("7KQ2-M9XD"): spaces and hyphens are dropped, case
// is ignored, and the Crockford look-alikes O, I and L are read as 0, 1 and
// 1. It reports false when the result is not 8 characters of the alphabet.
func normalizePairingCode(typed string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(typed) {
		switch r {
		case '-', ' ':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", r) {
			return "", false
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) != 8 {
		return "", false
	}
	return s[:4] + "-" + s[4:], true
}

// AdoptSpeaker adopts a pending speaker (adoptSpeaker; FR-DISC-002,
// DR-SPKR-001, IR-DISC-001, FR-APP-009). The name is trimmed and must be 1
// to 100 characters. In one transaction the speaker row is locked
// (LockSpeakerForDecision), so two adoptions of it run one after the other
// and only the first can win. Then, in this order: no such speaker is 404
// not_found; one that is not pending 409 speaker_not_pending; a code that
// does not match the stored keyed hash (compared in constant time after
// normalizePairingCode) or is expired or absent is 400 pairing_code_invalid;
// an unknown roomId is 400 validation_failed (/roomId unknown_room). The
// update sets adopted, name, room and adopted_at and clears the code; a name
// taken by another adopted speaker (case-insensitive unique index) is 409
// name_taken, and the rollback leaves the speaker pending with its code.
// After the commit, administrators get pendingSpeaker deleted and the users
// with Use on the speaker (the snapshot of audience.Speaker) plus
// administrators get speaker changed. The node learns of the adoption
// through its pairing exchange, not through this answer.
func (s *appServer) AdoptSpeaker(ctx context.Context, req appapi.AdoptSpeakerRequestObject) (appapi.AdoptSpeakerResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil || s.keyed == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /name.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	var problems []FieldProblem
	name := strings.TrimSpace(req.Body.Name)
	problems = append(problems, validateName(name)...)
	typed := ""
	if req.Body.PairingCode == nil {
		problems = append(problems, FieldProblem{Field: "/pairingCode", Problem: ProblemRequired})
	} else {
		typed = *req.Body.PairingCode
		switch n := utf8.RuneCountInString(typed); {
		case n < appapi.RuleAdoptRequestPairingCodeMinLength:
			problems = append(problems, FieldProblem{Field: "/pairingCode", Problem: ProblemTooShort})
		case n > appapi.RuleAdoptRequestPairingCodeMaxLength:
			problems = append(problems, FieldProblem{Field: "/pairingCode", Problem: ProblemTooLong})
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	canonical, wellFormed := normalizePairingCode(typed)
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	var roomID pgtype.UUID
	if req.Body.RoomId != nil {
		roomID = pgtype.UUID{Bytes: *req.Body.RoomId, Valid: true}
	}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	state, err := q.LockSpeakerForDecision(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	if state.AdoptionState != "pending" {
		return errSpeakerNotPending, nil
	}
	now := s.now()
	// Always compare, so a malformed code costs the same as a wrong one.
	match := s.keyed.Equal(canonical, state.PairingCodeHmac)
	if !wellFormed || !match || state.PairingCodeHmac == nil || state.PairingCodeExpiresAt == nil || !state.PairingCodeExpiresAt.After(now) {
		return errPairingCodeInvalid, nil
	}
	var roomName string
	if roomID.Valid {
		roomName, err = q.GetRoomName(dctx, roomID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnknownRoom, nil
		} else if err != nil {
			return s.storeFailure(ctx, "adoptSpeaker", err), nil
		}
	}
	row, err := q.AdoptSpeaker(dctx, db.AdoptSpeakerParams{ID: id, Name: name, RoomID: roomID, Now: now})
	var pgErr *pgconn.PgError
	switch {
	case store.IsUniqueViolation(err, "speakers_name_lower_adopted_key"):
		return errSpeakerNameTaken, nil
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		return errUnknownRoom, nil // the room was deleted since the check
	case err != nil:
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	aud, err := audience.Speaker(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	s.log.InfoContext(ctx, "speaker adopted", "speaker_id", id.String())
	s.publish(ctx, events.Deleted(events.ResourcePendingSpeaker, store.UUIDOf(id)), events.Administrators())
	s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), aud)

	sp := appapi.Speaker{
		Id: openapi_types.UUID(row.ID.Bytes), Name: row.Name, Description: row.Description,
		Online: s.liveness.Online(store.UUIDOf(row.ID)), SavedVolume: int(row.SavedVolume),
		Playback: appapi.PlaybackSummary{State: appapi.PlaybackSummaryStateIdle},
		Rights:   appapi.CallerRights{Use: true, Manage: true},
	}
	var ra appapi.RoomAssignment
	if roomID.Valid {
		err = ra.FromRoomAssignment0(appapi.RoomAssignment0{
			State: "assigned", Room: appapi.RoomRef{Id: openapi_types.UUID(roomID.Bytes), Name: roomName},
		})
	} else {
		err = ra.FromRoomAssignment1(appapi.RoomAssignment1{State: "none"})
	}
	if err != nil {
		return s.storeFailure(ctx, "adoptSpeaker", err), nil
	}
	sp.RoomAssignment = ra
	return jsonOK{body: sp}, nil
}

var errUnknownRoom = fieldErrors(errcode.ValidationFailed, "No room has this ID.", FieldProblem{Field: "/roomId", Problem: ProblemUnknownRoom})

// RejectSpeaker rejects a pending speaker (rejectSpeaker; FR-DISC-002,
// FR-APP-009): adoption_state becomes rejected and the pairing code is
// cleared, under the same row lock as adoption. No such speaker is 404
// not_found, one that is not pending 409 speaker_not_pending. Administrators
// get pendingSpeaker deleted after the commit.
func (s *appServer) RejectSpeaker(ctx context.Context, req appapi.RejectSpeakerRequestObject) (appapi.RejectSpeakerResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "rejectSpeaker", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	state, err := q.LockSpeakerForDecision(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "rejectSpeaker", err), nil
	}
	if state.AdoptionState != "pending" {
		return errSpeakerNotPending, nil
	}
	if _, err := q.RejectSpeaker(dctx, db.RejectSpeakerParams{ID: id, Now: s.now()}); err != nil {
		return s.storeFailure(ctx, "rejectSpeaker", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "rejectSpeaker", err), nil
	}
	s.log.InfoContext(ctx, "speaker rejected", "speaker_id", id.String())
	s.publish(ctx, events.Deleted(events.ResourcePendingSpeaker, store.UUIDOf(id)), events.Administrators())
	return noContent{}, nil
}
