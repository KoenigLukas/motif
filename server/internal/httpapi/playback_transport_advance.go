package httpapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The advance of a file session (FEAT-025; FR-AUDIO-017, ADR 0066): one code
// path for nextQueueItem, previousQueueItem and the natural end of a file.
// They differ only in the candidate order (playback.Candidates).

var (
	errNextNotChecked    = apiError{code: errcode.LibraryUnavailable, msg: "The items could not be checked in time; nothing changed."}
	errItemCheckDeadline = errors.New("queue items not checked before the deadline")
)

// advanceRequest is what asks for an advance.
type advanceRequest struct {
	// op names the operation in logs.
	op string
	// trigger decides the candidate order.
	trigger playback.Trigger
	// caller is who asked; nil is the server itself (the natural end), which
	// needs no right.
	caller *Caller
	// incarnation is the one the advance is bound to: the request's. Any
	// other change of the session refuses the advance. anyIncarnation for the
	// natural end, which is bound to token instead.
	incarnation int
	// queueRevision is the queue revision a Next is bound to (D-230): when
	// set, another revision answers 409 stale_queue_revision with nothing
	// changed, in every transaction and in the end's gate, instead of
	// advancing again over the edited queue. nil: bound to the incarnation
	// only (previous, a resume over, the natural end, a Next without it).
	queueRevision *int
	// token is the engine token of the item whose natural end this is: the
	// advance is refused (errTransportNotActive) unless it is still the
	// session's current item (mediaTokens). 0 for a control.
	token uint64
	// resumeOver is set for a resume whose current item no longer opens, and
	// for a song that broke off and cannot go on (continueSong): the
	// advance goes on over it, the source becomes connected, and the
	// item is the lastItemError unless a later skip replaces it.
	resumeOver *playback.ItemError
	// deadline is when the request stops starting transactions (D-2 of the
	// FEAT-052 review): zero sets it to advanceBudget from runAdvance's start.
	// The natural end ignores it (advanceInTime).
	deadline time.Time
	// slow, when set, is set to true by an advance that was refused because
	// files gave no audio in time (slowDecode), so endItem can count it.
	slow *bool
	// away, when set, is set to true by an advance that was refused although
	// a later try may succeed: the library, the decoder or the time for the
	// checks was missing (noVerdict), so endItem can wait for it.
	away *bool
}

// noVerdict marks the advance as refused for something that may come back.
func (r advanceRequest) noVerdict() {
	if r.away != nil {
		*r.away = true
	}
}

// maxSlowInARow is how many candidates in a row may give no audio within the
// check timeout before the advance blames the host, not the files: one stuck
// file is skipped, a second one in a row refuses the advance with nothing
// stored (slowDecode, BUG-095).
const maxSlowInARow = 2

// slowDecode is the answer of an advance refused for slow decodes: 503
// audio_engine_unavailable, as a busy decoder.
func (s *appServer) slowDecode(ctx context.Context, r advanceRequest, id pgtype.UUID) transportAnswer {
	if r.slow != nil {
		*r.slow = true
	}
	s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelWarn), "advance: no audio in time; nothing changed", slog.String("operation", r.op),
		slog.String("session_id", store.UUIDOf(id).String()))
	return errDecoderBusy
}

// advanceHold is what one advance request holds of the session's clients
// (ADR 0073 point 6): its own hold (a control on a playing session takes it
// in its first transaction and keeps it across the later ones and every
// restart), and the pause's hold that a resume over an item that no longer
// opens took over when an item played. runAdvance releases both once, at
// its end, unless the session ended; a hold of another control or of a
// pause in between stays (holds are owned, audio.Manager.Hold).
type advanceHold struct {
	own, pause audio.HoldID
	taken      bool
}

// exhausted is what an advance saw when no candidate opened: the state an
// end is bound to, and the last item it skipped (nil: there was none).
type exhausted struct {
	incarnation int64
	revision    int
	skipped     *playback.ItemError
	// skips are all items the advance skipped, at their present positions;
	// the end stores them (storeSkips).
	skips []playback.ItemError
}

// nextRefusal carries a gate's answer out of endSession.
type nextRefusal struct{ answer transportAnswer }

func (nextRefusal) Error() string { return "advance refused before any change" }

// NextQueueItem skips the song of a Bluetooth session's phone (phoneControl),
// which takes no queueRevision, or advances a file session to the next queue item that opens,
// wrapping once under repeat all or one, in the order of the new lap
// (lapOrder; nextQueueItem; FR-AUDIO-017,
// IR-AUDIO-003, FR-AUDIO-013, FR-AUDIO-014). A queueRevision in the body
// binds it to that revision too (D-230; advanceRequest.queueRevision).
func (s *appServer) NextQueueItem(ctx context.Context, req appapi.NextQueueItemRequestObject) (appapi.NextQueueItemResponseObject, error) {
	var body *appapi.IncarnationBinding
	var revision *int
	if req.Body != nil {
		body, revision = &appapi.IncarnationBinding{Incarnation: req.Body.Incarnation}, req.Body.QueueRevision
	}
	if answer := s.phoneControl(ctx, opNext, nodeapi.Next, req.SessionId, body, revision != nil); answer != nil {
		return answer, nil
	}
	return s.requestAdvance(ctx, opNext, playback.TriggerNext, req.SessionId, body, revision), nil
}

// PreviousQueueItem passes previous to a Bluetooth session's phone
// (phoneControl) or goes back in a file session: the current item again when
// its position is above 3 seconds or it is the first, otherwise the nearest
// earlier item that opens (previousQueueItem; FR-AUDIO-017, IR-AUDIO-003).
func (s *appServer) PreviousQueueItem(ctx context.Context, req appapi.PreviousQueueItemRequestObject) (appapi.PreviousQueueItemResponseObject, error) {
	if answer := s.phoneControl(ctx, opPrevious, nodeapi.Previous, req.SessionId, req.Body, false); answer != nil {
		return answer, nil
	}
	return s.requestAdvance(ctx, opPrevious, playback.TriggerPrevious, req.SessionId, req.Body, nil), nil
}

