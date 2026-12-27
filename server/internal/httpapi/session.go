package httpapi

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/puddle/v2"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Caller is the user of a request the router admitted with a session or, on
// the operations that accept one, a device token (rule kinds authenticated,
// admin, self_or_admin, custom, and use and manage on speakers, rooms and
// speaker groups).
type Caller struct {
	// UserID is the users.id of the credential's owner.
	UserID pgtype.UUID
	// SessionID is the auth_sessions.id of the presented access token or,
	// with DeviceToken, the device_tokens.id of the presented token. Either
	// is the key of the per-session limits and of the event hub. Only the
	// operations closed to device tokens may use it as an auth_sessions key.
	SessionID pgtype.UUID
	// DeviceToken: the request came with a device token (ADR 0161).
	DeviceToken bool
	// IsAdmin is users.is_admin, read with the session on this request
	// (FR-PERM-011), so a revoked grant takes effect on the next request.
	IsAdmin bool
}

type callerKey struct{}

type refreshTokenKey struct{}

// CallerFrom returns the caller the router admitted. Handlers of operations
// with a session rule can rely on it being present.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// RefreshTokenFrom returns the raw refresh token of a request admitted under
// rule kind refresh. The router only checks that the refresh cookie is
// present; the refreshSession handler looks the token up (by keyed hash),
// detects reuse and rotates it (FR-AUTH-004, ADR 0011), because that lookup
// and the rotation must run in one transaction.
func RefreshTokenFrom(ctx context.Context) (string, bool) {
	t, ok := ctx.Value(refreshTokenKey{}).(string)
	return t, ok && t != ""
}

// Session is the part of an auth_sessions row the router needs.
type Session struct {
	ID              pgtype.UUID
	UserID          pgtype.UUID
	AccessExpiresAt time.Time
	IsAdmin         bool
}

// ErrNoSession means no session has the presented access token.
var ErrNoSession = errors.New("httpapi: no session for the access token")

// SessionStore finds the session of an access token by the token's keyed
// hash (ADR 0010, ADR 0011).
type SessionStore interface {
	// SessionByAccessHMAC returns ErrNoSession when no session matches.
	SessionByAccessHMAC(ctx context.Context, accessHMAC []byte) (Session, error)
}

// QueriesSessionStore is the SessionStore of the database (auth_sessions
// joined with users).
type QueriesSessionStore struct {
	Queries *db.Queries
}

// SessionByAccessHMAC implements SessionStore.
func (s QueriesSessionStore) SessionByAccessHMAC(ctx context.Context, accessHMAC []byte) (Session, error) {
	row, err := s.Queries.GetSessionByAccessHMAC(ctx, accessHMAC)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	return Session{ID: row.ID, UserID: row.UserID, AccessExpiresAt: row.AccessExpiresAt, IsAdmin: row.IsAdmin}, nil
}

// DeviceToken is the part of a device_tokens row the router needs.
type DeviceToken struct {
	ID         pgtype.UUID
	UserID     pgtype.UUID
	LastUsedAt time.Time
	IsAdmin    bool
}

// ErrNoDeviceToken means no device token has the presented value.
var ErrNoDeviceToken = errors.New("httpapi: no such device token")

// DeviceTokenStore finds a device token by its keyed hash and records its use
// (ADR 0010, ADR 0161).
type DeviceTokenStore interface {
	// DeviceTokenByHMAC returns ErrNoDeviceToken when none matches.
	DeviceTokenByHMAC(ctx context.Context, tokenHMAC []byte) (DeviceToken, error)
	// TouchDeviceToken sets the last use to now, unless one was recorded
	// after staleBefore.
	TouchDeviceToken(ctx context.Context, id pgtype.UUID, now, staleBefore time.Time) error
}

// QueriesDeviceTokenStore is the DeviceTokenStore of the database.
type QueriesDeviceTokenStore struct {
	Queries *db.Queries
}

