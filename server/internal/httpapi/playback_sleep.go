package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

func init() { implementApp(opSleep) }

const (
	opSleep = "setSleepTimer"
	// sleepFade is how long the music gets quieter before it ends, in
	// sleepSteps steps.
	sleepFade  = 20 * time.Second
	sleepSteps = 16
	// sleepEndTime bounds the end of the session.
	sleepEndTime = time.Minute
)

func (e apiError) VisitSetSleepTimerResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitSetSleepTimerResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// SetSleepTimer keeps when a session ends by itself (setSleepTimer), for
// everyone with Use on its origin. The time is only in memory, as the session
// itself does not survive the server.
func (s *appServer) SetSleepTimer(ctx context.Context, req appapi.SetSleepTimerRequestObject) (appapi.SetSleepTimerResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil || !bodyHas(ctx, "minutes") {
		return fieldErrors(errcode.ValidationFailed, "The request needs minutes.", FieldProblem{Field: "/minutes", Problem: ProblemRequired}), nil
	}
	if m := req.Body.Minutes; m != nil && (*m < 1 || *m > 720) {
		return fieldErrors(errcode.ValidationFailed, "The minutes must be 1 to 720.", FieldProblem{Field: "/minutes", Problem: ProblemOutOfRange}), nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}
	row, err := s.queries.GetPlaybackSession(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, opSleep, err), nil
	}
	p := row.PlaybackSession
	origin := playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)
	use, err := canUseOrigin(dctx, s.queries, c, origin)
	switch {
	case err != nil:
		return s.storeFailure(ctx, opSleep, err), nil
	case !use:
		return errNotFound, nil
	case !playback.LiveLifecycle(p.Lifecycle):
		return errTransportNotActive, nil
	}
	var at time.Time
	if req.Body.Minutes != nil {
		at = s.now().Add(time.Duration(*req.Body.Minutes) * time.Minute)
	}
	s.sessions.SetSleep(req.SessionId, at)
	if !at.IsZero() {
		go func() {
			_ = supervise.Recover(s.log, "sleep timer", func() error {
				s.fallAsleep(context.WithoutCancel(ctx), req.SessionId, at)
				return nil
			})
		}()
	}
	v, err := s.buildSession(dctx, s.queries, id)
	if err != nil {
		return s.storeFailure(ctx, opSleep, err), nil
	}
	if aud, err := audience.Origin(dctx, s.queries, origin); err == nil {
		s.publish(ctx, events.Changed(events.ResourcePlaybackSession, req.SessionId), aud)
	}
	return jsonOK{body: v}, nil
}

// fallAsleep waits for the time, lets the music get quieter and ends the
// session. It gives up when the session has another time, or none, by then;
// a timer taken away while it gets quieter brings the level back.
func (s *appServer) fallAsleep(ctx context.Context, id uuid.UUID, at time.Time) {
	isStill := func() bool {
		now, ok := s.sessions.Sleep(id)
		return ok && now.Equal(at)
	}
	time.Sleep(at.Sub(s.now()) - sleepFade)
	quieter := false
	for step := sleepSteps - 1; step >= 0 && isStill(); step-- {
		quieter = true
		s.quieten(ctx, id, step*step, sleepSteps*sleepSteps) // even to the ear
		time.Sleep(sleepFade / sleepSteps)
	}
	if !isStill() {
		if quieter {
			s.quieten(ctx, id, 1, 1)
		}
		return
	}
	s.endAsleep(ctx, id, isStill)
}

// endAsleep ends the session unless its timer was changed or taken away just
// now, which brings the level back. An end that began and failed is handed to
// the end-retry job.
func (s *appServer) endAsleep(ctx context.Context, id uuid.UUID, isStill func() bool) {
	ctx, cancel := context.WithTimeout(ctx, sleepEndTime)
	defer cancel()
	session := pgtype.UUID{Bytes: id, Valid: true}
	_, err := s.endSession(ctx, session, endBecause(appapi.PlaybackSessionEndReasonStopped), func(context.Context, *db.Queries, sessionHead) error {
		if !isStill() {
			return errEndNotBegun
		}
		return nil
	})
	switch {
	case err == nil, errors.Is(err, pgx.ErrNoRows):
	case errors.Is(err, errEndNotBegun):
		s.quieten(ctx, id, 1, 1)
	default:
		s.endFailed(ctx, session, opSleep, err)
	}
}

// quieten sends the speakers of a session part/of their level. Nothing is
// stored, so the levels shown stay and the next playback has them.
func (s *appServer) quieten(ctx context.Context, session uuid.UUID, part, of int) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	id := pgtype.UUID{Bytes: session, Valid: true}
	row, err := s.queries.GetPlaybackSession(dctx, id)
	if err != nil {
		return // gone, or the end will tell
	}
	members, err := s.queries.SessionVolumeTargets(dctx, id)
	if err != nil {
		return
	}
	p := row.PlaybackSession
	var master *int
	if p.MasterVolume != nil {
		m := int(*p.MasterVolume)
		master = &m
	}
	a := volumeApplied{
		session: id, file: playback.HasServerMedia(p.Source), joining: map[uuid.UUID]bool{},
		binding: common.SessionBinding{SessionId: session, RuntimeId: store.UUIDOf(p.RuntimeID), Incarnation: int(p.Incarnation)},
	}
	for _, m := range members {
		speaker := store.UUIDOf(m.ID)
		if !notEnded(m.MemberStatus) || !s.liveness.Online(speaker) {
			continue
		}
		a.joining[speaker] = m.MemberStatus != string(appapi.SessionMemberStatusPlaying)
		a.targets = append(a.targets, playback.VolumeTarget{
			Target: nodes.Target{SpeakerID: speaker, Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity},
			Volume: playback.OutputVolume(int(m.IndividualVolume), master) * part / of,
		})
	}
	_ = s.sendVolumes(ctx, opSleep, a) // it logged each failure
}
