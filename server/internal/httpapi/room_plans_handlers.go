package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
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
	implementApp("getRoomPlan", "putRoomPlan", "deleteRoomPlan", "setSpeakerPosition", "clearSpeakerPosition",
		"setRoomSpeakerPosition", "clearRoomSpeakerPosition")
}

// Room plans and speaker positions (FR-ROOM-010, FR-SPKR-009, D-105,
// NFR-PERM-001).

func (e apiError) VisitGetRoomPlanResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitPutRoomPlanResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteRoomPlanResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitSetSpeakerPositionResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitClearSpeakerPositionResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitSetRoomSpeakerPositionResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitClearRoomSpeakerPositionResponse(w http.ResponseWriter) error {
	return e.write(w)
}

func (a jsonOK) VisitGetRoomPlanResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitPutRoomPlanResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetSpeakerPositionResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetRoomSpeakerPositionResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (noContent) VisitDeleteRoomPlanResponse(w http.ResponseWriter) error {
	return noContent{}.write(w)
}
func (noContent) VisitClearSpeakerPositionResponse(w http.ResponseWriter) error {
	return noContent{}.write(w)
}
func (noContent) VisitClearRoomSpeakerPositionResponse(w http.ResponseWriter) error {
	return noContent{}.write(w)
}

var (
	errPositionForbidden = apiError{code: errcode.Forbidden, msg: "This needs the right to manage the speaker and its room."}
	errSpeakerNotInRoom  = apiError{code: errcode.SpeakerNotInRoom, msg: "The speaker is not assigned to this room."}
)

type planPositionJSON struct {
	SpeakerID openapi_types.UUID `json:"speakerId"`
	X         int32              `json:"x"`
	Y         int32              `json:"y"`
}

type planJSON struct {
	RoomID    openapi_types.UUID `json:"roomId"`
	Width     int32              `json:"width"`
	Height    int32              `json:"height"`
	Positions []planPositionJSON `json:"positions"`
}

// planBody reads a room's plan with the positions of the speakers the caller
// can see (FR-ROOM-010). ok is false when the room has no plan.
func planBody(ctx context.Context, q *db.Queries, c Caller, room pgtype.UUID) (body planJSON, ok bool, err error) {
	p, err := q.GetRoomPlan(ctx, room)
	if errors.Is(err, pgx.ErrNoRows) {
		return body, false, nil
	} else if err != nil {
		return body, false, err
	}
	rows, err := q.ListRoomPlanPositions(ctx, room)
	if err != nil {
		return body, false, err
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.SpeakerID
	}
	rights, err := RightsOn(q).Speakers(ctx, c, ids)
	if err != nil {
		return body, false, err
	}
	body = planJSON{RoomID: room.Bytes, Width: p.Width, Height: p.Height, Positions: []planPositionJSON{}}
	for _, r := range rows {
		if sr := rights[r.SpeakerID]; sr.Exists && sr.Use {
			body.Positions = append(body.Positions, planPositionJSON{SpeakerID: r.SpeakerID.Bytes, X: r.X, Y: r.Y})
		}
	}
	return body, true, nil
}

// GetRoomPlan reads the plan (getRoomPlan; FR-ROOM-010, FR-SPKR-009). No Use
// on the room is 404, as is a room without a plan. Positions are listed for
// the member speakers the caller can use only.
func (s *appServer) GetRoomPlan(ctx context.Context, req appapi.GetRoomPlanRequestObject) (appapi.GetRoomPlanResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	// One snapshot for the rights, the plan and the positions, so a resize
	// in between cannot return positions outside the returned size.
	body, fail := readFound(ctx, s, "getRoomPlan", func(ctx context.Context, q *db.Queries) (planJSON, bool, error) {
		ir, err := RightsOn(q).Room(ctx, c, id)
		if err != nil || !ir.Exists || !ir.Use {
			return planJSON{}, false, err
		}
		return planBody(ctx, q, c, id)
	})
	if fail != nil {
		return *fail, nil
	}
	return jsonOK{body: body}, nil
}

