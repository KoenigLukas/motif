package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// A file session outlives a short failure of its library or of the decoder
// (FEAT-232, D-282, ADR 0181): the item-end job tries again, a song that
// broke off goes on where it stopped, and after a moment the session says
// that it waits (reconnect_wait), at most libraryWait long.

const opContinueSong = "continueSong"

const (
	// libraryWait is how long a session waits for its library, from the first
	// failed try on; then it ends with source_lost.
	libraryWait = 10 * time.Minute
	// libraryWaitShown is how long tries fail before the session shows that it
	// waits, so that a restart of the decoder shows nothing.
	libraryWaitShown = 3 * time.Second
	// libraryRetry is the wait between two tries once it is shown.
	libraryRetry = 5 * time.Second
	// songBreakTries is how often one song may break off with less than
	// songBreakProgress played in between; then the queue goes on without it.
	songBreakTries    = 3
	songBreakProgress = 10 * time.Second
)

// songBreaks counts, per session, how often its current song broke off
// without getting on. The item-end job runs one end per session at a time.
type songBreaks struct{ m sync.Map }

type songBreak struct {
	token uint64 // the item that broke off
	next  uint64 // the item that went on in its place
	atMs  int64
	tries int
}

// add records that the item with token broke off at atMs, once per token, and
// returns how many breaks there were without progress, this one included.
func (b *songBreaks) add(id uuid.UUID, token uint64, atMs int64) int {
	v := songBreak{token: token, atMs: atMs, tries: 1}
	if old, ok := b.m.Load(id); ok {
		old := old.(songBreak)
		switch {
		case old.token == token:
			return old.tries // a later try of the same break
		case old.next == token && atMs-old.atMs < songBreakProgress.Milliseconds():
			v.tries = old.tries + 1
		}
	}
	b.m.Store(id, v)
	return v.tries
}

// wentOn records the item that plays in place of the one that broke off.
func (b *songBreaks) wentOn(id uuid.UUID, next uint64) {
	if old, ok := b.m.Load(id); ok {
		v := old.(songBreak)
		v.next = next
		b.m.Store(id, v)
	}
}

func (b *songBreaks) forget(id uuid.UUID) { b.m.Delete(id) }

// fileWaits remembers, per session, since when the end of its current item
// finds nothing to play, and whether the session shows it.
type fileWaits struct{ m sync.Map }

type fileWait struct {
	token uint64
	since time.Time
	shown bool
}

// of returns the wait of the item with token, begun at now when it is new.
func (w *fileWaits) of(id uuid.UUID, token uint64, now time.Time) fileWait {
	if old, ok := w.m.Load(id); ok && old.(fileWait).token == token {
		return old.(fileWait)
	}
	v := fileWait{token: token, since: now}
	w.m.Store(id, v)
	return v
}

func (w *fileWaits) put(id uuid.UUID, v fileWait) { w.m.Store(id, v) }
func (w *fileWaits) forget(id uuid.UUID)          { w.m.Delete(id) }

// brokeOff reports whether the item ended because its file could not be read
// on, or because the decoder went away: the file itself may be fine.
func brokeOff(err error) bool {
	de, ok := errors.AsType[*decoder.Error](err)
	return ok && de.Kind == decoder.KindUnreadable
}

