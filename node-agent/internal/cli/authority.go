package cli

import (
	"context"
	"errors"
	"sync"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// errNotSetUp fails a session call while the node has no server address or
// no pinned server key.
var errNotSetUp = errors.New("the node is not set up: no server address or pinned server key")

// authority is the session Manager's Client API side: a controlclient for
// the server address and pinned key of the current state, rebuilt when they
// change. It never pins a key itself (no trust on first use outside setup).
type authority struct {
	id    *identity.Identity
	state func() state.State

	mu  sync.Mutex
	key string
	c   *controlclient.Client
}

var _ session.Authority = (*authority)(nil)

func (a *authority) client() (*controlclient.Client, error) {
	st := a.state()
	if st.ServerURL == "" || st.ServerFingerprint == "" {
		return nil, errNotSetUp
	}
	key := st.ServerURL + "\n" + st.ServerFingerprint
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.c != nil && a.key == key {
		return a.c, nil
	}
	c, err := controlclient.New(controlclient.Options{
		BaseURL: st.ServerURL, Identity: a.id, PinnedFingerprint: st.ServerFingerprint,
	})
	if err != nil {
		return nil, err
	}
	a.c, a.key = c, key
	return c, nil
}

func (a *authority) RenewAuthority(ctx context.Context, credential string, b common.SessionBinding) (controlclient.AuthorityGrant, error) {
	c, err := a.client()
	if err != nil {
		return controlclient.AuthorityGrant{}, err
	}
	return c.RenewAuthority(ctx, credential, b)
}

func (a *authority) ReportSessionEvent(ctx context.Context, credential string, b common.SessionBinding, ev controlclient.SessionEvent) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	return c.ReportSessionEvent(ctx, credential, b, ev)
}

var _ session.CaptureEventReporter = (*authority)(nil)

// ReportCaptureEvent reports an event of the Bluetooth source through
// reportSessionEvent with its pairing, pairingOutcome or track payload
// (FR-AUDIO-002, FR-AUDIO-016, FR-PLAY-007, IR-PLAY-003). The session's event sender
// gives it the eventId and retries it as every other event.
func (a *authority) ReportCaptureEvent(ctx context.Context, credential string, b common.SessionBinding, ev session.CaptureEvent) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	se := ev.SessionEvent
	if p := ev.Pairing; p != nil {
		se.Pairing = &controlclient.Pairing{AttemptID: p.AttemptID, ComparisonCode: p.ComparisonCode}
	}
	if o := ev.Outcome; o != nil {
		se.Outcome = &controlclient.PairingOutcome{AttemptID: o.AttemptID, Outcome: o.Outcome}
	}
	return c.ReportSessionEvent(ctx, credential, b, se)
}

var _ session.CoverUploader = (*authority)(nil)

// UploadBluetoothCover uploads a song's cover (uploadBluetoothCover,
// FR-AUDIO-023).
func (a *authority) UploadBluetoothCover(ctx context.Context, credential string, sessionID, runtimeID, trackID common.Id, picture []byte) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	return c.UploadBluetoothCover(ctx, credential, sessionID, runtimeID, trackID, picture)
}

// credential is the node credential while the node is paired, else "".
func credential(st func() state.State) func() string {
	return func() string {
		s := st()
		if !s.Paired {
			return ""
		}
		return s.Credential
	}
}
