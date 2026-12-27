package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("listUsers", "getUser", "setAdministratorStatus", "deleteUser", "endUserSessions")
}

// User administration (FR-AUTH-005, FR-AUTH-008, FR-AUTH-009, FR-PERM-001,
// FR-PERM-011, FR-PERM-012, FR-APP-008, FR-APP-014). The router has applied
// the operations' rules before these handlers run: listUsers,
// setAdministratorStatus, deleteUser and endUserSessions need the caller's
// direct administrator grant (rule admin, else 403 forbidden); getUser
// admits the account itself or an administrator (rule self_or_admin;
// another user's ID answers 404 not_found).

// errLastAdministrator refuses a change that would leave no administrator
// account (FR-PERM-012, FR-AUTH-009).
var errLastAdministrator = apiError{
	code: errcode.LastAdministrator,
	msg:  "The last administrator account cannot lose its administrator status or be deleted.",
}

func (e apiError) VisitListUsersResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitGetUserResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitDeleteUserResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitSetAdministratorStatusResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitEndUserSessionsResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListUsersResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitGetUserResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitSetAdministratorStatusResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a noContent) VisitDeleteUserResponse(w http.ResponseWriter) error      { return a.write(w) }
func (a noContent) VisitEndUserSessionsResponse(w http.ResponseWriter) error { return a.write(w) }

// userOf is the User representation of an account's profile fields, which
// carry no secret (FR-AUTH-008). groups is nil for a caller who is not an
// administrator, so userGroups is left out.
func userOf(id pgtype.UUID, username string, avatar *string, isAdmin bool, createdAt time.Time, groups []appapi.UserGroupRef) appapi.User {
	u := appapi.User{
		Id:        openapi_types.UUID(id.Bytes),
		Username:  username,
		Avatar:    avatar,
		IsAdmin:   isAdmin,
		CreatedAt: createdAt.UTC(),
	}
	if groups != nil {
		u.UserGroups = &groups
	}
	return u
}

// groupRefs reads the user groups of an account (FR-AUTH-008). The result
// is never nil, so an administrator caller always gets userGroups.
func groupRefs(ctx context.Context, q *db.Queries, userID pgtype.UUID) ([]appapi.UserGroupRef, error) {
	rows, err := q.ListUserGroupRefs(ctx, userID)
	if err != nil {
		return nil, err
	}
	refs := make([]appapi.UserGroupRef, 0, len(rows))
	for _, g := range rows {
		refs = append(refs, appapi.UserGroupRef{Id: openapi_types.UUID(g.ID.Bytes), Name: g.Name})
	}
	return refs, nil
}

// ListUsers lists every account, ordered by username, with its user groups
// (FR-AUTH-008, FR-APP-008). The caller is an administrator (rule admin).
// Both reads run in one read-only REPEATABLE READ transaction, so the
// memberships belong to the same snapshot as the accounts.
func (s *appServer) ListUsers(ctx context.Context, _ appapi.ListUsersRequestObject) (appapi.ListUsersResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	type snapshot struct {
		users       []db.ListUserProfilesRow
		memberships []db.ListAllUserGroupRefsRow
	}
	read, fail := readTx(ctx, s, "listUsers", func(ctx context.Context, q *db.Queries) (snapshot, error) {
		users, err := q.ListUserProfiles(ctx)
		if err != nil {
			return snapshot{}, err
		}
		memberships, err := q.ListAllUserGroupRefs(ctx)
		return snapshot{users, memberships}, err
	})
	if fail != nil {
		return *fail, nil
	}
	users, memberships := read.users, read.memberships
	groups := make(map[pgtype.UUID][]appapi.UserGroupRef, len(users))
	for _, m := range memberships {
		groups[m.UserID] = append(groups[m.UserID], appapi.UserGroupRef{Id: openapi_types.UUID(m.ID.Bytes), Name: m.Name})
	}
	items := make([]appapi.User, 0, len(users))
	for _, u := range users {
		g := groups[u.ID]
		if g == nil {
			g = []appapi.UserGroupRef{}
		}
		items = append(items, userOf(u.ID, u.Username, u.Avatar, u.IsAdmin, u.CreatedAt, g))
	}
	return jsonOK{body: appapi.ListUsers200JSONResponse{Items: items}}, nil
}

// GetUser reads one account (FR-AUTH-008). The router admitted the account
// itself or an administrator; only an administrator caller gets userGroups.
// An unknown ID answers 404 not_found, as another user's ID does for a
// standard caller (IR-AUTH-001).
func (s *appServer) GetUser(ctx context.Context, req appapi.GetUserRequestObject) (appapi.GetUserResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.UserId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	u, err := s.queries.GetUserProfile(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "getUser", err), nil
	}
	var groups []appapi.UserGroupRef
	if caller.IsAdmin {
		if groups, err = groupRefs(dctx, s.queries, id); err != nil {
			return s.storeFailure(ctx, "getUser", err), nil
		}
	}
	return jsonOK{body: userOf(u.ID, u.Username, u.Avatar, u.IsAdmin, u.CreatedAt, groups)}, nil
}

