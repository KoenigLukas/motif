package httpapi

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("getMe", "listMySessions", "endMySession", "endMyOtherSessions") }

// loadMe reads the profile of userID as the Me representation: the profile
// fields without any secret, the number of live sessions and, for an
// administrator, the user groups (FR-AUTH-008, NFR-AUTH-004). It returns
// pgx.ErrNoRows when the account does not exist. Other handlers that answer
// Me (updateMe, changeMyPassword) use it too.
func loadMe(ctx context.Context, q *db.Queries, userID pgtype.UUID, now time.Time) (appapi.Me, error) {
	u, err := q.GetUserProfile(ctx, userID)
	if err != nil {
		return appapi.Me{}, err
	}
	n, err := q.CountUserSessions(ctx, db.CountUserSessionsParams{UserID: userID, Now: now})
	if err != nil {
		return appapi.Me{}, err
	}
	me := appapi.Me{
		Id:           openapi_types.UUID(u.ID.Bytes),
		Username:     u.Username,
		Avatar:       u.Avatar,
		IsAdmin:      u.IsAdmin,
		CreatedAt:    u.CreatedAt.UTC(),
		SessionCount: int(n),
	}
	if u.IsAdmin {
		groups, err := q.ListUserGroupRefs(ctx, userID)
		if err != nil {
			return appapi.Me{}, err
		}
		refs := make([]appapi.UserGroupRef, 0, len(groups))
		for _, g := range groups {
			refs = append(refs, appapi.UserGroupRef{Id: openapi_types.UUID(g.ID.Bytes), Name: g.Name})
		}
		me.UserGroups = &refs
	}
	return me, nil
}

// GetMe answers the caller's own profile (FR-AUTH-008, FR-APP-002).
func (s *appServer) GetMe(ctx context.Context, _ appapi.GetMeRequestObject) (appapi.GetMeResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	me, err := loadMe(dctx, s.queries, caller.UserID, s.now())
	switch {
	case errors.Is(err, pgx.ErrNoRows): // deleted after the session lookup
		return errUnauthenticated, nil
	case err != nil:
		return s.storeFailure(ctx, "getMe", err), nil
	}
	return jsonOK{body: me}, nil
}

// ListMySessions lists the caller's live sessions, most recently refreshed
// first, marking the one of this request as current (FR-AUTH-016). It never
// returns a token or token hash (FR-APP-005).
func (s *appServer) ListMySessions(ctx context.Context, _ appapi.ListMySessionsRequestObject) (appapi.ListMySessionsResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListUserSessions(dctx, db.ListUserSessionsParams{UserID: caller.UserID, Now: s.now()})
	if err != nil {
		return s.storeFailure(ctx, "listMySessions", err), nil
	}
	items := make([]appapi.AuthSession, 0, len(rows))
	for _, r := range rows {
		items = append(items, appapi.AuthSession{
			Id:              openapi_types.UUID(r.ID.Bytes),
			DeviceLabel:     r.DeviceLabel,
			CreatedAt:       r.CreatedAt.UTC(),
			LastRefreshedAt: r.LastRefreshedAt.UTC(),
			Current:         r.ID == caller.SessionID,
		})
	}
	return jsonOK{body: appapi.ListMySessions200JSONResponse{Items: items}}, nil
}

// EndMySession ends one of the caller's own sessions (FR-AUTH-016). A
// session of another user or an unknown one answers 404 not_found and ends
// nothing; that is the operation's custom authorization rule. Ending the
// current session behaves like logout and clears both cookies
// (FR-AUTH-005).
func (s *appServer) EndMySession(ctx context.Context, req appapi.EndMySessionRequestObject) (appapi.EndMySessionResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.AuthSessionId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	n, err := s.queries.DeleteUserSession(dctx, db.DeleteUserSessionParams{ID: id, UserID: caller.UserID})
	switch {
	case err != nil:
		return s.storeFailure(ctx, "endMySession", err), nil
	case n == 0:
		return errNotFound, nil
	}
	s.endSessions(id) // its open event streams end (CON-APP-002)
	if id == caller.SessionID {
		return signedOut{}, nil
	}
	return noContent{}, nil
}

// EndMyOtherSessions ends all of the caller's sessions except the current
// one; with none it succeeds without change (FR-AUTH-016).
func (s *appServer) EndMyOtherSessions(ctx context.Context, _ appapi.EndMyOtherSessionsRequestObject) (appapi.EndMyOtherSessionsResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ended, err := s.queries.DeleteOtherUserSessions(dctx, db.DeleteOtherUserSessionsParams{UserID: caller.UserID, CurrentID: caller.SessionID})
	if err != nil {
		return s.storeFailure(ctx, "endMyOtherSessions", err), nil
	}
	s.endSessions(ended...) // their open event streams end (CON-APP-002)
	return noContent{}, nil
}
