package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Answers of the sign-in and own-session handlers. The generated response
// types set at most one Set-Cookie header, but sign-in and refresh set two
// cookies (app-api.yaml SetSessionCookies), so these types write their
// answers themselves. Every answer carries Cache-Control: no-store, because
// it sets credentials or shows the caller's own data.

// apiError is an error answer of any of these operations, written by
// writeErrorDetails so the code and its status always agree (IR-SEC-003).
type apiError struct {
	code errcode.Code
	msg  string
	// retryAfter, when positive, is sent as Retry-After and as
	// details.retryAfterSeconds, in whole seconds (retryAfterSeconds).
	retryAfter time.Duration
	// fields, when not empty, is sent as details.fields.
	fields []FieldProblem
	// sessionID, when set, is sent as details.sessionId (library_in_use
	// names a referencing session, FR-AUDIO-012).
	sessionID *common.Id
	// sessionIDs, when not empty, is sent as details.sessionIds (every
	// session blocking a library change, D-207).
	sessionIDs []common.Id
}

func (e apiError) write(w http.ResponseWriter) error {
	var details common.ErrorDetails
	details.SessionId = e.sessionID
	if len(e.sessionIDs) > 0 {
		details.SessionIds = &e.sessionIDs
	}
	if len(e.fields) > 0 {
		details.Fields = fieldDetails(e.fields)
	}
	if e.retryAfter > 0 {
		secs := retryAfterSeconds(e.retryAfter)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		details.RetryAfterSeconds = &secs
	}
	writeErrorDetails(w, e.code, e.msg, &details)
	return nil
}

// FieldProblem is one entry of details.fields (common.yaml ErrorDetails):
// Field is a JSON pointer into the request body ("/username"), Problem a
// short machine-readable string such as ProblemRequired, ProblemTooLong or
// one of the auth.Problem values (string(auth.ProblemContainsSpace)).
type FieldProblem struct {
	Field   string
	Problem string
}

// Problems the handlers report besides the auth.Problem values.
const (
	// ProblemRequired: the member is missing (or null).
	ProblemRequired = "required"
	// ProblemTooShort and ProblemTooLong: a length bound of the schema.
	ProblemTooShort = string(auth.ProblemTooShort)
	ProblemTooLong  = string(auth.ProblemTooLong)
	// ProblemUnknownMember: the request schema does not define the member.
	ProblemUnknownMember = "unknown_member"
	// ProblemNotAllowed: a body where the operation takes none (field ""),
	// or a queue position that names the current or a played item.
	ProblemNotAllowed = "not_allowed"
	// ProblemEmpty: an object without members where the schema needs at
	// least one (minProperties) and has several optional members.
	ProblemEmpty = "empty"
	// ProblemUnknownValue: the value is not one of a fixed set the server
	// defines, such as the avatar keys of listAvatars.
	ProblemUnknownValue = "unknown_value"
	// ProblemUnsupportedImage: a picture that is neither JPEG nor PNG.
	ProblemUnsupportedImage = "unsupported_image"
	// ProblemUnknownRoom: no room has the ID given (adoptSpeaker,
	// updateSpeaker /roomId).
	ProblemUnknownRoom = "unknown_room"
	// ProblemUnknownUser: no account has the ID given (replaceUserGroupMembers).
	ProblemUnknownUser = "unknown_user"
	// ProblemUnknownItem: no item of the path's kind has the ID
	// (replaceUserGrants, replaceUserGroupGrants; for speakers: no adopted
	// speaker), or no floor has it.
	ProblemUnknownItem = "unknown_item"
	// ProblemDuplicate: the value repeats an earlier item of a unique array.
	ProblemDuplicate = "duplicate"
	// ProblemOutOfRange: a number outside the schema's range.
	ProblemOutOfRange = "out_of_range"
)

// fieldErrors is the answer of a request whose body breaks field rules:
// code is errcode.ValidationFailed or errcode.PasswordPolicy, msg the
// human-readable summary, fields every problem found (details.fields). It is
// the one constructor of these answers; a handler returns it as its response
// object (apiError implements the Visit methods of its operation).
func fieldErrors(code errcode.Code, msg string, fields ...FieldProblem) apiError {
	return apiError{code: code, msg: msg, fields: fields}
}

// writeFieldErrors writes the same answer outside a handler (request rules).
func writeFieldErrors(w http.ResponseWriter, code errcode.Code, msg string, fields ...FieldProblem) {
	_ = fieldErrors(code, msg, fields...).write(w)
}

func fieldDetails(fields []FieldProblem) *[]struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
} {
	out := make([]struct {
		Field   string `json:"field"`
		Problem string `json:"problem"`
	}, len(fields))
	for i, f := range fields {
		out[i].Field, out[i].Problem = f.Field, f.Problem
	}
	return &out
}

