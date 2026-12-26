package nodes

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

var (
	sessID    = uuid.MustParse("0190a8c0-0000-7000-8000-000000000011")
	runtimeID = uuid.MustParse("0190a8c0-0000-7000-8000-000000000012")
	attemptID = uuid.MustParse("0190a8c0-0000-7000-8000-000000000013")
	otherID   = uuid.MustParse("0190a8c0-0000-7000-8000-0000000000ff")
)

func binding() common.SessionBinding {
	return common.SessionBinding{SessionId: sessID, RuntimeId: runtimeID, Incarnation: 3}
}

func prepareReq() nodeapi.PrepareSessionRequest {
	return nodeapi.PrepareSessionRequest{
		Session: binding(), Role: nodeapi.Output, SourceKind: nodeapi.File,
		OutputId: "analog", Volume: 40, Transport: nodeapi.SessionTransport{Engine: nodeapi.Snapcast, EngineVersion: nodeapi.N0310, Host: "motif.local", Port: 1704, MediaClientId: "00112233445566778899aabbccddeeff", Session: binding()},
	}
}

const (
	bindingJSON = `{"sessionId":"0190a8c0-0000-7000-8000-000000000011","runtimeId":"0190a8c0-0000-7000-8000-000000000012","incarnation":3}`
	localOK     = `{"session":` + bindingJSON + `,"role":"output","state":"prepared","authorityRemainingMs":null}`
)

// sessionCall is one method under test, reduced to "call and return the error".
type sessionCall struct {
	name string
	// ok is a body the method accepts.
	ok   string
	call func(c *Caller, t Target) error
	// wantReq is the method, path and body the node must receive.
	wantReq string
}

func sessionCalls(t *testing.T) []sessionCall {
	ctx := t.Context()
	idle := 55
	return []sessionCall{
		{"PrepareSession", localOK, func(c *Caller, tg Target) error {
			_, err := c.PrepareSession(ctx, tg, prepareReq())
			return err
		}, `POST /node/v1/sessions {"session":` + bindingJSON + `,"role":"output","sourceKind":"file","outputId":"analog","volume":40,"transport":{"engine":"snapcast","engineVersion":"0.31.0","host":"motif.local","port":1704,"mediaClientId":"00112233445566778899aabbccddeeff","session":` + bindingJSON + `}}`},
		{"StopSession", `{"sessionId":"` + sessID.String() + `","result":"cleared"}`, func(c *Caller, tg Target) error {
			_, err := c.StopSession(ctx, tg, sessID, &idle)
			return err
		}, `POST /node/v1/sessions/` + sessID.String() + `/stop {"idleVolume":55}`},
		{"SetVolume", `{"volume":30}`, func(c *Caller, tg Target) error {
			b := binding()
			_, err := c.SetVolume(ctx, tg, nodeapi.VolumeRequest{Volume: 30, Session: &b})
			return err
		}, `POST /node/v1/volume {"volume":30,"session":` + bindingJSON + `}`},
		{"AnswerBluetoothPairing", `{"attemptId":"` + attemptID.String() + `","result":"accepted"}`, func(c *Caller, tg Target) error {
			_, err := c.AnswerBluetoothPairing(ctx, tg, sessID, attemptID, nodeapi.AnswerBluetoothPairingJSONRequestBody{Session: binding(), Accept: true})
			return err
		}, `POST /node/v1/sessions/` + sessID.String() + `/bluetooth-pairing/` + attemptID.String() + ` {"session":` + bindingJSON + `,"accept":true}`},
		{"TestMediaPath", `{"mediaPort":"reachable","mediaClientVersion":"0.31.0","streamReceived":true}`, func(c *Caller, tg Target) error {
			_, err := c.TestMediaPath(ctx, tg, nodeapi.MediaPathTestRequest{Host: "motif.local", Port: 1704, MediaClientId: "00112233445566778899aabbccddeeff"})
			return err
		}, `POST /node/v1/media-path-test {"host":"motif.local","port":1704,"mediaClientId":"00112233445566778899aabbccddeeff"}`},
		{"ControlBluetoothPlayback", `{"action":"next"}`, func(c *Caller, tg Target) error {
			return c.ControlBluetoothPlayback(ctx, tg, sessID, nodeapi.ControlBluetoothPlaybackJSONRequestBody{Session: binding(), Action: nodeapi.Next})
		}, `POST /node/v1/sessions/` + sessID.String() + `/bluetooth-control {"session":` + bindingJSON + `,"action":"next"}`},
	}
}

