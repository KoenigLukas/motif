package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("signup") }

// Bounds of LinkToken (app-api.yaml).
const (
	minLinkToken = appapi.RuleLinkTokenMinLength
	maxLinkToken = appapi.RuleLinkTokenMaxLength
)

// The refusals of signup (FR-AUTH-002, FR-AUTH-011).
var errUsernameTaken = apiError{
	code: errcode.UsernameTaken,
	msg:  "This username is already taken.",
}

// errSignupRace means the invitation stopped being valid between the check
// before hashing and the locked redemption.
var errSignupRace = errors.New("httpapi: the invitation is no longer valid")

func (e apiError) VisitSignupResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonCreated) VisitSignupResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}

// Signup redeems an invitation and creates a standard account in one
// transaction (FR-AUTH-011, FR-AUTH-002, FR-AUTH-010, FR-AUTH-012, D-043):
//
//   - the body is checked first: 400 validation_failed with details.fields
//     for a missing member, a token outside 32 to 128 characters, a
//     username breaking DR-AUTH-001 or a password over 256 characters;
//     then 400 password_policy for a password under eight characters or
//     with a space (FR-AUTH-010);
//   - the invitation is looked up before the password is hashed, so a
//     request without a valid invitation costs no Argon2id work and never
//     reveals whether a username exists: unknown, expired, revoked and
//     redeemed invitations answer the same 400 invitation_invalid;
//   - the password is hashed (Argon2id, ADR 0010) and a reset code drawn
//     (FR-AUTH-012) outside the transaction, so no lock is held while
//     hashing;
//   - in one transaction the invitation row is locked and re-checked, the
//     user is inserted with its permission set and its default-group
//     membership (the queries of first-administrator setup, setup.sql), and
//     the invitation is marked redeemed. A second signup with the same
//     invitation waits on the row lock and then answers
//     invitation_invalid; a second signup with the same username
//     (case-insensitive unique index) waits on the index and answers 409
//     username_taken, and its invitation stays valid for a retry.
//
// No session is created (D-043). The answer carries the reset code once.
// Any refusal rolls back everything, so a rejected request creates nothing.
// After the commit the administrators (and the new account) get a
// resource_changed user event and the administrators a resource_changed
// invitation event (CON-APP-002).
func (s *appServer) Signup(ctx context.Context, req appapi.SignupRequestObject) (appapi.SignupResponseObject, error) {
	body := req.Body
	if body == nil {
		return fieldErrors(errcode.ValidationFailed, signupMessage, FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	var problems []FieldProblem
	problems = append(problems, linkTokenProblems("/token", body.Token)...)
	if body.Username == "" {
		problems = append(problems, FieldProblem{Field: "/username", Problem: ProblemRequired})
	} else if p := auth.CheckUsername(body.Username); p != auth.ProblemNone {
		problems = append(problems, FieldProblem{Field: "/username", Problem: string(p)})
	}
	problems = append(problems, newPasswordBounds("/password", body.Password)...)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, signupMessage, problems...), nil
	}
	if policy, bad := passwordPolicy("/password", *body.Password); bad {
		return policy, nil
	}
	if s.pool == nil || s.hasher == nil || s.keyed == nil {
		return errDatabaseUnavailable, nil
	}
	tokenHMAC := s.keyed.Sum(*body.Token)
	now := s.now()

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	inv, err := s.queries.GetInvitationByToken(dctx, tokenHMAC)
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errInvitationInvalid, nil
	case err != nil:
		return s.storeFailure(ctx, "signup", err), nil
	case invitationState(inv.RevokedAt, inv.RedeemedAt, inv.ExpiresAt, now) != appapi.InvitationStateValid:
		return errInvitationInvalid, nil
	}

	hash, code, err := s.newCredentials(ctx, *body.Password)
	if failure, ok := s.credentialFailure(ctx, err); ok {
		return failure, nil
	} else if err != nil {
		return nil, err
	}

	user, invitationID, err := s.redeemInvitation(ctx, tokenHMAC, body.Username, hash, code)
	switch {
	case errors.Is(err, errSignupRace):
		return errInvitationInvalid, nil
	case errors.Is(err, errUsernameInUse):
		return errUsernameTaken, nil
	case errors.Is(err, auth.ErrRandom):
		return nil, err // 500; nothing was stored (FR-AUTH-012)
	case err != nil:
		return s.storeFailure(ctx, "signup", err), nil
	}
	// The new account appears in the administrators' user list, and the
	// redeemed invitation, which listInvitations still lists, changed its
	// state (CON-APP-002).
	s.publish(ctx, events.Changed(events.ResourceUser, user.Id), events.SelfOrAdmin(user.Id))
	s.publish(ctx, events.Changed(events.ResourceInvitation, store.UUIDOf(invitationID)), events.Administrators())
	return jsonCreated{body: appapi.Signup201JSONResponse{User: user, ResetCode: code}}, nil
}

const signupMessage = "A signup token, a username of 3 to 32 letters, digits, '.', '_' or '-', and a password of 8 to 256 characters are required."

// errUsernameInUse is the unique violation of users_username_lower_key.
var errUsernameInUse = errors.New("httpapi: username taken")

