package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	implementApp("listFloors", "createFloor", "setFloorOrder", "updateFloor", "deleteFloor", "setRoomPlaces")
}

// Floors of the house and the places of rooms on them (FR-ROOM-011,
// FR-ROOM-012, DR-ROOM-002, ADR 0189). Every signed-in user reads the floors;
// the router has applied the admin rule of every change.

func (e apiError) VisitListFloorsResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitCreateFloorResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitSetFloorOrderResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitUpdateFloorResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitDeleteFloorResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitSetRoomPlacesResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListFloorsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetFloorOrderResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitUpdateFloorResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetRoomPlacesResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a noContent) VisitDeleteFloorResponse(w http.ResponseWriter) error { return a.write(w) }

// createdFloor answers 201 with the floor and its Location.
type createdFloor struct {
	floor appapi.Floor
}

func (a createdFloor) VisitCreateFloorResponse(w http.ResponseWriter) error {
	w.Header().Set("Location", "/api/v1/floors/"+a.floor.Id.String())
	return writeJSON(w, http.StatusCreated, a.floor)
}

// floorsLockKey is the key of the transaction-level advisory lock that
// createFloor, setFloorOrder, updateFloor and deleteFloor take first
// ("motifFLR"), so that no two floors get one position, no order leaves a floor
// out and a rename cannot deadlock with an order.
const floorsLockKey int64 = 0x6d6f746966464c52

var (
	unknownFloor      = FieldProblem{Field: "/floorId", Problem: ProblemUnknownItem}
	errUnknownFloor   = fieldErrors(errcode.ValidationFailed, "No floor has this ID.", unknownFloor)
	errFloorNameTaken = apiError{code: errcode.NameTaken, msg: "Another floor already has this name."}
)

// optionalUUID is the stored form of an optional ID: NULL for nil.
func optionalUUID(id *openapi_types.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}

// shareFloor keeps the floor a room is put on from being deleted until the
// transaction ends, and reports whether it exists; no floor (NULL) always
// does. Call it before a room is locked: deleteFloor locks the floor first.
func shareFloor(ctx context.Context, q *db.Queries, floor pgtype.UUID) (bool, error) {
	if !floor.Valid {
		return true, nil
	}
	found, err := q.KeyShareFloor(ctx, floor)
	return len(found) > 0, err //nolint:wrapcheck // callers pass it to storeFailure
}

// floorList is the FloorList answer of the stored floors.
func floorList(rows []db.ListFloorsRow) appapi.FloorList {
	items := make([]appapi.Floor, len(rows))
	for i, r := range rows {
		items[i] = appapi.Floor{Id: openapi_types.UUID(r.ID.Bytes), Name: r.Name}
	}
	return appapi.FloorList{Items: items}
}

// floorName reads the name of a floor body: trimmed, 1 to 100 characters.
func floorName(body *appapi.FloorName) (string, *apiError) {
	if body == nil {
		e := fieldErrors(errcode.ValidationFailed, "The request body needs a name.", FieldProblem{Field: "/name", Problem: ProblemRequired})
		return "", &e
	}
	name := strings.TrimSpace(body.Name)
	if problems := validateName(name); len(problems) > 0 {
		e := fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...)
		return "", &e
	}
	return name, nil
}

// publishFloor tells every signed-in user about a change of a floor.
func (s *appServer) publishFloor(ctx context.Context, id pgtype.UUID) {
	s.publish(ctx, events.Changed(events.ResourceFloor, store.UUIDOf(id)), events.SignedIn())
}

// ListFloors lists the floors, the lowest first (listFloors; FR-ROOM-011).
func (s *appServer) ListFloors(ctx context.Context, _ appapi.ListFloorsRequestObject) (appapi.ListFloorsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListFloors(dctx)
	if err != nil {
		return s.storeFailure(ctx, "listFloors", err), nil
	}
	return jsonOK{body: floorList(rows)}, nil
}

