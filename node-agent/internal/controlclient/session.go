package controlclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/errcode"
)

// Error codes and limits of the session operations (client-api.yaml).
const (
	CodeSessionNotActive = string(errcode.SessionNotActive)
	CodeStaleIncarnation = string(errcode.StaleIncarnation)

	maxAuthorityValidFor  = 35 * time.Second // AuthorityGrant.validForMs maximum (D-067)
	maxAuthorityRenewWith = 10 * time.Second // AuthorityGrant.renewWithinMs maximum (D-067)
	maxDetectedAgo        = 600 * time.Second
)

// ErrSessionNotActive is matched (errors.Is) by the error of a call the
// server rejected with 409 session_not_active: an authoritative answer that
// the session is over, stopping, superseded or of an old backend runtime
// (ADR 0076 point 2). Transport errors, timeouts, 5xx, 401 and every other
// answer do not match it: they leave the session as it is.
var ErrSessionNotActive = errors.New("session is not active")

// IsSessionNotActive reports an authoritative rejection (ErrSessionNotActive).
func IsSessionNotActive(err error) bool { return errors.Is(err, ErrSessionNotActive) }

// IsStaleIncarnation reports 409 stale_incarnation, the answer to a session
// event bound to an out-of-date incarnation. It is not a rejection of the
// session itself.
func IsStaleIncarnation(err error) bool {
	ae := apiErrorOf(err)
	return ae != nil && ae.Status == http.StatusConflict && ae.Code == CodeStaleIncarnation
}

// StaleCurrentIncarnation reports the session's current incarnation that a
// 409 stale_incarnation answer names in details.currentIncarnation; false
// for any other error, a negative value, or an answer without it.
func StaleCurrentIncarnation(err error) (int, bool) {
	if !IsStaleIncarnation(err) {
		return 0, false
	}
	ae := apiErrorOf(err)
	if ae.CurrentIncarnation == nil || *ae.CurrentIncarnation < 0 {
		return 0, false
	}
	return *ae.CurrentIncarnation, true
}

// sessionNotActiveError carries the APIError and matches ErrSessionNotActive.
type sessionNotActiveError struct{ API *APIError }

func (e *sessionNotActiveError) Error() string { return e.API.Error() }

// Unwrap gives errors.Is the sentinel and errors.As the *APIError.
func (e *sessionNotActiveError) Unwrap() []error { return []error{ErrSessionNotActive, e.API} }

// AuthorityGrant is the answer of renewPlaybackAuthority. The caller reads
// its monotonic clock before sending and sets its deadline to that reading
// plus ValidFor; it renews before RenewWithin has passed. Both are already
// within the contract's maxima.
type AuthorityGrant struct {
	Binding     common.SessionBinding
	ValidFor    time.Duration
	RenewWithin time.Duration
}