// PutRoomPlan creates or resizes the plan (putRoomPlan; FR-ROOM-010, D-105).
// The room is locked first (the server's lock order: room, then speakers).
// No Use is 404, Use without Manage 403. Shrinking the plan deletes the
// positions outside the new rectangle (the contract, data model). After the
// commit `roomPlan` changed goes to the room's audience.
func (s *appServer) PutRoomPlan(ctx context.Context, req appapi.PutRoomPlanRequestObject) (appapi.PutRoomPlanResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs a body.", FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	var bad []FieldProblem
	if req.Body.Width < appapi.RuleRoomPlanSizeWidthMinimum || req.Body.Width > appapi.RuleRoomPlanSizeWidthMaximum {
		bad = append(bad, FieldProblem{Field: "/width", Problem: ProblemOutOfRange})
	}
	if req.Body.Height < appapi.RuleRoomPlanSizeHeightMinimum || req.Body.Height > appapi.RuleRoomPlanSizeHeightMaximum {
		bad = append(bad, FieldProblem{Field: "/height", Problem: ProblemOutOfRange})
	}
	if len(bad) > 0 {
		return fieldErrors(errcode.ValidationFailed, "Width and height must be 1 to 10000 centimetres.", bad...), nil
	}
	const op = "putRoomPlan"
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockRoom(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	ir, err := RightsOn(q).Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errRoomManageDenied, nil
	}
	w, h := int32(req.Body.Width), int32(req.Body.Height) //nolint:gosec // checked above: 1 to 10000
	if err := q.UpsertRoomPlan(dctx, db.UpsertRoomPlanParams{RoomID: id, Width: w, Height: h, Now: s.now()}); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if _, err := q.DeletePositionsOutsidePlan(dctx, db.DeletePositionsOutsidePlanParams{RoomID: id, Width: w, Height: h}); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	body, _, err := planBody(dctx, q, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	aud, err := audience.Room(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceRoomPlan, store.UUIDOf(id)), aud)
	return jsonOK{body: body}, nil
}

