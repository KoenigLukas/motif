// Package controlclient is the node's client of the server's Client API
// (client-api.yaml, ADR 0013, ADR 0015): mutual TLS with the node
// certificate, the server control key pinned by its SPKI fingerprint
// (configured, or trust on first use, ADR 0072 point 2), the node credential
// as a bearer token on heartbeats and log uploads, and a bounded time per call
// (NFR-DISC-005). It wraps the generated client in internal/contract/clientapi.
//
// Pairing codes and credentials never appear in an error string; the result
// types that carry them redact themselves when formatted or logged
// (NFR-OPS-002).
package controlclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/errcode"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// BasePath is the Client API's server path (client-api.yaml `servers`).
const BasePath = "/client/v1"

// DefaultTimeout bounds a call when Options.Timeout is zero: the heartbeat
// period a node uses until the server's first answer (D-126 point 4), so
// every call ends within one period (NFR-DISC-005).
const DefaultTimeout = 10 * time.Second

// Error codes of the error catalogue (common.yaml) this package tells apart.
const (
	CodeUnauthenticated          = string(errcode.Unauthenticated)
	CodeNotFound                 = string(errcode.NotFound)
	CodeCredentialAlreadyClaimed = string(errcode.CredentialAlreadyClaimed)
	CodeSpeakerNotPending        = string(errcode.SpeakerNotPending)
	CodeSpeakerNotAdopted        = string(errcode.SpeakerNotAdopted)
)

const redacted = "[redacted]"

var fingerprintRE = common.RuleKeyFingerprint

// ErrPinMismatch is matched (errors.Is) by every error of a call whose
// server presented a control key other than the pinned one. The handshake
// fails before any request is sent.
var ErrPinMismatch = errors.New("server control key does not match the pin")

// PinMismatchError is the detail of ErrPinMismatch: the fingerprint the
// server presented and the pinned one, both safe to log.
type PinMismatchError struct {
	Seen   string
	Pinned string
}

func (e *PinMismatchError) Error() string {
	return fmt.Sprintf("server control key %s does not match the pinned %s", e.Seen, e.Pinned)
}

// Unwrap makes errors.Is(err, ErrPinMismatch) hold.
func (e *PinMismatchError) Unwrap() error { return ErrPinMismatch }

// APIError is a Client API answer other than the operation's success: the
// HTTP status and the error code of the contract's error envelope (empty
// when the body is not one, for example from a proxy), and the envelope's
// details.currentIncarnation when present (stale_incarnation).
type APIError struct {
	Status             int
	Code               string
	CurrentIncarnation *int
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("client api: status %d", e.Status)
	}
	return fmt.Sprintf("client api: status %d %s", e.Status, e.Code)
}

func apiErrorOf(err error) *APIError {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae
	}
	return nil
}

// StatusOf returns the error code and HTTP status of a Client API answer in
// err's chain; ok is false for any other error.
func StatusOf(err error) (code string, status int, ok bool) {
	if ae := apiErrorOf(err); ae != nil {
		return ae.Code, ae.Status, true
	}
	return "", 0, false
}

// IsNotFound reports a 404 with the catalogue's not_found code: the server
// does not know the node identity. A 404 without that envelope (a wrong
// route, a proxy) is not reported, so it is retried rather than taken as a
// removal that only a fresh setup can undo.
func IsNotFound(err error) bool {
	ae := apiErrorOf(err)
	return ae != nil && ae.Status == http.StatusNotFound && ae.Code == CodeNotFound
}

// IsUnauthorized reports a 401: no client certificate, or a missing or wrong
// credential, or a heartbeat of a speaker that is not adopted.
func IsUnauthorized(err error) bool {
	ae := apiErrorOf(err)
	return ae != nil && ae.Status == http.StatusUnauthorized
}

// IsCredentialClaimed reports 409 credential_already_claimed: the pairing
// exchange is closed and the node needs a fresh setup (D-028, ADR 0072
// point 5).
func IsCredentialClaimed(err error) bool {
	ae := apiErrorOf(err)
	return ae != nil && ae.Status == http.StatusConflict && ae.Code == CodeCredentialAlreadyClaimed
}