// RenewAuthority calls renewPlaybackAuthority (NFR-AUDIO-006, FR-PLAY-002)
// with the node credential. The call is bounded by ctx and the client's
// timeout. 409 session_not_active matches ErrSessionNotActive; no other
// failure does. A grant for another sessionId or runtimeId, or with a
// negative incarnation, is a non-authoritative error. A grant above the contract's maxima is clamped to them, so a
// misbehaving server cannot extend authority beyond 35 seconds.
func (c *Client) RenewAuthority(ctx context.Context, credential string, session common.SessionBinding) (AuthorityGrant, error) {
	if credential == "" {
		return AuthorityGrant{}, errors.New("renew authority: no credential")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.RenewPlaybackAuthorityWithResponse(ctx,
		clientapi.AuthorityRequest{SessionId: session.SessionId, RuntimeId: session.RuntimeId}, bearerOf(credential))
	if err != nil {
		return AuthorityGrant{}, callError("renew authority", err)
	}
	if rsp.StatusCode() == http.StatusConflict {
		if ae := apiError(rsp.StatusCode(), rsp.Body); ae.Code == CodeSessionNotActive {
			return AuthorityGrant{}, fmt.Errorf("renew authority: %w", &sessionNotActiveError{API: ae})
		}
	}
	if rsp.StatusCode() != http.StatusOK || rsp.JSON200 == nil {
		return AuthorityGrant{}, answerError("renew authority", rsp.StatusCode(), rsp.Body)
	}
	g := rsp.JSON200
	if g.ValidForMs < 1 || g.RenewWithinMs < 1 {
		return AuthorityGrant{}, errors.New("renew authority: the grant has a non-positive time")
	}
	if g.Incarnation < 0 {
		return AuthorityGrant{}, errors.New("renew authority: the grant has a negative incarnation")
	}
	// A grant names the session it is for; one for another session or
	// backend runtime grants nothing to this one. It is a non-authoritative
	// failure: the session stays as it is until its own deadline.
	if g.SessionId != session.SessionId || g.RuntimeId != session.RuntimeId {
		return AuthorityGrant{}, errors.New("renew authority: the grant names another session or runtime")
	}
	return AuthorityGrant{
		Binding:     common.SessionBinding{SessionId: g.SessionId, RuntimeId: g.RuntimeId, Incarnation: g.Incarnation},
		ValidFor:    min(time.Duration(g.ValidForMs)*time.Millisecond, maxAuthorityValidFor),
		RenewWithin: min(time.Duration(g.RenewWithinMs)*time.Millisecond, maxAuthorityRenewWith),
	}, nil
}

// SessionEventType is a node-side event the agent reports.
type SessionEventType string

// The events the agent reports: the output events (FEAT-041) and the
// capture node's Bluetooth source events (FEAT-044, ADR 0077).
const (
	EventOutputFault               = SessionEventType(clientapi.OutputFault)
	EventOutputRecovered           = SessionEventType(clientapi.OutputRecovered)
	EventLocalSessionCleared       = SessionEventType(clientapi.LocalSessionCleared)
	EventSourceConnected           = SessionEventType(clientapi.SourceConnected)
	EventSourceDisconnected        = SessionEventType(clientapi.SourceDisconnected)
	EventSourceFailed              = SessionEventType(clientapi.SourceFailed)
	EventBluetoothPairingRequested = SessionEventType(clientapi.BluetoothPairingRequested)
	EventBluetoothPairingEnded     = SessionEventType(clientapi.BluetoothPairingEnded)
	EventBluetoothTrackChanged     = SessionEventType(clientapi.BluetoothTrackChanged)
	EventBluetoothPlaybackChanged  = SessionEventType(clientapi.BluetoothPlaybackChanged)
)

// SessionEvent is one event for reportSessionEvent. EventID is node-generated
// and identifies a retry: a repeat is acknowledged without effect. DetectedAgo
// is the time between detection and sending on the node's monotonic clock; a
// value above the contract's 600 s is clamped. Pairing is set for
// bluetooth_pairing_requested only, Outcome for bluetooth_pairing_ended only,
// Track for bluetooth_track_changed only, Playback for
// bluetooth_playback_changed only. Phone may be set for source_connected only.
type SessionEvent struct {
	EventID     common.Id
	Type        SessionEventType
	DetectedAgo time.Duration
	Pairing     *Pairing
	Outcome     *PairingOutcome
	Track       *Track
	Playback    *Playback
	Phone       *Phone
}

// Phone is the phone member of source_connected: the node's random ID of a
// remembered phone and the name it gives itself, "" for none (FR-AUDIO-024).
// The name is personal data and never goes to a log.
type Phone struct {
	PhoneID common.Id
	Name    string
}

// String keeps the name out of logs and error texts.
func (Phone) String() string { return "<phone>" }

// Playback is the playback member of bluetooth_playback_changed: the whole
// state of the phone (D-243). State is "playing" or "paused"; Controls are
// the commands its player takes now, none without a player.
type Playback struct {
	State    string
	Controls []string
}

// Pairing is the pairing member of bluetooth_pairing_requested: the attempt
// and its six-digit comparison code (FR-AUDIO-002).
type Pairing struct {
	AttemptID      common.Id
	ComparisonCode string
}

// PairingOutcome is the pairingOutcome member of bluetooth_pairing_ended:
// "paired", "failed" or "expired" (D-194).
type PairingOutcome struct {
	AttemptID common.Id
	Outcome   string
}

// Track is the track member of bluetooth_track_changed: the song the phone
// names. "" is absent; both "" say that the phone gives no song (D-237).
// Both are personal data and never go to a log.
type Track struct {
	Title  string
	Artist string
	// TrackID names the song for uploadBluetoothCover; zero is absent.
	TrackID common.Id
}

// String keeps the song out of logs and error texts.
func (Track) String() string { return "<track>" }

// personalText is a member of track or phone, nil for "". The text is never
// put in the error.
func personalText(s string, limit int) (*string, error) {
	if s == "" {
		return nil, nil
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit {
		return nil, errors.New("a text of the phone is not valid UTF-8 or too long")
	}
	return &s, nil
}

var comparisonCodeRE = clientapi.RuleSessionEventPairingComparisonCode

// eventBody builds the contract's SessionEvent, checking that each type has
// exactly the payload the contract gives it.
func eventBody(session common.SessionBinding, ev SessionEvent) (clientapi.SessionEvent, error) {
	switch ev.Type {
	case EventOutputFault, EventOutputRecovered, EventLocalSessionCleared,
		EventSourceConnected, EventSourceDisconnected, EventSourceFailed,
		EventBluetoothPairingRequested, EventBluetoothPairingEnded, EventBluetoothTrackChanged,
		EventBluetoothPlaybackChanged:
	default:
		return clientapi.SessionEvent{}, fmt.Errorf("unsupported event type %q", ev.Type)
	}
	if (ev.Pairing != nil) != (ev.Type == EventBluetoothPairingRequested) {
		return clientapi.SessionEvent{}, fmt.Errorf("event type %q with pairing %t", ev.Type, ev.Pairing != nil)
	}
	if (ev.Outcome != nil) != (ev.Type == EventBluetoothPairingEnded) {
		return clientapi.SessionEvent{}, fmt.Errorf("event type %q with pairingOutcome %t", ev.Type, ev.Outcome != nil)
	}
	if (ev.Track != nil) != (ev.Type == EventBluetoothTrackChanged) {
		return clientapi.SessionEvent{}, fmt.Errorf("event type %q with track %t", ev.Type, ev.Track != nil)
	}
	if (ev.Playback != nil) != (ev.Type == EventBluetoothPlaybackChanged) {
		return clientapi.SessionEvent{}, fmt.Errorf("event type %q with playback %t", ev.Type, ev.Playback != nil)
	}
	if ev.Phone != nil && ev.Type != EventSourceConnected {
		return clientapi.SessionEvent{}, fmt.Errorf("event type %q with phone", ev.Type)
	}
	ago := int(min(max(ev.DetectedAgo, 0), maxDetectedAgo) / time.Millisecond)
	body := clientapi.SessionEvent{
		EventId:       ev.EventID,
		Session:       session,
		Type:          clientapi.SessionEventType(ev.Type),
		DetectedAgoMs: &ago,
	}
	if p := ev.Pairing; p != nil {
		// The code is never put in the error.
		if !comparisonCodeRE.MatchString(p.ComparisonCode) {
			return clientapi.SessionEvent{}, errors.New("the comparison code is not six digits")
		}
		body.Pairing = &struct {
			AttemptId      common.Id `json:"attemptId"` //nolint:revive // the generated type's field name
			ComparisonCode string    `json:"comparisonCode"`
		}{AttemptId: p.AttemptID, ComparisonCode: p.ComparisonCode}
	}
	if o := ev.Outcome; o != nil {
		out := clientapi.SessionEventPairingOutcomeOutcome(o.Outcome)
		if !out.Valid() {
			return clientapi.SessionEvent{}, fmt.Errorf("unknown pairing outcome %q", o.Outcome)
		}
		body.PairingOutcome = &struct {
			AttemptId common.Id                                   `json:"attemptId"` //nolint:revive // the generated type's field name
			Outcome   clientapi.SessionEventPairingOutcomeOutcome `json:"outcome"`
		}{AttemptId: o.AttemptID, Outcome: out}
	}
	if t := ev.Track; t != nil {
		title, terr := personalText(t.Title, clientapi.RuleSessionEventTrackTitleMaxLength)
		artist, aerr := personalText(t.Artist, clientapi.RuleSessionEventTrackArtistMaxLength)
		if err := errors.Join(terr, aerr); err != nil {
			return clientapi.SessionEvent{}, err
		}
		body.Track = &struct {
			Artist  *string    `json:"artist,omitempty"`
			Title   *string    `json:"title,omitempty"`
			TrackId *common.Id `json:"trackId,omitempty"` //nolint:revive // the generated type's field name
		}{Artist: artist, Title: title}
		if id := t.TrackID; id != (common.Id{}) {
			body.Track.TrackId = &id
		}
	}
	if p := ev.Phone; p != nil {
		name, err := personalText(p.Name, clientapi.RuleSessionEventPhoneNameMaxLength)
		if err != nil {
			return clientapi.SessionEvent{}, err
		}
		body.Phone = &struct {
			Name    *string   `json:"name,omitempty"`
			PhoneId common.Id `json:"phoneId"` //nolint:revive // the generated type's field name
		}{Name: name, PhoneId: p.PhoneID}
	}
	if pb := ev.Playback; pb != nil {
		state := clientapi.SessionEventPlaybackState(pb.State)
		if !state.Valid() {
			return clientapi.SessionEvent{}, fmt.Errorf("unknown playback state %q", pb.State)
		}
		controls := make([]clientapi.SessionEventPlaybackControls, len(pb.Controls))
		for i, c := range pb.Controls {
			controls[i] = clientapi.SessionEventPlaybackControls(c)
			if !controls[i].Valid() {
				return clientapi.SessionEvent{}, fmt.Errorf("unknown control %q", c)
			}
		}
		body.Playback = &struct {
			Controls []clientapi.SessionEventPlaybackControls `json:"controls"`
			State    clientapi.SessionEventPlaybackState      `json:"state"`
		}{Controls: controls, State: state}
	}
	return body, nil
}

// ReportSessionEvent calls reportSessionEvent (IR-PLAY-003, FR-PLAY-011,
// NFR-PLAY-002) with the node credential. 409 session_not_active matches
// ErrSessionNotActive, 409 stale_incarnation IsStaleIncarnation (with the
// answer's details.currentIncarnation from StaleCurrentIncarnation); every
// other failure is non-authoritative.
func (c *Client) ReportSessionEvent(ctx context.Context, credential string, session common.SessionBinding, ev SessionEvent) error {
	if credential == "" {
		return errors.New("report session event: no credential")
	}
	body, err := eventBody(session, ev)
	if err != nil {
		return fmt.Errorf("report session event: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rsp, err := c.api.ReportSessionEventWithResponse(ctx, body, bearerOf(credential))
	if err != nil {
		return callError("report session event", err)
	}
	if rsp.StatusCode() == http.StatusNoContent {
		return nil
	}
	if rsp.StatusCode() == http.StatusConflict {
		if ae := apiError(rsp.StatusCode(), rsp.Body); ae.Code == CodeSessionNotActive {
			return fmt.Errorf("report session event: %w", &sessionNotActiveError{API: ae})
		}
	}
	return answerError("report session event", rsp.StatusCode(), rsp.Body)
}

func bearerOf(credential string) clientapi.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+credential)
		return nil
	}
}