// writeErrorDetails writes the error envelope (IR-SEC-001) with details; nil
// or empty details are left out. It is the one envelope writer: WriteError
// calls it too. The status always comes from the catalogue (IR-SEC-003); a
// code that is not in it is a programming error and answers 500
// internal_error without details.
func writeErrorDetails(w http.ResponseWriter, code errcode.Code, message string, details *common.ErrorDetails) {
	status := code.Status()
	if status == 0 {
		code, status = errcode.InternalError, errcode.InternalError.Status()
		message, details = "Internal server error.", nil
	}
	var body common.ErrorResponse
	body.Error.Code = string(code)
	body.Error.Message = message
	if details != nil && *details != (common.ErrorDetails{}) {
		body.Error.Details = details
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// retryAfterSeconds is the Retry-After value of a wait: whole seconds,
// rounded up, at least one. The wait is first rounded to the millisecond, so
// the floating-point error of the rate limiter's refill never adds a second.
// Every 429 answer uses it (rate limits, throttle, busy hashing).
func retryAfterSeconds(d time.Duration) int {
	return max(int(math.Ceil(d.Round(time.Millisecond).Seconds())), 1)
}

func (e apiError) VisitLoginResponse(w http.ResponseWriter) error              { return e.write(w) }
func (e apiError) VisitRefreshSessionResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitLogoutResponse(w http.ResponseWriter) error             { return e.write(w) }
func (e apiError) VisitGetMeResponse(w http.ResponseWriter) error              { return e.write(w) }
func (e apiError) VisitListMySessionsResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitEndMySessionResponse(w http.ResponseWriter) error       { return e.write(w) }
func (e apiError) VisitEndMyOtherSessionsResponse(w http.ResponseWriter) error { return e.write(w) }

// The error answers the handlers share.
var (
	errUnauthenticated     = apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}
	errInvalidCredentials  = apiError{code: errcode.InvalidCredentials, msg: "The username or password is wrong."}
	errNotFound            = apiError{code: errcode.NotFound, msg: "No such resource."}
	errDatabaseUnavailable = apiError{code: errcode.DatabaseUnavailable, msg: "The database is temporarily unavailable."}
	// errHashingBusy answers a request that found no free password-hashing
	// slot within auth.password_hash.wait_timeout. ADR 0010 allows 429 or
	// 503; the server answers 429 rate_limited with Retry-After, because the
	// overload is caused by request volume (NFR-SEC-001), the catalogue's only
	// 503 code (database_unavailable) would name the wrong cause, and every
	// operation that hashes a password declares or may answer 429.
	errHashingBusy = apiError{code: errcode.RateLimited, msg: "The server is busy. Try again shortly.", retryAfter: time.Second}
)

// throttled answers an attempt the per-username throttle refused
// (NFR-AUTH-005), with the remaining pause in Retry-After.
func throttled(wait time.Duration) apiError {
	return apiError{
		code:       errcode.Throttled,
		msg:        "Too many failed attempts for this username. Try again later.",
		retryAfter: wait,
	}
}

// storeFailure logs a failed database operation and returns its answer:
// 503 database_unavailable when the database cannot be reached, else
// 500 internal_error (NFR-AUTH-006, storeErrorCode).
func (s *appServer) storeFailure(ctx context.Context, op string, err error) apiError {
	return storeFailure(ctx, s.log, op, err)
}

// storeFailure is the store-failure answer of every handler: it logs
// "database operation failed" (logStoreFailure) and answers 503
// database_unavailable or 500 internal_error.
func storeFailure(ctx context.Context, log *slog.Logger, op string, err error) apiError {
	code := logStoreFailure(ctx, log, "database operation failed", op, err)
	if code == errcode.DatabaseUnavailable {
		return errDatabaseUnavailable
	}
	return apiError{code: code, msg: "Internal server error."}
}

// logStoreFailure logs a failed store call of operation op under msg and
// returns its catalogue code (storeErrorCode). ctx is the request's context.
// The level is Error; a client that went away is not a database fault, so
// it is Debug then, and Debug too for a retried advance whose failure was
// logged the first time (retryLevel).
func logStoreFailure(ctx context.Context, log *slog.Logger, msg, op string, err error) errcode.Code {
	code := storeErrorCode(ctx, err)
	level := slog.LevelError
	if ctx.Err() != nil {
		level = slog.LevelDebug
	}
	log.LogAttrs(ctx, retryLevel(ctx, level), msg,
		slog.String("operation", op), slog.String("code", string(code)), slog.String("error", err.Error()))
	return code
}

// sessionTokens are the raw tokens of a new or rotated session. They go only
// into the cookies, never into a body or a log (NFR-AUTH-003).
type sessionTokens struct {
	access, refresh string
	// maxAge is the refresh idle lifetime, the Max-Age of both cookies
	// (auth.SetSessionCookies).
	maxAge time.Duration
}

// signedIn answers a successful login: both cookies and the caller's
// profile.
type signedIn struct {
	tokens sessionTokens
	body   any
}

func (a signedIn) VisitLoginResponse(w http.ResponseWriter) error {
	auth.SetSessionCookies(w, a.tokens.access, a.tokens.refresh, a.tokens.maxAge)
	return writeJSON(w, http.StatusOK, a.body)
}

// rotated answers a successful refresh: both cookies replaced, no body.
type rotated struct {
	tokens sessionTokens
}

func (a rotated) VisitRefreshSessionResponse(w http.ResponseWriter) error {
	auth.SetSessionCookies(w, a.tokens.access, a.tokens.refresh, a.tokens.maxAge)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// signedOut answers the end of the current session: both cookies cleared.
type signedOut struct{}

func (signedOut) write(w http.ResponseWriter) error {
	auth.ClearSessionCookies(w)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a signedOut) VisitLogoutResponse(w http.ResponseWriter) error       { return a.write(w) }
func (a signedOut) VisitEndMySessionResponse(w http.ResponseWriter) error { return a.write(w) }

// noContent answers 204 without touching the cookies.
type noContent struct{}

func (noContent) write(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a noContent) VisitEndMySessionResponse(w http.ResponseWriter) error       { return a.write(w) }
func (a noContent) VisitEndMyOtherSessionsResponse(w http.ResponseWriter) error { return a.write(w) }

// jsonOK answers 200 with a JSON body.
type jsonOK struct {
	body any
}

func (a jsonOK) VisitGetMeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (a jsonOK) VisitListMySessionsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func writeJSON(w http.ResponseWriter, status int, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, err = w.Write(append(data, '\n'))
	return err
}