// CreateFloor adds a floor on top of the others (createFloor; FR-ROOM-011,
// DR-ROOM-002).
func (s *appServer) CreateFloor(ctx context.Context, req appapi.CreateFloorRequestObject) (appapi.CreateFloorResponseObject, error) {
	const op = "createFloor"
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	name, refusal := floorName(req.Body)
	if refusal != nil {
		return *refusal, nil
	}
	id, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	_, failure := inTx(ctx, s, op, pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (struct{}, error) {
		if err := q.LockFloors(ctx, floorsLockKey); err != nil {
			return struct{}{}, err
		}
		err := q.InsertFloor(ctx, db.InsertFloorParams{ID: id, Name: name, Now: s.now()})
		if store.IsUniqueViolation(err, "floors_name_lower_key") {
			err = txRefusal(errFloorNameTaken)
		}
		return struct{}{}, err
	})
	if failure != nil {
		return *failure, nil
	}
	s.publishFloor(ctx, id)
	return createdFloor{floor: appapi.Floor{Id: openapi_types.UUID(id.Bytes), Name: name}}, nil
}

// SetFloorOrder puts the floors in another order (setFloorOrder;
// FR-ROOM-011). The list must name every floor exactly once, else 400
// validation_failed and the order stays. Each floor that moved gets an event.
func (s *appServer) SetFloorOrder(ctx context.Context, req appapi.SetFloorOrderRequestObject) (appapi.SetFloorOrderResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /floorIds.", FieldProblem{Field: "/floorIds", Problem: ProblemRequired}), nil
	}
	if len(req.Body.FloorIds) > appapi.RuleFloorOrderFloorIdsMaxItems {
		return fieldErrors(errcode.ValidationFailed, "The request body names too many floors.", FieldProblem{Field: "/floorIds", Problem: ProblemTooLong}), nil
	}
	named, repeated := pgIDs("floorIds", &req.Body.FloorIds)
	type result struct {
		floors []db.ListFloorsRow
		moved  []pgtype.UUID
	}
	r, failure := inTx(ctx, s, "setFloorOrder", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (result, error) {
		if err := q.LockFloors(ctx, floorsLockKey); err != nil {
			return result{}, err
		}
		stored, err := q.ListFloors(ctx)
		if err != nil {
			return result{}, err
		}
		if problems := append(repeated, checkFloorOrder(stored, named)...); len(problems) > 0 {
			return result{}, txRefusal(fieldErrors(errcode.ValidationFailed, "floorIds must name every floor exactly once.", problems...))
		}
		var out result
		for i, f := range stored {
			if named.ids[i] != f.ID {
				out.moved = append(out.moved, named.ids[i])
			}
		}
		if len(out.moved) == 0 {
			out.floors = stored
			return out, nil
		}
		if err := q.SetFloorPositions(ctx, db.SetFloorPositionsParams{Ids: named.ids, Now: s.now()}); err != nil {
			return result{}, err
		}
		out.floors, err = q.ListFloors(ctx)
		return out, err
	})
	if failure != nil {
		return *failure, nil
	}
	for _, id := range r.moved {
		s.publishFloor(ctx, id)
	}
	return jsonOK{body: floorList(r.floors)}, nil
}

// checkFloorOrder compares the distinct IDs of an order with the stored
// floors: unknown_item at each ID that is no floor, required at /floorIds
// when a floor is left out.
func checkFloorOrder(stored []db.ListFloorsRow, named namedIDs) []FieldProblem {
	var problems []FieldProblem
	known := 0
	for i, id := range named.ids {
		if slices.ContainsFunc(stored, func(f db.ListFloorsRow) bool { return f.ID == id }) {
			known++
			continue
		}
		problems = append(problems, FieldProblem{Field: fmt.Sprintf("/%s/%d", named.member, named.idx[i]), Problem: ProblemUnknownItem})
	}
	if known < len(stored) {
		problems = append(problems, FieldProblem{Field: "/" + named.member, Problem: ProblemRequired})
	}
	return problems
}

// UpdateFloor renames a floor (updateFloor; FR-ROOM-011, DR-ROOM-002).
func (s *appServer) UpdateFloor(ctx context.Context, req appapi.UpdateFloorRequestObject) (appapi.UpdateFloorResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	name, refusal := floorName(req.Body)
	if refusal != nil {
		return *refusal, nil
	}
	id := pgtype.UUID{Bytes: req.FloorId, Valid: true}
	_, failure := inTx(ctx, s, "updateFloor", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (struct{}, error) {
		if err := q.LockFloors(ctx, floorsLockKey); err != nil {
			return struct{}{}, err
		}
		n, err := q.RenameFloor(ctx, db.RenameFloorParams{ID: id, Name: name, Now: s.now()})
		switch {
		case store.IsUniqueViolation(err, "floors_name_lower_key"):
			err = txRefusal(errFloorNameTaken)
		case err == nil && n == 0:
			err = txRefusal(errNotFound)
		}
		return struct{}{}, err
	})
	if failure != nil {
		return *failure, nil
	}
	s.publishFloor(ctx, id)
	return jsonOK{body: appapi.Floor{Id: req.FloorId, Name: name}}, nil
}

