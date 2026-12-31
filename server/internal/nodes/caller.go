package nodes

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// MaxNodeAnswerBytes bounds the body of a Node API answer the server reads.
// The largest documented answer (readNodeLogs, 1000 lines of at most 4096
// characters) stays below it.
const MaxNodeAnswerBytes = 8 << 20

// Target is where and to whom the server sends a Node API call: the
// speaker's recorded address and reported port, and its node identity, which
// is the pinned fingerprint of the key the node must present (FR-SEC-002,
// ADR 0015). It is always read from the speakers row, never from a request.
type Target struct {
	SpeakerID uuid.UUID
	Address   netip.Addr
	Port      int
	// Identity is speakers.node_identity: "sha256:" plus the hex SHA-256 of
	// the node key's SPKI.
	Identity string
}

// CallerOptions configures a Caller.
type CallerOptions struct {
	// Certificate is the server control key, presented as the TLS client
	// certificate on every call (ADR 0015). Required.
	Certificate tls.Certificate
	// Timeout is nodes.node_call_timeout, the limit of one whole call from
	// dial to the last byte of the answer (NFR-PLAY-002). Required.
	Timeout time.Duration
	// Failed, when set, is told the kind of every failed call (monitoring).
	Failed func(FailureKind)
}

// Caller is the server's client of the Node API (server to node). Each call
// goes over HTTPS with TLS 1.3 to https://<recorded address>:<port>/node/v1,
// presents the control key and accepts the node only when the SPKI
// fingerprint of its key equals the speaker's node identity: no CA, no host
// name check, so a wrong key fails the handshake before any request byte is
// sent. Calls take no proxy from the environment, never follow redirects and
// end within the timeout. Safe for concurrent use.
type Caller struct {
	cert    tls.Certificate
	timeout time.Duration
	failed  func(FailureKind)
	// now is the clock the call's deadline is checked against; nil means
	// time.Now (tests set one).
	now func() time.Time
}

// NewCaller returns a Caller.
func NewCaller(o CallerOptions) *Caller {
	return &Caller{cert: o.Certificate, timeout: o.Timeout, failed: o.Failed}
}

// Timeout is the node-call limit of every call.
func (c *Caller) Timeout() time.Duration { return c.timeout }

// FailureKind classifies a failed Node API call for the handlers.
type FailureKind int

// The failure kinds. Every kind but FailNodeError means the node gave no
// usable answer.
const (
	// FailUnreachable: the connection could not be opened or broke before a
	// whole answer arrived (refused, reset, no route).
	FailUnreachable FailureKind = iota + 1
	// FailTimeout: the call did not end within the node-call limit, also
	// when an answer was read only after it.
	FailTimeout
	// FailWrongKey: the node presented a key other than the pinned one; no
	// request was sent.
	FailWrongKey
	// FailContractViolation: the answer breaks node-api.yaml, for example a
	// 2xx with an error body (CallError.Code is then the node's code) or a
	// body that does not decode, a redirect, or an error status without the
	// documented envelope (IR-PLAY-002).
	FailContractViolation
	// FailNodeError: the node answered an error status with the documented
	// envelope; CallError.Code is the node's code.
	FailNodeError
)

func (k FailureKind) String() string {
	switch k {
	case FailUnreachable:
		return "unreachable"
	case FailTimeout:
		return "timeout"
	case FailWrongKey:
		return "wrong_key"
	case FailContractViolation:
		return "contract_violation"
	case FailNodeError:
		return "node_error"
	}
	return "unknown"
}

// CallError is the error of a failed Node API call.
type CallError struct {
	Kind FailureKind
	// Operation is the Node API operationId.
	Operation string
	// Status is the HTTP status of the answer; 0 without one.
	Status int
	// Code and Message are the node's error code and message (FailNodeError).
	Code    string
	Message string
	// Details is the envelope's details (FailNodeError), for example
	// speakerIds or currentIncarnation; nil when the node sent none.
	Details *common.ErrorDetails
	// Err is the underlying cause, when there is one.
	Err error
}

func (e *CallError) Error() string {
	s := "node call " + e.Operation + ": " + e.Kind.String()
	if e.Status != 0 {
		s += " (status " + strconv.Itoa(e.Status) + ")"
	}
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *CallError) Unwrap() error { return e.Err }

// AsCallError is the *CallError in err's chain, or, when err holds none (a
// failure before or outside a Node API call), a FailUnreachable CallError
// wrapping err with no Operation. err must not be nil.
func AsCallError(err error) *CallError {
	var ce *CallError
	if errors.As(err, &ce) {
		return ce
	}
	return &CallError{Kind: FailUnreachable, Err: err}
}