// DeleteRoomPlan deletes the plan and its positions (deleteRoomPlan;
// FR-ROOM-010). The room is locked first. No Use is 404, Use without Manage
// 403; a room without a plan answers 204 and tells no one. After the commit
// `roomPlan` deleted goes to the room's audience.
func (s *appServer) DeleteRoomPlan(ctx context.Context, req appapi.DeleteRoomPlanRequestObject) (appapi.DeleteRoomPlanResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	const op = "deleteRoomPlan"
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockRoom(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	ir, err := RightsOn(q).Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errRoomManageDenied, nil
	}
	aud, err := audience.Room(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	n, err := q.DeleteRoomPlan(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if n > 0 {
		s.publish(ctx, events.Deleted(events.ResourceRoomPlan, store.UUIDOf(id)), aud)
	}
	return appapi.DeleteRoomPlan204Response{}, nil
}

// lockSpeakerForPosition runs the shared custom rule of setSpeakerPosition and
// clearSpeakerPosition inside tx (FR-SPKR-009, NFR-PERM-001) in the server's
// lock order, room first: it reads the speaker's room without a lock, locks
// that room FOR NO KEY UPDATE (this does not block updateSpeaker's key-share
// lock but does block deleteRoom), then locks the speaker row and checks the
// room is still the same; if it moved meanwhile, it starts again (at most
// three rounds, then 404). It answers: an unknown or unusable speaker 404, a
// speaker without Manage 403, a speaker without a room 400
// validation_failed, a room the caller cannot manage 403. A nil answer means
// the caller may edit the position of the speaker in room.
func lockSpeakerForPosition(ctx context.Context, tx pgx.Tx, c Caller, speaker pgtype.UUID) (room pgtype.UUID, deny *apiError, err error) {
	for range 3 {
		// One savepoint per round: a restart rolls back to it, which drops
		// the row locks the round took. Without that, the next round would
		// lock a room while still holding the speaker row (speaker before
		// room) and could deadlock with deleteRoom or changeRoomMembers.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return room, nil, err
		}
		var retry bool
		room, deny, retry, err = positionRound(ctx, sp, c, speaker)
		if err != nil || retry {
			if rbErr := sp.Rollback(ctx); err == nil {
				err = rbErr
			}
			if err != nil {
				return room, nil, err
			}
			continue
		}
		return room, deny, sp.Commit(ctx) // releases the savepoint, keeps the locks
	}
	return room, &errNotFound, nil
}

// positionRound is one round of lockSpeakerForPosition inside a savepoint;
// retry asks for a new round (the room moved or was deleted meanwhile).
func positionRound(ctx context.Context, sp pgx.Tx, c Caller, speaker pgtype.UUID) (room pgtype.UUID, deny *apiError, retry bool, err error) {
	q := db.New(sp)
	rt := RightsOn(q)
	room, err = q.SpeakerRoomOf(ctx, speaker)
	if errors.Is(err, pgx.ErrNoRows) {
		return room, &errNotFound, false, nil
	} else if err != nil {
		return room, nil, false, err
	}
	if room.Valid {
		if _, err := q.LockRoomShared(ctx, room); errors.Is(err, pgx.ErrNoRows) {
			return room, nil, true, nil // deleted meanwhile
		} else if err != nil {
			return room, nil, false, err
		}
	}
	rows, err := q.LockAdoptedSpeakersRooms(ctx, []pgtype.UUID{speaker})
	if err != nil {
		return room, nil, false, err
	}
	if len(rows) == 0 {
		return room, &errNotFound, false, nil
	}
	if rows[0].RoomID != room {
		return room, nil, true, nil
	}
	sr, err := rt.Speaker(ctx, c, speaker)
	if err != nil {
		return room, nil, false, err
	}
	switch {
	case !sr.Exists || !sr.Use:
		return room, &errNotFound, false, nil
	case !sr.Manage:
		return room, &errPositionForbidden, false, nil
	case !room.Valid:
		e := fieldErrors(errcode.ValidationFailed, "The speaker is not assigned to a room, so it has no plan to be placed on.",
			FieldProblem{Field: "", Problem: ProblemUnknownRoom})
		return room, &e, false, nil
	}
	rr, err := rt.Room(ctx, c, room)
	if err != nil {
		return room, nil, false, err
	}
	if !rr.Manage {
		return room, &errPositionForbidden, false, nil
	}
	return room, nil, false, nil
}

// SetSpeakerPosition places or moves a speaker on its room's plan
// (setSpeakerPosition; FR-SPKR-009, FR-ROOM-010). The rule is in
// lockSpeakerForPosition; then a room without a plan or a point outside the
// rectangle (0 to width and 0 to height, the edges included) is 400
// validation_failed. After the commit `roomPlan` changed goes to the room's
// audience.
func (s *appServer) SetSpeakerPosition(ctx context.Context, req appapi.SetSpeakerPositionRequestObject) (appapi.SetSpeakerPositionResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if bad := checkPositionBody(req.Body); bad != nil {
		return *bad, nil
	}
	const op = "setSpeakerPosition"
	sid := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	room, deny, err := lockSpeakerForPosition(dctx, tx, c, sid)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if deny != nil {
		return *deny, nil
	}
	noPlan := fieldErrors(errcode.ValidationFailed, "The speaker's room has no plan.",
		FieldProblem{Field: "", Problem: ProblemRequired})
	if refused, err := placeOnPlan(dctx, q, room, sid, *req.Body, noPlan); err != nil {
		return s.storeFailure(ctx, op, err), nil
	} else if refused != nil {
		return *refused, nil
	}
	aud, err := audience.Room(dctx, q, room)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceRoomPlan, store.UUIDOf(room)), aud)
	return jsonOK{body: appapi.PlanPosition{X: req.Body.X, Y: req.Body.Y}}, nil
}

