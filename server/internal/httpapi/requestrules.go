package httpapi

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/discovery"
)

// Defaults of the request limits, equal to the defaults of the configuration
// keys requests.* (NFR-SEC-001, D-041, D-083). They apply when
// BrowserOptions leaves a limit at zero.
const (
	DefaultMaxBodyBytes             = 1 << 20
	DefaultUnauthenticatedPerMinute = 60
	DefaultAuthenticatedPerMinute   = 600
)

// requestRules are the request rules of the App API ("Request rules" in
// app-api.yaml, ADR 0011, NFR-SEC-001, NFR-SEC-002). The router applies them
// to every App API operation, in this order; the first failing check answers:
//
//  1. Origin, on every non-GET operation: the Origin header must equal the
//     configured public origin (discovery.NormalizeOrigin), else 403 origin_rejected.
//  2. Content type, on every non-GET request that has a body: the media type
//     must be application/json, else 400 invalid_content_type.
//  3. Rate limit per source address on public and refresh operations:
//     429 rate_limited with Retry-After. Public GETs (getReadiness) have a
//     bucket of their own, separate from the state-changing public and
//     refresh operations (login, signup, recovery, refresh).
//  4. Declared size: a Content-Length above the body limit answers 413
//     body_too_large without reading the body.
//  5. Credentials and rights (the Authenticator). Operations that need a
//     session have two more per-address buckets (Mux.admit): one for
//     requests without an access cookie, and one for requests whose access
//     cookie was looked up and refused (unknown or expired), checked before
//     the lookup. An admitted session takes nothing from them; it counts
//     against the per-session limit.
//  6. Implemented: an operation without a handler yet is refused.
//  7. Body: read up to the limit (a longer body, for example a chunked one,
//     answers 413 body_too_large). A JSON body with a member the operation's
//     request schema does not define, or any body on an operation that
//     defines none, answers 400 validation_failed; so does a body that lacks
//     a required member, at any depth (missingMember).
//
// The operations in rawBodyOperations (uploadLibraryFile, the one stated
// exception in "Request rules", ADR 0063 point 4) skip checks 2, 4 and 7:
// their body is not JSON and not bounded by the 1 MiB limit. The router
// hands their handler the body unread, with rawBody in the request context,
// and the handler applies its own content type, length and size rules.
//
// Origin and content type come first, so cross-origin state-changing
// requests are refused without using up any budget. The four per-address
// buckets are separate so that nothing a cross-site page can make the
// user's browser send (cookie-less GETs to any route, which SameSite=Strict
// strips of cookies) uses up the budget of sign-in, refresh or signed-in
// users. All use requests.unauthenticated_per_minute. Nothing touches the
// database before the header checks and the address budget pass, and the
// body is read only for an admitted caller.
type requestRules struct {
	origin  string // as configured; compared in normalized form
	other   string // of the public name (ADR 0191), normalized; or ""
	maxBody int64
	// anonymous is the bucket of the state-changing public and refresh
	// operations; the other buckets are made with its rate and clock.
	anonymous *rateLimiter

	normalizeOnce sync.Once
	normalized    string
	bucketsOnce   sync.Once
	buckets       addressBuckets
}

// addressBuckets are the per-address rate limiters besides anonymous.
type addressBuckets struct {
	publicRead        *rateLimiter // public GET operations
	cookieless        *rateLimiter // session operations, no access cookie
	credentialFailure *rateLimiter // session operations, access cookie refused
}

// limiters returns the per-address buckets, made once.
func (rr *requestRules) limiters() *addressBuckets {
	rr.bucketsOnce.Do(func() {
		perMinute, now := rr.anonymous.burst, rr.anonymous.now
		rr.buckets = addressBuckets{
			publicRead:        newRateLimiter(perMinute, now),
			cookieless:        newRateLimiter(perMinute, now),
			credentialFailure: newRateLimiter(perMinute, now),
		}
	})
	return &rr.buckets
}

