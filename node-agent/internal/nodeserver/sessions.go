package nodeserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

// prepareBody is prepareNodeSession's body with every member left raw; its
// members are those of nodeapi.PrepareSessionRequest, so unknown ones are
// still rejected while decoding.
type prepareBody struct {
	Session    json.RawMessage `json:"session"`
	Role       json.RawMessage `json:"role"`
	SourceKind json.RawMessage `json:"sourceKind"`
	OutputID   json.RawMessage `json:"outputId"`
	Volume     json.RawMessage `json:"volume"`
	Transport  json.RawMessage `json:"transport"`
	Capture    json.RawMessage `json:"capture"`
}

var (
	// hostPattern is node-api.yaml SessionTransport.host with its length
	// bounds, widened by ':' (see mediaServerProblems).
	hostPattern = regexp.MustCompile(fmt.Sprintf(`^[A-Za-z0-9.:-]{%d,%d}$`,
		nodeapi.RuleSessionTransportHostMinLength, nodeapi.RuleSessionTransportHostMaxLength))
	mediaClientIDPattern = nodeapi.RuleSessionTransportMediaClientId
)

// checkFields validates the body's members with problemsOf and answers 400
// validation_failed naming every field at fault (IR-AUDIO-002).
func (g *guard) checkFields(w http.ResponseWriter, r *http.Request, problemsOf func(map[string]json.RawMessage) []fieldProblem) bool {
	problems := problemsOf(peekMembers(r))
	if len(problems) == 0 {
		return true
	}
	g.s.writeError(w, codeValidationFailed, "The request has missing or invalid fields.", true, problems...)
	return false
}

// prepareProblems checks a prepare request against the contract's schema and
// lists the problems in pointer order, then code (BUG-025). A transport
// session that differs from the request's session is /transport/session
// session_mismatch.
func prepareProblems(m map[string]json.RawMessage) []fieldProblem {
	return sortProblems(collectPrepareProblems(m))
}

func collectPrepareProblems(m map[string]json.RawMessage) []fieldProblem {
	var ps []fieldProblem
	sessRaw, sessOK := m["session"]
	sessValid := false
	if !sessOK {
		ps = append(ps, fieldProblem{Field: "/session", Problem: "required"})
	} else if bp := bindingProblems(sessRaw, "/session"); len(bp) > 0 {
		ps = append(ps, bp...)
	} else {
		sessValid = true
	}
	ps = append(ps, enumProblems(m, "role", "", nodeapi.RuleSessionRoleEnum...)...)
	ps = append(ps, enumProblems(m, "sourceKind", "", nodeapi.RulePrepareSessionRequestSourceKindEnum...)...)
	ps = append(ps, patternProblems(m, "outputId", "", outputIDPattern)...)
	if v, ok := m["volume"]; !ok {
		ps = append(ps, fieldProblem{Field: "/volume", Problem: "required"})
	} else {
		ps = append(ps, intProblems(v, "/volume", common.RulePercentMinimum, common.RulePercentMaximum)...)
	}
	ps = append(ps, captureProblems(m)...)
	raw, ok := m["transport"]
	if !ok {
		return append(ps, fieldProblem{Field: "/transport", Problem: "required"})
	}
	var t map[string]json.RawMessage
	if json.Unmarshal(raw, &t) != nil || t == nil {
		return append(ps, fieldProblem{Field: "/transport", Problem: "invalid_type"})
	}
	const pre = "/transport"
	ps = append(ps, unknownMembers(t, pre, "engine", "engineVersion", "host", "port", "mediaClientId", "session")...)
	ps = append(ps, enumProblems(t, "engine", pre, nodeapi.RuleSessionTransportEngineEnum...)...)
	ps = append(ps, enumProblems(t, "engineVersion", pre, nodeapi.RuleSessionTransportEngineVersionEnum...)...)
	ps = append(ps, mediaServerProblems(t, pre)...)
	if v, ok := t["session"]; !ok {
		ps = append(ps, fieldProblem{Field: pre + "/session", Problem: "required"})
	} else if bp := bindingProblems(v, pre+"/session"); len(bp) > 0 {
		ps = append(ps, bp...)
	} else if sessValid && !sameBinding(sessRaw, v) {
		ps = append(ps, fieldProblem{Field: pre + "/session", Problem: "session_mismatch"})
	}
	return ps
}

