package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

func init() {
	implementApp("listSpeakers", "getSpeaker", "updateSpeaker")
}

// Reads and edits of adopted speakers (FR-SPKR-001..003, FR-PERM-004,
// FR-DISC-005, FR-DISC-007, FR-AUDIO-005, IR-SPKR-001, IR-SPKR-002,
// NFR-SPKR-001).

func (e apiError) VisitListSpeakersResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitGetSpeakerResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitUpdateSpeakerResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListSpeakersResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitGetSpeakerResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitUpdateSpeakerResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

var errManageDenied = apiError{code: errcode.Forbidden, msg: "This change needs the right to manage the speaker and its rooms."}

// storedSpeaker is the stored part of a Speaker answer.
type storedSpeaker struct {
	ID              pgtype.UUID
	Name            string
	Description     *string
	RoomID          pgtype.UUID
	RoomName        *string
	SavedVolume     int16
	OutputMethod    *string
	LastHeartbeatAt *time.Time
	// IdentityConflictAt and IdentityConflictAddress are the latest
	// conflicting identity claim (FR-DISC-003, D-227); both or neither.
	IdentityConflictAt      *time.Time
	IdentityConflictAddress *netip.Addr
}

// buildSpeaker maps a stored speaker to the Speaker of the schema for the
// caller (IR-SPKR-001): online from the liveness tracker (never from
// last_heartbeat_at, NFR-DISC-002), the heartbeat time for administrators
// only, the latest conflicting identity claim for administrators only while
// it is younger than identityConflictShown (FR-DISC-003, D-227), the room as the caller may see it (FR-SPKR-001: assigned only with
// Use on the room, hidden otherwise, none without a room), playback idle
// until sessions exist (A5). roomUse caches Use on rooms for the
// caller; a room it lacks is read on its own, so a list fills it first.
func (s *appServer) buildSpeaker(ctx context.Context, rt Rights, c Caller, row storedSpeaker, ir ItemRights, roomUse map[pgtype.UUID]bool, pv *playbackView) (appapi.Speaker, error) {
	pb, err := pv.summary([]pgtype.UUID{row.ID}, nil, true)
	if err != nil {
		return appapi.Speaker{}, err
	}
	sp := appapi.Speaker{
		Id: openapi_types.UUID(row.ID.Bytes), Name: row.Name, Description: row.Description,
		Online: s.liveness.Online(store.UUIDOf(row.ID)), SavedVolume: int(row.SavedVolume),
		Playback: pb,
		Rights:   appapi.CallerRights{Use: ir.Use, Manage: ir.Manage},
	}
	if row.OutputMethod != nil {
		o := *row.OutputMethod
		sp.OutputId = &o
	}
	if c.IsAdmin && row.LastHeartbeatAt != nil {
		t := row.LastHeartbeatAt.UTC()
		sp.LastHeartbeatAt = &t
	}
	if c.IsAdmin && row.IdentityConflictAt != nil && row.IdentityConflictAddress != nil &&
		s.now().Sub(*row.IdentityConflictAt) < identityConflictShown {
		sp.IdentityConflict = &appapi.IdentityConflict{At: row.IdentityConflictAt.UTC(), Address: row.IdentityConflictAddress.String()}
	}
	var ra appapi.RoomAssignment
	switch {
	case !row.RoomID.Valid:
		err = ra.FromRoomAssignment1(appapi.RoomAssignment1{State: "none"})
	default:
		use, seen := roomUse[row.RoomID]
		if !seen {
			rr, rerr := rt.Room(ctx, c, row.RoomID)
			if rerr != nil {
				return sp, rerr
			}
			use = rr.Use
			roomUse[row.RoomID] = use
		}
		if use && row.RoomName != nil {
			err = ra.FromRoomAssignment0(appapi.RoomAssignment0{
				State: "assigned", Room: appapi.RoomRef{Id: openapi_types.UUID(row.RoomID.Bytes), Name: *row.RoomName},
			})
		} else {
			err = ra.FromRoomAssignment2(appapi.RoomAssignment2{State: "hidden"})
		}
	}
	sp.RoomAssignment = ra
	return sp, err
}

