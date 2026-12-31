package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("listInvitations", "createInvitation", "revokeInvitation") }

// Signup invitations (FR-AUTH-014, D-007, D-044, FR-APP-008). The router
// has applied rule admin (the caller's direct administrator grant, else 403
// forbidden) before these handlers run. The link token is a 256-bit
// auth.NewToken, returned once in the createInvitation answer and stored
// only as its keyed hash (NFR-AUTH-002, ADR 0010); no other answer carries
// it.

// The web interface pages that redeem the links (web/design/ia.md, route
// table). The token travels in the URL fragment, which browsers never send
// to the server, so it stays out of access logs and Referer headers; the
// page reads it, removes it from the address bar and sends it in the
// request body (FR-APP-010). The contract leaves the link format to the
// implementation (IssuedLink.link); this is the format the web design
// recommends (ia.md Q2, option a).
const (
	signupLinkPath   = "/signup#token="
	recoveryLinkPath = "/recover/link#token="
)

// errInvitationInvalid answers an unknown, expired, revoked or redeemed
// invitation; the cases are not distinguished (common.yaml).
var errInvitationInvalid = apiError{
	code: errcode.InvitationInvalid,
	msg:  "The invitation is unknown, expired, revoked or already used.",
}

func (e apiError) VisitListInvitationsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitCreateInvitationResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitRevokeInvitationResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListInvitationsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitRevokeInvitationResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// jsonCreated answers 201 with a JSON body (and Cache-Control: no-store,
// as writeJSON sets it: the bodies carry a link token or a reset code).
type jsonCreated struct {
	body any
}

func (a jsonCreated) VisitCreateInvitationResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}

// issuedLink is the full single-use link of a token (IssuedLink.link), with the
// address at which the administrator has motif open (ADR 0191).
func (s *appServer) issuedLink(ctx context.Context, path, token string) string {
	origin := s.origin
	if s.publicName != "" && requestInfoFrom(ctx).origin == s.publicName {
		origin = s.publicName
	}
	return origin + path + token
}

// newLinkToken returns a fresh link token and its keyed hash.
func (s *appServer) newLinkToken() (string, []byte, error) {
	token, err := auth.NewToken(nil)
	if err != nil {
		return "", nil, err
	}
	return token, s.keyed.Sum(token), nil
}

// invitationState is the state of an invitation at now (data-model.md
// invitations: valid when not revoked, not redeemed and now < expires_at).
func invitationState(revokedAt, redeemedAt *time.Time, expiresAt, now time.Time) appapi.InvitationState {
	switch {
	case revokedAt != nil:
		return appapi.InvitationStateRevoked
	case redeemedAt != nil:
		return appapi.InvitationStateRedeemed
	case !now.Before(expiresAt):
		return appapi.InvitationStateExpired
	}
	return appapi.InvitationStateValid
}

// userRef is a UserRef, or nil when the account is gone (id NULL after
// ON DELETE SET NULL).
func userRef(id pgtype.UUID, username *string) *appapi.UserRef {
	if !id.Valid || username == nil {
		return nil
	}
	return &appapi.UserRef{Id: openapi_types.UUID(id.Bytes), Username: *username}
}

// invitationOf is the Invitation representation of a row; it never carries
// the token.
func invitationOf(r db.GetInvitationRow, now time.Time) appapi.Invitation {
	return appapi.Invitation{
		Id:         openapi_types.UUID(r.ID.Bytes),
		CreatedBy:  userRef(r.CreatedBy, r.CreatedByUsername),
		CreatedAt:  r.CreatedAt.UTC(),
		ExpiresAt:  r.ExpiresAt.UTC(),
		State:      invitationState(r.RevokedAt, r.RedeemedAt, r.ExpiresAt, now),
		RedeemedBy: userRef(r.RedeemedUserID, r.RedeemedUsername),
		Note:       r.Note,
	}
}

// invitationNote checks the optional body of createInvitation: the trimmed
// note to store, nil without one, and a /note problem when it is empty after
// trimming or longer than the column takes.
func invitationNote(body *appapi.InvitationCreate) (*string, []FieldProblem) {
	if body == nil || body.Note == nil {
		return nil, nil
	}
	note := strings.TrimSpace(*body.Note)
	switch n := utf8.RuneCountInString(note); {
	case n < appapi.RuleInvitationCreateNoteMinLength:
		return nil, []FieldProblem{{Field: "/note", Problem: ProblemTooShort}}
	case n > appapi.RuleInvitationCreateNoteMaxLength:
		return nil, []FieldProblem{{Field: "/note", Problem: ProblemTooLong}}
	}
	return &note, nil
}

