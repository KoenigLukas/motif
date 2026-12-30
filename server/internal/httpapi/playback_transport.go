package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("pausePlayback", "resumePlayback", "nextQueueItem", "previousQueueItem", "setRepeatMode")
}

// File transport controls (A6.7; FR-AUDIO-017, IR-AUDIO-003, D-050, ADR 0066,
// ADR 0073; a Bluetooth session's pause, resume, next and previous go to its
// phone instead, playback_transport_phone.go): pause, resume and repeat mode of a file session, and what they
// share with the advance (next, previous; playback_transport_advance.go).
// They act on the server's file source (the decoder, the engine and
// snapserver through SessionMedia): the Node API has no transport operation
// (Node API settled point 2), so no node is called; the item's check on open
// is the authority and synchronization check. See server/docs/internals.md,
// "Playback".

const (
	opPause    = "pausePlayback"
	opResume   = "resumePlayback"
	opNext     = "nextQueueItem"
	opPrevious = "previousQueueItem"
	opRepeat   = "setRepeatMode"
)

// transportAnswer is an answer every transport operation can give.
type transportAnswer interface {
	appapi.PausePlaybackResponseObject
	appapi.ResumePlaybackResponseObject
	appapi.NextQueueItemResponseObject
	appapi.PreviousQueueItemResponseObject
	appapi.SetRepeatModeResponseObject
	appapi.SeekPlaybackResponseObject
	appapi.PlayQueueItemResponseObject
}

func (e apiError) VisitPausePlaybackResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitResumePlaybackResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitNextQueueItemResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitPreviousQueueItemResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitSetRepeatModeResponse(w http.ResponseWriter) error     { return e.write(w) }
func (a jsonOK) VisitPausePlaybackResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitResumePlaybackResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitNextQueueItemResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitPreviousQueueItemResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetRepeatModeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitPreviousQueueItemResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleIncarnation) VisitSetRepeatModeResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleIncarnation) VisitPausePlaybackResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleIncarnation) VisitResumePlaybackResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleIncarnation) VisitNextQueueItemResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}

var (
	errWrongSource        = apiError{code: errcode.WrongSource, msg: "This control does not apply to the source of the session."}
	errTransportNotActive = apiError{code: errcode.SessionNotActive, msg: "The session is not active."}
)

// errIncarnationRequired answers a request without a body.
func errIncarnationRequired() apiError {
	return fieldErrors(errcode.ValidationFailed, "The request needs incarnation.", FieldProblem{Field: "/incarnation", Problem: ProblemRequired})
}

// lockedFile is a file session locked for a transport control.
type lockedFile struct {
	q      *db.Queries
	id     pgtype.UUID
	lock   db.LockPlaybackSessionRow
	p      db.PlaybackSession
	origin appapi.Target
}

// repeatMode is the session's repeat mode, off when none is stored.
func (t lockedFile) repeatMode() appapi.RepeatMode {
	if t.p.RepeatMode == nil {
		return appapi.Off
	}
	return appapi.RepeatMode(*t.p.RepeatMode)
}

// waits reports whether the session waits for a library that cannot be read
// (waitForFile).
func (t lockedFile) waits() bool {
	return t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusReconnectWait)
}

// storedPosition is the media position stored with the session.
func (t lockedFile) storedPosition() int64 {
	if t.p.MediaPositionMs == nil {
		return 0
	}
	return *t.p.MediaPositionMs
}

// mediaPosition is the media position of the current item now
// (mediaPositionMs).
func (s *appServer) mediaPosition(t lockedFile) int64 {
	return s.mediaPositionMs(t.id, t.storedPosition(), t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusConnected), t.p.MediaDurationMs)
}

// anyIncarnation is the incarnation argument of lockFileSession for the
// server's own changes bound to an engine token instead (the natural end, a
// failed source).
const anyIncarnation = -1

