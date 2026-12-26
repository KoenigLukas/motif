package nodes

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const statusIdle = `{"speakerId":"0190a8c0-0000-7000-8000-000000000001","paired":true,"agentVersion":"0.1.0","selectedOutputId":"analog","volume":40,"localSession":null}`

// Verifies: FR-PLAY-008, IR-AUDIO-001 (getNodeStatus is read with the node's
// selected output and volume), IR-PLAY-002 (a 2xx breaking NodeStatus is a
// contract violation)
func TestCallerGetStatus(t *testing.T) {
	withSession := `{"speakerId":"0190a8c0-0000-7000-8000-000000000001","paired":true,"selectedOutputId":null,"volume":0,"localSession":` + localOK + `}`
	cases := []struct {
		name string
		body string
		want FailureKind // 0: accepted
	}{
		{"idle", statusIdle, 0},
		{"with a local session, no output, no agentVersion", withSession, 0},
		{"unregistered", `{"speakerId":null,"paired":false,"selectedOutputId":null,"volume":100,"localSession":null}`, 0},
		{"missing speakerId", `{"paired":true,"selectedOutputId":"analog","volume":40,"localSession":null}`, FailContractViolation},
		{"missing selectedOutputId", `{"speakerId":null,"paired":true,"volume":40,"localSession":null}`, FailContractViolation},
		{"missing localSession", `{"speakerId":null,"paired":true,"selectedOutputId":"analog","volume":40}`, FailContractViolation},
		{"missing volume", `{"speakerId":null,"paired":true,"selectedOutputId":"analog","localSession":null}`, FailContractViolation},
		{"null paired", `{"speakerId":null,"paired":null,"selectedOutputId":"analog","volume":40,"localSession":null}`, FailContractViolation},
		{"volume above 100", strings.Replace(statusIdle, `"volume":40`, `"volume":101`, 1), FailContractViolation},
		{"negative volume", strings.Replace(statusIdle, `"volume":40`, `"volume":-1`, 1), FailContractViolation},
		{"invalid output ID", strings.Replace(statusIdle, `"analog"`, `"a b"`, 1), FailContractViolation},
		{"agentVersion too long", strings.Replace(statusIdle, `"0.1.0"`, `"`+strings.Repeat("v", 65)+`"`, 1), FailContractViolation},
		{"unknown member", strings.Replace(statusIdle, `"volume":40`, `"volume":40,"extra":1`, 1), FailContractViolation},
		{"bad local session", strings.Replace(withSession, `"state":"prepared"`, `"state":"weird"`, 1), FailContractViolation},
		{"error body in a 2xx", `{"error":{"code":"internal_error","message":"m"}}`, FailContractViolation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			n := newFakeNode(t, func(w http.ResponseWriter, r *http.Request) {
				path = r.Method + " " + r.URL.Path
				jsonAnswer(200, tc.body)(w, r)
			})
			c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})
			st, err := c.GetStatus(t.Context(), n.target(t))
			if path != "GET /node/v1/status" {
				t.Errorf("request = %q", path)
			}
			if tc.want == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if k := callKind(t, err); k != tc.want {
				t.Errorf("kind = %v, want %v (%v)", k, tc.want, err)
			}
			if st.SpeakerId != nil || st.LocalSession != nil || st.Volume != 0 {
				t.Errorf("a refused answer returned %+v", st)
			}
		})
	}
}