// DeleteFloor deletes a floor (deleteFloor; FR-ROOM-011, FR-ROOM-012). Its
// rooms stay, without a floor (ON DELETE SET NULL) and without a place
// (trigger). The floor is locked before its rooms, so no room joins it
// meanwhile. After the commit everyone learns of the floor, and the audience
// of each of its rooms of that room.
func (s *appServer) DeleteFloor(ctx context.Context, req appapi.DeleteFloorRequestObject) (appapi.DeleteFloorResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.FloorId, Valid: true}
	rooms, failure := inTx(ctx, s, "deleteFloor", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) ([]pendingEvent, error) {
		if err := q.LockFloors(ctx, floorsLockKey); err != nil {
			return nil, err
		}
		if _, err := q.LockFloor(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return nil, txRefusal(errNotFound)
		} else if err != nil {
			return nil, err
		}
		ids, err := q.LockFloorRooms(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := q.DeleteFloor(ctx, id); err != nil {
			return nil, err
		}
		return roomEvents(ctx, q, ids)
	})
	if failure != nil {
		return *failure, nil
	}
	s.publish(ctx, events.Deleted(events.ResourceFloor, store.UUIDOf(id)), events.SignedIn())
	for _, e := range rooms {
		s.publish(ctx, e.ev, e.aud)
	}
	return noContent{}, nil
}

// roomEvents returns a room changed event for each room and its audience, to
// publish after the commit.
func roomEvents(ctx context.Context, q *db.Queries, ids []pgtype.UUID) ([]pendingEvent, error) {
	out := make([]pendingEvent, 0, len(ids))
	for _, id := range ids {
		aud, err := audience.Room(ctx, q, id)
		if err != nil {
			return nil, err //nolint:wrapcheck // callers pass it to storeFailure
		}
		out = append(out, pendingEvent{events.Changed(events.ResourceRoom, store.UUIDOf(id)), aud})
	}
	return out, nil
}

// SetRoomPlaces arranges rooms on their floor, or the rooms without one, and
// changes the plan of those given a size (setRoomPlaces; FR-ROOM-010,
// FR-ROOM-012, ADR 0189). It changes the named rooms only, in one transaction.
// A room that has left floorId is skipped; an unknown floor or room and a room
// named twice are 400 validation_failed. Overlap is not judged. The answer is
// every room of that floor, ordered by name. After the commit the audience of each room learns of `room`, and of `roomPlan` where
// the plan changed (resizePlans).
func (s *appServer) SetRoomPlaces(ctx context.Context, req appapi.SetRoomPlacesRequestObject) (appapi.SetRoomPlacesResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /places.", FieldProblem{Field: "/places", Problem: ProblemRequired}), nil
	}
	if problems := checkRoomPlaces(req.Body); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	floor := optionalUUID(req.Body.FloorId)
	type result struct {
		rooms  []appapi.Room
		events []pendingEvent
	}
	r, failure := inTx(ctx, s, "setRoomPlaces", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (result, error) {
		if ok, err := shareFloor(ctx, q, floor); err != nil {
			return result{}, err
		} else if !ok {
			return result{}, txRefusal(errUnknownFloor)
		}
		p, resizes, err := lockPlacedRooms(ctx, q, floor, req.Body)
		if err != nil {
			return result{}, err
		}
		p.Now = s.now()
		if err := q.SetRoomPlaces(ctx, p); err != nil {
			return result{}, err
		}
		resized, err := resizePlans(ctx, q, p.Now, resizes)
		if err != nil {
			return result{}, err
		}
		ids, err := q.RoomIDsOnFloor(ctx, floor)
		if err != nil {
			return result{}, err
		}
		rows, err := q.ListRoomsByID(ctx, ids)
		if err != nil {
			return result{}, err
		}
		var out result
		if out.rooms, err = s.buildRooms(ctx, q, c, storedRoomsOf(rows)); err != nil {
			return result{}, err
		}
		if out.events, err = roomEvents(ctx, q, p.Ids); err != nil {
			return result{}, err
		}
		for _, id := range resized {
			aud, err := audience.Room(ctx, q, id)
			if err != nil {
				return result{}, err
			}
			out.events = append(out.events, pendingEvent{events.Changed(events.ResourceRoomPlan, store.UUIDOf(id)), aud})
		}
		return out, nil
	})
	if failure != nil {
		return *failure, nil
	}
	for _, e := range r.events {
		s.publish(ctx, e.ev, e.aud)
	}
	return jsonOK{body: appapi.SetRoomPlaces200JSONResponse{Items: r.rooms}}, nil
}

