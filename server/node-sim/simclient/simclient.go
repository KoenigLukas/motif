// Package simclient is the Go client of the node-sim control interface
// (ADR 0043). End-to-end tests import it to create simulated nodes, steer
// their lifecycle and wait for states. The wire types live here too; the
// simulator itself imports this package, so both sides stay in step.
package simclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Wait states for [Client.Wait].
const (
	StatePending     = "pending"      // the server answered "pending"
	StateAdopted     = "adopted"      // the server answered "adopted"
	StateRejected    = "rejected"     // the server answered "rejected"
	StatePairingCode = "pairing_code" // a valid pairing code is exposed
	StateCredential  = "credential"   // the node holds a credential
	StateOnline      = "online"       // lifecycle online and the last heartbeat succeeded
	StateOffline     = "offline"      // lifecycle mode offline
	StateSilent      = "silent"       // lifecycle mode silent
)

// Lifecycle actions for [Client.Lifecycle].
const (
	ActionOffline       = "offline"
	ActionSilent        = "silent"
	ActionOnline        = "online"
	ActionChangeAddress = "change_address"
	ActionFreshSetup    = "fresh_setup"
	ActionRestart       = "restart" // a graceful reboot: reports local_session_cleared, then clears in-memory session state
	ActionCrash         = "crash"   // a crash and reboot: clears in-memory session state without a word to the server
)

// Fault kinds (contracts/node-sim.md, "Faults a test can inject").
const (
	FaultSucceed         = "succeed"
	FaultRefuse          = "refuse"
	FaultCleanupFails    = "cleanup_fails"
	FaultDelay           = "delay"
	FaultHang            = "hang"
	FaultDrop            = "drop"
	FaultSoftFailure     = "soft_failure"
	FaultWrongKey        = "wrong_key"
	FaultWrongCredential = "wrong_credential" //nolint:gosec // a fault name, not a credential
	FaultNoCredential    = "no_credential"    //nolint:gosec // a fault name, not a credential
	FaultOversizeLogs    = "oversize_logs"
	FaultLogBurst        = "log_burst"
	FaultNoRenewal       = "no_renewal"
)

// AllOperations is the operationId that a wrong_key fault is set under: the
// key is presented in the TLS handshake, before an operation is known.
const AllOperations = "*"

// Fault is one fault rule of a node for one operationId. It is one-shot
// unless Sticky is set: a one-shot rule applies to the next matching call and
// is then removed; a sticky rule applies until it is cleared.
type Fault struct {
	Kind    string `json:"kind"`
	Code    string `json:"code,omitempty"`    // refuse: the catalogue error code
	DelayMs int    `json:"delayMs,omitempty"` // delay: milliseconds before the answer
	Sticky  bool   `json:"sticky,omitempty"`
}

// ForeignResult is the answer of [Client.ForeignController].
type ForeignResult struct {
	Operation string `json:"operation"`
	Status    int    `json:"status"`
}

// Journal is the call journal of one node.
type Journal struct {
	Sent     []JournalEntry `json:"sent"`
	Received []JournalEntry `json:"received"`
}

// Event is the body of POST .../events: one session event the node sends for
// its current session (client-api.yaml reportSessionEvent, IR-PLAY-003).
type Event struct {
	// Type is a client-api.yaml SessionEvent type, for example source_connected,
	// source_disconnected, source_failed, bluetooth_pairing_requested,
	// output_fault, output_recovered or local_session_cleared.
	Type string `json:"type"`
	// DetectedAgoMs is sent as detectedAgoMs (0 to 600000; default 0).
	DetectedAgoMs int `json:"detectedAgoMs,omitempty"`
	// EventID makes the node resend an earlier event ID instead of a fresh
	// one (for the server's deduplication tests). Empty: a fresh ID.
	EventID string `json:"eventId,omitempty"`
	// ComparisonCode is the six-digit code of bluetooth_pairing_requested;
	// empty: the node picks one.
	ComparisonCode string `json:"comparisonCode,omitempty"`
	// AttemptID is the pairing attempt ID of bluetooth_pairing_requested;
	// empty: a fresh ID.
	AttemptID string `json:"attemptId,omitempty"`
	// Outcome is the pairingOutcome.outcome of bluetooth_pairing_ended
	// (paired, failed or expired); AttemptID names the attempt. Required for
	// that type only.
	Outcome string `json:"outcome,omitempty"`
	// Title and Artist are the track of bluetooth_track_changed, for that
	// type only; neither given sends an empty track (no song).
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
	// TrackID is track.trackId of bluetooth_track_changed, for that type
	// only; the node remembers it for "Upload cover".
	TrackID string `json:"trackId,omitempty"`
	// Playback is required for bluetooth_playback_changed and refused on
	// every other type. It gives the simulated phone its state and controls.
	Playback *Playback `json:"playback,omitempty"`
	// Phone is the phone of source_connected, optional there and refused on
	// every other type (FR-AUDIO-024).
	Phone *Phone `json:"phone,omitempty"`
}

