package session

import (
	"context"
	"errors"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
)

// controlTimeout is how long the phone has to confirm a command (node-api.yaml
// controlBluetoothPlayback).
const controlTimeout = 3 * time.Second

// The refusals of controlBluetoothPlayback beyond the session-binding ones
// and ErrNotCapture.
var (
	// ErrControlUnavailable: the phone is not connected or offers no player
	// (409 control_unavailable).
	ErrControlUnavailable = errors.New("session: the phone takes no command now")
	// ErrPhoneNoResponse: the phone did not confirm in time (504
	// phone_no_response); the command is not sent again.
	ErrPhoneNoResponse = errors.New("session: the phone did not confirm the command")
)

// ControlPlayback applies controlBluetoothPlayback (FR-AUDIO-023, ADR 0125):
// the binding is checked as for AnswerPairing, then one command goes to the
// phone. The lock is not held while the phone answers; a stop ends the wait
// with ErrSessionNotActive, a newer prepare with ErrStaleIncarnation. ctx
// is the request's.
func (m *Manager) ControlPlayback(ctx context.Context, sessionID common.Id, b common.SessionBinding, action nodeapi.BluetoothControl) error {
	m.mu.Lock()
	s, err := m.boundCaptureLocked(sessionID, b)
	if err == nil && (s.stopping || s.cleanup || s.endWhy != "") {
		err = ErrSessionNotActive
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	bound := s.bound
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	defer context.AfterFunc(bound, cancel)()
	err = m.cfg.Bluetooth.Control(ctx, bluetooth.Action(action))
	switch {
	case err == nil:
		return nil
	case errors.Is(context.Cause(bound), ErrStaleIncarnation):
		return ErrStaleIncarnation
	case bound.Err() != nil, errors.Is(err, bluetooth.ErrStopped):
		return ErrSessionNotActive
	case errors.Is(err, bluetooth.ErrNoPlayer), errors.Is(err, bluetooth.ErrSourceGone):
		return ErrControlUnavailable
	case errors.Is(err, bluetooth.ErrNoResponse), errors.Is(err, context.DeadlineExceeded):
		return ErrPhoneNoResponse
	}
	return err
}
