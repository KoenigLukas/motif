package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("login", "refreshSession", "logout") }

// MaxSessionsPerUser is the number of sign-in sessions an account keeps
// (NFR-AUTH-004, fixed by D-008; not configurable). A sign-in at the limit
// ends the least recently used session: the one refreshed longest ago, since
// a client in use refreshes its access token every access lifetime.
const MaxSessionsPerUser = 5

// Bounds of LoginRequest (app-api.yaml): username 1 to 64 characters,
// password (schema Password) 1 to 256.
const (
	maxLoginUsername = appapi.RuleLoginRequestUsernameMaxLength
	maxLoginPassword = appapi.RulePasswordMaxLength
)

// errAccountGone means the account was deleted between the password check
// and the start of its session.
var errAccountGone = errors.New("httpapi: the account no longer exists")

// passwordHasher is what the handlers use of *auth.Hasher (ADR 0010). It is
// an interface so integration tests can pause a verification to order it
// against a concurrent password change.
type passwordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	Verify(ctx context.Context, password, encoded string) (match, needsRehash bool, err error)
	DummyVerify(ctx context.Context, password string) error
}

// hasherOf returns h as a passwordHasher, and a nil interface for a nil h,
// so the handlers' s.hasher == nil checks keep working.
func hasherOf(h *auth.Hasher) passwordHasher {
	if h == nil {
		return nil
	}
	return h
}

// endSessions tells the event hub that the given sessions ended, so their
// open streams send signed_out and close (CON-APP-002, FR-AUTH-005). Call
// it only after the transaction that deleted them committed, with exactly
// the deleted sessions: every query that deletes auth_sessions rows is
// listed in TestSessionEndingQueriesSignalTheHub.
func (s *appServer) endSessions(ids ...pgtype.UUID) {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id.Valid {
			out = append(out, uuid.UUID(id.Bytes))
		}
	}
	s.events.EndSessions(out...)
}

// publish hands a change notification to the event hub (ADR 0012,
// CON-APP-002). Call it only after the change committed, never for a
// refused or failed request. A closed hub (shutdown) is no fault; an
// invalid event is a programming error and is logged.
func (s *appServer) publish(ctx context.Context, ev events.ChangeEvent, aud events.Audience) {
	s.events.PublishLogged(ctx, s.log, ev, aud)
}

// errPasswordChanged means the stored password hash is no longer the one
// that was verified when the session was about to start: the password was
// changed (changeMyPassword, recovery) or rehashed by another sign-in in
// between. The sign-in is refused like a wrong password.
var errPasswordChanged = errors.New("httpapi: the password changed during sign-in")

// Login signs a user in (FR-AUTH-003, NFR-AUTH-004, NFR-AUTH-005, ADR 0011).
//
// The per-username throttle is asked first, so a paused username's password
// is never evaluated. An unknown username runs a dummy Argon2id verification
// and counts as a failure exactly like a wrong password, so neither the
// answer, its timing nor the throttle reveals whether the account exists
// (NFR-SEC-003). A match starts a session (startSession), stores a rehash
// when the stored hash uses parameters below the current ones (ADR 0010),
// clears the throttle streak and sets both cookies. When the password
// changed between the verification and the account lock of startSession,
// the sign-in answers 401 invalid_credentials and counts neither as a
// success nor as a failure for the throttle (Abort): the submitted password
// was right when it was checked, so it is no guessing attempt, but it no
// longer signs in (FR-AUTH-007).
func (s *appServer) Login(ctx context.Context, req appapi.LoginRequestObject) (appapi.LoginResponseObject, error) {
	body := req.Body
	if body == nil {
		return fieldErrors(errcode.ValidationFailed, loginBoundsMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	if problems := loginProblems(body); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, loginBoundsMessage, problems...), nil
	}
	password := *body.Password
	if s.pool == nil || s.hasher == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}

	attempt, wait, ok := s.throttle.Begin(body.Username)
	if !ok {
		return throttled(wait), nil
	}
	defer attempt.Abort() // no effect once Fail or Succeed ran

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	user, err := s.queries.GetUserByUsername(dctx, body.Username)
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := s.hasher.DummyVerify(ctx, password); err != nil {
			return s.hashingFailure(ctx, err)
		}
		attempt.Fail()
		return errInvalidCredentials, nil
	case err != nil:
		return s.storeFailure(ctx, "login", err), nil
	}

	match, needsRehash, err := s.hasher.Verify(ctx, password, user.PasswordHash)
	if errors.Is(err, auth.ErrMalformedHash) {
		// Fails closed, and takes as long as a real verification.
		s.log.LogAttrs(ctx, slog.LevelError, "stored password hash is malformed", slog.String("user_id", user.ID.String()))
		if err := s.hasher.DummyVerify(ctx, password); err != nil {
			return s.hashingFailure(ctx, err)
		}
		match, err = false, nil
	}
	if err != nil {
		return s.hashingFailure(ctx, err)
	}
	if !match {
		attempt.Fail()
		return errInvalidCredentials, nil
	}

	var rehash string
	if needsRehash {
		if rehash, err = s.hasher.Hash(ctx, password); err != nil {
			// The sign-in still succeeds; the next one tries again.
			s.log.LogAttrs(ctx, slog.LevelWarn, "password rehash skipped",
				slog.String("user_id", user.ID.String()), slog.String("error", err.Error()))
			rehash = ""
		}
	}

	me, tokens, err := s.startSession(ctx, user.ID, user.PasswordHash, rehash)
	switch {
	case errors.Is(err, errAccountGone), errors.Is(err, errPasswordChanged):
		return errInvalidCredentials, nil // the deferred Abort records nothing
	case errors.Is(err, auth.ErrRandom):
		return nil, err // 500; nothing was stored (FR-AUTH-012)
	case err != nil:
		return s.storeFailure(ctx, "login", err), nil
	}
	attempt.Succeed()
	return signedIn{tokens: tokens, body: me}, nil
}

