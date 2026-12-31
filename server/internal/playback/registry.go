package playback

import (
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

// DefaultMaxEvents is how many accepted session-event IDs a Registry keeps
// per session for duplicate detection when NewRegistry gets no limit.
const DefaultMaxEvents = 256

// PairingAttempt is the Bluetooth pairing attempt of a session that waits
// for its starter to compare the code (FR-AUDIO-002, PlaybackSession
// bluetoothPairing). Only the starter sees it.
type PairingAttempt struct {
	AttemptID uuid.UUID
	// ComparisonCode is the six-digit code shown on the phone.
	ComparisonCode string
	ExpiresAt      time.Time
	// StarterUserID is the user who started the session.
	StarterUserID uuid.UUID
	// Status is where the attempt stands; the zero value is PairingAwaiting.
	Status PairingStatus
}

// PairingStatus is where a pairing attempt stands (App API
// bluetoothPairing.status, D-194).
type PairingStatus int

const (
	// PairingAwaiting waits for the starter's answer; only then is the
	// attempt answerable.
	PairingAwaiting PairingStatus = iota
	// PairingAccepted means the starter accepted; the phone's user has still
	// to confirm. It lapses with the attempt's ExpiresAt.
	PairingAccepted
	// PairingPaired means the node reported the bond (outcome paired): shown
	// as accepted until the source connects, not dropped at ExpiresAt.
	PairingPaired
	// PairingFailed means the starter declined or the phone declined or gave
	// up; shown until ExpiresAt or a newer attempt.
	PairingFailed
)

// Answerable reports whether the starter can still answer the attempt.
func (s PairingStatus) Answerable() bool { return s == PairingAwaiting }

// maxEndedAttempts is how many ended attempt IDs a session remembers.
const maxEndedAttempts = 32

// sessionState is the in-memory state of one live session.
type sessionState struct {
	skipped []uuid.UUID
	// events is the set of accepted session-event IDs; order holds them
	// oldest first, so the oldest is dropped when the set is full.
	events  map[uuid.UUID]struct{}
	order   []uuid.UUID
	pairing *PairingAttempt
	// compared is the attempt whose comparison the starter accepted, also
	// after its display expired: the phone's user may confirm later than
	// that. Zero when none was accepted, or the attempt failed or was
	// replaced (FR-AUDIO-024).
	compared uuid.UUID
	// phone is what the connected phone of a Bluetooth session, or Spotify,
	// gave (phone.go); zero when there is none.
	phone phoneState
	// ended are the IDs of the session's pairing attempts that are over
	// (expired, replaced, cleared), oldest first in endedOrder, so an answer
	// to one is told from an attempt the server never knew (D-194).
	ended      map[uuid.UUID]struct{}
	endedOrder []uuid.UUID
	// granted is the session incarnation of the last authority grant per
	// member speaker (renewPlaybackAuthority); events bound to an older one
	// are stale (D-067).
	granted map[uuid.UUID]int64
	// grantedAt is the time of the last authority grant per member speaker,
	// on the caller's clock (a monotonic reading with time.Now): the lapse
	// sweep (lapse.go) and the stale local_session_cleared fence compare it
	// (ADR 0078 points 1 and 4).
	grantedAt map[uuid.UUID]time.Time
	// preparedAt is the time the rejoin last sent prepareNodeSession to a
	// member speaker's node (ADR 0078 points 3 and 4), on the grants' clock:
	// a local_session_cleared detected before it, with a grant after it, is
	// stale.
	preparedAt map[uuid.UUID]time.Time
	// uncleared are the speakers taken out of the session whose node has not
	// confirmed that it cleared it (SetUncleared).
	uncleared map[uuid.UUID]unclearedMark
	// lastItemError is the item a file session's last advance skipped, shown
	// until the next advance that skips none (filesource.go).
	lastItemError *ItemError
	// sleepAt is when the session ends by itself (sleep.go); zero: never.
	sleepAt time.Time
}

// unclearedMark is one mark of SetUncleared.
type unclearedMark struct {
	id uint64
	at time.Time
}

// Registry holds the in-memory state of the live sessions, keyed by session
// ID. It is safe for concurrent use. State is created on first use and
// removed by Forget when the session ends.
type Registry struct {
	maxEvents int

	mu       sync.Mutex
	sessions map[uuid.UUID]*sessionState
	marks    uint64 // the last unclearedMark ID
}

// NewRegistry returns an empty Registry that keeps at most maxEvents
// accepted event IDs per session; zero or less means DefaultMaxEvents.
func NewRegistry(maxEvents int) *Registry {
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}
	return &Registry{maxEvents: maxEvents, sessions: make(map[uuid.UUID]*sessionState)}
}

