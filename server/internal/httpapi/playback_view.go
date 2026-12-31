package httpapi

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Playback session views (PlaybackSession, FR-PLAY-007) and the audience of
// session events, shared by the playback operations.

// canUseOrigin reports whether the caller has Use on a session's origin
// (FR-PLAY-007, FR-GRP-004), for example to show a conflicting session's ID.
func canUseOrigin(ctx context.Context, q *db.Queries, c Caller, origin appapi.Target) (bool, error) {
	id := pgtype.UUID{Bytes: origin.Id, Valid: true}
	rt := RightsOn(q)
	switch origin.Kind {
	case appapi.TargetKindRoom:
		return rt.CanUseRoom(ctx, c, id)
	case appapi.TargetKindSpeakerGroup:
		return rt.CanUseSpeakerGroup(ctx, c, id)
	}
	return rt.CanUseSpeaker(ctx, c, id)
}

// buildSession reads one live session as the PlaybackSession answer: the
// origin's current name (originName; a session is only shown to callers with
// Use on its origin, so the name reveals nothing more), the stored end reason once the session is ending, members
// with their online state and resulting output volume, the skipped members
// from the registry, the capture speaker of a Bluetooth session, and for a file session its queue state
// (fileSessionView). bluetoothPairing is left out (A5.10). No row:
// pgx.ErrNoRows. canControl and each member's canSetVolume say what the
// caller of ctx may do now (D-268); both are false for a view without one.
func (s *appServer) buildSession(ctx context.Context, q *db.Queries, id pgtype.UUID) (appapi.PlaybackSession, error) {
	r, err := q.GetPlaybackSession(ctx, id)
	if err != nil {
		return appapi.PlaybackSession{}, err
	}
	ms, err := q.ListSessionMembers(ctx, []pgtype.UUID{id})
	if err != nil {
		return appapi.PlaybackSession{}, err
	}
	p := r.PlaybackSession
	var master *int
	if p.MasterVolume != nil {
		m := int(*p.MasterVolume)
		master = &m
	}
	out := appapi.PlaybackSession{
		Id:           openapi_types.UUID(p.ID.Bytes),
		Incarnation:  int(p.Incarnation),
		Origin:       playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID),
		Lifecycle:    appapi.PlaybackSessionLifecycle(p.Lifecycle),
		SourceStatus: appapi.PlaybackSessionSourceStatus(p.SourceStatus),
		MasterVolume: master,
		Members:      make([]appapi.SessionMember, 0, len(ms)),
		StartedAt:    p.StartedAt.UTC(),
	}
	originName := r.OriginName
	out.OriginName = &originName
	if p.EndReason != nil {
		er := appapi.PlaybackSessionEndReason(*p.EndReason)
		out.EndReason = &er
	}
	out.Source.Kind = appapi.SourceKind(p.Source)
	out.Source.DisplayName = p.DisplayName
	if p.CaptureSpeakerID.Valid {
		capture := openapi_types.UUID(p.CaptureSpeakerID.Bytes)
		out.SourceSpeakerId = &capture
	}
	if p.SourceDeadlineAt != nil {
		d := p.SourceDeadlineAt.UTC()
		out.SourceDeadlineAt = &d
	}
	if at, ok := s.sessions.Sleep(store.UUIDOf(id)); ok {
		at = at.UTC()
		out.SleepAt = &at
	}
	if p.StartedBy.Valid && r.StartedByUsername != nil {
		out.StartedBy = &appapi.UserRef{Id: openapi_types.UUID(p.StartedBy.Bytes), Username: *r.StartedByUsername}
	}
	for _, m := range ms {
		iv := int(m.IndividualVolume)
		out.Members = append(out.Members, appapi.SessionMember{
			Speaker:          appapi.SpeakerRef{Id: openapi_types.UUID(m.SpeakerID.Bytes), Name: m.SpeakerName, Online: s.liveness.Online(store.UUIDOf(m.SpeakerID))},
			Status:           appapi.SessionMemberStatus(m.MemberStatus),
			IndividualVolume: iv,
			OutputVolume:     playback.OutputVolume(iv, master),
		})
	}
	if err := sessionRights(ctx, q, &out, ms); err != nil {
		return appapi.PlaybackSession{}, err
	}
	out.BluetoothTrack = bluetoothTrackView(s.sessions, p)
	out.SpotifyTrack = spotifyTrackView(s.sessions, p)
	out.Controls = controlsView(s.sessions, p)
	skipped := s.sessions.Skipped(store.UUIDOf(id))
	out.SkippedSpeakerIds = append(make([]common.Id, 0, len(skipped)), skipped...)
	if out.File, err = s.fileSessionView(ctx, q, p); err != nil {
		return appapi.PlaybackSession{}, err
	}
	if out.File != nil {
		out.File.LastItemError = lastItemErrorView(s.sessions, store.UUIDOf(id))
	}
	return out, nil
}

