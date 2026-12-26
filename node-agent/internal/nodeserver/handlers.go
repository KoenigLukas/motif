package nodeserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/errcode"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/outputs"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

// outputIDPattern is the contract's OutputId.
var outputIDPattern = nodeapi.RuleOutputId

// parseID parses a speaker ID as the contract's Id (a UUID).
func parseID(s string) (common.Id, error) {
	var id common.Id
	err := id.UnmarshalText([]byte(s))
	return id, err
}

// jsonPointer turns encoding/json's dotted field path into a JSON pointer
// without its leading slash.
func jsonPointer(dotted string) string {
	return strings.ReplaceAll(dotted, ".", "/")
}

// unknownFieldPrefix starts encoding/json's DisallowUnknownFields error.
const unknownFieldPrefix = `json: unknown field "`

func isUnknownField(err error) bool {
	return strings.HasPrefix(err.Error(), unknownFieldPrefix)
}

func unknownFieldName(err error) string {
	return strings.TrimSuffix(strings.TrimPrefix(err.Error(), unknownFieldPrefix), `"`)
}

// Error codes of the common.yaml catalogue (IR-SEC-002) this listener
// answers: the generated errcode constants; the HTTP status of each is
// errcode.Code.Status (x-motif-status).
const (
	codeInvalidRequest     = string(errcode.InvalidRequest)
	codeInvalidContentType = string(errcode.InvalidContentType)
	codeValidationFailed   = string(errcode.ValidationFailed)
	codeUnauthenticated    = string(errcode.Unauthenticated)
	codeForbidden          = string(errcode.Forbidden)
	codeNotFound           = string(errcode.NotFound)
	codeBodyTooLarge       = string(errcode.BodyTooLarge)
	codeRateLimited        = string(errcode.RateLimited)
	codeInternalError      = string(errcode.InternalError)
	codeOutputUnknown      = string(errcode.OutputUnknown)
	codeSpeakerNotIdle     = string(errcode.SpeakerNotIdle)
	codeSessionNotActive   = string(errcode.SessionNotActive)
	codeStaleIncarnation   = string(errcode.StaleIncarnation)
	codeSpeakerBusy        = string(errcode.SpeakerBusy)
	codeRoleUnsupported    = string(errcode.RoleUnsupported)
	codeOutputUnavailable  = string(errcode.OutputUnavailable)
	codeMediaClientVersion = string(errcode.MediaClientVersionMismatch)
	codeCleanupFailed      = string(errcode.CleanupFailed)
	codeControlUnavailable = string(errcode.ControlUnavailable)
	codePhoneNoResponse    = string(errcode.PhoneNoResponse)
	// codePairingAttemptExpired is common.yaml 1.4.0 (D-194).
	codePairingAttemptExpired = string(errcode.PairingAttemptExpired)
)

// maxAgentVersion is NodeStatus.agentVersion's maxLength.
const maxAgentVersion = nodeapi.RuleNodeStatusAgentVersionMaxLength

// errNotAvailable is the answer of an operation this agent version does not
// build yet (FEAT-036; FEAT-037 and FEAT-041 build them).
var errNotAvailable = errors.New("not available in this agent version")

// handlerError is a documented error answer a handler returns.
type handlerError struct {
	code, msg string
	fields    []fieldProblem
}

func (e *handlerError) Error() string { return e.code + ": " + e.msg }

type fieldProblem = struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

// writeError sends the common.yaml envelope. Every answer to an
// authenticated caller names the node's speaker (node-api.yaml "Failures").
func (s *Server) writeError(w http.ResponseWriter, code, msg string, speaker bool, fields ...fieldProblem) {
	var body common.ErrorResponse
	body.Error.Code = code
	body.Error.Message = msg
	var d common.ErrorDetails
	if len(fields) > 0 {
		d.Fields = &fields
	}
	if speaker {
		if id, err := parseID(s.opts.Status().SpeakerID); err == nil {
			d.SpeakerIds = &[]common.Id{id}
		}
	}
	if d.Fields != nil || d.SpeakerIds != nil {
		body.Error.Details = &d
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(errcode.Code(code).Status())
	_ = json.NewEncoder(w).Encode(body)
}

// responseError answers a handler error: errNotAvailable for an operation
// not built yet, any other error as an unexpected fault.
func (s *Server) responseError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *handlerError
	if errors.As(err, &ae) {
		s.writeError(w, ae.code, ae.msg, true, ae.fields...)
		return
	}
	if errors.Is(err, errNotAvailable) {
		s.log.Debug("node api operation not available", "path", r.URL.Path)
		s.writeError(w, codeInternalError, "The operation is not available in this agent version.", true)
		return
	}
	s.log.Error("node api request failed", "path", r.URL.Path, "err", err)
	s.writeError(w, codeInternalError, "Internal error.", true)
}