// requestAdvance is runAdvance for a signed-in caller's request, bound to
// queueRevision when it is set (Next only).
func (s *appServer) requestAdvance(ctx context.Context, op string, trigger playback.Trigger, sessionID openapi_types.UUID, body *appapi.IncarnationBinding, queueRevision *int) transportAnswer {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated
	}
	if body == nil {
		return errIncarnationRequired()
	}
	return s.runAdvance(ctx, pgtype.UUID{Bytes: sessionID, Valid: true}, advanceRequest{op: op, trigger: trigger, caller: &c, incarnation: body.Incarnation, queueRevision: queueRevision})
}

// runAdvance advances a file session (advance), or, when no candidate opens,
// ends it normally through endSession (endExhausted).
//
// It is also the seam for the natural end of a file (endItem): the item-end
// job calls it with a nil caller, playback.TriggerNaturalEnd and the engine
// token of the item that ended. Every change that replaces or stops that
// item (pause, next, previous, a resume, a stop) gives the session another
// token or none, so the advance is then refused (errTransportNotActive or
// errNotFound) and changes nothing; so is one of a session that is paused.
// A repeat or volume change keeps the item, so its end still advances.
// jsonOK means the session advanced or ended, already committed and
// published. An apiError with code library_unavailable (errNextNotChecked)
// or audio_engine_unavailable (a busy decoder) or internal_error (an
// unreachable one) means nothing changed: the job tries
// again after one second; so does staleIncarnation (the queue kept
// changing), which for the natural end is no refusal (itemEndRefusal).
//
// A next, previous or resume over is bounded (advanceInTime): after the
// first transaction, a transaction starts only when the time left until
// r.deadline covers its worst case; otherwise the answer is 409
// library_unavailable with nothing stored (errNextNotChecked). The natural
// end has no such bound (no client waits for it).
//
// The clients' hold the request took (advanceHold) is released at the end,
// whatever the answer, unless the session ended (its release forgot it): a
// refused later transaction gives back only this request's hold, so the
// clients stay in lobby while a pause or another control still holds them.
func (s *appServer) runAdvance(ctx context.Context, id pgtype.UUID, r advanceRequest) transportAnswer {
	if r.deadline.IsZero() {
		r.deadline = s.advanceDeadlineFrom(time.Now())
	}
	var h advanceHold
	ended := false
	defer func() {
		if !ended {
			sid := store.UUIDOf(id)
			s.resumeClients(ctx, r.op, sid, h.own)
			s.resumeClients(ctx, r.op, sid, h.pause)
		}
	}()
	for attempt := range nextAttempts {
		if attempt > 0 && !s.advanceInTime(r, maxCandidatesPerTx) {
			return s.advanceOutOfTime(ctx, r, id)
		}
		answer, ex := s.advance(ctx, id, r, &h)
		if ex == nil {
			return answer
		}
		answer, retry := s.endExhausted(ctx, id, r, *ex)
		if !retry {
			_, ended = answer.(jsonOK)
			return answer
		}
	}
	// The queue kept changing: the caller reads the session again and retries.
	s.log.LogAttrs(ctx, slog.LevelInfo, "advance: the queue kept changing", slog.String("operation", r.op), slog.String("session_id", store.UUIDOf(id).String()))
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	p, err := s.queries.GetPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound
	case err != nil:
		return s.storeFailure(ctx, r.op, err)
	}
	return staleIncarnation{current: int(p.PlaybackSession.Incarnation)}
}

// nextAttempts bounds how often an advance runs again because a queue edit
// (which changes only queue_revision, not the incarnation) came between it
// and its end; then the answer is 409 stale_incarnation.
const nextAttempts = 3

// maxCandidatesPerTx bounds the candidates one transaction of an advance
// checks (FEAT-052). Each takes up to candidateTimeout, so one transaction
// holds the session row lock for at most store.QueryTimeout plus three
// candidate timeouts, however many silent or hanging files the queue holds.
const maxCandidatesPerTx = 3

// advanceBudgetOf is how long one advance request may go on starting
// transactions (D-2 of the FEAT-052 review): requests.write_timeout (write;
// its default when not set) less what may still follow the last
// transaction, so the answer is written within write_timeout: the end of an
// exhausted queue (endExhausted: its two transactions and the session read
// after it, each within store.QueryTimeout, and one node call, nodeCall) and
// one more store.QueryTimeout for the answer (runAdvance's read when the queue
// kept changing). With the defaults (120 s, 5 s, 5 s): 95 s.
func advanceBudgetOf(write, nodeCall time.Duration) time.Duration {
	if write <= 0 {
		write = config.DefaultWriteTimeout
	}
	return write - (4*store.QueryTimeout + nodeCall)
}

// advanceTxBound is the longest one transaction of an advance that checks n
// candidates takes (advanceDeadline): store.QueryTimeout and the hold's bound
// until the candidates are known, then store.QueryTimeout and n candidate
// timeouts. With a 5 s check timeout and n = 3: 43 s.
func advanceTxBound(check time.Duration, n int) time.Duration {
	return 2*store.QueryTimeout + holdTimeout + time.Duration(n)*candidateTimeout(check)
}

// advanceDeadlineFrom is the deadline of an advance request that started at
// start.
func (s *appServer) advanceDeadlineFrom(start time.Time) time.Time {
	return start.Add(s.advanceBudget)
}

