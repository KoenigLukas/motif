package sim

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The Node API side of a simulated node (node-api.yaml, ADR 0015): a TLS 1.3
// listener that serves the node's own key and admits only the server control
// key pinned at registration.

const (
	apiBase      = "/node/v1"
	maxBodyBytes = 64 << 10 // node-api.yaml "Request rules"
)

var (
	outputIDPattern = nodeapi.RuleOutputId
	uuidPattern     = common.RuleId
)

// opRoutes maps each operationId to its method and path under apiBase.
var opRoutes = map[string][2]string{
	"getNodeStatus":            {http.MethodGet, "/status"},
	"listNodeOutputs":          {http.MethodGet, "/outputs"},
	"selectNodeOutput":         {http.MethodPut, "/outputs/selected"},
	"getNodeVolume":            {http.MethodGet, "/volume"},
	"setNodeVolume":            {http.MethodPost, "/volume"},
	"prepareNodeSession":       {http.MethodPost, "/sessions"},
	"stopNodeSession":          {http.MethodPost, "/sessions/00000000-0000-7000-8000-000000000000/stop"},
	"answerBluetoothPairing":   {http.MethodPost, "/sessions/00000000-0000-7000-8000-000000000000/bluetooth-pairing/00000000-0000-7000-8000-000000000001"},
	"controlBluetoothPlayback": {http.MethodPost, "/sessions/00000000-0000-7000-8000-000000000000/bluetooth-control"},
	"testNodeMediaPath":        {http.MethodPost, "/media-path-test"},
	"readNodeLogs":             {http.MethodGet, "/logs"},
}

// listenLocked opens the Node API listener unless it is open: on the address
// of a change_address, else on the manager's NodeAPIHost (loopback by
// default). The caller holds n.mu.
func (n *Node) listenLocked() error {
	if n.srv != nil {
		return nil
	}
	host := n.localAddr
	if host == "" {
		host = n.cfg.nodeAPIHost
	}
	if host == "" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(n.opts.NodeAPIPort)))
	if err != nil {
		return fmt.Errorf("node api listener: %w", err)
	}
	if n.opts.NodeAPIPort == 0 { // ephemeral port requested (tests): remember the one chosen
		n.opts.NodeAPIPort = ln.Addr().(*net.TCPAddr).Port
	}
	quit := make(chan struct{})
	srv := &http.Server{
		Handler:           newAPI(n, quit),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0), // failed handshakes are expected in fault tests
	}
	tl := tls.NewListener(ln, &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Requested, not required: a missing or foreign key gets the
		// documented 401 JSON answer, not a handshake failure (ADR 0015).
		ClientAuth:     tls.RequestClientCert,
		GetCertificate: n.serverCert,
	})
	n.srv, n.ln, n.quit = srv, ln, quit
	go func() { _ = srv.Serve(tl) }()
	return nil
}

// closeListenerLocked closes the listener and its connections.
func (n *Node) closeListenerLocked() {
	if n.srv == nil {
		return
	}
	close(n.quit)
	_ = n.srv.Close()
	n.srv, n.ln, n.quit = nil, nil, nil
}

// openListener is listenLocked for callers that do not hold the lock.
func (n *Node) openListener() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.listenLocked()
}

// serverCert presents the node key, or another key under the wrong_key fault.
func (n *Node) serverCert(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if _, ok := n.takeFault(simclient.AllOperations, simclient.FaultWrongKey); ok {
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.wrongIdent == nil {
			id, err := newIdentity()
			if err != nil {
				return nil, err
			}
			n.wrongIdent = id
		}
		n.recordReceivedLocked("handshake", 0, simclient.FaultWrongKey)
		return &n.wrongIdent.cert, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return &n.ident.cert, nil
}

func (n *Node) recordReceivedLocked(op string, status int, fault string) {
	n.recordReceivedSessionLocked(op, status, fault, nil)
}

func (n *Node) recordReceivedSessionLocked(op string, status int, fault string, ref *simclient.SessionRef) {
	n.seq++
	n.received = append(n.received, simclient.JournalEntry{
		Seq: n.seq, Direction: "received", Operation: op, Time: time.Now().UTC(), Status: status, Fault: fault,
		Session: ref,
	})
	if len(n.received) > maxJournal {
		n.received = append([]simclient.JournalEntry(nil), n.received[len(n.received)-maxJournal:]...)
	}
}

// ---- error envelope ----

type fieldProblem struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

type errDetails struct {
	Fields     []fieldProblem `json:"fields,omitempty"`
	SpeakerIDs []string       `json:"speakerIds,omitempty"`

	CurrentIncarnation *int64 `json:"currentIncarnation,omitempty"`
}

type errBody struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details *errDetails `json:"details,omitempty"`
}