// redeemInvitation runs the signup transaction described at Signup and
// returns the new account and the redeemed invitation's ID.
func (s *appServer) redeemInvitation(ctx context.Context, tokenHMAC []byte, username, hash, code string) (appapi.User, pgtype.UUID, error) {
	userID, err := store.NewID()
	if err != nil {
		return appapi.User{}, pgtype.UUID{}, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	setID, err := store.NewID()
	if err != nil {
		return appapi.User{}, pgtype.UUID{}, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	defer store.RollbackLive(tx, ctx)
	q := s.queries.WithTx(tx)

	// The clock is read after the lock is granted, so a redemption that
	// waited on a concurrent one checks the expiry at the time it proceeds.
	inv, err := q.LockInvitationByToken(ctx, tokenHMAC)
	if errors.Is(err, pgx.ErrNoRows) {
		return appapi.User{}, pgtype.UUID{}, errSignupRace
	} else if err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	now := s.now()
	if invitationState(inv.RevokedAt, inv.RedeemedAt, inv.ExpiresAt, now) != appapi.InvitationStateValid {
		return appapi.User{}, pgtype.UUID{}, errSignupRace
	}
	err = q.InsertUser(ctx, db.InsertUserParams{
		ID:            userID,
		Username:      username,
		PasswordHash:  hash,
		ResetCodeHmac: s.keyed.Sum(code),
		IsAdmin:       false,
	})
	if store.IsUniqueViolation(err, "users_username_lower_key") {
		return appapi.User{}, pgtype.UUID{}, errUsernameInUse
	} else if err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	if err := q.InsertUserPermissionSet(ctx, db.InsertUserPermissionSetParams{ID: setID, UserID: userID}); err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	if n, err := q.AddUserToDefaultGroup(ctx, userID); err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	} else if n != 1 {
		return appapi.User{}, pgtype.UUID{}, errors.New("httpapi: the default user group is missing")
	}
	if err := q.RedeemInvitation(ctx, db.RedeemInvitationParams{ID: inv.ID, Now: now, UserID: userID}); err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	u, err := q.GetUserProfile(ctx, userID)
	if err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return appapi.User{}, pgtype.UUID{}, err
	}
	// The caller is not signed in, so userGroups is left out (FR-AUTH-008).
	return userOf(u.ID, u.Username, u.Avatar, u.IsAdmin, u.CreatedAt, nil), inv.ID, nil
}

// linkTokenProblems checks a LinkToken member: required, 32 to 128
// characters.
func linkTokenProblems(field string, token *string) []FieldProblem {
	if token == nil || *token == "" {
		return []FieldProblem{{Field: field, Problem: ProblemRequired}}
	}
	switch n := utf8.RuneCountInString(*token); {
	case n < minLinkToken:
		return []FieldProblem{{Field: field, Problem: ProblemTooShort}}
	case n > maxLinkToken:
		return []FieldProblem{{Field: field, Problem: ProblemTooLong}}
	}
	return nil
}

// newPasswordBounds checks the structural bounds of a NewPassword member:
// required, at most 256 characters. The policy (FR-AUTH-010) is checked
// separately by passwordPolicy, because it has its own error code.
func newPasswordBounds(field string, password *string) []FieldProblem {
	switch {
	case password == nil || *password == "":
		return []FieldProblem{{Field: field, Problem: ProblemRequired}}
	case utf8.RuneCountInString(*password) > auth.MaxPasswordLength:
		return []FieldProblem{{Field: field, Problem: ProblemTooLong}}
	}
	return nil
}

// passwordPolicy answers 400 password_policy when password breaks
// FR-AUTH-010 (fewer than eight characters or a space), naming the rule in
// details.fields. newPasswordBounds has run before.
func passwordPolicy(field, password string) (apiError, bool) {
	if p := auth.CheckPassword(password); p != auth.ProblemNone {
		return fieldErrors(errcode.PasswordPolicy,
			"The new password must have at least eight characters and no spaces.",
			FieldProblem{Field: field, Problem: string(p)}), true
	}
	return apiError{}, false
}

// newCredentials hashes a new password with Argon2id (ADR 0010) and draws a
// new reset code (FR-AUTH-012). It runs outside any transaction, so no row
// lock is held while hashing.
func (s *appServer) newCredentials(ctx context.Context, password string) (hash, code string, err error) {
	hash, err = s.hasher.Hash(ctx, password)
	if err != nil {
		return "", "", err
	}
	code, err = auth.NewResetCode(nil)
	if err != nil {
		return "", "", err
	}
	return hash, code, nil
}

// credentialFailure maps a newCredentials error that has its own answer:
// no free hashing slot in time answers 429 rate_limited (errHashingBusy).
// Other errors (the random source) are the caller's 500.
func (s *appServer) credentialFailure(ctx context.Context, err error) (apiError, bool) {
	if errors.Is(err, auth.ErrBusy) {
		s.log.LogAttrs(ctx, slog.LevelWarn, "password hashing busy", slog.String("error", err.Error()))
		return errHashingBusy, true
	}
	return apiError{}, false
}
