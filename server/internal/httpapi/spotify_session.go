package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// The sessions that Spotify opens (FR-AUDIO-004, FR-PLAY-009, ADR 0168 points
// 4 and 5). No operation starts one: startPlayback refuses the source. See
// server/docs/internals/playback-spotify.md.

const (
	opSpotifyStart  = "startSpotifySession"
	opSpotifyEnd    = "endSpotifySession"
	opSpotifySource = "setSpotifyPlaying"
	opSpotifyVolume = "setSpotifyVolume"
)

// errSpotifyPlaces refuses a change of places: a Spotify session stays on the
// target that was chosen in Spotify.
var errSpotifyPlaces = apiError{code: errcode.WrongSource, msg: "Places cannot be added to or taken out of a Spotify session."}

// spotifyStarter is who starts a Spotify session: nobody (its user ID is
// null), with Use on every target, since an administrator made it visible. It
// is passed as an argument only and never put into a request's context.
var spotifyStarter = Caller{IsAdmin: true}

// SpotifySessionError is a refused start or a change that was not stored.
type SpotifySessionError struct {
	Operation string
	// Code is the one an App API answer would carry: for a start among others
	// speaker_busy, speaker_offline, no_online_member, not_found (the target is
	// gone) and audio_engine_unavailable.
	Code errcode.Code
}

func (e *SpotifySessionError) Error() string { return e.Operation + ": " + string(e.Code) }

// startSpotifySession starts a session on the visible target t, connected at
// once, by the admission of every other start (runStart), and lets the sound
// of t's receiver through to it. A refusal is a *SpotifySessionError and
// leaves nothing behind.
func (s *appServer) startSpotifySession(ctx context.Context, x *SpotifySessions, t db.ListSpotifyTargetsRow) (uuid.UUID, error) {
	answer := s.mediaReady(ctx, opSpotifyStart)
	if answer == nil {
		target := appapi.Target{Kind: appapi.TargetKind(t.Kind), Id: store.UUIDOf(t.TargetID)}
		answer = s.runStart(ctx, spotifyStarter, target, appapi.SourceKindSpotify, nil, &firstItem{})
	}
	if a, ok := answer.(startedSession); ok {
		x.feed(SpotifySessionEnd{Session: a.body.Id, Receiver: store.UUIDOf(t.ID)})
		return a.body.Id, nil
	}
	return uuid.Nil, spotifyRefusal(opSpotifyStart, answer)
}

// spotifyRefusal is the error for an error answer of the App API.
func spotifyRefusal(op string, answer any) *SpotifySessionError {
	refused := &SpotifySessionError{Operation: op, Code: errcode.InternalError}
	switch a := answer.(type) {
	case apiError:
		refused.Code = a.code
	case speakersError:
		refused.Code = a.code
	}
	return refused
}

// endSpotifySession ends a session as every other end does (endSession). One
// that is gone is no error. After an error the end-retry job finishes an end
// that had begun.
func (s *appServer) endSpotifySession(ctx context.Context, session uuid.UUID, reason appapi.PlaybackSessionEndReason) error {
	id := pgtype.UUID{Bytes: session, Valid: true}
	_, err := s.endSession(ctx, id, endBecause(reason), nil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		s.endFailed(ctx, id, opSpotifyEnd, err)
	}
	return err
}

// setSpotifyPlaying stores that Spotify plays or is paused, and with a pause
// the deadline that ends the session pauseLimit later. The same state again
// moves no deadline; it and a session that is gone, ending or failed change
// nothing.
func (s *appServer) setSpotifyPlaying(ctx context.Context, session uuid.UUID, playing bool, pauseLimit time.Duration) error {
	id := pgtype.UUID{Bytes: session, Valid: true}
	from, to := appapi.PlaybackSessionSourceStatusConnected, appapi.PlaybackSessionSourceStatusPaused
	var deadline *time.Time
	if playing {
		from, to = to, from
	} else {
		at := s.now().Add(pauseLimit)
		deadline = &at
	}
	aud, refused := inTx(ctx, s, opSpotifySource, pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (*events.Audience, error) {
		l, err := q.LockPlaybackSession(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		r, err := q.GetPlaybackSession(ctx, id)
		if err != nil {
			return nil, err
		}
		p := r.PlaybackSession
		if l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) || p.SourceStatus != string(from) {
			return nil, nil
		}
		if _, err := q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{ID: id, SourceStatus: string(to), SourceDeadlineAt: deadline}); err != nil {
			return nil, err
		}
		aud, err := audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
		return &aud, err
	})
	if refused != nil {
		return &SpotifySessionError{Operation: opSpotifySource, Code: refused.code}
	}
	if aud != nil {
		s.deadlines.Kick()
		s.publish(ctx, events.Changed(events.ResourcePlaybackSession, session), *aud)
	}
	return nil
}

