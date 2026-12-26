package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("changeRoomMembers") }

// Room membership from the room view (FR-ROOM-008, FR-SPKR-003, FR-ROOM-010,
// FR-PERM-004, NFR-PERM-001).

func (e apiError) VisitChangeRoomMembersResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitChangeRoomMembersResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

var errMembersForbidden = apiError{code: errcode.Forbidden, msg: "This needs the right to manage the room, every listed speaker and the previous room of every added speaker."}

// roomsPlaying is the 409 target_playing answer of changeRoomMembers,
// naming the session (FR-ROOM-008, details.sessionId).
type roomsPlaying struct{ session pgtype.UUID }

func (r roomsPlaying) VisitChangeRoomMembersResponse(w http.ResponseWriter) error {
	return writeTargetPlaying(w, "A session is playing on an affected room; its members cannot change meanwhile.", r.session)
}

// writeTargetPlaying answers 409 target_playing, naming the session when
// there is one to name.
func writeTargetPlaying(w http.ResponseWriter, msg string, session pgtype.UUID) error {
	var d *common.ErrorDetails
	if session.Valid {
		id := openapi_types.UUID(session.Bytes)
		d = &common.ErrorDetails{SessionId: &id}
	}
	writeErrorDetails(w, errcode.TargetPlaying, msg, d)
	return nil
}

// speakerPlaying is the 409 target_playing answer of updateSpeaker.
type speakerPlaying struct{ session pgtype.UUID }

func (r speakerPlaying) VisitUpdateSpeakerResponse(w http.ResponseWriter) error {
	return writeTargetPlaying(w, "A session is playing on an affected room; the speaker's room cannot change meanwhile.", r.session)
}

