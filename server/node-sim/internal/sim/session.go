package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The local session of a simulated node and the Node API session operations
// (node-api.yaml prepareNodeSession, stopNodeSession; A5.1). A session stays
// muted in `prepared` until the authority loop (authority.go, A5.2) gets a grant.

// localSession is the one session a node holds. All fields are guarded by Node.mu.
type localSession struct {
	sessionID   string
	runtimeID   string
	incarnation int64 // the highest seen for this session
	role        string
	sourceKind  string
	state       string // simclient.Session* states
	muted       bool
	// authorityDeadline is empty until authority is granted (A5.2).
	authorityDeadline time.Time
	// grantBy clears a session never granted: prepare plus the hard bound.
	grantBy   time.Time
	preVolume int // the saved volume restored when the session ends
	// prepOutput and prepVolume are the settings of the prepare request, to
	// tell an idempotent repeat from a conflicting one.
	prepOutput string
	prepVolume int
	// transport is the validated session transport of the prepare request.
	transport simclient.SessionTransport
	// pairing is the Bluetooth attempt the node emitted (A5.2).
	pairing *simclient.PairingAttempt
	// attempts holds every attempt the node reported for this session, by ID:
	// a known one that is over answers 409, an unknown one 404.
	attempts map[string]*simclient.PairingAttempt
	// playback is the simulated phone's state and controls (phone.go), nil
	// until the test sent bluetooth_playback_changed; trackID is the last
	// trackId the node sent, the default of "Upload cover".
	playback *simclient.Playback
	trackID  string
	// asked is when the phone was asked for a state ("paused", "playing")
	// that it has not reported since.
	asked map[string]time.Time
	// done ends with the session, also when its cleanup failed: a control
	// that waits for the phone answers then.
	done context.Context
	end  context.CancelFunc
	// capture is the validated capture object of the prepare request (capture role only).
	capture *simclient.CaptureSettings
	// cancelAuth ends the authority loop of this session.
	cancelAuth context.CancelFunc
	// The output fault episode (receiver.go): outputDown while the media
	// client is gone until restartAt; faulted from output_fault until
	// output_recovered, which follows a run that lasts until stableAt.
	outputDown bool
	faulted    bool
	backoff    time.Duration
	restartAt  time.Time
	stableAt   time.Time
}

func (s *localSession) snapshot() *simclient.LocalSession {
	var pa *simclient.PairingAttempt
	if s.pairing != nil {
		c := *s.pairing
		pa = &c
	}
	return &simclient.LocalSession{
		Playback:          clonePlayback(s.playback),
		TrackID:           s.trackID,
		PendingPairing:    pa,
		SessionID:         s.sessionID,
		RuntimeID:         s.runtimeID,
		Incarnation:       s.incarnation,
		Role:              s.role,
		SourceKind:        s.sourceKind,
		State:             s.state,
		Muted:             s.muted,
		AuthorityDeadline: s.authorityDeadline,
		Transport:         s.transport,
		Capture:           cloneCapture(s.capture),
	}
}

// clearSessionLocked drops the local session and restores the saved volume.
func (n *Node) clearSessionLocked() {
	if n.sess != nil {
		if n.sess.cancelAuth != nil {
			n.sess.cancelAuth()
		}
		n.sess.end()
		n.endUploadLocked(simclient.UploadSessionCleared)
		n.lastCleared = &binding{n.sess.sessionID, n.sess.runtimeID, n.sess.incarnation}
		n.volume = n.sess.preVolume
		n.sess = nil
		n.syncReceiverLocked()
	}
}

// ---- call journal: the session binding of received calls ----

type noteKey struct{}

// callNote lets an operation tell the journal which session binding the call carried.
type callNote struct{ session *simclient.SessionRef }

func withNote(r *http.Request) (*http.Request, *callNote) {
	note := &callNote{}
	return r.WithContext(context.WithValue(r.Context(), noteKey{}, note)), note
}

func noteSession(r *http.Request, ref simclient.SessionRef) {
	if note, ok := r.Context().Value(noteKey{}).(*callNote); ok {
		note.session = &ref
	}
}

// ---- binding ----

type binding struct {
	sessionID, runtimeID string
	incarnation          int64
}

// parseBinding reads an already validated SessionBinding.
func parseBinding(raw json.RawMessage) binding {
	var b struct {
		SessionID   string `json:"sessionId"`
		RuntimeID   string `json:"runtimeId"`
		Incarnation int64  `json:"incarnation"`
	}
	_ = json.Unmarshal(raw, &b)
	return binding{b.SessionID, b.RuntimeID, b.Incarnation}
}