// setSpotifyVolume makes the level of Spotify's slider that of the session on
// t: the speaker's own of a speaker, the master volume of a room. The stored
// level counts, so a node that did not confirm it is only logged
// (sendVolumes). A session that is gone or ending changes nothing.
func (s *appServer) setSpotifyVolume(ctx context.Context, session uuid.UUID, t db.ListSpotifyTargetsRow, volume int) error {
	r := volumeRequest{session: pgtype.UUID{Bytes: session, Valid: true}, volume: volume, current: true}
	if t.Kind == string(appapi.TargetKindSpeaker) {
		r.speaker = t.TargetID
	}
	a, answer := s.applyVolume(ctx, opSpotifyVolume, spotifyStarter, r)
	if answer == nil {
		_ = s.sendVolumes(ctx, opSpotifyVolume, a)
		return nil
	}
	refused := spotifyRefusal(opSpotifyVolume, answer)
	if refused.Code == errcode.NotFound || refused.Code == errcode.SessionNotActive {
		return nil
	}
	return refused
}

// LiveMedia is what a Spotify session's sound needs of the media pipeline.
// MediaBridge implements it.
type LiveMedia interface {
	// PlayLive is that of CaptureMedia.
	PlayLive(sessionID uuid.UUID, s playback.PCMStream) (uint64, error)
}

// SpotifySessionEnd names a Spotify session that ended and the receiver
// (ListSpotifyTargetsRow.ID) that played to it.
type SpotifySessionEnd struct{ Session, Receiver uuid.UUID }

// SpotifySessionsOptions configures NewSpotifySessions.
type SpotifySessionsOptions struct {
	// Folder is the one the receivers' pipes are in (spotify.PCMName): that of
	// spotify.socket.
	Folder string
	Media  LiveMedia
	// OnEnd is called once for every session that Start started, as soon as it
	// takes no more sound, whatever ended it: a stop, a removal, a takeover, a
	// deadline, End or Close. Its speakers may not be free yet. It must not
	// block. nil: none.
	OnEnd func(SpotifySessionEnd)
	// PauseLimit is how long a session may stay paused; 0 means
	// config.DefaultSpotifyPauseLimit.
	PauseLimit time.Duration
	Logger     *slog.Logger
}

// SpotifySessions starts and ends the Spotify sessions of a server and carries
// the sound of the receivers to them. Without a session it throws the sound of
// a receiver away. NewBrowser binds it to the playback routines
// (BrowserOptions.SpotifySessions); every method but Listen and Close needs
// that. It is safe for concurrent use.
type SpotifySessions struct {
	folder     string
	media      LiveMedia
	onEnd      func(SpotifySessionEnd)
	pauseLimit time.Duration
	log        *slog.Logger
	app        *appServer // set by newBrowser
	ctx        context.Context
	cancel     context.CancelFunc
	feeds      sync.WaitGroup

	mu     sync.Mutex
	closed bool
	pipes  map[uuid.UUID]*receiverPipe
	from   map[uuid.UUID]uuid.UUID // the receiver of each session that takes sound
}

// receiverPipe is the pipe of a receiver, open while the receiver is wanted or
// a session plays from it.
type receiverPipe struct {
	pipe   *playback.LivePipe
	wanted bool
	feeds  int
}

// NewSpotifySessions returns one without receivers. Close it before the engine
// of its Media.
func NewSpotifySessions(o SpotifySessionsOptions) *SpotifySessions {
	x := &SpotifySessions{folder: o.Folder, media: o.Media, onEnd: o.OnEnd, log: logging.OrDiscard(o.Logger), pipes: map[uuid.UUID]*receiverPipe{}, from: map[uuid.UUID]uuid.UUID{}}
	if x.pauseLimit = o.PauseLimit; x.pauseLimit <= 0 {
		x.pauseLimit = config.DefaultSpotifyPauseLimit
	}
	if x.onEnd == nil {
		x.onEnd = func(SpotifySessionEnd) {}
	}
	x.ctx, x.cancel = context.WithCancel(context.Background())
	return x
}

// Start starts a session on a visible target (startSpotifySession).
func (x *SpotifySessions) Start(ctx context.Context, t db.ListSpotifyTargetsRow) (uuid.UUID, error) {
	return x.app.startSpotifySession(ctx, x, t)
}