// advanceInTime reports whether a later transaction of r that checks up to
// n candidates still ends before r.deadline. The first transaction of a
// request always runs. The natural end of a file is always in time (D-1 of
// the SFEAT.10 review): it answers no client, so requests.write_timeout does
// not bound it, and a refusal would hand it back to the item-end job, which
// starts again from the first candidate; with a short write_timeout it would
// never get past the third refused item and the session would stay silent
// for good. It keeps the per-transaction cap and goes on until a candidate
// plays or the queue is exhausted.
func (s *appServer) advanceInTime(r advanceRequest, n int) bool {
	if r.trigger == playback.TriggerNaturalEnd {
		return true
	}
	return time.Until(r.deadline) >= advanceTxBound(s.checkTimeout(), n)
}

// advanceOutOfTime is the answer of an advance whose request ran out of
// time before a later transaction (advanceInTime): 409 library_unavailable,
// nothing stored (the transactions before stored nothing).
func (s *appServer) advanceOutOfTime(ctx context.Context, r advanceRequest, id pgtype.UUID) transportAnswer {
	s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelInfo), "advance: out of time for the next transaction", slog.String("operation", r.op),
		slog.String("session_id", store.UUIDOf(id).String()))
	return errNextNotChecked
}

// advanceCont is what an advance carries from one transaction to the next
// when maxCandidatesPerTx candidates were skipped and more remain: the
// candidates in their order (the lap's random order is drawn once), where to
// go on, the last skipped item, and the state the transactions are bound to.
// restart instead asks for a fresh advance: the queue changed between them.
type advanceCont struct {
	candidates []int
	beforeLap  int
	order      []int
	at         int
	skipped    *playback.ItemError
	// slow counts the candidates that gave no audio in time, up to the last
	// one tried (maxSlowInARow).
	slow int
	// anySlow is set once any candidate gave no audio in time; unlike slow
	// it is never reset.
	anySlow bool
	// away are the libraries found not to be readable: their other items are
	// skipped without a try, and no end comes of it (ADR 0181).
	away map[pgtype.UUID]bool
	// skips are all items the advance skipped so far, in skip order, at
	// their positions before a new lap is stored (QueueItem.error, D-207).
	skips       []playback.ItemError
	incarnation int64
	revision    *int64
	restart     bool
}

// advance runs advanceTx until it answers: one transaction for at most
// maxCandidatesPerTx candidates, then the next one for the following
// candidates (FEAT-052), so a stop, pause or edit can take the session lock
// in between. A later transaction is bound to what the first saw: another
// incarnation answers 409 stale_incarnation, another queue revision (a queue
// edit came between) starts the advance over, at most nextAttempts times.
// Each later transaction and each restart starts only in time
// (advanceInTime), else 409 library_unavailable. The clients stay held
// across the transactions (h); runAdvance gives the hold back.
func (s *appServer) advance(ctx context.Context, id pgtype.UUID, r advanceRequest, h *advanceHold) (transportAnswer, *exhausted) {
	var c *advanceCont
	for restarts := 0; ; {
		if c != nil && s.betweenAdvanceTx != nil {
			s.betweenAdvanceTx() // tests: a change between two transactions
		}
		switch {
		case c != nil && !s.advanceInTime(r, min(maxCandidatesPerTx, len(c.candidates)-c.at)):
			return s.advanceOutOfTime(ctx, r, id), nil
		case c == nil && restarts > 0 && !s.advanceInTime(r, maxCandidatesPerTx):
			return s.advanceOutOfTime(ctx, r, id), nil
		}
		answer, ex, next := s.advanceTx(ctx, id, r, h, c)
		switch {
		case next == nil:
			return answer, ex
		case next.restart && restarts+1 >= nextAttempts:
			return answer, nil
		case next.restart:
			restarts++
			c = nil
		default:
			c = next
		}
	}
}