// mediaServerProblems checks the host, port and mediaClientId members of a
// SessionTransport or a MediaPathTestRequest at pre. A host the media client
// cannot take (an IPv6 address, media.ValidHost) is unsupported_host, so
// nothing is prepared that cannot start; node-api 1.3.0 leaves ':' out of the
// host pattern for this reason (D-216), and hostPattern keeps it so an IPv6
// address still gets the specific problem.
func mediaServerProblems(m map[string]json.RawMessage, pre string) []fieldProblem {
	ps := patternProblems(m, "host", pre, hostPattern)
	if len(ps) == 0 {
		var host string
		_ = json.Unmarshal(m["host"], &host)
		if !media.ValidHost(host) {
			ps = append(ps, fieldProblem{Field: pre + "/host", Problem: "unsupported_host"})
		}
	}
	if v, ok := m["port"]; !ok {
		ps = append(ps, fieldProblem{Field: pre + "/port", Problem: "required"})
	} else {
		ps = append(ps, intProblems(v, pre+"/port", nodeapi.RuleSessionTransportPortMinimum, nodeapi.RuleSessionTransportPortMaximum)...)
	}
	return append(ps, patternProblems(m, "mediaClientId", pre, mediaClientIDPattern)...)
}

// captureProblems checks the capture member (node-api.yaml CaptureSettings): required for role capture, not allowed for role output,
// and its fields within their bounds. With an invalid role it checks only
// the member's own fields.
func captureProblems(m map[string]json.RawMessage) []fieldProblem {
	const pre = "/capture"
	var role string
	_ = json.Unmarshal(m["role"], &role)
	raw, ok := m["capture"]
	switch {
	case !ok && role == string(nodeapi.Capture):
		return []fieldProblem{{Field: pre, Problem: "required"}}
	case !ok:
		return nil
	case role == string(nodeapi.Output):
		return []fieldProblem{{Field: pre, Problem: "not_allowed"}}
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(raw, &c) != nil || c == nil {
		return []fieldProblem{{Field: pre, Problem: "invalid_type"}}
	}
	ps := unknownMembers(c, pre, "sourceWaitMs", "reconnectGraceMs", "deviceName", "phones")
	for _, r := range []struct {
		k      string
		lo, hi int64
	}{
		{"sourceWaitMs", nodeapi.RuleCaptureSettingsSourceWaitMsMinimum, nodeapi.RuleCaptureSettingsSourceWaitMsMaximum},
		{"reconnectGraceMs", nodeapi.RuleCaptureSettingsReconnectGraceMsMinimum, nodeapi.RuleCaptureSettingsReconnectGraceMsMaximum},
	} {
		if v, ok := c[r.k]; !ok {
			ps = append(ps, fieldProblem{Field: pre + "/" + r.k, Problem: "required"})
		} else {
			ps = append(ps, intProblems(v, pre+"/"+r.k, r.lo, r.hi)...)
		}
	}
	name, nps := stringMember(c, "deviceName", pre)
	switch n := utf8.RuneCountInString(name); {
	case nps != nil:
		ps = append(ps, nps...)
	case n < nodeapi.RuleCaptureSettingsDeviceNameMinLength || n > nodeapi.RuleCaptureSettingsDeviceNameMaxLength:
		ps = append(ps, fieldProblem{Field: pre + "/deviceName", Problem: "out_of_range"})
	}
	if v, ok := c["phones"]; ok {
		ps = append(ps, phonesProblems(v, pre+"/phones")...)
	}
	return ps
}

// phonesProblems checks the remembered phones at pre (CaptureSettings.phones,
// FR-AUDIO-024).
func phonesProblems(raw json.RawMessage, pre string) []fieldProblem {
	var p map[string]json.RawMessage
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return []fieldProblem{{Field: pre, Problem: "invalid_type"}}
	}
	ps := unknownMembers(p, pre, "known", "starter")
	ps = append(ps, idListProblems(p, "known", pre, nodeapi.RuleCaptureSettingsPhonesKnownMaxItems)...)
	return append(ps, idListProblems(p, "starter", pre, nodeapi.RuleCaptureSettingsPhonesStarterMaxItems)...)
}

