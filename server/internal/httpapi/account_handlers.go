package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("deleteMyAccount") }

// The refusals of self-deletion (FR-AUTH-013, IR-AUTH-001).
var (
	errWrongPassword = apiError{code: errcode.WrongPassword, msg: "The current password is wrong."}
	// errAdministratorSelfDelete: an administrator's account is deleted by
	// another administrator (deleteUser), never through self-deletion
	// (D-009), so the last administrator cannot remove itself this way.
	errAdministratorSelfDelete = apiError{
		code: errcode.AdministratorSelfDelete,
		msg:  "Administrator accounts cannot be deleted through self-deletion.",
	}
)

func (e apiError) VisitDeleteMyAccountResponse(w http.ResponseWriter) error  { return e.write(w) }
func (a signedOut) VisitDeleteMyAccountResponse(w http.ResponseWriter) error { return a.write(w) }

// DeleteMyAccount deletes the caller's own account after checking the
// current password (FR-AUTH-013, FR-AUTH-009, IR-AUTH-001, NFR-AUTH-005,
// D-009, D-226):
//
//   - a missing or overlong current password answers 400
//     validation_failed; an administrator answers 409
//     administrator_self_delete. Both come before the throttle, and the
//     password is not evaluated;
//   - while the caller's username is paused by the per-username throttle
//     that sign-in and recovery share, the request answers 429 throttled
//     with Retry-After and the password is not evaluated;
//   - a wrong password answers 403 wrong_password, changes nothing and
//     counts as a failure toward the pause. A malformed stored hash fails
//     closed after a dummy verification, so it takes as long as a real one
//     and counts as a mismatch (as in Login, ADR 0010). No free hashing slot
//     answers 429 rate_limited (errHashingBusy) and counts nothing;
//   - otherwise, in one transaction under a lock on the account row that
//     re-checks the administrator grant and the verified hash, the account
//     is deleted with everything it owns (DeleteUser), so all its sessions
//     end, and both cookies are cleared. Only the committed deletion clears
//     the throttle streak; a refusal after the match (account gone,
//     administrator granted or hash changed meanwhile, a database error)
//     counts neither way. After the commit the account's open event streams
//     end (signed_out) and the administrators get a resource_deleted user
//     event, a resource_changed userGroup event for each group it belonged
//     to and a resource_changed invitation event for each invitation that
//     named the account (CON-APP-002).
func (s *appServer) DeleteMyAccount(ctx context.Context, req appapi.DeleteMyAccountRequestObject) (appapi.DeleteMyAccountResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	const currentPasswordMessage = "The current password of 1 to 256 characters is required."
	switch {
	case req.Body == nil:
		return fieldErrors(errcode.ValidationFailed, currentPasswordMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	case req.Body.CurrentPassword == nil || *req.Body.CurrentPassword == "":
		return fieldErrors(errcode.ValidationFailed, currentPasswordMessage, FieldProblem{Field: "/currentPassword", Problem: ProblemRequired}), nil
	case utf8.RuneCountInString(*req.Body.CurrentPassword) > maxLoginPassword:
		return fieldErrors(errcode.ValidationFailed, currentPasswordMessage, FieldProblem{Field: "/currentPassword", Problem: ProblemTooLong}), nil
	}
	if s.hasher == nil {
		return errDatabaseUnavailable, nil
	}
	password := *req.Body.CurrentPassword

	account, refusal := s.passwordAccount(ctx, caller.UserID, "deleteMyAccount")
	if refusal != nil {
		return *refusal, nil
	}
	if account.IsAdmin {
		return errAdministratorSelfDelete, nil
	}

	attempt, wait, ok := s.throttle.Begin(account.Username)
	if !ok {
		return throttled(wait), nil
	}
	defer attempt.Abort() // no effect once Fail or Succeed ran

	match, refusal, err := s.checkCurrentPassword(ctx, caller.UserID, password, account.PasswordHash)
	switch {
	case err != nil:
		return nil, err
	case refusal != nil:
		return *refusal, nil
	case !match:
		attempt.Fail()
		return errWrongPassword, nil
	}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteMyAccount", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	locked, err := q.LockUserAccount(dctx, caller.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errUnauthenticated, nil
	case err != nil:
		return s.storeFailure(ctx, "deleteMyAccount", err), nil
	case locked.IsAdmin: // granted meanwhile
		return errAdministratorSelfDelete, nil
	case locked.PasswordHash != account.PasswordHash: // changed meanwhile
		return errWrongPassword, nil
	}
	gone, failure := s.deleteAccount(dctx, q, caller.UserID, "deleteMyAccount")
	if failure != nil {
		return *failure, nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "deleteMyAccount", err), nil
	}
	attempt.Succeed()
	s.accountDeleted(ctx, caller.UserID, gone)
	return signedOut{}, nil
}

// passwordAccount reads the username, administrator grant and stored hash
// of the caller's account for changeMyPassword and deleteMyAccount. The
// refusal is 401 when the account was deleted after the session lookup, or
// the answer of a database error.
func (s *appServer) passwordAccount(ctx context.Context, userID pgtype.UUID, op string) (db.GetUserPasswordHashRow, *apiError) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	account, err := s.queries.GetUserPasswordHash(dctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		refusal := errUnauthenticated
		return account, &refusal
	case err != nil:
		refusal := s.storeFailure(ctx, op, err)
		return account, &refusal
	}
	return account, nil
}

// checkCurrentPassword verifies the caller's current password against the
// stored hash for changeMyPassword and deleteMyAccount. A malformed stored
// hash fails closed after a dummy verification, so it takes as long as a
// real one and reports a mismatch (as in Login, ADR 0010). A verification
// that could not run returns the refusal 429 rate_limited when no hashing
// slot became free in time (errHashingBusy), or the error for a 500.
func (s *appServer) checkCurrentPassword(ctx context.Context, userID pgtype.UUID, password, storedHash string) (bool, *apiError, error) {
	match, _, err := s.hasher.Verify(ctx, password, storedHash)
	if errors.Is(err, auth.ErrMalformedHash) {
		s.log.LogAttrs(ctx, slog.LevelError, "stored password hash is malformed", slog.String("user_id", userID.String()))
		match, err = false, s.hasher.DummyVerify(ctx, password)
	}
	switch {
	case errors.Is(err, auth.ErrBusy):
		s.log.LogAttrs(ctx, slog.LevelWarn, "password hashing busy", slog.String("error", err.Error()))
		refusal := errHashingBusy
		return false, &refusal, nil
	case err != nil:
		return false, nil, err
	}
	return match, nil, nil
}