// sameRequest compares "METHOD path JSON" strings, the JSON by value.
func sameRequest(got, want string) bool {
	g, w := strings.SplitN(got, " ", 3), strings.SplitN(want, " ", 3)
	if len(g) != 3 || len(w) != 3 || g[0] != w[0] || g[1] != w[1] {
		return false
	}
	var gv, wv any
	return json.Unmarshal([]byte(g[2]), &gv) == nil && json.Unmarshal([]byte(w[2]), &wv) == nil && reflect.DeepEqual(gv, wv)
}

// Verifies: IR-PLAY-002, NFR-AUDIO-003 (each call carries its binding and
// parameters), FR-SEC-002 (control key presented)
func TestCallerSessionSuccess(t *testing.T) {
	for _, sc := range sessionCalls(t) {
		t.Run(sc.name, func(t *testing.T) {
			var got string
			n := newFakeNode(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
				jsonAnswer(200, sc.ok)(w, r)
			})
			c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})
			if err := sc.call(c, n.target(t)); err != nil {
				t.Fatal(err)
			}
			if !sameRequest(got, sc.wantReq) {
				t.Errorf("request = %q\nwant      %q", got, sc.wantReq)
			}
		})
	}
}

// Verifies: IR-PLAY-002 (every failure kind of a node call), NFR-PLAY-002
func TestCallerSessionFailures(t *testing.T) {
	cases := []struct {
		name string
		h    http.HandlerFunc
		want FailureKind
	}{
		{"error body in a 2xx", jsonAnswer(200, `{"error":{"code":"speaker_busy","message":"m"}}`), FailContractViolation},
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "ok")
		}, FailContractViolation},
		{"empty object", jsonAnswer(200, `{}`), FailContractViolation},
		{"unknown member", jsonAnswer(200, `{"volume":30,"extra":1}`), FailContractViolation},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) }, FailContractViolation},
		{"error status without envelope", jsonAnswer(500, `oops`), FailContractViolation},
		{"error status, not JSON", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) }, FailContractViolation},
		{"node error", jsonAnswer(409, `{"error":{"code":"speaker_busy","message":"busy"}}`), FailNodeError},
	}
	for _, sc := range sessionCalls(t) {
		for _, tc := range cases {
			t.Run(sc.name+"/"+tc.name, func(t *testing.T) {
				n := newFakeNode(t, tc.h)
				c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})
				err := sc.call(c, n.target(t))
				var ce *CallError
				if !errors.As(err, &ce) || ce.Kind != tc.want || ce.Operation == "" {
					t.Fatalf("error = %#v, want kind %v", err, tc.want)
				}
			})
		}
	}
}

// Verifies: NFR-PLAY-002 (the call is bounded by the node-call limit),
// FR-SEC-002 (a wrong key fails before a request byte is sent), IR-PLAY-002
// (unreachable)
func TestCallerSessionTimeoutWrongKeyUnreachable(t *testing.T) {
	for _, sc := range sessionCalls(t) {
		t.Run(sc.name+"/timeout", func(t *testing.T) {
			n := newFakeNode(t, func(_ http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			})
			start := time.Now()
			err := sc.call(NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 200 * time.Millisecond}), n.target(t))
			if k := callKind(t, err); k != FailTimeout {
				t.Errorf("kind = %v, want timeout (%v)", k, err)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("call took %v", d)
			}
		})
		t.Run(sc.name+"/wrong key", func(t *testing.T) {
			n := newFakeNode(t, jsonAnswer(200, sc.ok))
			tg := n.target(t)
			tg.Identity = "sha256:" + strings.Repeat("0", 64)
			err := sc.call(NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second}), tg)
			if k := callKind(t, err); k != FailWrongKey {
				t.Errorf("kind = %v, want wrong_key (%v)", k, err)
			}
			if n.requests.Load() != 0 {
				t.Errorf("node saw %d requests, want none", n.requests.Load())
			}
		})
		t.Run(sc.name+"/no address", func(t *testing.T) {
			if k := callKind(t, sc.call(NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: time.Second}), Target{})); k != FailUnreachable {
				t.Errorf("kind = %v, want unreachable", k)
			}
		})
	}
}