// state returns the state of a session, creating it. Call with mu held.
func (r *Registry) state(id uuid.UUID) *sessionState {
	s, ok := r.sessions[id]
	if !ok {
		s = &sessionState{events: make(map[uuid.UUID]struct{})}
		r.sessions[id] = s
	}
	return s
}

// SetSkipped records the speakers that were offline at the start of a
// session and were not admitted (FR-PLAY-006, PlaybackSession
// skippedSpeakerIds). They never join by themselves (FR-PLAY-012); a place
// that is added or taken out later changes the list with AddSkipped and
// RemoveSkipped.
func (r *Registry) SetSkipped(sessionID uuid.UUID, speakerIDs []uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state(sessionID).skipped = append([]uuid.UUID(nil), speakerIDs...)
}

// AddSkipped records further speakers as skipped: the offline speakers of a
// place added to the session (FR-PLAY-013). One recorded already is ignored.
//
// Call it under the session lock, before the commit. It returns an undo func
// for a change that was not committed: it removes exactly the speakers this
// call added.
func (r *Registry) AddSkipped(sessionID uuid.UUID, speakerIDs ...uuid.UUID) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	added := r.state(sessionID).addSkipped(speakerIDs)
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok {
			s.dropSkipped(added)
		}
	}
}

// RemoveSkipped takes speakers off the skipped ones: they join after all, or
// their place was taken out (FR-PLAY-013). One that is not recorded is
// ignored. It never creates state.
//
// Call it under the session lock, before the commit. It returns an undo func
// for a change that was not committed: it puts exactly the speakers this call
// removed back, at the end of the list.
func (r *Registry) RemoveSkipped(sessionID uuid.UUID, speakerIDs ...uuid.UUID) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return func() {}
	}
	removed := s.dropSkipped(speakerIDs)
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok {
			s.addSkipped(removed)
		}
	}
}

// addSkipped appends the speakers that are not skipped yet and returns them.
// Called with r.mu held.
func (s *sessionState) addSkipped(ids []uuid.UUID) (added []uuid.UUID) {
	for _, id := range ids {
		if !slices.Contains(s.skipped, id) {
			s.skipped = append(s.skipped, id)
			added = append(added, id)
		}
	}
	return added
}

// dropSkipped removes the speakers that are skipped and returns them. Called
// with r.mu held.
func (s *sessionState) dropSkipped(ids []uuid.UUID) (dropped []uuid.UUID) {
	s.skipped = slices.DeleteFunc(s.skipped, func(id uuid.UUID) bool {
		if !slices.Contains(ids, id) {
			return false
		}
		dropped = append(dropped, id)
		return true
	})
	return dropped
}

// Skipped returns a copy of the skipped speakers of a session in the order
// they were set; an empty, non-nil slice when there are none.
func (r *Registry) Skipped(sessionID uuid.UUID) []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return []uuid.UUID{}
	}
	return append([]uuid.UUID{}, s.skipped...)
}

// AcceptEvent records a session-event ID and reports whether it is new;
// false means the event was accepted before and is a duplicate. Only the
// newest IDs are kept (the Registry's limit); an ID older than those counts
// as new again, which the incarnation check of the caller fences (D-067).
func (r *Registry) AcceptEvent(sessionID, eventID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	if _, seen := s.events[eventID]; seen {
		return false
	}
	if len(s.order) >= r.maxEvents {
		delete(s.events, s.order[0])
		s.order = s.order[1:]
	}
	s.events[eventID] = struct{}{}
	s.order = append(s.order, eventID)
	return true
}

// EventSeen reports whether a session-event ID was accepted before. It never
// creates state.
func (r *Registry) EventSeen(sessionID, eventID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return false
	}
	_, seen := s.events[eventID]
	return seen
}