// authKind is an operation's x-motif-authorization kind (node-api.yaml).
type authKind int

const (
	// controller: the pinned server key on a node holding a credential.
	controller authKind = iota
	// controllerSession: controller plus a session binding, which the
	// operation itself checks against its local session.
	controllerSession
	// controllerAny: the pinned server key in any adoption state.
	controllerAny
)

// bodyKind says whether an operation takes a JSON body.
type bodyKind int

const (
	noBody bodyKind = iota
	requiredBody
	optionalBody
)

// guard applies each operation's authorization rule and the request rules
// before the generated strict handler. Every operation is listed here with
// its rule (deny by default, ADR 0019).
type guard struct {
	s    *Server
	next nodeapi.ServerInterface
}

var _ nodeapi.ServerInterface = (*guard)(nil)

// admit runs the authorization rule and the request rules and reports
// whether the request may proceed; otherwise it has answered.
func (g *guard) admit(w http.ResponseWriter, r *http.Request, kind authKind, body bodyKind, into func() any) bool {
	if kind != controllerAny && !g.s.opts.Status().Paired {
		g.s.writeError(w, codeForbidden, "The node holds no node credential.", true)
		return false
	}
	if body == noBody {
		return true
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			g.s.writeError(w, codeBodyTooLarge, "The body is over 64 KiB.", true)
		} else {
			g.s.writeError(w, codeInvalidRequest, "The body could not be read.", true)
		}
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if len(raw) == 0 && body == optionalBody {
		return true
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		g.s.writeError(w, codeInvalidContentType, "The body must be application/json.", true)
		return false
	}
	// Every Node API body is an object; null, an array or a scalar has the
	// wrong shape (common.yaml invalid_request). Decoding null into the
	// struct would pass it on as an object without members.
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		g.s.writeError(w, codeInvalidRequest, "The body is not a valid JSON object.", true)
		return false
	}
	v := into()
	if problems := inexactMembers(obj, v); len(problems) > 0 {
		g.s.writeError(w, codeValidationFailed, "The request has unknown members.", true, problems...)
		return false
	}
	return g.decodeStrict(w, raw, v)
}

// inexactMembers names each top-level member of the body object m whose
// name is not exactly a member of v's struct, as unknown_member. The
// decoder matches names case-insensitively, the last duplicate winning, so
// without this a "SESSION" member would reach the operation while the
// checks that read the body by exact name saw only "session".
func inexactMembers(m map[string]json.RawMessage, v any) []fieldProblem {
	t := reflect.TypeOf(v)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	names := make(map[string]bool, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case !f.IsExported() || name == "-":
			continue
		case name == "":
			name = f.Name
		}
		names[name] = true
	}
	var problems []fieldProblem
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !names[k] {
			problems = append(problems, fieldProblem{Field: "/" + jsonPointer(k), Problem: "unknown_member"})
		}
	}
	return problems
}

// peekMembers returns the top-level members of the (already admitted) body
// and restores it for the strict handler.
func peekMembers(r *http.Request) map[string]json.RawMessage {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m
}

// requireMembers answers 400 validation_failed for each named member that
// is missing or null (decodeStrict checks types only), and reports whether
// the request may proceed.
func (g *guard) requireMembers(w http.ResponseWriter, r *http.Request, names ...string) bool {
	m := peekMembers(r)
	var problems []fieldProblem
	for _, n := range names {
		v, ok := m[n]
		switch {
		case !ok:
			problems = append(problems, fieldProblem{Field: "/" + n, Problem: "required"})
		case string(bytes.TrimSpace(v)) == "null":
			problems = append(problems, fieldProblem{Field: "/" + n, Problem: "invalid_type"})
		}
	}
	if len(problems) == 0 {
		return true
	}
	g.s.writeError(w, codeValidationFailed, "The request has missing or invalid fields.", true, problems...)
	return false
}

