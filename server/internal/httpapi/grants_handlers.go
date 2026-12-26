package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("getUserRights", "replaceUserGrants", "replaceUserGroupGrants")
}

// Grants and effective rights (FR-PERM-001, FR-PERM-002, FR-PERM-003,
// FR-PERM-007, FR-PERM-010, FR-APP-011, FR-APP-014, D-014).
//
// getUserRights is self_or_admin: the router answers a standard user asking
// for another ID with 404. replaceUserGrants and replaceUserGroupGrants are
// admin (else 403, from the router). A replacement makes the stored grants
// of one item kind of the target's permission set equal to the submitted
// set, in one transaction under the set's row lock. Every user whose rights
// it changes gets a `rights` event (RightsAudience: the user and the
// administrators); a user group's change also sends the administrators a
// `userGroup` event, since getUserGroup shows its grants. No item events:
// only who may read an item and its per-caller `rights` change, for exactly
// the users the `rights` event names, which re-read their views.

func (e apiError) VisitGetUserRightsResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitReplaceUserGrantsResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitReplaceUserGroupGrantsResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// viaEntry is one element of EffectiveRight.Via.
type viaEntry = struct {
	Id     *openapi_types.UUID            `json:"id,omitempty"` //nolint:revive // the generated field name
	Manage bool                           `json:"manage"`
	Source appapi.EffectiveRightViaSource `json:"source"`
	Use    bool                           `json:"use"`
}

// rightSource is one source row of SpeakerRightSourcesOfUser and its
// siblings.
type rightSource struct {
	itemID    pgtype.UUID
	name      string
	source    string
	sourceID  pgtype.UUID
	canManage bool
}

// effectiveRights folds the source rows, ordered by item, into one
// EffectiveRight per item: Use from any source, Manage from a source that
// carries it, and every source in via with what it gives: every source row
// gives Use, and Manage when it carries it (FR-PERM-003, D-206).
func effectiveRights(rows []rightSource) []appapi.EffectiveRight {
	out := make([]appapi.EffectiveRight, 0, len(rows))
	for _, r := range rows {
		id := openapi_types.UUID(r.itemID.Bytes)
		if len(out) == 0 || out[len(out)-1].ItemId != id {
			out = append(out, appapi.EffectiveRight{ItemId: id, Name: r.name, Use: true, Via: []viaEntry{}})
		}
		e := &out[len(out)-1]
		e.Manage = e.Manage || r.canManage
		v := viaEntry{Source: appapi.EffectiveRightViaSource(r.source), Use: true, Manage: r.canManage}
		if r.sourceID.Valid {
			sid := openapi_types.UUID(r.sourceID.Bytes)
			v.Id = &sid
		}
		e.Via = append(e.Via, v)
	}
	return out
}

func sourcesOf[R any](rows []R, f func(R) rightSource) []rightSource {
	out := make([]rightSource, 0, len(rows))
	for _, r := range rows {
		out = append(out, f(r))
	}
	return out
}