// DeviceTokenByHMAC implements DeviceTokenStore.
func (s QueriesDeviceTokenStore) DeviceTokenByHMAC(ctx context.Context, tokenHMAC []byte) (DeviceToken, error) {
	row, err := s.Queries.GetDeviceTokenByHMAC(ctx, tokenHMAC)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceToken{}, ErrNoDeviceToken
	}
	if err != nil {
		return DeviceToken{}, err
	}
	return DeviceToken{ID: row.ID, UserID: row.UserID, LastUsedAt: row.LastUsedAt, IsAdmin: row.IsAdmin}, nil
}

// TouchDeviceToken implements DeviceTokenStore.
func (s QueriesDeviceTokenStore) TouchDeviceToken(ctx context.Context, id pgtype.UUID, now, staleBefore time.Time) error {
	_, err := s.Queries.TouchDeviceToken(ctx, db.TouchDeviceTokenParams{ID: id, Now: now, StaleBefore: staleBefore})
	return err
}

// SessionLookupTimeout bounds the session lookup of one request, so an
// unreachable database answers 503 instead of holding the request.
const SessionLookupTimeout = 5 * time.Second

// maxTokenLength bounds a cookie value or device token that is hashed and
// looked up. Tokens from auth.NewToken have 43 characters; anything far longer
// is no token.
const maxTokenLength = 256

// sessionAuthenticator is the Authenticator of the browser listener
// (ADR 0011, IR-AUTH-002, FR-SEC-004). Rule kinds:
//
//   - public: admitted without a credential.
//   - refresh: admitted when the refresh cookie __Host-motif_refresh is
//     present; the raw token goes to the handler (RefreshTokenFrom), which
//     does the lookup. The access cookie is not read.
//   - authenticated, custom: a session found by the keyed hash of the access
//     cookie __Host-motif_access whose access token has not expired. custom
//     admits every such caller; its handler enforces the stated rule.
//     On an operation whose security names deviceToken, a device token in
//     the Authorization header takes the place of the session; an operation
//     whose security does not name the cookie accepts only the token
//     (credentialOf, ADR 0161).
//   - admin: as authenticated, and users.is_admin of the caller, else
//     403 forbidden.
//   - self_or_admin: as authenticated, and the userId path parameter is the
//     caller or the caller is an administrator. Another user's ID answers
//     404 not_found, exactly as a missing user (FR-PERM-004); a malformed
//     one 400 invalid_request.
//   - use:speaker, manage:speaker, use:room, manage:room, use:speakerGroup,
//     manage:speakerGroup, use:library, manage:library: as authenticated,
//     and effective Use (respectively Manage) on the item of the speakerId,
//     roomId, speakerGroupId or libraryId path parameter (Rights, rights.go;
//     administrators have both on every existing item, FR-PERM-011; library
//     Use also comes from publication, D-176). A caller without Use, and every caller
//     for an unknown item (for a speaker also a pending or rejected one),
//     gets 404 not_found, exactly as a missing item (FR-PERM-004); under a
//     manage kind a caller with Use but not Manage gets 403 forbidden, since
//     they can already see the item (FR-PERM-002). A malformed ID answers
//     400 invalid_request. The rights are read after the per-session rate
//     limit, bounded by SessionLookupTimeout, with the same 503/500 mapping
//     as the session lookup.
//   - use:sessionOrigin: as authenticated; the handler checks Use on the
//     origin of the session in the path under the session lock, answering
//     404 not_found for no Use exactly as for a missing session (D-036,
//     IR-PLAY-001), so the router does no lookup.
//   - library_browse: as authenticated, and the caller is an administrator,
//     holds at least one current Use grant on any playback target, or holds
//     a library grant (Rights.CanBrowseLibraries; FR-AUDIO-013, D-075,
//     D-176), else 403
//     forbidden. The grants are read on every request, after the
//     per-session rate limit, bounded by SessionLookupTimeout, with the
//     same 503/500 mapping as the session lookup.
//   - everything else (manage:sessionOrigin, node kinds):
//     401 unauthenticated for every caller until their evaluation exists, as
//     in milestone A0.
//
// A missing, unknown or overlong access token answers 401 unauthenticated; a
// known one past access_expires_at 401 access_expired, so the interface
// refreshes silently (IR-AUTH-002). A refresh token sent as access cookie is
// unknown, because access_hmac and refresh_hmac are different tokens
// (FR-SEC-004). An unreachable database answers 503 database_unavailable,
// any other store failure 500 internal_error (NFR-AUTH-006).
//
// A device token has no expiry: it is known or 401 unauthenticated. Its hash
// is looked up only in device_tokens and a cookie's only in auth_sessions, so
// neither passes for the other.
//
// Every request admitted with a session or a device token counts against the
// per-session rate limit (NFR-SEC-001) before the right is checked.
type sessionAuthenticator struct {
	sessions SessionStore     // nil: no session is ever found
	tokens   DeviceTokenStore // nil: no device token is ever found
	tokenUse *deviceTokenUse
	rights   RightsStore // nil: no item exists for use:* and manage:*
	keyed    *auth.KeyedHash
	limiter  *rateLimiter // per session or device token ID; nil: unlimited
	now      func() time.Time
	log      *slog.Logger
}

