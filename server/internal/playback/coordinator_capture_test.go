package playback

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// prepareNodeSession carries the capture settings for role capture and never
// for role output.
//
// Verifies: FR-AUDIO-002, FR-AUDIO-016 (D-194)
func TestPrepareSendsCaptureSettingsToTheCaptureNodeOnly(t *testing.T) {
	f := &fakeNodes{timeout: time.Second, outputs: nodes.Outputs{}, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}}
	cs := &nodeapi.CaptureSettings{SourceWaitMs: 120000, ReconnectGraceMs: 60000, DeviceName: "Deck"}
	ps := []Participant{
		{Target: target(1), Role: nodeapi.Capture, OutputID: "analog", Volume: 30, MediaClientID: mediaID(1), Capture: cs},
		{Target: target(2), Role: nodeapi.Output, OutputID: "analog", Volume: 30, MediaClientID: mediaID(2), Capture: cs},
	}
	b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 1}
	for _, r := range NewCoordinator(f, WithMedia("fd00::1", 1704)).Prepare(t.Context(), b, nodeapi.Bluetooth, ps) {
		if r.Outcome != Done {
			t.Fatalf("prepare = %+v", r)
		}
	}
	if got := f.prepared[ps[0].Target.SpeakerID].Capture; got == nil || *got != *cs {
		t.Errorf("capture node got %+v, want %+v", got, cs)
	}
	if got := f.prepared[ps[1].Target.SpeakerID].Capture; got != nil {
		t.Errorf("an output node got capture settings %+v", got)
	}
}
