// Package httpapi builds the HTTP handlers of the browser listener (App API
// and web bundle) and of the Client API listener from the generated contract
// code (CON-SYS-002).
//
// Routing is deny by default (ADR 0019, NFR-PERM-001): the generated
// std-http handlers register their routes on a Mux, which wraps every route
// with the App API request rules (requestRules) and the operation's
// x-motif-authorization rule from the generated operations table before any
// parameter or body is parsed. A route whose operation has no rule answers
// 403 forbidden for every caller; an operation that is not implemented yet
// is refused as described in authorize. Browser callers are authenticated by
// their session cookie, programs by a device token on the operations that
// name it (sessionAuthenticator, ADR 0011, ADR 0161).
//
// Handlers of App API operations are methods of appServer, one file per
// topic; each file registers the operations it implements with implementApp
// in its init function (implemented.go).
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"reflect"
	"sort"
	"time"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/metrics"
)

// Mux is the ServeMux the generated HandlerWithOptions registers its routes
// on. It records every route, for the contract-conformance test (IR-SYS-001).
type Mux struct {
	mux         *http.ServeMux
	api         operations.API
	implemented map[string]bool
	// notImplemented answers an admitted operation that has no handler yet.
	notImplemented errcode.Code
	authn          Authenticator
	// rules are the App API request rules; nil on the Client API listener.
	rules *requestRules
	// client are the Client API request rules; nil on the browser listener.
	client *clientRules
	// bodyTypes are the Go types of the JSON request bodies, by handler
	// method name, for the unknown-member check of the request rules.
	bodyTypes map[string]reflect.Type
	log       *slog.Logger
	metrics   *metrics.Metrics // nil: nothing is counted
	routes    []string
	extra     []string
	// closers run on Close (the capture uploads, client_capture.go).
	closers []func()
}

func newMux(api operations.API, implemented map[string]bool, notImplemented errcode.Code, authn Authenticator, log *slog.Logger) *Mux {
	return &Mux{mux: http.NewServeMux(), api: api, implemented: implemented, notImplemented: notImplemented, authn: authn, log: log}
}

// HandleFunc registers the route of one contract operation. It is called by
// the generated code only. The handler runs only after the request rules and
// the authorization rule of the operation admitted the request.
func (m *Mux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	op, ok := m.api.ByPattern(pattern)
	if !ok {
		// The generated code and the generated table come from the same
		// document, so this means stale generated code: deny.
		op = operations.Operation{Path: pattern}
	}
	m.routes = append(m.routes, pattern)
	var h http.Handler = http.HandlerFunc(handler)
	if gzipOperations[op.ID] {
		h = compressLong(h)
	}
	h = m.authorize(op, h)
	h = recoverPanics(op.ID, m.log, h)
	h = logRequests(op.ID, pattern, m.log, m.count(op.ID), h)
	m.mux.Handle(pattern, h)
}

// streamOperations last as long as the client stays or sends, so their time says
// nothing about the server's.
var streamOperations = map[string]bool{
	"streamEvents": true, "uploadLibraryFile": true, captureUploadOperation: true,
}

// count returns what logRequests reports each answer of the operation to.
func (m *Mux) count(operationID string) func(status int, took time.Duration) {
	api := "app"
	if m.client != nil {
		api = "client"
	}
	return func(status int, took time.Duration) {
		m.metrics.Request(api, operationID, status, took, streamOperations[operationID])
	}
}

// handleOther registers a route that is not a contract operation (the web
// bundle and the not-found fallback).
func (m *Mux) handleOther(pattern string, h http.Handler) {
	m.extra = append(m.extra, pattern)
	m.mux.Handle(pattern, logRequests("", pattern, m.log, nil, recoverPanics("", m.log, h)))
}

// ServeHTTP dispatches to the registered routes. An API path that is not in
// canonical form ("//", "/./", "/../", trailing slash) is a path no contract
// operation has, so it gets the error envelope instead of ServeMux's HTML
// 301 redirect to the cleaned path (IR-SEC-001).
func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p := r.URL.Path; isAPIPath(p, m.api.BasePath) && path.Clean(p) != p {
		WriteError(w, errcode.NotFound, "No such resource.")
		return
	}
	m.mux.ServeHTTP(w, r)
}