func (a *sessionAuthenticator) Admit(w http.ResponseWriter, r *http.Request, op operations.Operation) *http.Request {
	kind := op.Authorization.Kind
	switch kind {
	case "public":
		return r
	case "refresh":
		c, err := r.Cookie(auth.RefreshCookieName)
		if err != nil || c.Value == "" || len(c.Value) > maxTokenLength {
			WriteError(w, errcode.Unauthenticated, "Authentication is required.")
			return nil
		}
		return r.WithContext(context.WithValue(r.Context(), refreshTokenKey{}, c.Value))
	}
	if !needsSession(kind) {
		WriteError(w, errcode.Unauthenticated, "Authentication is required.")
		return nil
	}

	caller, code, ok := a.identify(r, op)
	if !ok {
		WriteError(w, code, authMessage(code))
		return nil
	}
	if a.limiter != nil {
		if ok, retry := a.limiter.allow(caller.SessionID.String()); !ok {
			writeRateLimited(w, retry)
			return nil
		}
	}
	switch kind {
	case "admin":
		if !caller.IsAdmin {
			WriteError(w, errcode.Forbidden, "This operation needs an administrator.")
			return nil
		}
	case "self_or_admin":
		var id openapi_types.UUID
		if err := id.UnmarshalText([]byte(r.PathValue("userId"))); err != nil {
			WriteError(w, errcode.InvalidRequest, "A path, query or header parameter is malformed.")
			return nil
		}
		if !caller.IsAdmin && [16]byte(id) != caller.UserID.Bytes {
			WriteError(w, errcode.NotFound, "No such resource.")
			return nil
		}
	case "library_browse":
		if !a.admitLibraryBrowse(w, r, caller) {
			return nil
		}
	}
	if rule, ok := itemRules[kind]; ok && !a.admitItem(w, r, caller, rule) {
		return nil
	}
	return r.WithContext(context.WithValue(r.Context(), callerKey{}, caller))
}

// itemRule is a use or manage rule kind on one kind of item.
type itemRule struct {
	param  string // path parameter of the item ID
	noun   string // item in the 403 message
	manage bool
	lookup func(Rights, context.Context, Caller, pgtype.UUID) (ItemRights, error)
}

