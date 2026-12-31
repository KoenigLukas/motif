package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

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
	implementApp("listRooms", "createRoom", "getRoom", "updateRoom", "deleteRoom")
}

// Rooms (FR-ROOM-001..004, FR-ROOM-009, FR-PERM-004, DR-ROOM-001,
// IR-ROOM-001, IR-ROOM-002, NFR-ROOM-001).

func (e apiError) VisitListRoomsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitCreateRoomResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitGetRoomResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitUpdateRoomResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteRoomResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListRoomsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitGetRoomResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitUpdateRoomResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitDeleteRoomResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// createdRoom answers 201 with the room and its Location.
type createdRoom struct {
	room appapi.Room
}

func (a createdRoom) VisitCreateRoomResponse(w http.ResponseWriter) error {
	w.Header().Set("Location", "/api/v1/rooms/"+a.room.Id.String())
	return writeJSON(w, http.StatusCreated, a.room)
}

var (
	errRoomManageDenied = apiError{code: errcode.Forbidden, msg: "This change needs the right to manage the room."}
	errRoomNameTaken    = apiError{code: errcode.NameTaken, msg: "Another room already has this name."}
)

// storedRoom is the stored part of a Room answer.
type storedRoom struct {
	ID          pgtype.UUID
	Name        string
	Description *string
	Symbol      *string
	FloorID     pgtype.UUID
	PlaceX      *int32 // PlaceX and PlaceZ are both nil or both set
	PlaceZ      *int32
	HasPlan     bool
}

// storedRoomOf is the stored part of a Room answer read by GetRoom.
func storedRoomOf(r db.GetRoomRow) storedRoom {
	return storedRoom{
		ID: r.ID, Name: r.Name, Description: r.Description, Symbol: r.Symbol,
		FloorID: r.FloorID, PlaceX: r.PlaceX, PlaceZ: r.PlaceZ, HasPlan: r.HasPlan,
	}
}

// storedRoomsOf is storedRoomOf for the rows of ListRoomsByID.
func storedRoomsOf(rows []db.ListRoomsByIDRow) []storedRoom {
	out := make([]storedRoom, len(rows))
	for i, r := range rows {
		out[i] = storedRoomOf(db.GetRoomRow(r))
	}
	return out
}

// floorIDOf is the floorId member of a Room answer: nil (absent) for a room
// on no floor.
func floorIDOf(id pgtype.UUID) *openapi_types.UUID {
	if !id.Valid {
		return nil
	}
	v := openapi_types.UUID(id.Bytes)
	return &v
}

// roomPlaceOf is the place member of a Room answer: nil (absent) while nobody put
// the room anywhere.
func roomPlaceOf(r storedRoom) *appapi.RoomPlace {
	if r.PlaceX == nil || r.PlaceZ == nil {
		return nil
	}
	return &appapi.RoomPlace{X: int(*r.PlaceX), Z: int(*r.PlaceZ)}
}

