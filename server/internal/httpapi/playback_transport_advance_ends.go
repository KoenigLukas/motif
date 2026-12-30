package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The natural end of a file (FR-AUDIO-017, ADR 0073 point 5): the engine
// reports each item's end (playback.ItemEnd), the item-end job
// (playback.ItemEnds, run by internal/server) calls endItem, and endItem
// advances by ADR 0066's rules or fails the source.

const opNaturalEnd = "naturalEnd"

// slowEndTries is how often the natural end of one item is refused for slow
// decodes (slowDecode) before it fails the source: about a minute at the
// default check timeout. The queue is never skipped through, and a file that
// stays stuck does not hold the session for ever.
const slowEndTries = 5

var errItemNotDecoded = errors.New("the next files gave no audio in time")

// slowEnds counts, per session, the refusals for slow decodes of the natural
// end of its current item. The item-end job runs one end per session at a
// time.
type slowEnds struct{ m sync.Map }

type slowEnd struct {
	token uint64
	tries int
}

// add records a refusal of the item with token and returns how many there
// were so far.
func (c *slowEnds) add(id uuid.UUID, token uint64) int {
	v := slowEnd{token: token}
	if old, ok := c.m.Load(id); ok && old.(slowEnd).token == token {
		v = old.(slowEnd)
	}
	v.tries++
	c.m.Store(id, v)
	return v.tries
}

func (c *slowEnds) forget(id uuid.UUID) { c.m.Delete(id) }

// endItem is the playback.ItemEndFunc. A clean end advances the session
// with runAdvance (TriggerNaturalEnd, no caller), bound to the end's token:
// an end of an item that is no longer current (a control replaced or paused
// it, the session ended) is dropped. A song that broke off (brokeOff) goes on
// where it stopped, or the queue goes on without it (continueSong). While
// nothing can be read, the job tries again and the session waits
// (waitForFile). Any other end with an error fails the source
// (failSource), and so does the slowEndTries-th refusal of an item's end for
// slow decodes (slowDecode).
func (s *appServer) endItem(ctx context.Context, e playback.ItemEnd, retry bool) error {
	if retry {
		ctx = context.WithValue(ctx, advanceRetryKey{}, true)
	}
	if e.Err != nil && !brokeOff(e.Err) {
		s.slowEnds.forget(e.SessionID) // it replaced a clean end the job was retrying
		return s.failSource(ctx, e)
	}
	var slow, away bool
	err := s.goOn(ctx, e, &slow, &away)
	switch {
	case away:
		return s.waitForFile(ctx, e, err)
	case slow && s.slowEnds.add(e.SessionID, e.Token) >= slowEndTries:
		e.Err = errItemNotDecoded
		if err = s.failSource(ctx, e); err != nil && !errors.Is(err, playback.ErrItemEndDropped) {
			return err // tried again; the next refusal fails the source
		}
		s.slowEnds.forget(e.SessionID)
	case err == nil, errors.Is(err, playback.ErrItemEndDropped):
		s.slowEnds.forget(e.SessionID)
		s.fileWaits.forget(e.SessionID)
	}
	return err
}

// goOn plays on after an item's end: the same song when it broke off, else
// the next one.
func (s *appServer) goOn(ctx context.Context, e playback.ItemEnd, slow, away *bool) error {
	var over *playback.ItemError
	if e.Err != nil {
		var err error
		if over, err = s.continueSong(ctx, e, away); over == nil {
			return err
		}
	}
	return itemEndRefusal(s.runAdvance(ctx, pgtype.UUID{Bytes: e.SessionID, Valid: true}, advanceRequest{
		op: opNaturalEnd, trigger: playback.TriggerNaturalEnd, incarnation: anyIncarnation, token: e.Token, resumeOver: over, slow: slow, away: away,
	}))
}

// itemEndRefusal maps a transport answer to endItem's result: nil when it
// advanced or ended; ErrItemEndDropped when the item is no longer current
// or the session is gone; otherwise an error whose text is the code (the job
// tries again). stale_incarnation is retried too: the natural end is bound
// to the item's token, not to an incarnation, so this answer only means the
// session changed while the advance ran (runAdvance gave up because the
// queue kept changing, or a repeat change came before the end). Item ends
// are one-shot, so dropping it would leave the session connected and silent
// for good (FR-AUDIO-017); the retry checks the token again and drops the
// end only when another item plays (D-9 of FEAT-040.9).
func itemEndRefusal(answer transportAnswer) error {
	switch a := answer.(type) {
	case jsonOK:
		return nil
	case staleIncarnation:
		return errors.New(string(errcode.StaleIncarnation))
	case apiError:
		switch a.code {
		case errcode.NotFound, errcode.SessionNotActive, errcode.WrongSource:
			return playback.ErrItemEndDropped
		}
		return errors.New(string(a.code))
	}
	return errors.New("unexpected answer")
}

// advanceRetryKey marks the context of an advance the item-end job tries
// again.
type advanceRetryKey struct{}

// retryLevel is level, or Debug for a retried advance, whose failure was
// logged the first time.
func retryLevel(ctx context.Context, level slog.Level) slog.Level {
	if ctx.Value(advanceRetryKey{}) != nil {
		return slog.LevelDebug
	}
	return level
}
