package playback

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// scriptedPrepares answers the prepares one after another with errs, the
// last one repeated, and records what each call carried.
type scriptedPrepares struct {
	fakeNodes
	errs      []error
	captures  []nodeapi.CaptureSettings
	deadlines []time.Time
}

func (f *scriptedPrepares) PrepareSession(ctx context.Context, _ nodes.Target, req nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error) {
	deadline, _ := ctx.Deadline()
	f.captures, f.deadlines = append(f.captures, *req.Capture), append(f.deadlines, deadline)
	return nodeapi.LocalSession{Session: req.Session, Role: req.Role}, f.errs[min(len(f.captures), len(f.errs))-1]
}

// Verifies: FR-AUDIO-024 (ADR 0143 point 9: a node that does not know the
// remembered phones is prepared once more without them, and only for exactly
// that refusal), NFR-PLAY-002 (both calls share one bound)
func TestPrepareAnOlderNodeWithoutPhones(t *testing.T) {
	refusal := func(status int, code errcode.Code, fields string) error {
		e := &nodes.CallError{Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: status, Code: string(code), Details: &common.ErrorDetails{}}
		if err := json.Unmarshal([]byte(`{"fields":[`+fields+`]}`), e.Details); err != nil {
			t.Fatal(err)
		}
		return e
	}
	const phones = `{"field":"/capture/phones","problem":"unknown_member"}`
	older := refusal(400, errcode.ValidationFailed, phones)
	noDetails := &nodes.CallError{Kind: nodes.FailNodeError, Status: 400, Code: string(errcode.ValidationFailed)}
	for _, tc := range []struct {
		name  string
		errs  []error
		calls int
		want  Outcome
	}{
		{"knows them", []error{nil}, 1, Done},
		{"refuses only them", []error{older, nil}, 2, Done},
		{"refuses the second prepare the same way", []error{older}, 2, Refused},
		{"refuses the second prepare as busy", []error{older, refusal(409, errcode.SpeakerBusy, "")}, 2, Refused},
		{"does not answer the second prepare", []error{older, &nodes.CallError{Kind: nodes.FailTimeout}}, 2, Unknown},
		{"another problem of them", []error{refusal(400, errcode.ValidationFailed, `{"field":"/capture/phones","problem":"invalid_type"}`)}, 1, Refused},
		{"another unknown member", []error{refusal(400, errcode.ValidationFailed, `{"field":"/capture/other","problem":"unknown_member"}`)}, 1, Refused},
		{"a second problem beside them", []error{refusal(400, errcode.ValidationFailed, phones+`,{"field":"/volume","problem":"out_of_range"}`)}, 1, Refused},
		{"no field named", []error{refusal(400, errcode.ValidationFailed, "")}, 1, Refused},
		{"no details", []error{noDetails}, 1, Refused},
		{"another code", []error{refusal(400, errcode.OutputUnknown, phones)}, 1, Refused},
		{"another status", []error{refusal(409, errcode.ValidationFailed, phones)}, 1, Refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &scriptedPrepares{fakeNodes: fakeNodes{timeout: time.Second}, errs: tc.errs}
			cs := &nodeapi.CaptureSettings{SourceWaitMs: 120000, ReconnectGraceMs: 60000, DeviceName: "Deck"}
			cs.Phones = &struct {
				Known   []common.Id `json:"known"`
				Starter []common.Id `json:"starter"`
			}{Known: []common.Id{{7}}, Starter: []common.Id{{7}}}
			sent := *cs
			p := Participant{Target: target(1), Role: nodeapi.Capture, OutputID: "analog", MediaClientID: mediaID(1), Capture: cs}
			b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 1}
			got := NewCoordinator(f).Prepare(t.Context(), b, nodeapi.Bluetooth, []Participant{p})
			if got[0].Outcome != tc.want || len(f.captures) != tc.calls {
				t.Fatalf("%d prepares, result %+v, want %d and outcome %v", len(f.captures), got[0], tc.calls, tc.want)
			}
			if f.captures[0] != sent || *cs != sent {
				t.Errorf("first prepare = %+v, settings after it %+v, want %+v", f.captures[0], *cs, sent)
			}
			if tc.calls == 2 {
				without := sent
				without.Phones = nil
				if f.captures[1] != without || f.deadlines[1] != f.deadlines[0] {
					t.Errorf("second prepare = %+v until %v, want %+v until %v", f.captures[1], f.deadlines[1], without, f.deadlines[0])
				}
			}
		})
	}
}