// advanceTx is one transaction under the session lock (lockFileSession), held
// while its candidates are checked so that advances, repeat changes and
// queue edits serialize: the queue items (ListQueueItems) are opened in the
// order of playback.Candidates, each at most once and checked on open
// (openCandidate) until one passes, each within a check bound of its own
// (the transaction's deadline sized for all of them, advanceDeadline), at
// most maxCandidatesPerTx of them; when that many were skipped and more
// remain, nothing is stored and the continuation (advanceCont) comes back
// for the next transaction (c). A
// failed item is skipped and becomes the lastItemError; the first that
// passes becomes current at media position 0 with its duration (null when
// not known, FR-AUDIO-022) and the source status kept: a connected session
// plays it from now (the engine plays the decoded stream), a paused one
// stays paused at its start (the stream is closed; resume opens it again).
// A control on a playing session holds the clients in lobby before the
// first item is opened (h; ADR 0073 point 6), and runAdvance gives that
// hold back at the end of the request; the natural end needs no hop, the
// item has played out and the engine may play the next one already (heard),
// unless the queue changed in the last second and another item is due. An advance that skipped none clears
// lastItemError. Every item skipped stays in the queue with its code in
// queue_items.item_error, and the item found has its error cleared
// (itemErrorChanges, D-207); one that finds none leaves them to its end (storeSkips). Checks that run out of time answer 409 library_unavailable,
// a busy decoder 503 audio_engine_unavailable, an unreachable one 500
// internal_error; all change nothing and skip nothing. So do maxSlowInARow
// candidates in a row that give no audio in time, and candidates that run
// out when any of them was such a one (slowDecode, 503). A library that cannot
// be read is found once (openedItem.away): its other items are skipped
// without a try and outside the cap, and when no item of another library
// opens, the answer is 409 library_unavailable with nothing changed, never an
// end (ADR 0181). Before any is opened, the order of
// the next lap is drawn (lapOrder); an item opened in the lap stores it when
// it differs (the queue rewritten, the revision increased once, queue and
// then playbackSession changed), and lastItemError names the new position. When no item passes, nothing is
// stored and the exhausted state comes back for endExhausted.
func (s *appServer) advanceTx(ctx context.Context, id pgtype.UUID, r advanceRequest, h *advanceHold, c *advanceCont) (answer transportAnswer, ex *exhausted, next *advanceCont) {
	timeout := s.checkTimeout()
	// Until the candidates are known, the transaction has store.QueryTimeout
	// (and the hold its own bound); then the deadline is stretched for every
	// candidate it may try (advanceDeadline).
	dctx, stretch, cancel := advanceDeadline(ctx, store.QueryTimeout+holdTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, r.op, err), nil, nil
	}
	defer rollbackFirst(ctx, tx)
	t, refusal := s.lockFileSession(dctx, r.op, s.queries.WithTx(tx), r.caller, id, r.incarnation)
	if refusal != nil {
		return refusal, nil, nil
	}
	if stale, ok := staleBoundRevision(r, t.p.QueueRevision); ok {
		return stale, nil, nil // nothing changed: a first transaction holds no clients yet
	}
	sid := store.UUIDOf(id)
	connected := t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusConnected)
	if r.trigger == playback.TriggerNaturalEnd {
		if token, ok := s.tokens.get(sid); !connected && !t.waits() || !ok || token != r.token {
			return errTransportNotActive, nil, nil // paused, or another item plays
		}
	}
	status := t.p.SourceStatus
	if r.resumeOver != nil || t.waits() {
		status = string(appapi.PlaybackSessionSourceStatusConnected)
	}
	play := status == string(appapi.PlaybackSessionSourceStatusConnected)
	if c != nil {
		// A later transaction: the clients are where the first one left
		// them (runAdvance gives its hold back at the end). It is bound to
		// what the first saw (the natural end has no incarnation of its own;
		// a control's was checked by the lock).
		if t.lock.Incarnation != c.incarnation {
			return staleIncarnation{current: int(t.lock.Incarnation)}, nil, nil
		}
		if !sameRevision(t.p.QueueRevision, c.revision) { // never for a bound Next: refused above
			return staleIncarnation{current: int(t.lock.Incarnation)}, nil, &advanceCont{restart: true}
		}
	}
	// A control on a playing session holds the clients once per request,
	// before the first candidate is opened; a restart keeps that hold. The
	// natural end needs none but silence's, its item has played out; a resume over an
	// item that no longer opens finds them held by the pause.
	if !h.taken && connected && r.trigger != playback.TriggerNaturalEnd {
		h.own, h.taken = s.holdClients(ctx, r.op, sid), true
	}
	items, err := t.q.ListQueueItems(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, r.op, err), nil, nil
	}
	rows := queueRowsOf(items)
	if c == nil {
		c = s.advanceCandidates(t, r, rows)
	}
	natural := r.trigger == playback.TriggerNaturalEnd
	// The item written behind the ending one is not the one to play (a
	// control, or the queue changed in the last second): it is given up at
	// once, with the clients in lobby, so that it is not heard again when no
	// other item opens and the hold is given back.
	silence := func() {
		if !s.media.Following(sid) {
			return
		}
		if !h.taken {
			h.own, h.taken = s.holdClients(ctx, r.op, sid), true
		}
		s.media.Unfollow(sid)
	}
	roots := map[pgtype.UUID]*library.Root{}
	skipped := c.skipped
	skips := slices.Clone(c.skips)
	slow, anySlow := c.slow, c.anySlow
	away := map[pgtype.UUID]bool{}
	maps.Copy(away, c.away)
	skip := func(pos int, code appapi.PlaybackSessionFileLastItemErrorCode) {
		skipped = &playback.ItemError{Position: pos, FileName: items[pos].FileName, Title: storedText(items[pos].Title), Code: string(code)}
		skips = append(skips, *skipped)
	}
	found := -1
	var opened openedItem
	defer func() { opened.close() }() // unless the engine took it
	stretch(store.QueryTimeout + time.Duration(min(maxCandidatesPerTx, len(c.candidates)-c.at))*candidateTimeout(timeout))
	wrapped := false
	at := c.at
	for tried := 0; at < len(c.candidates); at++ {
		pos := c.candidates[at]
		if away[items[pos].LibraryID] {
			skip(pos, appapi.PlaybackSessionFileLastItemErrorCodeUnreadable)
			continue
		}
		if tried == maxCandidatesPerTx {
			break
		}
		tried++
		opened, err = s.openNext(dctx, timeout, r.op, natural, silence, t.q, roots, id, items[pos])
		if answer := s.openFailure(ctx, r.op, id, pos, err); answer != nil {
			if comesBack(err) {
				r.noVerdict()
			}
			return answer, nil, nil
		}
		if opened.away {
			away[items[pos].LibraryID] = true
		}
		if opened.ok {
			found, wrapped = pos, at >= c.beforeLap
			break
		}
		anySlow = anySlow || opened.slowAhead
		if !opened.slow {
			slow = 0
		} else if slow, anySlow = slow+1, true; slow == maxSlowInARow {
			return s.slowDecode(ctx, r, id), nil, nil
		}
		skip(pos, opened.code)
	}
	if found < 0 && at < len(c.candidates) {
		// The cap: nothing stored; the next transaction goes on from at.
		s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelDebug), "advance: candidates left for the next transaction", slog.String("operation", r.op),
			slog.String("session_id", sid.String()), slog.Int("checked", at), slog.Int("candidates", len(c.candidates)))
		more := *c
		more.at, more.skipped, more.skips, more.slow, more.anySlow, more.away = at, skipped, skips, slow, anySlow, away
		return nil, nil, &more
	}
	if found < 0 {
		if len(away) > 0 {
			s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelWarn), "advance: a library cannot be read; nothing changed", slog.String("operation", r.op),
				slog.String("session_id", sid.String()))
			r.noVerdict()
			return errLibraryUnavailable, nil, nil
		}
		if anySlow {
			// An end takes the queue with it: no slow decode may cause one.
			return s.slowDecode(ctx, r, id), nil, nil
		}
		ex := &exhausted{incarnation: t.lock.Incarnation, skipped: skipped, skips: skips}
		if t.p.QueueRevision != nil {
			ex.revision = int(*t.p.QueueRevision)
		}
		s.metrics.SongsFailed(len(skips))
		return nil, ex, nil
	}
	queueChanged := wrapped && !slices.IsSorted(c.order)
	errs := itemErrorChanges(rows, skips, found)
	if queueChanged {
		// The lap rewrites every row, the item errors with them.
		if err := storeLap(dctx, t.q, t.id, rows, c.order); err != nil {
			return s.storeFailure(ctx, r.op, err), nil, nil
		}
		found = slices.Index(c.order, found)
		if skipped != nil {
			skipped.Position = slices.Index(c.order, skipped.Position)
		}
	} else if len(errs.Positions) > 0 {
		errs.SessionID = t.id
		if err := t.q.SetQueueItemErrors(dctx, errs); err != nil {
			return s.storeFailure(ctx, r.op, err), nil, nil
		}
	}
	inc, err := t.q.SetFileSessionTransport(dctx, db.SetFileSessionTransportParams{
		ID: t.id, SourceStatus: status, QueueCurrentPosition: int32(found), MediaPositionMs: 0, MediaDurationMs: opened.durationMs,
	})
	if err != nil {
		return s.storeFailure(ctx, r.op, err), nil, nil
	}
	undoMedia := func() {}
	if play {
		var answer transportAnswer
		if opened.heard {
			answer = s.adoptItem(ctx, r.op, sid, inc)
		} else {
			answer = s.playItem(ctx, r.op, sid, inc, opened.take(), 0)
		}
		if answer != nil {
			return answer, nil, nil
		}
		undoMedia = func() { s.mediaLost(r.op, id) }
	}
	undoErr := s.sessions.SetLastItemError(sid, skipped)
	// A resume over an item that no longer opens plays again: the pause's
	// hold, taken under the lock, is given back once the change is stored.
	var pause audio.HoldID
	if r.resumeOver != nil {
		pause = s.pauseHolds.take(sid)
	}
	answer = s.commitTransport(ctx, r.op, tx, t, queueChanged, func() {
		if pause != 0 {
			s.pauseHolds.put(sid, pause)
		}
		undoMedia()
		undoErr()
	})
	if _, ok := answer.(jsonOK); ok {
		s.metrics.SongsFailed(len(skips))
		h.pause = pause
	}
	return answer, nil, nil
}