// CallErrorOf is the failure of a node call as a *CallError (AsCallError).
// When err held none (the call failed before it reached a node, for example
// without a target), the CallError names op as its Operation, so every
// logged failure carries one.
func CallErrorOf(op string, err error) *CallError {
	ce := AsCallError(err)
	if ce.Operation == "" {
		c := *ce
		c.Operation = op
		ce = &c
	}
	return ce
}

// Output is one audio output a node offers.
type Output struct {
	ID    string
	Label string
}

// Outputs are a node's outputs and its selected one (nil: none selected).
type Outputs struct {
	Items    []Output
	Selected *string
}

// ListOutputs calls listNodeOutputs.
func (c *Caller) ListOutputs(ctx context.Context, t Target) (Outputs, error) {
	const op = "listNodeOutputs"
	var out Outputs
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.ListNodeOutputs(ctx)
	}, func(body []byte) error {
		var err error
		out, err = decodeOutputs(body)
		return err
	})
	return out, err
}

// SelectOutput calls selectNodeOutput with the output ID. A 2xx answer
// whose selectedOutputId is not that ID is a contract violation.
func (c *Caller) SelectOutput(ctx context.Context, t Target, outputID string) (Outputs, error) {
	const op = "selectNodeOutput"
	var out Outputs
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.SelectNodeOutput(ctx, nodeapi.SelectNodeOutputJSONRequestBody{OutputId: outputID})
	}, func(body []byte) error {
		var err error
		if out, err = decodeOutputs(body); err != nil {
			return err
		}
		// The answer must show the requested output as selected.
		if out.Selected == nil || *out.Selected != outputID {
			out = Outputs{}
			return errors.New("the answer does not show the requested output as selected")
		}
		return nil
	})
	return out, err
}

// call runs one Node API call to t: send issues it on the generated client,
// decode checks and reads a 2xx body.
func (c *Caller) call(ctx context.Context, t Target, op string,
	send func(context.Context, *nodeapi.Client) (*http.Response, error), decode func([]byte) error) error {
	err := c.send(ctx, t, op, send, decode)
	if err != nil && c.failed != nil {
		c.failed(CallErrorOf(op, err).Kind)
	}
	return err
}

func (c *Caller) send(ctx context.Context, t Target, op string,
	send func(context.Context, *nodeapi.Client) (*http.Response, error), decode func([]byte) error) error {
	fail := func(kind FailureKind, status int, err error) error {
		return &CallError{Kind: kind, Operation: op, Status: status, Err: err}
	}
	if !t.Address.IsValid() || t.Port < 1 || t.Port > 65535 {
		return fail(FailUnreachable, 0, errors.New("no recorded address"))
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var wrongKey atomic.Bool
	tr := &http.Transport{
		Proxy:                  nil, // only the recorded address (FR-SEC-002)
		DialContext:            (&net.Dialer{}).DialContext,
		TLSClientConfig:        c.tlsConfig(t.Identity, &wrongKey),
		TLSHandshakeTimeout:    c.timeout,
		DisableKeepAlives:      true,
		ForceAttemptHTTP2:      false,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer tr.CloseIdleConnections()
	hc := &http.Client{
		Transport: tr,
		Timeout:   c.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	base := "https://" + netip.AddrPortFrom(t.Address.WithZone(""), uint16(t.Port)).String() + operations.Node.BasePath
	cl, err := nodeapi.NewClient(base, nodeapi.WithHTTPClient(hc))
	if err != nil {
		return fail(FailUnreachable, 0, err)
	}

	resp, err := send(ctx, cl)
	if err != nil {
		switch {
		case wrongKey.Load():
			return fail(FailWrongKey, 0, err)
		case c.isTimeout(ctx, err):
			return fail(FailTimeout, 0, err)
		}
		return fail(FailUnreachable, 0, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxNodeAnswerBytes+1))
	switch {
	case err != nil && c.isTimeout(ctx, err):
		return fail(FailTimeout, resp.StatusCode, err)
	case err != nil:
		return fail(FailUnreachable, resp.StatusCode, err)
	case c.deadlinePassed(ctx):
		// The answer was read after the limit, such as one the node sent as
		// the call was given up, which the transport may still return.
		return fail(FailTimeout, resp.StatusCode, context.DeadlineExceeded)
	case len(body) > MaxNodeAnswerBytes:
		return fail(FailContractViolation, resp.StatusCode, errors.New("answer body too large"))
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if !isJSONMediaType(resp.Header.Get("Content-Type")) {
			return fail(FailContractViolation, resp.StatusCode, errors.New("answer is not JSON"))
		}
		if err := decode(body); err != nil {
			// A failure inside a 2xx (IR-PLAY-001, IR-PLAY-002): still a
			// contract violation, but the node's code is kept.
			ce := &CallError{Kind: FailContractViolation, Operation: op, Status: resp.StatusCode, Err: err}
			var env common.ErrorResponse
			if strictDecode(body, &env) == nil && len(env.Error.Code) > 0 {
				ce.Code, ce.Message = env.Error.Code, env.Error.Message
			}
			return ce
		}
		return nil
	}
	if resp.StatusCode < 400 {
		return fail(FailContractViolation, resp.StatusCode, errors.New("unexpected status"))
	}
	var env common.ErrorResponse
	if !isJSONMediaType(resp.Header.Get("Content-Type")) || strictDecode(body, &env) != nil || len(env.Error.Code) == 0 {
		return fail(FailContractViolation, resp.StatusCode, errors.New("error answer without the documented envelope"))
	}
	return &CallError{Kind: FailNodeError, Operation: op, Status: resp.StatusCode, Code: env.Error.Code, Message: env.Error.Message, Details: env.Error.Details}
}

// tlsConfig is TLS 1.3 with the control key as client certificate and the
// node accepted by its pinned SPKI fingerprint only (ADR 0015). Chain and
// host name are not verified: the node's certificate is self-signed and its
// validity dates do not matter for a pinned key (D-078).
func (c *Caller) tlsConfig(identity string, wrongKey *atomic.Bool) *tls.Config {
	cert := c.cert
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		MaxVersion: tls.VersionTLS13,
		// The peer is verified by VerifyConnection below, by pinned key.
		InsecureSkipVerify: true, //nolint:gosec // G402: pinned SPKI fingerprint instead of a chain (ADR 0015)
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &cert, nil
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || keys.SPKIFingerprint(cs.PeerCertificates[0]) != identity {
				wrongKey.Store(true)
				return errWrongKey
			}
			return nil
		},
	}
}

// deadlinePassed reports whether the call's deadline has passed, also
// before ctx noticed it.
func (c *Caller) deadlinePassed(ctx context.Context) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	dl, ok := ctx.Deadline()
	return ok && !now().Before(dl)
}

