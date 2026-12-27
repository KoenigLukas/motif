package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Device tokens: the access of a program such as Home Assistant (FR-AUTH-017,
// D-272, ADR 0161). The router accepts one only on the operations whose
// security names deviceToken (credentialOf).

func init() {
	implementApp("createDeviceToken", "revokeCurrentDeviceToken", "listMyDeviceTokens", "revokeMyDeviceToken")
}

// MaxDeviceTokensPerUser is the number of device tokens an account keeps
// (D-272); a new one at the limit ends the least recently used one.
const MaxDeviceTokensPerUser = 10

const (
	// deviceTokenUseEvery is how old the stored last use must be before a use
	// is written again (data-model.md device_tokens).
	deviceTokenUseEvery = time.Hour
	// deviceTokenUseRetry is the wait after a write that failed.
	deviceTokenUseRetry = time.Minute
)

func (e apiError) VisitCreateDeviceTokenResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitRevokeCurrentDeviceTokenResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitListMyDeviceTokensResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitRevokeMyDeviceTokenResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonCreated) VisitCreateDeviceTokenResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}

func (a jsonOK) VisitListMyDeviceTokensResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a noContent) VisitRevokeCurrentDeviceTokenResponse(w http.ResponseWriter) error {
	return a.write(w)
}
func (a noContent) VisitRevokeMyDeviceTokenResponse(w http.ResponseWriter) error { return a.write(w) }

const deviceTokenBoundsMessage = "A username of 1 to 64 characters, a password of 1 to 256 characters and a name of 1 to 100 characters are required."

// CreateDeviceToken exchanges a username and password for a device token
// (FR-AUTH-017, NFR-AUTH-005). The password is checked exactly as Login does
// (verifyPassword), but no session starts and no cookie is set. The name is
// cleaned like every name from outside (library.TagText) before it is
// checked, so a blank one is 400 validation_failed. Under the account lock
// of a sign-in (lockVerified) the least recently used tokens beyond
// MaxDeviceTokensPerUser-1 end first; after the commit their event streams
// close. Only the token's keyed hash is stored (ADR 0010).
func (s *appServer) CreateDeviceToken(ctx context.Context, req appapi.CreateDeviceTokenRequestObject) (appapi.CreateDeviceTokenResponseObject, error) {
	body := req.Body
	if body == nil {
		return fieldErrors(errcode.ValidationFailed, deviceTokenBoundsMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	name := library.TagText(body.Name)
	if problems := append(loginProblems(body.Username, body.Password), validateName(name)...); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, deviceTokenBoundsMessage, problems...), nil
	}
	if s.pool == nil || s.hasher == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}
	v, refusal, err := s.verifyPassword(ctx, "createDeviceToken", body.Username, *body.Password)
	switch {
	case err != nil:
		return nil, err
	case refusal != nil:
		return *refusal, nil
	}
	defer v.attempt.Abort() // no effect once Succeed ran

	token, err := auth.NewToken(nil)
	if err != nil {
		return nil, err // 500; nothing was stored
	}
	id, err := store.NewID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	now := s.now()
	evicted, failure := inTx(ctx, s, "createDeviceToken", pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) ([]pgtype.UUID, error) {
		if err := lockVerified(ctx, q, v); errors.Is(err, errAccountGone) || errors.Is(err, errPasswordChanged) {
			return nil, txRefusal(errInvalidCredentials) // as Login
		} else if err != nil {
			return nil, err
		}
		evicted, err := q.TrimUserDeviceTokens(ctx, db.TrimUserDeviceTokensParams{UserID: v.userID, Keep: MaxDeviceTokensPerUser - 1})
		if err != nil {
			return nil, err
		}
		return evicted, q.InsertDeviceToken(ctx, db.InsertDeviceTokenParams{
			ID: id, UserID: v.userID, TokenHmac: s.keyed.Sum(token), Name: name, CreatedAt: now,
		})
	})
	if failure != nil {
		return *failure, nil
	}
	v.attempt.Succeed()
	s.endSessions(evicted...) // their open event streams end (CON-APP-002)
	return jsonCreated{body: appapi.CreateDeviceToken201JSONResponse{Id: openapi_types.UUID(id.Bytes), Token: &token}}, nil
}

