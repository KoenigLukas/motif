package audio

import (
	"context"
	"errors"
)

// The media path test's client (testSpeakerMediaPath, NFR-AUDIO-002, ADR
// 0120): a snapclient whose ID the server issues for one test and never
// admits to a session. It stays on snapserver's first stream, the silent
// lobby. While its ID is registered here the reconcile leaves it alone and
// never logs the ID.

// TestStatus is what one status of snapserver says about a test client.
type TestStatus struct {
	// Version is snapserver's own version.
	Version string
	// Connected: snapserver lists the client as connected.
	Connected bool
}

// BeginTest registers the test client id; EndTest ends it.
func (m *Manager) BeginTest(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tests[id] = struct{}{}
}

// TestStatus asks snapserver once. It takes no lock of the reconcile and
// works while the engine is not ready.
func (m *Manager) TestStatus(ctx context.Context, id string) (TestStatus, error) {
	st, err := m.client.Status(ctx)
	if err != nil {
		return TestStatus{}, err
	}
	out := TestStatus{Version: st.Server.Snapserver.Version}
	for _, g := range st.Groups {
		for _, c := range g.Clients {
			if c.ID == id {
				out.Connected = c.Connected
			}
		}
	}
	return out, nil
}

// EndTest deletes the client's record, then forgets the ID. When snapserver
// fails, or a client connects after it, the reconcile deletes the record as
// any unknown client's once it is disconnected. A record that never existed
// is not an error.
func (m *Manager) EndTest(ctx context.Context, id string) error {
	defer func() {
		m.mu.Lock()
		delete(m.tests, id)
		m.mu.Unlock()
	}()
	err := m.client.DeleteClient(ctx, id)
	var re *RPCError
	if errors.As(err, &re) {
		return nil // snapserver does not know the client
	}
	return err
}

// addTests adds the registered test clients to ids.
func (m *Manager) addTests(ids map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.tests {
		ids[id] = true
	}
}