// Routes returns the ServeMux patterns of the contract operations
// registered, sorted.
func (m *Mux) Routes() []string {
	out := append([]string(nil), m.routes...)
	sort.Strings(out)
	return out
}

// Close ends the requests that would hold a graceful shutdown open: the
// running capture uploads of the Client API listener, whose bodies may run
// for hours (uploadCaptureAudio); new ones are refused from then on. Call
// it before http.Server.Shutdown, as server.Run does. It does nothing on the
// browser listener's Mux and may be called more than once.
func (m *Mux) Close() {
	for _, f := range m.closers {
		f()
	}
}

// ExtraRoutes returns the patterns registered besides contract operations.
func (m *Mux) ExtraRoutes() []string {
	out := append([]string(nil), m.extra...)
	sort.Strings(out)
	return out
}

// Authenticator applies the credential and right part of an operation's
// x-motif-authorization rule kind; op always has a rule. The browser listener uses
// sessionAuthenticator, the Client API listener nodeAuthenticator.
type Authenticator interface {
	// Admit returns the request to continue with when the rule admits it;
	// its context may carry the caller (CallerFrom, RefreshTokenFrom).
	// Otherwise it has written the refusal and returns nil.
	Admit(w http.ResponseWriter, r *http.Request, op operations.Operation) *http.Request
}