// itemRules are the use:* and manage:* rule kinds the router evaluates.
var itemRules = map[string]itemRule{
	"use:speaker":         {param: "speakerId", noun: "speaker", lookup: Rights.Speaker},
	"manage:speaker":      {param: "speakerId", noun: "speaker", manage: true, lookup: Rights.Speaker},
	"use:room":            {param: "roomId", noun: "room", lookup: Rights.Room},
	"manage:room":         {param: "roomId", noun: "room", manage: true, lookup: Rights.Room},
	"use:speakerGroup":    {param: "speakerGroupId", noun: "speaker group", lookup: Rights.SpeakerGroup},
	"manage:speakerGroup": {param: "speakerGroupId", noun: "speaker group", manage: true, lookup: Rights.SpeakerGroup},
	"use:library":         {param: "libraryId", noun: "library", lookup: Rights.Library},
	"manage:library":      {param: "libraryId", noun: "library", manage: true, lookup: Rights.Library},
}

// admitItem checks an item rule on the item of its path parameter. When it
// refuses, it has written the answer.
func (a *sessionAuthenticator) admitItem(w http.ResponseWriter, r *http.Request, caller Caller, rule itemRule) bool {
	var id openapi_types.UUID
	if err := id.UnmarshalText([]byte(r.PathValue(rule.param))); err != nil {
		WriteError(w, errcode.InvalidRequest, "A path, query or header parameter is malformed.")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), SessionLookupTimeout)
	defer cancel()
	ir, err := rule.lookup(Rights{Store: a.rights}, ctx, caller, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		code := logStoreFailure(r.Context(), a.log, "rights lookup failed", "rights:"+rule.noun, err)
		WriteError(w, code, authMessage(code))
		return false
	}
	switch {
	case !ir.Exists || !ir.Use:
		WriteError(w, errcode.NotFound, "No such resource.")
		return false
	case rule.manage && !ir.Manage:
		WriteError(w, errcode.Forbidden, "This operation needs the Manage right on the "+rule.noun+".")
		return false
	}
	return true
}

// admitLibraryBrowse applies library_browse. It returns false when it has
// answered.
func (a *sessionAuthenticator) admitLibraryBrowse(w http.ResponseWriter, r *http.Request, caller Caller) bool {
	ctx, cancel := context.WithTimeout(r.Context(), SessionLookupTimeout)
	defer cancel()
	ok, err := Rights{Store: a.rights}.CanBrowseLibraries(ctx, caller)
	if err != nil {
		code := logStoreFailure(r.Context(), a.log, "rights lookup failed", "libraryBrowse", err)
		WriteError(w, code, authMessage(code))
		return false
	}
	if !ok {
		WriteError(w, errcode.Forbidden, "Libraries need the Use right on at least one speaker, room, speaker group or library.")
		return false
	}
	return true
}

// identify finds the session or the device token of the request's credential
// (credentialOf). When it finds none it returns false and the code to answer.
func (a *sessionAuthenticator) identify(r *http.Request, op operations.Operation) (Caller, errcode.Code, bool) {
	token, by := credentialOf(r, op)
	if len(token) > maxTokenLength || a.keyed == nil {
		return Caller{}, errcode.Unauthenticated, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), SessionLookupTimeout)
	defer cancel()
	switch {
	case by == bySession && a.sessions != nil:
		return a.identifySession(ctx, r, token)
	case by == byDeviceToken && a.tokens != nil:
		return a.identifyDeviceToken(ctx, r, token)
	}
	return Caller{}, errcode.Unauthenticated, false
}

// identifyDeviceToken is identify for a device token; it also records its use.
func (a *sessionAuthenticator) identifyDeviceToken(ctx context.Context, r *http.Request, token string) (Caller, errcode.Code, bool) {
	t, err := a.tokens.DeviceTokenByHMAC(ctx, a.keyed.Sum(token))
	switch {
	case errors.Is(err, ErrNoDeviceToken):
		return Caller{}, errcode.Unauthenticated, false
	case err != nil:
		code := logStoreFailure(r.Context(), a.log, "device token lookup failed", "deviceTokenByHMAC", err)
		return Caller{}, code, false
	}
	a.tokenUse.record(r.Context(), t.ID, t.LastUsedAt)
	return Caller{UserID: t.UserID, SessionID: t.ID, DeviceToken: true, IsAdmin: t.IsAdmin}, errcode.Unauthenticated, true
}