// expectedOrigin is the configured origin, normalized once.
func (rr *requestRules) expectedOrigin() string {
	rr.normalizeOnce.Do(func() { rr.normalized = discovery.NormalizeOrigin(rr.origin) })
	return rr.normalized
}

// rawBodyOperations are the App API operations whose request body is not
// JSON (see requestRules). TestRawBodyOperationsMatchTheContract fails when
// the list differs from the contract.
var rawBodyOperations = map[string]bool{"uploadLibraryFile": true}

// rawBody is what the handler of a raw-body operation needs from the HTTP
// request besides the body, which the generated strict interface does not
// pass: the Content-Type values, the declared length (-1 when unknown) and
// a controller for the connection's read deadline.
type rawBody struct {
	contentType []string
	length      int64
	controller  *http.ResponseController
}

type rawBodyKey struct{}

// withRawBody puts the rawBody of r into its context.
func withRawBody(w http.ResponseWriter, r *http.Request) *http.Request {
	rb := rawBody{contentType: r.Header.Values("Content-Type"), length: r.ContentLength, controller: http.NewResponseController(w)}
	return r.WithContext(context.WithValue(r.Context(), rawBodyKey{}, rb))
}

// rawBodyFrom returns the rawBody the router stored for a raw-body
// operation.
func rawBodyFrom(ctx context.Context) (rawBody, bool) {
	rb, ok := ctx.Value(rawBodyKey{}).(rawBody)
	return rb, ok
}

// beforeAuth runs checks 1 to 4; raw marks an operation of
// rawBodyOperations, which skips checks 2 and 4. It returns false when it
// has answered.
func (rr *requestRules) beforeAuth(w http.ResponseWriter, r *http.Request, kind string, raw bool) bool {
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !safe {
		want := rr.expectedOrigin()
		if origins := r.Header.Values("Origin"); want == "" || len(origins) != 1 || (origins[0] != want && (rr.other == "" || origins[0] != rr.other)) {
			WriteError(w, errcode.OriginRejected, "The request does not come from the motif web interface.")
			return false
		}
		if !raw && r.ContentLength != 0 && !isJSON(r.Header.Values("Content-Type")) {
			WriteError(w, errcode.InvalidContentType, "The request body must be application/json.")
			return false
		}
	}
	if kind == "public" || kind == "refresh" {
		bucket := rr.anonymous
		if safe {
			bucket = rr.limiters().publicRead
		}
		if ok, retry := bucket.allow(sourceAddress(r)); !ok {
			writeRateLimited(w, retry)
			return false
		}
	}
	if !raw && r.ContentLength > rr.maxBody {
		WriteError(w, errcode.BodyTooLarge, "The request body is too large.")
		return false
	}
	return true
}

// readBody runs check 7. bodyType is the Go type of the operation's JSON
// request body, nil when it has none. It returns false when it has answered.
func (rr *requestRules) readBody(w http.ResponseWriter, r *http.Request, bodyType reflect.Type) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, rr.maxBody)
	return checkBodyMembers(w, r, bodyType, false)
}