// authorize enforces deny by default and the request rules of the listener's
// API, in the order documented on requestRules (browser listener) and
// clientRules (Client API listener):
//
//   - no rule: 403 forbidden for every caller (ADR 0019);
//   - the request rules before authentication (App API: origin, content
//     type, rate limit per source address on public and refresh, declared
//     size; Client API: content type);
//   - the authenticator refuses: its answer, for example 401 unauthenticated
//     (see admit for the per-address budget of the other kinds);
//   - admitted but not implemented yet: the API's notImplemented code. The
//     catalogue has no "not implemented" code, and the router grants no
//     operation it cannot serve, so it refuses with a code every such
//     operation of the API declares: 403 forbidden in the App API, 401
//     unauthenticated in the Client API (whose operations declare no 403);
//   - the request rules on the body (size, unknown members); a raw-body
//     operation (rawBodyOperations) instead gets its body unread, with
//     rawBody in the context.
func (m *Mux) authorize(op operations.Operation, next http.Handler) http.Handler {
	bodyType := m.bodyTypes[op.Handler]
	raw := m.rules != nil && rawBodyOperations[op.ID]
	capture := m.client != nil && op.ID == captureUploadOperation
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if capture {
			// Every answer before the stream's end cuts its body off first
			// (cutBodyWriter), also the refusals of the checks below.
			w = cutBodyWriter{w}
		}
		if op.Authorization == nil {
			WriteError(w, errcode.Forbidden, "This operation is not available.")
			return
		}
		kind := op.Authorization.Kind
		if m.rules != nil && !m.rules.beforeAuth(w, r, kind, raw) {
			return
		}
		if m.client != nil && !m.client.beforeAuth(w, r, op.ID) {
			return
		}
		if r = m.admit(w, r, op); r == nil {
			return
		}
		if !m.implemented[op.ID] {
			WriteError(w, m.notImplemented, "This operation is not available yet.")
			return
		}
		if raw {
			r = withRawBody(w, r)
		} else if m.rules != nil && !m.rules.readBody(w, r, bodyType) {
			return
		}
		if m.client != nil && !m.client.readBody(w, r, op.ID, bodyType) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// admit runs the authenticator. On the browser listener, requests to
// operations that need a session are limited per source address in two
// buckets of their own (NFR-SEC-001 "Flooding"), separate from the buckets
// of the public operations, so nothing a cross-site page can make a browser
// send affects sign-in, refresh or signed-in users (requestRules):
//
//   - a request without a credential the operation accepts (credentialOf:
//     the access cookie, or a device token where the contract names it)
//     takes a request from the cookie-less bucket and is answered 429 when
//     it is empty (otherwise the authenticator answers 401). Cross-site
//     requests carry no cookie (SameSite=Strict) and no Authorization
//     header, so they only ever reach this bucket;
//   - a request with such a credential is refused with 429 before the
//     lookup when the credential-failure bucket is empty, and takes a
//     request from it only when it is refused with 401 (unknown or expired
//     token). An admitted session or device token takes nothing from either
//     bucket; it is limited by its own ID by the authenticator.
//
// The kind no caller can satisfy yet (manage:sessionOrigin) is answered
// without a lookup and charged to no bucket.
func (m *Mux) admit(w http.ResponseWriter, r *http.Request, op operations.Operation) *http.Request {
	if m.rules == nil || !needsSession(op.Authorization.Kind) {
		return m.authn.Admit(w, r, op)
	}
	src := sourceAddress(r)
	b := m.rules.limiters()
	if _, by := credentialOf(r, op); by == byNothing {
		if ok, retry := b.cookieless.allow(src); !ok {
			writeRateLimited(w, retry)
			return nil
		}
		return m.authn.Admit(w, r, op)
	}
	if ok, retry := b.credentialFailure.check(src); !ok {
		writeRateLimited(w, retry)
		return nil
	}
	rec := &statusRecorder{ResponseWriter: w}
	admitted := m.authn.Admit(rec, r, op)
	if admitted == nil && rec.status == http.StatusUnauthorized {
		b.credentialFailure.allow(src)
	}
	return admitted
}

// needsSession reports whether rule kind admits callers by their session or
// device token.
func needsSession(kind string) bool {
	switch kind {
	case "authenticated", "custom", "admin", "self_or_admin", "use:sessionOrigin", "library_browse":
		return true
	}
	_, ok := itemRules[kind]
	return ok
}

// credentialKind is what a request to an operation is judged by.
type credentialKind int

const (
	byNothing credentialKind = iota
	bySession
	byDeviceToken
)

// credentialOf returns the credential of r that decides about op, and its
// kind. On the browser listener it is the only place that reads the
// Authorization header, and only for an operation whose security names
// deviceToken (ADR 0161), so every other operation answers a device token as a missing credential. A request
// that carries an access cookie is judged by the cookie alone, except where
// the operation does not accept it (revokeCurrentDeviceToken).
func credentialOf(r *http.Request, op operations.Operation) (string, credentialKind) {
	if op.AccessCookie {
		if c, err := r.Cookie(auth.AccessCookieName); err == nil && c.Value != "" {
			return c.Value, bySession
		}
	}
	if op.DeviceToken {
		if token, ok := bearerToken(r); ok {
			return token, byDeviceToken
		}
	}
	return "", byNothing
}

func authMessage(code errcode.Code) string {
	switch code {
	case errcode.Unauthenticated:
		return "Authentication is required."
	case errcode.AccessExpired:
		return "The access credential has expired; refresh the session."
	case errcode.DatabaseUnavailable:
		return "The database is not available. Try again later."
	case errcode.InternalError:
		return "Internal server error."
	default:
		return "The request was refused."
	}
}

// statusRecorder captures the status for the request log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// statusClientClosed is the status the request log gives a request that the
// client cancelled before its answer, as nginx does. It is never sent.
const statusClientClosed = 499

// logRequests logs one record per request with the operationId and the
// route template. It never logs the raw path, query, headers or cookies, so
// no user name, credential or secret reaches the log (NFR-OPS-002). done, when
// set, gets the same status and time.
func logRequests(operationID, route string, log *slog.Logger, done func(status int, took time.Duration), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == http.StatusInternalServerError && errors.Is(r.Context().Err(), context.Canceled) {
			// The client had gone, so the answer of the failed lookup
			// (storeErrorCode) reached nobody and is no fault of the server.
			status = statusClientClosed
		}
		took := time.Since(start)
		if done != nil {
			done(status, took)
		}
		attrs := []slog.Attr{
			slog.String("method", r.Method),
			slog.String("route", route),
			slog.Int("status", status),
			slog.Int64("duration_ms", took.Milliseconds()),
		}
		if operationID != "" {
			attrs = append(attrs, slog.String("operationId", operationID))
		}
		log.LogAttrs(r.Context(), slog.LevelInfo, "request", attrs...)
	})
}

// recoverPanics answers 500 internal_error when a handler panics, so a fault
// still yields exactly one enveloped response (IR-SEC-001).
func recoverPanics(operationID string, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				log.LogAttrs(r.Context(), slog.LevelError, "handler panicked",
					slog.String("operationId", operationID), slog.Any("panic", v))
				if rec.status == 0 {
					WriteError(rec, errcode.InternalError, "Internal server error.")
				}
			}
		}()
		next.ServeHTTP(rec, r)
	})
}
