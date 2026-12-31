package httpapi

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("recoverWithResetCode", "issueRecoveryLink", "recoverWithLink") }

// Password recovery (FR-AUTH-006, FR-AUTH-015, D-012, D-044). Both paths
// replace the password and the reset code, revoke the account's outstanding
// recovery links and end all its sessions in one transaction, and return
// the new reset code once (FR-AUTH-012). Neither creates a session.

// Bounds of ResetCodeRecoveryRequest (app-api.yaml): username and resetCode
// 1 to 64 characters.
const (
	maxRecoveryUsername  = appapi.RuleResetCodeRecoveryRequestUsernameMaxLength
	maxRecoveryResetCode = appapi.RuleResetCodeRecoveryRequestResetCodeMaxLength
)

var (
	errRecoveryLinkInvalid = apiError{
		code: errcode.RecoveryLinkInvalid,
		msg:  "The recovery link is unknown, expired, revoked or already used.",
	}
	errAdministratorRecovery = apiError{
		code: errcode.AdministratorRecovery,
		msg:  "Recovery links are only issued for standard accounts.",
	}
)

// noResetCode is compared against when the username is unknown or the
// account has no reset code, so every failed recovery computes one keyed
// hash and one constant-time comparison (NFR-SEC-003). No secret's keyed
// hash is all zeros except with probability 2^-256.
var noResetCode = make([]byte, auth.SumBytes)

// errRecoveryRace means the account or the credential changed between the
// check and the locked update.
var errRecoveryRace = errors.New("httpapi: the account changed during recovery")

func (e apiError) VisitRecoverWithResetCodeResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitRecoverWithLinkResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e apiError) VisitIssueRecoveryLinkResponse(w http.ResponseWriter) error    { return e.write(w) }

func (a jsonOK) VisitRecoverWithResetCodeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitRecoverWithLinkResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonCreated) VisitIssueRecoveryLinkResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}

const resetCodeRecoveryMessage = "A username and a reset code of 1 to 64 characters and a new password of 8 to 256 characters are required."

// RecoverWithResetCode sets a new password with the account's reset code
// in one request (FR-AUTH-006, FR-AUTH-010, FR-AUTH-012, NFR-AUTH-005,
// NFR-SEC-003):
//
//   - the body is checked first (400 validation_failed), then the new
//     password's policy (400 password_policy). A policy violation is not a
//     credential failure: it is answered before the throttle is asked and
//     before the reset code is evaluated, so it neither counts toward nor
//     clears the streak, reveals nothing about the account, and leaves the
//     old reset code valid;
//   - the per-username throttle shared with login (s.throttle) is asked
//     next; a paused username answers 429 throttled with Retry-After, and
//     the code is not evaluated;
//   - the reset code is normalized (auth.NormalizeResetCode) and its keyed
//     hash compared in constant time with the stored one. An unknown
//     username, an account without a reset code and a code that cannot be
//     a reset code compare against noResetCode instead, so every failure
//     does the same work: one indexed lookup, one HMAC-SHA-256 and one
//     constant-time comparison, and no Argon2id (the code is a random
//     80-bit secret stored as a keyed hash, ADR 0010; the new password is
//     hashed only after the code matched). Each failure answers the same
//     401 invalid_credentials and counts as one throttle failure;
//   - on a match the new password is hashed outside the transaction, then,
//     under a lock on the account row that re-checks the reset code (a
//     concurrent recovery with the same code wins once), the password and
//     reset code are replaced, outstanding recovery links are revoked and
//     all sessions end. The streak is cleared and the new code returned.
func (s *appServer) RecoverWithResetCode(ctx context.Context, req appapi.RecoverWithResetCodeRequestObject) (appapi.RecoverWithResetCodeResponseObject, error) {
	body := req.Body
	if body == nil {
		return fieldErrors(errcode.ValidationFailed, resetCodeRecoveryMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	var problems []FieldProblem
	bounded := func(field string, value *string, maxLen int) {
		switch {
		case value == nil || *value == "":
			problems = append(problems, FieldProblem{Field: field, Problem: ProblemRequired})
		case utf8.RuneCountInString(*value) > maxLen:
			problems = append(problems, FieldProblem{Field: field, Problem: ProblemTooLong})
		}
	}
	bounded("/username", &body.Username, maxRecoveryUsername)
	bounded("/resetCode", body.ResetCode, maxRecoveryResetCode)
	problems = append(problems, newPasswordBounds("/newPassword", body.NewPassword)...)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, resetCodeRecoveryMessage, problems...), nil
	}
	if policy, bad := passwordPolicy("/newPassword", *body.NewPassword); bad {
		return policy, nil
	}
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
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s.storeFailure(ctx, "recoverWithResetCode", err), nil
	}
	code, wellFormed := auth.NormalizeResetCode(*body.ResetCode)
	if !wellFormed {
		code = *body.ResetCode
	}
	stored := noResetCode
	if found && user.ResetCodeHmac != nil {
		stored = user.ResetCodeHmac
	}
	if match := s.keyed.Equal(code, stored); !match || !wellFormed || !found || user.ResetCodeHmac == nil {
		attempt.Fail()
		return errInvalidCredentials, nil
	}

	hash, newCode, err := s.newCredentials(ctx, *body.NewPassword)
	if failure, ok := s.credentialFailure(ctx, err); ok {
		return failure, nil
	} else if err != nil {
		return nil, err // 500; nothing was stored (FR-AUTH-012)
	}
	err = s.replaceCredentials(ctx, user.ID, hash, newCode, func(locked db.LockUserForRecoveryRow) error {
		if !hmac.Equal(locked.ResetCodeHmac, user.ResetCodeHmac) {
			return errRecoveryRace // used by a concurrent recovery
		}
		return nil
	}, nil)
	switch {
	case errors.Is(err, errRecoveryRace):
		attempt.Fail()
		return errInvalidCredentials, nil
	case err != nil:
		return s.storeFailure(ctx, "recoverWithResetCode", err), nil
	}
	attempt.Succeed()
	return jsonOK{body: appapi.RecoverWithResetCode200JSONResponse{ResetCode: newCode}}, nil
}