// lockFileSession locks a session for a transport control and checks, in
// this order: a live session (else 404), Use on its origin, whoever started
// it (else 404, also with Use on a member only: FR-AUDIO-017, IR-AUDIO-003
// never reveal the session), a file source (else 409 wrong_source, D-050),
// lifecycle active with the source connected or paused (else 409
// session_not_active: starting, stopping, ending, a source_error that
// the deadline job is ending, or, for a caller, a wait for the library), the body incarnation current (else 409
// stale_incarnation with details.currentIncarnation; not checked for
// anyIncarnation). A nil caller is the server itself (runAdvance), which
// needs no right.
func (s *appServer) lockFileSession(ctx context.Context, op string, q *db.Queries, c *Caller, id pgtype.UUID, incarnation int) (lockedFile, transportAnswer) {
	l, err := q.LockPlaybackSession(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return lockedFile{}, errNotFound
	case err != nil:
		return lockedFile{}, s.storeFailure(ctx, op, err)
	}
	row, err := q.GetPlaybackSession(ctx, id)
	if err != nil {
		return lockedFile{}, s.storeFailure(ctx, op, err)
	}
	t := lockedFile{q: q, id: id, lock: l, p: row.PlaybackSession}
	t.origin = playback.SessionOrigin(t.p.OriginSpeakerID, t.p.OriginRoomID, t.p.OriginGroupID)
	use := true
	if c != nil {
		use, err = canUseOrigin(ctx, q, *c, t.origin)
	}
	switch {
	case err != nil:
		return lockedFile{}, s.storeFailure(ctx, op, err)
	case !use:
		return lockedFile{}, errNotFound
	case t.p.Source != string(appapi.SourceKindFile):
		return lockedFile{}, errWrongSource
	case l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) || t.p.QueueCurrentPosition == nil ||
		(t.p.SourceStatus != string(appapi.PlaybackSessionSourceStatusConnected) && t.p.SourceStatus != string(appapi.PlaybackSessionSourceStatusPaused) &&
			(c != nil || !t.waits())):
		return lockedFile{}, errTransportNotActive
	case incarnation != anyIncarnation && int64(incarnation) != l.Incarnation:
		return lockedFile{}, staleIncarnation{current: int(l.Incarnation)}
	}
	return t, nil
}

// transportStep decides a pause or resume under the session lock. changed
// is false for a session already in the asked state (nothing is stored).
// undo reverts the registry changes when the change is not committed.
type transportStep func(ctx context.Context, t lockedFile) (changed bool, undo func(), err error)

// stepAnswer is the error of a transportStep that answers the request with
// answer and changes nothing.
type stepAnswer struct{ answer transportAnswer }

func (stepAnswer) Error() string { return "transport step answered" }

// PausePlayback pauses a file session or a Bluetooth session's phone
// (phoneControl). A file session (pausePlayback; FR-AUDIO-017,
// IR-AUDIO-003, D-050, ADR 0073 point 6): the clients move to lobby first
// (silence within their buffer), then the engine stops the item and its
// heard position is kept as the retained position (never above a known
// duration); the source becomes paused, the item, members and reservations
// stay. Pausing a paused session changes nothing and answers the session.
func (s *appServer) PausePlayback(ctx context.Context, req appapi.PausePlaybackRequestObject) (appapi.PausePlaybackResponseObject, error) {
	if answer := s.phoneControl(ctx, opPause, nodeapi.Pause, req.SessionId, req.Body, false); answer != nil {
		return answer, nil
	}
	return s.transport(ctx, opPause, req.SessionId, req.Body, func(ctx context.Context, t lockedFile) (bool, func(), error) {
		if t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused) {
			return false, nil, nil
		}
		sid := store.UUIDOf(t.id)
		// The pause's hold stays until the session plays again: the resume
		// (or an advance over an item that no longer opens) gives it back.
		if old := s.pauseHolds.put(sid, s.holdClients(ctx, opPause, sid)); old != 0 {
			s.resumeClients(ctx, opPause, sid, old) // none is left over; never two
		}
		kept := t.storedPosition()
		if ms, ok := s.media.Pause(sid); ok {
			kept = ms
		}
		if t.p.MediaDurationMs != nil {
			kept = min(kept, *t.p.MediaDurationMs)
		}
		// The engine paused: the store no longer ends with the request or
		// the time the hold took (the kept position is only known now).
		sctx, cancel := afterMedia(ctx)
		defer cancel()
		if _, err := t.q.SetFileSessionTransport(sctx, db.SetFileSessionTransportParams{
			ID: t.id, SourceStatus: string(appapi.PlaybackSessionSourceStatusPaused), QueueCurrentPosition: *t.p.QueueCurrentPosition, MediaPositionMs: max(kept, 0), MediaDurationMs: t.p.MediaDurationMs,
		}); err != nil {
			return false, func() { s.mediaLost(opPause, t.id) }, err
		}
		return true, func() { s.mediaLost(opPause, t.id) }, nil
	}), nil
}

