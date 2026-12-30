package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The song of a Spotify session and its cover (FR-AUDIO-004, FR-PLAY-007).
// What somebody listens to never reaches a log line or an error text.

const (
	opSpotifyTrack = "setSpotifyTrack"
	// maxSpotifyCoverReads is how many covers are read from the service at the
	// same time; more wait. Each takes up to spotify.MaxCoverBytes of memory.
	maxSpotifyCoverReads = 8
	// spotifyCoverWait bounds reading a cover, the wait for a place included.
	// The service has the picture in memory.
	spotifyCoverWait = 2 * time.Second
)

// SetTrack keeps what the session's receiver plays, nil for nothing, and the
// controls it takes, and announces a change; the incarnation stays. track
// comes from a snapshot of the Watcher, which has cleaned it. A session that
// is gone, ending or not Spotify's keeps nothing, which is no error. After an
// error nothing changed and the caller tries again. Call it for one session at
// a time, in the order of the snapshots.
func (x *SpotifySessions) SetTrack(ctx context.Context, session uuid.UUID, track *spotify.Track, controls spotify.Controls) error {
	return x.app.setSpotifyTrack(ctx, session, track, controls)
}

// setSpotifyTrack writes nothing to the database: the session lock orders the
// change against the end of the session, which clears the track.
func (s *appServer) setSpotifyTrack(ctx context.Context, session uuid.UUID, track *spotify.Track, controls spotify.Controls) error {
	var t spotify.Track
	if track != nil && track.Title != "" {
		t = *track
	}
	c := playback.PhoneControls{Pause: controls.Toggle, Resume: controls.Toggle, Next: controls.Next, Previous: controls.Previous}
	if s.sessions.SpotifyTrack(session) == t && s.sessions.PhoneControls(session) == c {
		return nil // most snapshots change something else
	}
	id := pgtype.UUID{Bytes: session, Valid: true}
	undo := func() {}
	aud, refused := inTx(ctx, s, opSpotifyTrack, pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (*events.Audience, error) {
		if _, err := q.LockPlaybackSession(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		r, err := q.GetPlaybackSession(ctx, id)
		if err != nil {
			return nil, err
		}
		p := r.PlaybackSession
		if p.Source != string(appapi.SourceKindSpotify) || !playback.LiveLifecycle(p.Lifecycle) {
			return nil, nil
		}
		aud, err := audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
		if err != nil {
			return nil, err
		}
		newTrack, undoTrack := s.sessions.SetSpotifyTrack(session, t)
		newControls, undoControls := s.sessions.SetPhoneControls(session, c)
		undo = func() { undoTrack(); undoControls() }
		if !newTrack && !newControls {
			return nil, nil
		}
		return &aud, nil
	})
	if refused != nil {
		undo()
		return &SpotifySessionError{Operation: opSpotifyTrack, Code: refused.code}
	}
	if aud != nil {
		s.publish(ctx, events.Changed(events.ResourcePlaybackSession, session), *aud)
	}
	return nil
}

// spotifyTrackView is PlaybackSession.spotifyTrack: nil without a track and
// once the session ends.
func spotifyTrackView(r *playback.Registry, p db.PlaybackSession) *appapi.SpotifyTrack {
	t := r.SpotifyTrack(store.UUIDOf(p.ID))
	if t.Title == "" || !playback.LiveLifecycle(p.Lifecycle) {
		return nil
	}
	out := &appapi.SpotifyTrack{Title: t.Title, Artist: optionalText(t.Artist), Album: optionalText(t.Album), Url: optionalText(t.URL)}
	if t.CoverID != uuid.Nil {
		out.CoverId = &t.CoverID
	}
	return out
}

// spotifyCoverCurrent reports whether cover belongs to what the session plays
// now.
func (s *appServer) spotifyCoverCurrent(session, cover uuid.UUID) bool {
	return cover != uuid.Nil && s.sessions.SpotifyTrack(session).CoverID == cover
}

// spotifyCover reads a picture from the Spotify service, which checks its type
// and size (spotify.Client.Cover). False when the service does not give it in
// time, and when the song changed or the session ended meanwhile.
func (s *appServer) spotifyCover(ctx context.Context, session, cover uuid.UUID) (playback.Cover, bool) {
	if s.spotify == nil {
		return playback.Cover{}, false
	}
	wait, cancel := context.WithTimeout(ctx, spotifyCoverWait)
	defer cancel()
	c, err := func() (spotify.Cover, error) {
		select {
		case s.spotifyCovers <- struct{}{}:
			defer func() { <-s.spotifyCovers }()
			return s.spotify.Client.Cover(wait, cover)
		case <-wait.Done():
			return spotify.Cover{}, wait.Err()
		}
	}()
	if err != nil {
		level := slog.LevelWarn
		if errors.Is(err, spotify.ErrNotFound) || ctx.Err() != nil {
			level = slog.LevelDebug // the song has just changed, or the caller left
		}
		s.log.LogAttrs(ctx, level, "spotify cover not read", slog.String("operation", opSessionCover), slog.String("error", err.Error()))
		return playback.Cover{}, false
	}
	return playback.Cover{ID: cover, Media: c.MediaType, Data: c.Data}, s.spotifyCoverCurrent(session, cover)
}