// ChangeRoomMembers adds speakers to or removes them from a room
// (changeRoomMembers; FR-ROOM-008, FR-SPKR-003, FR-ROOM-010, FR-PERM-004,
// NFR-PERM-001). The custom rule is checked here, in one transaction that
// locks the room, then the listed speakers (in ID order):
//
//  1. no room or no Use: 404; Use without Manage: 403 (FR-PERM-004);
//  2. a repeated ID (duplicate) or a speaker in both lists (in_both_lists):
//     400 validation_failed, pointing at the index in the body array;
//  3. a listed speaker that is no adopted speaker, or none the caller can
//     use: 400 (/addSpeakerIds/<n> or /removeSpeakerIds/<n>
//     unknown_speaker); one without Manage: 403;
//  4. an added speaker whose previous room the caller cannot manage: 403
//     (a speaker without a room, or already in this room, passes);
//  5. a session targeting this room or a previous room of an added speaker:
//     409 target_playing naming it (a speaker busy in a session that does not
//     target an affected room may still change room, FR-SPKR-003, D-054).
//
// Adding a speaker already in the room, and removing one that is not in it,
// change nothing. The request applies completely or not at all. A speaker
// whose room changes loses its plan position (the database trigger,
// FR-ROOM-010). After the commit: `room` changed for this room and each
// previous room, `speaker` changed for each moved speaker to its audiences
// before and after (its Use follows the room's grants, FR-PERM-007), and
// `roomPlan` changed for each room that lost a position.
func (s *appServer) ChangeRoomMembers(ctx context.Context, req appapi.ChangeRoomMembersRequestObject) (appapi.ChangeRoomMembersResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs a body.", FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	const op = "changeRoomMembers"
	id := pgtype.UUID{Bytes: req.RoomId, Valid: true}
	addN, addDup := pgIDs("addSpeakerIds", req.Body.AddSpeakerIds)
	removeN, removeDup := pgIDs("removeSpeakerIds", req.Body.RemoveSpeakerIds)
	add, remove := addN.ids, removeN.ids

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)

	// Lock order is room first, then speakers in ID order, as deleteRoom
	// (its delete row-locks the member speakers). The room lock is FOR NO KEY
	// UPDATE: it excludes updateRoom, deleteRoom and other membership changes
	// of this room, but not the key-share lock that updateSpeaker's foreign
	// key takes on its new room while it holds a speaker, so that pair cannot
	// deadlock either. The previous rooms of added speakers are read from the
	// locked speaker rows and not locked.
	if _, err := q.LockRoomForMembers(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	listed := uniqueIDs(append(append([]pgtype.UUID{}, add...), remove...))
	current := map[pgtype.UUID]pgtype.UUID{}
	if len(listed) > 0 {
		rows, err := q.LockAdoptedSpeakersRooms(dctx, listed)
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		for _, r := range rows {
			current[r.ID] = r.RoomID
		}
	}
	ir, err := rt.Room(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errMembersForbidden, nil
	}

	// Repeated IDs (uniqueItems) and speakers in both lists, pointing at
	// their index in the body arrays.
	problems := append(addDup, removeDup...)
	for i, r := range remove {
		if slices.Contains(add, r) {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/removeSpeakerIds/%d", removeN.idx[i]), Problem: ProblemInBothLists})
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "A speaker ID is repeated or in both lists.", problems...), nil
	}

	rights, err := rt.Speakers(dctx, c, listed)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	denied := false
	for _, l := range []namedIDs{addN, removeN} {
		for i, sid := range l.ids {
			switch sr := rights[sid]; {
			case !sr.Exists || !sr.Use:
				problems = append(problems, FieldProblem{Field: fmt.Sprintf("/%s/%d", l.member, l.idx[i]), Problem: ProblemUnknownSpeaker})
			case !sr.Manage:
				denied = true
			}
		}
	}
	switch {
	case len(problems) > 0:
		return fieldErrors(errcode.ValidationFailed, "A speaker ID does not name an adopted speaker.", problems...), nil
	case denied:
		return errMembersForbidden, nil
	}
	if blocked, err := rt.SpeakersInUnmanageableRooms(dctx, c, add); err != nil {
		return s.storeFailure(ctx, op, err), nil
	} else if len(blocked) > 0 {
		return errMembersForbidden, nil
	}

	// The effective changes.
	var moveIn, moveOut []pgtype.UUID
	affected := []pgtype.UUID{}
	for _, sid := range add {
		if prev := current[sid]; prev != id {
			moveIn = append(moveIn, sid)
			if prev.Valid {
				affected = append(affected, prev)
			}
		}
	}
	for _, sid := range remove {
		if current[sid] == id {
			moveOut = append(moveOut, sid)
		}
	}
	moved := append(append([]pgtype.UUID{}, moveIn...), moveOut...)

	var pending []pendingEvent
	if len(moved) > 0 {
		affected = uniqueIDs(append(affected, id))
		switch sess, err := q.RoomsActiveSession(dctx, affected); {
		case err == nil:
			return roomsPlaying{session: sess}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return s.storeFailure(ctx, op, err), nil
		}
		snaps, err := snapSpeakers(dctx, q, moved)
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		positions, err := q.SpeakerPositionRooms(dctx, moved)
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		if len(moveIn) > 0 {
			if _, err := q.SetSpeakersRoom(dctx, db.SetSpeakersRoomParams{RoomID: id, Ids: moveIn, Now: s.now()}); err != nil {
				return s.storeFailure(ctx, op, err), nil
			}
		}
		if len(moveOut) > 0 {
			if _, err := q.SetSpeakersRoom(dctx, db.SetSpeakersRoomParams{Ids: moveOut, Now: s.now()}); err != nil {
				return s.storeFailure(ctx, op, err), nil
			}
		}
		for _, rid := range affected {
			aud, err := audience.Room(dctx, q, rid)
			if err != nil {
				return s.storeFailure(ctx, op, err), nil
			}
			pending = append(pending, pendingEvent{events.Changed(events.ResourceRoom, store.UUIDOf(rid)), aud})
		}
		spEvents, err := speakerEvents(dctx, q, snaps)
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		pending = append(pending, spEvents...)
		planRooms := map[pgtype.UUID]bool{}
		for _, p := range positions {
			if !planRooms[p.RoomID] {
				planRooms[p.RoomID] = true
				aud, err := audience.Room(dctx, q, p.RoomID)
				if err != nil {
					return s.storeFailure(ctx, op, err), nil
				}
				pending = append(pending, pendingEvent{events.Changed(events.ResourceRoomPlan, store.UUIDOf(p.RoomID)), aud})
			}
		}
	}

	r, err := q.GetRoom(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	rooms, err := s.buildRooms(dctx, q, c, []storedRoom{storedRoomOf(r)})
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	for _, p := range pending {
		s.publish(ctx, p.ev, p.aud)
	}
	return jsonOK{body: rooms[0]}, nil
}