// advanceCandidates is the first transaction's view of an advance: the
// candidates in the order of playback.Candidates, followed, when the queue
// continues from its first item, by the rest in the order of the next lap
// (lapOrder; the one the preparation has drawn already, readyItems.lapOf,
// else drawn once here), and the state later transactions are bound to.
func (s *appServer) advanceCandidates(t lockedFile, r advanceRequest, rows []queueRow) *advanceCont {
	// Queue positions are dense from 0, so a candidate is an index of items.
	cur := int(*t.p.QueueCurrentPosition)
	candidates, lap := playback.Candidates(r.trigger, t.repeatMode(), cur, len(rows), s.mediaPosition(t))
	if r.resumeOver != nil && len(candidates) > 0 && candidates[0] == cur {
		candidates = candidates[1:] // repeat one, but the song cannot go on
	}
	c := &advanceCont{beforeLap: len(candidates), skipped: r.resumeOver, incarnation: t.lock.Incarnation, revision: t.p.QueueRevision}
	if r.resumeOver != nil {
		c.skips = []playback.ItemError{*r.resumeOver}
	}
	if len(lap) > 0 {
		sid := store.UUIDOf(t.id)
		token, _ := s.tokens.get(sid)
		if c.order = s.ready.lapOf(sid, token, t.p.QueueRevision, *t.p.QueueCurrentPosition, len(rows)); c.order == nil {
			c.order = lapOrder(rows, cur, shuffleOn(t.p), s.permute)
		}
		tried := make([]bool, len(rows))
		for _, i := range candidates {
			tried[i] = true
		}
		for _, i := range c.order {
			if !tried[i] {
				candidates = append(candidates, i)
			}
		}
	}
	c.candidates = candidates
	return c
}

// itemErrorChanges sets the item errors an advance stores in rows (D-207):
// each skipped item's code (the last skip of an item wins), and none for the
// item found, which becomes current and plays. It returns the rows whose
// error changed, for SetQueueItemErrors (SessionID left to the caller).
func itemErrorChanges(rows []queueRow, skips []playback.ItemError, found int) db.SetQueueItemErrorsParams {
	want := map[int]string{}
	for _, e := range skips {
		want[e.Position] = e.Code
	}
	want[found] = ""
	var out db.SetQueueItemErrorsParams
	for pos := range rows {
		code, set := want[pos]
		if !set || rows[pos].itemError == code {
			continue
		}
		rows[pos].itemError = code
		out.Positions = append(out.Positions, int32(pos))
		out.Codes = append(out.Codes, code)
	}
	return out
}

// staleBoundRevision is the answer of an advance bound to a queue revision
// (advanceRequest.queueRevision) when the stored one differs: 409
// stale_queue_revision with the current revision (0 when none is stored).
func staleBoundRevision(r advanceRequest, stored *int64) (staleQueueRevision, bool) {
	if r.queueRevision == nil {
		return staleQueueRevision{}, false
	}
	if stored != nil && *stored == int64(*r.queueRevision) {
		return staleQueueRevision{}, false
	}
	current := 0
	if stored != nil {
		current = int(*stored)
	}
	return staleQueueRevision{current: current}, true
}

// sameRevision reports whether two stored queue revisions are equal.
func sameRevision(a, b *int64) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// candidateTimeout is the longest one candidate of an advance (or a
// resume's item) takes: the probe and the open within one check timeout
// (its own pctx), then the decode within the decoder's own bound
// (FirstPCMTimeout = library.check_timeout).
func candidateTimeout(check time.Duration) time.Duration { return 2 * check }

