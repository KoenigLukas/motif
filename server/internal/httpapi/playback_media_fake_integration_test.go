//go:build integration

package httpapi

import (
	"github.com/google/uuid"
)

// The helpers of fakeMedia that only the integration tests use (the dev
// build lints the untagged files alone).

// set changes the answers under the lock.
func (m *fakeMedia) set(f func(m *fakeMedia)) {
	m.mu.Lock()
	f(m)
	m.mu.Unlock()
}

// openStreams counts the streams Open returned that are not closed.
func (m *fakeMedia) openStreams() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.streams {
		if !s.closed.Load() {
			n++
		}
	}
	return n
}

// currentToken is the token of the session's current item; 0 when none.
func (m *fakeMedia) currentToken(id uuid.UUID) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		return s.token
	}
	return 0
}
