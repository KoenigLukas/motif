package playback

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// OutputVolume is a member's resulting output level (FR-AUDIO-010): the
// individual level times the session's master level for room and group
// sessions, rounded half up; the individual level alone when master is nil
// (an individual speaker session).
func OutputVolume(individual int, master *int) int {
	if master == nil {
		return individual
	}
	return (individual**master + 50) / 100
}

// VolumeCaller is the part of nodes.Caller SetVolumes uses; tests pass a fake.
type VolumeCaller interface {
	SetVolume(ctx context.Context, t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error)
	Timeout() time.Duration
}

// VolumeTarget is one member's node and the output level to send it.
type VolumeTarget struct {
	Target nodes.Target
	Volume int
}

// SetVolumes calls setNodeVolume on every target in parallel, each bound to
// binding (IR-AUDIO-001, D-067), the whole fan-out bounded by the node-call
// limit, and returns one Result per target in their order. A node that
// answers a level other than the one sent did not apply the change: its
// Result is Unknown. A refused or undelivered change is never reported as
// applied.
func SetVolumes(ctx context.Context, c VolumeCaller, binding common.SessionBinding, targets []VolumeTarget) []Result {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout())
	defer cancel()
	out := make([]Result, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			got, err := c.SetVolume(ctx, t.Target, nodeapi.VolumeRequest{Session: &binding, Volume: t.Volume})
			if err == nil && got.Volume != t.Volume {
				err = &nodes.CallError{
					Kind: nodes.FailContractViolation, Operation: "setNodeVolume",
					Err: fmt.Errorf("the node applied %d, not the requested %d", got.Volume, t.Volume),
				}
			}
			out[i] = Result{SpeakerID: t.Target.SpeakerID, Outcome: outcomeOf(err), Err: err}
		})
	}
	wg.Wait()
	return out
}