// checkBodyMembers reads a non-GET request's body, which the caller has
// already limited with http.MaxBytesReader, and applies the member checks of
// check 7: a body on an operation that defines none, a member the request
// schema does not define and a missing required member answer 400
// validation_failed, a body over the limit 413 body_too_large. Invalid JSON
// is left to the generated decoder (400 invalid_request). The body is put
// back for the handler. A null character in a text is refused as well, unless
// takesNull says that the operation cleans its texts or keeps them in a file
// (a phone's song, a speaker's log). It returns false when it has answered.
func checkBodyMembers(w http.ResponseWriter, r *http.Request, bodyType reflect.Type, takesNull bool) bool {
	if r.Body == nil || r.Body == http.NoBody || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	if bodyType == nil {
		// The operation defines no request body, so any content is a member
		// it does not define.
		var one [1]byte
		if n, _ := io.ReadFull(r.Body, one[:]); n > 0 {
			writeFieldErrors(w, errcode.ValidationFailed, "This operation takes no request body.", FieldProblem{Field: "", Problem: ProblemNotAllowed})
			return false
		}
		return true
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			WriteError(w, errcode.BodyTooLarge, "The request body is too large.")
			return false
		}
		WriteError(w, errcode.InvalidRequest, "The request body could not be read.")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	v, ok := decodeJSON(raw)
	if !ok {
		return true // invalid JSON: the generated decoder answers 400 invalid_request
	}
	if obj, isObj := v.(map[string]any); isObj {
		// Record which members are present, so a handler can tell an omitted
		// member from an explicit null (see bodyHas). *r is replaced so the
		// router's pointer carries the context on to the handler.
		present := make(map[string]struct{}, len(obj))
		for k := range obj {
			present[k] = struct{}{}
		}
		*r = *r.WithContext(context.WithValue(r.Context(), bodyMembersKey{}, present))
	}
	if name, pointer, found := walkUnknown(v, bodyType); found {
		writeFieldErrors(w, errcode.ValidationFailed, "The request body has a member the operation does not define: "+quoteMember(name)+".",
			FieldProblem{Field: pointer, Problem: ProblemUnknownMember})
		return false
	}
	if pointer, found := nullCharacter(v); found && !takesNull {
		writeFieldErrors(w, errcode.ValidationFailed, "The request body has a text with a null character.",
			FieldProblem{Field: pointer, Problem: ProblemInvalidFormat})
		return false
	}
	if problem, found := missingMember(v, bodyType); found {
		msg := "The request body lacks the required member " + problem.Field + "."
		switch {
		case problem.Problem == ProblemEmpty:
			msg = "The request body needs at least one member."
		case problem.Field == "":
			msg = "The request body must be a JSON object."
		}
		writeFieldErrors(w, errcode.ValidationFailed, msg, problem)
		return false
	}
	return true
}

// clientRules are the request rules of the Client API ("Request rules" in
// client-api.yaml) that the router applies; there is no Origin check, as no
// browser calls this API. The body and rate limits are applied by
// nodeAuthenticator (rules 1 to 3 there). The router runs, in this order:
//
//  1. Content type, on every non-GET request that has a body: the media type
//     must be application/json, else 400 invalid_content_type. It is a header
//     check, so it comes before the authenticator and uses no budget. The
//     capture audio stream (uploadCaptureAudio) and the cover
//     (uploadBluetoothCover) must instead be application/octet-stream, with
//     or without a declared length.
//  2. The authenticator: declared size, rule kind and rates, then the body
//     limit (http.MaxBytesReader) for an admitted request (none for the
//     capture stream, see nodeAuthenticator).
//  3. Implemented: an operation without a handler yet is refused.
//  4. Body members (checkBodyMembers), with the authenticator's limit: a body
//     on an operation that defines none, an unknown member or a missing
//     required member answers 400 validation_failed, a longer body 413
//     body_too_large. The capture stream and the cover are not JSON and are
//     left unread for their handlers.
type clientRules struct{}

// beforeAuth runs check 1 for operation opID. It returns false when it has
// answered.
func (clientRules) beforeAuth(w http.ResponseWriter, r *http.Request, opID string) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	if opID == captureUploadOperation || opID == coverUploadOperation {
		if !isMediaType(r.Header.Values("Content-Type"), "application/octet-stream") {
			WriteError(w, errcode.InvalidContentType, "The request body must be application/octet-stream.")
			return false
		}
		return true
	}
	if r.ContentLength != 0 && !isJSON(r.Header.Values("Content-Type")) {
		WriteError(w, errcode.InvalidContentType, "The request body must be application/json.")
		return false
	}
	return true
}

// readBody runs check 4 for operation opID. It returns false when it has
// answered.
func (clientRules) readBody(w http.ResponseWriter, r *http.Request, opID string, bodyType reflect.Type) bool {
	if opID == captureUploadOperation || opID == coverUploadOperation {
		return true // the audio stream or the picture, read by its handler
	}
	return checkBodyMembers(w, r, bodyType, opID == "reportSessionEvent" || opID == "uploadNodeLogs")
}