// DropEvent removes an accepted session-event ID again, for an event whose
// change could not be stored, so the node's retry is applied. It never
// creates state.
func (r *Registry) DropEvent(sessionID, eventID uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return
	}
	if _, seen := s.events[eventID]; !seen {
		return
	}
	delete(s.events, eventID)
	for i, id := range s.order {
		if id == eventID {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

// SetGranted records an authority grant to a member speaker's node at the
// given time (renewPlaybackAuthority, D-067, ADR 0078 point 1): the time of
// every grant, and the session incarnation it names. The incarnation keeps
// the higher value, so a grant answered out of order never lowers it; the
// time is the latest grant's.
//
// It returns an undo func for a change that was not committed: it restores
// the previous values, unless a later grant replaced them meanwhile.
func (r *Registry) SetGranted(sessionID, speakerID uuid.UUID, incarnation int64, at time.Time) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	if s.granted == nil {
		s.granted = make(map[uuid.UUID]int64)
		s.grantedAt = make(map[uuid.UUID]time.Time)
	}
	prevAt, hadAt := s.grantedAt[speakerID]
	s.grantedAt[speakerID] = at
	prev, had := s.granted[speakerID]
	raised := incarnation > prev
	if raised {
		s.granted[speakerID] = incarnation
	}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		s, ok := r.sessions[sessionID]
		if !ok {
			return
		}
		if cur, ok := s.grantedAt[speakerID]; ok && cur.Equal(at) {
			if hadAt {
				s.grantedAt[speakerID] = prevAt
			} else {
				delete(s.grantedAt, speakerID)
			}
		}
		if !raised || s.granted[speakerID] != incarnation {
			return
		}
		if had {
			s.granted[speakerID] = prev
		} else {
			delete(s.granted, speakerID)
		}
	}
}

// GrantedAt returns the time of the last authority grant to a member
// speaker's node; false when it got none. It never creates state.
func (r *Registry) GrantedAt(sessionID, speakerID uuid.UUID) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return time.Time{}, false
	}
	at, ok := s.grantedAt[speakerID]
	return at, ok
}

// SetPrepared records the time the rejoin sent a member speaker's node its
// prepareNodeSession again (ADR 0078 point 3). Call it under the session lock
// with the session live, so an ended session never gets state again.
func (r *Registry) SetPrepared(sessionID, speakerID uuid.UUID, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	if s.preparedAt == nil {
		s.preparedAt = make(map[uuid.UUID]time.Time)
	}
	s.preparedAt[speakerID] = at
}

// PreparedAt returns the time of the rejoin's last prepare of a member
// speaker's node; false when the rejoin never prepared it (only the start
// did). It never creates state.
func (r *Registry) PreparedAt(sessionID, speakerID uuid.UUID) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return time.Time{}, false
	}
	at, ok := s.preparedAt[speakerID]
	return at, ok
}

// StaleClear reports whether a local_session_cleared the member's node
// detected at detected is stale (ADR 0078 point 4): only when the rejoin
// prepared the node again after the detection and the node was granted
// since that prepare. With no re-prepare since the start, a clear is never
// stale, so a grant answered while the node cleared never hides the clear.
func (r *Registry) StaleClear(sessionID, speakerID uuid.UUID, detected time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return false
	}
	prepared, ok := s.preparedAt[speakerID]
	if !ok || !detected.Before(prepared) {
		return false
	}
	granted, ok := s.grantedAt[speakerID]
	return ok && !granted.Before(prepared)
}

// Granted returns the session incarnation of the last authority grant to a
// member speaker's node; false when it got none. It never creates state.
func (r *Registry) Granted(sessionID, speakerID uuid.UUID) (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return 0, false
	}
	inc, ok := s.granted[speakerID]
	return inc, ok
}

// ForgetMember clears what the registry holds about one member that leaves a
// live session (FR-PLAY-013): its grants and the rejoin's prepare time, so a
// speaker that joins again starts without them.
//
// Call it under the session lock, before the commit: a grant takes the same
// lock and a member row, so none can come between. (After the commit the
// speaker could have joined again, and its new grant would be cleared.) It
// returns an undo func for a change that was not committed: it restores each
// value unless a later one replaced it meanwhile. It never creates state. The
// mark of SetUncleared stays: it is about the node, not the membership.
func (r *Registry) ForgetMember(sessionID, speakerID uuid.UUID) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return func() {}
	}
	// A session's maps are never replaced once made, so the undo funcs can
	// hold them.
	undos := []func(){takeEntry(s.granted, speakerID), takeEntry(s.grantedAt, speakerID), takeEntry(s.preparedAt, speakerID)}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, u := range undos {
			u()
		}
	}
}