// ListInvitations lists every invitation, newest first, with its state at
// the server's clock (FR-AUTH-014, FR-APP-008). Tokens are never returned.
func (s *appServer) ListInvitations(ctx context.Context, _ appapi.ListInvitationsRequestObject) (appapi.ListInvitationsResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListInvitations(dctx)
	if err != nil {
		return s.storeFailure(ctx, "listInvitations", err), nil
	}
	now := s.now()
	items := make([]appapi.Invitation, 0, len(rows))
	for _, r := range rows {
		items = append(items, invitationOf(db.GetInvitationRow(r), now))
	}
	return jsonOK{body: appapi.ListInvitations200JSONResponse{Items: items}}, nil
}

// CreateInvitation issues a signup invitation valid for
// auth.invitation_lifetime (FR-AUTH-014, D-007, D-044) and returns it with
// its single-use link, the only answer that carries the token. A failing
// random source stores nothing and answers 500 (FR-AUTH-012). The optional
// note is stored trimmed, is for administrators only and is never logged
// (D-271). After the
// commit the administrators get a resource_changed invitation event
// (CON-APP-002).
func (s *appServer) CreateInvitation(ctx context.Context, req appapi.CreateInvitationRequestObject) (appapi.CreateInvitationResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.pool == nil || s.keyed == nil {
		return errUnauthenticated, nil
	}
	note, problems := invitationNote(req.Body)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The note needs 1 to 100 characters.", problems...), nil
	}
	token, tokenHMAC, err := s.newLinkToken()
	if err != nil {
		return nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	now := s.now()
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "createInvitation", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	if err := q.InsertInvitation(dctx, db.InsertInvitationParams{
		ID:        id,
		TokenHmac: tokenHMAC,
		CreatedBy: caller.UserID,
		CreatedAt: now,
		ExpiresAt: now.Add(s.auth.InvitationLifetime.Std()),
		Note:      note,
	}); err != nil {
		return s.storeFailure(ctx, "createInvitation", err), nil
	}
	row, err := q.GetInvitation(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "createInvitation", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "createInvitation", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceInvitation, store.UUIDOf(id)), events.Administrators())
	inv := invitationOf(row, now)
	return jsonCreated{body: appapi.CreateInvitation201JSONResponse{
		Id:         inv.Id,
		CreatedBy:  inv.CreatedBy,
		CreatedAt:  inv.CreatedAt,
		ExpiresAt:  inv.ExpiresAt,
		State:      appapi.CreateInvitation201JSONResponseBodyState(inv.State),
		RedeemedBy: inv.RedeemedBy,
		Note:       inv.Note,
		Link:       s.issuedLink(ctx, signupLinkPath, token),
	}}, nil
}

// RevokeInvitation revokes an unused invitation, so signup with its link is
// refused from now on (FR-AUTH-014). Revoking a revoked invitation succeeds
// without change; a redeemed or expired one answers 400
// invitation_invalid; an unknown ID 404 not_found. The row is locked, so a
// revocation and a redemption running at the same time are serialized: the
// later one sees the other's result. A revocation that changed the
// invitation sends the administrators a resource_changed invitation event
// after the commit (CON-APP-002); revoking a revoked one sends none.
func (s *appServer) RevokeInvitation(ctx context.Context, req appapi.RevokeInvitationRequestObject) (appapi.RevokeInvitationResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.InvitationId, Valid: true}
	now := s.now()
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "revokeInvitation", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	locked, err := q.LockInvitation(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "revokeInvitation", err), nil
	}
	revoked := false
	switch invitationState(locked.RevokedAt, locked.RedeemedAt, locked.ExpiresAt, now) {
	case appapi.InvitationStateRedeemed, appapi.InvitationStateExpired:
		return errInvitationInvalid, nil
	case appapi.InvitationStateValid:
		if err := q.RevokeInvitation(dctx, db.RevokeInvitationParams{ID: id, Now: now}); err != nil {
			return s.storeFailure(ctx, "revokeInvitation", err), nil
		}
		revoked = true
	}
	row, err := q.GetInvitation(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "revokeInvitation", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "revokeInvitation", err), nil
	}
	if revoked {
		s.publish(ctx, events.Changed(events.ResourceInvitation, store.UUIDOf(id)), events.Administrators())
	}
	return jsonOK{body: invitationOf(row, now)}, nil
}
