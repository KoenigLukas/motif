package playback

import (
	"github.com/google/uuid"
)

// The file source's state in server memory: the lastItemError of a file
// session. The media position and the natural end come from the Engine
// (ADR 0073 point 5), not from the wall clock (the simulated source of
// ADR 0054 and ADR 0066 is gone).

// ItemError is the lastItemError of a file session (PlaybackSession.file,
// IR-AUDIO-003): the queue position, file name and title tag ("" for
// none, ADR 0096) of an item that failed its check on open and was skipped,
// and the contract's code (unreadable, unsupported or corrupt). It never
// holds a host path.
type ItemError struct {
	Position int
	FileName string
	Title    string
	Code     string
}

// SetLastItemError records the item the last advance of a file session
// skipped, or clears it (nil) after an advance that skipped none. It returns
// an undo func for a change that was not committed: it restores the
// previous value, unless a later call replaced this one meanwhile.
func (r *Registry) SetLastItemError(sessionID uuid.UUID, e *ItemError) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(sessionID)
	prev := s.lastItemError
	var set *ItemError
	if e != nil {
		c := *e
		set = &c
	}
	s.lastItemError = set
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.lastItemError == set {
			s.lastItemError = prev
		}
	}
}

// LastItemError returns the item the last advance of a file session
// skipped; false when there is none. It never creates state.
func (r *Registry) LastItemError(sessionID uuid.UUID) (ItemError, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.lastItemError == nil {
		return ItemError{}, false
	}
	return *s.lastItemError, true
}