// Phone names the connected phone: the ID the node made for its bond and the
// name the phone gives itself (empty: it gives none).
type Phone struct {
	PhoneID string `json:"phoneId"`
	Name    string `json:"name,omitempty"`
}

// Playback is the state ("playing" or "paused") and the controls ("pause",
// "resume", "next", "previous") of the simulated phone.
type Playback struct {
	State    string   `json:"state"`
	Controls []string `json:"controls"`
}

// Modes of the simulated phone ("Set phone").
const (
	PhoneObey   = "obey"   // the default: the phone does what it is told
	PhoneSilent = "silent" // the phone does not react
)

// PhoneRequest is the body of PUT .../phone.
type PhoneRequest struct {
	Mode string `json:"mode"`
}

// Pictures of "Upload cover".
const (
	CoverJPEG     = "jpeg"
	CoverPNG      = "png"
	CoverGIF      = "gif"       // a body of another type
	CoverTooLarge = "too_large" // one byte over 512 KiB
)

// CoverRequest is the body of POST .../cover. An empty TrackID means the one
// of the last bluetooth_track_changed or of the phone's last new song.
type CoverRequest struct {
	Picture string `json:"picture"`
	TrackID string `json:"trackId,omitempty"`
}

// CoverResult is what the server answered to uploadBluetoothCover.
type CoverResult struct {
	TrackID string `json:"trackId"`
	// Status is the Client API answer (204, 409, ...); 0 when none arrived.
	Status int `json:"status"`
	// Code is the error code of a refusal, for example stale_track.
	Code string `json:"code,omitempty"`
	// Error is the transport error when no answer arrived.
	Error string `json:"error,omitempty"`
}

// EventResult is what the node reports about the event it sent.
type EventResult struct {
	EventID string `json:"eventId"`
	// Status is the Client API answer (204, 409, ...); 0 when none arrived.
	Status int `json:"status"`
	// Error is the transport error when no answer arrived.
	Error string `json:"error,omitempty"`
	// AttemptID and ComparisonCode are set for bluetooth_pairing_requested.
	AttemptID      string `json:"attemptId,omitempty"`
	ComparisonCode string `json:"comparisonCode,omitempty"`
}

// Results of a [PairingAttempt] other than the pending (empty) one.
const (
	PairingAccepted = "accepted" // answerBluetoothPairing accepted it
	PairingDeclined = "declined" // answerBluetoothPairing declined it
	PairingEnded    = "ended"    // "End attempt", or a bluetooth_pairing_ended event for it
	PairingReplaced = "replaced" // a newer bluetooth_pairing_requested replaced it
)

// PairingAttempt is the Bluetooth pairing attempt the node emitted for its
// session (the latest one). Result is empty while it waits for
// answerBluetoothPairing, then accepted, declined, ended or replaced.
type PairingAttempt struct {
	AttemptID      string `json:"attemptId"`
	ComparisonCode string `json:"comparisonCode"`
	Result         string `json:"result,omitempty"`
}

// ErrTimeout is returned by Wait when the state was not reached in time.
var ErrTimeout = errors.New("simclient: timeout waiting for state")