// buildRooms maps stored rooms to Room answers for the caller, reading the
// members of all of them in one query. Rights are the caller's on each room,
// read for all of them in one query too.
func (s *appServer) buildRooms(ctx context.Context, q *db.Queries, c Caller, rows []storedRoom) ([]appapi.Room, error) {
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	members := map[pgtype.UUID][]appapi.SpeakerRef{}
	memberIDs := map[pgtype.UUID][]pgtype.UUID{}
	var allMembers []pgtype.UUID
	if len(ids) > 0 {
		ms, err := q.RoomMembersOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			members[m.RoomID] = append(members[m.RoomID], appapi.SpeakerRef{
				Id: openapi_types.UUID(m.ID.Bytes), Name: m.Name, Online: s.liveness.Online(store.UUIDOf(m.ID)),
			})
			memberIDs[m.RoomID] = append(memberIDs[m.RoomID], m.ID)
			allMembers = append(allMembers, m.ID)
		}
	}
	pv, err := loadPlayback(ctx, q, c, allMembers)
	if err != nil {
		return nil, err
	}
	var rights map[pgtype.UUID]ItemRights
	if !c.IsAdmin {
		if rights, err = RightsOn(q).Rooms(ctx, c, ids); err != nil {
			return nil, err
		}
	}
	out := make([]appapi.Room, 0, len(rows))
	for _, r := range rows {
		ir := ItemRights{Exists: true, Use: true, Manage: c.IsAdmin}
		if !c.IsAdmin {
			ir = rights[r.ID]
		}
		m := members[r.ID]
		if m == nil {
			m = []appapi.SpeakerRef{}
		}
		own := appapi.Target{Kind: appapi.TargetKindRoom, Id: openapi_types.UUID(r.ID.Bytes)}
		pb, err := pv.summary(memberIDs[r.ID], &own, false)
		if err != nil {
			return nil, err
		}
		out = append(out, appapi.Room{
			Id: openapi_types.UUID(r.ID.Bytes), Name: r.Name, Description: r.Description,
			Symbol:  entitySymbol(r.Symbol),
			FloorId: floorIDOf(r.FloorID), Place: roomPlaceOf(r),
			Members: m, HasPlan: r.HasPlan,
			Playback: pb,
			Rights:   appapi.CallerRights{Use: ir.Use, Manage: ir.Manage},
		})
	}
	return out, nil
}

// ListRooms lists the rooms the caller may use, ordered by name (listRooms;
// FR-PERM-004, FR-ROOM-004): all rooms for an administrator, otherwise those
// within the caller's room grants.
func (s *appServer) ListRooms(ctx context.Context, _ appapi.ListRoomsRequestObject) (appapi.ListRoomsResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ids, err := RightsOn(s.queries).VisibleRoomIDs(dctx, c)
	if err != nil {
		return s.storeFailure(ctx, "listRooms", err), nil
	}
	rows, err := s.queries.ListRoomsByID(dctx, ids)
	if err != nil {
		return s.storeFailure(ctx, "listRooms", err), nil
	}
	items, err := s.buildRooms(dctx, s.queries, c, storedRoomsOf(rows))
	if err != nil {
		return s.storeFailure(ctx, "listRooms", err), nil
	}
	return jsonOK{body: appapi.ListRooms200JSONResponse{Items: items}}, nil
}

// CreateRoom creates a room (createRoom; FR-ROOM-001, FR-ROOM-011,
// DR-ROOM-001). The router has applied the admin rule.
func (s *appServer) CreateRoom(ctx context.Context, req appapi.CreateRoomRequestObject) (appapi.CreateRoomResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs a name.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	name := strings.TrimSpace(req.Body.Name)
	problems := validateName(name)
	var desc *string
	if d := req.Body.Description; d != nil && *d != "" {
		problems = append(problems, validateDescription(*d)...)
		desc = d
	}
	symbol, sp := validateSymbol(req.Body.Symbol)
	problems = append(problems, sp...)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	id, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, "createRoom", err), nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	floor := optionalUUID(req.Body.FloorId)
	_, failure := inTx(ctx, s, "createRoom", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (struct{}, error) {
		if ok, err := shareFloor(ctx, q, floor); err != nil {
			return struct{}{}, err
		} else if !ok {
			return struct{}{}, txRefusal(errUnknownFloor)
		}
		err := q.InsertRoom(ctx, db.InsertRoomParams{ID: id, Name: name, Description: desc, Symbol: symbol, FloorID: floor, Now: s.now()})
		if store.IsUniqueViolation(err, "rooms_name_lower_key") {
			err = txRefusal(errRoomNameTaken)
		}
		return struct{}{}, err
	})
	if failure != nil {
		return *failure, nil
	}
	rooms, err := s.buildRooms(dctx, s.queries, c, []storedRoom{{ID: id, Name: name, Description: desc, Symbol: symbol, FloorID: floor}})
	if err != nil {
		return s.storeFailure(ctx, "createRoom", err), nil
	}
	// The room is committed: a failed audience read is logged, not an
	// error of the request.
	if aud, err := audience.Room(dctx, s.queries, id); err != nil {
		s.storeFailure(ctx, "createRoom event audience", err)
	} else {
		s.publish(ctx, events.Changed(events.ResourceRoom, store.UUIDOf(id)), aud)
	}
	return createdRoom{room: rooms[0]}, nil
}