// End ends a session (endSpotifySession).
func (x *SpotifySessions) End(ctx context.Context, session uuid.UUID, reason appapi.PlaybackSessionEndReason) error {
	return x.app.endSpotifySession(ctx, session, reason)
}

// SetPlaying stores whether Spotify plays or is paused (setSpotifyPlaying).
func (x *SpotifySessions) SetPlaying(ctx context.Context, session uuid.UUID, playing bool) error {
	return x.app.setSpotifyPlaying(ctx, session, playing, x.pauseLimit)
}

// SetVolume takes over the level of Spotify's slider (setSpotifyVolume).
func (x *SpotifySessions) SetVolume(ctx context.Context, session uuid.UUID, t db.ListSpotifyTargetsRow, volume int) error {
	return x.app.setSpotifyVolume(ctx, session, t, volume)
}

// receiverOf returns the receiver that plays to the session, or false.
func (x *SpotifySessions) receiverOf(session uuid.UUID) (uuid.UUID, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	id, ok := x.from[session]
	return id, ok
}

// Listen sets the complete set of receivers whose pipes are read. The pipe of
// one that is not in it is closed, at the end of its session if it has one.
func (x *SpotifySessions) Listen(receivers []uuid.UUID) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed {
		return
	}
	for _, r := range x.pipes {
		r.wanted = false
	}
	for _, id := range receivers {
		x.pipeOf(id).wanted = true
	}
	for id := range x.pipes {
		x.drop(id)
	}
}

// Close ends the sound of every session, tells OnEnd of each, closes the pipes
// and waits for all of it. The sessions stay in the database, where the next
// server ends them (playback.EndOldRuntimeSessions).
func (x *SpotifySessions) Close() {
	x.mu.Lock()
	x.closed = true
	x.cancel()
	for _, r := range x.pipes {
		r.wanted = false
		r.pipe.Close()
	}
	x.mu.Unlock()
	x.feeds.Wait()
	x.mu.Lock()
	defer x.mu.Unlock()
	clear(x.pipes)
}

// pipeOf returns the receiver's pipe, opening it; x.mu is held.
func (x *SpotifySessions) pipeOf(receiver uuid.UUID) *receiverPipe {
	r := x.pipes[receiver]
	if r == nil {
		r = &receiverPipe{pipe: playback.NewLivePipe(filepath.Join(x.folder, spotify.PCMName(receiver)), x.log)}
		x.pipes[receiver] = r
	}
	return r
}

// drop closes the receiver's pipe if nothing needs it; x.mu is held.
func (x *SpotifySessions) drop(receiver uuid.UUID) {
	if r := x.pipes[receiver]; r != nil && !r.wanted && r.feeds == 0 {
		r.pipe.Close()
		delete(x.pipes, receiver)
	}
}

// feed carries the receiver's sound to its session, just started, in the
// background until the session ends.
func (x *SpotifySessions) feed(of SpotifySessionEnd) {
	x.mu.Lock()
	if x.closed {
		x.mu.Unlock()
		x.onEnd(of)
		return
	}
	r := x.pipeOf(of.Receiver)
	r.feeds++
	x.from[of.Session] = of.Receiver
	x.feeds.Add(1)
	x.mu.Unlock()
	go func() {
		defer x.feeds.Done()
		supervise.Loop(x.ctx, x.log, "spotify sound", func(ctx context.Context) { x.carry(ctx, of.Session, r.pipe) })
		x.mu.Lock()
		r.feeds--
		delete(x.from, of.Session)
		x.drop(of.Receiver)
		x.mu.Unlock()
		x.onEnd(of)
	}()
}

// spotifyFeedPause is the least time between two streams of one session.
const spotifyFeedPause = 250 * time.Millisecond

// carry plays the pipe's sound in the session until that ends. The engine ends
// a stream when the service made the pipe again and when snapserver did not
// read for its stall timeout; the session then gets a new one, without what
// was written meanwhile.
func (x *SpotifySessions) carry(ctx context.Context, session uuid.UUID, pipe *playback.LivePipe) {
	for {
		began := time.Now()
		s, err := pipe.Take()
		if err != nil {
			return // Close
		}
		if _, err := x.media.PlayLive(session, s); err != nil {
			if !errors.Is(err, playback.ErrUnknownSession) && !errors.Is(err, playback.ErrEngineClosed) {
				x.log.Warn("spotify sound not played", "session_id", session, "error", err)
			}
			return // the session, or the server, ended
		}
		select {
		case <-s.Closed():
		case <-ctx.Done():
			return
		}
		if time.Since(began) < spotifyFeedPause && (clock.Real{}).Sleep(ctx, spotifyFeedPause) != nil {
			return
		}
	}
}
