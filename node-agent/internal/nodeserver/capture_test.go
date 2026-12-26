package nodeserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

const attemptA = "0193a5f2-7c1e-4b2a-9f00-3c4d5e6f00a1"

// captureJSON is a valid capture prepare for sessA, changed by mod.
func captureJSON(mod func(body, capture map[string]any)) string {
	c := map[string]any{"sourceWaitMs": 120000, "reconnectGraceMs": 60000, "deviceName": "Küche"}
	return prepareJSON(func(b, _ map[string]any) {
		b["role"], b["sourceKind"], b["capture"] = "capture", "bluetooth", c
		if mod != nil {
			mod(b, c)
		}
	})
}

func phoneID(t *testing.T, s string) bluetooth.PhoneID {
	t.Helper()
	var id common.Id
	if err := id.UnmarshalText([]byte(s)); err != nil {
		t.Fatal(err)
	}
	return bluetooth.PhoneID(id)
}

func capturing(f *fakeSessions) func(*Options) {
	f.capture = true
	return withFake(f, nil)
}

// Verifies: IR-AUDIO-002, FR-SEC-001 (node-api.yaml 1.2.0): capture is
// required for role capture and not allowed for role output, and its
// fields are checked against CaptureSettings; nothing is prepared.
func TestPrepareCaptureValidation(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), capturing(f))
	cases := []struct {
		name           string
		body           string
		field, problem string
	}{
		{"capture missing", captureJSON(func(b, _ map[string]any) { delete(b, "capture") }), "/capture", "required"},
		{"capture on an output", prepareJSON(func(b, _ map[string]any) {
			b["capture"] = map[string]any{"sourceWaitMs": 120000, "reconnectGraceMs": 60000, "deviceName": "x"}
		}), "/capture", "not_allowed"},
		{"capture not an object", captureJSON(func(b, _ map[string]any) { b["capture"] = "yes" }), "/capture", "invalid_type"},
		{"unknown member", captureJSON(func(_, c map[string]any) { c["pin"] = "0000" }), "/capture/pin", "unknown_member"},
		{"source wait short", captureJSON(func(_, c map[string]any) { c["sourceWaitMs"] = 999 }), "/capture/sourceWaitMs", "out_of_range"},
		{"source wait long", captureJSON(func(_, c map[string]any) { c["sourceWaitMs"] = 600001 }), "/capture/sourceWaitMs", "out_of_range"},
		{"grace missing", captureJSON(func(_, c map[string]any) { delete(c, "reconnectGraceMs") }), "/capture/reconnectGraceMs", "required"},
		{"grace fraction", captureJSON(func(_, c map[string]any) { c["reconnectGraceMs"] = 1500.5 }), "/capture/reconnectGraceMs", "invalid_type"},
		{"name empty", captureJSON(func(_, c map[string]any) { c["deviceName"] = "" }), "/capture/deviceName", "out_of_range"},
		{"name long", captureJSON(func(_, c map[string]any) { c["deviceName"] = strings.Repeat("ä", 65) }), "/capture/deviceName", "out_of_range"},
		{"name null", captureJSON(func(_, c map[string]any) { c["deviceName"] = nil }), "/capture/deviceName", "invalid_type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := h.ctl(t, http.MethodPost, "/sessions", tc.body)
			wantError(t, code, raw, 400, codeValidationFailed, tc.field)
			if p := problemOf(t, raw); p != tc.problem {
				t.Errorf("problem %q, want %q (%s)", p, tc.problem, raw)
			}
		})
	}
	if n, _, _ := f.calls(); n != 0 {
		t.Errorf("%d prepares reached the session", n)
	}
}