// replaceCredentials is the transaction both recoveries end with: it locks
// the account row (LockUserForRecovery; errRecoveryRace when it is gone),
// lets check refuse under the lock, runs link (the link redemption's own
// statements) when set, replaces the password hash and the reset code,
// revokes the account's outstanding recovery links and ends all its
// sessions and device tokens (FR-AUTH-006, FR-AUTH-015, FR-AUTH-017,
// data-model.md auth_sessions, device_tokens).
func (s *appServer) replaceCredentials(ctx context.Context, userID pgtype.UUID, hash, code string,
	check func(db.LockUserForRecoveryRow) error, link func(context.Context, *db.Queries, time.Time) error,
) error {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer store.RollbackLive(tx, ctx)
	q := s.queries.WithTx(tx)

	locked, err := q.LockUserForRecovery(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errRecoveryRace
	} else if err != nil {
		return err
	}
	if err := check(locked); err != nil {
		return err
	}
	now := s.now()
	if link != nil {
		if err := link(ctx, q, now); err != nil {
			return err
		}
	}
	if _, err := q.ReplaceUserCredentials(ctx, db.ReplaceUserCredentialsParams{
		ID: userID, PasswordHash: hash, ResetCodeHmac: s.keyed.Sum(code),
	}); err != nil {
		return err
	}
	if _, err := q.RevokeOutstandingRecoveryLinks(ctx, db.RevokeOutstandingRecoveryLinksParams{UserID: userID, Now: now}); err != nil {
		return err
	}
	ended, err := q.DeleteAllUserAccess(ctx, userID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// The ended sessions' and tokens' open event streams close (CON-APP-002). A session
	// started after the commit is not one of them.
	s.endSessions(ended...)
	return nil
}

// IssueRecoveryLink issues a recovery link for a standard account, valid
// for auth.recovery_link_lifetime (FR-AUTH-015, D-012, D-044,
// FR-APP-008). The caller is an administrator (rule admin). The link is
// returned once; only its token's keyed hash is stored (NFR-AUTH-002). An
// administrator account answers 409 administrator_recovery and gets no
// link; an unknown ID answers 404 not_found. The account row is locked
// while the link is inserted, so a concurrent promotion either comes first
// (refused) or after (and then the link is refused at redemption).
func (s *appServer) IssueRecoveryLink(ctx context.Context, req appapi.IssueRecoveryLinkRequestObject) (appapi.IssueRecoveryLinkResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.pool == nil || s.keyed == nil {
		return errUnauthenticated, nil
	}
	token, tokenHMAC, err := s.newLinkToken()
	if err != nil {
		return nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	target := pgtype.UUID{Bytes: req.UserId, Valid: true}
	now := s.now()
	expires := now.Add(s.auth.RecoveryLinkLifetime.Std())
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "issueRecoveryLink", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	locked, err := q.LockUserForRecovery(dctx, target)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "issueRecoveryLink", err), nil
	case locked.IsAdmin:
		return errAdministratorRecovery, nil
	}
	if err := q.InsertRecoveryLink(dctx, db.InsertRecoveryLinkParams{
		ID: id, UserID: target, TokenHmac: tokenHMAC, CreatedBy: caller.UserID, CreatedAt: now, ExpiresAt: expires,
	}); err != nil {
		return s.storeFailure(ctx, "issueRecoveryLink", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "issueRecoveryLink", err), nil
	}
	return jsonCreated{body: appapi.IssueRecoveryLink201JSONResponse{
		Link:      s.issuedLink(ctx, recoveryLinkPath, token),
		ExpiresAt: expires.UTC(),
	}}, nil
}