// takeEntry deletes the entry of k and returns a func that puts it back
// unless k has an entry again. Call both with the registry's mu held.
func takeEntry[V any](m map[uuid.UUID]V, k uuid.UUID) (undo func()) {
	prev, had := m[k]
	delete(m, k)
	return func() {
		if _, again := m[k]; had && !again {
			m[k] = prev
		}
	}
}

// SetUncleared marks a speaker taken out of the live session at the given
// time: its node may still hold the session of that membership. When the
// speaker joins the same session again, the node's session ID tells the two
// apart no more, only the mark does (FR-PLAY-013): while it is set, the
// node's renewals and events are not the new membership's, and the rejoin
// stops the session on the node before it prepares it. ConfirmCleared and
// ReportCleared remove it, and Forget with the session.
//
// Call it under the session lock, before the commit and so before the stop
// call. It returns the mark's ID, never 0, and an undo func for a change that
// was not committed: it puts the previous mark back unless a later one
// replaced this one.
func (r *Registry) SetUncleared(sessionID, speakerID uuid.UUID, at time.Time) (mark uint64, undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	if s.uncleared == nil {
		s.uncleared = make(map[uuid.UUID]unclearedMark)
	}
	prev, had := s.uncleared[speakerID]
	r.marks++
	id := r.marks
	s.uncleared[speakerID] = unclearedMark{id: id, at: at}
	return id, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case s.uncleared[speakerID].id != id:
		case had:
			s.uncleared[speakerID] = prev
		default:
			delete(s.uncleared, speakerID)
		}
	}
}

// Uncleared returns the speaker's mark of SetUncleared; 0 when there is
// none. It never creates state.
func (r *Registry) Uncleared(sessionID, speakerID uuid.UUID) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return 0
	}
	return s.uncleared[speakerID].id
}

// ConfirmCleared removes the given mark: the node confirmed the stop, or its
// status shows that it does not hold the session. A later mark stays, since
// the answer to an older call says nothing about it.
func (r *Registry) ConfirmCleared(sessionID, speakerID uuid.UUID, mark uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[sessionID]; ok && s.uncleared[speakerID].id == mark {
		delete(s.uncleared, speakerID)
	}
}

// ReportCleared removes the speaker's mark because its node reported at
// detected that it cleared the session. A report from before the mark was set
// leaves it: the node may have been prepared again in between.
func (r *Registry) ReportCleared(sessionID, speakerID uuid.UUID, detected time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[sessionID]; ok && !detected.Before(s.uncleared[speakerID].at) {
		delete(s.uncleared, speakerID)
	}
}

// markEnded remembers an attempt as over; it reports whether it was new.
// Called with r.mu held.
func (s *sessionState) markEnded(id uuid.UUID) bool {
	if _, ok := s.ended[id]; ok {
		return false
	}
	if s.ended == nil {
		s.ended = map[uuid.UUID]struct{}{}
	}
	s.ended[id] = struct{}{}
	s.endedOrder = append(s.endedOrder, id)
	if len(s.endedOrder) > maxEndedAttempts {
		delete(s.ended, s.endedOrder[0])
		s.endedOrder = s.endedOrder[1:]
	}
	return true
}

// unmarkEnded undoes a markEnded that returned true.
func (s *sessionState) unmarkEnded(id uuid.UUID) {
	if _, ok := s.ended[id]; !ok {
		return
	}
	delete(s.ended, id)
	for i, e := range s.endedOrder {
		if e == id {
			s.endedOrder = append(s.endedOrder[:i:i], s.endedOrder[i+1:]...)
			break
		}
	}
}