// identifySession is identify for an access cookie.
func (a *sessionAuthenticator) identifySession(ctx context.Context, r *http.Request, token string) (Caller, errcode.Code, bool) {
	s, err := a.sessions.SessionByAccessHMAC(ctx, a.keyed.Sum(token))
	switch {
	case errors.Is(err, ErrNoSession):
		return Caller{}, errcode.Unauthenticated, false
	case err != nil:
		code := logStoreFailure(r.Context(), a.log, "session lookup failed", "sessionByAccessHMAC", err)
		return Caller{}, code, false
	case !a.now().Before(s.AccessExpiresAt):
		return Caller{}, errcode.AccessExpired, false
	}
	return Caller{UserID: s.UserID, SessionID: s.ID, IsAdmin: s.IsAdmin}, errcode.Unauthenticated, true
}

// storeErrorCode maps a failed lookup to its catalogue code (NFR-AUTH-006).
// Failures that mean the database cannot be reached are 503
// database_unavailable: the server going away (SQLSTATE 57P01
// admin_shutdown, 57P02 crash_shutdown, 57P03 cannot_connect_now), a failed
// connect (*pgconn.ConnectError), a network error (net.Error, a closed,
// reset or refused connection, a broken pipe, io.EOF) that no filesystem
// call reported (fsError), an error pgconn marks safe to retry because
// nothing reached the server, the lookup's own SessionLookupTimeout, and a
// closed pool (shutdown). Everything else,
// including the other errors the server reported (*pgconn.PgError), is 500
// internal_error. reqCtx is the request's context: when it has ended, every
// failure is 500 (a deadline is then the client's, not the database's).
func storeErrorCode(reqCtx context.Context, err error) errcode.Code {
	// The request's end first: then nothing is the database's fault.
	if reqCtx.Err() != nil {
		return errcode.InternalError
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if serverGoneCodes[pgErr.Code] {
			return errcode.DatabaseUnavailable
		}
		return errcode.InternalError
	}
	// Context errors next: context.DeadlineExceeded also satisfies net.Error.
	if errors.Is(err, context.Canceled) {
		return errcode.InternalError
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errcode.DatabaseUnavailable
	}
	if fsError(err) {
		return errcode.InternalError
	}
	// A syscall.Errno is a net.Error too: ECONNRESET, ECONNREFUSED,
	// ECONNABORTED and EPIPE of the database connection land here.
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	switch {
	case errors.As(err, &connectErr), errors.As(err, &netErr),
		errors.Is(err, net.ErrClosed), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		pgconn.SafeToRetry(err), errors.Is(err, puddle.ErrClosedPool): // pgxpool's Acquire after Close
		return errcode.DatabaseUnavailable
	}
	return errcode.InternalError
}

// fsError reports an error a filesystem call reported (*fs.PathError,
// *os.LinkError). Handlers also pass library and pipe failures to
// storeFailure, and an errno of a CIFS or NFS root or of the decoder pipe is
// not the database's: such an error is 500 internal_error.
func fsError(err error) bool {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	return errors.As(err, &pathErr) || errors.As(err, &linkErr)
}

// serverGoneCodes are the SQLSTATEs (class 57, operator intervention) with
// which PostgreSQL ends or refuses a connection while it shuts down, crashes
// or starts: the database is away, not the query wrong.
var serverGoneCodes = map[string]bool{
	"57P01": true, // admin_shutdown
	"57P02": true, // crash_shutdown
	"57P03": true, // cannot_connect_now
}

// writeRateLimited answers 429 rate_limited with Retry-After and
// details.retryAfterSeconds (NFR-SEC-001), rounded by retryAfterSeconds.
func writeRateLimited(w http.ResponseWriter, retry time.Duration) {
	_ = apiError{code: errcode.RateLimited, msg: "Too many requests. Try again later.", retryAfter: max(retry, time.Millisecond)}.write(w)
}