// GetRoom reads one room with its members (getRoom; FR-ROOM-004,
// FR-PERM-004). The router has applied use:room; the rights are read again
// here so that a room deleted or changed since answers 404.
func (s *appServer) GetRoom(ctx context.Context, req appapi.GetRoomRequestObject) (appapi.GetRoomResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ir, err := RightsOn(s.queries).Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "getRoom", err), nil
	}
	if !ir.Exists || !ir.Use {
		return errNotFound, nil
	}
	r, err := s.queries.GetRoom(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "getRoom", err), nil
	}
	rooms, err := s.buildRooms(dctx, s.queries, c, []storedRoom{storedRoomOf(r)})
	if err != nil {
		return s.storeFailure(ctx, "getRoom", err), nil
	}
	return jsonOK{body: rooms[0]}, nil
}

// UpdateRoom changes a room's name, description, symbol or floor (updateRoom;
// FR-ROOM-002, FR-ROOM-011, DR-ROOM-001, IR-ROOM-001, IR-ROOM-002, D-236).
// Omitted members stay unchanged, a null or empty description clears it, a
// null symbol clears the choice, a null floor takes the room off its floor. A
// room that changes its floor loses its place (trigger). In one transaction on
// the locked row, after the key-share lock of the new floor (the order of
// deleteFloor): no Use is 404 and Use without Manage 403 (404 before 403), field
// rules are 400 validation_failed, a name taken by another room 409
// name_taken; a refused request changes nothing. After the commit the room
// holders and administrators get `room` changed; a rename also gives the
// member speakers' audiences `speaker` changed, since their room reference
// shows the room name.
func (s *appServer) UpdateRoom(ctx context.Context, req appapi.UpdateRoomRequestObject) (appapi.UpdateRoomResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs at least one member.", FieldProblem{Field: "", Problem: ProblemEmpty}), nil
	}
	body := req.Body
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)

	floor := optionalUUID(body.FloorId)
	floorKnown, err := shareFloor(dctx, q, floor)
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	if _, err := q.LockRoom(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	ir, err := rt.Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errRoomManageDenied, nil
	}

	p := db.UpdateRoomParams{ID: id, Now: s.now()}
	var problems []FieldProblem
	if bodyHas(ctx, "name") {
		p.SetName = true
		if body.Name == nil {
			problems = append(problems, FieldProblem{Field: "/name", Problem: ProblemRequired})
		} else {
			p.Name = strings.TrimSpace(*body.Name)
			problems = append(problems, validateName(p.Name)...)
		}
	}
	if bodyHas(ctx, "description") {
		p.SetDescription = true
		if body.Description != nil && *body.Description != "" {
			problems = append(problems, validateDescription(*body.Description)...)
			p.Description = body.Description
		}
	}
	if bodyHas(ctx, "symbol") {
		var sp []FieldProblem
		p.SetSymbol = true
		p.Symbol, sp = validateSymbol(body.Symbol)
		problems = append(problems, sp...)
	}
	if bodyHas(ctx, "floorId") {
		p.SetFloor, p.FloorID = true, floor
		if !floorKnown {
			problems = append(problems, unknownFloor)
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	n, err := q.UpdateRoom(dctx, p)
	switch {
	case store.IsUniqueViolation(err, "rooms_name_lower_key"):
		return errRoomNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "updateRoom", err), nil
	case n == 0:
		return errNotFound, nil
	}
	r, err := q.GetRoom(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	rooms, err := s.buildRooms(dctx, q, c, []storedRoom{storedRoomOf(r)})
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	aud, err := audience.Room(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	type speakerEvent struct {
		id  pgtype.UUID
		aud events.Audience
	}
	var speakerEvents []speakerEvent
	if p.SetName {
		for _, m := range rooms[0].Members {
			sid := pgtype.UUID{Bytes: m.Id, Valid: true}
			sa, err := audience.Speaker(dctx, q, sid)
			if err != nil {
				return s.storeFailure(ctx, "updateRoom", err), nil
			}
			speakerEvents = append(speakerEvents, speakerEvent{sid, sa})
		}
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "updateRoom", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceRoom, store.UUIDOf(id)), aud)
	for _, e := range speakerEvents {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(e.id)), e.aud)
	}
	return jsonOK{body: rooms[0]}, nil
}