// ListSpeakers lists the adopted speakers the caller may use, ordered by
// name (listSpeakers; FR-PERM-004, FR-DISC-005, FR-DISC-007, FR-SPKR-001):
// all adopted speakers for an administrator, otherwise those within the
// caller's effective Use (direct, room or speaker-group grants). Offline
// speakers are listed with online false.
func (s *appServer) ListSpeakers(ctx context.Context, _ appapi.ListSpeakersRequestObject) (appapi.ListSpeakersResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rt := RightsOn(s.queries)
	ids, err := rt.VisibleSpeakerIDs(dctx, c)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakers", err), nil
	}
	rows, err := s.queries.ListAdoptedSpeakersByID(dctx, ids)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakers", err), nil
	}
	items := make([]appapi.Speaker, 0, len(rows))
	roomUse := map[pgtype.UUID]bool{}
	pv, err := loadPlayback(dctx, s.queries, c, ids)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakers", err), nil
	}
	// The rights of all speakers and rooms are read in one query each.
	var rights map[pgtype.UUID]ItemRights
	if !c.IsAdmin {
		if rights, err = rt.Speakers(dctx, c, ids); err != nil {
			return s.storeFailure(ctx, "listSpeakers", err), nil
		}
	}
	var roomIDs []pgtype.UUID
	for _, r := range rows {
		if r.RoomID.Valid {
			roomIDs = append(roomIDs, r.RoomID)
		}
	}
	rooms, err := rt.Rooms(dctx, c, roomIDs)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakers", err), nil
	}
	for id, rr := range rooms {
		roomUse[id] = rr.Use
	}
	for _, r := range rows {
		ir := ItemRights{Exists: true, Use: true, Manage: c.IsAdmin}
		if !c.IsAdmin {
			ir = rights[r.ID]
		}
		sp, err := s.buildSpeaker(dctx, rt, c, storedSpeaker{
			ID: r.ID, Name: r.Name, Description: r.Description, RoomID: r.RoomID, RoomName: r.RoomName,
			SavedVolume: r.SavedVolume, OutputMethod: r.OutputMethod, LastHeartbeatAt: r.LastHeartbeatAt,
			IdentityConflictAt: r.IdentityConflictAt, IdentityConflictAddress: r.IdentityConflictAddress,
		}, ir, roomUse, pv)
		if err != nil {
			return s.storeFailure(ctx, "listSpeakers", err), nil
		}
		items = append(items, sp)
	}
	return jsonOK{body: appapi.ListSpeakers200JSONResponse{Items: items}}, nil
}

// GetSpeaker reads one speaker (getSpeaker; FR-SPKR-001). The router has
// applied use:speaker, so the caller has Use.
func (s *appServer) GetSpeaker(ctx context.Context, req appapi.GetSpeakerRequestObject) (appapi.GetSpeakerResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rt := RightsOn(s.queries)
	ir, err := rt.Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "getSpeaker", err), nil
	}
	if !ir.Use {
		return errNotFound, nil
	}
	r, err := s.queries.GetAdoptedSpeaker(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "getSpeaker", err), nil
	}
	pv, err := loadPlayback(dctx, s.queries, c, []pgtype.UUID{id})
	if err != nil {
		return s.storeFailure(ctx, "getSpeaker", err), nil
	}
	sp, err := s.buildSpeaker(dctx, rt, c, storedSpeaker{
		ID: r.ID, Name: r.Name, Description: r.Description, RoomID: r.RoomID, RoomName: r.RoomName,
		SavedVolume: r.SavedVolume, OutputMethod: r.OutputMethod, LastHeartbeatAt: r.LastHeartbeatAt,
		IdentityConflictAt: r.IdentityConflictAt, IdentityConflictAddress: r.IdentityConflictAddress,
	}, ir, map[pgtype.UUID]bool{}, pv)
	if err != nil {
		return s.storeFailure(ctx, "getSpeaker", err), nil
	}
	return jsonOK{body: sp}, nil
}