type apiError struct {
	code   errcode.Code
	msg    string
	fields []fieldProblem
	status int // overrides the catalogue status when set
	// currentIncarnation is the held incarnation of a stale_incarnation answer.
	currentIncarnation *int64
}

func fail(code errcode.Code, msg string) *apiError { return &apiError{code: code, msg: msg} }

func invalid(fields []fieldProblem) *apiError {
	return &apiError{code: errcode.ValidationFailed, msg: "The request has invalid fields.", fields: fields}
}

// ---- handler ----

type api struct {
	n    *Node
	quit chan struct{}
	mux  *http.ServeMux
}

type opFunc func(r *http.Request) (any, *apiError)

func newAPI(n *Node, quit chan struct{}) http.Handler {
	a := &api{n: n, quit: quit, mux: http.NewServeMux()}
	ops := map[string]opFunc{
		"getNodeStatus":            a.getStatus,
		"listNodeOutputs":          a.listOutputs,
		"selectNodeOutput":         a.selectOutput,
		"getNodeVolume":            a.getVolume,
		"setNodeVolume":            a.setVolume,
		"readNodeLogs":             a.readLogs,
		"prepareNodeSession":       a.prepareSession,
		"stopNodeSession":          a.stopSession,
		"answerBluetoothPairing":   a.answerPairing,
		"controlBluetoothPlayback": a.controlPlayback,
		"testNodeMediaPath":        a.testMediaPath,
	}
	for op, fn := range ops {
		route := opRoutes[op]
		a.mux.HandleFunc(route[0]+" "+apiBase+pathPattern(route[1]), a.handle(op, fn))
	}
	a.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		st := a.serve("", func(*http.Request) (any, *apiError) {
			return nil, fail(errcode.NotFound, "No such operation.")
		}, w, r)
		n.mu.Lock()
		n.recordReceivedLocked("unknown", st, "")
		n.mu.Unlock()
	})
	return a.mux
}

// pathPattern turns the fixed example IDs of opRoutes into ServeMux wildcards.
func pathPattern(p string) string {
	const zero = "00000000-0000-7000-8000-000000000000"
	const one = "00000000-0000-7000-8000-000000000001"
	switch p {
	case "/sessions/" + zero + "/stop":
		return "/sessions/{sessionId}/stop"
	case "/sessions/" + zero + "/bluetooth-control":
		return "/sessions/{sessionId}/bluetooth-control"
	case "/sessions/" + zero + "/bluetooth-pairing/" + one:
		return "/sessions/{sessionId}/bluetooth-pairing/{attemptId}"
	}
	return p
}

func (a *api) handle(op string, fn opFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var fault string
		r, note := withNote(r)
		st := a.serveWithFault(op, fn, w, r, &fault)
		a.n.mu.Lock()
		a.n.recordReceivedSessionLocked(op, st, fault, note.session)
		a.n.logLocked("debug", fmt.Sprintf("node api %s answered %d in %d ms", op, st, time.Since(start).Milliseconds()))
		a.n.mu.Unlock()
	}
}

func (a *api) serve(op string, fn opFunc, w http.ResponseWriter, r *http.Request) int {
	var f string
	return a.serveWithFault(op, fn, w, r, &f)
}

// controllerAllowed reports whether the TLS peer holds the pinned server key.
func (n *Node) controllerAllowed(r *http.Request) bool {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return false
	}
	fp := fingerprintSPKI(r.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo)
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.pinned != "" && fp == n.pinned
}