// quoteMember quotes a member name for the error message, cut short so the
// message stays small.
func quoteMember(name string) string {
	const maxRunes = 64
	if r := []rune(name); len(r) > maxRunes {
		name = string(r[:maxRunes]) + "…"
	}
	b, _ := json.Marshal(name)
	return string(b)
}

// isJSON reports whether the single Content-Type header names
// application/json (parameters such as charset are allowed).
func isJSON(values []string) bool { return isMediaType(values, "application/json") }

// isMediaType reports whether the single Content-Type header names the media
// type want (parameters are allowed).
func isMediaType(values []string, want string) bool {
	if len(values) != 1 {
		return false
	}
	mt, _, err := mime.ParseMediaType(values[0])
	return err == nil && mt == want
}

// sourceAddress is the rate-limit key of the TCP peer: its IPv4 address, or
// the /64 prefix of its IPv6 address, because one IPv6 host usually owns a
// whole /64 and could otherwise rotate through it. The server is reached
// directly, without a reverse proxy, so X-Forwarded-For is never trusted.
func sourceAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// unknownMember decodes raw and reports the first object member, at any
// depth, that the Go type t (generated from the request schema) has no field
// for. Member names are matched exactly, as the generated decoder does when
// it binds validated values. Parts whose type decodes itself (oneOf unions,
// UUIDs, dates, types with additional properties) are not inspected. Invalid
// JSON is not reported here: the generated decoder answers it with 400
// invalid_request.
func unknownMember(raw []byte, t reflect.Type) (string, bool) {
	name, _, found := unknownMemberPath(raw, t)
	return name, found
}

// unknownMemberPath is unknownMember that also returns the member's JSON
// pointer (RFC 6901) into the body, for details.fields.
func unknownMemberPath(raw []byte, t reflect.Type) (name, pointer string, found bool) {
	v, ok := decodeJSON(raw)
	if !ok {
		return "", "", false
	}
	return walkUnknown(v, t)
}