// openCandidate is openQueueItem from position 0 with a check bound of its
// own: a candidate whose decode stays silent uses up its own bound, not the
// next one's, so it is skipped (unreadable, openedItem.slow) and the next is
// checked in full (D-6 of FEAT-040.9), as long as maxSlowInARow allows.
func (s *appServer) openCandidate(dctx context.Context, check time.Duration, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, it db.ListQueueItemsRow) (openedItem, error) {
	pctx, cancel := context.WithTimeout(dctx, check)
	defer cancel()
	return s.openQueueItem(dctx, pctx, op, q, roots, it, 0)
}

// advanceDeadline is the deadline of an advance's transaction: d from now,
// and stretch sets it to d' from the moment it is called (once the number of
// candidates is known). Its cause is context.DeadlineExceeded when it runs
// out. Every candidate has its own bound, so the advance tries each of them
// in full: one transaction holds the session lock for at most
// maxCandidatesPerTx candidate timeouts, and each candidate tried is a verdict (skipped) or the
// end of the advance (a check that ran out of time on a hung share, a busy
// decoder), never a retry of the same work.
func advanceDeadline(parent context.Context, d time.Duration) (ctx context.Context, stretch func(time.Duration), cancel func()) {
	cctx, cancelCause := context.WithCancelCause(parent)
	timer := time.AfterFunc(d, func() { cancelCause(context.DeadlineExceeded) })
	stretch = func(d time.Duration) {
		if timer.Stop() { // not yet run out
			timer.Reset(d)
		}
	}
	return deadlineCtx{cctx}, stretch, func() { timer.Stop(); cancelCause(context.Canceled) }
}

// deadlineCtx reports the expiry of advanceDeadline as context.DeadlineExceeded
// from Err (a cancel with a cause still gives context.Canceled), so a database
// step that ran out of time is a 503 database_unavailable (NFR-AUTH-006), while
// a cancelled request stays Canceled.
type deadlineCtx struct{ context.Context }

func (c deadlineCtx) Err() error {
	err := c.Context.Err()
	if err != nil && errors.Is(context.Cause(c.Context), context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return err
}

// openFailure maps an error of openQueueItem to the advance's answer, which
// changes nothing and skips nothing: nil for none; checks that ran out of
// time 409 library_unavailable; a busy decoder (capacity, never a file
// error) 503 audio_engine_unavailable with Retry-After; one that cannot be
// reached 500 internal_error; otherwise a store failure.
func (s *appServer) openFailure(ctx context.Context, op string, id pgtype.UUID, pos int, err error) transportAnswer {
	attrs := []slog.Attr{slog.String("operation", op), slog.String("session_id", store.UUIDOf(id).String()), slog.Int("position", pos)}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errItemCheckDeadline):
		s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelInfo), "advance: queue items not checked in time", attrs...)
		return errNextNotChecked
	case errors.Is(err, decoder.ErrBusy):
		s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelWarn), "decoder busy", attrs...)
		return errDecoderBusy
	case errors.Is(err, errDecoderUnreachable):
		s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelError), "decoder failed", append(attrs, slog.String("error", err.Error()))...)
		return errDecoderFailed
	}
	return s.storeFailure(ctx, op, err)
}

// comesBack reports whether an error of openQueueItem is about the host or
// the share, not about the file or the database.
func comesBack(err error) bool {
	return errors.Is(err, errItemCheckDeadline) || errors.Is(err, decoder.ErrBusy) || errors.Is(err, errDecoderUnreachable)
}

