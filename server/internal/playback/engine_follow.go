package playback

import (
	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Items without silence between them (ADR 0167): when the stream of the
// current item has ended, about 1.3 s of its audio are still in the FIFO and
// the stream buffer. The writer uses that time: it goes on with the item that
// follows, while the current item plays out beside it and stays the current
// one, with its position and its end, until its last audio was heard. The
// caller then makes the follower the current item (Adopt).

// startFollower takes the item that follows it, whose stream has ended, for
// the writer to go on with, and lets it play out on a goroutine of its own.
// false: nothing follows, so the writer waits for the play-out itself.
func (e *Engine) startFollower(ss *engineSession, it *engineItem) bool {
	ss.mu.Lock()
	current := ss.cur == it
	ss.mu.Unlock()
	if !current || e.follow == nil {
		return false // an item not adopted yet has no successor
	}
	s, ok := e.follow(ss.id, it.token)
	if !ok {
		return false
	}
	e.mu.Lock()
	after := e.newItemLocked(it.incarnation, s, 0, false)
	e.mu.Unlock()
	ss.mu.Lock()
	taken := ss.cur == it && !ss.stopped
	if taken {
		it.fed, ss.after = true, after
	}
	ss.mu.Unlock()
	if !taken {
		after.closeStream() // replaced, paused or stopped meanwhile
		return false
	}
	it.closeStream()
	ss.drains.Go(func() {
		if err := supervise.Recover(e.log, "playback engine play-out", func() error {
			e.drain(ss, it)
			return nil
		}); err != nil {
			e.finish(ss, it, err)
		}
	})
	return true
}

// dropAfterLocked gives up the item behind the current one, so that the
// writer drops what it wrote of it; the caller closes its stream. nil: there
// is none. ss.mu is held.
func (ss *engineSession) dropAfterLocked() *engineItem {
	after := ss.after
	if after != nil {
		after.cancelItem()
		ss.after = nil
		ss.replacedLocked()
	}
	return after
}

// Following reports whether an item is written behind the session's current
// one.
func (e *Engine) Following(sessionID uuid.UUID) bool {
	ss := e.session(sessionID)
	if ss == nil {
		return false
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.after != nil
}

// Unfollow gives up the item written behind the current one, when another
// one is due: its stream is closed, and what waits in the FIFO is dropped.
// The caller moved the clients to lobby first.
func (e *Engine) Unfollow(sessionID uuid.UUID) {
	ss := e.session(sessionID)
	if ss == nil {
		return
	}
	ss.mu.Lock()
	after := ss.dropAfterLocked()
	ss.mu.Unlock()
	if after == nil {
		return
	}
	after.closeStream()
	select {
	case ss.wake <- struct{}{}:
	default:
	}
}

// Adopt makes the item written behind the current one, whose end was
// reported, the current item and returns its token; its audio goes on
// untouched. If it has ended or failed already, that is reported now. false:
// there is no such item, and nothing changed.
func (e *Engine) Adopt(sessionID uuid.UUID, incarnation int64) (uint64, bool) {
	ss := e.session(sessionID)
	if ss == nil {
		return 0, false
	}
	ss.mu.Lock()
	it := ss.after
	if it == nil || !ss.cur.ended {
		ss.mu.Unlock()
		return 0, false
	}
	it.incarnation = incarnation
	ss.cur, ss.after = it, nil
	ended, err := it.ended, it.endErr
	ss.mu.Unlock()
	if ended {
		e.report(ss, it, err)
	}
	return it.token, true
}