// Verifies: IR-PLAY-002, NFR-AUDIO-003 (a 2xx that contradicts the request
// is a contract violation)
func TestCallerSessionContradictingAnswers(t *testing.T) {
	other := strings.ReplaceAll(bindingJSON, "000000000011", "0000000000ff")
	lowInc := strings.ReplaceAll(bindingJSON, `"incarnation":3`, `"incarnation":2`)
	cases := []struct {
		name string
		call func(c *Caller, t Target) error
		body string
	}{
		{"prepare names another session", sessionCalls(t)[0].call, `{"session":` + other + `,"role":"output","state":"prepared"}`},
		{"prepare names another incarnation", sessionCalls(t)[0].call, `{"session":` + lowInc + `,"role":"output","state":"prepared"}`},
		{"prepare names another role", sessionCalls(t)[0].call, `{"session":` + bindingJSON + `,"role":"capture","state":"prepared"}`},
		{"prepare unknown state", sessionCalls(t)[0].call, `{"session":` + bindingJSON + `,"role":"output","state":"weird"}`},
		{"prepare binding lacks incarnation", sessionCalls(t)[0].call, `{"session":{"sessionId":"` + sessID.String() + `","runtimeId":"` + runtimeID.String() + `"},"role":"output","state":"prepared"}`},
		{"prepare authority out of range", sessionCalls(t)[0].call, `{"session":` + bindingJSON + `,"role":"output","state":"playing","authorityRemainingMs":99999}`},
		{"stop for another session", sessionCalls(t)[1].call, `{"sessionId":"` + otherID.String() + `","result":"cleared"}`},
		{"stop result not cleared", sessionCalls(t)[1].call, `{"sessionId":"` + sessID.String() + `","result":"pending"}`},
		{"volume out of range", sessionCalls(t)[2].call, `{"volume":101}`},
		{"pairing for another attempt", sessionCalls(t)[3].call, `{"attemptId":"` + otherID.String() + `","result":"accepted"}`},
		{"pairing unknown result", sessionCalls(t)[3].call, `{"attemptId":"` + attemptID.String() + `","result":"maybe"}`},
		{"control names another action", sessionCalls(t)[5].call, `{"action":"pause"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := newFakeNode(t, jsonAnswer(200, tc.body))
			err := tc.call(NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second}), n.target(t))
			if k := callKind(t, err); k != FailContractViolation {
				t.Errorf("kind = %v, want contract_violation (%v)", k, err)
			}
		})
	}
}

// Verifies: FR-AUDIO-008, FR-PLAY-002 (cleanup_failed is a node error with
// status 500), NFR-PLAY-001 (a busy refusal keeps its details)
func TestCallerSessionDocumentedNodeErrors(t *testing.T) {
	c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})

	n := newFakeNode(t, jsonAnswer(500, `{"error":{"code":"cleanup_failed","message":"could not clear"}}`))
	_, err := c.StopSession(t.Context(), n.target(t), sessID, nil)
	var ce *CallError
	if !errors.As(err, &ce) || ce.Kind != FailNodeError || ce.Code != "cleanup_failed" || ce.Status != 500 {
		t.Errorf("stop error = %#v", err)
	}

	n = newFakeNode(t, jsonAnswer(409, `{"error":{"code":"speaker_busy","message":"busy","details":{"speakerIds":["0190a8c0-0000-7000-8000-000000000001"]}}}`))
	_, err = c.PrepareSession(t.Context(), n.target(t), prepareReq())
	if !errors.As(err, &ce) || ce.Kind != FailNodeError || ce.Code != "speaker_busy" || ce.Status != 409 {
		t.Fatalf("prepare error = %#v", err)
	}
	if ce.Details == nil || ce.Details.SpeakerIds == nil || len(*ce.Details.SpeakerIds) != 1 {
		t.Errorf("details = %+v, want one speaker ID", ce.Details)
	}

	n = newFakeNode(t, jsonAnswer(409, `{"error":{"code":"stale_incarnation","message":"old","details":{"currentIncarnation":7}}}`))
	_, err = c.SetVolume(t.Context(), n.target(t), nodeapi.VolumeRequest{Volume: 10})
	if !errors.As(err, &ce) || ce.Code != "stale_incarnation" || ce.Details == nil || ce.Details.CurrentIncarnation == nil || *ce.Details.CurrentIncarnation != 7 {
		t.Errorf("volume error = %#v", err)
	}

	n = newFakeNode(t, jsonAnswer(404, `{"error":{"code":"not_found","message":"no attempt"}}`))
	_, err = c.AnswerBluetoothPairing(t.Context(), n.target(t), sessID, attemptID, nodeapi.AnswerBluetoothPairingJSONRequestBody{Session: binding(), Accept: true})
	if !errors.As(err, &ce) || ce.Code != "not_found" || ce.Status != 404 {
		t.Errorf("pairing error = %#v", err)
	}
}
