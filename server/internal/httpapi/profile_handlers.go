package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("listAvatars", "updateMe", "changeMyPassword") }

// The caller's own profile: the avatar set, the avatar and the password
// (FR-AUTH-007, FR-AUTH-008, FR-AUTH-010, IR-AUTH-001, D-105, D-108). All
// three operations need a session (rule authenticated).

func (e apiError) VisitListAvatarsResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e apiError) VisitUpdateMeResponse(w http.ResponseWriter) error         { return e.write(w) }
func (e apiError) VisitChangeMyPasswordResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListAvatarsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitUpdateMeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a noContent) VisitChangeMyPasswordResponse(w http.ResponseWriter) error { return a.write(w) }

// avatarItem is an item of the listAvatars answer (the generated type is an
// anonymous struct).
type avatarItem = struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// ListAvatars lists the built-in avatar set in display order with the
// English accessible name of each image (D-105, D-108, NFR-APP-002).
func (s *appServer) ListAvatars(ctx context.Context, _ appapi.ListAvatarsRequestObject) (appapi.ListAvatarsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok {
		return errUnauthenticated, nil
	}
	items := make([]avatarItem, 0, len(avatars))
	for _, a := range avatars {
		items = append(items, avatarItem{Key: a.key, Label: a.label})
	}
	return jsonOK{body: appapi.ListAvatars200JSONResponse{Items: items}}, nil
}

// UpdateMe sets or clears the caller's avatar and answers the updated
// profile (FR-AUTH-008, D-105). MeUpdate has the single member avatar and
// minProperties: 1, and the request rules refuse a body without it
// (missingMember), so a nil Avatar here is an explicit null: it clears the
// avatar. A key outside the built-in set answers 400 validation_failed
// naming /avatar. After the commit a resource_changed user event goes to the
// caller and the administrators (CON-APP-002).
func (s *appServer) UpdateMe(ctx context.Context, req appapi.UpdateMeRequestObject) (appapi.UpdateMeResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The member avatar is required.", FieldProblem{Field: "/avatar", Problem: ProblemRequired}), nil
	}
	key := req.Body.Avatar
	if key != nil && !isAvatarKey(*key) {
		return fieldErrors(errcode.ValidationFailed, "The avatar must be null or one of the keys listAvatars returns.",
			FieldProblem{Field: "/avatar", Problem: ProblemUnknownValue}), nil
	}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "updateMe", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	n, err := q.SetUserAvatar(dctx, db.SetUserAvatarParams{ID: caller.UserID, Avatar: key})
	switch {
	case err != nil:
		return s.storeFailure(ctx, "updateMe", err), nil
	case n == 0: // deleted after the session lookup
		return errUnauthenticated, nil
	}
	me, err := loadMe(dctx, q, caller.UserID, s.now())
	if err != nil {
		return s.storeFailure(ctx, "updateMe", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "updateMe", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceUser, store.UUIDOf(caller.UserID)), events.SelfOrAdmin(store.UUIDOf(caller.UserID)))
	return jsonOK{body: me}, nil
}

