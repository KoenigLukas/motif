package playback

import (
	"time"

	"github.com/google/uuid"
)

// SetSleep keeps when a session is to end by itself (setSleepTimer); the zero
// time: never. It is lost with the session.
func (r *Registry) SetSleep(sessionID uuid.UUID, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state(sessionID).sleepAt = at
}

// Sleep is when a session is to end by itself; false: never.
func (r *Registry) Sleep(sessionID uuid.UUID) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.sleepAt.IsZero() {
		return time.Time{}, false
	}
	return s.sleepAt, true
}