// checkBinding validates a session binding (common.yaml SessionBinding),
// when one is sent: an object with sessionId and runtimeId as UUIDs and an
// incarnation of at least 0. A null binding is invalid_type, as in node-sim.
func (g *guard) checkBinding(w http.ResponseWriter, r *http.Request) bool {
	raw, ok := peekMembers(r)["session"]
	if !ok {
		return true
	}
	problems := bindingProblems(raw, "/session")
	if len(problems) == 0 {
		return true
	}
	g.s.writeError(w, codeValidationFailed, "The session binding is invalid.", true, problems...)
	return false
}

// bindingProblems checks raw as a common.yaml SessionBinding at the JSON
// pointer at.
func bindingProblems(raw json.RawMessage, at string) []fieldProblem {
	var problems []fieldProblem
	var b map[string]json.RawMessage
	if json.Unmarshal(raw, &b) != nil || b == nil {
		return []fieldProblem{{Field: at, Problem: "invalid_type"}}
	}
	problems = append(problems, unknownMembers(b, at, "sessionId", "runtimeId", "incarnation")...)
	for _, n := range []string{"sessionId", "runtimeId"} {
		v, ok := b[n]
		if !ok {
			problems = append(problems, fieldProblem{Field: at + "/" + n, Problem: "required"})
			continue
		}
		var str string
		if json.Unmarshal(v, &str) != nil {
			problems = append(problems, fieldProblem{Field: at + "/" + n, Problem: "invalid_type"})
		} else if !uuidPattern.MatchString(str) {
			problems = append(problems, fieldProblem{Field: at + "/" + n, Problem: "invalid_format"})
		}
	}
	if v, ok := b["incarnation"]; !ok {
		problems = append(problems, fieldProblem{Field: at + "/incarnation", Problem: "required"})
	} else {
		problems = append(problems, intProblems(v, at+"/incarnation", common.RuleSessionBindingIncarnationMinimum, 1<<53)...)
	}
	return sortProblems(problems)
}

// unknownMembers names the members of m that are not allowed, one
// unknown_member problem each under the pointer at, in member-name order
// (a map iterates in random order; BUG-025).
func unknownMembers(m map[string]json.RawMessage, at string, allowed ...string) []fieldProblem {
	var ps []fieldProblem
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(allowed, k) {
			ps = append(ps, fieldProblem{Field: at + "/" + jsonPointer(k), Problem: "unknown_member"})
		}
	}
	return ps
}

// sortProblems orders problems by pointer, then code, so an answer lists
// them the same way every time (BUG-025). It sorts in place and returns ps.
func sortProblems(ps []fieldProblem) []fieldProblem {
	slices.SortStableFunc(ps, func(a, b fieldProblem) int {
		return cmp.Or(strings.Compare(a.Field, b.Field), strings.Compare(a.Problem, b.Problem))
	})
	return ps
}

// intProblems checks raw as an integer from lo to hi at the pointer at.
func intProblems(raw json.RawMessage, at string, lo, hi int64) []fieldProblem {
	// json.Number also takes a string holding a number ("3"), which is the
	// wrong JSON type for an integer.
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '"' {
		return []fieldProblem{{Field: at, Problem: "invalid_type"}}
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&n) != nil {
		return []fieldProblem{{Field: at, Problem: "invalid_type"}}
	}
	i, err := n.Int64()
	switch {
	case err != nil:
		return []fieldProblem{{Field: at, Problem: "invalid_type"}}
	case i < lo || i > hi:
		return []fieldProblem{{Field: at, Problem: "out_of_range"}}
	}
	return nil
}

// answerBody is answerBluetoothPairing's body with the binding left raw;
// its members are those of nodeapi.AnswerBluetoothPairingJSONRequestBody.
type answerBody struct {
	Accept  *bool           `json:"accept"`
	Session json.RawMessage `json:"session"`
}

// controlBody is controlBluetoothPlayback's body with both members left raw;
// its members are those of nodeapi.ControlBluetoothPlaybackJSONRequestBody.
type controlBody struct {
	Action  json.RawMessage `json:"action"`
	Session json.RawMessage `json:"session"`
}

