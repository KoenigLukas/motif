package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Playback authority and node-side session events (A5.2; client-api.yaml
// renewPlaybackAuthority and reportSessionEvent, node-api.yaml
// answerBluetoothPairing). NFR-AUDIO-006, FR-AUDIO-008, D-067, IR-PLAY-003.

const (
	// maxAuthorityMs is the hard bound of a grant (D-067), whatever the answer
	// says: AuthorityGrant.validForMs maximum in client-api.yaml.
	maxAuthorityMs = clientapi.RuleAuthorityGrantValidForMsMaximum
	// authorityPoll is how often the loop looks again while it cannot call
	// (the node is offline) so that going offline and back needs no wake-up.
	authorityPoll = 20 * time.Millisecond
)

var (
	sessionEventTypes     = clientapi.RuleSessionEventTypeEnum
	pairingOutcomes       = clientapi.RuleSessionEventPairingOutcomeOutcomeEnum
	comparisonCodePattern = clientapi.RuleSessionEventPairingComparisonCode
)

// minCallTimeout is the floor of the bound on one authority or event call and on
// a call before the first heartbeat: a shortened heartbeat period must not make a
// TLS handshake time out. A renewal is still bounded by the deadline it would
// extend.
const minCallTimeout = 2 * time.Second

func callTimeout(period time.Duration) time.Duration { return max(period, minCallTimeout) }

// startAuthorityLocked starts the authority loop of a freshly prepared
// session. The caller holds n.mu.
func (n *Node) startAuthorityLocked(s *localSession) {
	if n.runCtx == nil || n.stopped || n.runCtx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(n.runCtx)
	s.cancelAuth = cancel
	s.grantBy = time.Now().Add(maxAuthorityMs * time.Millisecond)
	n.authWG.Add(1)
	go func() {
		defer n.authWG.Done()
		n.authorityLoop(ctx, s)
	}()
}

// muteAndClearLocked ends the session on the node's side: it mutes and drops
// it (FR-AUDIO-008). The caller holds n.mu and checked that n.sess is s.
func (n *Node) muteAndClearLocked(s *localSession, why string) {
	s.muted = true
	switch {
	case why == "authority expired":
		n.endUploadLocked(simclient.UploadAuthorityExpired)
	case strings.Contains(why, "session_not_active"):
		n.endUploadLocked(simclient.UploadAuthorityRefused)
	}
	n.logLocked("warning", fmt.Sprintf("session %s muted and cleared: %s", s.sessionID, why))
	n.clearSessionLocked()
}

// expireLocked ends a session whose authority ran out and reports it with
// local_session_cleared, as the agent does (D-268). The caller holds n.mu and
// checked that n.sess is s.
func (n *Node) expireLocked(s *localSession, why string) {
	n.enqueueEventLocked(s, "local_session_cleared", time.Now())
	n.muteAndClearLocked(s, why)
}

// authorityLoop obtains and renews the authority of s until the session
// ends. It never extends the deadline except from a fresh pre-send reading
// of the node's own clock (NFR-AUDIO-006, D-067), and when the deadline
// passes, or none was granted by grantBy, it mutes and clears, whatever the
// network does (FR-AUDIO-008).
func (n *Node) authorityLoop(ctx context.Context, s *localSession) {
	next := time.Now() // the first call goes out at once
	for {
		n.mu.Lock()
		if n.sess != s || ctx.Err() != nil {
			n.mu.Unlock()
			return
		}
		deadline := s.authorityDeadline
		canCall := n.mode != modeOffline && n.credential != "" && n.adoption != "rejected"
		now := time.Now() // monotonic, like the deadline
		end := deadline
		if deadline.IsZero() {
			end = s.grantBy
		}
		if !now.Before(end) {
			n.expireLocked(s, "authority expired")
			n.mu.Unlock()
			return
		}
		n.mu.Unlock()

		if canCall && !now.Before(next) {
			next = n.renewOnce(ctx, s)
			continue
		}
		wait := authorityPoll
		if canCall {
			wait = next.Sub(now)
		}
		wait = min(wait, end.Sub(now))
		t := time.NewTimer(max(wait, time.Millisecond))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// renewOnce makes one renewPlaybackAuthority call and returns when the loop
// calls next.
func (n *Node) renewOnce(ctx context.Context, s *localSession) time.Time {
	n.mu.Lock()
	client, epoch, credential := n.client, n.epoch, n.credential
	period := time.Duration(n.intervalSecs) * n.cfg.unit
	deadline := s.authorityDeadline
	ref := binding{s.sessionID, s.runtimeID, s.incarnation}.ref()
	retry := n.cfg.unit // retry after a failed call: one "second"
	n.mu.Unlock()

	// no_renewal (FEAT-062): the node stays online but asks for nothing, so
	// the grant runs out at its deadline. The rule is never consumed.
	if n.hasFault("renewPlaybackAuthority", simclient.FaultNoRenewal) {
		return time.Now().Add(retry)
	}

	bearer, fault := n.bearer("renewPlaybackAuthority", credential)
	body, _ := json.Marshal(map[string]string{"sessionId": ref.SessionID, "runtimeId": ref.RuntimeID})

	// The monotonic reading before sending: the deadline is this plus validForMs.
	sentAt := time.Now()
	timeout := callTimeout(period)
	if !deadline.IsZero() {
		timeout = min(timeout, deadline.Sub(sentAt))
	}
	cctx, cancel := context.WithTimeout(ctx, max(timeout, time.Millisecond))
	defer cancel()
	resp, err := client.RenewPlaybackAuthorityWithBodyWithResponse(cctx, "application/json", bytes.NewReader(body), bearer)
	status := 0
	if err == nil {
		status = resp.StatusCode()
	}
	n.recordSession(epoch, "renewPlaybackAuthority", fault, status, err, &ref)
	if err != nil {
		return time.Now().Add(retry)
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sess != s || ctx.Err() != nil {
		return time.Now().Add(retry) // the session ended meanwhile: the answer is moot
	}
	switch {
	case status == http.StatusOK && resp.JSON200 != nil &&
		resp.JSON200.SessionId.String() == s.sessionID && resp.JSON200.RuntimeId.String() == s.runtimeID &&
		resp.JSON200.ValidForMs > 0 && resp.JSON200.RenewWithinMs > 0:
		g := resp.JSON200
		valid := time.Duration(min(g.ValidForMs, maxAuthorityMs)) * time.Millisecond
		newDeadline := sentAt.Add(valid)
		if g.Incarnation > 0 && int64(g.Incarnation) > s.incarnation {
			s.incarnation = int64(g.Incarnation)
		}
		if !time.Now().Before(newDeadline) { // the answer came too late to be of any use
			n.expireLocked(s, "grant arrived after its validity")
			return time.Time{}
		}
		first := s.authorityDeadline.IsZero()
		s.authorityDeadline = newDeadline
		// The node plays only while its media client runs (the agent's state
		// with a handle): with a receiver, from the join of this session's
		// client on (clientStartedLocked), not while an earlier one is still held.
		want := n.wantReceiverLocked()
		playing := !s.outputDown && (n.cfg.mediaReceiver == "" ||
			(n.recvHave != nil && want != nil && *n.recvHave == *want))
		s.muted = !playing
		s.state = simclient.SessionMuted
		if playing {
			s.state = simclient.SessionPlaying
		}
		if first {
			n.logLocked("info", "session "+s.sessionID+": authority granted")
		}
		n.syncReceiverLocked() // joins after the first grant; a failed join is an output fault
		// "Within renewWithinMs": renew at half of it, so one lost call still
		// leaves a retry before the bound.
		return time.Now().Add(time.Duration(g.RenewWithinMs) * time.Millisecond / 2)
	case status == http.StatusConflict && errCodeOf(resp.Body) == string(errcode.SessionNotActive):
		n.muteAndClearLocked(s, "the server answered session_not_active")
		return time.Time{}
	}
	return time.Now().Add(retry)
}

// errCodeOf reads the error code of an error envelope.
func errCodeOf(body []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Error.Code
}

// ---- events (control interface "Emit event") ----

// ControlError is a refusal of a control action with the HTTP status to answer.
type ControlError struct {
	Status int
	Msg    string
}

func (e *ControlError) Error() string { return e.Msg }

func newControlErr(status int, format string, a ...any) *ControlError {
	return &ControlError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

func newID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// EmitEvent sends one reportSessionEvent for the current session with a fresh
// eventId (or the requested one, to resend an earlier event). The server's
// answer is in the result; 409 session_not_active mutes and clears.
func (n *Node) EmitEvent(ev simclient.Event) (simclient.EventResult, error) {
	switch {
	case !slices.Contains(sessionEventTypes, ev.Type):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "unknown event type %q", ev.Type)
	case ev.DetectedAgoMs < clientapi.RuleSessionEventDetectedAgoMsMinimum || ev.DetectedAgoMs > clientapi.RuleSessionEventDetectedAgoMsMaximum:
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "detectedAgoMs must be between %d and %d",
			clientapi.RuleSessionEventDetectedAgoMsMinimum, clientapi.RuleSessionEventDetectedAgoMsMaximum)
	case ev.EventID != "" && !uuidPattern.MatchString(ev.EventID):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "eventId is not a UUID")
	case ev.AttemptID != "" && !uuidPattern.MatchString(ev.AttemptID):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "attemptId is not a UUID")
	case ev.ComparisonCode != "" && !comparisonCodePattern.MatchString(ev.ComparisonCode):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "comparisonCode must be six digits")
	}
	track := ev.Type == "bluetooth_track_changed"
	requested := ev.Type == "bluetooth_pairing_requested"
	ended := ev.Type == "bluetooth_pairing_ended"
	pairing := requested || ended
	playback := ev.Type == "bluetooth_playback_changed"
	switch {
	case !track && (ev.Title != "" || ev.Artist != "" || ev.TrackID != ""):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "title, artist and trackId belong to bluetooth_track_changed")
	case ev.TrackID != "" && !uuidPattern.MatchString(ev.TrackID):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "trackId is not a UUID")
	case playback != (ev.Playback != nil):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "playback is required for bluetooth_playback_changed and belongs to no other type")
	case playback && !validPlayback(*ev.Playback):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "playback needs state playing or paused and each control at most once")
	case ev.Phone != nil && ev.Type != "source_connected":
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "phone belongs to source_connected")
	case ev.Phone != nil && !uuidPattern.MatchString(ev.Phone.PhoneID):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "phone.phoneId is not a UUID")
	case ev.Phone != nil && utf8.RuneCountInString(ev.Phone.Name) > clientapi.RuleSessionEventPhoneNameMaxLength:
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "phone.name has at most %d characters", clientapi.RuleSessionEventPhoneNameMaxLength)
	case utf8.RuneCountInString(ev.Title) > clientapi.RuleSessionEventTrackTitleMaxLength:
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "title has at most %d characters", clientapi.RuleSessionEventTrackTitleMaxLength)
	case utf8.RuneCountInString(ev.Artist) > clientapi.RuleSessionEventTrackArtistMaxLength:
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "artist has at most %d characters", clientapi.RuleSessionEventTrackArtistMaxLength)
	case !pairing && (ev.AttemptID != "" || ev.ComparisonCode != "" || ev.Outcome != ""):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "attemptId, comparisonCode and outcome belong to the bluetooth_pairing events")
	case requested && ev.Outcome != "":
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "outcome belongs to bluetooth_pairing_ended")
	case ended && ev.ComparisonCode != "":
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "comparisonCode belongs to bluetooth_pairing_requested")
	case ended && ev.AttemptID == "":
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "bluetooth_pairing_ended needs an attemptId")
	case ended && !slices.Contains(pairingOutcomes, ev.Outcome):
		return simclient.EventResult{}, newControlErr(http.StatusBadRequest, "outcome must be paired, failed or expired")
	}

	n.mu.Lock()
	s := n.sess
	var b binding
	switch {
	case s != nil:
		b = binding{s.sessionID, s.runtimeID, s.incarnation}
	case ev.Type == "local_session_cleared" && n.lastCleared != nil:
		// The test asks for the event of a session the node already cleared:
		// it carries that session's last binding (FR-AUDIO-008, FR-PLAY-011).
		b = *n.lastCleared
	default:
		n.mu.Unlock()
		return simclient.EventResult{}, newControlErr(http.StatusConflict, "the node holds no session")
	}
	switch {
	case n.mode == modeOffline:
		n.mu.Unlock()
		return simclient.EventResult{}, newControlErr(http.StatusConflict, "the node is offline")
	case n.credential == "":
		n.mu.Unlock()
		return simclient.EventResult{}, newControlErr(http.StatusConflict, "the node has no credential")
	case (pairing || track || playback || ev.Phone != nil) && (s == nil || s.role != simclient.RoleCapture):
		n.mu.Unlock()
		return simclient.EventResult{}, newControlErr(http.StatusConflict, "only a capture session emits a bluetooth event")
	}
	res := simclient.EventResult{EventID: ev.EventID}
	if res.EventID == "" {
		res.EventID = newID()
	}
	body := eventBody(res.EventID, ev.Type, int64(ev.DetectedAgoMs), b)
	ref := b.ref()
	if track {
		song := map[string]string{} // empty: the phone gives no song
		if ev.Title != "" {
			song["title"] = ev.Title
		}
		if ev.Artist != "" {
			song["artist"] = ev.Artist
		}
		if ev.TrackID != "" {
			song["trackId"] = ev.TrackID
		}
		body["track"] = song
		s.trackID = ev.TrackID
	}
	if ev.Phone != nil {
		phone := map[string]string{"phoneId": ev.Phone.PhoneID}
		if ev.Phone.Name != "" {
			phone["name"] = ev.Phone.Name
		}
		body["phone"] = phone
	}
	if playback {
		s.playback = clonePlayback(ev.Playback)
		delete(s.asked, ev.Playback.State)
		body["playback"] = clonePlayback(ev.Playback)
	}
	if ev.Type == "source_disconnected" && s != nil {
		// The phone is gone: it takes no control until it reports again.
		s.playback, s.trackID, s.asked = nil, "", nil
	}
	if requested {
		id, code := ev.AttemptID, ev.ComparisonCode
		if id == "" {
			id = newID()
		}
		if code == "" {
			code = fmt.Sprintf("%06d", rand.IntN(1_000_000)) //nolint:gosec // a simulated comparison code
		}
		res.AttemptID, res.ComparisonCode = id, code
		body["pairing"] = map[string]string{"attemptId": id, "comparisonCode": code}
		// The attempt exists from now on, whatever the answer to the event is;
		// a new one replaces the pending one (ADR 0077).
		if _, known := s.attempts[id]; !known {
			if s.pairing != nil && s.pairing.Result == "" {
				s.pairing.Result = simclient.PairingReplaced
			}
			s.pairing = &simclient.PairingAttempt{AttemptID: id, ComparisonCode: code}
			if s.attempts == nil {
				s.attempts = map[string]*simclient.PairingAttempt{}
			}
			s.attempts[id] = s.pairing
		}
	}
	if ended {
		res.AttemptID = ev.AttemptID
		body["pairingOutcome"] = map[string]string{"attemptId": ev.AttemptID, "outcome": ev.Outcome}
		// An attempt that is over takes no more answers.
		if a := s.attempts[ev.AttemptID]; a != nil && a.Result == "" {
			a.Result = simclient.PairingEnded
		}
	}
	n.mu.Unlock()
	// Sent at once and once, outside the node's own event queue: the test
	// is the source and resends an eventId itself.
	status, raw, err := n.postEvent(ref, ev.Type, body, 0)
	res.Status = status
	if err != nil {
		res.Error = err.Error()
	}
	if err == nil && status == http.StatusConflict && errCodeOf(raw) == string(errcode.SessionNotActive) {
		n.mu.Lock()
		if s != nil && n.sess == s {
			n.muteAndClearLocked(s, "the server answered session_not_active to an event")
		}
		n.mu.Unlock()
	}
	return res, nil
}