// wouldRemoveLastAdmin locks every administrator row (LockAdministrators)
// and reports whether taking the administrator grant from target would
// leave none (FR-PERM-012, FR-AUTH-009, data-model.md users). It must be
// the first statement of the transaction that changes target, so that
// concurrent revocations and deletions are serialized on the same rows.
func wouldRemoveLastAdmin(ctx context.Context, q *db.Queries, target pgtype.UUID) (bool, error) {
	admins, err := q.LockAdministrators(ctx)
	if err != nil {
		return false, err
	}
	return len(admins) == 1 && slices.Contains(admins, target), nil
}

// adminStatusLocks serializes setAdministratorStatus per target account
// (CON-APP-002). It is per process, like the event hub it orders for; one
// per server would do as well, but appServer's fields live in handlers.go.
var adminStatusLocks keyedMutex

// afterAdminStatusCommit, when set, runs in setAdministratorStatus between
// the commit and SetUserAdmin. Tests set it to widen that window, so a
// missing serialization shows; it is nil in production.
var afterAdminStatusCommit func()

// keyedMutex is a mutex per key; entries exist only while in use.
type keyedMutex struct {
	mu   sync.Mutex
	keys map[uuid.UUID]*keyedEntry
}

type keyedEntry struct {
	held  chan struct{} // one slot: holding the lock is having sent into it
	users int           // holders and waiters, guarded by keyedMutex.mu
}

// lock locks key and returns its unlock function. A wait ends with ctx: lock
// then returns the context's error and holds nothing.
func (k *keyedMutex) lock(ctx context.Context, key uuid.UUID) (unlock func(), err error) {
	k.mu.Lock()
	if k.keys == nil {
		k.keys = map[uuid.UUID]*keyedEntry{}
	}
	e := k.keys[key]
	if e == nil {
		e = &keyedEntry{held: make(chan struct{}, 1)}
		k.keys[key] = e
	}
	e.users++
	k.mu.Unlock()
	release := func() {
		k.mu.Lock()
		if e.users--; e.users == 0 {
			delete(k.keys, key)
		}
		k.mu.Unlock()
	}
	select {
	case e.held <- struct{}{}:
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
	return func() {
		<-e.held
		release()
	}, nil
}

// SetAdministratorStatus grants or revokes the direct administrator grant of
// an account (FR-PERM-001, FR-PERM-011, FR-PERM-012, FR-APP-014). A
// revocation that would leave no administrator answers 409
// last_administrator and changes nothing; the check and the change run in
// one transaction under the lock of all administrator rows, so two
// concurrent revocations of the last two administrators cannot both
// succeed. The new status applies from the account's next request, because
// the router reads it with the session (FR-PERM-011). After the commit the
// account's open event streams get the new administrator flag, the account
// gets a resource_changed rights event and the account and the
// administrators a resource_changed user event (CON-APP-002).
func (s *appServer) SetAdministratorStatus(ctx context.Context, req appapi.SetAdministratorStatusRequestObject) (appapi.SetAdministratorStatusResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The member isAdmin is required.", FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	target := pgtype.UUID{Bytes: req.UserId, Valid: true}
	// Changes of one account's status run one at a time from before the
	// transaction until the hub is told, so the hub sees them in commit
	// order (a grant and a revocation committed back to back never reach
	// it reversed). Taken before any database lock and never while holding
	// one, so it cannot deadlock with LockAdministrators.
	unlock, err := adminStatusLocks.lock(ctx, req.UserId)
	if err != nil {
		return s.storeFailure(ctx, "setAdministratorStatus", err), nil
	}
	defer unlock()
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "setAdministratorStatus", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if !req.Body.IsAdmin {
		last, err := wouldRemoveLastAdmin(dctx, q, target)
		if err != nil {
			return s.storeFailure(ctx, "setAdministratorStatus", err), nil
		}
		if last {
			return errLastAdministrator, nil
		}
	}
	u, err := q.SetUserAdministrator(dctx, db.SetUserAdministratorParams{ID: target, IsAdmin: req.Body.IsAdmin})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "setAdministratorStatus", err), nil
	}
	groups, err := groupRefs(dctx, q, target)
	if err != nil {
		return s.storeFailure(ctx, "setAdministratorStatus", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "setAdministratorStatus", err), nil
	}
	if afterAdminStatusCommit != nil {
		afterAdminStatusCommit()
	}
	// The open streams of the account see the new status at once; then
	// the account re-reads its rights and everyone allowed the profile.
	id := store.UUIDOf(target)
	s.events.SetUserAdmin(id, u.IsAdmin)
	s.publish(ctx, events.Changed(events.ResourceRights, id), RightsAudience(id))
	s.publish(ctx, events.Changed(events.ResourceUser, id), events.SelfOrAdmin(id))
	return jsonOK{body: userOf(u.ID, u.Username, u.Avatar, u.IsAdmin, u.CreatedAt, groups)}, nil
}