// ChangeMyPassword replaces the caller's password after checking the
// current one (FR-AUTH-007, FR-AUTH-010, IR-AUTH-001, NFR-AUTH-005,
// ADR 0010, D-226):
//
//   - a missing current or new password, or a current password longer than
//     256 characters, answers 400 validation_failed; a new password that
//     breaks the policy (auth.CheckPassword) answers 400 password_policy
//     naming /newPassword. Both are checked before the throttle and any
//     hashing, and change nothing;
//   - while the caller's username is paused by the per-username throttle
//     that sign-in and recovery share, the request answers 429 throttled
//     with Retry-After and the current password is not evaluated;
//   - a wrong current password answers 403 wrong_password, changes nothing
//     and counts as a failure toward the pause. A malformed stored hash
//     fails closed after a dummy verification, so it takes as long as a
//     real one and counts as a mismatch (as in Login). No free hashing slot
//     answers 429 rate_limited (errHashingBusy) and counts nothing;
//   - otherwise the new password is hashed with Argon2id, and in one
//     transaction the hash is replaced, matching only the verified hash
//     (ChangeUserPassword), and all of the caller's other sessions end;
//     device tokens stay (FR-AUTH-017, D-272). The
//     current session stays, so its cookies are not touched. Only the
//     committed change clears the throttle streak. When the hash changed
//     meanwhile, the current password is verified once more against the
//     new stored hash and the update retried once (a sign-in may have
//     rehashed it); a second miss answers wrong_password and, like any
//     other refusal after the first match, counts neither way. A sign-in
//     that verified the old password cannot start a session after the
//     change: startSession re-checks the hash under the account lock.
func (s *appServer) ChangeMyPassword(ctx context.Context, req appapi.ChangeMyPasswordRequestObject) (appapi.ChangeMyPasswordResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if problems := passwordChangeProblems(req.Body); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The current password of 1 to 256 characters and a new password are required.", problems...), nil
	}
	current, next := *req.Body.CurrentPassword, *req.Body.NewPassword
	if p := auth.CheckPassword(next); p != auth.ProblemNone {
		return fieldErrors(errcode.PasswordPolicy, "The new password needs at least eight characters, at most 256, and no spaces.",
			FieldProblem{Field: "/newPassword", Problem: string(p)}), nil
	}
	if s.hasher == nil {
		return errDatabaseUnavailable, nil
	}

	account, refusal := s.passwordAccount(ctx, caller.UserID, "changeMyPassword")
	if refusal != nil {
		return *refusal, nil
	}
	attempt, wait, ok := s.throttle.Begin(account.Username)
	if !ok {
		return throttled(wait), nil
	}
	defer attempt.Abort() // no effect once Fail or Succeed ran

	match, refusal, err := s.checkCurrentPassword(ctx, caller.UserID, current, account.PasswordHash)
	switch {
	case err != nil:
		return nil, err
	case refusal != nil:
		return *refusal, nil
	case !match:
		attempt.Fail()
		return errWrongPassword, nil
	}
	newHash, err := s.hasher.Hash(ctx, next)
	if err != nil {
		return s.changePasswordHashingFailure(ctx, err)
	}

	// The conditional update finds no row when the hash changed after it
	// was verified. That may be a sign-in's rehash of the same password
	// (ADR 0010), so the hash is read and verified once more and the update
	// retried once; a second miss answers wrong_password without counting
	// toward the throttle. Once is enough: a rehash happens only when the
	// stored parameters are below the current ones, so it cannot repeat for
	// the new hash.
	hash := account.PasswordHash
	for retried := false; ; retried = true {
		changed, failure := s.replacePassword(ctx, caller, hash, newHash)
		switch {
		case failure != nil:
			return failure, nil
		case changed:
			attempt.Succeed()
			return noContent{}, nil
		case retried:
			return errWrongPassword, nil
		}
		if account, refusal = s.passwordAccount(ctx, caller.UserID, "changeMyPassword"); refusal != nil {
			return *refusal, nil
		}
		match, refusal, err = s.checkCurrentPassword(ctx, caller.UserID, current, account.PasswordHash)
		switch {
		case err != nil:
			return nil, err
		case refusal != nil:
			return *refusal, nil
		case !match:
			return errWrongPassword, nil
		}
		hash = account.PasswordHash
	}
}

// replacePassword replaces verifiedHash with newHash and ends the caller's
// other sessions in one transaction. changed is false when the stored hash
// is no longer verifiedHash (or the account is gone); failure is the answer
// of a database error.
func (s *appServer) replacePassword(ctx context.Context, caller Caller, verifiedHash, newHash string) (changed bool, failure appapi.ChangeMyPasswordResponseObject) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return false, s.storeFailure(ctx, "changeMyPassword", err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	n, err := q.ChangeUserPassword(dctx, db.ChangeUserPasswordParams{ID: caller.UserID, OldHash: verifiedHash, NewHash: newHash})
	switch {
	case err != nil:
		return false, s.storeFailure(ctx, "changeMyPassword", err)
	case n == 0:
		return false, nil
	}
	ended, err := q.DeleteOtherUserSessions(dctx, db.DeleteOtherUserSessionsParams{UserID: caller.UserID, CurrentID: caller.SessionID})
	if err != nil {
		return false, s.storeFailure(ctx, "changeMyPassword", err)
	}
	if err := tx.Commit(dctx); err != nil {
		return false, s.storeFailure(ctx, "changeMyPassword", err)
	}
	// Exactly the ended sessions' streams close; the caller's stays open.
	s.endSessions(ended...)
	return true, nil
}

// passwordChangeProblems checks the members of PasswordChangeRequest that
// the request rules cannot see (writeOnly members are generated as
// optional pointers): both are required, and the current password has the
// bounds of Password (1 to 256 characters). The new password's bounds are
// the password policy, checked afterwards.
func passwordChangeProblems(body *appapi.PasswordChangeRequest) []FieldProblem {
	if body == nil {
		return []FieldProblem{{Field: "", Problem: ProblemRequired}}
	}
	var out []FieldProblem
	switch {
	case body.CurrentPassword == nil || *body.CurrentPassword == "":
		out = append(out, FieldProblem{Field: "/currentPassword", Problem: ProblemRequired})
	case utf8.RuneCountInString(*body.CurrentPassword) > maxLoginPassword:
		out = append(out, FieldProblem{Field: "/currentPassword", Problem: ProblemTooLong})
	}
	if body.NewPassword == nil {
		out = append(out, FieldProblem{Field: "/newPassword", Problem: ProblemRequired})
	}
	return out
}

// changePasswordHashingFailure answers a password verification or hashing
// that could not run: 429 when no hashing slot became free in time
// (errHashingBusy), else 500.
func (s *appServer) changePasswordHashingFailure(ctx context.Context, err error) (appapi.ChangeMyPasswordResponseObject, error) {
	if errors.Is(err, auth.ErrBusy) {
		s.log.LogAttrs(ctx, slog.LevelWarn, "password hashing busy", slog.String("error", err.Error()))
		return errHashingBusy, nil
	}
	return nil, err
}