// volumeBody is setNodeVolume's body with the binding left raw; its members
// are those of nodeapi.SetNodeVolumeJSONRequestBody.
type volumeBody struct {
	Volume  *int            `json:"volume"`
	Session json.RawMessage `json:"session,omitempty"`
}

// uuidPattern is the contract's Id.
var uuidPattern = common.RuleId

// decodeStrict decodes raw into v with unknown members rejected, and
// answers when it fails.
func (g *guard) decodeStrict(w http.ResponseWriter, raw []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errors.New("trailing data")
	}
	if err == nil {
		if _, terr := dec.Token(); !errors.Is(terr, io.EOF) {
			err = errors.New("trailing data")
		}
	}
	if err == nil {
		return true
	}
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &typeErr) && typeErr.Field != "":
		g.s.writeError(w, codeValidationFailed, "The request has invalid fields.", true,
			fieldProblem{Field: "/" + jsonPointer(typeErr.Field), Problem: "invalid_type"})
	case isUnknownField(err):
		g.s.writeError(w, codeValidationFailed, "The request has unknown members.", true,
			fieldProblem{Field: "/" + jsonPointer(unknownFieldName(err)), Problem: "unknown_member"})
	default:
		g.s.writeError(w, codeInvalidRequest, "The body is not a valid JSON object.", true)
	}
	return false
}

func (g *guard) ReadNodeLogs(w http.ResponseWriter, r *http.Request, params nodeapi.ReadNodeLogsParams) {
	if g.admit(w, r, controller, noBody, nil) {
		g.next.ReadNodeLogs(w, r, params)
	}
}

func (g *guard) ListNodeOutputs(w http.ResponseWriter, r *http.Request) {
	if g.admit(w, r, controller, noBody, nil) {
		g.next.ListNodeOutputs(w, r)
	}
}

func (g *guard) SelectNodeOutput(w http.ResponseWriter, r *http.Request) {
	if g.admit(w, r, controller, requiredBody, func() any { return new(nodeapi.SelectNodeOutputJSONRequestBody) }) &&
		g.requireMembers(w, r, "outputId") {
		g.next.SelectNodeOutput(w, r)
	}
}

func (g *guard) PrepareNodeSession(w http.ResponseWriter, r *http.Request) {
	// The members are decoded loosely here, so prepareProblems can name every
	// invalid field as validation_failed.
	if g.admit(w, r, controller, requiredBody, func() any { return new(prepareBody) }) && g.checkFields(w, r, prepareProblems) {
		g.next.PrepareNodeSession(w, r)
	}
}

func (g *guard) TestNodeMediaPath(w http.ResponseWriter, r *http.Request) {
	// Decoded loosely, as for prepareNodeSession.
	if g.admit(w, r, controller, requiredBody, func() any { return new(mediaPathBody) }) &&
		g.checkFields(w, r, mediaPathProblems) {
		g.next.TestNodeMediaPath(w, r)
	}
}

func (g *guard) AnswerBluetoothPairing(w http.ResponseWriter, r *http.Request, sessionID nodeapi.SessionId, attemptID common.Id) {
	// The binding is decoded loosely here, as for setNodeVolume.
	if g.admit(w, r, controllerSession, requiredBody, func() any { return new(answerBody) }) &&
		g.requireMembers(w, r, "accept", "session") && g.checkBinding(w, r) {
		g.next.AnswerBluetoothPairing(w, r, sessionID, attemptID)
	}
}

func (g *guard) ControlBluetoothPlayback(w http.ResponseWriter, r *http.Request, sessionID nodeapi.SessionId) {
	// Decoded loosely, so controlProblems can name every invalid field.
	if g.admit(w, r, controllerSession, requiredBody, func() any { return new(controlBody) }) &&
		g.checkFields(w, r, controlProblems) {
		g.next.ControlBluetoothPlayback(w, r, sessionID)
	}
}

func (g *guard) StopNodeSession(w http.ResponseWriter, r *http.Request, sessionID nodeapi.SessionId) {
	if g.admit(w, r, controller, optionalBody, func() any { return new(nodeapi.StopNodeSessionJSONRequestBody) }) &&
		g.checkStop(w, r) {
		g.next.StopNodeSession(w, r, sessionID)
	}
}