// Verifies: FR-PLAY-004, FR-AUDIO-001 (ADR 0077): a node with a Bluetooth
// controller prepares the capture role with its settings and the media
// transport (a capture node outputs too); one without answers
// role_unsupported.
func TestPrepareCapture(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), capturing(f))
	name := strings.Repeat("ä", 64)
	code, raw := h.ctl(t, http.MethodPost, "/sessions", captureJSON(func(_, c map[string]any) { c["deviceName"] = name }))
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	f.mu.Lock()
	got := f.prepared[0]
	f.mu.Unlock()
	want := session.CaptureParams{SourceWait: 120 * time.Second, ReconnectGrace: 60 * time.Second, DeviceName: name}
	if got.Role != nodeapi.Capture || got.Capture == nil || *got.Capture != want || got.Media.OutputID != "analog" || got.Media.Port != 1704 {
		t.Fatalf("request %+v %+v", got, got.Capture)
	}

	// Verifies: FR-AUDIO-024
	for i, tc := range []struct {
		phones any
		want   *bluetooth.Phones
	}{
		{map[string]any{"known": []string{attemptA, sessA}, "starter": []string{sessA}}, &bluetooth.Phones{
			Known:   []bluetooth.PhoneID{phoneID(t, attemptA), phoneID(t, sessA)},
			Starter: []bluetooth.PhoneID{phoneID(t, sessA)},
		}},
		{map[string]any{"known": []string{}, "starter": []string{}}, &bluetooth.Phones{Known: []bluetooth.PhoneID{}, Starter: []bluetooth.PhoneID{}}},
	} {
		if code, raw := h.ctl(t, http.MethodPost, "/sessions", captureJSON(func(_, c map[string]any) { c["phones"] = tc.phones })); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		f.mu.Lock()
		if p := f.prepared[i+1].Capture.Phones; !reflect.DeepEqual(p, tc.want) {
			t.Errorf("phones %v, want %v", p, tc.want)
		}
		f.mu.Unlock()
	}

	plain := startWith(t, pairedStatus(), withFake(&fakeSessions{}, nil))
	code, raw = plain.ctl(t, http.MethodPost, "/sessions", captureJSON(nil))
	wantError(t, code, raw, 400, codeRoleUnsupported, "")
}

func answerPath(sess string) string { return "/sessions/" + sess + "/bluetooth-pairing/" + attemptA }

func answerJSON(accept bool, sess string, inc int) string {
	raw, _ := json.Marshal(map[string]any{"accept": accept, "session": binding(sess, inc)})
	return string(raw)
}

// Verifies: FR-AUDIO-002 (answerBluetoothPairing): the answer reaches the
// session with the path's session and attempt and the body's binding;
// accepted and declined are answered as the contract says, and the
// session's refusals map to 404 not_found, 409 pairing_attempt_expired,
// 409 session_not_active and 409 stale_incarnation.
func TestAnswerBluetoothPairing(t *testing.T) {
	for _, accept := range []bool{true, false} {
		f := &fakeSessions{}
		h := startWith(t, pairedStatus(), capturing(f))
		code, raw := h.ctl(t, http.MethodPost, answerPath(sessA), answerJSON(accept, sessA, 3))
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		var res nodeapi.AnswerBluetoothPairing200JSONResponse
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&res); err != nil || res.AttemptId.String() != attemptA ||
			(res.Result == nodeapi.Accepted) != accept || !res.Result.Valid() {
			t.Fatalf("body %s: %v", raw, err)
		}
		f.mu.Lock()
		a := f.answers[0]
		f.mu.Unlock()
		if a.sessionID.String() != sessA || a.attempt.String() != attemptA || a.binding.Incarnation != 3 || a.accept != accept {
			t.Fatalf("answer %+v", a)
		}
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{session.ErrAttemptUnknown, 404, codeNotFound},
		{session.ErrNotCapture, 404, codeNotFound},
		{session.ErrAttemptOver, 409, codePairingAttemptExpired},
		{session.ErrSessionNotActive, 409, codeSessionNotActive},
		{session.ErrStaleIncarnation, 409, codeStaleIncarnation},
		{errors.New("bus gone"), 500, codeInternalError},
	} {
		t.Run(tc.code+" "+tc.err.Error(), func(t *testing.T) {
			h := startWith(t, pairedStatus(), capturing(&fakeSessions{answerErr: tc.err}))
			code, raw := h.ctl(t, http.MethodPost, answerPath(sessA), answerJSON(true, sessA, 3))
			wantError(t, code, raw, tc.status, tc.code, "")
		})
	}
}