// decodeJSON decodes a request body into generic JSON values; numbers stay
// json.Number. It reports false for anything that is not one JSON value.
func decodeJSON(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// pointerEscaper escapes a member name as a JSON pointer reference token.
var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func pointerToken(s string) string { return "/" + pointerEscaper.Replace(s) }

var (
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// decodesItself reports whether values of t (pointers removed) decode
// themselves, so the body walks leave them alone: oneOf unions, UUIDs,
// dates and types with additional properties.
func decodesItself(t reflect.Type) bool {
	return reflect.PointerTo(t).Implements(jsonUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// nullCharacter returns the JSON pointer of the first text in v that holds a
// null character. JSON allows one, PostgreSQL's text does not, and no name,
// description or password needs one.
func nullCharacter(v any) (pointer string, found bool) {
	switch v := v.(type) {
	case string:
		return "", strings.ContainsRune(v, 0)
	case map[string]any:
		for key, val := range v {
			if p, ok := nullCharacter(val); ok {
				return pointerToken(key) + p, true
			}
		}
	case []any:
		for i, val := range v {
			if p, ok := nullCharacter(val); ok {
				return "/" + strconv.Itoa(i) + p, true
			}
		}
	}
	return "", false
}

func walkUnknown(v any, t reflect.Type) (name, pointer string, found bool) {
	t = deref(t)
	if decodesItself(t) {
		return "", "", false
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]any)
		if !ok {
			return "", "", false
		}
		fields := jsonFields(t)
		for key, val := range obj {
			ft, known := fields[key]
			if !known {
				return key, pointerToken(key), true
			}
			if n, p, ok := walkUnknown(val, ft); ok {
				return n, pointerToken(key) + p, true
			}
		}
	case reflect.Map:
		if obj, ok := v.(map[string]any); ok {
			for key, val := range obj {
				if n, p, ok := walkUnknown(val, t.Elem()); ok {
					return n, pointerToken(key) + p, true
				}
			}
		}
	case reflect.Slice, reflect.Array:
		if arr, ok := v.([]any); ok {
			for i, val := range arr {
				if n, p, ok := walkUnknown(val, t.Elem()); ok {
					return n, "/" + strconv.Itoa(i) + p, true
				}
			}
		}
	default:
	}
	return "", "", false
}

var jsonFieldCache sync.Map // reflect.Type → map[string]reflect.Type

// jsonFields returns the JSON member names of a struct type with their
// types, following encoding/json's rules for tags and embedded structs.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	if f, ok := jsonFieldCache.Load(t); ok {
		return f.(map[string]reflect.Type)
	}
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			et := f.Type
			if et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct {
				for k, v := range jsonFields(et) {
					if _, dup := out[k]; !dup {
						out[k] = v
					}
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	jsonFieldCache.Store(t, out)
	return out
}

// missingMember reports the first required member, at any depth, that the
// decoded body v lacks, as a details.fields entry with problem
// ProblemRequired (or ProblemEmpty, see below). "Required" is read from the
// Go type t generated from the request schema: oapi-codegen gives a member
// in the schema's required list a json tag without omitempty, and an
// optional one a pointer with omitempty (jsonMembers). A required member
// that is nullable in the schema is a pointer without omitempty, so only
// its absence is refused; a required member whose null encoding/json would
// decode as the zero value (nullIsZero: also UUIDs and timestamps) is
// refused when absent or null (setAdministratorStatus {"isAdmin": null}
// would read as false).
//
// The rule also covers these cases, where the generated decoder would
// otherwise hand a handler zero values:
//
//   - a body that is JSON null where the schema is an object: field "",
//     problem required;
//   - a null item of an array, or null value of a map, whose items are not
//     nullable (replaceUserGrants {"grants": [null]}): "/grants/0" required;
//   - an empty object of a type whose schema declares minProperties: 1
//     (minPropertiesBodies, the update bodies such as MeUpdate): with a
//     single member, that member is required ("/avatar"), else the object
//     itself is "empty".
//
// Required members of writeOnly schemas (Password, NewPassword, LinkToken)
// are generated as optional pointers, so this rule cannot see them; their
// handlers check them (for example DeleteMyAccount and ChangeMyPassword).
// The contents of types that decode themselves are not inspected
// (decodesItself). Members are checked in
// the order of the Go struct and map keys in sorted order, so the answer is
// stable.
func missingMember(v any, t reflect.Type) (FieldProblem, bool) {
	t = deref(t)
	if v == nil && t.Kind() == reflect.Struct && !decodesItself(t) {
		return FieldProblem{Field: "", Problem: ProblemRequired}, true
	}
	return walkMissing(v, t)
}

func walkMissing(v any, t reflect.Type) (FieldProblem, bool) {
	t = deref(t)
	if decodesItself(t) {
		return FieldProblem{}, false
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]any)
		if !ok {
			return FieldProblem{}, false
		}
		members := jsonMembers(t)
		if len(obj) == 0 && len(members) > 0 && minPropertiesBodies[t] {
			if len(members) == 1 {
				return FieldProblem{Field: pointerToken(members[0].name), Problem: ProblemRequired}, true
			}
			return FieldProblem{Field: "", Problem: ProblemEmpty}, true
		}
		for _, m := range members {
			val, present := obj[m.name]
			if m.required && (!present || (val == nil && nullIsZero(m.typ))) {
				return FieldProblem{Field: pointerToken(m.name), Problem: ProblemRequired}, true
			}
			if present {
				if p, ok := walkMissing(val, m.typ); ok {
					p.Field = pointerToken(m.name) + p.Field
					return p, true
				}
			}
		}
	case reflect.Map:
		if obj, ok := v.(map[string]any); ok {
			for _, key := range slices.Sorted(maps.Keys(obj)) {
				if obj[key] == nil && nullIsZero(t.Elem()) {
					return FieldProblem{Field: pointerToken(key), Problem: ProblemRequired}, true
				}
				if p, ok := walkMissing(obj[key], t.Elem()); ok {
					p.Field = pointerToken(key) + p.Field
					return p, true
				}
			}
		}
	case reflect.Slice, reflect.Array:
		if arr, ok := v.([]any); ok {
			for i, val := range arr {
				if val == nil && nullIsZero(t.Elem()) {
					return FieldProblem{Field: "/" + strconv.Itoa(i), Problem: ProblemRequired}, true
				}
				if p, ok := walkMissing(val, t.Elem()); ok {
					p.Field = "/" + strconv.Itoa(i) + p.Field
					return p, true
				}
			}
		}
	default:
	}
	return FieldProblem{}, false
}