// serveWithFault runs one request: authentication, the credential gate, the
// fault rule, then the operation. It returns the status answered, or 0 when
// no answer was sent (drop, hang).
func (a *api) serveWithFault(op string, fn opFunc, w http.ResponseWriter, r *http.Request, faultKind *string) int {
	n := a.n
	if !n.controllerAllowed(r) {
		return a.write(w, fail(errcode.Unauthenticated, "No valid controller key."), false)
	}
	n.mu.Lock()
	paired := n.credential != ""
	n.mu.Unlock()
	if !paired && op != "getNodeStatus" {
		return a.write(w, fail(errcode.Forbidden, "The node is not paired."), true)
	}
	if f, ok := n.takeFault(op, answerKinds...); ok && f.Kind != simclient.FaultSucceed {
		*faultKind = f.Kind
		switch f.Kind {
		case simclient.FaultDrop:
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return 0
		case simclient.FaultHang:
			select {
			case <-r.Context().Done():
			case <-a.quit:
			}
			return 0
		case simclient.FaultDelay:
			t := time.NewTimer(time.Duration(f.DelayMs) * time.Millisecond)
			defer t.Stop()
			select {
			case <-t.C:
			case <-r.Context().Done():
				return 0
			case <-a.quit:
				return 0
			}
		case simclient.FaultRefuse:
			c := errcode.Code(f.Code)
			return a.write(w, &apiError{code: c, msg: "The node refused the operation (injected fault)."}, true)
		case simclient.FaultSoftFailure:
			// A 2xx answer with an error body, which the contract forbids.
			writeJSON(w, http.StatusOK, a.envelope(&apiError{code: errcode.NodeRefused, msg: "Injected soft failure."}, true))
			return http.StatusOK
		}
	}
	body, aerr := fn(r)
	if aerr != nil {
		return a.write(w, aerr, true)
	}
	writeJSON(w, http.StatusOK, body)
	return http.StatusOK
}

func (a *api) envelope(e *apiError, speaker bool) map[string]errBody {
	b := errBody{Code: string(e.code), Message: e.msg}
	d := errDetails{Fields: e.fields, CurrentIncarnation: e.currentIncarnation}
	if speaker {
		a.n.mu.Lock()
		if a.n.speakerID != "" {
			d.SpeakerIDs = []string{a.n.speakerID}
		}
		a.n.mu.Unlock()
	}
	if len(d.Fields) > 0 || len(d.SpeakerIDs) > 0 || d.CurrentIncarnation != nil {
		b.Details = &d
	}
	return map[string]errBody{"error": b}
}

// write sends an error answer with the status of its catalogue code.
func (a *api) write(w http.ResponseWriter, e *apiError, speaker bool) int {
	status := e.code.Status()
	if e.status != 0 {
		status = e.status
	}
	writeJSON(w, status, a.envelope(e, speaker))
	return status
}

// ---- request validation ----

// readObject checks content type and size and returns the members of a JSON
// object body (node-api.yaml "Request rules").
func readObject(r *http.Request) (map[string]json.RawMessage, *apiError) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return nil, fail(errcode.InvalidContentType, "The body must be application/json.")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return nil, fail(errcode.BodyTooLarge, "The body is over 64 KiB.")
	}
	if err != nil {
		return nil, fail(errcode.InvalidRequest, "The body could not be read.")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fail(errcode.InvalidRequest, "The body is not a JSON object.")
	}
	return obj, nil
}