// ClearSpeakerPosition clears a speaker's position (clearSpeakerPosition;
// FR-SPKR-009). The same rule as setSpeakerPosition; clearing an absent
// position answers 204 and tells no one. The speaker stays a room member.
func (s *appServer) ClearSpeakerPosition(ctx context.Context, req appapi.ClearSpeakerPositionRequestObject) (appapi.ClearSpeakerPositionResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	const op = "clearSpeakerPosition"
	sid := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	room, deny, err := lockSpeakerForPosition(dctx, tx, c, sid)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if deny != nil {
		return *deny, nil
	}
	n, err := q.DeleteSpeakerPosition(dctx, sid)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	var aud events.Audience
	if n > 0 {
		if aud, err = audience.Room(dctx, q, room); err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if n > 0 {
		s.publish(ctx, events.Changed(events.ResourceRoomPlan, store.UUIDOf(room)), aud)
	}
	return appapi.ClearSpeakerPosition204Response{}, nil
}

// checkPositionBody checks a position body against the largest plan (0 to
// 10000 centimetres on each axis, D-105); nil when it passes.
func checkPositionBody(body *appapi.PlanPosition) *apiError {
	if body == nil {
		e := fieldErrors(errcode.ValidationFailed, "The request needs a body.", FieldProblem{Field: "", Problem: ProblemRequired})
		return &e
	}
	var bad []FieldProblem
	if body.X < appapi.RulePlanPositionXMinimum || body.X > appapi.RulePlanPositionXMaximum {
		bad = append(bad, FieldProblem{Field: "/x", Problem: ProblemOutOfRange})
	}
	if body.Y < appapi.RulePlanPositionYMinimum || body.Y > appapi.RulePlanPositionYMaximum {
		bad = append(bad, FieldProblem{Field: "/y", Problem: ProblemOutOfRange})
	}
	if len(bad) > 0 {
		e := fieldErrors(errcode.ValidationFailed, "The position must be 0 to 10000 centimetres on each axis.", bad...)
		return &e
	}
	return nil
}

// placeOnPlan stores speaker's position on room's plan for a body that
// checkPositionBody passed. It locks the plan, so a resize and a placement
// take turns; a room without a plan answers noPlan, and a point outside the
// rectangle (0 to width and 0 to height, the edges included) 400
// validation_failed.
func placeOnPlan(ctx context.Context, q *db.Queries, room, speaker pgtype.UUID, pos appapi.PlanPosition, noPlan apiError) (*apiError, error) {
	plan, err := q.LockRoomPlan(ctx, room)
	if errors.Is(err, pgx.ErrNoRows) {
		return &noPlan, nil
	} else if err != nil {
		return nil, err
	}
	x, y := int32(pos.X), int32(pos.Y) //nolint:gosec // checkPositionBody: 0 to 10000
	var problems []FieldProblem
	if x > plan.Width {
		problems = append(problems, FieldProblem{Field: "/x", Problem: ProblemOutOfRange})
	}
	if y > plan.Height {
		problems = append(problems, FieldProblem{Field: "/y", Problem: ProblemOutOfRange})
	}
	if len(problems) > 0 {
		e := fieldErrors(errcode.ValidationFailed, "The position lies outside the room plan.", problems...)
		return &e, nil
	}
	return nil, q.UpsertSpeakerPosition(ctx, db.UpsertSpeakerPositionParams{SpeakerID: speaker, RoomID: room, X: x, Y: y})
}

// lockRoomSpeaker runs the custom rule of setRoomSpeakerPosition and
// clearRoomSpeakerPosition (FR-SPKR-009, D-206, NFR-PERM-001) in the
// server's lock order: the room FOR NO KEY UPDATE, then the speaker row, so
// the speaker can neither leave nor join the room before the commit. A room
// or speaker the caller cannot use (or that does not exist) is 404, either
// one without Manage 403, a speaker assigned to another room or to none 409
// speaker_not_in_room. A nil answer means the caller may edit the speaker's
// position on the room's plan.
func lockRoomSpeaker(ctx context.Context, q *db.Queries, c Caller, room, speaker pgtype.UUID) (*apiError, error) {
	if _, err := q.LockRoomShared(ctx, room); errors.Is(err, pgx.ErrNoRows) {
		return &errNotFound, nil
	} else if err != nil {
		return nil, err
	}
	rt := RightsOn(q)
	rr, err := rt.Room(ctx, c, room)
	if err != nil {
		return nil, err
	}
	if !rr.Exists || !rr.Use {
		return &errNotFound, nil
	}
	rows, err := q.LockAdoptedSpeakersRooms(ctx, []pgtype.UUID{speaker})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return &errNotFound, nil
	}
	sr, err := rt.Speaker(ctx, c, speaker)
	if err != nil {
		return nil, err
	}
	switch {
	case !sr.Exists || !sr.Use:
		return &errNotFound, nil
	case !rr.Manage || !sr.Manage:
		return &errPositionForbidden, nil
	case rows[0].RoomID != room:
		return &errSpeakerNotInRoom, nil
	}
	return nil, nil
}