// nullIsZero reports whether encoding/json decodes JSON null into a value
// of type t as its zero value, losing the fact that it was null: every type
// except pointers, interfaces and types with their own UnmarshalJSON (the
// generated oneOf unions, which keep the raw null for their handler).
// encoding/json skips null for a TextUnmarshaler such as a UUID, so those
// count as zero too, and so does time.Time, whose UnmarshalJSON ignores
// null by definition.
func nullIsZero(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Interface:
		return false
	default:
	}
	return t == timeType || !reflect.PointerTo(t).Implements(jsonUnmarshalerType)
}

var timeType = reflect.TypeFor[time.Time]()

// minPropertiesBodies are the request types whose schema declares
// minProperties: 1 (the update bodies), the only types for which
// missingMember refuses an empty object. A list, because the generated
// types do not carry the keyword; TestRequiredMembersMatchTheContract
// fails when it differs from the contract. Request types whose required
// members are all writeOnly (PasswordChangeRequest, PasswordConfirmation,
// LinkRecoveryRequest) are generated with optional pointers only and are
// not in it, so their handlers report each missing member.
var minPropertiesBodies = map[reflect.Type]bool{
	reflect.TypeFor[appapi.MeUpdate]():            true,
	reflect.TypeFor[appapi.SpeakerUpdate]():       true,
	reflect.TypeFor[appapi.RoomUpdate]():          true,
	reflect.TypeFor[appapi.MembershipChange]():    true,
	reflect.TypeFor[appapi.SpeakerGroupUpdate]():  true,
	reflect.TypeFor[appapi.LibraryUpdate]():       true,
	reflect.TypeFor[appapi.MusicSettingsChange](): true,
}

// jsonMember is one JSON member of a struct type.
type jsonMember struct {
	name string
	typ  reflect.Type
	// required: the field has an explicit json name and neither omitempty
	// nor omitzero (oapi-codegen's form of a required member).
	required bool
}

var jsonMemberCache sync.Map // reflect.Type → []jsonMember

// jsonMembers returns the JSON members of a struct type in field order,
// following encoding/json's rules for tags and embedded structs as
// jsonFields does.
func jsonMembers(t reflect.Type) []jsonMember {
	if m, ok := jsonMemberCache.Load(t); ok {
		return m.([]jsonMember)
	}
	var out []jsonMember
	seen := map[string]bool{}
	add := func(m jsonMember) {
		if !seen[m.name] {
			seen[m.name] = true
			out = append(out, m)
		}
	}
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			if et := deref(f.Type); et.Kind() == reflect.Struct {
				for _, m := range jsonMembers(et) {
					add(m)
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		optional := slices.ContainsFunc(strings.Split(opts, ","), func(o string) bool { return o == "omitempty" || o == "omitzero" })
		required := name != "" && !optional
		if name == "" {
			name = f.Name
		}
		add(jsonMember{name: name, typ: f.Type, required: required})
	}
	jsonMemberCache.Store(t, out)
	return out
}

// jsonBodyTypes returns, by handler method name, the Go type of each
// operation's JSON request body, read from the generated strict server
// interface (the Body field of the request object).
func jsonBodyTypes(iface reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	if iface == nil {
		return out
	}
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		if m.Type.NumIn() < 2 {
			continue
		}
		req := m.Type.In(1)
		if req.Kind() != reflect.Struct {
			continue
		}
		if f, ok := req.FieldByName("Body"); ok && f.Type.Kind() == reflect.Pointer {
			out[m.Name] = f.Type.Elem()
		}
	}
	return out
}
