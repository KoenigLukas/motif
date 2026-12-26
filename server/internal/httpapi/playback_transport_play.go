package httpapi

import (
	"context"
	"net/http"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp(opPlayItem)
}

// A chosen item of the queue (playQueueItem; FR-AUDIO-017, IR-AUDIO-003,
// D-238). See server/docs/internals/playback-transport.md, "playQueueItem".

const opPlayItem = "playQueueItem"

func (e apiError) VisitPlayQueueItemResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitPlayQueueItemResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitPlayQueueItemResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleQueueRevision) VisitPlayQueueItemResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// PlayQueueItem makes the item at a queue position current at 0 ms and plays
// it (playQueueItem; FR-AUDIO-017, IR-AUDIO-003, D-238), also the current
// one, which starts again. After the transport checks (lockFileSession),
// another queue revision answers 409 stale_queue_revision and a position
// outside the queue 400 validation_failed. The file is opened before any
// client is held (openAt), so a refused choice never silences what plays:
// one that does not open answers 400 item_unsupported, with no other item
// tried and nothing stored. A connected session then holds its clients; a
// paused one becomes connected and gives the pause's hold back after the
// commit. The item's stored error and lastItemError are cleared, and the new
// engine token makes the replaced item's end stale. The queue's order and
// revision, shuffle and repeat stay.
func (s *appServer) PlayQueueItem(ctx context.Context, req appapi.PlayQueueItemRequestObject) (appapi.PlayQueueItemResponseObject, error) {
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs incarnation, queueRevision and position.",
			FieldProblem{Field: "/incarnation", Problem: ProblemRequired}, FieldProblem{Field: "/queueRevision", Problem: ProblemRequired},
			FieldProblem{Field: "/position", Problem: ProblemRequired}), nil
	}
	pos := req.Body.Position
	// hold is this request's own hold of a connected session's clients, given
	// back at the end, whatever the answer; pause is the pause's hold, given
	// back once the change is committed.
	var hold, pause audio.HoldID
	defer func() { s.resumeClients(ctx, opPlayItem, req.SessionId, hold) }()
	answer := s.transport(ctx, opPlayItem, req.SessionId, &appapi.IncarnationBinding{Incarnation: req.Body.Incarnation}, func(ctx context.Context, t lockedFile) (bool, func(), error) {
		if stale, ok := staleBoundRevision(advanceRequest{queueRevision: &req.Body.QueueRevision}, t.p.QueueRevision); ok {
			return false, nil, stepAnswer{answer: stale}
		}
		items, err := t.q.ListQueueItems(ctx, t.id)
		if err != nil {
			return false, nil, err
		}
		if pos < 0 || pos >= len(items) {
			return false, nil, stepAnswer{answer: fieldErrors(errcode.ValidationFailed, "The queue has no item at this position.",
				FieldProblem{Field: "/position", Problem: ProblemOutOfRange})}
		}
		opened, refused, err := s.openAt(ctx, opPlayItem, t, items, pos, 0)
		if refused != nil {
			return false, nil, stepAnswer{answer: errItemUnsupported}
		}
		if err != nil {
			return false, nil, err
		}
		defer opened.close() // unless the engine took it
		sid := store.UUIDOf(t.id)
		paused := t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused)
		if !paused {
			hold = s.holdClients(ctx, opPlayItem, sid)
		}
		inc, err := t.q.SetFileSessionTransport(ctx, db.SetFileSessionTransportParams{
			ID: t.id, SourceStatus: string(appapi.PlaybackSessionSourceStatusConnected), QueueCurrentPosition: items[pos].Position, MediaPositionMs: 0, MediaDurationMs: opened.durationMs,
		})
		if err != nil {
			return false, nil, err
		}
		if err := t.q.SetQueueItemErrors(ctx, db.SetQueueItemErrorsParams{SessionID: t.id, Positions: []int32{items[pos].Position}, Codes: []string{""}}); err != nil {
			return false, nil, err
		}
		if answer := s.playItem(ctx, opPlayItem, sid, inc, opened.take(), 0); answer != nil {
			return false, nil, stepAnswer{answer: answer}
		}
		undoErr := s.sessions.SetLastItemError(sid, nil)
		if paused {
			pause = s.pauseHolds.take(sid)
		}
		return true, func() {
			if pause != 0 {
				s.pauseHolds.put(sid, pause)
				pause = 0
			}
			s.mediaLost(opPlayItem, t.id)
			undoErr()
		}, nil
	})
	if _, ok := answer.(jsonOK); ok {
		s.resumeClients(ctx, opPlayItem, req.SessionId, pause)
	}
	return answer, nil
}