// Options configures New.
type Options struct {
	// BaseURL is https://host:port of the Client API; the client appends
	// BasePath.
	BaseURL string
	// Identity is the node key, presented as the TLS client certificate.
	Identity *identity.Identity
	// PinnedFingerprint is the server control key's "sha256:<hex>" SPKI
	// fingerprint. Empty means trust on first use.
	PinnedFingerprint string
	// OnPin is called once, during the first handshake under trust on first
	// use and so before any request is sent, with the fingerprint the server
	// presented. An error aborts that call and leaves the client unpinned.
	// It runs while the client holds its pin lock: it must not call the
	// client.
	OnPin func(fp string) error
	// Timeout bounds each call, connection and handshake included.
	// Zero means DefaultTimeout.
	Timeout time.Duration
}

// Client calls the Client API. It is safe for concurrent use.
type Client struct {
	api     *clientapi.ClientWithResponses
	timeout time.Duration
	onPin   func(string) error

	mu  sync.Mutex
	pin string
}

// New checks the options and builds a client. It makes no connection.
func New(o Options) (*Client, error) {
	if o.Identity == nil {
		return nil, errors.New("controlclient: no node identity")
	}
	u, err := url.Parse(o.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("controlclient: server address: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("controlclient: server address %q is not https://host:port", o.BaseURL)
	}
	pin := strings.ToLower(strings.TrimSpace(o.PinnedFingerprint))
	if pin != "" && !fingerprintRE.MatchString(pin) {
		return nil, fmt.Errorf("controlclient: server fingerprint %q is not sha256: and 64 hex digits", o.PinnedFingerprint)
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	c := &Client{timeout: timeout, onPin: o.OnPin, pin: pin}
	cert := o.Identity.TLSCertificate()
	tr := &http.Transport{
		Proxy:       nil, // the node talks to the server directly
		DialContext: (&net.Dialer{}).DialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			MaxVersion: tls.VersionTLS13,
			// The server's certificate is not chain-verified: ADR 0015 pins
			// its control key instead, in verifyServer.
			InsecureSkipVerify: true, //nolint:gosec // replaced by the key pin in VerifyConnection
			VerifyConnection:   c.verifyServer,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &cert, nil
			},
		},
		// One connection per call, as node-sim does: the server takes the
		// node's address from the TCP peer of each call (FR-DISC-003), and a
		// call every heartbeat period gains nothing from a kept connection.
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
	}
	base := u.Scheme + "://" + u.Host + BasePath
	api, err := clientapi.NewClientWithResponses(base, clientapi.WithHTTPClient(&http.Client{Transport: onTime{tr}}))
	if err != nil {
		return nil, fmt.Errorf("controlclient: %w", err)
	}
	c.api = api
	return c, nil
}

// onTime refuses an answer whose header is read after the request's deadline
// or cancellation; a body that ends later is not judged here. Go's transport can still hand one over: the node closes the
// connection at the deadline, and what the server writes into it can be read
// before the socket is closed (BUG-079, BUG-080). Without this the call ends
// as an unexpected answer instead of a timeout.
type onTime struct{ base http.RoundTripper }

func (t onTime) RoundTrip(req *http.Request) (*http.Response, error) {
	rsp, err := t.base.RoundTrip(req)
	if err != nil {
		return rsp, err
	}
	ctx := req.Context()
	late := ctx.Err()
	// The clock too: the context's timer may not have fired yet.
	if d, ok := ctx.Deadline(); late == nil && ok && !time.Now().Before(d) {
		late = context.DeadlineExceeded
	}
	if late != nil {
		_ = rsp.Body.Close()
		return nil, late
	}
	return rsp, nil
}

// Pin returns the pinned server fingerprint, or "" while trust on first
// use has not pinned yet.
func (c *Client) Pin() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pin
}

// verifyServer pins the server's control key (ADR 0015, ADR 0072 point 2).
func (c *Client) verifyServer(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("server presented no certificate")
	}
	fp := identity.SPKIFingerprint(cs.PeerCertificates[0])
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pin != "" {
		if fp != c.pin {
			return &PinMismatchError{Seen: fp, Pinned: c.pin}
		}
		return nil
	}
	if c.onPin != nil {
		if err := c.onPin(fp); err != nil {
			return fmt.Errorf("record server fingerprint: %w", err)
		}
	}
	c.pin = fp
	return nil
}

