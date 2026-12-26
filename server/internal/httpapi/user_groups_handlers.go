package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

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
	implementApp("listUserGroups", "createUserGroup", "getUserGroup", "renameUserGroup", "deleteUserGroup", "replaceUserGroupMembers")
}

// User groups (FR-PERM-001, FR-PERM-008, FR-PERM-009, DR-PERM-003,
// IR-PERM-001). All six operations are administrator-only (rule admin, else
// 403 forbidden, applied by the router). `userGroup` events go to the
// administrators. A membership change or a deletion of a group that holds
// grants changes its members' effective rights, so each affected user also
// gets a `rights` event (RightsAudience). Grants are replaced by
// replaceUserGroupGrants (A4.5), not here.

var (
	errUserGroupNameTaken = apiError{code: errcode.NameTaken, msg: "Another user group already has this name."}
	errDefaultGroup       = apiError{code: errcode.DefaultGroupProtected, msg: "The default user group cannot be deleted."}
)

func (e apiError) VisitListUserGroupsResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitCreateUserGroupResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitGetUserGroupResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitRenameUserGroupResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteUserGroupResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitReplaceUserGroupMembersResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// userGroupName trims and checks a group name (DR-PERM-003): 1 to 100
// characters after trimming.
func userGroupName(body *appapi.UserGroupCreate) (string, *apiError) {
	if body == nil {
		e := fieldErrors(errcode.ValidationFailed, "The member name is required.", FieldProblem{Field: "/name", Problem: ProblemRequired})
		return "", &e
	}
	name := strings.TrimSpace(body.Name)
	if problems := validateName(name); problems != nil {
		e := fieldErrors(errcode.ValidationFailed, "The name must have 1 to 100 characters.", problems...)
		return "", &e
	}
	return name, nil
}

func userGroupOf(id pgtype.UUID, name string, isDefault bool, members int) appapi.UserGroup {
	return appapi.UserGroup{Id: openapi_types.UUID(id.Bytes), Name: name, IsDefault: isDefault, MemberCount: members}
}

// userGroupDetail reads one group with its members and grants inside q's
// transaction. ok is false when the group does not exist.
func userGroupDetail(ctx context.Context, q *db.Queries, id pgtype.UUID) (d appapi.UserGroupDetail, ok bool, err error) {
	g, err := q.ReadUserGroup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, false, nil
	} else if err != nil {
		return d, false, err
	}
	members, err := q.UserGroupMembers(ctx, id)
	if err != nil {
		return d, false, err
	}
	speakers, err := q.UserGroupSpeakerGrants(ctx, id)
	if err != nil {
		return d, false, err
	}
	rooms, err := q.UserGroupRoomGrants(ctx, id)
	if err != nil {
		return d, false, err
	}
	groups, err := q.UserGroupSpeakerGroupGrants(ctx, id)
	if err != nil {
		return d, false, err
	}
	libraries, err := q.UserGroupLibraryGrants(ctx, id)
	if err != nil {
		return d, false, err
	}
	d = appapi.UserGroupDetail{
		Id: openapi_types.UUID(g.ID.Bytes), Name: g.Name, IsDefault: g.IsDefault, MemberCount: int(g.MemberCount),
		Members: make([]appapi.UserRef, 0, len(members)),
		Grants: appapi.GrantsByKind{
			Speakers:      grantList(speakers, func(r db.UserGroupSpeakerGrantsRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage }),
			Rooms:         grantList(rooms, func(r db.UserGroupRoomGrantsRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage }),
			SpeakerGroups: grantList(groups, func(r db.UserGroupSpeakerGroupGrantsRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage }),
			Libraries:     grantList(libraries, func(r db.UserGroupLibraryGrantsRow) (pgtype.UUID, bool) { return r.ItemID, r.CanManage }),
		},
	}
	for _, m := range members {
		d.Members = append(d.Members, appapi.UserRef{Id: openapi_types.UUID(m.ID.Bytes), Username: m.Username})
	}
	return d, true, nil
}

func grantList[R any](rows []R, f func(R) (pgtype.UUID, bool)) []appapi.Grant {
	out := make([]appapi.Grant, 0, len(rows))
	for _, r := range rows {
		id, manage := f(r)
		out = append(out, appapi.Grant{ItemId: openapi_types.UUID(id.Bytes), Manage: manage})
	}
	return out
}