const loginBoundsMessage = "A username of 1 to 64 characters and a password of 1 to 256 characters are required."

// loginProblems checks LoginRequest's bounds (app-api.yaml) and returns one
// problem per member at fault: required (missing or empty) or too_long.
// Lengths count code points, as JSON Schema does.
func loginProblems(body *appapi.LoginRequest) []FieldProblem {
	var out []FieldProblem
	check := func(field string, value *string, maxLen int) {
		switch {
		case value == nil || *value == "":
			out = append(out, FieldProblem{Field: field, Problem: ProblemRequired})
		case utf8.RuneCountInString(*value) > maxLen:
			out = append(out, FieldProblem{Field: field, Problem: ProblemTooLong})
		}
	}
	check("/username", &body.Username, maxLoginUsername)
	check("/password", body.Password, maxLoginPassword)
	return out
}

// hashingFailure answers a password verification that could not run:
// 429 when no hashing slot became free in time (errHashingBusy), else 500.
func (s *appServer) hashingFailure(ctx context.Context, err error) (appapi.LoginResponseObject, error) {
	if errors.Is(err, auth.ErrBusy) {
		s.log.LogAttrs(ctx, slog.LevelWarn, "password hashing busy", slog.String("error", err.Error()))
		return errHashingBusy, nil
	}
	return nil, err
}

// newSessionTokens returns a fresh access and refresh token pair (ADR 0011).
func (s *appServer) newSessionTokens() (sessionTokens, error) {
	access, err := auth.NewToken(nil)
	if err != nil {
		return sessionTokens{}, err
	}
	refresh, err := auth.NewToken(nil)
	if err != nil {
		return sessionTokens{}, err
	}
	return sessionTokens{access: access, refresh: refresh, maxAge: s.auth.RefreshIdleLifetime.Std()}, nil
}

