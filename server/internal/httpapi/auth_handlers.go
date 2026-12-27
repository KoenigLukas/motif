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
// clears the throttle streak and sets both cookies (verifyPassword, which
// createDeviceToken shares). When the password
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
	if problems := loginProblems(body.Username, body.Password); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, loginBoundsMessage, problems...), nil
	}
	if s.pool == nil || s.hasher == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}
	v, refusal, err := s.verifyPassword(ctx, "login", body.Username, *body.Password)
	switch {
	case err != nil:
		return nil, err
	case refusal != nil:
		return *refusal, nil
	}
	defer v.attempt.Abort() // no effect once Succeed ran

	me, tokens, err := s.startSession(ctx, v)
	switch {
	case errors.Is(err, errAccountGone), errors.Is(err, errPasswordChanged):
		return errInvalidCredentials, nil // the deferred Abort records nothing
	case errors.Is(err, auth.ErrRandom):
		return nil, err // 500; nothing was stored (FR-AUTH-012)
	case err != nil:
		return s.storeFailure(ctx, "login", err), nil
	}
	v.attempt.Succeed()
	return signedIn{tokens: tokens, body: me}, nil
}

// verifiedPassword is an account whose password verifyPassword checked.
type verifiedPassword struct {
	userID pgtype.UUID
	// hash is the stored hash the password matched; lockVerified compares it
	// again under the account lock.
	hash string
	// rehash, when not empty, replaces hash (ADR 0010).
	rehash string
	// attempt is the open throttle attempt: the caller ends it with Succeed
	// once the credential is stored, else with Abort.
	attempt *auth.Attempt
}

// verifyPassword is the credential check that login and createDeviceToken
// share, as described on Login: the throttle, the password with a dummy
// verification for an unknown username, and a new hash when the stored one
// is outdated. Without a refusal or an error the attempt is left open. op is
// the operation in the log of a store failure.
func (s *appServer) verifyPassword(ctx context.Context, op, username, password string) (v verifiedPassword, refusal *apiError, err error) {
	attempt, wait, ok := s.throttle.Begin(username)
	if !ok {
		a := throttled(wait)
		return v, &a, nil
	}
	defer func() {
		if v.attempt == nil {
			attempt.Abort() // no effect once Fail ran
		}
	}()

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	user, err := s.queries.GetUserByUsername(dctx, username)
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := s.hasher.DummyVerify(ctx, password); err != nil {
			return s.hashingFailure(ctx, err)
		}
		attempt.Fail()
		return v, &errInvalidCredentials, nil
	case err != nil:
		a := s.storeFailure(ctx, op, err)
		return v, &a, nil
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
		return v, &errInvalidCredentials, nil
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

	return verifiedPassword{userID: user.ID, hash: user.PasswordHash, rehash: rehash, attempt: attempt}, nil, nil
}

// lockVerified locks the account row for the transaction that stores a new
// credential and, under the lock, checks that the stored hash is still the
// verified one and replaces it with the rehash when there is one. It returns
// errAccountGone or errPasswordChanged when the account or the password is no
// longer the verified one; the transaction then rolls back.
func lockVerified(ctx context.Context, q *db.Queries, v verifiedPassword) error {
	locked, err := q.LockUserForSignIn(ctx, v.userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errAccountGone
	case err != nil:
		return err
	case locked.PasswordHash != v.hash:
		// The password changed after it was verified (changeMyPassword,
		// recovery, or another sign-in's rehash) (FR-AUTH-007).
		return errPasswordChanged
	}
	if v.rehash == "" {
		return nil
	}
	_, err = q.UpdatePasswordHashIfUnchanged(ctx, db.UpdatePasswordHashIfUnchangedParams{ID: v.userID, OldHash: v.hash, NewHash: v.rehash})
	return err
}

const loginBoundsMessage = "A username of 1 to 64 characters and a password of 1 to 256 characters are required."

// loginProblems checks the bounds of the username and password of
// LoginRequest and DeviceTokenRequest (app-api.yaml) and returns one problem per member at fault: required (missing or empty) or too_long.
// Lengths count code points, as JSON Schema does.
func loginProblems(username string, password *string) []FieldProblem {
	var out []FieldProblem
	check := func(field string, value *string, maxLen int) {
		switch {
		case value == nil || *value == "":
			out = append(out, FieldProblem{Field: field, Problem: ProblemRequired})
		case utf8.RuneCountInString(*value) > maxLen:
			out = append(out, FieldProblem{Field: field, Problem: ProblemTooLong})
		}
	}
	check("/username", &username, maxLoginUsername)
	check("/password", password, maxLoginPassword)
	return out
}

// hashingFailure answers a password verification that could not run:
// 429 when no hashing slot became free in time (errHashingBusy), else 500.
// It returns what verifyPassword returns.
func (s *appServer) hashingFailure(ctx context.Context, err error) (verifiedPassword, *apiError, error) {
	if errors.Is(err, auth.ErrBusy) {
		s.log.LogAttrs(ctx, slog.LevelWarn, "password hashing busy", slog.String("error", err.Error()))
		return verifiedPassword{}, &errHashingBusy, nil
	}
	return verifiedPassword{}, nil, err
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

// startSession creates a session for the verified account in one transaction
// and returns
// the caller's profile and the session's tokens. Under a lock on the
// account row it first deletes the account's idle-expired sessions and the
// least recently refreshed ones beyond MaxSessionsPerUser-1, so concurrent
// sign-ins never leave more than MaxSessionsPerUser sessions (NFR-AUTH-004,
// data-model.md auth_sessions). Under the same lock it checks that the
// stored hash is still the verified one, else it creates nothing and returns
// errPasswordChanged (lockVerified). Every flow that sets a password updates the row, so it
// and this lock wait for each other: a session never starts from a password
// that was replaced before the session was stored (FR-AUTH-007).
func (s *appServer) startSession(ctx context.Context, v verifiedPassword) (appapi.Me, sessionTokens, error) {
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

	if err := lockVerified(ctx, q, v); err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	evicted, err := q.TrimUserSessions(ctx, db.TrimUserSessionsParams{UserID: v.userID, Now: now, Keep: MaxSessionsPerUser - 1})
	if err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	if err := q.InsertSession(ctx, db.InsertSessionParams{
		ID:                   id,
		UserID:               v.userID,
		AccessHmac:           s.keyed.Sum(tokens.access),
		AccessExpiresAt:      now.Add(s.auth.AccessLifetime.Std()),
		RefreshHmac:          s.keyed.Sum(tokens.refresh),
		RefreshIdleExpiresAt: now.Add(s.auth.RefreshIdleLifetime.Std()),
		DeviceLabel:          deviceLabel(requestInfoFrom(ctx).userAgent),
		CreatedAt:            now,
	}); err != nil {
		return appapi.Me{}, sessionTokens{}, err
	}
	me, err := loadMe(ctx, q, v.userID, now)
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