// continueSong opens the song that broke off (e) again where it stopped, and
// the engine plays on. over is the song when it cannot go on although its
// library is there, or when it broke off songBreakTries times without getting
// on: the queue then goes on without it. An error means that nothing changed:
// ErrItemEndDropped when the end no longer applies, else a try that may
// succeed later (away) or a failed store.
func (s *appServer) continueSong(ctx context.Context, e playback.ItemEnd, away *bool) (over *playback.ItemError, err error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout+candidateTimeout(s.checkTimeout()))
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return nil, err
	}
	defer rollbackFirst(ctx, tx)
	id := pgtype.UUID{Bytes: e.SessionID, Valid: true}
	t, refusal := s.lockFileSession(dctx, opContinueSong, s.queries.WithTx(tx), nil, id, anyIncarnation)
	if refusal != nil {
		return nil, itemEndRefusal(refusal)
	}
	if token, ok := s.tokens.get(e.SessionID); !ok || token != e.Token || t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused) {
		return nil, playback.ErrItemEndDropped
	}
	items, err := t.q.ListQueueItems(dctx, id)
	if err != nil {
		return nil, err
	}
	pos := int(*t.p.QueueCurrentPosition)
	if pos >= len(items) {
		return nil, errors.New("current queue item missing")
	}
	broken := func(code appapi.PlaybackSessionFileLastItemErrorCode) *playback.ItemError {
		return &playback.ItemError{Position: pos, FileName: items[pos].FileName, Title: storedText(items[pos].Title), Code: string(code)}
	}
	if s.songBreaks.add(e.SessionID, e.Token, e.PositionMs) >= songBreakTries {
		return broken(appapi.PlaybackSessionFileLastItemErrorCodeUnreadable), nil
	}
	pctx, pcancel := context.WithTimeout(dctx, s.checkTimeout())
	defer pcancel()
	opened, err := s.openQueueItem(dctx, pctx, opContinueSong, t.q, map[pgtype.UUID]*library.Root{}, items[pos], e.PositionMs)
	if answer := s.openFailure(ctx, opContinueSong, id, pos, err); answer != nil {
		*away = comesBack(err)
		return nil, itemEndRefusal(answer)
	}
	defer opened.close() // unless the engine took it
	switch {
	case opened.away, opened.slow:
		*away = true
		return nil, itemEndRefusal(errLibraryUnavailable)
	case !opened.ok:
		return broken(opened.code), nil
	}
	inc, err := t.q.SetFileSessionTransport(dctx, db.SetFileSessionTransportParams{
		ID: id, SourceStatus: string(appapi.PlaybackSessionSourceStatusConnected), QueueCurrentPosition: *t.p.QueueCurrentPosition,
		MediaPositionMs: reached(e, t.p.MediaDurationMs), MediaDurationMs: t.p.MediaDurationMs,
	})
	if err != nil {
		return nil, err
	}
	if answer := s.playItem(ctx, opContinueSong, e.SessionID, inc, opened.take(), e.PositionMs); answer != nil {
		return nil, itemEndRefusal(answer)
	}
	if token, ok := s.tokens.get(e.SessionID); ok {
		s.songBreaks.wentOn(e.SessionID, token)
	}
	if err := itemEndRefusal(s.commitTransport(ctx, opContinueSong, tx, t, false, func() { s.mediaLost(opContinueSong, id) })); err != nil {
		return nil, err
	}
	s.log.LogAttrs(ctx, slog.LevelInfo, "song went on after it broke off", slog.String("session_id", e.SessionID.String()),
		slog.String("reason", e.Err.Error()), slog.Int64("position_ms", e.PositionMs))
	return nil, nil
}

// reached is the media position to store for an item that ended: where it
// broke off, else its end, never above a known duration.
func reached(e playback.ItemEnd, durationMs *int64) int64 {
	switch {
	case durationMs == nil:
		return e.PositionMs
	case e.Err == nil:
		return *durationMs
	}
	return min(e.PositionMs, *durationMs)
}

// waitForFile is endItem's result for an end that found nothing to play for a
// reason that may pass (cause): the job tries again. After libraryWaitShown
// the session shows it (reconnect_wait) with the deadline that ends it.
func (s *appServer) waitForFile(ctx context.Context, e playback.ItemEnd, cause error) error {
	w := s.fileWaits.of(e.SessionID, e.Token, s.now())
	if s.now().Sub(w.since) < libraryWaitShown {
		return cause
	}
	if !w.shown {
		if err := s.showFileWait(ctx, e, w.since.Add(libraryWait)); err != nil {
			return err
		}
		w.shown = true
		s.fileWaits.put(e.SessionID, w)
	}
	return playback.RetryLater{Err: cause, Wait: libraryRetry}
}

// showFileWait stores the wait and publishes it, bound to the token of e.
func (s *appServer) showFileWait(ctx context.Context, e playback.ItemEnd, deadline time.Time) error {
	id := pgtype.UUID{Bytes: e.SessionID, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return err
	}
	defer store.RollbackLive(tx, dctx)
	t, refusal := s.lockFileSession(dctx, opNaturalEnd, s.queries.WithTx(tx), nil, id, anyIncarnation)
	if refusal != nil {
		return itemEndRefusal(refusal)
	}
	if token, ok := s.tokens.get(e.SessionID); !ok || token != e.Token || t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused) {
		return playback.ErrItemEndDropped
	}
	if t.waits() {
		return nil // stored by a try whose answer was lost
	}
	if _, err := t.q.WaitForSessionFile(dctx, db.WaitForSessionFileParams{ID: id, SourceDeadlineAt: deadline, MediaPositionMs: reached(e, t.p.MediaDurationMs)}); err != nil {
		return err
	}
	aud, err := audience.Origin(dctx, t.q, t.origin)
	if err != nil {
		return err
	}
	if err := tx.Commit(dctx); err != nil {
		return err
	}
	s.log.LogAttrs(ctx, slog.LevelWarn, "file session waits for its library", slog.String("session_id", e.SessionID.String()),
		slog.Time("until", deadline))
	s.deadlines.Kick()
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, e.SessionID), aud)
	return nil
}