// userRights reads a user's direct grants and effective rights inside q's
// transaction. ok is false when no account has the ID.
func userRights(ctx context.Context, q *db.Queries, id pgtype.UUID) (r appapi.UserRights, ok bool, err error) {
	isAdmin, err := q.ReadUserAdminFlag(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	} else if err != nil {
		return r, false, err
	}
	speakers, err := q.UserSpeakerGrants(ctx, id)
	if err != nil {
		return r, false, err
	}
	rooms, err := q.UserRoomGrants(ctx, id)
	if err != nil {
		return r, false, err
	}
	groups, err := q.UserSpeakerGroupGrants(ctx, id)
	if err != nil {
		return r, false, err
	}
	speakerSources, err := q.SpeakerRightSourcesOfUser(ctx, id)
	if err != nil {
		return r, false, err
	}
	roomSources, err := q.RoomRightSourcesOfUser(ctx, id)
	if err != nil {
		return r, false, err
	}
	groupSources, err := q.SpeakerGroupRightSourcesOfUser(ctx, id)
	if err != nil {
		return r, false, err
	}
	libraries, err := q.UserLibraryGrants(ctx, id)
	if err != nil {
		return r, false, err
	}
	librarySources, err := q.LibraryRightSourcesOfUser(ctx, id)
	if err != nil {
		return r, false, err
	}
	r = appapi.UserRights{
		UserId:  openapi_types.UUID(id.Bytes),
		IsAdmin: isAdmin,
		Direct: appapi.GrantsByKind{
			Speakers:      grantList(speakers, func(g db.UserSpeakerGrantsRow) (pgtype.UUID, bool) { return g.ItemID, g.CanManage }),
			Rooms:         grantList(rooms, func(g db.UserRoomGrantsRow) (pgtype.UUID, bool) { return g.ItemID, g.CanManage }),
			SpeakerGroups: grantList(groups, func(g db.UserSpeakerGroupGrantsRow) (pgtype.UUID, bool) { return g.ItemID, g.CanManage }),
			Libraries:     grantList(libraries, func(g db.UserLibraryGrantsRow) (pgtype.UUID, bool) { return g.ItemID, g.CanManage }),
		},
	}
	// Library rights from grants only: Use through publication (D-075) is
	// not listed (FR-PERM-010, D-176).
	r.Effective.Libraries = effectiveRights(sourcesOf(librarySources, func(s db.LibraryRightSourcesOfUserRow) rightSource {
		return rightSource{s.ItemID, s.Name, s.Source, s.SourceID, s.CanManage}
	}))
	r.Effective.Speakers = effectiveRights(sourcesOf(speakerSources, func(s db.SpeakerRightSourcesOfUserRow) rightSource {
		return rightSource{s.ItemID, s.Name, s.Source, s.SourceID, s.CanManage}
	}))
	r.Effective.Rooms = effectiveRights(sourcesOf(roomSources, func(s db.RoomRightSourcesOfUserRow) rightSource {
		return rightSource{s.ItemID, s.Name, s.Source, s.SourceID, s.CanManage}
	}))
	r.Effective.SpeakerGroups = effectiveRights(sourcesOf(groupSources, func(s db.SpeakerGroupRightSourcesOfUserRow) rightSource {
		return rightSource{s.ItemID, s.Name, s.Source, s.SourceID, s.CanManage}
	}))
	return r, true, nil
}

// GetUserRights reads a user's direct grants and effective rights
// (FR-PERM-003, FR-PERM-007, FR-PERM-010, FR-APP-011). The router has
// already answered a standard user asking for another ID with 404; an
// unknown ID is 404 too. All reads see one snapshot.
func (s *appServer) GetUserRights(ctx context.Context, req appapi.GetUserRightsRequestObject) (appapi.GetUserRightsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.UserId, Valid: true}
	r, fail := readFound(ctx, s, "getUserRights", func(ctx context.Context, q *db.Queries) (appapi.UserRights, bool, error) {
		return userRights(ctx, q, id)
	})
	if fail != nil {
		return *fail, nil
	}
	return appapi.GetUserRights200JSONResponse(r), nil
}

// ReplaceUserGrants replaces a user's direct grants of one item kind
// (FR-PERM-001, FR-PERM-002, FR-APP-014). After the commit the user and the
// administrators get a rights event about the user.
func (s *appServer) ReplaceUserGrants(ctx context.Context, req appapi.ReplaceUserGrantsRequestObject) (appapi.ReplaceUserGrantsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	user := pgtype.UUID{Bytes: req.UserId, Valid: true}
	set, bad, err := s.replaceGrants(ctx, req.ItemKind, req.Body,
		func(dctx context.Context, q *db.Queries) (pgtype.UUID, error) {
			return q.LockUserPermissionSet(dctx, user)
		})
	switch {
	case err != nil:
		return s.storeFailure(ctx, "replaceUserGrants", err), nil
	case bad != nil:
		return *bad, nil
	}
	s.publishRights(ctx, []uuid.UUID{store.UUIDOf(user)})
	return appapi.ReplaceUserGrants200JSONResponse(set), nil
}