// DeleteUser deletes an account (FR-AUTH-009, FR-PERM-012, FR-APP-008):
// its sessions end at once, and its permission set with its grants, its
// group memberships and its recovery links are removed with it (the
// cascades of users_admin.sql). Deleting the last administrator, the caller
// included, answers 409 last_administrator under the same lock as
// SetAdministratorStatus; an unknown ID answers 404 not_found. After the
// commit the account's open event streams end (signed_out) and the
// administrators get a resource_deleted user event and a resource_changed
// invitation event for each invitation that named the account
// (CON-APP-002).
func (s *appServer) DeleteUser(ctx context.Context, req appapi.DeleteUserRequestObject) (appapi.DeleteUserResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	target := pgtype.UUID{Bytes: req.UserId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteUser", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	last, err := wouldRemoveLastAdmin(dctx, q, target)
	if err != nil {
		return s.storeFailure(ctx, "deleteUser", err), nil
	}
	if last {
		return errLastAdministrator, nil
	}
	// FOR UPDATE on the target, after the administrator rows: a sign-in of
	// the target (FOR NO KEY UPDATE on the same row) waits, so the lock
	// order is the sign-in's (account row, then its sessions).
	if _, err := q.LockUserAccount(dctx, target); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "deleteUser", err), nil
	}
	gone, failure := s.deleteAccount(dctx, q, target, "deleteUser")
	if failure != nil {
		return *failure, nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "deleteUser", err), nil
	}
	s.accountDeleted(ctx, target, gone)
	return noContent{}, nil
}

// accountGone is what a committed account deletion changed, for
// accountDeleted: the ended sessions and device tokens, the invitations that named the account
// and the user groups it belonged to.
type accountGone struct {
	sessions, invitations, groups []pgtype.UUID
}

// deleteAccount deletes a locked account inside the caller's transaction.
// The caller holds the account row FOR UPDATE (LockUserAccount), taken after
// LockAdministrators where that applies; the lock conflicts with every
// insert that references the account, so nothing new can point at it
// before the commit. In that order it then reads the account's user groups
// (their member counts change), deletes the account's sessions and clears
// its invitation references explicitly, before the cascade would, so it
// knows their IDs, and deletes the row. It returns what changed, or the
// answer of a database error.
func (s *appServer) deleteAccount(ctx context.Context, q *db.Queries, userID pgtype.UUID, op string) (gone accountGone, failure *apiError) {
	fail := func(err error) (accountGone, *apiError) {
		a := s.storeFailure(ctx, op, err)
		return accountGone{}, &a
	}
	refs, err := q.ListUserGroupRefs(ctx, userID)
	if err != nil {
		return fail(err)
	}
	for _, g := range refs {
		gone.groups = append(gone.groups, g.ID)
	}
	if gone.sessions, err = q.DeleteAllUserAccess(ctx, userID); err != nil {
		return fail(err)
	}
	if gone.invitations, err = q.DetachUserInvitations(ctx, userID); err != nil {
		return fail(err)
	}
	// One row: the account is locked, so it exists.
	if _, err := q.DeleteUserAccount(ctx, userID); err != nil {
		return fail(err)
	}
	return gone, nil
}

// accountDeleted tells the event hub about a committed account deletion
// (CON-APP-002): the account's sessions' streams end (signed_out), the
// administrators get a resource_deleted user event, a resource_changed
// userGroup event for each group the account belonged to (its members
// changed) and a resource_changed invitation event for each invitation that
// named the account.
func (s *appServer) accountDeleted(ctx context.Context, userID pgtype.UUID, gone accountGone) {
	s.endSessions(gone.sessions...)
	s.publish(ctx, events.Deleted(events.ResourceUser, store.UUIDOf(userID)), events.Administrators())
	for _, id := range gone.groups {
		s.publish(ctx, events.Changed(events.ResourceUserGroup, store.UUIDOf(id)), events.Administrators())
	}
	for _, id := range gone.invitations {
		s.publish(ctx, events.Changed(events.ResourceInvitation, store.UUIDOf(id)), events.Administrators())
	}
}

// EndUserSessions ends every session and device token of an account at once,
// the caller's own included (FR-AUTH-005, FR-AUTH-017, FR-APP-008): their
// tokens stop working on the next request. An unknown ID answers 404 not_found. The
// account row is locked like a sign-in locks it, so a sign-in running at
// the same time ends up either ended or after this call.
func (s *appServer) EndUserSessions(ctx context.Context, req appapi.EndUserSessionsRequestObject) (appapi.EndUserSessionsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	target := pgtype.UUID{Bytes: req.UserId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "endUserSessions", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockUserForSessionEnd(dctx, target); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "endUserSessions", err), nil
	}
	ended, err := q.DeleteAllUserAccess(dctx, target)
	if err != nil {
		return s.storeFailure(ctx, "endUserSessions", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "endUserSessions", err), nil
	}
	s.endSessions(ended...) // their open event streams end (CON-APP-002)
	return noContent{}, nil
}