func (b binding) ref() simclient.SessionRef {
	inc := b.incarnation
	return simclient.SessionRef{SessionID: b.sessionID, RuntimeID: b.runtimeID, Incarnation: &inc}
}

// checkBindingLocked applies the session-binding rules to the held session
// and, when accepted, keeps the higher incarnation. The caller holds n.mu.
func (n *Node) checkBindingLocked(b binding) *apiError {
	if aerr := n.bindingProblemLocked(b); aerr != nil {
		return aerr
	}
	n.sess.incarnation = b.incarnation
	return nil
}

// bindingProblemLocked applies the session-binding rules without storing the
// incarnation: a refused call must change nothing. The caller holds n.mu.
func (n *Node) bindingProblemLocked(b binding) *apiError {
	s := n.sess
	if s == nil || s.sessionID != b.sessionID || s.runtimeID != b.runtimeID {
		return fail(errcode.SessionNotActive, "The node holds no such session.")
	}
	if b.incarnation < s.incarnation {
		cur := s.incarnation
		return &apiError{code: errcode.StaleIncarnation, msg: "The incarnation is older than the one the node has seen.", currentIncarnation: &cur}
	}
	return nil
}

// ---- operations ----

var (
	sourceKinds = nodeapi.RulePrepareSessionRequestSourceKindEnum
	roles       = nodeapi.RuleSessionRoleEnum
)

func enumField(obj map[string]json.RawMessage, key string, allowed []string) (string, []fieldProblem) {
	raw, ok := obj[key]
	if !ok {
		return "", []fieldProblem{{Field: "/" + key, Problem: "required"}}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || isNull(raw) {
		return "", []fieldProblem{{Field: "/" + key, Problem: "invalid_type"}}
	}
	for _, a := range allowed {
		if a == s {
			return s, nil
		}
	}
	return "", []fieldProblem{{Field: "/" + key, Problem: "invalid_value"}}
}

func (a *api) prepareSession(r *http.Request) (any, *apiError) {
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "session", "role", "sourceKind", "outputId", "volume", "transport", "capture")
	var b binding
	if raw, ok := obj["session"]; !ok {
		problems = append(problems, fieldProblem{Field: "/session", Problem: "required"})
	} else if p := checkBinding(raw, "/session"); len(p) > 0 {
		problems = append(problems, p...)
	} else {
		b = parseBinding(raw)
		noteSession(r, b.ref())
	}
	role, p := enumField(obj, "role", roles)
	problems = append(problems, p...)
	source, p := enumField(obj, "sourceKind", sourceKinds)
	problems = append(problems, p...)
	outputID, p := stringField(obj, "outputId", outputIDPattern)
	problems = append(problems, p...)
	var vol int64
	if raw, ok := obj["volume"]; !ok {
		problems = append(problems, fieldProblem{Field: "/volume", Problem: "required"})
	} else {
		vol, p = intValue(raw, "/volume", common.RulePercentMinimum, common.RulePercentMaximum)
		problems = append(problems, p...)
	}
	var tp simclient.SessionTransport
	if raw, ok := obj["transport"]; !ok {
		problems = append(problems, fieldProblem{Field: "/transport", Problem: "required"})
	} else {
		var p []fieldProblem
		tp, p = checkTransport(raw, b, problemsHaveField(problems, "/session"))
		problems = append(problems, p...)
	}
	capture, p := checkCapture(obj, role)
	problems = append(problems, p...)
	if len(problems) > 0 {
		return nil, invalid(problems)
	}

	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	// The media client release is checked after the schema and before the state rules.
	if v := n.mediaClientVersionLocked(); v != tp.EngineVersion {
		return nil, fail(errcode.MediaClientVersionMismatch, "The installed media client is release "+v+", not "+tp.EngineVersion+".")
	}
	known := false
	for _, o := range n.opts.Outputs {
		known = known || o.ID == outputID
	}
	if !known {
		return nil, fail(errcode.OutputUnknown, "The node does not offer this output.")
	}
	if role == simclient.RoleCapture && !n.opts.Bluetooth {
		return nil, fail(errcode.RoleUnsupported, "The node has no Bluetooth adapter.")
	}
	if s := n.sess; s != nil {
		if s.state == simclient.SessionCleanupFailed || s.sessionID != b.sessionID || s.runtimeID != b.runtimeID {
			return nil, fail(errcode.SpeakerBusy, "The node still holds another session or its cleanup failed.")
		}
		if aerr := n.bindingProblemLocked(b); aerr != nil { // a lower incarnation is stale
			return nil, aerr
		}
		// A repeat is idempotent only when it is the same request.
		if s.role != role || s.sourceKind != source || s.prepOutput != outputID || s.prepVolume != int(vol) || !sameEndpoint(s.transport, tp) || !sameCapture(s.capture, capture) {
			return nil, fail(errcode.SpeakerBusy, "The node holds this session prepared with other settings.")
		}
		s.incarnation = b.incarnation
		return localSessionBody(s), nil
	}
	// Queued events of an earlier hold of this session are obsolete (the agent, ADR 0078 point 4).
	if d := n.dropEventsLocked(b.sessionID); d > 0 {
		n.logLocked("info", fmt.Sprintf("session %s: %d queued events of the earlier hold dropped", b.sessionID, d))
	}
	n.sess = &localSession{
		sessionID: b.sessionID, runtimeID: b.runtimeID, incarnation: b.incarnation,
		role: role, sourceKind: source, state: simclient.SessionPrepared, muted: true,
		preVolume: n.volume, prepOutput: outputID, prepVolume: int(vol), transport: tp, capture: capture,
	}
	n.sess.done, n.sess.end = context.WithCancel(context.Background())
	n.selected = outputID
	n.volume = int(vol)
	n.startAuthorityLocked(n.sess)
	n.logLocked("info", fmt.Sprintf("session %s prepared as %s", b.sessionID, role))
	n.persistLocked() // the selected output; the saved volume stays preVolume
	return localSessionBody(n.sess), nil
}