// lapOrder is the order the queue takes when it continues from its first item
// (FR-AUDIO-014, FR-AUDIO-017), as the present positions in their new order.
// Shuffle on: random, and when two items differ the first is not the last
// played one (sameItem; a draw that starts with it is drawn again, and after
// maxShuffleDraws the first differing item is swapped to the front). Shuffle
// off: by original position, ties by position. An order that shows the same
// items in the same places is the present order.
func lapOrder(rows []queueRow, last int, shuffle bool, permute func(n int, swap func(i, j int))) []int {
	present := make([]int, len(rows))
	for i := range present {
		present[i] = i
	}
	out := slices.Clone(present)
	switch {
	case !shuffle:
		slices.SortStableFunc(out, func(a, b int) int { return cmp.Compare(rows[a].original, rows[b].original) })
	case slices.ContainsFunc(rows, func(r queueRow) bool { return !sameItem(r, rows[0]) }):
		// A last item that is no longer in the queue excludes none.
		fresh := func(i int) bool { return last >= len(rows) || !sameItem(rows[i], rows[last]) }
		for draws := 0; draws == 0 || draws < maxShuffleDraws && !fresh(out[0]); draws++ {
			permute(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		}
		if first := slices.IndexFunc(out, fresh); first > 0 {
			out[0], out[first] = out[first], out[0]
		}
	}
	for at, i := range out {
		if !sameItem(rows[at], rows[i]) {
			return out
		}
	}
	return present
}

// storeLap rewrites the queue in the order of a new lap and increases its
// revision; the original positions go with their items.
func storeLap(ctx context.Context, q *db.Queries, id pgtype.UUID, rows []queueRow, order []int) error {
	out := make([]queueRow, len(order))
	for at, i := range order {
		out[at] = rows[i]
	}
	if err := q.DeleteQueueItemsAfter(ctx, db.DeleteQueueItemsAfterParams{SessionID: id, Position: -1}); err != nil {
		return err
	}
	if err := writeQueueRows(ctx, q, id, 0, out); err != nil {
		return err
	}
	_, err := q.BumpQueueRevision(ctx, id)
	return err
}

// openedItem is what openQueueItem found: ok with the duration (nil: not
// known) and the decoded stream, or the lastItemError code.
type openedItem struct {
	ok         bool
	code       appapi.PlaybackSessionFileLastItemErrorCode
	durationMs *int64
	stream     playback.PCMStream
	// slow: code comes from a decode that gave no audio in time, which is no
	// proof of a bad file (decoder.Error.Timeout). An advance skips it all the
	// same, so that a stuck file cannot hold up the queue.
	slow bool
	// heard: the engine plays it already, behind the item that ended, and has
	// its stream (ADR 0167).
	heard bool
	// slowAhead: the preparation found it slow, twice (openNext). It counts
	// for anySlow only.
	slowAhead bool
	// away: code comes from a library that cannot be read at all now
	// (libraryAway), which says nothing about the file.
	away bool
}

// take returns the stream and leaves the item without one.
func (o *openedItem) take() playback.PCMStream {
	st := o.stream
	o.stream = nil
	return st
}

// close closes the stream unless the engine took it.
func (o *openedItem) close() {
	if st := o.take(); st != nil {
		_ = st.Close()
	}
}

// errDecoderUnreachable wraps a decoder failure that is no verdict on the
// file (the decoder could not be reached).
var errDecoderUnreachable = errors.New("decoder not reachable")

// openQueueItem checks one queue item on open (FR-AUDIO-013, ADR 0054):
// its library under ShareLibrary (FOR SHARE, after the session lock, as the
// start's activation; one read per library, cached in roots, nil for a
// library that is gone, unpublished, disabled or whose root cannot be
// described), its item ID decoded, then checkLibraryFile within pctx. ok is
// true when the item plays; its duration is read within pctx too
// (itemDuration). Then the decisive check (ADR 0073 point 3): the file is
// opened through the root and handed to the decoder from startMs on within
// pctx; ok comes with the decoded stream, which the caller plays or closes.
// Otherwise code is its lastItemError: the probe's or the decoder's verdict
// (decoder.Error: unsupported, corrupt, unreadable), or unreadable for a
// missing or escaping item, a library not usable, or an unavailable share
// (never revealed in more detail; the reason is logged), with away when the
// whole library cannot be read (libraryAway). The error is
// errItemCheckDeadline when pctx ended or earlier calls on the library's
// root still hang (library.ErrHung: the share was not asked, so this is no
// verdict on the item), decoder.ErrBusy or errDecoderUnreachable (no verdict
// either), or a store failure.
func (s *appServer) openQueueItem(dctx, pctx context.Context, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, it db.ListQueueItemsRow, startMs int64) (openedItem, error) {
	// Under pctx: a wait for the library row counts against the check bound
	// too.
	root, err := s.queueRoot(pctx, op, q, roots, it.LibraryID)
	if err != nil {
		if pctx.Err() != nil && dctx.Err() == nil {
			return openedItem{}, errItemCheckDeadline
		}
		return openedItem{}, err
	}
	if root == nil {
		return openedItem{code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable}, nil
	}
	rel, err := library.DecodeItemID(it.ItemRef)
	if err != nil {
		return openedItem{code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable}, nil
	}
	res, err := checkLibraryFile(pctx, root, rel)
	if code, bad := lastItemErrorCode(res, err); bad {
		return openedItem{code: code}, nil
	}
	switch {
	case pctx.Err() != nil, errors.Is(err, library.ErrHung):
		return openedItem{}, errItemCheckDeadline
	case err != nil:
		return s.unreadable(pctx, op, root, err)
	}
	durationMs := s.itemDuration(pctx, op, root, rel)
	f, err := root.OpenFile(pctx, rel)
	switch {
	case pctx.Err() != nil, errors.Is(err, library.ErrHung):
		if f != nil {
			_ = f.Close()
		}
		return openedItem{}, errItemCheckDeadline
	case err != nil:
		return s.unreadable(pctx, op, root, err)
	}
	// The decoder's own bound (FirstPCMTimeout = library.check_timeout) is
	// the only one on the open: no PCM in time is unreadable and slow, not a
	// check that ran out of time. Only the transaction's
	// deadline (dctx) is above it.
	stream, err := s.media.Open(dctx, f, startMs)
	_ = f.Close() // the decoder holds its own duplicate
	var de *decoder.Error
	switch {
	case err == nil:
		return openedItem{ok: true, durationMs: durationMs, stream: stream}, nil
	case errors.Is(err, decoder.ErrBusy):
		return openedItem{}, err
	case errors.As(err, &de):
		s.log.LogAttrs(pctx, retryLevel(pctx, slog.LevelInfo), "queue item refused by the decoder", slog.String("operation", op),
			slog.String("kind", string(de.Kind)), slog.String("reason", de.Reason))
		away := de.Kind == decoder.KindUnreadable && !de.Timeout && libraryAway(dctx, root)
		return openedItem{code: itemErrorCodeOf(de.Kind), slow: de.Timeout, away: away}, nil
	case dctx.Err() != nil, errors.Is(err, context.DeadlineExceeded):
		return openedItem{}, errItemCheckDeadline
	}
	return openedItem{}, fmt.Errorf("%w: %w", errDecoderUnreachable, err)
}

// unreadable is openQueueItem's answer for an item whose file could not be
// opened or read (err, logged): its code, and whether its whole library is
// away. errItemCheckDeadline when pctx ends before that is known.
func (s *appServer) unreadable(pctx context.Context, op string, root *library.Root, err error) (openedItem, error) {
	s.log.LogAttrs(pctx, retryLevel(pctx, slog.LevelInfo), "queue item not readable", slog.String("operation", op), slog.String("reason", err.Error()))
	away := errors.Is(err, library.ErrUnavailable) && libraryAway(pctx, root)
	if pctx.Err() != nil {
		return openedItem{}, errItemCheckDeadline
	}
	return openedItem{code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, away: away}, nil
}

// libraryAway reports whether the root cannot be read at all now: a network
// drive that is gone, not one file on a damaged spot of a disk.
func libraryAway(ctx context.Context, root *library.Root) bool {
	a, err := root.Check(ctx)
	return err == nil && !a.Available
}

// itemErrorCodeOf is the lastItemError code of a decoder verdict.
func itemErrorCodeOf(k decoder.FailureKind) appapi.PlaybackSessionFileLastItemErrorCode {
	switch k {
	case decoder.KindUnsupported:
		return appapi.PlaybackSessionFileLastItemErrorCodeUnsupported
	case decoder.KindCorrupt:
		return appapi.PlaybackSessionFileLastItemErrorCodeCorrupt
	}
	return appapi.PlaybackSessionFileLastItemErrorCodeUnreadable
}

// queueRoot is queueLibrary with its answers kept in roots.
func (s *appServer) queueRoot(ctx context.Context, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, id pgtype.UUID) (*library.Root, error) {
	if root, seen := roots[id]; seen {
		return root, nil
	}
	root, err := s.queueLibrary(ctx, op, q, id)
	if err == nil {
		roots[id] = root
	}
	return root, err
}

// queueLibrary reads a queued item's library under FOR SHARE and describes
// its root; nil when the library is gone, disabled, or its
// root cannot be described (logged).
func (s *appServer) queueLibrary(ctx context.Context, op string, q *db.Queries, id pgtype.UUID) (*library.Root, error) {
	l, err := q.ShareLibrary(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case !l.Enabled:
		return nil, nil
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, retryLevel(ctx, slog.LevelInfo), "library root not usable", slog.String("operation", op), slog.String("reason", err.Error()))
		return nil, nil
	}
	return root, nil
}

