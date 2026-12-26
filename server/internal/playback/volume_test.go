package playback

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

type volumeFake struct {
	answer func(t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error)
}

func (f volumeFake) Timeout() time.Duration { return time.Second }
func (f volumeFake) SetVolume(_ context.Context, t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error) {
	return f.answer(t, req)
}

// Verifies: IR-AUDIO-001 (each call carries the binding and its own level; a
// node that applied another level, or failed, is not Done)
func TestSetVolumes(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	binding := common.SessionBinding{SessionId: uuid.New(), RuntimeId: uuid.New(), Incarnation: 4}
	fake := volumeFake{answer: func(tg nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error) {
		if req.Session == nil || *req.Session != binding {
			return nodeapi.NodeVolume{}, errors.New("unbound")
		}
		switch tg.SpeakerID {
		case b:
			return nodeapi.NodeVolume{Volume: req.Volume - 1}, nil
		case c:
			return nodeapi.NodeVolume{}, &nodes.CallError{Kind: nodes.FailTimeout}
		}
		return nodeapi.NodeVolume{Volume: req.Volume}, nil
	}}
	got := SetVolumes(t.Context(), fake, binding, []VolumeTarget{
		{Target: nodes.Target{SpeakerID: a}, Volume: 10},
		{Target: nodes.Target{SpeakerID: b}, Volume: 20},
		{Target: nodes.Target{SpeakerID: c}, Volume: 30},
	})
	want := []Outcome{Done, Unknown, Unknown}
	for i, r := range got {
		if r.Outcome != want[i] || r.SpeakerID != []uuid.UUID{a, b, c}[i] {
			t.Errorf("result %d = %+v, want outcome %v", i, r, want[i])
		}
	}
}