// startSession creates a session for userID in one transaction and returns
// the caller's profile and the session's tokens. Under a lock on the
// account row it first deletes the account's idle-expired sessions and the
// least recently refreshed ones beyond MaxSessionsPerUser-1, so concurrent
// sign-ins never leave more than MaxSessionsPerUser sessions (NFR-AUTH-004,
// data-model.md auth_sessions). Under the same lock it checks that the
// stored hash is still verifiedHash, else it creates nothing and returns
// errPasswordChanged. Every flow that sets a password updates the row, so it
// and this lock wait for each other: a session never starts from a password
// that was replaced before the session was stored (FR-AUTH-007). When
// rehash is set, it replaces verifiedHash (ADR 0010); the lock already
// guarantees the hash is unchanged.
func (s *appServer) startSession(ctx context.Context, userID pgtype.UUID, verifiedHash, rehash string) (appapi.Me, sessionTokens, error) {
	tokens, err := s.newSessionTokens()
	if err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	id, err := store.NewID()
	if err != nil {
		return appapi.Me{}, sessionTokens{}, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	now := s.now()
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	defer store.RollbackLive(tx, ctx)
	q := s.queries.WithTx(tx)

	locked, err := q.LockUserForSignIn(ctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return appapi.Me{}, sessionTokens{}, errAccountGone
	case err != nil:
		return appapi.Me{}, sessionTokens{}, err
	case locked.PasswordHash != verifiedHash:
		// The password changed after it was verified (changeMyPassword,
		// recovery, or another sign-in's rehash): the transaction rolls
		// back and no session is created (FR-AUTH-007).
		return appapi.Me{}, sessionTokens{}, errPasswordChanged
	}
	evicted, err := q.TrimUserSessions(ctx, db.TrimUserSessionsParams{UserID: userID, Now: now, Keep: MaxSessionsPerUser - 1})
	if err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	if err := q.InsertSession(ctx, db.InsertSessionParams{
		ID:                   id,
		UserID:               userID,
		AccessHmac:           s.keyed.Sum(tokens.access),
		AccessExpiresAt:      now.Add(s.auth.AccessLifetime.Std()),
		RefreshHmac:          s.keyed.Sum(tokens.refresh),
		RefreshIdleExpiresAt: now.Add(s.auth.RefreshIdleLifetime.Std()),
		DeviceLabel:          deviceLabel(requestInfoFrom(ctx).userAgent),
		CreatedAt:            now,
	}); err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	if rehash != "" {
		if _, err := q.UpdatePasswordHashIfUnchanged(ctx, db.UpdatePasswordHashIfUnchangedParams{ID: userID, OldHash: verifiedHash, NewHash: rehash}); err != nil {
			return appapi.Me{}, sessionTokens{}, err
		}
	}
	me, err := loadMe(ctx, q, userID, now)
	if err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	// The evicted and idle-expired sessions' streams end (CON-APP-002).
	s.endSessions(evicted...)
	return me, tokens, nil
}

// RefreshSession rotates the session of the refresh cookie (FR-AUTH-004,
// NFR-AUTH-007, ADR 0011). In one transaction, with the session row
// locked:
//
//   - a token that is no session's current or previous refresh token: 401;
//   - the previous (already rotated) token of a session: the session is
//     deleted, so both of its current tokens stop working, and 401;
//   - a session past its refresh idle lifetime: deleted, and 401;
//   - otherwise both tokens are replaced, the presented one is kept as the
//     previous token, the idle lifetime and last_refreshed_at restart, and
//     both cookies are set again.
//
// A deleted session's open event streams end (signed_out, CON-APP-002).
func (s *appServer) RefreshSession(ctx context.Context, _ appapi.RefreshSessionRequestObject) (appapi.RefreshSessionResponseObject, error) {
	presented, ok := RefreshTokenFrom(ctx)
	if !ok {
		return errUnauthenticated, nil
	}
	if s.pool == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}
	tokens, err := s.newSessionTokens()
	if err != nil {
		return nil, err
	}
	now := s.now()
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "refreshSession", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	row, err := q.GetSessionByRefreshHMAC(dctx, s.keyed.Sum(presented))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errUnauthenticated, nil
	case err != nil:
		return s.storeFailure(ctx, "refreshSession", err), nil
	}
	if row.Reused || !now.Before(row.RefreshIdleExpiresAt) {
		if _, err := q.DeleteSession(dctx, row.ID); err != nil {
			return s.storeFailure(ctx, "refreshSession", err), nil
		}
		if err := tx.Commit(dctx); err != nil {
			return s.storeFailure(ctx, "refreshSession", err), nil
		}
		s.endSessions(row.ID)
		if row.Reused {
			s.log.LogAttrs(ctx, slog.LevelWarn, "rotated refresh token presented again; session ended",
				slog.String("session_id", row.ID.String()))
		}
		return errUnauthenticated, nil
	}
	if _, err := q.RotateSession(dctx, db.RotateSessionParams{
		ID:                   row.ID,
		AccessHmac:           s.keyed.Sum(tokens.access),
		AccessExpiresAt:      now.Add(s.auth.AccessLifetime.Std()),
		RefreshHmac:          s.keyed.Sum(tokens.refresh),
		RefreshIdleExpiresAt: now.Add(s.auth.RefreshIdleLifetime.Std()),
		Now:                  now,
	}); err != nil {
		return s.storeFailure(ctx, "refreshSession", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "refreshSession", err), nil
	}
	return rotated{tokens: tokens}, nil
}

// Logout ends the caller's current session and clears both cookies
// (FR-AUTH-005, FR-APP-013). Deleting the row stops both tokens at once
// (ADR 0011), and the session's open event streams end (CON-APP-002).
func (s *appServer) Logout(ctx context.Context, _ appapi.LogoutRequestObject) (appapi.LogoutResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	if _, err := s.queries.DeleteSession(dctx, caller.SessionID); err != nil {
		return s.storeFailure(ctx, "logout", err), nil
	}
	s.endSessions(caller.SessionID)
	return signedOut{}, nil
}