// idListProblems checks the required member m[key], a list of at most limit
// IDs.
func idListProblems(m map[string]json.RawMessage, key, pre string, limit int) []fieldProblem {
	raw, ok := m[key]
	at := pre + "/" + key
	if !ok {
		return []fieldProblem{{Field: at, Problem: "required"}}
	}
	var ids []json.RawMessage
	if json.Unmarshal(raw, &ids) != nil || ids == nil {
		return []fieldProblem{{Field: at, Problem: "invalid_type"}}
	}
	if len(ids) > limit {
		return []fieldProblem{{Field: at, Problem: "out_of_range"}}
	}
	var ps []fieldProblem
	for i, v := range ids {
		var s string
		switch {
		case json.Unmarshal(v, &s) != nil || string(v) == "null":
			ps = append(ps, fieldProblem{Field: fmt.Sprintf("%s/%d", at, i), Problem: "invalid_type"})
		case !uuidPattern.MatchString(s):
			ps = append(ps, fieldProblem{Field: fmt.Sprintf("%s/%d", at, i), Problem: "invalid_format"})
		}
	}
	return ps
}

// phonesOf are the remembered phones of a prepare, nil when it names none.
func phonesOf(c *nodeapi.CaptureSettings) *bluetooth.Phones {
	if c.Phones == nil {
		return nil
	}
	ids := func(in []common.Id) []bluetooth.PhoneID {
		out := make([]bluetooth.PhoneID, len(in))
		for i, id := range in {
			out[i] = bluetooth.PhoneID(id)
		}
		return out
	}
	return &bluetooth.Phones{Known: ids(c.Phones.Known), Starter: ids(c.Phones.Starter)}
}

// sameBinding compares two valid SessionBinding values.
func sameBinding(a, b json.RawMessage) bool {
	var x, y struct {
		SessionID   string `json:"sessionId"`
		RuntimeID   string `json:"runtimeId"`
		Incarnation int64  `json:"incarnation"`
	}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return bytes.EqualFold([]byte(x.SessionID), []byte(y.SessionID)) &&
		bytes.EqualFold([]byte(x.RuntimeID), []byte(y.RuntimeID)) && x.Incarnation == y.Incarnation
}