func unknownMembers(obj map[string]json.RawMessage, prefix string, allowed ...string) []fieldProblem {
	var out []fieldProblem
	for k := range obj {
		known := false
		for _, a := range allowed {
			known = known || a == k
		}
		if !known {
			out = append(out, fieldProblem{Field: prefix + "/" + k, Problem: "unknown_member"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}

func stringField(obj map[string]json.RawMessage, key string, pattern *regexp.Regexp) (string, []fieldProblem) {
	raw, ok := obj[key]
	if !ok {
		return "", []fieldProblem{{Field: "/" + key, Problem: "required"}}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || isNull(raw) {
		return "", []fieldProblem{{Field: "/" + key, Problem: "invalid_type"}}
	}
	if !pattern.MatchString(s) {
		return "", []fieldProblem{{Field: "/" + key, Problem: "invalid_format"}}
	}
	return s, nil
}

// isNull reports a JSON null, which Go decodes into a zero value without an
// error; the node answers it as invalid_type (README of the request cases).
func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// malformedPath answers a path parameter that is not a UUID (common.yaml
// invalid_request).
func malformedPath(name string) *apiError {
	return fail(errcode.InvalidRequest, "The path parameter "+name+" is not a UUID.")
}

func intValue(raw json.RawMessage, field string, lo, hi int64) (int64, []fieldProblem) {
	if len(raw) == 0 || raw[0] == '"' {
		return 0, []fieldProblem{{Field: field, Problem: "invalid_type"}}
	}
	var num json.Number
	if err := json.Unmarshal(raw, &num); err != nil {
		return 0, []fieldProblem{{Field: field, Problem: "invalid_type"}}
	}
	v, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil {
		return 0, []fieldProblem{{Field: field, Problem: "invalid_type"}}
	}
	if v < lo || v > hi {
		return 0, []fieldProblem{{Field: field, Problem: "out_of_range"}}
	}
	return v, nil
}

// checkBinding validates a SessionBinding (common.yaml).
func checkBinding(raw json.RawMessage, prefix string) []fieldProblem {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return []fieldProblem{{Field: prefix, Problem: "invalid_type"}}
	}
	out := unknownMembers(obj, prefix, "sessionId", "runtimeId", "incarnation")
	for _, k := range []string{"sessionId", "runtimeId"} {
		_, p := stringField(obj, k, uuidPattern)
		for _, fp := range p {
			fp.Field = prefix + fp.Field
			out = append(out, fp)
		}
	}
	if v, ok := obj["incarnation"]; !ok {
		out = append(out, fieldProblem{Field: prefix + "/incarnation", Problem: "required"})
	} else {
		_, p := intValue(v, prefix+"/incarnation", 0, 1<<53)
		out = append(out, p...)
	}
	return out
}

// ---- operations ----

type outputItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (a *api) outputsLocked() map[string]any {
	items := make([]outputItem, 0, len(a.n.opts.Outputs))
	for _, o := range a.n.opts.Outputs {
		items = append(items, outputItem{ID: o.ID, Label: o.Name})
	}
	return map[string]any{"outputs": items, "selectedOutputId": a.n.selected}
}

func (a *api) getStatus(*http.Request) (any, *apiError) {
	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	var sp *string
	if n.speakerID != "" {
		s := n.speakerID
		sp = &s
	}
	var local any
	if n.sess != nil {
		local = localSessionBody(n.sess)
	}
	return map[string]any{
		"speakerId":        sp,
		"paired":           n.credential != "",
		"agentVersion":     "node-sim",
		"selectedOutputId": n.selected,
		"volume":           n.volume,
		"localSession":     local,
	}, nil
}

func (a *api) listOutputs(*http.Request) (any, *apiError) {
	a.n.mu.Lock()
	defer a.n.mu.Unlock()
	return a.outputsLocked(), nil
}

func (a *api) selectOutput(r *http.Request) (any, *apiError) {
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "outputId")
	id, p := stringField(obj, "outputId", outputIDPattern)
	if problems = append(problems, p...); len(problems) > 0 {
		return nil, invalid(problems)
	}
	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sess != nil {
		return nil, fail(errcode.SpeakerNotIdle, "The output can only be changed while the node is idle.")
	}
	for _, o := range n.opts.Outputs {
		if o.ID == id {
			n.selected = id
			n.logLocked("info", "output selected: "+id)
			n.persistLocked() // saved before the answer
			return a.outputsLocked(), nil
		}
	}
	return nil, fail(errcode.OutputUnknown, "The node does not offer this output.")
}

func (a *api) getVolume(*http.Request) (any, *apiError) {
	a.n.mu.Lock()
	defer a.n.mu.Unlock()
	return map[string]int{"volume": a.n.volume}, nil
}

func (a *api) setVolume(r *http.Request) (any, *apiError) {
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "volume", "session")
	var vol int64
	if raw, ok := obj["volume"]; !ok {
		problems = append(problems, fieldProblem{Field: "/volume", Problem: "required"})
	} else {
		var p []fieldProblem
		vol, p = intValue(raw, "/volume", common.RulePercentMinimum, common.RulePercentMaximum)
		problems = append(problems, p...)
	}
	var b binding
	rawSession, hasSession := obj["session"]
	if hasSession {
		if p := checkBinding(rawSession, "/session"); len(p) > 0 {
			problems = append(problems, p...)
		} else {
			b = parseBinding(rawSession)
			noteSession(r, b.ref())
		}
	}
	if len(problems) > 0 {
		return nil, invalid(problems)
	}
	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case hasSession: // idle: no session matches; held: the binding rules decide
		// A refused call changes nothing: the cleanup state is checked before
		// the binding check can store a higher incarnation.
		if n.sess != nil && n.sess.state == simclient.SessionCleanupFailed {
			return nil, fail(errcode.SessionNotActive, "The session is being cleaned up.")
		}
		if aerr := n.checkBindingLocked(b); aerr != nil {
			return nil, aerr
		}
	case n.sess != nil:
		return nil, fail(errcode.SpeakerNotIdle, "The node holds a session: the change needs its binding.")
	}
	n.volume = int(vol)
	n.logLocked("info", fmt.Sprintf("volume set to %d", vol))
	n.persistLocked() // saved before the answer; a session keeps its saved volume
	return map[string]int{"volume": n.volume}, nil
}

func (a *api) readLogs(r *http.Request) (any, *apiError) {
	limit := 200
	if v, ok := r.URL.Query()["limit"]; ok {
		l, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil {
			return nil, fail(errcode.InvalidRequest, "The limit parameter is not an integer.")
		}
		if l < 1 || l > 1000 {
			return nil, invalid([]fieldProblem{{Field: "limit", Problem: "out_of_range"}})
		}
		limit = int(l)
	}
	lines := a.n.readLines(limit)
	a.n.mu.Lock()
	var sp *string
	if a.n.speakerID != "" {
		s := a.n.speakerID
		sp = &s
	}
	a.n.mu.Unlock()
	// speakerId is required by the schema and is a string once registered;
	// a paired node always has one.
	if sp == nil {
		empty := ""
		sp = &empty
	}
	return map[string]any{"speakerId": *sp, "lines": lines}, nil
}

// ---- foreign controller (test helper) ----

// ForeignController calls the node's Node API operation with a controller key
// the node has not pinned and returns the status it answered; the node must
// answer 401 (FR-SEC-003, NFR-AUDIO-003). The node journals the call itself.
func (n *Node) ForeignController(op string) (int, error) {
	route, ok := opRoutes[op]
	if !ok {
		return 0, fmt.Errorf("unknown Node API operation %q", op)
	}
	n.mu.Lock()
	ln := n.ln
	n.mu.Unlock()
	if ln == nil {
		return 0, errors.New("the Node API listener is closed")
	}
	other, err := newIdentity()
	if err != nil {
		return 0, err
	}
	target := ln.Addr().(*net.TCPAddr) //nolint:forcetypeassert // a TCP listener
	// Bound to all addresses (-node-api-bind 0.0.0.0): call over loopback.
	if target.IP.IsUnspecified() {
		target = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: target.Port}
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, //nolint:gosec // test helper: the call checks the node's answer, not its key
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &other.cert, nil
			},
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	var body io.Reader
	if route[0] != http.MethodGet {
		body = bytes.NewReader([]byte("{}"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, route[0], "https://"+target.String()+apiBase+route[1], body) //nolint:gosec // loopback address of the node's own listener
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: tr}).Do(req) //nolint:gosec // same
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}