// checkRoomPlaces checks what needs no database: the number of places, a
// room named twice and the range of each place and size.
func checkRoomPlaces(body *appapi.RoomPlacesChange) []FieldProblem {
	switch n := len(body.Places); {
	case n < appapi.RuleRoomPlacesChangePlacesMinItems:
		return []FieldProblem{{Field: "/places", Problem: ProblemTooShort}}
	case n > appapi.RuleRoomPlacesChangePlacesMaxItems:
		return []FieldProblem{{Field: "/places", Problem: ProblemTooLong}}
	}
	var problems []FieldProblem
	seen := map[openapi_types.UUID]bool{}
	for i, p := range body.Places {
		if seen[p.RoomId] {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/places/%d/roomId", i), Problem: ProblemDuplicate})
		}
		seen[p.RoomId] = true
		if p.Size != nil {
			problems = append(problems, checkPlanSize(fmt.Sprintf("/places/%d/size", i), *p.Size)...)
		}
		if p.Place == nil {
			continue
		}
		if p.Place.X < appapi.RuleRoomPlaceXMinimum || p.Place.X > appapi.RuleRoomPlaceXMaximum {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/places/%d/place/x", i), Problem: ProblemOutOfRange})
		}
		if p.Place.Z < appapi.RuleRoomPlaceZMinimum || p.Place.Z > appapi.RuleRoomPlaceZMaximum {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/places/%d/place/z", i), Problem: ProblemOutOfRange})
		}
	}
	return problems
}

// lockPlacedRooms locks the rooms that a body checkRoomPlaces passed names,
// and returns the places of those that are on the floor, with the new sizes
// among them. A room that does not exist is refused.
func lockPlacedRooms(ctx context.Context, q *db.Queries, floor pgtype.UUID, body *appapi.RoomPlacesChange) (db.SetRoomPlacesParams, []planResize, error) {
	var p db.SetRoomPlacesParams
	var resizes []planResize
	named := make([]pgtype.UUID, len(body.Places))
	for i, pl := range body.Places {
		named[i] = pgtype.UUID{Bytes: pl.RoomId, Valid: true}
	}
	locked, err := q.LockRoomsForPlaces(ctx, named)
	if err != nil {
		return p, nil, err //nolint:wrapcheck // callers pass it to storeFailure
	}
	rooms := make(map[pgtype.UUID]db.LockRoomsForPlacesRow, len(locked))
	for _, r := range locked {
		rooms[r.ID] = r
	}
	var problems []FieldProblem
	for i, pl := range body.Places {
		room, exists := rooms[named[i]]
		switch {
		case !exists:
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/places/%d/roomId", i), Problem: ProblemUnknownRoom})
			continue
		case room.FloorID != floor:
			continue
		}
		var x, z int32
		if pl.Place != nil {
			x, z = int32(pl.Place.X), int32(pl.Place.Z) //nolint:gosec // in range (checkRoomPlaces)
		}
		p.Ids = append(p.Ids, named[i])
		p.Placed = append(p.Placed, pl.Place != nil)
		p.Xs = append(p.Xs, x)
		p.Zs = append(p.Zs, z)
		if pl.Size != nil {
			r := planResize{
				room:  named[i],
				width: int32(pl.Size.Width), height: int32(pl.Size.Height), //nolint:gosec // in range (checkRoomPlaces)
			}
			// Only a room with a place before and after keeps its speakers
			// where they stand; else both middles are (0, 0).
			if pl.Place != nil && room.PlaceX != nil && room.PlaceZ != nil {
				r.from, r.to = roomMiddle{*room.PlaceX, *room.PlaceZ}, roomMiddle{x, z}
			}
			resizes = append(resizes, r)
		}
	}
	if len(problems) > 0 {
		return p, nil, txRefusal(fieldErrors(errcode.ValidationFailed, "A room in places does not exist.", problems...))
	}
	return p, resizes, nil
}
