package httpapi

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/metrics"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// MediaBridgeOptions configures NewMediaBridge.
type MediaBridgeOptions struct {
	// Audio holds the snapserver control URL, the FIFO directory, the
	// decoder socket and the stream buffer (config audio.*).
	Audio config.Audio
	// CheckTimeout bounds a decoder open up to the first PCM
	// (library.check_timeout, ADR 0073 point 2).
	CheckTimeout time.Duration
	Logger       *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Metrics counts what the decoder fails at; nil counts nothing.
	Metrics *metrics.Metrics
}

// MediaBridge is the production SessionMedia: the confined decoder
// (decoder.Client), the snapserver manager (audio.Manager) and the engine
// that feeds each file session's FIFO (playback.Engine), built from the
// configuration (ADR 0073).
type MediaBridge struct {
	decoder *decoder.Client
	manager *audio.Manager
	engine  *playback.Engine
	metrics *metrics.Metrics

	mu     sync.Mutex
	onEnd  func(playback.ItemEnd)
	follow func(uuid.UUID, uint64) (playback.PCMStream, bool)
}

// NewMediaBridge builds the bridge. Run must be started for file starts to
// be accepted; Close stops the engine.
func NewMediaBridge(o MediaBridgeOptions) *MediaBridge {
	log := o.Logger
	log = logging.OrDiscard(log)
	b := &MediaBridge{
		metrics: o.Metrics,
		decoder: &decoder.Client{SocketPath: o.Audio.DecoderSocket, FirstPCMTimeout: o.CheckTimeout, IdleTimeout: o.CheckTimeout},
		manager: audio.NewManager(&audio.Client{BaseURL: o.Audio.ControlURL}, o.Audio, log, o.Now),
	}
	b.engine = playback.NewEngine(playback.EngineOptions{
		FIFOPath:       func(id uuid.UUID) string { return b.manager.FIFOPath(id.String()) },
		StreamBufferMs: o.Audio.StreamBufferMs,
		OnEnd:          b.itemEnded,
		Follow:         b.following,
		Now:            o.Now,
		Log:            log,
	})
	return b
}

// Run checks snapserver and keeps it in step until ctx ends, retrying while
// it is not ready (audio.Manager.Start). It blocks.
func (b *MediaBridge) Run(ctx context.Context) error { return b.manager.Start(ctx) }

// Close stops every feed; it runs before Run's context ends, so the engine
// stops before the manager (ADR 0073).
func (b *MediaBridge) Close() { b.engine.Close() }

// BindItems sets the receiver of the engine's item ends and what gives it the
// item that follows one (playback.EngineOptions).
func (b *MediaBridge) BindItems(ended func(playback.ItemEnd), follow func(uuid.UUID, uint64) (playback.PCMStream, bool)) {
	b.mu.Lock()
	b.onEnd, b.follow = ended, follow
	b.mu.Unlock()
}

func (b *MediaBridge) following(sessionID uuid.UUID, token uint64) (playback.PCMStream, bool) {
	b.mu.Lock()
	f := b.follow
	b.mu.Unlock()
	if f == nil {
		return nil, false
	}
	return f(sessionID, token)
}

func (b *MediaBridge) itemEnded(e playback.ItemEnd) {
	if e.Err != nil {
		b.metrics.DecoderFailed()
	}
	b.mu.Lock()
	f := b.onEnd
	b.mu.Unlock()
	if f != nil {
		f(e)
	}
}

// Ready implements SessionMedia.
func (b *MediaBridge) Ready() error { return b.manager.Ready() }

// Open implements SessionMedia.
func (b *MediaBridge) Open(ctx context.Context, f *os.File, startMs int64) (playback.PCMStream, error) {
	s, err := b.decoder.Open(ctx, f, startMs)
	if err != nil {
		if ctx.Err() == nil { // else the caller gave up
			b.metrics.DecoderFailed()
		}
		return nil, err
	}
	return s, nil
}

