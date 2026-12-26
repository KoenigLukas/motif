package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// PresenceOptions configures a PlaybackPresence.
type PresenceOptions struct {
	Pool *pgxpool.Pool
	// Liveness tells which members are still online.
	Liveness *nodes.Liveness
	// Events is the live-update hub; playbackSession changes go to it.
	Events *events.Hub
	// Deadlines is kicked when a session is to end; nil means none.
	Deadlines *playback.Deadlines
	// Now is the clock of the source deadlines; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// PlaybackPresence applies a member node's change to offline to its live
// session (FR-PLAY-011): the member becomes recovering and keeps its
// reservation; when it was the session's capture node (the required
// source) or every member is offline now, the session's source deadline is
// set to now, so the deadline job ends it through the end-session routine.
// A member that comes back is prepared again by the Rejoiner (handed over by
// the NodeReconciler, ADR 0078 points 2 and 3) and recovers through its next
// authority renewal (RenewPlaybackAuthority). Its Changed method is chained into the liveness
// tracker's callback by internal/server.
type PlaybackPresence struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	liveness  *nodes.Liveness
	events    *events.Hub
	deadlines *playback.Deadlines
	now       func() time.Time
	log       *slog.Logger
}

// NewPlaybackPresence returns the presence hook.
func NewPlaybackPresence(o PresenceOptions) *PlaybackPresence {
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	p := &PlaybackPresence{pool: o.Pool, liveness: o.Liveness, events: o.Events, deadlines: o.Deadlines, now: o.Now, log: o.Logger}
	if o.Pool != nil {
		p.queries = db.New(o.Pool)
	}
	return p
}

// Changed is the liveness callback (nodes.Options.Changed). Only a change to
// offline does anything. Failures are logged.
func (p *PlaybackPresence) Changed(speakerID uuid.UUID, online bool) {
	if online || p == nil || p.pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), store.QueryTimeout)
	defer cancel()
	sessionID, aud, kick, err := p.memberOffline(ctx, pgtype.UUID{Bytes: speakerID, Valid: true})
	if err != nil {
		p.log.LogAttrs(ctx, slog.LevelError, "offline session member not recorded",
			slog.String("speaker_id", speakerID.String()), slog.String("error", err.Error()))
		return
	}
	if aud != nil {
		p.events.PublishLogged(ctx, p.log, events.Changed(events.ResourcePlaybackSession, sessionID), *aud)
	}
	if kick {
		p.deadlines.Kick()
	}
}

// memberOffline records the change in one transaction under the session
// lock. aud is nil when nothing changed.
func (p *PlaybackPresence) memberOffline(ctx context.Context, speakerID pgtype.UUID) (uuid.UUID, *events.Audience, bool, error) {
	sid, err := p.queries.SessionOfMember(ctx, speakerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil, false, nil
	} else if err != nil {
		return uuid.Nil, nil, false, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, nil, false, err
	}
	defer store.RollbackLive(tx, ctx)
	q := p.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(ctx, sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil, false, nil
	} else if err != nil {
		return uuid.Nil, nil, false, err
	}
	if !playback.LiveLifecycle(l.Lifecycle) {
		return uuid.Nil, nil, false, nil // stopping is terminal
	}
	member, err := q.GetSessionMemberStatus(ctx, db.GetSessionMemberStatusParams{SessionID: sid, SpeakerID: speakerID})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil, false, nil // left the session meanwhile
	} else if err != nil {
		return uuid.Nil, nil, false, err
	}
	r, err := q.GetPlaybackSession(ctx, sid)
	if err != nil {
		return uuid.Nil, nil, false, err
	}
	s := r.PlaybackSession
	changed, kick := false, false
	if member != string(appapi.SessionMemberStatusRecovering) {
		if _, err := q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{
			SessionID: sid, SpeakerID: speakerID, MemberStatus: string(appapi.SessionMemberStatusRecovering),
		}); err != nil {
			return uuid.Nil, nil, false, err
		}
		changed = true
	}
	end, status := false, appapi.PlaybackSessionSourceStatus(s.SourceStatus)
	if s.CaptureSpeakerID.Valid && s.CaptureSpeakerID == speakerID {
		end, status = true, appapi.PlaybackSessionSourceStatusSourceError // the required source is gone
	} else {
		targets, err := q.SessionStopTargets(ctx, sid)
		if err != nil {
			return uuid.Nil, nil, false, err
		}
		end = true
		for _, t := range targets {
			if p.liveness.Online(store.UUIDOf(t.ID)) {
				end = false
				break
			}
		}
		if end {
			// Terminal like the capture node's loss: source_error, so a
			// source event racing the deadline job cannot move the deadline
			// (FR-PLAY-011).
			status = appapi.PlaybackSessionSourceStatusSourceError
		}
	}
	if end && (s.SourceDeadlineAt == nil || s.SourceDeadlineAt.After(p.now())) {
		now := p.now()
		if _, err := q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{ID: sid, SourceStatus: string(status), SourceDeadlineAt: &now}); err != nil {
			return uuid.Nil, nil, false, err
		}
		changed, kick = true, true
	}
	if !changed {
		return uuid.Nil, nil, false, nil
	}
	aud, err := audience.Origin(ctx, q, playback.SessionOrigin(s.OriginSpeakerID, s.OriginRoomID, s.OriginGroupID))
	if err != nil {
		return uuid.Nil, nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, nil, false, err
	}
	return store.UUIDOf(sid), &aud, kick, nil
}
