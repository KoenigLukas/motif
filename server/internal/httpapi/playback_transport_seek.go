package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp(opSeek)
}

// Seek within the current file (seekPlayback; FR-AUDIO-017, FR-APP-016,
// IR-AUDIO-003, D-231, ADR 0103). See server/docs/internals/
// playback-transport.md, "seekPlayback".

const opSeek = "seekPlayback"

var errSeekUnavailable = apiError{code: errcode.SeekUnavailable, msg: "The file's duration is not known, so the session cannot move within it."}

func (e apiError) VisitSeekPlaybackResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitSeekPlaybackResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitSeekPlaybackResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}

// VisitSeekPlaybackResponse completes transportAnswer; seek never gives it.
func (e staleQueueRevision) VisitSeekPlaybackResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// errSeekOutOfRange answers a position at or after the file's duration.
func errSeekOutOfRange() apiError {
	return fieldErrors(errcode.ValidationFailed, "The position must lie before the end of the file.",
		FieldProblem{Field: "/positionMs", Problem: ProblemOutOfRange})
}

// SeekPlayback moves a file session to positionMs within its current item
// (seekPlayback; FR-AUDIO-017, IR-AUDIO-003, ADR 0103). After the transport
// checks (lockFileSession), a duration that is not known answers 409
// seek_unavailable and a position at or after it 400 validation_failed;
// both change nothing. A paused session stores the position and stays
// paused (the next resume opens there), without media work. A connected one
// holds its clients, opens the current item again at the position
// (openCurrent, the same bounded check as resumePlayback), stores it, plays
// it with a new engine token (the replaced item's end is then stale) and
// gives the clients back after the commit. Every seek is a change, also to
// the present position: the incarnation advances once and playbackSession
// changed is published. A file that no longer opens continues as a resume
// over it (resumeOver); checks that run out of time and a library that cannot be read answer 409
// library_unavailable, a busy decoder 503 audio_engine_unavailable; both
// change nothing.
func (s *appServer) SeekPlayback(ctx context.Context, req appapi.SeekPlaybackRequestObject) (appapi.SeekPlaybackResponseObject, error) {
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs incarnation and positionMs.",
			FieldProblem{Field: "/incarnation", Problem: ProblemRequired}, FieldProblem{Field: "/positionMs", Problem: ProblemRequired}), nil
	}
	pos := int64(req.Body.PositionMs)
	if pos < 0 {
		return errSeekOutOfRange(), nil
	}
	var refused *playback.ItemError
	// hold is the seek's own hold of a connected session's clients, given
	// back at the end, whatever the answer.
	var hold audio.HoldID
	defer func() { s.resumeClients(ctx, opSeek, req.SessionId, hold) }()
	deadline := s.advanceDeadlineFrom(time.Now()) // the seek's own transaction counts too
	answer := s.transport(ctx, opSeek, req.SessionId, &appapi.IncarnationBinding{Incarnation: req.Body.Incarnation}, func(ctx context.Context, t lockedFile) (bool, func(), error) {
		dur := t.p.MediaDurationMs
		switch {
		case dur == nil:
			return false, nil, stepAnswer{answer: errSeekUnavailable}
		case pos >= *dur:
			return false, nil, stepAnswer{answer: errSeekOutOfRange()}
		}
		params := db.SetFileSessionTransportParams{
			ID: t.id, SourceStatus: t.p.SourceStatus, QueueCurrentPosition: *t.p.QueueCurrentPosition, MediaPositionMs: pos, MediaDurationMs: dur,
		}
		if t.p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused) {
			_, err := t.q.SetFileSessionTransport(ctx, params)
			return err == nil, nil, err
		}
		sid := store.UUIDOf(t.id)
		// The clients go to lobby before the item is opened again, as for an
		// advance on a playing session, so no listener hears the jump.
		hold = s.holdClients(ctx, opSeek, sid)
		opened, over, err := s.openCurrent(ctx, opSeek, t, pos)
		if err != nil {
			refused = over // the answer is replaced by resumeOver
			return false, nil, err
		}
		inc, err := t.q.SetFileSessionTransport(ctx, params)
		if err != nil {
			opened.close()
			return false, nil, err
		}
		if answer := s.playItem(ctx, opSeek, sid, inc, opened.take(), pos); answer != nil {
			return false, nil, stepAnswer{answer: answer}
		}
		return true, func() { s.mediaLost(opSeek, t.id) }, nil
	})
	if refused != nil {
		// The seek's hold stays until the advance over the item is done.
		c, _ := CallerFrom(ctx)
		return s.runAdvance(ctx, pgtype.UUID{Bytes: req.SessionId, Valid: true}, advanceRequest{
			op: opSeek, trigger: playback.TriggerNext, caller: &c, incarnation: req.Body.Incarnation, resumeOver: refused, deadline: deadline,
		}), nil
	}
	return answer, nil
}