// defaultMediaClientVersion is the release a node reports unless told otherwise.
const defaultMediaClientVersion = "0.31.0"

func (n *Node) mediaClientVersionLocked() string {
	if n.opts.MediaClientVersion != "" {
		return n.opts.MediaClientVersion
	}
	return defaultMediaClientVersion
}

// sameEndpoint compares the transport members that identify the endpoint;
// transport.session always equals the request's session.
func sameEndpoint(a, b simclient.SessionTransport) bool {
	return a.Engine == b.Engine && a.EngineVersion == b.EngineVersion && a.Host == b.Host &&
		a.Port == b.Port && a.MediaClientID == b.MediaClientID
}

func problemsHaveField(ps []fieldProblem, field string) bool {
	for _, p := range ps {
		if p.Field == field || strings.HasPrefix(p.Field, field+"/") {
			return true
		}
	}
	return false
}

var (
	// hostChars widens the contract's SessionTransport.host pattern by ":", as
	// the real node does (node-agent nodeserver.checkPrepare): an IPv6 address
	// is unsupported_host, not invalid_format (D-216).
	hostChars            = regexp.MustCompile(`^[A-Za-z0-9.:-]+$`)
	mediaClientIDPattern = nodeapi.RuleSessionTransportMediaClientId
)

// hostField reads SessionTransport.host with the real node's rule: the
// contract's length bounds and characters (":" admitted) or invalid_format,
// then the contract pattern and a first letter or digit (media.ValidHost:
// the host is passed to the media client and must not read as an option) or
// unsupported_host.
func hostField(obj map[string]json.RawMessage) (string, []fieldProblem) {
	h, p := stringField(obj, "host", hostChars)
	if len(p) > 0 {
		return "", p
	}
	if len(h) < nodeapi.RuleSessionTransportHostMinLength || len(h) > nodeapi.RuleSessionTransportHostMaxLength {
		return "", []fieldProblem{{Field: "/host", Problem: "invalid_format"}}
	}
	if !nodeapi.RuleSessionTransportHost.MatchString(h) || h[0] == '-' || h[0] == '.' {
		return "", []fieldProblem{{Field: "/host", Problem: "unsupported_host"}}
	}
	return h, nil
}

// portField is the media server's port.
func portField(obj map[string]json.RawMessage) (int, []fieldProblem) {
	raw, ok := obj["port"]
	if !ok {
		return 0, []fieldProblem{{Field: "/port", Problem: "required"}}
	}
	v, p := intValue(raw, "/port", nodeapi.RuleSessionTransportPortMinimum, nodeapi.RuleSessionTransportPortMaximum)
	return int(v), p
}