// postEvent sends one reportSessionEvent with body, bounded by timeout (zero:
// the call bound), and journals it. It returns the status and the answer body.
func (n *Node) postEvent(ref simclient.SessionRef, typ string, body map[string]any, timeout time.Duration) (int, []byte, error) {
	n.mu.Lock()
	client, epoch, credential := n.client, n.epoch, n.credential
	if timeout <= 0 {
		timeout = callTimeout(time.Duration(n.intervalSecs) * n.cfg.unit)
	}
	runCtx := n.runCtx
	n.mu.Unlock()
	if runCtx == nil {
		runCtx = context.Background()
	}

	bearer, fault := n.bearer("reportSessionEvent", credential)
	raw, _ := json.Marshal(body)
	cctx, cancel := context.WithTimeout(runCtx, timeout)
	defer cancel()
	status := 0
	var answer []byte
	resp, err := client.ReportSessionEventWithBodyWithResponse(cctx, "application/json", bytes.NewReader(raw), bearer)
	if err == nil {
		status, answer = resp.StatusCode(), resp.Body
	}
	n.recordEntry(epoch, "reportSessionEvent", fault, status, err, &ref, nil, typ)
	return status, answer, err
}

// ---- Node API: answerBluetoothPairing ----

func (a *api) answerPairing(r *http.Request) (any, *apiError) {
	sid, attempt := r.PathValue("sessionId"), r.PathValue("attemptId")
	if !uuidPattern.MatchString(sid) {
		return nil, malformedPath("sessionId")
	}
	if !uuidPattern.MatchString(attempt) {
		return nil, malformedPath("attemptId")
	}
	noteSession(r, simclient.SessionRef{SessionID: sid})
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "session", "accept")
	var b binding
	if raw, ok := obj["session"]; !ok {
		problems = append(problems, fieldProblem{Field: "/session", Problem: "required"})
	} else if p := checkBinding(raw, "/session"); len(p) > 0 {
		problems = append(problems, p...)
	} else {
		b = parseBinding(raw)
		noteSession(r, b.ref())
	}
	var accept bool
	if raw, ok := obj["accept"]; !ok {
		problems = append(problems, fieldProblem{Field: "/accept", Problem: "required"})
	} else if err := json.Unmarshal(raw, &accept); err != nil || isNull(raw) {
		problems = append(problems, fieldProblem{Field: "/accept", Problem: "invalid_type"})
	}
	if len(problems) > 0 {
		return nil, invalid(problems)
	}

	n := a.n
	n.mu.Lock()
	defer n.mu.Unlock()
	// A path session other than the bound one follows the binding rules.
	if b.sessionID != sid {
		return nil, fail(errcode.SessionNotActive, "The node holds no such session.")
	}
	if aerr := n.bindingProblemLocked(b); aerr != nil {
		return nil, aerr
	}
	p := n.sess.attempts[attempt]
	switch {
	case p == nil:
		return nil, fail(errcode.NotFound, "The node never reported this pairing attempt.")
	case p.Result != "":
		return nil, fail(errcode.PairingAttemptExpired, "The pairing attempt is over.")
	}
	n.sess.incarnation = b.incarnation // stored only for an answered call
	p.Result = simclient.PairingDeclined
	if accept {
		p.Result = simclient.PairingAccepted
	}
	n.logLocked("info", "pairing attempt answered: "+p.Result)
	return map[string]any{"attemptId": attempt, "result": p.Result}, nil
}

// EndAttempt ends the pending pairing attempt as its 30-second limit would
// ("End attempt"): an answer to it is then 409 pairing_attempt_expired. It
// sends no event; a test sends bluetooth_pairing_ended itself.
func (n *Node) EndAttempt(attemptID string) error {
	if !uuidPattern.MatchString(attemptID) {
		return newControlErr(http.StatusBadRequest, "attemptId is not a UUID")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sess == nil {
		return newControlErr(http.StatusConflict, "the node holds no session")
	}
	a := n.sess.attempts[attemptID]
	switch {
	case a == nil:
		return newControlErr(http.StatusNotFound, "the node never reported this attempt")
	case a.Result != "":
		return newControlErr(http.StatusConflict, "the attempt is not pending")
	}
	a.Result = simclient.PairingEnded
	n.logLocked("info", "pairing attempt ended: "+attemptID)
	return nil
}
