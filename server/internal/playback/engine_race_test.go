package playback

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-017 (review D-1: Pause, Play, PositionMs and Stop run
// concurrently on one session without a panic or a data race; run under
// -race).
func TestEngineConcurrentPausePlayStop(t *testing.T) {
	var backlog atomic.Int64
	e := memEngine(t, &memFIFO{}, &backlog, 0, newEndRecorder())
	for range 200 {
		id := uuid.New()
		if _, err := e.Play(id, 1, newFakeStream(pcm(8192), 4096, nil), 0); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		run := func(f func()) {
			wg.Go(func() {
				<-start
				for range 5 {
					f()
				}
			})
		}
		run(func() { e.Pause(id) })
		run(func() { e.Pause(id) })
		run(func() { e.PositionMs(id) })
		run(func() { _, _ = e.Play(id, 1, newFakeStream(pcm(4096), 4096, nil), 1000) })
		run(func() { e.Stop(id) })
		close(start)
		wg.Wait()
		e.Stop(id)
	}
}