// DeleteRoom deletes a room (deleteRoom; FR-ROOM-003, FR-ROOM-009,
// NFR-ROOM-001). One transaction on the locked row: no Use is 404, Use
// without Manage 403; the audience snapshots of the room and of its member
// speakers are taken, then the room is deleted, which in the same statement
// drops its plan, positions and grants (cascade) and clears its speakers'
// room (ON DELETE SET NULL); any failure rolls everything back. After the
// commit `room` deleted goes to the former holders and the administrators,
// and `speaker` changed to each former member's audience (taken before the
// delete, so users who lost Use through the room re-read the speaker).
//
// A live session started from the room (its foreign key blocks the delete)
// is ended first (FR-ROOM-009, FR-PLAY-003): the transaction is rolled back,
// endSession runs with no lock held, and the deletion starts over, at most
// removalAttempts times; the caller has Use on the room, the session's
// origin, through Manage. The answer carries its stop result as
// stoppedSession. A member that refuses cleanup keeps the session and the
// room: 502 node_refused naming it.
func (s *appServer) DeleteRoom(ctx context.Context, req appapi.DeleteRoomRequestObject) (appapi.DeleteRoomResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	return removeWithRetry(ctx, s, "deleteRoom", c, startedOn(appapi.Target{Kind: appapi.TargetKindRoom, Id: req.RoomId}), func(stopped *appapi.StopResult) (appapi.DeleteRoomResponseObject, []pgtype.UUID, bool) {
		answer, sessions := s.deleteRoomOnce(ctx, c, id, stopped)
		return answer, sessions, answer != nil
	}), nil
}

// deleteRoomOnce is one pass of DeleteRoom: an answer, or the sessions to
// end before the next pass.
func (s *appServer) deleteRoomOnce(ctx context.Context, c Caller, id pgtype.UUID, stopped *appapi.StopResult) (appapi.DeleteRoomResponseObject, []pgtype.UUID) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)

	if _, err := q.LockRoom(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	ir, err := rt.Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errRoomManageDenied, nil
	}
	if sessions, err := q.SessionsOfOrigin(dctx, db.SessionsOfOriginParams{RoomID: id}); err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	} else if len(sessions) > 0 {
		return nil, sessions
	}

	roomAud, err := audience.Room(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	members, err := q.RoomSpeakerIDs(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	speakerAuds := make([]events.Audience, len(members))
	for i, m := range members {
		if speakerAuds[i], err = audience.Speaker(dctx, q, m); err != nil {
			return s.storeFailure(ctx, "deleteRoom", err), nil
		}
	}
	if n, err := q.DeleteRoom(dctx, id); err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	} else if n == 0 {
		return errNotFound, nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "deleteRoom", err), nil
	}
	s.publish(ctx, events.Deleted(events.ResourceRoom, store.UUIDOf(id)), roomAud)
	for i, m := range members {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(m)), speakerAuds[i])
	}
	return jsonOK{body: appapi.RemovalResult{StoppedSession: stopped}}, nil
}