// stringMember reads m[key] as a string; it returns the problems of a
// missing or non-string member at pre/key.
func stringMember(m map[string]json.RawMessage, key, pre string) (string, []fieldProblem) {
	raw, ok := m[key]
	if !ok {
		return "", []fieldProblem{{Field: pre + "/" + key, Problem: "required"}}
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || string(bytes.TrimSpace(raw)) == "null" {
		return "", []fieldProblem{{Field: pre + "/" + key, Problem: "invalid_type"}}
	}
	return s, nil
}

func enumProblems(m map[string]json.RawMessage, key, pre string, allowed ...string) []fieldProblem {
	s, ps := stringMember(m, key, pre)
	if ps != nil {
		return ps
	}
	if !slices.Contains(allowed, s) {
		return []fieldProblem{{Field: pre + "/" + key, Problem: "invalid_value"}}
	}
	return nil
}

func patternProblems(m map[string]json.RawMessage, key, pre string, re *regexp.Regexp) []fieldProblem {
	s, ps := stringMember(m, key, pre)
	if ps != nil {
		return ps
	}
	if !re.MatchString(s) {
		return []fieldProblem{{Field: pre + "/" + key, Problem: "invalid_format"}}
	}
	return nil
}

// controlProblems checks a controlBluetoothPlayback body against the
// contract's schema, in pointer order.
func controlProblems(m map[string]json.RawMessage) []fieldProblem {
	ps := enumProblems(m, "action", "", nodeapi.RuleBluetoothControlEnum...)
	if raw, ok := m["session"]; ok {
		ps = append(ps, bindingProblems(raw, "/session")...)
	} else {
		ps = append(ps, fieldProblem{Field: "/session", Problem: "required"})
	}
	return sortProblems(ps)
}

// ControlBluetoothPlayback passes one command to the phone of the capture
// session (FR-AUDIO-023, ADR 0125) and answers once the phone confirmed it,
// previous once it was sent. An output session is 404 not_found.
func (h *handlers) ControlBluetoothPlayback(ctx context.Context, req nodeapi.ControlBluetoothPlaybackRequestObject) (nodeapi.ControlBluetoothPlaybackResponseObject, error) {
	if h.s.opts.Sessions == nil {
		return nil, errNotAvailable
	}
	b := req.Body
	if err := h.s.opts.Sessions.ControlPlayback(ctx, req.SessionId, b.Session, b.Action); err != nil {
		return nil, sessionError(err)
	}
	return nodeapi.ControlBluetoothPlayback200JSONResponse{Action: b.Action}, nil
}

// checkStop refuses a null idleVolume, which decodes like an absent one.
func (g *guard) checkStop(w http.ResponseWriter, r *http.Request) bool {
	if v, ok := peekMembers(r)["idleVolume"]; ok && string(bytes.TrimSpace(v)) == "null" {
		g.s.writeError(w, codeValidationFailed, "The request has invalid fields.", true,
			fieldProblem{Field: "/idleVolume", Problem: "invalid_type"})
		return false
	}
	return true
}

// sessionError maps the session package's refusals to the contract codes.
func sessionError(err error) error {
	switch {
	case errors.Is(err, session.ErrSpeakerBusy):
		return &handlerError{code: codeSpeakerBusy, msg: "The node holds another session, or the last cleanup failed."}
	case errors.Is(err, session.ErrStaleIncarnation):
		return &handlerError{code: codeStaleIncarnation, msg: "The incarnation is older than the node's."}
	case errors.Is(err, session.ErrSessionNotActive):
		return &handlerError{code: codeSessionNotActive, msg: "The binding names no session the node holds."}
	case errors.Is(err, session.ErrSpeakerNotIdle):
		return &handlerError{code: codeSpeakerNotIdle, msg: "The node holds a local session; the request needs its binding."}
	case errors.Is(err, session.ErrCleanupFailed):
		return &handlerError{code: codeCleanupFailed, msg: "The media client or the Bluetooth controller could not be ended; the output stays muted."}
	case errors.Is(err, session.ErrCaptureUnsupported):
		return &handlerError{code: codeRoleUnsupported, msg: "The node has no Bluetooth adapter; only the output role is supported."}
	case errors.Is(err, session.ErrNotCapture):
		return &handlerError{code: codeNotFound, msg: "The bound session is not a capture session."}
	case errors.Is(err, session.ErrAttemptUnknown):
		return &handlerError{code: codeNotFound, msg: "The node never reported this pairing attempt."}
	case errors.Is(err, session.ErrAttemptOver):
		return &handlerError{code: codePairingAttemptExpired, msg: "The pairing attempt is over; the phone has to ask again."}
	case errors.Is(err, session.ErrControlUnavailable):
		return &handlerError{code: codeControlUnavailable, msg: "The phone is not connected or offers no player."}
	case errors.Is(err, session.ErrPhoneNoResponse):
		return &handlerError{code: codePhoneNoResponse, msg: "The phone did not confirm the command within 3 seconds."}
	}
	return err
}

// AnswerBluetoothPairing relays the starter's answer to a pairing attempt
// the capture node reported (FR-AUDIO-002, ADR 0077). The body's binding
// must be the node's local session and name the path's session (409
// session_not_active, 409 stale_incarnation); an output session or an
// attempt the session never reported is 404 not_found; an attempt that is
// over is 409 pairing_attempt_expired. accepted only means the node
// confirmed the comparison: the outcome follows as bluetooth_pairing_ended.
func (h *handlers) AnswerBluetoothPairing(_ context.Context, req nodeapi.AnswerBluetoothPairingRequestObject) (nodeapi.AnswerBluetoothPairingResponseObject, error) {
	if h.s.opts.Sessions == nil {
		return nil, errNotAvailable
	}
	b := req.Body
	if err := h.s.opts.Sessions.AnswerPairing(req.SessionId, b.Session, req.AttemptId, b.Accept); err != nil {
		return nil, sessionError(err)
	}
	result := nodeapi.Declined
	if b.Accept {
		result = nodeapi.Accepted
	}
	return nodeapi.AnswerBluetoothPairing200JSONResponse{AttemptId: req.AttemptId, Result: result}, nil
}

// PrepareNodeSession checks, after the schema (prepareProblems), the role, the
// output and the installed media client, and then holds the session muted
// until authority is granted (NFR-AUDIO-006, NFR-PLAY-001).
//
// The output is the request's outputId. It must be listed now; an unlisted
// ID that is the node's selected output is output_unavailable (its device
// is missing, ADR 0075 point 3), any other unlisted ID output_unknown. The
// stored selection is not changed.
//
// A request for the session the node already holds (same sessionId and
// runtimeId) skips the output and media client checks and gets the held
// session's answer, so the server's re-sent prepare gets the same answer
// even when the output or the client has changed since (node-api.yaml,
// "A repeated request with the same binding returns the same answer").
func (h *handlers) PrepareNodeSession(ctx context.Context, req nodeapi.PrepareNodeSessionRequestObject) (nodeapi.PrepareNodeSessionResponseObject, error) {
	if h.s.opts.Sessions == nil || h.s.opts.CheckMediaClient == nil {
		return nil, errNotAvailable
	}
	b := req.Body
	if b.Role != nodeapi.Output && (b.Role != nodeapi.Capture || !h.s.opts.Sessions.CaptureSupported()) {
		return nil, &handlerError{code: codeRoleUnsupported, msg: "The node has no Bluetooth adapter; only the output role is supported."}
	}
	sreq := session.Request{
		Session: b.Session, Role: b.Role, Volume: b.Volume,
		Media: session.MediaParams{
			Host: b.Transport.Host, Port: b.Transport.Port,
			MediaClientID: b.Transport.MediaClientId, OutputID: b.OutputId,
		},
	}
	if b.Role == nodeapi.Capture && b.Capture != nil {
		// A capture node outputs too (FR-PLAY-004): the output and media
		// client checks below apply to it as well.
		sreq.Capture = &session.CaptureParams{
			SourceWait:     time.Duration(b.Capture.SourceWaitMs) * time.Millisecond,
			ReconnectGrace: time.Duration(b.Capture.ReconnectGraceMs) * time.Millisecond,
			DeviceName:     b.Capture.DeviceName,
			Phones:         phonesOf(b.Capture),
		}
	}
	if ls, held, err := h.s.opts.Sessions.Repeat(sreq); held {
		if err != nil {
			return nil, sessionError(err)
		}
		return nodeapi.PrepareNodeSession200JSONResponse(ls), nil
	}
	list, err := h.outputs()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(list.Outputs, func(o outputEntry) bool { return o.Id == b.OutputId }) {
		if b.OutputId == h.s.opts.Settings.Get().SelectedOutputID {
			return nil, &handlerError{code: codeOutputUnavailable, msg: "The selected output's device is missing."}
		}
		return nil, &handlerError{code: codeOutputUnknown, msg: "The node does not offer this output."}
	}
	if err := h.s.opts.CheckMediaClient(ctx); err != nil {
		h.s.log.Warn("node api: media client check failed", "err", err)
		return nil, &handlerError{code: codeMediaClientVersion, msg: "The installed media client is not release " + string(b.Transport.EngineVersion) + "."}
	}
	ls, err := h.s.opts.Sessions.Prepare(sreq)
	if err != nil {
		return nil, sessionError(err)
	}
	return nodeapi.PrepareNodeSession200JSONResponse(ls), nil
}

// StopNodeSession clears the session with this ID, any incarnation, and
// then applies idleVolume (FR-PLAY-002, FR-AUDIO-008, FR-AUDIO-009). A node
// that holds no such session answers cleared. A client that cannot be ended
// is 500 cleanup_failed, the session stays held and muted.
func (h *handlers) StopNodeSession(_ context.Context, req nodeapi.StopNodeSessionRequestObject) (nodeapi.StopNodeSessionResponseObject, error) {
	if h.s.opts.Sessions == nil {
		return nil, errNotAvailable
	}
	var idle *int
	if req.Body != nil && req.Body.IdleVolume != nil {
		v := *req.Body.IdleVolume
		if v < common.RulePercentMinimum || v > common.RulePercentMaximum {
			return nil, &handlerError{code: codeValidationFailed, msg: "The idle volume must be 0 to 100.",
				fields: []fieldProblem{{Field: "/idleVolume", Problem: "out_of_range"}}}
		}
		idle = &v
	}
	if err := h.s.opts.Sessions.Stop(req.SessionId, idle); err != nil {
		return nil, sessionError(err)
	}
	return nodeapi.StopNodeSession200JSONResponse{SessionId: req.SessionId, Result: nodeapi.Cleared}, nil
}