// Output is one audio output of a simulated node.
type Output struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CreateRequest is the body of POST /sim/v1/nodes. All members are optional.
type CreateRequest struct {
	Outputs     []Output `json:"outputs,omitempty"`
	Bluetooth   bool     `json:"bluetooth,omitempty"`
	NodeAPIPort int      `json:"nodeApiPort,omitempty"`
	// MediaClientVersion is the media client release the node reports (default 0.31.0).
	MediaClientVersion string `json:"mediaClientVersion,omitempty"`
}

// PairingCode is the pairing code the node would show in setup.
type PairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// JournalEntry is one call in the journal.
type JournalEntry struct {
	Seq       int       `json:"seq"`
	Direction string    `json:"direction"` // "sent" (Client API) or "received" (Node API, A3.9)
	Operation string    `json:"operation"`
	Time      time.Time `json:"time"`
	Status    int       `json:"status"` // 0 when no answer arrived
	Error     string    `json:"error,omitempty"`
	Fault     string    `json:"fault,omitempty"` // kind of the fault rule applied to the call
	// Session is the session binding a received call carried (A5.1).
	Session *SessionRef `json:"session,omitempty"`
	// Upload is set on the entry of an uploadCaptureAudio call (recorded when
	// the upload ended).
	Upload *UploadInfo `json:"upload,omitempty"`
	// Event is the SessionEvent type of a sent reportSessionEvent.
	Event string `json:"event,omitempty"`
}

// Session roles and local session states (node-api.yaml SessionRole, LocalSessionState).
const (
	RoleOutput  = "output"
	RoleCapture = "capture"

	SessionPrepared      = "prepared"
	SessionPlaying       = "playing"
	SessionMuted         = "muted"
	SessionCleanupFailed = "cleanup_failed"
)

// SessionRef is the session binding a received call carried (the stop call
// names only the session ID, so RuntimeID and Incarnation stay empty).
type SessionRef struct {
	SessionID   string `json:"sessionId"`
	RuntimeID   string `json:"runtimeId,omitempty"`
	Incarnation *int64 `json:"incarnation,omitempty"`
}

// LocalSession is the session a node holds (see [State.LocalSession]).
type LocalSession struct {
	SessionID   string `json:"sessionId"`
	RuntimeID   string `json:"runtimeId"`
	Incarnation int64  `json:"incarnation"`
	Role        string `json:"role"`
	SourceKind  string `json:"sourceKind"`
	State       string `json:"state"`
	Muted       bool   `json:"muted"`
	// AuthorityDeadline is the zero time while the node holds no authority.
	AuthorityDeadline time.Time `json:"authorityDeadline"`
	// PendingPairing is the Bluetooth pairing attempt the node emitted (nil
	// when none); its Result is set once answered.
	PendingPairing *PairingAttempt `json:"pendingPairing,omitempty"`
	// Playback is the simulated phone of a capture session: nil until
	// bluetooth_playback_changed was sent, and after source_disconnected.
	Playback *Playback `json:"playback,omitempty"`
	// TrackID is the last trackId the node sent for this session.
	TrackID string `json:"trackId,omitempty"`
	// Transport is the session transport the prepare request carried
	// (IR-AUDIO-002); transport.session always equals the session above.
	Transport SessionTransport `json:"transport"`
	// Capture is the capture object of the prepare request (nil for an output
	// session, D-194).
	Capture *CaptureSettings `json:"capture,omitempty"`
}

// CaptureSettings is the recorded node-api.yaml CaptureSettings.
type CaptureSettings struct {
	SourceWaitMs     int    `json:"sourceWaitMs"`
	ReconnectGraceMs int    `json:"reconnectGraceMs"`
	DeviceName       string `json:"deviceName"`
	// Phones is nil when the prepare carried none.
	Phones *CapturePhones `json:"phones,omitempty"`
}

// CapturePhones are the remembered phones of a prepare (FR-AUDIO-024), in
// the order received.
type CapturePhones struct {
	Known   []string `json:"known"`
	Starter []string `json:"starter"`
}

// Actions of [CaptureStreamRequest].
const (
	CaptureStart = "start"
	CaptureStop  = "stop"
)