// SetRoomSpeakerPosition places or moves a speaker on the named room's plan
// (setRoomSpeakerPosition; FR-SPKR-009, FR-ROOM-010, D-206). The rule is in
// lockRoomSpeaker; then a room without a plan is 404 and a point outside the
// plan 400 validation_failed (placeOnPlan). After the commit `roomPlan`
// changed goes to the room's audience.
func (s *appServer) SetRoomSpeakerPosition(ctx context.Context, req appapi.SetRoomSpeakerPositionRequestObject) (appapi.SetRoomSpeakerPositionResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if bad := checkPositionBody(req.Body); bad != nil {
		return *bad, nil
	}
	const op = "setRoomSpeakerPosition"
	room := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	sid := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if deny, err := lockRoomSpeaker(dctx, q, c, room, sid); err != nil {
		return s.storeFailure(ctx, op, err), nil
	} else if deny != nil {
		return *deny, nil
	}
	if refused, err := placeOnPlan(dctx, q, room, sid, *req.Body, errNotFound); err != nil {
		return s.storeFailure(ctx, op, err), nil
	} else if refused != nil {
		return *refused, nil
	}
	aud, err := audience.Room(dctx, q, room)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceRoomPlan, store.UUIDOf(room)), aud)
	return jsonOK{body: appapi.PlanPosition{X: req.Body.X, Y: req.Body.Y}}, nil
}

// ClearRoomSpeakerPosition clears a speaker's position on the named room's
// plan (clearRoomSpeakerPosition; FR-SPKR-009, D-206). The rule is in
// lockRoomSpeaker; then a room without a plan is 404. Clearing an absent
// position answers 204 and tells no one; the speaker stays a room member.
func (s *appServer) ClearRoomSpeakerPosition(ctx context.Context, req appapi.ClearRoomSpeakerPositionRequestObject) (appapi.ClearRoomSpeakerPositionResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	const op = "clearRoomSpeakerPosition"
	room := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	sid := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if deny, err := lockRoomSpeaker(dctx, q, c, room, sid); err != nil {
		return s.storeFailure(ctx, op, err), nil
	} else if deny != nil {
		return *deny, nil
	}
	if _, err := q.LockRoomPlan(dctx, room); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	n, err := q.DeleteSpeakerPosition(dctx, sid)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	var aud events.Audience
	if n > 0 {
		if aud, err = audience.Room(dctx, q, room); err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if n > 0 {
		s.publish(ctx, events.Changed(events.ResourceRoomPlan, store.UUIDOf(room)), aud)
	}
	return appapi.ClearRoomSpeakerPosition204Response{}, nil
}