// ResumePlayback resumes a Bluetooth session's phone (phoneControl) or a
// paused file session at its retained position
// (resumePlayback; FR-AUDIO-017, IR-AUDIO-003, ADR 0073 points 3 and 6): the
// current item is checked and opened again at that position
// (openQueueItem: library, probe, decoder), the engine plays it, then the
// clients move back to the stream; the source becomes connected. A stored
// duration that is not known takes the one this open read (null when still
// not known), and the position is kept within it. Resuming a
// connected session changes nothing and answers the session. When the
// current item no longer opens, the resume continues as a next over it
// (resumeOver). A busy decoder answers 503 audio_engine_unavailable with
// Retry-After, an unreachable one 500 internal_error, checks that run out of
// time and a library that cannot be read 409 library_unavailable; all change nothing.
func (s *appServer) ResumePlayback(ctx context.Context, req appapi.ResumePlaybackRequestObject) (appapi.ResumePlaybackResponseObject, error) {
	if answer := s.phoneControl(ctx, opResume, nodeapi.Resume, req.SessionId, req.Body, false); answer != nil {
		return answer, nil
	}
	var refused *playback.ItemError
	// pause is the pause's hold, given back after the commit.
	var pause audio.HoldID
	deadline := s.advanceDeadlineFrom(time.Now()) // the resume's own transaction counts too
	answer := s.transport(ctx, opResume, req.SessionId, req.Body, func(ctx context.Context, t lockedFile) (bool, func(), error) {
		if t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusConnected) {
			return false, nil, nil
		}
		kept := t.storedPosition()
		opened, over, err := s.openCurrent(ctx, opResume, t, kept)
		if err != nil {
			refused = over // the answer is replaced by resumeOver
			return false, nil, err
		}
		// A duration the item's earlier open left unknown (a slow share) is
		// the one this open read, within the same check bound (FR-AUDIO-022);
		// the kept position never lies above a known duration. The decoder
		// was opened at the unclamped position: when that lies past the
		// file's end, it starts at the end and the natural end follows.
		dur := t.p.MediaDurationMs
		if dur == nil {
			dur = opened.durationMs
		}
		if dur != nil {
			kept = min(kept, *dur)
		}
		inc, err := t.q.SetFileSessionTransport(ctx, db.SetFileSessionTransportParams{
			ID: t.id, SourceStatus: string(appapi.PlaybackSessionSourceStatusConnected), QueueCurrentPosition: *t.p.QueueCurrentPosition, MediaPositionMs: kept, MediaDurationMs: dur,
		})
		if err != nil {
			opened.close()
			return false, nil, err
		}
		sid := store.UUIDOf(t.id)
		if answer := s.playItem(ctx, opResume, sid, inc, opened.take(), kept); answer != nil {
			return false, nil, stepAnswer{answer: answer}
		}
		// The pause's hold is taken out under the lock and given back only
		// once the resume is committed (as resumeOver does); a resume that is
		// not committed puts it back before the media is undone.
		pause = s.pauseHolds.take(sid)
		return true, func() {
			if pause != 0 {
				s.pauseHolds.put(sid, pause)
				pause = 0
			}
			s.mediaLost(opResume, t.id)
		}, nil
	})
	if _, ok := answer.(jsonOK); ok {
		s.resumeClients(ctx, opResume, req.SessionId, pause)
	}
	if refused != nil {
		c, _ := CallerFrom(ctx)
		return s.runAdvance(ctx, pgtype.UUID{Bytes: req.SessionId, Valid: true}, advanceRequest{
			op: opResume, trigger: playback.TriggerNext, caller: &c, incarnation: req.Body.Incarnation, resumeOver: refused, deadline: deadline,
		}), nil
	}
	return answer, nil
}