// UpdateSpeaker changes a speaker's name, description, room or saved volume
// (updateSpeaker; FR-SPKR-002, FR-SPKR-003, FR-AUDIO-005, IR-SPKR-001,
// IR-SPKR-002, NFR-SPKR-001). Members the body omits stay unchanged
// (bodyHas, because the generated type cannot tell omitted from null);
// roomId null means no room; description null or "" clears it. All in one
// transaction, with the rights read inside it on the locked row:
//
//  1. no adopted speaker, or no Use: 404 not_found; Use without Manage: 403
//     forbidden (FR-PERM-004);
//  2. field rules (name 1 to 100 characters after trimming, description at
//     most 1000, saved volume 0 to 100): 400 validation_failed;
//  3. a changed room needs Manage on the old room (if any) and the new one:
//     an unknown new room, or one the caller has no Use on, is 400
//     validation_failed (/roomId unknown_room, FR-PERM-004),
//     a missing Manage right 403 forbidden;
//  4. a changed saved volume needs the speaker online: 409 speaker_offline
//     (FR-AUDIO-005);
//  5. a name taken by another adopted speaker is 409 name_taken.
//
// A refused request changes nothing. After the commit the users with Use
// and the administrators get speaker changed; when the room changed, the
// audiences before and after are combined, so users who lose Use re-read it
// (FR-PERM-004). A room change deletes the speaker's plan position (a
// database trigger, FR-ROOM-010) and gives the old room's audience roomPlan
// changed. A changed room is refused with 409 target_playing when a session
// targets the old or the new room. A saved volume is then applied at once
// (applySavedVolume).
func (s *appServer) UpdateSpeaker(ctx context.Context, req appapi.UpdateSpeakerRequestObject) (appapi.UpdateSpeakerResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs at least one member.", FieldProblem{Field: "", Problem: ProblemEmpty}), nil
	}
	body := req.Body
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)

	// Lock order (BUG-005): the new room before the speaker. The foreign key
	// takes this key-share lock anyway; taken after the speaker lock, it
	// waited on a deleteRoom of the new room while a deleteRoom of the old
	// room waited on this speaker, and two crosswise moves closed the cycle.
	// An unknown room has no row; the checks below answer for it.
	if bodyHas(ctx, "roomId") && body.RoomId != nil {
		if _, err := q.KeyShareRoom(dctx, pgtype.UUID{Bytes: *body.RoomId, Valid: true}); err != nil {
			return s.storeFailure(ctx, "updateSpeaker", err), nil
		}
	}
	cur, err := q.LockAdoptedSpeaker(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	ir, err := rt.Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errManageDenied, nil
	}

	p := db.UpdateAdoptedSpeakerParams{ID: id, Now: s.now()}
	var problems []FieldProblem
	if bodyHas(ctx, "name") && body.Name != nil {
		p.SetName, p.Name = true, strings.TrimSpace(*body.Name)
		problems = append(problems, validateName(p.Name)...)
	} else if bodyHas(ctx, "name") {
		problems = append(problems, FieldProblem{Field: "/name", Problem: ProblemRequired})
	}
	if bodyHas(ctx, "description") {
		p.SetDescription = true
		if body.Description != nil && *body.Description != "" {
			problems = append(problems, validateDescription(*body.Description)...)
			p.Description = body.Description
		}
	}
	if bodyHas(ctx, "savedVolume") {
		p.SetVolume = true
		if body.SavedVolume == nil || *body.SavedVolume < common.RulePercentMinimum || *body.SavedVolume > common.RulePercentMaximum {
			problems = append(problems, FieldProblem{Field: "/savedVolume", Problem: ProblemOutOfRange})
		} else {
			p.SavedVolume = int16(*body.SavedVolume)
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}

	roomChanged := false
	if bodyHas(ctx, "roomId") {
		p.SetRoom = true
		if body.RoomId != nil {
			p.RoomID = pgtype.UUID{Bytes: *body.RoomId, Valid: true}
		}
		roomChanged = p.RoomID != cur.RoomID
		if roomChanged {
			if p.RoomID.Valid {
				nr, err := rt.Room(dctx, c, p.RoomID)
				if err != nil {
					return s.storeFailure(ctx, "updateSpeaker", err), nil
				}
				if !nr.Exists || !nr.Use { // a room the caller cannot use answers like an unknown one (FR-PERM-004)
					return errUnknownRoom, nil
				}
				if !nr.Manage {
					return errManageDenied, nil
				}
			}
			if cur.RoomID.Valid {
				or, err := rt.Room(dctx, c, cur.RoomID)
				if err != nil {
					return s.storeFailure(ctx, "updateSpeaker", err), nil
				}
				if !or.Manage {
					return errManageDenied, nil
				}
			}
		}
	}

	var before events.Audience
	var planEvents []pendingEvent
	if roomChanged {
		// An active session targeting the old or the new room refuses the
		// whole request (FR-SPKR-003).
		affected := []pgtype.UUID{}
		for _, r := range []pgtype.UUID{cur.RoomID, p.RoomID} {
			if r.Valid {
				affected = append(affected, r)
			}
		}
		switch sess, err := q.RoomsActiveSession(dctx, affected); {
		case err == nil:
			return speakerPlaying{session: sess}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return s.storeFailure(ctx, "updateSpeaker", err), nil
		}
		if before, err = audience.Speaker(dctx, q, id); err != nil {
			return s.storeFailure(ctx, "updateSpeaker", err), nil
		}
		// The change deletes the plan position (a trigger, FR-ROOM-010); the
		// plan of the room that held it changed.
		pos, err := q.SpeakerPositionRooms(dctx, []pgtype.UUID{id})
		if err != nil {
			return s.storeFailure(ctx, "updateSpeaker", err), nil
		}
		for _, p := range pos {
			pa, err := audience.Room(dctx, q, p.RoomID)
			if err != nil {
				return s.storeFailure(ctx, "updateSpeaker", err), nil
			}
			planEvents = append(planEvents, pendingEvent{events.Changed(events.ResourceRoomPlan, store.UUIDOf(p.RoomID)), pa})
		}
	}
	if p.SetVolume && p.SavedVolume != cur.SavedVolume && !s.liveness.Online(req.SpeakerId) {
		return speakersError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speakers: []pgtype.UUID{id}}, nil
	}
	n, err := q.UpdateAdoptedSpeaker(dctx, p)
	var pgErr *pgconn.PgError
	switch {
	case store.IsUniqueViolation(err, "speakers_name_lower_adopted_key"):
		return errSpeakerNameTaken, nil
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		return errUnknownRoom, nil // the room was deleted since the check
	case err != nil:
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	case n == 0:
		return errNotFound, nil
	}
	aud, err := audience.Speaker(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	r, err := q.GetAdoptedSpeaker(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	// The caller keeps Use and Manage on the speaker unless the room change
	// took Use away from a non-administrator; read them after the change.
	ir, err = rt.Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	pv, err := loadPlayback(dctx, q, c, []pgtype.UUID{id})
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	sp, err := s.buildSpeaker(dctx, rt, c, storedSpeaker{
		ID: r.ID, Name: r.Name, Description: r.Description, RoomID: r.RoomID, RoomName: r.RoomName,
		SavedVolume: r.SavedVolume, OutputMethod: r.OutputMethod, LastHeartbeatAt: r.LastHeartbeatAt,
		IdentityConflictAt: r.IdentityConflictAt, IdentityConflictAddress: r.IdentityConflictAddress,
	}, ir, map[pgtype.UUID]bool{}, pv)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "updateSpeaker", err), nil
	}
	if before != nil {
		aud = events.AnyOf(before, aud)
	}
	s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), aud)
	for _, p := range planEvents {
		s.publish(ctx, p.ev, p.aud)
	}
	if p.SetVolume && s.liveness.Online(req.SpeakerId) {
		if body := s.applySavedVolume(ctx, c, id); body != nil {
			return jsonOK{body: body}, nil
		}
	}
	return jsonOK{body: sp}, nil
}