// ListUserGroups lists every group with its member count (FR-PERM-008).
func (s *appServer) ListUserGroups(ctx context.Context, _ appapi.ListUserGroupsRequestObject) (appapi.ListUserGroupsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListUserGroupsWithCounts(dctx)
	if err != nil {
		return s.storeFailure(ctx, "listUserGroups", err), nil
	}
	items := make([]appapi.UserGroup, 0, len(rows))
	for _, r := range rows {
		items = append(items, userGroupOf(r.ID, r.Name, r.IsDefault, int(r.MemberCount)))
	}
	return appapi.ListUserGroups200JSONResponse{Items: items}, nil
}

// CreateUserGroup creates a group with an empty permission set and no
// members (FR-PERM-008, DR-PERM-003). A name that is empty after trimming or
// longer than 100 characters is 400 validation_failed; one used already,
// ignoring case, is 409 name_taken. The administrators get a userGroup
// event.
func (s *appServer) CreateUserGroup(ctx context.Context, req appapi.CreateUserGroupRequestObject) (appapi.CreateUserGroupResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	name, bad := userGroupName(req.Body)
	if bad != nil {
		return *bad, nil
	}
	id, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	setID, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	g, err := q.InsertUserGroup(dctx, db.InsertUserGroupParams{ID: id, Name: name})
	switch {
	case store.IsUniqueViolation(err, "user_groups_name_lower_key"):
		return errUserGroupNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	if err := q.InsertUserGroupPermissionSet(dctx, db.InsertUserGroupPermissionSetParams{ID: setID, GroupID: id}); err != nil {
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "createUserGroup", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceUserGroup, store.UUIDOf(id)), events.Administrators())
	loc := "/api/v1/user-groups/" + uuid.UUID(id.Bytes).String()
	return appapi.CreateUserGroup201JSONResponse{
		Body:    userGroupOf(g.ID, g.Name, g.IsDefault, 0),
		Headers: appapi.CreateUserGroup201ResponseHeaders{Location: &loc},
	}, nil
}

// GetUserGroup reads a group with its members and grants (FR-PERM-008). An
// unknown ID is 404 not_found. Both reads see one snapshot.
func (s *appServer) GetUserGroup(ctx context.Context, req appapi.GetUserGroupRequestObject) (appapi.GetUserGroupResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.UserGroupId, Valid: true}
	d, fail := readFound(ctx, s, "getUserGroup", func(ctx context.Context, q *db.Queries) (appapi.UserGroupDetail, bool, error) {
		return userGroupDetail(ctx, q, id)
	})
	if fail != nil {
		return *fail, nil
	}
	return appapi.GetUserGroup200JSONResponse(d), nil
}