// ReplaceUserGroupGrants replaces a user group's grants of one item kind
// (FR-PERM-001, FR-PERM-002, FR-PERM-009, FR-APP-014). After the commit the
// administrators get a userGroup event and every member (read in the
// transaction) a rights event. The group row is locked first (LockUserGroup,
// the lock order of user_groups_handlers.go), so a concurrent membership
// change or deletion of the group runs before or after this one, and the
// members read here are those the new grants reach.
func (s *appServer) ReplaceUserGroupGrants(ctx context.Context, req appapi.ReplaceUserGroupGrantsRequestObject) (appapi.ReplaceUserGroupGrantsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	group := pgtype.UUID{Bytes: req.UserGroupId, Valid: true}
	var members []uuid.UUID
	set, bad, err := s.replaceGrants(ctx, req.ItemKind, req.Body,
		func(dctx context.Context, q *db.Queries) (pgtype.UUID, error) {
			if _, err := q.LockUserGroup(dctx, group); err != nil {
				return pgtype.UUID{}, err
			}
			id, err := q.LockUserGroupPermissionSet(dctx, group)
			if err != nil {
				return id, err
			}
			members, err = RightsAffectedUsers(dctx, q, group)
			return id, err
		})
	switch {
	case err != nil:
		return s.storeFailure(ctx, "replaceUserGroupGrants", err), nil
	case bad != nil:
		return *bad, nil
	}
	s.publish(ctx, events.Changed(events.ResourceUserGroup, store.UUIDOf(group)), events.Administrators())
	s.publishRights(ctx, members)
	return appapi.ReplaceUserGroupGrants200JSONResponse(set), nil
}

// lockSet locks the target's permission set in the transaction of q and
// returns its ID; pgx.ErrNoRows means the target does not exist. It may
// read more in that transaction (the affected users).
type lockSet func(ctx context.Context, q *db.Queries) (pgtype.UUID, error)