var errWrongKey = errors.New("the node presented a key other than the pinned node identity")

// isTimeout reports whether err ended the call because the node-call limit
// passed.
func (c *Caller) isTimeout(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || c.deadlinePassed(ctx) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// isJSONMediaType reports whether a node answer's Content-Type names
// application/json (parameters are allowed).
func isJSONMediaType(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && mt == "application/json"
}

// strictDecode decodes one JSON value with no unknown members and nothing
// after it.
func strictDecode(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the JSON value")
	}
	return nil
}

// ValidOutputID reports whether id has the OutputId format of node-api.yaml
// and app-api.yaml.
func ValidOutputID(id string) bool { return nodeapi.RuleOutputId.MatchString(id) }

// decodeOutputs reads a NodeOutputs body and checks it against the schema:
// every required member present, no unknown member, IDs in the OutputId
// format, labels of 1 to 100 characters. An error body inside a 2xx fails
// here (IR-PLAY-002).
func decodeOutputs(body []byte) (Outputs, error) {
	var w struct {
		Outputs *[]struct {
			ID    *string `json:"id"`
			Label *string `json:"label"`
		} `json:"outputs"`
		Selected json.RawMessage `json:"selectedOutputId"`
	}
	if err := strictDecode(body, &w); err != nil {
		return Outputs{}, err
	}
	if w.Outputs == nil || len(w.Selected) == 0 {
		return Outputs{}, errors.New("NodeOutputs lacks a required member")
	}
	out := Outputs{Items: make([]Output, 0, len(*w.Outputs))}
	for i, o := range *w.Outputs {
		if o.ID == nil || o.Label == nil {
			return Outputs{}, fmt.Errorf("output %d lacks a required member", i)
		}
		if !ValidOutputID(*o.ID) {
			return Outputs{}, fmt.Errorf("output %d has an invalid id", i)
		}
		if n := utf8.RuneCountInString(*o.Label); n < nodeapi.RuleNodeOutputsOutputsItemLabelMinLength || n > nodeapi.RuleNodeOutputsOutputsItemLabelMaxLength {
			return Outputs{}, fmt.Errorf("output %d has an invalid label", i)
		}
		out.Items = append(out.Items, Output{ID: *o.ID, Label: *o.Label})
	}
	if string(w.Selected) != "null" {
		var sel string
		if err := json.Unmarshal(w.Selected, &sel); err != nil || !ValidOutputID(sel) {
			return Outputs{}, errors.New("selectedOutputId is not an output ID or null")
		}
		out.Selected = &sel
	}
	return out, nil
}