// OpenRaw implements CaptureMedia: the decoder's raw mode (ADR 0077 point
// 6), bounded like Open by library.check_timeout up to the helper's
// acceptance, without an idle bound after it.
func (b *MediaBridge) OpenRaw(ctx context.Context, src *os.File, rate int) (playback.PCMStream, error) {
	s, err := b.decoder.OpenRaw(ctx, src, rate)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// PlayLive implements CaptureMedia.
func (b *MediaBridge) PlayLive(sessionID uuid.UUID, s playback.PCMStream) (uint64, error) {
	return b.engine.PlayLive(sessionID, s)
}

// AddSession implements SessionMedia.
func (b *MediaBridge) AddSession(ctx context.Context, sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error {
	// The engine knows the session from here until releaseMedia's StopFeed,
	// so a capture upload that raced the end cannot start its writer again
	// (playback.Engine.PlayLive).
	b.engine.Add(sessionID)
	return b.manager.AddSession(ctx, sessionID.String(), bySpeaker(members))
}

// bySpeaker keys members, or their media client IDs, by speaker ID as
// audio.Manager does.
func bySpeaker[V any](members map[uuid.UUID]V) map[string]V {
	ms := make(map[string]V, len(members))
	for id, m := range members {
		ms[id.String()] = m
	}
	return ms
}

// AddMembers implements SessionMedia. It leaves the engine alone: the feed of
// a live session runs already, and a stopped one must not come back.
func (b *MediaBridge) AddMembers(sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error {
	return b.manager.AddMembers(sessionID.String(), bySpeaker(members))
}

// RemoveMembers implements SessionMedia.
func (b *MediaBridge) RemoveMembers(ctx context.Context, sessionID uuid.UUID, clients map[uuid.UUID]string) error {
	return b.manager.RemoveMembers(ctx, sessionID.String(), bySpeaker(clients))
}

// Play implements SessionMedia. The first item of a session waits for its
// speakers (ADR 0175); a later one finds them there.
func (b *MediaBridge) Play(sessionID uuid.UUID, incarnation int64, s playback.PCMStream, startMs int64) (uint64, error) {
	return b.engine.PlayWhen(sessionID, incarnation, s, startMs, b.manager.Joined(sessionID.String()))
}

// Following implements SessionMedia.
func (b *MediaBridge) Following(sessionID uuid.UUID) bool { return b.engine.Following(sessionID) }

// Unfollow implements SessionMedia.
func (b *MediaBridge) Unfollow(sessionID uuid.UUID) { b.engine.Unfollow(sessionID) }

// Adopt implements SessionMedia.
func (b *MediaBridge) Adopt(sessionID uuid.UUID, incarnation int64) (uint64, bool) {
	return b.engine.Adopt(sessionID, incarnation)
}

// Pause implements SessionMedia.
func (b *MediaBridge) Pause(sessionID uuid.UUID) (int64, bool) { return b.engine.Pause(sessionID) }

// Position implements SessionMedia.
func (b *MediaBridge) Position(sessionID uuid.UUID) (int64, bool) {
	return b.engine.PositionMs(sessionID)
}

// Hold implements SessionMedia.
func (b *MediaBridge) Hold(ctx context.Context, sessionID uuid.UUID) (audio.HoldID, error) {
	return b.manager.Hold(ctx, sessionID.String())
}

// Resume implements SessionMedia. The clients go back once nothing of the item
// before can be heard any more, and the item that plays now starts when they
// are there (playback.Engine, AwaitLead). An error lets it start too: the
// manager's reconcile moves the clients back.
func (b *MediaBridge) Resume(ctx context.Context, sessionID uuid.UUID, hold audio.HoldID) error {
	b.engine.AwaitLead(ctx, sessionID)
	err := b.manager.Resume(ctx, sessionID.String(), hold)
	if !b.manager.Held(sessionID.String()) {
		b.engine.Back(sessionID)
	}
	return err
}

// SetVolume implements SessionMedia.
func (b *MediaBridge) SetVolume(ctx context.Context, sessionID, speakerID uuid.UUID, percent int, muted bool) error {
	return b.manager.SetVolume(ctx, sessionID.String(), speakerID.String(), percent, muted)
}

// StopFeed implements SessionMedia.
func (b *MediaBridge) StopFeed(sessionID uuid.UUID) { b.engine.Stop(sessionID) }

// RemoveSession implements SessionMedia.
func (b *MediaBridge) RemoveSession(ctx context.Context, sessionID uuid.UUID) error {
	return b.manager.RemoveSession(ctx, sessionID.String())
}

// BeginTest implements SessionMedia.
func (b *MediaBridge) BeginTest(id string) { b.manager.BeginTest(id) }

// TestStatus implements SessionMedia.
func (b *MediaBridge) TestStatus(ctx context.Context, id string) (audio.TestStatus, error) {
	return b.manager.TestStatus(ctx, id)
}

// EndTest implements SessionMedia.
func (b *MediaBridge) EndTest(ctx context.Context, id string) error {
	return b.manager.EndTest(ctx, id)
}