// Reasons a capture upload ended (CaptureUploadState.EndReason, journal).
const (
	UploadStopped          = "stopped"           // "Stream capture" stop
	UploadEndedAfter       = "ended_after"       // the endAfterMs duration passed
	UploadReplaced         = "replaced"          // a new start replaced it
	UploadAuthorityRefused = "authority_refused" // the server refused a renewal (session_not_active)
	UploadAuthorityExpired = "authority_deadline"
	UploadSessionCleared   = "session_cleared" // stop, restart or another end of the session
	UploadOffline          = "offline"
	UploadNodeStopped      = "node_stopped"
	UploadAnswered         = "answered" // the server answered the request while it ran (its status is in Status)
	UploadError            = "error"    // the request failed without an answer
)

// CaptureStreamRequest is the body of POST .../capture-stream ("Stream
// capture"). Action is start or stop; the other members apply to start.
type CaptureStreamRequest struct {
	Action string `json:"action"`
	// Rate is 44100 (default) or 48000.
	Rate int `json:"rate,omitempty"`
	// FrequencyHz is the tone, 20 to 20000 and below half the rate (default 1000).
	FrequencyHz int `json:"frequencyHz,omitempty"`
	// Pause sends no bytes for ForMs from AfterMs after the start, with the
	// body held open.
	Pause *CapturePause `json:"pause,omitempty"`
	// EndAfterMs ends the body (a clean end, 204) after that long; 0: never.
	EndAfterMs int `json:"endAfterMs,omitempty"`
}

// CapturePause is the silent stretch of a capture upload.
type CapturePause struct {
	AfterMs int `json:"afterMs"`
	ForMs   int `json:"forMs"`
}

// CaptureUploadState is the last or running capture upload of a node.
type CaptureUploadState struct {
	Running   bool      `json:"running"`
	StartedAt time.Time `json:"startedAt"`
	BytesSent int64     `json:"bytesSent"`
	Rate      int       `json:"rate"`
	// EndReason and Status (the server's answer) are set once it ended.
	EndReason string `json:"endReason,omitempty"`
	Status    int    `json:"status,omitempty"`
}

// UploadInfo is attached to the journal entry of an uploadCaptureAudio call.
type UploadInfo struct {
	StartedAt time.Time `json:"startedAt"`
	BytesSent int64     `json:"bytesSent"`
	EndReason string    `json:"endReason"`
}

// EndAttemptRequest is the body of POST .../pairing/end ("End attempt").
type EndAttemptRequest struct {
	AttemptID string `json:"attemptId"`
}