// RegisterResult is the answer of registerNode.
type RegisterResult struct {
	SpeakerID                string
	AdoptionState            state.AdoptionState
	HeartbeatIntervalSeconds int
	// PairingComplete is true for an adopted speaker whose credential has
	// been used, so the pairing exchange is closed.
	PairingComplete bool
}

// Register calls registerNode (FR-DISC-001): it creates the pending speaker
// on first contact and returns the node's adoption state. A 429 (too many
// calls, or too many pending speakers, ADR 0117) is a *RateLimitedError.
func (c *Client) Register(ctx context.Context, nodeAPIPort int) (RegisterResult, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.RegisterNodeWithResponse(ctx, clientapi.RegistrationRequest{NodeApiPort: nodeAPIPort})
	if err != nil {
		return RegisterResult{}, callError("register", err)
	}
	if rsp.StatusCode() == http.StatusTooManyRequests {
		return RegisterResult{}, fmt.Errorf("register: %w", &RateLimitedError{
			API: apiError(rsp.StatusCode(), rsp.Body), RetryAfter: retryAfter(rsp.HTTPResponse.Header.Get("Retry-After")),
		})
	}
	if rsp.StatusCode() != http.StatusOK || rsp.JSON200 == nil {
		return RegisterResult{}, answerError("register", rsp.StatusCode(), rsp.Body)
	}
	r := rsp.JSON200
	st, err := adoptionState(string(r.AdoptionState))
	if err != nil {
		return RegisterResult{}, fmt.Errorf("register: %w", err)
	}
	return RegisterResult{
		SpeakerID:                r.SpeakerId.String(),
		AdoptionState:            st,
		HeartbeatIntervalSeconds: r.HeartbeatIntervalSeconds,
		PairingComplete:          r.PairingComplete != nil && *r.PairingComplete,
	}, nil
}

// Code is a one-time pairing code. Formatting and logging it redacts the
// code; read the field to show it.
type Code struct {
	Code      string
	ExpiresAt time.Time
	// ValidFor is how long the code was valid when the server answered, by the
	// server's own clock. A Raspberry Pi has no battery clock, so its time can
	// be far off until the network sets it. Zero: the answer had no date.
	ValidFor time.Duration
}

func (c Code) String() string {
	return fmt.Sprintf("{Code:%s ExpiresAt:%s}", redacted, c.ExpiresAt.Format(time.RFC3339))
}

// GoString redacts the code in %#v.
func (c Code) GoString() string { return c.String() }

// LogValue redacts the code in slog.
func (c Code) LogValue() slog.Value {
	return slog.GroupValue(slog.String("code", redacted), slog.Time("expiresAt", c.ExpiresAt))
}

// RequestPairingCode calls requestPairingCode (FR-DISC-002): a fresh code
// for a pending speaker, replacing the previous one.
func (c *Client) RequestPairingCode(ctx context.Context) (Code, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.RequestPairingCodeWithResponse(ctx)
	if err != nil {
		return Code{}, callError("pairing code", err)
	}
	if rsp.StatusCode() != http.StatusCreated || rsp.JSON201 == nil {
		return Code{}, answerError("pairing code", rsp.StatusCode(), rsp.Body)
	}
	code := Code{Code: rsp.JSON201.Code, ExpiresAt: rsp.JSON201.ExpiresAt}
	if sent, err := http.ParseTime(rsp.HTTPResponse.Header.Get("Date")); err == nil {
		code.ValidFor = max(code.ExpiresAt.Sub(sent)-time.Second, 0) // the date is cut to the second
	}
	return code, nil
}

// Credential is the node credential of the pairing exchange. Formatting
// and logging it redacts the value.
type Credential struct {
	Value                    string
	SpeakerID                string
	HeartbeatIntervalSeconds int
}

func (c Credential) String() string {
	return fmt.Sprintf("{Value:%s SpeakerID:%s HeartbeatIntervalSeconds:%d}", redacted, c.SpeakerID, c.HeartbeatIntervalSeconds)
}

// GoString redacts the value in %#v.
func (c Credential) GoString() string { return c.String() }

// LogValue redacts the value in slog.
func (c Credential) LogValue() slog.Value {
	return slog.GroupValue(slog.String("value", redacted), slog.String("speakerId", c.SpeakerID),
		slog.Int("heartbeatIntervalSeconds", c.HeartbeatIntervalSeconds))
}