const linkRecoveryMessage = "A recovery token of 32 to 128 characters and a new password of 8 to 256 characters are required."

// linkUsable reports whether a recovery link can be redeemed at now.
func linkUsable(consumedAt, revokedAt *time.Time, expiresAt, now time.Time) bool {
	return consumedAt == nil && revokedAt == nil && now.Before(expiresAt)
}

// RecoverWithLink sets a new password through an administrator-issued
// recovery link (FR-AUTH-015, FR-AUTH-010, FR-AUTH-012):
//
//   - the body is checked first (400 validation_failed), then the new
//     password's policy (400 password_policy), before the link is looked
//     at, so a policy failure leaves the link, the password and the
//     sessions as they were and the recipient can retry;
//   - an unknown, expired, consumed or revoked link answers 400
//     recovery_link_invalid, before any Argon2id work; so does a link whose
//     account holds administrator status at redemption (checked under the
//     account lock, so a promotion that commits first wins);
//   - otherwise, in one transaction under the account lock and the link
//     lock (single use), the link is consumed, the password and reset code
//     replaced, the account's other outstanding links revoked and all its
//     sessions ended (replaceCredentials). The new reset code is returned
//     once. After the commit the failure streak of the account's username
//     is cleared in the shared throttle (Throttle.Clear), as a successful
//     login or reset-code recovery clears it (NFR-AUTH-005).
//
// A pause of the account's username does not block redemption: the
// throttle is not asked, because link tokens are 256-bit random secrets
// (guessing is no concern) and an administrator issued the link to get a
// locked-out user back in. Whether a pause should block it is an open
// question for the owner (A1.6 review D-1).
func (s *appServer) RecoverWithLink(ctx context.Context, req appapi.RecoverWithLinkRequestObject) (appapi.RecoverWithLinkResponseObject, error) {
	body := req.Body
	if body == nil {
		return fieldErrors(errcode.ValidationFailed, linkRecoveryMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	problems := linkTokenProblems("/token", body.Token)
	problems = append(problems, newPasswordBounds("/newPassword", body.NewPassword)...)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, linkRecoveryMessage, problems...), nil
	}
	if policy, bad := passwordPolicy("/newPassword", *body.NewPassword); bad {
		return policy, nil
	}
	if s.pool == nil || s.hasher == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	link, err := s.queries.GetRecoveryLinkByToken(dctx, s.keyed.Sum(*body.Token))
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errRecoveryLinkInvalid, nil
	case err != nil:
		return s.storeFailure(ctx, "recoverWithLink", err), nil
	case !linkUsable(link.ConsumedAt, link.RevokedAt, link.ExpiresAt, s.now()):
		return errRecoveryLinkInvalid, nil
	}

	hash, newCode, err := s.newCredentials(ctx, *body.NewPassword)
	if failure, ok := s.credentialFailure(ctx, err); ok {
		return failure, nil
	} else if err != nil {
		return nil, err // 500; nothing was stored (FR-AUTH-012)
	}
	var username string
	err = s.replaceCredentials(ctx, link.UserID, hash, newCode, func(locked db.LockUserForRecoveryRow) error {
		if locked.IsAdmin {
			return errRecoveryRace // promoted after issuance (FR-AUTH-015)
		}
		username = locked.Username
		return nil
	}, func(ctx context.Context, q *db.Queries, now time.Time) error {
		l, err := q.LockRecoveryLink(ctx, link.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errRecoveryRace
		} else if err != nil {
			return err
		}
		if !linkUsable(l.ConsumedAt, l.RevokedAt, l.ExpiresAt, now) {
			return errRecoveryRace // used or revoked by a concurrent request
		}
		return q.ConsumeRecoveryLink(ctx, db.ConsumeRecoveryLinkParams{ID: link.ID, Now: now})
	})
	switch {
	case errors.Is(err, errRecoveryRace):
		return errRecoveryLinkInvalid, nil
	case err != nil:
		return s.storeFailure(ctx, "recoverWithLink", err), nil
	}
	// A successful recovery clears the account's failure streak
	// (NFR-AUTH-005), so a user an administrator helped is not left paused.
	s.throttle.Clear(username)
	return jsonOK{body: appapi.RecoverWithLink200JSONResponse{ResetCode: newCode}}, nil
}