// SessionTransport is the recorded node-api.yaml SessionTransport. The session
// member is not repeated: it equals the local session's binding.
type SessionTransport struct {
	Engine        string `json:"engine"`
	EngineVersion string `json:"engineVersion"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	MediaClientID string `json:"mediaClientId"`
}

// MediaReceiverState is whether the software receiver holds this node's media
// client (FEAT-040.10) and the last error of the calls that tried to change it.
type MediaReceiverState struct {
	Joined        bool   `json:"joined"`
	MediaClientID string `json:"mediaClientId"`
	LastError     string `json:"lastError"`
}

// State is the full internal state of one simulated node.
type State struct {
	SimID                    string        `json:"simId"`
	Identity                 string        `json:"identity"`
	Mode                     string        `json:"mode"` // online, offline or silent
	Address                  string        `json:"address,omitempty"`
	AdoptionState            string        `json:"adoptionState"` // empty until the first answer
	SpeakerID                string        `json:"speakerId,omitempty"`
	PairingComplete          bool          `json:"pairingComplete"`
	CredentialPresent        bool          `json:"credentialPresent"`
	ServerFingerprint        string        `json:"serverFingerprint,omitempty"`
	PairingCode              *PairingCode  `json:"pairingCode,omitempty"`
	HeartbeatIntervalSeconds int           `json:"heartbeatIntervalSeconds"`
	HeartbeatsSent           int           `json:"heartbeatsSent"`
	Online                   bool          `json:"online"`
	NeedsFreshSetup          bool          `json:"needsFreshSetup"`
	LastError                string        `json:"lastError,omitempty"`
	NodeAPIPort              int           `json:"nodeApiPort"`
	Outputs                  []Output      `json:"outputs"`
	SelectedOutput           string        `json:"selectedOutput"`
	Volume                   int           `json:"volume"` // the saved volume (setNodeVolume, the settings control)
	Bluetooth                bool          `json:"bluetooth"`
	MediaClientVersion       string        `json:"mediaClientVersion"`
	Phone                    string        `json:"phone"`        // obey or silent
	LocalSession             *LocalSession `json:"localSession"` // null while the node is idle
	// CaptureUpload is the running or last capture upload; null before the first.
	CaptureUpload *CaptureUploadState `json:"captureUpload"`
	// MediaReceiver is the software receiver's join of this node; null when
	// node-sim runs without -media-receiver.
	MediaReceiver *MediaReceiverState `json:"mediaReceiver"`
	SentCalls     []JournalEntry      `json:"sentCalls"`
	ReceivedCalls []JournalEntry      `json:"receivedCalls"`
}

// LifecycleRequest is the body of POST .../lifecycle.
type LifecycleRequest struct {
	Action string `json:"action"`
	// Address is the local source address for change_address, for example
	// "127.0.0.7". Empty picks the next free loopback address.
	Address string `json:"address,omitempty"`
}

// Settings is the body of PUT .../settings: the node's selected output and
// saved volume, changed behind the server's back (as a person at the node
// would). Nil members stay as they are.
type Settings struct {
	SelectedOutput *string `json:"selectedOutput,omitempty"`
	Volume         *int    `json:"volume,omitempty"`
}

// ErrorBody is the error answer of the control interface.
type ErrorBody struct {
	Error string `json:"error"`
}

// Client talks to a node-sim control interface.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for the control interface at base, for example
// "http://127.0.0.1:9090". A nil httpClient uses one without a timeout: bound calls with the context (Wait can take minutes).
func New(base string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &Client{base: base, http: httpClient}
}

// Create creates one simulated node.
func (c *Client) Create(ctx context.Context, req CreateRequest) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPost, "/sim/v1/nodes", req, &st)
	return st, err
}

// SetSettings changes the node's selected output or saved volume without the
// server and returns the state after it.
func (c *Client) SetSettings(ctx context.Context, simID string, s Settings) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPut, nodePath(simID)+"/settings", s, &st)
	return st, err
}

// List returns all simulated nodes.
func (c *Client) List(ctx context.Context) ([]State, error) {
	var out []State
	err := c.do(ctx, http.MethodGet, "/sim/v1/nodes", nil, &out)
	return out, err
}

// Get returns the full state of one node.
func (c *Client) Get(ctx context.Context, simID string) (State, error) {
	var st State
	err := c.do(ctx, http.MethodGet, nodePath(simID), nil, &st)
	return st, err
}

// Wait polls on the simulator until the node reaches state, or returns
// [ErrTimeout] with the last state seen.
func (c *Client) Wait(ctx context.Context, simID, state string, timeout time.Duration) (State, error) {
	var st State
	q := url.Values{"state": {state}, "timeout": {timeout.String()}}
	err := c.do(ctx, http.MethodGet, nodePath(simID)+"/wait?"+q.Encode(), nil, &st)
	return st, err
}

// Lifecycle runs a lifecycle action and returns the state after it.
func (c *Client) Lifecycle(ctx context.Context, simID string, req LifecycleRequest) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/lifecycle", req, &st)
	return st, err
}

// SetFault sets the fault rule of one operationId (or [AllOperations] for
// wrong_key), replacing an earlier rule.
func (c *Client) SetFault(ctx context.Context, simID, operationID string, f Fault) error {
	return c.do(ctx, http.MethodPut, faultPath(simID, operationID), f, nil)
}

// ClearFault removes the rule of one operationId.
func (c *Client) ClearFault(ctx context.Context, simID, operationID string) error {
	return c.do(ctx, http.MethodDelete, faultPath(simID, operationID), nil, nil)
}

// ClearFaults removes all rules of the node.
func (c *Client) ClearFaults(ctx context.Context, simID string) error {
	return c.do(ctx, http.MethodDelete, nodePath(simID)+"/faults", nil, nil)
}

// Faults returns the rules still set, by operationId.
func (c *Client) Faults(ctx context.Context, simID string) (map[string]Fault, error) {
	out := map[string]Fault{}
	err := c.do(ctx, http.MethodGet, nodePath(simID)+"/faults", nil, &out)
	return out, err
}

// ForeignController makes the simulator call the node's Node API operation
// with another controller key and returns the status the node answered, which
// must be 401 (FR-SEC-003). The call is in the node's received journal.
func (c *Client) ForeignController(ctx context.Context, simID, operation string) (int, error) {
	var res ForeignResult
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/foreign-controller", ForeignResult{Operation: operation}, &res)
	return res.Status, err
}

// Journal returns the calls the node sent and received.
func (c *Client) Journal(ctx context.Context, simID string) (Journal, error) {
	var j Journal
	err := c.do(ctx, http.MethodGet, nodePath(simID)+"/journal", nil, &j)
	return j, err
}

// EmitEvent asks the node to send one session event for its current session
// and returns what the server answered. A node without a session or one that
// is offline answers 409 (a *StatusError); a server answer of any status,
// including 409 session_not_active, is in the result.
func (c *Client) EmitEvent(ctx context.Context, simID string, ev Event) (EventResult, error) {
	var res EventResult
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/events", ev, &res)
	return res, err
}

// LogRequest is the body of the log-line control: one line of the node's own
// log, uploaded with the next heartbeat. Level is debug, info, warning or
// error (default info).
type LogRequest struct {
	Level string `json:"level,omitempty"`
	Text  string `json:"text"`
}

// SubmitLog adds one log line with the given text to the node's log.
func (c *Client) SubmitLog(ctx context.Context, simID string, req LogRequest) error {
	return c.do(ctx, http.MethodPost, nodePath(simID)+"/logs", req, nil)
}

// EndAttempt ends the pending pairing attempt on the node ("End attempt"): an
// answer to it is then 409 pairing_attempt_expired. 404 for an attempt the
// node never reported, 409 when it is not pending.
func (c *Client) EndAttempt(ctx context.Context, simID, attemptID string) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/pairing/end", EndAttemptRequest{AttemptID: attemptID}, &st)
	return st, err
}

// StreamCapture starts or stops the capture upload of a capture node
// ("Stream capture") and returns the state after it.
func (c *Client) StreamCapture(ctx context.Context, simID string, req CaptureStreamRequest) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/capture-stream", req, &st)
	return st, err
}

// SetPhone sets the node's simulated phone to [PhoneObey] or [PhoneSilent].
func (c *Client) SetPhone(ctx context.Context, simID, mode string) (State, error) {
	var st State
	err := c.do(ctx, http.MethodPut, nodePath(simID)+"/phone", PhoneRequest{Mode: mode}, &st)
	return st, err
}

// UploadCover makes the node send uploadBluetoothCover ("Upload cover") and
// returns what the server answered. A node that cannot send answers 409 (a
// *StatusError).
func (c *Client) UploadCover(ctx context.Context, simID string, req CoverRequest) (CoverResult, error) {
	var res CoverResult
	err := c.do(ctx, http.MethodPost, nodePath(simID)+"/cover", req, &res)
	return res, err
}

// Delete stops and removes a node.
func (c *Client) Delete(ctx context.Context, simID string) error {
	return c.do(ctx, http.MethodDelete, nodePath(simID), nil, nil)
}

func nodePath(simID string) string { return "/sim/v1/nodes/" + url.PathEscape(simID) }

func faultPath(simID, op string) string {
	return nodePath(simID) + "/faults/" + url.PathEscape(op)
}

// StatusError is a non-2xx answer of the control interface.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	return "simclient: status " + strconv.Itoa(e.Status) + ": " + e.Message
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusRequestTimeout {
		if out != nil {
			_ = json.Unmarshal(raw, out)
		}
		return ErrTimeout
	}
	if resp.StatusCode/100 != 2 {
		var eb ErrorBody
		_ = json.Unmarshal(raw, &eb)
		return &StatusError{Status: resp.StatusCode, Message: eb.Error}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("simclient: decode answer: %w", err)
	}
	return nil
}
