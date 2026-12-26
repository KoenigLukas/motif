package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// PairingResult is the outcome the node reports for a Bluetooth pairing
// attempt: paired or declined.
type PairingResult = nodeapi.AnswerBluetoothPairing200JSONResponseBodyResult

// PrepareSession calls prepareNodeSession (IR-PLAY-002, NFR-AUDIO-003). A 2xx
// answer that names another session, runtime, incarnation or role than the
// request is a contract violation.
func (c *Caller) PrepareSession(ctx context.Context, t Target, req nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error) {
	const op = "prepareNodeSession"
	var out nodeapi.LocalSession
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.PrepareNodeSession(ctx, req)
	}, func(body []byte) error {
		var err error
		if out, err = decodeLocalSession(body); err != nil {
			out = nodeapi.LocalSession{}
			return err
		}
		if out.Session != req.Session || out.Role != req.Role {
			out = nodeapi.LocalSession{}
			return errors.New("the answer does not match the session binding or role of the request")
		}
		return nil
	})
	return out, err
}

// StopSession calls stopNodeSession for sessionID. idleVolume (nil: none) is
// the level the node applies once cleared. A 2xx answer for another session
// is a contract violation. A node that cannot clean up answers a node error
// with the code cleanup_failed (FR-AUDIO-008).
func (c *Caller) StopSession(ctx context.Context, t Target, sessionID uuid.UUID, idleVolume *int) (nodeapi.StopSessionResult, error) {
	const op = "stopNodeSession"
	var out nodeapi.StopSessionResult
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.StopNodeSession(ctx, sessionID, nodeapi.StopSessionRequest{IdleVolume: idleVolume})
	}, func(body []byte) error {
		if err := decodeRequired(body, &out, "sessionId", "result"); err != nil {
			out = nodeapi.StopSessionResult{}
			return err
		}
		if !out.Result.Valid() {
			out = nodeapi.StopSessionResult{}
			return errors.New("result is not cleared")
		}
		if out.SessionId != sessionID {
			out = nodeapi.StopSessionResult{}
			return errors.New("the answer names another session")
		}
		return nil
	})
	return out, err
}

// SetVolume calls setNodeVolume. The answer is the level the node applied.
func (c *Caller) SetVolume(ctx context.Context, t Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error) {
	const op = "setNodeVolume"
	var out nodeapi.NodeVolume
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.SetNodeVolume(ctx, req)
	}, func(body []byte) error {
		if err := decodeRequired(body, &out, "volume"); err != nil {
			out = nodeapi.NodeVolume{}
			return err
		}
		if out.Volume < common.RulePercentMinimum || out.Volume > common.RulePercentMaximum {
			out = nodeapi.NodeVolume{}
			return errors.New("volume is outside 0..100")
		}
		return nil
	})
	return out, err
}

// AnswerBluetoothPairing calls answerBluetoothPairing: the starter's decision
// on a pairing attempt of the session. A 2xx answer for another attempt, a
// result that is neither accepted nor declined, or accepted after a declined
// request is a contract violation.
func (c *Caller) AnswerBluetoothPairing(ctx context.Context, t Target, sessionID, attemptID uuid.UUID,
	req nodeapi.AnswerBluetoothPairingJSONRequestBody) (PairingResult, error) {
	const op = "answerBluetoothPairing"
	var result PairingResult
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.AnswerBluetoothPairing(ctx, sessionID, attemptID, req)
	}, func(body []byte) error {
		var w struct {
			AttemptID uuid.UUID     `json:"attemptId"`
			Result    PairingResult `json:"result"`
		}
		if err := decodeRequired(body, &w, "attemptId", "result"); err != nil {
			return err
		}
		if !w.Result.Valid() {
			return errors.New("result is neither accepted nor declined")
		}
		if w.AttemptID != attemptID {
			return errors.New("the answer names another pairing attempt")
		}
		if !req.Accept && w.Result == nodeapi.Accepted {
			return errors.New("the node accepted after a declined request")
		}
		result = w.Result
		return nil
	})
	return result, err
}

// ControlBluetoothPlayback calls controlBluetoothPlayback: a command for the
// phone of a Bluetooth session. A nil error means the phone confirmed it
// (previous: it was sent). A 2xx answer for another action is a contract
// violation.
func (c *Caller) ControlBluetoothPlayback(ctx context.Context, t Target, sessionID uuid.UUID,
	req nodeapi.ControlBluetoothPlaybackJSONRequestBody) error {
	const op = "controlBluetoothPlayback"
	return c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.ControlBluetoothPlayback(ctx, sessionID, req)
	}, func(body []byte) error {
		var w struct {
			Action nodeapi.BluetoothControl `json:"action"`
		}
		if err := decodeRequired(body, &w, "action"); err != nil {
			return err
		}
		if w.Action != req.Action {
			return errors.New("the answer names another action")
		}
		return nil
	})
}

// decodeRequired decodes body strictly into v and checks that every named
// top-level member is present and not null (the generated structs cannot tell
// a missing member from a zero one).
func decodeRequired(body []byte, v any, required ...string) error {
	if err := strictDecode(body, v); err != nil {
		return err
	}
	return requireMembers(body, required...)
}

func requireMembers(body []byte, required ...string) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return err
	}
	for _, k := range required {
		if v, ok := m[k]; !ok || string(v) == "null" {
			return fmt.Errorf("lacks the required member %q", k)
		}
	}
	return nil
}

// decodeLocalSession reads a LocalSession body: required members present
// (also in the binding), known role and state, authorityRemainingMs within
// 0..35000 or null.
func decodeLocalSession(body []byte) (nodeapi.LocalSession, error) {
	var s nodeapi.LocalSession
	if err := decodeRequired(body, &s, "session", "role", "state"); err != nil {
		return nodeapi.LocalSession{}, err
	}
	var w struct {
		Session json.RawMessage `json:"session"`
	}
	if err := json.Unmarshal(body, &w); err != nil {
		return nodeapi.LocalSession{}, err
	}
	if err := requireMembers(w.Session, "sessionId", "runtimeId", "incarnation"); err != nil {
		return nodeapi.LocalSession{}, fmt.Errorf("session: %w", err)
	}
	switch {
	case !s.Role.Valid():
		return nodeapi.LocalSession{}, errors.New("unknown role")
	case !s.State.Valid():
		return nodeapi.LocalSession{}, errors.New("unknown state")
	case s.Session.Incarnation < 0:
		return nodeapi.LocalSession{}, errors.New("negative incarnation")
	case s.AuthorityRemainingMs != nil && (*s.AuthorityRemainingMs < nodeapi.RuleLocalSessionAuthorityRemainingMsMinimum || *s.AuthorityRemainingMs > nodeapi.RuleLocalSessionAuthorityRemainingMsMaximum):
		return nodeapi.LocalSession{}, errors.New("authorityRemainingMs is out of range")
	}
	return s, nil
}