// replaceGrants checks the submitted set and, in one transaction, replaces
// the grants of the item kind of the permission set lock returns. A missing
// target is 404; an item ID given twice or naming no item of the kind is 400
// validation_failed and changes nothing. It returns the stored set.
func (s *appServer) replaceGrants(ctx context.Context, kind appapi.ItemKind, body *appapi.GrantSet, lock lockSet) (appapi.GrantSet, *apiError, error) {
	var set appapi.GrantSet
	if body == nil {
		e := fieldErrors(errcode.ValidationFailed, "The grant set is required.", FieldProblem{Field: "/grants", Problem: ProblemRequired})
		return set, &e, nil
	}
	ids := make([]pgtype.UUID, 0, len(body.Grants))
	manage := make([]bool, 0, len(body.Grants))
	seen := make(map[openapi_types.UUID]bool, len(body.Grants))
	index := make(map[pgtype.UUID]int, len(body.Grants))
	var dups []FieldProblem
	for i, g := range body.Grants {
		if seen[g.ItemId] {
			dups = append(dups, FieldProblem{Field: "/grants/" + strconv.Itoa(i) + "/itemId", Problem: ProblemDuplicate})
			continue
		}
		seen[g.ItemId] = true
		id := pgtype.UUID{Bytes: g.ItemId, Valid: true}
		index[id] = i
		ids = append(ids, id)
		manage = append(manage, g.Manage)
	}
	if len(dups) > 0 {
		e := fieldErrors(errcode.ValidationFailed, "Each item may appear only once.", dups...)
		return set, &e, nil
	}
	unknownItems := func(missing []int) *apiError {
		fields := make([]FieldProblem, 0, len(missing)+1)
		if len(missing) == 0 { // which item went is unknown
			fields = append(fields, FieldProblem{Field: "/grants", Problem: ProblemUnknownItem})
		}
		for _, i := range missing {
			fields = append(fields, FieldProblem{Field: "/grants/" + strconv.Itoa(i) + "/itemId", Problem: ProblemUnknownItem})
		}
		e := fieldErrors(errcode.ValidationFailed, "Some item IDs do not name an item of this kind.", fields...)
		return &e
	}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return set, nil, err
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	setID, err := lock(dctx, q)
	if errors.Is(err, pgx.ErrNoRows) {
		nf := errNotFound
		return set, &nf, nil
	} else if err != nil {
		return set, nil, err
	}
	var existing []pgtype.UUID
	switch kind {
	case appapi.Speakers:
		existing, err = q.ExistingAdoptedSpeakerIDs(dctx, ids)
	case appapi.Rooms:
		existing, err = q.ExistingRoomIDs(dctx, ids)
	case appapi.SpeakerGroups:
		existing, err = q.ExistingSpeakerGroupIDs(dctx, ids)
	case appapi.Libraries:
		existing, err = q.ExistingLibraryIDs(dctx, ids)
	default:
		e := fieldErrors(errcode.ValidationFailed, "Unknown item kind.", FieldProblem{Field: "itemKind", Problem: ProblemUnknownValue})
		return set, &e, nil
	}
	if err != nil {
		return set, nil, err
	}
	if len(existing) != len(ids) {
		found := make(map[pgtype.UUID]bool, len(existing))
		for _, id := range existing {
			found[id] = true
		}
		var missing []int
		for _, id := range ids {
			if !found[id] {
				missing = append(missing, index[id])
			}
		}
		return set, unknownItems(missing), nil
	}
	var grants []appapi.Grant
	switch kind {
	case appapi.Speakers:
		if err = q.DeleteSpeakerGrantsOfSet(dctx, setID); err == nil {
			err = q.InsertSpeakerGrants(dctx, db.InsertSpeakerGrantsParams{PermissionSetID: setID, ItemIds: ids, Manage: manage})
		}
		if err == nil {
			var rows []db.SetSpeakerGrantsOfSetRow
			rows, err = q.SetSpeakerGrantsOfSet(dctx, setID)
			grants = grantList(rows, func(r db.SetSpeakerGrantsOfSetRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage })
		}
	case appapi.Rooms:
		if err = q.DeleteRoomGrantsOfSet(dctx, setID); err == nil {
			err = q.InsertRoomGrants(dctx, db.InsertRoomGrantsParams{PermissionSetID: setID, ItemIds: ids, Manage: manage})
		}
		if err == nil {
			var rows []db.SetRoomGrantsOfSetRow
			rows, err = q.SetRoomGrantsOfSet(dctx, setID)
			grants = grantList(rows, func(r db.SetRoomGrantsOfSetRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage })
		}
	case appapi.SpeakerGroups:
		if err = q.DeleteSpeakerGroupGrantsOfSet(dctx, setID); err == nil {
			err = q.InsertSpeakerGroupGrants(dctx, db.InsertSpeakerGroupGrantsParams{PermissionSetID: setID, ItemIds: ids, Manage: manage})
		}
		if err == nil {
			var rows []db.SetSpeakerGroupGrantsOfSetRow
			rows, err = q.SetSpeakerGroupGrantsOfSet(dctx, setID)
			grants = grantList(rows, func(r db.SetSpeakerGroupGrantsOfSetRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage })
		}
	case appapi.Libraries:
		if err = q.DeleteLibraryGrantsOfSet(dctx, setID); err == nil {
			err = q.InsertLibraryGrants(dctx, db.InsertLibraryGrantsParams{PermissionSetID: setID, ItemIds: ids, Manage: manage})
		}
		if err == nil {
			var rows []db.SetLibraryGrantsOfSetRow
			rows, err = q.SetLibraryGrantsOfSet(dctx, setID)
			grants = grantList(rows, func(r db.SetLibraryGrantsOfSetRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage })
		}
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		// An item was deleted since the check.
		return set, unknownItems(nil), nil
	case err != nil:
		return set, nil, err
	}
	if err := tx.Commit(dctx); err != nil {
		return set, nil, err
	}
	return appapi.GrantSet{Grants: grants}, nil, nil
}