func (g *guard) GetNodeStatus(w http.ResponseWriter, r *http.Request) {
	if g.admit(w, r, controllerAny, noBody, nil) {
		g.next.GetNodeStatus(w, r)
	}
}

func (g *guard) GetNodeVolume(w http.ResponseWriter, r *http.Request) {
	if g.admit(w, r, controller, noBody, nil) {
		g.next.GetNodeVolume(w, r)
	}
}

func (g *guard) SetNodeVolume(w http.ResponseWriter, r *http.Request) {
	// The binding is decoded loosely here, so checkBinding can name a bad
	// UUID or incarnation as validation_failed instead of invalid_request.
	if g.admit(w, r, controller, requiredBody, func() any { return new(volumeBody) }) &&
		g.requireMembers(w, r, "volume") && g.checkBinding(w, r) {
		g.next.SetNodeVolume(w, r)
	}
}

// handlers implements the operations behind the guard.
type handlers struct {
	s *Server
}

var _ nodeapi.StrictServerInterface = (*handlers)(nil)

// GetNodeStatus answers from the node's state, settings and local session:
// the volume is the session level while a session is held, else the saved
// volume (FR-AUDIO-009).
func (h *handlers) GetNodeStatus(_ context.Context, _ nodeapi.GetNodeStatusRequestObject) (nodeapi.GetNodeStatusResponseObject, error) {
	st := h.s.opts.Status()
	cur := h.s.opts.Settings.Get()
	sel := cur.SelectedOutputID
	sess := h.sessionStatus()
	out := nodeapi.GetNodeStatus200JSONResponse{
		Paired:           st.Paired,
		Volume:           sess.Volume,
		SelectedOutputId: &sel,
		LocalSession:     sess.Local,
	}
	if st.SpeakerID != "" {
		id, err := parseID(st.SpeakerID)
		if err != nil {
			h.s.log.Warn("node api: stored speaker ID is not a UUID; reported as null")
		} else {
			out.SpeakerId = &id
		}
	}
	if v := h.s.opts.AgentVersion; v != "" {
		if len(v) > maxAgentVersion {
			v = v[:maxAgentVersion]
		}
		out.AgentVersion = &v
	}
	return out, nil
}

// readNodeLogs' limit parameter (node-api.yaml).
const (
	defaultLogLimit = 200
	maxLogLimit     = 1000
)

// logLine is one element of the readNodeLogs answer.
type logLine = struct {
	Level    common.LogLevel  `json:"level"`
	LoggedAt common.Timestamp `json:"loggedAt"`
	Text     string           `json:"text"`
}

// ReadNodeLogs serves the newest limit lines of the in-memory ring, newest
// last (FR-SEC-003, NFR-OPS-002, ADR 0075 point 5).
func (h *handlers) ReadNodeLogs(_ context.Context, req nodeapi.ReadNodeLogsRequestObject) (nodeapi.ReadNodeLogsResponseObject, error) {
	limit := defaultLogLimit
	if p := req.Params.Limit; p != nil {
		if *p < 1 || *p > maxLogLimit {
			return nil, &handlerError{code: codeValidationFailed, msg: "The limit must be 1 to 1000.",
				fields: []fieldProblem{{Field: "limit", Problem: "out_of_range"}}}
		}
		limit = *p
	}
	id, err := parseID(h.s.opts.Status().SpeakerID)
	if err != nil {
		return nil, errors.New("the paired node's speaker ID is not a UUID")
	}
	out := nodeapi.ReadNodeLogs200JSONResponse{SpeakerId: id, Lines: []logLine{}}
	if h.s.opts.Logs != nil {
		for _, l := range h.s.opts.Logs.Recent(limit) {
			out.Lines = append(out.Lines, logLine{Level: l.Level, LoggedAt: l.LoggedAt, Text: l.Text})
		}
	}
	return out, nil
}

// outputEntry is one element of NodeOutputs.Outputs.
type outputEntry = struct {
	Id    nodeapi.OutputId `json:"id"` //nolint:revive // must match the generated struct
	Label string           `json:"label"`
}