// RevokeCurrentDeviceToken ends the device token of this request
// (FR-AUTH-017). The router admits no session here.
func (s *appServer) RevokeCurrentDeviceToken(ctx context.Context, _ appapi.RevokeCurrentDeviceTokenRequestObject) (appapi.RevokeCurrentDeviceTokenResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || !caller.DeviceToken || s.queries == nil {
		return errUnauthenticated, nil
	}
	// Not found means it was revoked meanwhile: it has ended either way.
	if _, failure := s.endDeviceToken(ctx, "revokeCurrentDeviceToken", caller.SessionID, caller.UserID); failure != nil {
		return *failure, nil
	}
	return noContent{}, nil
}

// ListMyDeviceTokens lists the caller's device tokens, most recently used
// first (FR-AUTH-017). It never returns a token or its hash (FR-APP-005).
func (s *appServer) ListMyDeviceTokens(ctx context.Context, _ appapi.ListMyDeviceTokensRequestObject) (appapi.ListMyDeviceTokensResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListUserDeviceTokens(dctx, caller.UserID)
	if err != nil {
		return s.storeFailure(ctx, "listMyDeviceTokens", err), nil
	}
	items := make([]appapi.DeviceToken, 0, len(rows))
	for _, r := range rows {
		items = append(items, appapi.DeviceToken{
			Id: openapi_types.UUID(r.ID.Bytes), Name: r.Name, CreatedAt: r.CreatedAt.UTC(), LastUsedAt: r.LastUsedAt.UTC(),
		})
	}
	return jsonOK{body: appapi.ListMyDeviceTokens200JSONResponse{Items: items}}, nil
}

// RevokeMyDeviceToken ends one of the caller's device tokens (FR-AUTH-017).
// One of another user or an unknown one answers 404 not_found and ends
// nothing; that is the operation's custom authorization rule. What plays goes
// on.
func (s *appServer) RevokeMyDeviceToken(ctx context.Context, req appapi.RevokeMyDeviceTokenRequestObject) (appapi.RevokeMyDeviceTokenResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	found, failure := s.endDeviceToken(ctx, "revokeMyDeviceToken", pgtype.UUID{Bytes: req.DeviceTokenId, Valid: true}, caller.UserID)
	switch {
	case failure != nil:
		return *failure, nil
	case !found:
		return errNotFound, nil
	}
	return noContent{}, nil
}

// endDeviceToken deletes one device token of the user and closes its event
// streams (CON-APP-002). found is false when the user has no such token.
func (s *appServer) endDeviceToken(ctx context.Context, op string, id, userID pgtype.UUID) (found bool, failure *apiError) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	n, err := s.queries.DeleteUserDeviceToken(dctx, db.DeleteUserDeviceTokenParams{ID: id, UserID: userID})
	if err != nil {
		a := s.storeFailure(ctx, op, err)
		return false, &a
	}
	if n == 0 {
		return false, nil
	}
	s.endSessions(id)
	return true, nil
}

// deviceTokenUse writes the last use of device tokens: in the background, so
// neither a slow nor a failed write touches the request, and only when the
// stored one is deviceTokenUseEvery old. One write per token runs at a time,
// and a failed one is repeated after deviceTokenUseRetry at the earliest.
type deviceTokenUse struct {
	store DeviceTokenStore // nil: nothing is written
	now   func() time.Time
	log   *slog.Logger

	mu sync.Mutex
	// started holds when the running or failed writes started, by token ID.
	started map[pgtype.UUID]time.Time
}

// record notes a use of the token whose stored last use is last.
func (u *deviceTokenUse) record(ctx context.Context, id pgtype.UUID, last time.Time) {
	now := u.now()
	if u.store == nil || now.Sub(last) < deviceTokenUseEvery || !u.begin(id, now) {
		return
	}
	ctx = context.WithoutCancel(ctx) // the write outlives the request
	go func() {
		ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
		defer cancel()
		err := supervise.Recover(u.log, "device token use", func() error {
			return u.store.TouchDeviceToken(ctx, id, now, now.Add(-deviceTokenUseEvery))
		})
		if err != nil {
			u.log.LogAttrs(ctx, slog.LevelWarn, "last use of a device token not recorded",
				slog.String("device_token_id", id.String()), slog.String("error", err.Error()))
			return
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		delete(u.started, id)
	}()
}

// begin reports whether a write for the token may start now, and notes it.
func (u *deviceTokenUse) begin(id pgtype.UUID, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	maps.DeleteFunc(u.started, func(_ pgtype.UUID, at time.Time) bool { return now.Sub(at) >= deviceTokenUseRetry })
	if _, ok := u.started[id]; ok {
		return false
	}
	if u.started == nil {
		u.started = map[pgtype.UUID]time.Time{}
	}
	u.started[id] = now
	return true
}