// RenameUserGroup renames a group, the default one included (FR-PERM-009,
// DR-PERM-003, IR-PERM-001). Unknown ID: 404; name rules as for creation.
// The administrators get a userGroup event.
func (s *appServer) RenameUserGroup(ctx context.Context, req appapi.RenameUserGroupRequestObject) (appapi.RenameUserGroupResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	name, bad := userGroupName(req.Body)
	if bad != nil {
		return *bad, nil
	}
	id := pgtype.UUID{Bytes: req.UserGroupId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	if _, err := q.LockUserGroup(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	g, err := q.RenameUserGroup(dctx, db.RenameUserGroupParams{ID: id, Name: name})
	switch {
	case store.IsUniqueViolation(err, "user_groups_name_lower_key"):
		return errUserGroupNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	cur, err := q.ReadUserGroup(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	members, err := RightsAffectedUsers(dctx, q, id) // their userGroups changed
	if err != nil {
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "renameUserGroup", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceUserGroup, store.UUIDOf(id)), events.Administrators())
	s.publishUsers(ctx, members)
	return appapi.RenameUserGroup200JSONResponse(userGroupOf(g.ID, g.Name, g.IsDefault, int(cur.MemberCount))), nil
}

// DeleteUserGroup deletes a group with its memberships and grants
// (FR-PERM-001, FR-PERM-008, FR-PERM-009). The default group is 409
// default_group_protected, an unknown ID 404. After the commit the
// administrators get a resource_deleted userGroup event, and, when the group
// held grants, each member (read before the delete) a rights event.
func (s *appServer) DeleteUserGroup(ctx context.Context, req appapi.DeleteUserGroupRequestObject) (appapi.DeleteUserGroupResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.UserGroupId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	locked, err := q.LockUserGroup(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	case locked.IsDefault:
		return errDefaultGroup, nil
	}
	hasGrants, err := q.UserGroupHasGrants(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	}
	members, err := RightsAffectedUsers(dctx, q, id) // the members, read before the delete
	if err != nil {
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	}
	var affected []uuid.UUID
	if hasGrants {
		affected = members
	}
	if _, err := q.DeleteUserGroupRow(dctx, id); err != nil {
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "deleteUserGroup", err), nil
	}
	s.publish(ctx, events.Deleted(events.ResourceUserGroup, store.UUIDOf(id)), events.Administrators())
	s.publishUsers(ctx, members)
	s.publishRights(ctx, affected)
	return appapi.DeleteUserGroup204Response{}, nil
}

// publishUsers sends a user event per user whose userGroups changed, with
// the audience of the user resource: the user and the administrators.
func (s *appServer) publishUsers(ctx context.Context, users []uuid.UUID) {
	for _, u := range users {
		s.publish(ctx, events.Changed(events.ResourceUser, u), events.SelfOrAdmin(u))
	}
}

// publishRights sends one rights event per user, to the user and the
// administrators.
func (s *appServer) publishRights(ctx context.Context, users []uuid.UUID) {
	for _, u := range users {
		s.publish(ctx, events.Changed(events.ResourceRights, u), RightsAudience(u))
	}
}

// ReplaceUserGroupMembers makes the group's membership equal to the
// submitted set of existing users (FR-PERM-008). An unknown group is 404; an
// ID that is no account is 400 validation_failed (/userIds unknown_user) and
// nothing changes. Under the group's row lock, the members left out are
// removed and the new ones added. The administrators get a userGroup event,
// and, when the group holds grants, each user added or removed a rights event
// (FR-PERM-009).
func (s *appServer) ReplaceUserGroupMembers(ctx context.Context, req appapi.ReplaceUserGroupMembersRequestObject) (appapi.ReplaceUserGroupMembersResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The member userIds is required.", FieldProblem{Field: "/userIds", Problem: ProblemRequired}), nil
	}
	id := pgtype.UUID{Bytes: req.UserGroupId, Valid: true}
	wanted := make([]pgtype.UUID, 0, len(req.Body.UserIds))
	for _, u := range req.Body.UserIds {
		wanted = append(wanted, pgtype.UUID{Bytes: u, Valid: true})
	}
	var dups []FieldProblem
	seen := map[pgtype.UUID]bool{}
	for i, u := range wanted {
		if seen[u] {
			dups = append(dups, FieldProblem{Field: "/userIds/" + strconv.Itoa(i), Problem: ProblemDuplicate})
		}
		seen[u] = true
	}
	if len(dups) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The user IDs must be unique.", dups...), nil
	}
	unknown := fieldErrors(errcode.ValidationFailed, "Some user IDs do not belong to an account.", FieldProblem{Field: "/userIds", Problem: ProblemUnknownUser})

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	if _, err := q.LockUserGroup(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	existing, err := q.ExistingUserIDs(dctx, wanted)
	if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	if len(existing) != len(wanted) {
		return unknown, nil
	}
	removed, err := q.RemoveUserGroupMembersNotIn(dctx, db.RemoveUserGroupMembersNotInParams{GroupID: id, UserIds: wanted})
	if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	added, err := q.AddUserGroupMembers(dctx, db.AddUserGroupMembersParams{GroupID: id, UserIds: wanted})
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		return unknown, nil // an account was deleted since the check
	case err != nil:
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	hasGrants, err := q.UserGroupHasGrants(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	d, _, err := userGroupDetail(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "replaceUserGroupMembers", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceUserGroup, store.UUIDOf(id)), events.Administrators())
	changed := make([]uuid.UUID, 0, len(removed)+len(added))
	for _, u := range append(removed, added...) {
		changed = append(changed, store.UUIDOf(u))
	}
	s.publishUsers(ctx, changed)
	if hasGrants {
		s.publishRights(ctx, changed)
	}
	return appapi.ReplaceUserGroupMembers200JSONResponse(d), nil
}