// openCurrent is openAt for the current item of t: resume and seek. A file
// that no longer opens continues as a resume over it (runAdvance,
// advanceRequest.resumeOver).
func (s *appServer) openCurrent(ctx context.Context, op string, t lockedFile, startMs int64) (opened openedItem, over *playback.ItemError, err error) {
	items, err := t.q.ListQueueItems(ctx, t.id)
	if err != nil {
		return openedItem{}, nil, err
	}
	cur := int(*t.p.QueueCurrentPosition)
	if cur >= len(items) {
		return openedItem{}, nil, errors.New("current queue item missing")
	}
	return s.openAt(ctx, op, t, items, cur, startMs)
}

// openAt opens items[pos] of t from startMs on (the prepared item when it is
// this one, takeReady; else openQueueItem: library,
// probe, decoder; the probe within one check timeout, the decode within the
// decoder's own, FirstPCMTimeout; transport sized the deadline).
// openFailure's answers come back as a stepAnswer, and so does a decode that
// gave no audio in time (errDecoderBusy, BUG-086), and so does a library
// that cannot be read (409 library_unavailable, ADR 0181). Another file that does not open
// comes back as over, its lastItemError, with a stepAnswer the caller
// replaces by its own answer.
func (s *appServer) openAt(ctx context.Context, op string, t lockedFile, items []db.ListQueueItemsRow, pos int, startMs int64) (opened openedItem, over *playback.ItemError, err error) {
	roots := map[pgtype.UUID]*library.Root{}
	pctx, pcancel := context.WithTimeout(ctx, s.checkTimeout())
	defer pcancel()
	if startMs == 0 {
		if opened, ok := s.takeReady(pctx, op, t.q, roots, t.id, items[pos]); ok {
			return opened, nil, nil
		}
	}
	opened, err = s.openQueueItem(ctx, pctx, op, t.q, roots, items[pos], startMs)
	if answer := s.openFailure(ctx, op, t.id, pos, err); answer != nil {
		return openedItem{}, nil, stepAnswer{answer: answer}
	}
	if opened.slow {
		return openedItem{}, nil, stepAnswer{answer: errDecoderBusy}
	}
	if opened.away {
		return openedItem{}, nil, stepAnswer{answer: errLibraryUnavailable}
	}
	if !opened.ok {
		over = &playback.ItemError{Position: pos, FileName: items[pos].FileName, Title: storedText(items[pos].Title), Code: string(opened.code)}
		return openedItem{}, over, stepAnswer{answer: errTransportNotActive}
	}
	return opened, nil, nil
}

// transport runs a pause, resume, seek, chosen item or repeat change: one
// transaction under the session lock (lockFileSession), the step, then
// commitTransport for a change. A resume's, seek's or chosen item's
// transaction also covers its item check (one library check timeout).
func (s *appServer) transport(ctx context.Context, op string, sessionID openapi_types.UUID, body *appapi.IncarnationBinding, step transportStep) transportAnswer {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated
	}
	if body == nil {
		return errIncarnationRequired()
	}
	timeout := store.QueryTimeout + holdTimeout
	if op == opResume || op == opSeek || op == opPlayItem {
		timeout += candidateTimeout(s.checkTimeout())
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err)
	}
	defer rollbackFirst(ctx, tx)
	t, refusal := s.lockFileSession(dctx, op, s.queries.WithTx(tx), &c, pgtype.UUID{Bytes: sessionID, Valid: true}, body.Incarnation)
	if refusal != nil {
		return refusal
	}
	changed, undo, err := step(dctx, t)
	var sa stepAnswer
	switch {
	case errors.As(err, &sa):
		return sa.answer
	case err != nil:
		if undo != nil {
			// The media changed before the store failed: the row lock is
			// freed first, so mediaLost does not wait on it.
			rollbackFirst(ctx, tx)
			undo()
		}
		return s.storeFailure(ctx, op, err)
	case !changed:
		out, err := s.buildSession(dctx, t.q, t.id)
		if err != nil {
			return s.storeFailure(ctx, op, err)
		}
		return jsonOK{body: out}
	}
	return s.commitTransport(ctx, op, tx, t, false, undo)
}