// sessionRights sets canControl (Use on the origin) and each member's
// canSetVolume (effective Use on the speaker), the latter for all members in
// one query. ms are the members of out, in the same order.
func sessionRights(ctx context.Context, q *db.Queries, out *appapi.PlaybackSession, ms []db.ListSessionMembersRow) error {
	control := false
	var rights map[pgtype.UUID]ItemRights
	if c, ok := CallerFrom(ctx); ok {
		var err error
		if control, err = canUseOrigin(ctx, q, c, out.Origin); err != nil {
			return err
		}
		ids := make([]pgtype.UUID, len(ms))
		for i, m := range ms {
			ids[i] = m.SpeakerID
		}
		if rights, err = RightsOn(q).Speakers(ctx, c, ids); err != nil {
			return err
		}
	}
	out.CanControl = &control
	for i, m := range ms {
		use := rights[m.SpeakerID].Use
		out.Members[i].CanSetVolume = &use
	}
	return nil
}

// lastItemErrorView is the file view's lastItemError: the item the last
// advance skipped (Registry.LastItemError, nextQueueItem), nil when none.
func lastItemErrorView(r *playback.Registry, id uuid.UUID) *itemErrorView {
	e, ok := r.LastItemError(id)
	if !ok {
		return nil
	}
	return itemErrorViewOf(e)
}

// itemErrorViewOf maps a skipped item to PlaybackSession.file.lastItemError.
func itemErrorViewOf(e playback.ItemError) *itemErrorView {
	return &itemErrorView{Code: appapi.PlaybackSessionFileLastItemErrorCode(e.Code), FileName: e.FileName, Title: optionalText(e.Title), Position: e.Position}
}

// itemErrorView is the type of PlaybackSession.file.lastItemError.
type itemErrorView = struct {
	Code     appapi.PlaybackSessionFileLastItemErrorCode `json:"code"`
	FileName string                                      `json:"fileName"`
	Position int                                         `json:"position"`
	Title    *string                                     `json:"title,omitempty"`
}

// playbackView derives the PlaybackSummary of speakers, rooms and groups from
// the live sessions for one caller (FR-PLAY-007): idle without a session,
// starting while the session starts or all its members still start, playing
// otherwise (an active reservation, not audible output), and busy, without
// session or origin, when the caller has no Use on the session's origin. It
// reads the sessions of all the speakers it is given in one query.
type playbackView struct {
	ctx    context.Context
	q      *db.Queries
	c      Caller
	rows   map[pgtype.UUID][]db.SpeakerPlaybackRowsRow
	canUse map[pgtype.UUID]bool
}

// loadPlayback reads the sessions of the given speakers.
func loadPlayback(ctx context.Context, q *db.Queries, c Caller, speakerIDs []pgtype.UUID) (*playbackView, error) {
	v := &playbackView{ctx: ctx, q: q, c: c, rows: map[pgtype.UUID][]db.SpeakerPlaybackRowsRow{}, canUse: map[pgtype.UUID]bool{}}
	if len(speakerIDs) == 0 {
		return v, nil
	}
	rows, err := q.SpeakerPlaybackRows(ctx, speakerIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		v.rows[r.SpeakerID] = append(v.rows[r.SpeakerID], r)
	}
	return v, nil
}

// summary is the playback state of the target made of the given speakers.
// own is the target's own origin: a session started from it wins over one
// that only holds some of its speakers. speaker is set for a speaker view,
// which also reports its session volume.
func (v *playbackView) summary(speakerIDs []pgtype.UUID, own *appapi.Target, speaker bool) (appapi.PlaybackSummary, error) {
	var pick *db.SpeakerPlaybackRowsRow
	for _, id := range speakerIDs {
		for i := range v.rows[id] {
			r := &v.rows[id][i]
			o := playback.SessionOrigin(r.OriginSpeakerID, r.OriginRoomID, r.OriginGroupID)
			switch {
			case pick == nil:
				pick = r
			case own != nil && o == *own && playback.SessionOrigin(pick.OriginSpeakerID, pick.OriginRoomID, pick.OriginGroupID) != *own:
				pick = r
			}
		}
	}
	if pick == nil {
		return appapi.PlaybackSummary{State: appapi.PlaybackSummaryStateIdle}, nil
	}
	origin := playback.SessionOrigin(pick.OriginSpeakerID, pick.OriginRoomID, pick.OriginGroupID)
	use, seen := v.canUse[pick.SessionID]
	if !seen {
		var err error
		if use, err = canUseOrigin(v.ctx, v.q, v.c, origin); err != nil {
			return appapi.PlaybackSummary{}, err
		}
		v.canUse[pick.SessionID] = use
	}
	out := appapi.PlaybackSummary{State: appapi.PlaybackSummaryStateBusy}
	if use {
		out.State = appapi.PlaybackSummaryStatePlaying
		if pick.Lifecycle == "starting" || pick.AllStarting {
			out.State = appapi.PlaybackSummaryStateStarting
		}
		sid := openapi_types.UUID(pick.SessionID.Bytes)
		out.SessionId, out.Origin = &sid, &origin
	}
	// sessionVolume is for playing or busy speakers only (PlaybackSummary).
	if speaker && pick.IndividualVolume != nil && out.State != appapi.PlaybackSummaryStateStarting {
		var master *int
		if pick.MasterVolume != nil {
			m := int(*pick.MasterVolume)
			master = &m
		}
		iv := int(*pick.IndividualVolume)
		out.SessionVolume = &struct {
			IndividualVolume common.Percent `json:"individualVolume"`
			OutputVolume     common.Percent `json:"outputVolume"`
		}{IndividualVolume: iv, OutputVolume: playback.OutputVolume(iv, master)}
	}
	return out, nil
}
