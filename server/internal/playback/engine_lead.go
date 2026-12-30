package playback

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/decoder"
)

// A switch without a leftover (BUG-181): the last few ms of the replaced item
// have left the FIFO but not snapserver, whose reader and FLAC encoder pass
// audio on in blocks (20 and 24 ms) and keep a block that is not full. They
// would be the first the clients hear once they are back on the stream. So an
// item that replaces one still playing starts with silence, which pushes them
// out while the clients are in lobby (AwaitLead), and its own first frame
// waits until they are back (Back), however long that takes.

const (
	// leadMs is the silence before such an item: more than a block of the
	// reader and one of the encoder.
	leadMs = 80
	// leadWait bounds AwaitLead, backWait the item's wait for its lead and
	// for Back.
	leadWait = 500 * time.Millisecond
	backWait = 2 * time.Second
	// leadCheckEvery is how often the writer looks whether the lead was read.
	leadCheckEvery = 5 * time.Millisecond
)

// addLead gives the item its silence; it is called before the item is played.
func (it *engineItem) addLead() {
	it.lead = leadMs * bytesPerMs
	it.led, it.back = make(chan struct{}), make(chan struct{})
}

// soundLocked is the bytes of the item written without its lead; the
// session's mu is held.
func (it *engineItem) soundLocked() int64 { return max(it.written-it.lead, 0) }

// leadIn writes the item's lead, reports once it was read, and waits for
// Back. It returns early when the item was canceled.
func (e *Engine) leadIn(ss *engineSession, it *engineItem) error {
	silence := make([]byte, engineChunk-engineChunk%decoder.BytesPerFrame)
	for rest := it.lead; rest > 0 && !it.canceled(); {
		n := min(rest, int64(len(silence)))
		if err := e.write(ss, it, silence[:n]); err != nil {
			return err
		}
		rest -= n
	}
	t := time.NewTimer(backWait)
	defer t.Stop()
	check := time.NewTicker(leadCheckEvery)
	defer check.Stop()
	for led := false; ; {
		if !led {
			if _, backlog, _ := e.backlogOf(ss, it); backlog <= 0 {
				led = true
				close(it.led)
				check.Stop()
			}
		}
		select {
		case <-check.C:
		case <-it.back:
			return nil
		case <-it.cancel:
			return nil
		case <-t.C:
			e.log.Warn("the speakers are not back on the stream, the song starts", "session_id", ss.id)
			return nil
		}
	}
}

// leading is the session's current item when it has a lead; nil otherwise.
func (e *Engine) leading(sessionID uuid.UUID) *engineItem {
	ss := e.session(sessionID)
	if ss == nil {
		return nil
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.cur == nil || ss.cur.lead == 0 {
		return nil
	}
	return ss.cur
}

// AwaitLead waits until nothing of the item before the session's current one
// can be heard any more, leadWait at most. The caller then moves the clients
// back to the stream and calls Back. It returns at once when the current item
// replaced none that was still playing.
func (e *Engine) AwaitLead(ctx context.Context, sessionID uuid.UUID) {
	it := e.leading(sessionID)
	if it == nil {
		return
	}
	t := time.NewTimer(leadWait)
	defer t.Stop()
	select {
	case <-it.led:
	case <-it.cancel:
	case <-ctx.Done():
	case <-t.C:
	}
}

// Back tells the engine that the session's clients are on its stream again:
// the current item, which waited for them, starts.
func (e *Engine) Back(sessionID uuid.UUID) {
	if it := e.leading(sessionID); it != nil {
		it.backOnce.Do(func() { close(it.back) })
	}
}