// commitTransport finishes a stored transport change: the answer is read in
// the transaction (with the registry already changed, so it shows the new
// state), the audience and the transaction's ID too, then the commit and
// playbackSession changed to
// the origin's audience, after queue changed when queueChanged (a lap that
// took a new order). The commit does not end with the request, and a
// failed one is looked up (transportStored): a change that got stored counts
// as committed. undo runs when the change is not committed (for a change of
// the media: mediaLost), after the transaction is rolled back, so the
// session row lock is free for it. Every step here runs on afterMedia (the
// caller may already have changed the media): a client that goes away, or
// a slow hold before, does not fail a change the engine already made.
func (s *appServer) commitTransport(ctx context.Context, op string, tx pgx.Tx, t lockedFile, queueChanged bool, undo func()) transportAnswer {
	committed := false
	defer func() {
		if !committed && undo != nil {
			rollbackFirst(ctx, tx)
			undo()
		}
	}()
	cctx, cancel := afterMedia(ctx)
	defer cancel()
	out, err := s.buildSession(cctx, t.q, t.id)
	if err != nil {
		return s.storeFailure(ctx, op, err)
	}
	aud, err := audience.Origin(cctx, t.q, t.origin)
	if err != nil {
		return s.storeFailure(ctx, op, err)
	}
	xid, err := t.q.CurrentTxID(cctx)
	if err != nil {
		return s.storeFailure(ctx, op, err)
	}
	if err := tx.Commit(cctx); err != nil {
		if s.afterFailedCommit != nil {
			s.afterFailedCommit() // tests: another change before the lookup
		}
		if !s.transportStored(ctx, t, xid) {
			return s.storeFailure(ctx, op, err)
		}
	}
	committed = true
	s.prepareAgain(store.UUIDOf(t.id))
	if queueChanged {
		s.publish(ctx, events.Changed(events.ResourceQueue, store.UUIDOf(t.id)), aud)
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(t.id)), aud)
	return jsonOK{body: out}
}

// transportStored reports whether a transport change was stored although its
// commit answered an error (for example the connection broke after the
// server applied it), by the outcome of its own transaction xid
// (CurrentTxID, read in it before the commit): stored only when PostgreSQL
// reports it committed. Another change of the session that committed after
// a rollback (a control that waited on the row lock) is not this change.
// The outcome is asked first: committed or aborted answers at once, even
// while another change holds the session row lock. Only a commit still in
// progress is waited for, on the row lock (a session that is gone no longer
// holds one), and then asked again. A lookup that fails, or any other
// outcome, counts as not stored.
func (s *appServer) transportStored(ctx context.Context, t lockedFile, xid int64) bool {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	status, err := s.queries.TxStatus(cctx, xid)
	if err != nil {
		return false
	}
	if status == "in progress" {
		if _, err := s.queries.LockPlaybackSession(cctx, t.id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false
		}
		if status, err = s.queries.TxStatus(cctx, xid); err != nil {
			return false
		}
	}
	return status == "committed"
}

// SetRepeatMode sets the repeat mode of a file session (setRepeatMode;
// FR-AUDIO-017, IR-AUDIO-003, DR-AUDIO-003). The mode the session already
// has changes nothing and answers the session; a new one increases the
// incarnation, so an advance that saw the old mode cannot end the session
// (nextEndGate). Item, position, queue and source status stay.
func (s *appServer) SetRepeatMode(ctx context.Context, req appapi.SetRepeatModeRequestObject) (appapi.SetRepeatModeResponseObject, error) {
	if req.Body == nil || !req.Body.Mode.Valid() {
		return fieldErrors(errcode.ValidationFailed, "The repeat mode must be off, all or one.", FieldProblem{Field: "/mode", Problem: ProblemInvalidFormat}), nil
	}
	mode := req.Body.Mode
	return s.transport(ctx, opRepeat, req.SessionId, &appapi.IncarnationBinding{Incarnation: req.Body.Incarnation}, func(ctx context.Context, t lockedFile) (bool, func(), error) {
		if t.repeatMode() == mode {
			return false, nil, nil
		}
		_, err := t.q.SetSessionRepeatMode(ctx, db.SetSessionRepeatModeParams{ID: t.id, RepeatMode: string(mode)})
		return err == nil, nil, err
	}), nil
}
