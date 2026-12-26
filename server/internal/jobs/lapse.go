package jobs

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// LapseOptions configures the authority-lapse job (ADR 0078 point 1).
type LapseOptions struct {
	Pool *pgxpool.Pool
	// RuntimeID marks this process's sessions; only they lapse.
	RuntimeID pgtype.UUID
	// PlaybackSessions is the registry the renewals record their grants in.
	PlaybackSessions *playback.Registry
	// Playback gives playback.authority_validity (defaults applied).
	Playback config.Playback
	// Events is the live-update hub; playbackSession changes go to it.
	Events *events.Hub
	// Deadlines is kicked when a lapsed capture node ends its session.
	Deadlines *playback.Deadlines
	// Tick is the sweep interval; zero or less means playback.DefaultLapseTick.
	Tick time.Duration
	// Now is the renewals' clock (ClientOptions.Now); nil means time.Now.
	Now func() time.Time
	// OnLapse, when set, runs after a member lapsed (the rejoin trigger of
	// ADR 0078 point 2, Rejoiner.OnLapse). It runs on the sweep goroutine,
	// so it must only hand off, never call a node.
	OnLapse func(sessionID, speakerID uuid.UUID)
	Logger  *slog.Logger
}

// NewPlaybackLapse returns the authority-lapse job bound to the database;
// internal/server runs it.
func NewPlaybackLapse(o LapseOptions) *playback.Lapses {
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	return playback.NewLapses(playback.LapseOptions{
		Registry: o.PlaybackSessions,
		Store: &lapseStore{
			pool: o.Pool, queries: db.New(o.Pool), runtimeID: o.RuntimeID,
			events: o.Events, deadlines: o.Deadlines, now: o.Now, log: o.Logger,
		},
		Validity: o.Playback.WithDefaults().AuthorityValidity.Std(),
		Tick:     o.Tick, Now: o.Now, OnLapse: o.OnLapse, Logger: o.Logger,
	})
}

// lapseStore is the database side of the lapse job.
type lapseStore struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	runtimeID pgtype.UUID
	events    *events.Hub
	deadlines *playback.Deadlines
	now       func() time.Time
	log       *slog.Logger
}

// Members reads every member of this runtime's sessions.
func (s *lapseStore) Members(ctx context.Context) ([]playback.LapseMember, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListPlaybackSessions(dctx)
	if err != nil {
		return nil, err
	}
	sessions := make(map[pgtype.UUID]db.PlaybackSession, len(rows))
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		if r.PlaybackSession.RuntimeID == s.runtimeID {
			sessions[r.PlaybackSession.ID] = r.PlaybackSession
			ids = append(ids, r.PlaybackSession.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	members, err := s.queries.SessionMemberships(dctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]playback.LapseMember, 0, len(members))
	for _, m := range members {
		p := sessions[m.SessionID]
		out = append(out, playback.LapseMember{
			SessionID: store.UUIDOf(m.SessionID), SpeakerID: store.UUIDOf(m.SpeakerID), JoinedAt: m.JoinedAt, Status: m.MemberStatus,
			Lifecycle: p.Lifecycle, Capture: p.CaptureSpeakerID.Valid && p.CaptureSpeakerID == m.SpeakerID,
		})
	}
	return out, nil
}

// Lapse makes the member recovering and, for the capture node, sets the
// session's source to source_error with the deadline now, as a lost capture
// node does (PlaybackPresence, FR-PLAY-011); the deadline job ends it.
func (s *lapseStore) Lapse(ctx context.Context, m playback.LapseMember, endSource bool, still func() bool) (bool, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	aud, kick, err := s.lapse(dctx, m, endSource, still)
	if err != nil || aud == nil {
		return false, err
	}
	s.events.PublishLogged(ctx, s.log, events.Changed(events.ResourcePlaybackSession, m.SessionID), *aud)
	if kick {
		s.deadlines.Kick()
	}
	return true, nil
}

// lapse runs the change in one transaction under the session lock; aud is
// nil when nothing changed.
func (s *lapseStore) lapse(ctx context.Context, m playback.LapseMember, endSource bool, still func() bool) (*events.Audience, bool, error) {
	sid := pgtype.UUID{Bytes: m.SessionID, Valid: true}
	speakerID := pgtype.UUID{Bytes: m.SpeakerID, Valid: true}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer store.RollbackLive(tx, ctx)
	q := s.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(ctx, sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil // ended meanwhile
	} else if err != nil {
		return nil, false, err
	}
	if l.RuntimeID != s.runtimeID || !playback.LiveLifecycle(l.Lifecycle) {
		return nil, false, nil // stopping is terminal
	}
	members, err := q.SessionMemberPlaces(ctx, sid)
	if err != nil {
		return nil, false, err
	}
	i := slices.IndexFunc(members, func(p db.SessionMemberPlacesRow) bool {
		return p.SpeakerID == speakerID && p.JoinedAt.Equal(m.JoinedAt)
	})
	if i < 0 {
		return nil, false, nil // left the session meanwhile, or left it and came back
	}
	if st := members[i].MemberStatus; st != string(appapi.SessionMemberStatusPlaying) && st != string(appapi.SessionMemberStatusStarting) {
		return nil, false, nil
	}
	if !still() {
		return nil, false, nil // a renewal under this lock came first
	}
	if _, err := q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{
		SessionID: sid, SpeakerID: speakerID, MemberStatus: string(appapi.SessionMemberStatusRecovering),
	}); err != nil {
		return nil, false, err
	}
	r, err := q.GetPlaybackSession(ctx, sid)
	if err != nil {
		return nil, false, err
	}
	p := r.PlaybackSession
	kick := false
	if now := s.now(); endSource && (p.SourceDeadlineAt == nil || p.SourceDeadlineAt.After(now)) {
		if _, err := q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{
			ID: sid, SourceStatus: string(appapi.PlaybackSessionSourceStatusSourceError), SourceDeadlineAt: &now,
		}); err != nil {
			return nil, false, err
		}
		kick = true
	}
	aud, err := audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return &aud, kick, nil
}