// Verifies: IR-AUDIO-002, FR-SEC-001, NFR-AUDIO-003: answerBluetoothPairing
// validates its body (accept and the binding required) and is refused to
// an unpaired node (403) and a foreign key (401), with nothing reaching
// the session.
func TestAnswerBluetoothPairingRefused(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), capturing(f))
	for _, tc := range []struct{ name, body, field, problem string }{
		{"accept missing", `{"session":` + mustJSON(binding(sessA, 3)) + `}`, "/accept", "required"},
		{"accept null", `{"accept":null,"session":` + mustJSON(binding(sessA, 3)) + `}`, "/accept", "invalid_type"},
		{"accept a string", `{"accept":"yes","session":` + mustJSON(binding(sessA, 3)) + `}`, "/accept", "invalid_type"},
		{"session missing", `{"accept":true}`, "/session", "required"},
		{"binding bad", `{"accept":true,"session":{"sessionId":"x","runtimeId":"` + runtimeA + `","incarnation":1}}`, "/session/sessionId", "invalid_format"},
		{"unknown member", `{"accept":true,"code":"123456","session":` + mustJSON(binding(sessA, 3)) + `}`, "/code", "unknown_member"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := h.ctl(t, http.MethodPost, answerPath(sessA), tc.body)
			wantError(t, code, raw, 400, codeValidationFailed, tc.field)
			if p := problemOf(t, raw); p != tc.problem {
				t.Errorf("problem %q, want %q", p, tc.problem)
			}
		})
	}
	unpaired := startWith(t, Status{SpeakerID: testSpeakerID, PinnedControllerFingerprint: "pinned"}, capturing(f))
	code, raw := unpaired.ctl(t, http.MethodPost, answerPath(sessA), answerJSON(true, sessA, 3))
	wantError(t, code, raw, 403, codeForbidden, "")
	code, raw = h.do(t, h.client(mustIdentity(t).TLSCertificate()), http.MethodPost, answerPath(sessA), "application/json", []byte(answerJSON(true, sessA, 3)))
	if code != 401 {
		t.Fatalf("foreign key: %d %s", code, raw)
	}
	f.mu.Lock()
	n := len(f.answers)
	f.mu.Unlock()
	if n != 0 {
		t.Errorf("%d answers reached the session", n)
	}
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// Verifies: FR-AUDIO-023 (controlBluetoothPlayback answers the action once
// confirmed and maps each refusal of the session to its code and status).
func TestControlBluetoothPlaybackAnswers(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), capturing(f))
	body, _ := json.Marshal(map[string]any{"action": "resume", "session": binding(sessA, 3)})
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{nil, 200, ""},
		{session.ErrControlUnavailable, 409, codeControlUnavailable},
		{session.ErrPhoneNoResponse, 504, codePhoneNoResponse},
		{session.ErrSessionNotActive, 409, codeSessionNotActive},
		{session.ErrStaleIncarnation, 409, codeStaleIncarnation},
		{session.ErrNotCapture, 404, codeNotFound},
		{errors.New("D-Bus"), 500, codeInternalError},
	} {
		f.mu.Lock()
		f.controlErr = c.err
		f.mu.Unlock()
		code, raw := h.ctl(t, http.MethodPost, "/sessions/"+sessA+"/bluetooth-control", string(body))
		if c.err == nil {
			if code != c.status || !bytes.Contains(raw, []byte(`"action":"resume"`)) {
				t.Errorf("%d %s", code, raw)
			}
			continue
		}
		wantError(t, code, raw, c.status, c.code, "")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.controls) != 7 || f.controls[0] != nodeapi.Resume {
		t.Errorf("sent %v", f.controls)
	}
}