// IssueCredential calls issueNodeCredential (IR-DISC-001): the pairing
// exchange of an adopted node. It sends no credential.
func (c *Client) IssueCredential(ctx context.Context) (Credential, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.IssueNodeCredentialWithResponse(ctx)
	if err != nil {
		return Credential{}, callError("credential", err)
	}
	if rsp.StatusCode() != http.StatusCreated || rsp.JSON201 == nil {
		return Credential{}, answerError("credential", rsp.StatusCode(), rsp.Body)
	}
	r := rsp.JSON201
	if r.Credential == "" {
		return Credential{}, errors.New("credential: the answer has no credential")
	}
	return Credential{Value: r.Credential, SpeakerID: r.SpeakerId.String(), HeartbeatIntervalSeconds: r.HeartbeatIntervalSeconds}, nil
}

// HeartbeatResult is the answer of sendHeartbeat. AdoptionState is always
// state.AdoptionAdopted; other states are answered with an error.
type HeartbeatResult struct {
	SpeakerID                string
	AdoptionState            state.AdoptionState
	HeartbeatIntervalSeconds int
}

// Heartbeat calls sendHeartbeat (FR-DISC-004) with the node credential as
// the bearer token (NFR-DISC-003).
func (c *Client) Heartbeat(ctx context.Context, credential string) (HeartbeatResult, error) {
	if credential == "" {
		return HeartbeatResult{}, errors.New("heartbeat: no credential")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.SendHeartbeatWithResponse(ctx, clientapi.HeartbeatRequest{}, bearerOf(credential))
	if err != nil {
		return HeartbeatResult{}, callError("heartbeat", err)
	}
	if rsp.StatusCode() != http.StatusOK || rsp.JSON200 == nil {
		return HeartbeatResult{}, answerError("heartbeat", rsp.StatusCode(), rsp.Body)
	}
	r := rsp.JSON200
	if r.AdoptionState != clientapi.HeartbeatResultAdoptionStateAdopted {
		return HeartbeatResult{}, fmt.Errorf("heartbeat: unexpected adoption state %q", r.AdoptionState)
	}
	return HeartbeatResult{
		SpeakerID:                r.SpeakerId.String(),
		AdoptionState:            state.AdoptionAdopted,
		HeartbeatIntervalSeconds: r.HeartbeatIntervalSeconds,
	}, nil
}

// Limits of a log submission (client-api.yaml `LogBatch`, FR-OPS-014).
const (
	// MaxLogBodyBytes is the largest submission the server stores; a larger
	// one answers 413 body_too_large.
	MaxLogBodyBytes = 64 << 10
	// MaxLogLines is LogBatch.lines' maxItems.
	MaxLogLines = clientapi.RuleLogBatchLinesMaxItems
	// LogBatchOverhead is the length of the empty batch `{"lines":[]}`: an
	// uploader passes MaxLogBodyBytes minus it to the log queue's Take.
	LogBatchOverhead = len(`{"lines":[]}`)
	// LogSubmissionsPerMinute is the server's budget per speaker; more
	// answer 429 rate_limited.
	LogSubmissionsPerMinute = 20
)

// DefaultRetryAfter is the pause after a 429 whose Retry-After header is
// missing or not a positive number of seconds.
const DefaultRetryAfter = time.Minute

// TooLargeError is a 413 answer to uploadNodeLogs: the batch was not
// stored and must be sent smaller.
type TooLargeError struct{ API *APIError }

func (e *TooLargeError) Error() string { return e.API.Error() }

// Unwrap gives errors.As the *APIError.
func (e *TooLargeError) Unwrap() error { return e.API }

// RateLimitedError is a 429 answer: the server did nothing with the call,
// and the next one waits RetryAfter (from the header, or
// DefaultRetryAfter).
type RateLimitedError struct {
	API        *APIError
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("%v, retry after %s", e.API, e.RetryAfter)
}

// Unwrap gives errors.As the *APIError.
func (e *RateLimitedError) Unwrap() error { return e.API }

// IsTooLarge reports a 413 answer.
func IsTooLarge(err error) bool {
	var e *TooLargeError
	return errors.As(err, &e)
}

// RetryAfterOf reports a 429 answer and how long to wait.
func RetryAfterOf(err error) (time.Duration, bool) {
	var e *RateLimitedError
	if errors.As(err, &e) {
		return e.RetryAfter, true
	}
	return 0, false
}

// LogLine is one line of a log submission (NodeLogLine). It has the fields
// of logging.Line, which this package cannot import (logging's tests use
// this package's redacting types); a zero LoggedAt is left out.
type LogLine struct {
	LoggedAt time.Time
	Level    common.LogLevel
	Text     string
}

// UploadLogs calls uploadNodeLogs (FR-OPS-013) with the node credential as
// the bearer token. The caller keeps the batch within MaxLogLines and
// MaxLogBodyBytes. A 413 answers a *TooLargeError, a 429 a
// *RateLimitedError; both, like every other failure, mean nothing was
// stored. The error never holds the credential or a line.
func (c *Client) UploadLogs(ctx context.Context, credential string, lines []LogLine) error {
	if credential == "" {
		return errors.New("upload logs: no credential")
	}
	if len(lines) == 0 {
		return nil
	}
	batch := clientapi.LogBatch{Lines: make([]clientapi.NodeLogLine, len(lines))}
	for i, l := range lines {
		nl := clientapi.NodeLogLine{Level: l.Level, Text: l.Text}
		if !l.LoggedAt.IsZero() {
			at := l.LoggedAt
			nl.LoggedAt = &at
		}
		batch.Lines[i] = nl
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	// The plain generated call, not the WithResponse one: its parser fails
	// on a Retry-After that is not an integer and on a non-JSON error body,
	// and the status must still be told apart then.
	rsp, err := c.api.UploadNodeLogs(ctx, batch, bearerOf(credential))
	if err != nil {
		return callError("upload logs", err)
	}
	defer func() { _ = rsp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(rsp.Body, maxErrorBody))
	if err != nil {
		return callError("upload logs", err)
	}
	switch rsp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("upload logs: %w", &TooLargeError{API: apiError(rsp.StatusCode, body)})
	case http.StatusTooManyRequests:
		return fmt.Errorf("upload logs: %w", &RateLimitedError{
			API: apiError(rsp.StatusCode, body), RetryAfter: retryAfter(rsp.Header.Get("Retry-After")),
		})
	}
	return answerError("upload logs", rsp.StatusCode, body)
}

// maxErrorBody bounds how much of an answer body is read; error envelopes
// are small.
const maxErrorBody = 64 << 10

// retryAfter reads a Retry-After header in seconds (common.yaml
// TooManyRequests); anything else is DefaultRetryAfter.
func retryAfter(h string) time.Duration {
	s, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || s < 1 {
		return DefaultRetryAfter
	}
	return time.Duration(s) * time.Second
}

// callError names the operation of a failed call (transport, TLS, pin,
// timeout, or a success body that does not decode). The wrapped errors
// carry no request headers or bodies, so no credential.
func callError(op string, err error) error {
	return fmt.Errorf("%s: %w", op, err)
}

// answerError turns a non-success answer into an *APIError, reading the
// error code from the contract's error envelope when the body is one.
func answerError(op string, status int, body []byte) error {
	ae := apiError(status, body)
	if status >= 200 && status < 300 {
		// A success status the operation does not define, or a body that is
		// not its result.
		return fmt.Errorf("%s: unexpected answer: %w", op, ae)
	}
	return fmt.Errorf("%s: %w", op, ae)
}

// apiError reads the error code and details.currentIncarnation from the
// contract's error envelope when the body is one.
func apiError(status int, body []byte) *APIError {
	ae := &APIError{Status: status}
	var env common.ErrorResponse
	if json.Unmarshal(body, &env) == nil {
		ae.Code = env.Error.Code
		if d := env.Error.Details; d != nil && d.CurrentIncarnation != nil {
			v := *d.CurrentIncarnation
			ae.CurrentIncarnation = &v
		}
	}
	return ae
}

func adoptionState(s string) (state.AdoptionState, error) {
	switch st := state.AdoptionState(s); st {
	case state.AdoptionPending, state.AdoptionAdopted, state.AdoptionRejected:
		return st, nil
	default:
		return state.AdoptionNone, fmt.Errorf("unknown adoption state %q", s)
	}
}