// SetPairing records the current pairing attempt of a session, replacing an
// earlier one, which is then over (AttemptEnded). The undo func restores the
// earlier attempt for a change that was not committed, unless another
// attempt replaced this one meanwhile.
func (r *Registry) SetPairing(sessionID uuid.UUID, a PairingAttempt) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	prev := s.pairing
	marked := prev != nil && prev.AttemptID != a.AttemptID && s.markEnded(prev.AttemptID)
	compared := s.compared
	if compared != a.AttemptID {
		s.compared = uuid.Nil
	}
	s.pairing = &a
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.pairing != nil && s.pairing.AttemptID == a.AttemptID {
			s.pairing, s.compared = prev, compared
			if marked {
				s.unmarkEnded(prev.AttemptID)
			}
		}
	}
}

// Pairing returns the current pairing attempt of a session; false when there
// is none or it expired at now (an expired attempt is dropped and is then
// over, except one the node reported paired, which stays until the source
// connects).
func (r *Registry) Pairing(sessionID uuid.UUID, now time.Time) (PairingAttempt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.pairing == nil {
		return PairingAttempt{}, false
	}
	if s.pairing.Status != PairingPaired && !now.Before(s.pairing.ExpiresAt) {
		s.markEnded(s.pairing.AttemptID)
		s.pairing = nil
		return PairingAttempt{}, false
	}
	return *s.pairing, true
}

// AttemptEnded reports whether the session remembers the attempt as over:
// expired, replaced or cleared (D-194). An attempt still current is not
// ended, and one never reported is not either.
func (r *Registry) AttemptEnded(sessionID, attemptID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok {
		return false
	}
	_, ended := s.ended[attemptID]
	return ended
}

// SetPairingStatus moves the current attempt, if it is the given one, to
// status and reports whether that changed it. With onlyAnswerable it moves
// an attempt still awaiting the starter's answer only (the starter's own
// answer); a node's outcome moves any current attempt. The undo func is
// never nil.
func (r *Registry) SetPairingStatus(sessionID, attemptID uuid.UUID, status PairingStatus, onlyAnswerable bool) (bool, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.pairing == nil || s.pairing.AttemptID != attemptID || s.pairing.Status == status ||
		(onlyAnswerable && !s.pairing.Status.Answerable()) {
		return false, func() {}
	}
	prev, compared := s.pairing.Status, s.compared
	s.pairing.Status = status
	if status == PairingAccepted || status == PairingPaired {
		s.compared = attemptID
	}
	return true, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.pairing != nil && s.pairing.AttemptID == attemptID && s.pairing.Status == status {
			s.pairing.Status, s.compared = prev, compared
		}
	}
}

// Compared reports whether the starter accepted a comparison in the session
// that did not fail and was not replaced since (FR-AUDIO-024).
func (r *Registry) Compared(sessionID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	return ok && s.compared != uuid.Nil
}

// NotCompared takes back the accepted comparison of an attempt the node
// reports as failed or expired, also one that is no longer shown. The undo
// func is never nil.
func (r *Registry) NotCompared(sessionID, attemptID uuid.UUID) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.compared != attemptID {
		return func() {}
	}
	s.compared = uuid.Nil
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.compared == uuid.Nil {
			s.compared = attemptID
		}
	}
}

// ClearPairing removes the pairing attempt of a session if it is the given
// attempt and reports whether it did, so a late answer to an older attempt
// cannot clear a newer one. The attempt is then over.
func (r *Registry) ClearPairing(sessionID, attemptID uuid.UUID) bool {
	ok, _ := r.ClearPairingUndo(sessionID, attemptID)
	return ok
}

// ClearPairingUndo is ClearPairing that also returns an undo func putting the
// attempt back for a change that was not committed, unless another attempt
// was set meanwhile. The func is never nil.
func (r *Registry) ClearPairingUndo(sessionID, attemptID uuid.UUID) (bool, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.pairing == nil || s.pairing.AttemptID != attemptID {
		return false, func() {}
	}
	prev := s.pairing
	s.pairing = nil
	marked := s.markEnded(attemptID)
	return true, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.pairing == nil {
			s.pairing = prev
			if marked {
				s.unmarkEnded(attemptID)
			}
		}
	}
}

// Forget removes all state of a session; the session ended.
func (r *Registry) Forget(sessionID uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionID)
}

// Len returns the number of sessions with state.
func (r *Registry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions)
}