// checkTransport validates a SessionTransport (node-api.yaml) strictly. The
// request binding b is compared with transport.session when it was valid.
func checkTransport(raw json.RawMessage, b binding, requestBindingBad bool) (simclient.SessionTransport, []fieldProblem) {
	const pre = "/transport"
	var tp simclient.SessionTransport
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return tp, []fieldProblem{{Field: pre, Problem: "invalid_type"}}
	}
	problems := unknownMembers(obj, pre, "engine", "engineVersion", "host", "port", "mediaClientId", "session")
	sub := func(ps []fieldProblem) {
		for _, p := range ps {
			p.Field = pre + p.Field
			problems = append(problems, p)
		}
	}
	var p []fieldProblem
	tp.Engine, p = enumField(obj, "engine", nodeapi.RuleSessionTransportEngineEnum)
	sub(p)
	tp.EngineVersion, p = enumField(obj, "engineVersion", nodeapi.RuleSessionTransportEngineVersionEnum)
	sub(p)
	tp.Host, p = hostField(obj)
	sub(p)
	tp.Port, p = portField(obj)
	sub(p)
	tp.MediaClientID, p = stringField(obj, "mediaClientId", mediaClientIDPattern)
	sub(p)
	if rawSess, ok := obj["session"]; !ok {
		sub([]fieldProblem{{Field: "/session", Problem: "required"}})
	} else if bp := checkBinding(rawSess, pre+"/session"); len(bp) > 0 {
		problems = append(problems, bp...)
	} else if !requestBindingBad && parseBinding(rawSess) != b {
		problems = append(problems, fieldProblem{Field: pre + "/session", Problem: "session_mismatch"})
	}
	return tp, problems
}

func localSessionBody(s *localSession) map[string]any {
	return map[string]any{
		"session":              map[string]any{"sessionId": s.sessionID, "runtimeId": s.runtimeID, "incarnation": s.incarnation},
		"role":                 s.role,
		"state":                s.state,
		"authorityRemainingMs": nil,
	}
}

// readOptionalObject is readObject for a body that may be absent.
// An empty body is {} whatever the transfer encoding says about its length.
func readOptionalObject(r *http.Request) (map[string]json.RawMessage, *apiError) {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
		return map[string]json.RawMessage{}, nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return nil, fail(errcode.BodyTooLarge, "The body is over 64 KiB.")
	case err != nil:
		return nil, fail(errcode.InvalidRequest, "The body could not be read.")
	case len(raw) == 0:
		return map[string]json.RawMessage{}, nil
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return readObject(r)
}

func (a *api) stopSession(r *http.Request) (any, *apiError) {
	id := r.PathValue("sessionId")
	if !uuidPattern.MatchString(id) {
		return nil, malformedPath("sessionId")
	}
	noteSession(r, simclient.SessionRef{SessionID: id})
	obj, aerr := readOptionalObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "idleVolume")
	var idle int64 = -1
	if raw, ok := obj["idleVolume"]; ok {
		var p []fieldProblem
		idle, p = intValue(raw, "/idleVolume", common.RulePercentMinimum, common.RulePercentMaximum)
		problems = append(problems, p...)
	}
	if len(problems) > 0 {
		return nil, invalid(problems)
	}
	cleared := map[string]any{"sessionId": id, "result": "cleared"}
	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sess == nil || n.sess.sessionID != id {
		return cleared, nil // idempotent: nothing held under this ID
	}
	// cleanup_fails applies only when the node holds the session it is stopping.
	if f, ok := n.faults["stopNodeSession"]; ok && f.Kind == simclient.FaultCleanupFails {
		if !f.Sticky {
			delete(n.faults, "stopNodeSession")
		}
		n.sess.state, n.sess.muted = simclient.SessionCleanupFailed, true
		n.sess.authorityDeadline = time.Time{}
		if n.sess.cancelAuth != nil {
			n.sess.cancelAuth()
		}
		n.sess.end()
		n.syncReceiverLocked()
		n.logLocked("error", "session "+id+" cleanup failed")
		return nil, &apiError{code: errcode.CleanupFailed, msg: "The node could not clear its session."}
	}
	n.clearSessionLocked()
	if idle >= 0 {
		n.volume = int(idle)
	}
	n.logLocked("info", "session "+id+" cleared")
	n.persistLocked() // the idle volume
	return cleared, nil
}