// endExhausted ends a file session of which no candidate opened: normal
// ending through endSession with end reason queue_finished (FR-AUDIO-017,
// FR-PLAY-002). Its gate, under the
// session lock, checks Use again for a caller (else 404), lifecycle active
// (else 409 session_not_active), the incarnation advance saw, which was the
// request's (else 409 stale_incarnation: any other change, a repeat change
// included, came first, so an old-incarnation request never ends the
// session), and the queue revision (queue edits do not change the
// incarnation): another one means retry, runAdvance advances again over the
// edited queue. A store failure of the end also goes to the end-retry job
// (endFailed, BUG-008), which finishes an end that already went stopping.
// The answer is the session after the end: still there
// (stopping, holding the members that refused their cleanup), or, when it
// was deleted, the view endSession's first step committed (endSessionView).
// Its lastItemError is the last item this advance skipped, none when it
// skipped none.
func (s *appServer) endExhausted(ctx context.Context, id pgtype.UUID, r advanceRequest, ex exhausted) (answer transportAnswer, retry bool) {
	e, err := s.endSessionView(ctx, id, endBecause(appapi.PlaybackSessionEndReasonQueueFinished), s.nextEndGate(id, r, ex), true)
	var refusal nextRefusal
	switch {
	case errors.Is(err, errNextRetry):
		return nil, true
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, false
	case errors.As(err, &refusal):
		return refusal.answer, false
	case err != nil:
		s.endFailed(ctx, id, r.op, err)
		return s.storeFailure(ctx, r.op, err), false
	}
	out, fail := readTx(context.WithoutCancel(ctx), s, r.op, func(ctx context.Context, q *db.Queries) (appapi.PlaybackSession, error) {
		out, err := s.buildSession(ctx, q, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return *e.view, nil
		}
		return out, err
	})
	if fail != nil {
		return *fail, false
	}
	if out.File != nil {
		out.File.LastItemError = nil
		if ex.skipped != nil {
			out.File.LastItemError = itemErrorViewOf(*ex.skipped)
		}
	}
	return jsonOK{body: out}, false
}

// nextEndGate is endExhausted's gate (see there).
func (s *appServer) nextEndGate(id pgtype.UUID, r advanceRequest, ex exhausted) endGate {
	return func(ctx context.Context, q *db.Queries, h sessionHead) error {
		if r.caller != nil {
			use, err := canUseOrigin(ctx, q, *r.caller, h.origin)
			switch {
			case err != nil:
				return err
			case !use:
				return nextRefusal{answer: errNotFound}
			}
		}
		switch {
		case h.lock.Lifecycle != string(appapi.PlaybackSessionLifecycleActive):
			return nextRefusal{answer: errTransportNotActive}
		case h.lock.Incarnation != ex.incarnation:
			return nextRefusal{answer: staleIncarnation{current: int(h.lock.Incarnation)}}
		}
		p, err := q.GetPlaybackSession(ctx, id)
		if err != nil {
			return err
		}
		if stale, ok := staleBoundRevision(r, p.PlaybackSession.QueueRevision); ok {
			return nextRefusal{answer: stale} // the caller has not seen the edit: no end
		}
		if p.PlaybackSession.QueueRevision == nil || int(*p.PlaybackSession.QueueRevision) != ex.revision {
			return errNextRetry // a queue edit came first: advance again
		}
		// The queue is the one the advance saw: its skips keep their
		// positions, and a session that stays stopping shows them (D-207).
		return storeSkips(ctx, q, id, ex.skips)
	}
}

// storeSkips writes the codes of the items an advance skipped to
// queue_items.item_error, the last skip of an item winning; none is no write.
func storeSkips(ctx context.Context, q *db.Queries, id pgtype.UUID, skips []playback.ItemError) error {
	if len(skips) == 0 {
		return nil
	}
	last := map[int]string{}
	for _, e := range skips {
		last[e.Position] = e.Code
	}
	p := db.SetQueueItemErrorsParams{SessionID: id}
	for _, pos := range slices.Sorted(maps.Keys(last)) {
		p.Positions = append(p.Positions, int32(pos)) //nolint:gosec // a queue is far below 2^31 items
		p.Codes = append(p.Codes, last[pos])
	}
	return q.SetQueueItemErrors(ctx, p)
}

// errNextRetry aborts endExhausted's end when only the queue changed since
// advance (queue edits change queue_revision, not the incarnation), so
// runAdvance advances again over the edited queue.
var errNextRetry = errors.New("queue edited before the end")