// outputs lists the current outputs with the stored selection, which is
// reported even when that output is not listed (ADR 0075 point 3).
func (h *handlers) outputs() (nodeapi.NodeOutputs, error) {
	res := nodeapi.NodeOutputs{Outputs: []outputEntry{}}
	if h.s.opts.Outputs != nil {
		list, err := outputs.List(h.s.opts.Outputs)
		if err != nil {
			return res, err
		}
		for _, o := range list {
			res.Outputs = append(res.Outputs, outputEntry{Id: o.ID, Label: o.Label})
		}
	}
	sel := h.s.opts.Settings.Get().SelectedOutputID
	res.SelectedOutputId = &sel
	return res, nil
}

func (h *handlers) ListNodeOutputs(context.Context, nodeapi.ListNodeOutputsRequestObject) (nodeapi.ListNodeOutputsResponseObject, error) {
	res, err := h.outputs()
	if err != nil {
		return nil, err
	}
	return nodeapi.ListNodeOutputs200JSONResponse(res), nil
}

// holdsSession reports whether the node holds a local session.
func (h *handlers) holdsSession() bool {
	return h.s.opts.Sessions != nil && h.s.opts.Sessions.Holds()
}

// sessionStatus is the applied volume and the local session; without
// Sessions the node is idle at its saved volume.
func (h *handlers) sessionStatus() session.Status {
	if h.s.opts.Sessions == nil {
		return session.Status{Volume: h.s.opts.Settings.Get().Volume}
	}
	return h.s.opts.Sessions.Status()
}

// SelectNodeOutput stores the selection while idle (FR-PLAY-008).
func (h *handlers) SelectNodeOutput(_ context.Context, req nodeapi.SelectNodeOutputRequestObject) (nodeapi.SelectNodeOutputResponseObject, error) {
	id := req.Body.OutputId
	if !outputIDPattern.MatchString(id) {
		return nil, &handlerError{code: codeValidationFailed, msg: "The output ID is not valid.",
			fields: []fieldProblem{{Field: "/outputId", Problem: "invalid_format"}}}
	}
	if h.holdsSession() {
		return nil, &handlerError{code: codeSpeakerNotIdle, msg: "The node holds a local session; the output stays unchanged."}
	}
	res, err := h.outputs()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(res.Outputs, func(o outputEntry) bool { return o.Id == id }) {
		return nil, &handlerError{code: codeOutputUnknown, msg: "The node does not offer this output."}
	}
	if err := h.s.opts.Settings.SetOutput(id); err != nil {
		return nil, err
	}
	res.SelectedOutputId = &id
	return nodeapi.SelectNodeOutput200JSONResponse(res), nil
}

// GetNodeVolume reports the applied level, the same value as getNodeStatus.
func (h *handlers) GetNodeVolume(context.Context, nodeapi.GetNodeVolumeRequestObject) (nodeapi.GetNodeVolumeResponseObject, error) {
	return nodeapi.GetNodeVolume200JSONResponse{Volume: h.sessionStatus().Volume}, nil
}

// SetNodeVolume applies the binding rules of node-api.yaml: idle, no binding
// stores the saved volume (FR-AUDIO-005) and a binding is session_not_active;
// in a session, no binding is speaker_not_idle and a matching binding sets
// the session level, leaving the saved volume unchanged (FR-AUDIO-009). The
// media client's volume is set by the server on the media server (D-184).
func (h *handlers) SetNodeVolume(_ context.Context, req nodeapi.SetNodeVolumeRequestObject) (nodeapi.SetNodeVolumeResponseObject, error) {
	v := req.Body.Volume
	if v < common.RulePercentMinimum || v > common.RulePercentMaximum {
		return nil, &handlerError{code: codeValidationFailed, msg: "The volume must be 0 to 100.",
			fields: []fieldProblem{{Field: "/volume", Problem: "out_of_range"}}}
	}
	if h.s.opts.Sessions == nil {
		if req.Body.Session != nil {
			return nil, &handlerError{code: codeSessionNotActive, msg: "The node holds no local session."}
		}
		if err := h.s.opts.Settings.SetVolume(v); err != nil {
			return nil, err
		}
		return nodeapi.SetNodeVolume200JSONResponse{Volume: v}, nil
	}
	applied, err := h.s.opts.Sessions.SetVolume(req.Body.Session, v)
	if err != nil {
		return nil, sessionError(err)
	}
	return nodeapi.SetNodeVolume200JSONResponse{Volume: applied}, nil
}
