package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// The media of file and Bluetooth sessions (FEAT-040, ADR 0073; FEAT-044,
// ADR 0077 point 6): the decoder is the decisive check of a file start, the
// session's snapserver stream and media clients are registered at activation
// (for both sources), a file's first item plays through the engine, and
// every end releases the media. A Bluetooth session's audio comes later,
// from its capture node's upload (uploadCaptureAudio, client_capture.go),
// which the decoder's raw mode converts and the engine plays as a live
// stream (playback.Engine.PlayLive).

// CaptureMedia is what the capture upload needs of the media pipeline
// (uploadCaptureAudio, ADR 0077 point 6): the decoder's raw mode and the
// engine's live play. MediaBridge implements it in production.
type CaptureMedia interface {
	// OpenRaw starts a raw decode of src, the read end of a pipe carrying
	// s16le stereo PCM at rate, whose Stream gives 48 kHz back
	// (decoder.Client.OpenRaw). The caller may close src once it returns.
	OpenRaw(ctx context.Context, src *os.File, rate int) (playback.PCMStream, error)
	// PlayLive makes s the session's current item as a live stream; it owns
	// s from here, also on an error (playback.Engine.PlayLive). A session
	// whose feed is not registered (AddSession) or was stopped (StopFeed) is
	// refused with playback.ErrUnknownSession.
	PlayLive(sessionID uuid.UUID, s playback.PCMStream) (uint64, error)
}

// SessionMedia is what the playback handlers need of the media pipeline:
// the decoder, the snapserver manager (internal/audio) and the engine that
// feeds the sessions' FIFOs (playback.Engine). MediaBridge implements it in
// production; tests use a fake.
type SessionMedia interface {
	// Ready is nil once snapserver was checked (version 0.31.0, start sweep);
	// otherwise the reason file starts are refused (CON-AUDIO-001).
	Ready() error
	// Open hands f to the decoder from startMs on and waits for the first PCM
	// within library.check_timeout. A refusal of the file is a *decoder.Error.
	// The caller may close f once Open returns.
	Open(ctx context.Context, f *os.File, startMs int64) (playback.PCMStream, error)
	// AddSession registers the session's stream and its members' media
	// clients with their output volume (audio.Manager.AddSession).
	AddSession(ctx context.Context, sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error
	// Play makes s the session's current item from startMs on; it owns s
	// from here, also on an error (playback.Engine.Play).
	Play(sessionID uuid.UUID, incarnation int64, s playback.PCMStream, startMs int64) (uint64, error)
	// Following reports whether the audio of another item goes on behind the
	// session's current one. Unfollow gives that item up; Adopt makes it the
	// current one once the current one ended (playback.Engine; ADR 0167).
	Following(sessionID uuid.UUID) bool
	Unfollow(sessionID uuid.UUID)
	Adopt(sessionID uuid.UUID, incarnation int64) (token uint64, ok bool)
	// Pause stops the session's current item and returns its heard position,
	// which Position keeps returning until the next Play
	// (playback.Engine.Pause). false: the engine has no such session.
	Pause(sessionID uuid.UUID) (int64, bool)
	// Position is the heard media position of the session's current item,
	// not clamped (playback.Engine.PositionMs). false: none.
	Position(sessionID uuid.UUID) (int64, bool)
	// Hold moves the session's clients to lobby before a control changes the
	// source and returns the hold; Resume releases that hold only, and the
	// clients move back once no hold of the session remains
	// (audio.Manager.Hold, Resume; ADR 0073 point 6).
	Hold(ctx context.Context, sessionID uuid.UUID) (audio.HoldID, error)
	Resume(ctx context.Context, sessionID uuid.UUID, hold audio.HoldID) error
	// SetVolume sets a member's media client volume (D-184: the server alone
	// sets it).
	SetVolume(ctx context.Context, sessionID, speakerID uuid.UUID, percent int, muted bool) error
	// StopFeed ends the session's feed (playback.Engine.Stop).
	StopFeed(sessionID uuid.UUID)
	// RemoveSession releases the session in snapserver: lobby, delete the
	// clients, remove the stream, delete the FIFO (audio.Manager.RemoveSession).
	RemoveSession(ctx context.Context, sessionID uuid.UUID) error
	// AddMembers adds members to a live session without disturbing it; one
	// released meanwhile is audio.ErrUnknownSession (audio.Manager.AddMembers).
	AddMembers(sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error
	// RemoveMembers silences and forgets members of a session that goes on,
	// each named with its media client ID; one that has another by now stays
	// (audio.Manager.RemoveMembers).
	RemoveMembers(ctx context.Context, sessionID uuid.UUID, clients map[uuid.UUID]string) error
	mediaPathEngine
}

// errNoMedia is the Ready answer of a server built without a media pipeline.
var errNoMedia = errors.New("no media pipeline configured")

// noMedia is the media of a browser listener built without one: it refuses
// every file start (Ready fails) and releases nothing. The server always
// passes MediaBridge; this only keeps handlers that never play files usable.
type noMedia struct{}

func (noMedia) Ready() error { return errNoMedia }
func (noMedia) Open(context.Context, *os.File, int64) (playback.PCMStream, error) {
	return nil, errNoMedia
}
func (noMedia) AddSession(context.Context, uuid.UUID, map[uuid.UUID]audio.Member) error {
	return errNoMedia
}
func (noMedia) Play(_ uuid.UUID, _ int64, s playback.PCMStream, _ int64) (uint64, error) {
	if s != nil {
		_ = s.Close()
	}
	return 0, errNoMedia
}
func (noMedia) Following(uuid.UUID) bool                                             { return false }
func (noMedia) Unfollow(uuid.UUID)                                                   {}
func (noMedia) Adopt(uuid.UUID, int64) (uint64, bool)                                { return 0, false }
func (noMedia) Pause(uuid.UUID) (int64, bool)                                        { return 0, false }
func (noMedia) Position(uuid.UUID) (int64, bool)                                     { return 0, false }
func (noMedia) Hold(context.Context, uuid.UUID) (audio.HoldID, error)                { return 0, nil }
func (noMedia) Resume(context.Context, uuid.UUID, audio.HoldID) error                { return nil }
func (noMedia) SetVolume(context.Context, uuid.UUID, uuid.UUID, int, bool) error     { return nil }
func (noMedia) StopFeed(uuid.UUID)                                                   {}
func (noMedia) RemoveSession(context.Context, uuid.UUID) error                       { return nil }
func (noMedia) AddMembers(uuid.UUID, map[uuid.UUID]audio.Member) error               { return errNoMedia }
func (noMedia) RemoveMembers(context.Context, uuid.UUID, map[uuid.UUID]string) error { return nil }
func (noMedia) BeginTest(string)                                                     {}
func (noMedia) TestStatus(context.Context, string) (audio.TestStatus, error) {
	return audio.TestStatus{}, errNoMedia
}
func (noMedia) EndTest(context.Context, string) error { return nil }

// itemBinder is implemented by a SessionMedia that reports the ends of the
// items it plays and asks for the one that follows (MediaBridge).
type itemBinder interface {
	BindItems(ended func(playback.ItemEnd), follow func(uuid.UUID, uint64) (playback.PCMStream, bool))
}

// mediaItemEnd receives the engine's item ends and hands them to the
// item-end job (playback.ItemEnds), which calls endItem (ADR 0073 point 5).
func (s *appServer) mediaItemEnd(e playback.ItemEnd) { s.itemEnds.Ended(e) }

// mediaTokens holds the engine token of each file session's current item:
// the one Play returned last. It is set and compared under the session lock,
// so an item end whose token is not the current one is stale (a control
// replaced the item meanwhile).
type mediaTokens struct {
	mu sync.Mutex
	m  map[uuid.UUID]uint64
}

func (t *mediaTokens) set(id uuid.UUID, token uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[uuid.UUID]uint64{}
	}
	t.m[id] = token
}

func (t *mediaTokens) get(id uuid.UUID) (uint64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	token, ok := t.m[id]
	return token, ok
}

func (t *mediaTokens) forget(id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, id)
}

// pauseHolds holds the client hold of each paused file session: the one its
// pause took (holdClients). It is set and taken under the session lock: the
// resume that plays the session again (resumePlayback, or an advance over an
// item that no longer opens, resumeOver) releases it; releaseMedia forgets
// it, since RemoveSession forgets the session's holds.
type pauseHolds struct {
	mu sync.Mutex
	m  map[uuid.UUID]audio.HoldID
}

// put records the pause's hold and returns the one it replaces (0: none).
func (p *pauseHolds) put(id uuid.UUID, hold audio.HoldID) audio.HoldID {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[uuid.UUID]audio.HoldID{}
	}
	old := p.m[id]
	p.m[id] = hold
	return old
}

// take returns the pause's hold and forgets it (0: none).
func (p *pauseHolds) take(id uuid.UUID) audio.HoldID {
	p.mu.Lock()
	defer p.mu.Unlock()
	hold := p.m[id]
	delete(p.m, id)
	return hold
}

// The Retry-After of 503 audio_engine_unavailable (app-api 1.7.0, D-202):
// a busy decoder frees a slot as soon as another decode ends, an engine
// that is not ready needs snapserver back (the control connection
// reconnects within its backoff, then the version is checked again).
const (
	decoderBusyRetryAfter   = 2 * time.Second
	mediaNotReadyRetryAfter = 5 * time.Second
)

var (
	errMediaNotReady   = apiError{code: errcode.AudioEngineUnavailable, msg: "The audio engine is not ready, so no session can start now; try again shortly.", retryAfter: mediaNotReadyRetryAfter}
	errDecoderFailed   = apiError{code: errcode.InternalError, msg: "The audio decoder could not be reached."}
	errDecoderBusy     = apiError{code: errcode.AudioEngineUnavailable, msg: "The audio decoder is busy; try again shortly.", retryAfter: decoderBusyRetryAfter}
	errMediaNotStarted = apiError{code: errcode.InternalError, msg: "The audio engine did not take the session; the start was undone."}
	errMediaNotTaken   = apiError{code: errcode.InternalError, msg: "The audio engine did not take the item; nothing changed."}
)

// mediaPositionMs is the media position of a file session's current item:
// the engine's heard position while the source is connected and the engine
// plays it, otherwise the stored one (a paused session's kept position),
// never above a known duration (FR-AUDIO-022, ADR 0073 point 5).
func (s *appServer) mediaPositionMs(id pgtype.UUID, stored int64, connected bool, durationMs *int64) int64 {
	ms := stored
	if connected {
		if p, ok := s.media.Position(store.UUIDOf(id)); ok {
			ms = p
		}
	}
	if durationMs != nil {
		ms = min(ms, *durationMs)
	}
	return max(ms, 0)
}

// holdTimeout bounds one Hold or Resume of a control's clients. It is its
// own bound, apart from the request and the database deadline: a slow
// snapserver call (or a wait for the manager's other operations) neither
// uses up the time of the store steps that follow (they run on afterMedia),
// nor is cut short by a client that went away mid-control.
const holdTimeout = 3 * time.Second

// holdClients moves a session's clients to lobby before a control changes
// its source (ADR 0073 point 6) and returns the control's own hold;
// resumeClients releases that hold, and the clients move back once no other
// hold of the session remains (another control still checking, a pause).
// Each runs within holdTimeout, not ended by the request. A failure is
// logged: the feed change still silences or plays, and snapserver's
// reconcile loop admits the clients again. Releasing the zero hold does
// nothing.
func (s *appServer) holdClients(ctx context.Context, op string, sid uuid.UUID) audio.HoldID {
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), holdTimeout)
	defer cancel()
	hold, err := s.media.Hold(hctx, sid)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "session clients not moved to lobby", slog.String("operation", op),
			slog.String("session_id", sid.String()), slog.String("error", err.Error()))
	}
	return hold
}

func (s *appServer) resumeClients(ctx context.Context, op string, sid uuid.UUID, hold audio.HoldID) {
	if hold == 0 {
		return
	}
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), holdTimeout)
	defer cancel()
	if err := s.media.Resume(hctx, sid, hold); err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "session clients not moved back to the stream", slog.String("operation", op),
			slog.String("session_id", sid.String()), slog.String("error", err.Error()))
	}
}

// playItem makes stream the session's current item from startMs on and
// remembers its token; the engine owns stream from here.
func (s *appServer) playItem(ctx context.Context, op string, sid uuid.UUID, incarnation int64, stream playback.PCMStream, startMs int64) transportAnswer {
	token, err := s.media.Play(sid, incarnation, stream, startMs)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "the audio engine did not take the item", slog.String("operation", op),
			slog.String("session_id", sid.String()), slog.String("error", err.Error()))
		return errMediaNotTaken
	}
	if startMs == 0 { // else a resume or a move within the song
		s.metrics.SongStarted()
	}
	s.tokens.set(sid, token)
	return nil
}

// adoptItem makes the item heard since the current one ended the session's
// current item and remembers its token. When it is gone, the advance that
// tries again opens the item anew.
func (s *appServer) adoptItem(ctx context.Context, op string, sid uuid.UUID, incarnation int64) transportAnswer {
	token, ok := s.media.Adopt(sid, incarnation)
	if !ok {
		s.log.LogAttrs(ctx, slog.LevelError, "the audio engine no longer has the item that followed", slog.String("operation", op),
			slog.String("session_id", sid.String()))
		return errMediaNotTaken
	}
	s.log.LogAttrs(ctx, slog.LevelInfo, "prepared item taken", slog.String("operation", op), slog.String("session_id", sid.String()),
		slog.Bool("without_silence", true))
	s.metrics.SongStarted()
	s.tokens.set(sid, token)
	return nil
}

// afterMedia is the context of the store steps a control runs once it
// changed the media (the engine paused or plays another item): not ended by
// the request, with a fresh store.QueryTimeout. Ending them early would leave
// the engine and the stored session apart, and mediaLost would end the
// session for every listener (FR-AUDIO-017).
func afterMedia(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
}

// rollbackFirst rolls tx back on a context of its own, so the session row
// lock is free before mediaLost's failSource takes it (it would otherwise
// wait on the failed transaction until its store.QueryTimeout).
func rollbackFirst(ctx context.Context, tx pgx.Tx) {
	rctx, cancel := afterMedia(ctx)
	defer cancel()
	_ = tx.Rollback(rctx)
}

// errMediaLost is the source failure of a session whose media changed in a
// control that was not stored.
var errMediaLost = errors.New("the media changed but the control was not stored")

// mediaLost ends a file session whose engine state no longer matches the
// stored one: a control changed the media (pause, resume, an advance) and
// its commit failed. Its feed stops and the session fails like a source
// error (FR-AUDIO-017: no false healthy playback state). When that cannot
// be stored now (the database failed the commit too), the item-end job
// tries it again every second, bound to the session's current token.
func (s *appServer) mediaLost(op string, id pgtype.UUID) {
	ctx := context.Background()
	sid := store.UUIDOf(id)
	s.log.LogAttrs(ctx, slog.LevelError, "session media no longer matches the stored session; ending it", slog.String("operation", op),
		slog.String("session_id", sid.String()))
	s.media.StopFeed(sid)
	token, _ := s.tokens.get(sid)
	end := playback.ItemEnd{SessionID: sid, Token: token, Err: errMediaLost}
	if err := s.failSource(ctx, end); err != nil && !errors.Is(err, playback.ErrItemEndDropped) {
		s.itemEnds.Ended(end)
	}
}

const opSourceError = "sourceError"

// failSource handles an item end that fails the source (a decode failure in
// the middle of a file, a FIFO write failure; a file that cannot be read on is
// continueSong's; FR-AUDIO-017, ADR 0073 point 5): under the session lock, for the current token (0: whatever plays),
// the source becomes source_error with its deadline now, playbackSession
// changed is published, and the session ends normally (endDue, which the
// deadline job repeats when it fails here). An end that no longer applies
// is ErrItemEndDropped.
func (s *appServer) failSource(ctx context.Context, e playback.ItemEnd) error {
	id := pgtype.UUID{Bytes: e.SessionID, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return err
	}
	defer store.RollbackLive(tx, dctx)
	t, refusal := s.lockFileSession(dctx, opSourceError, s.queries.WithTx(tx), nil, id, anyIncarnation)
	if refusal != nil {
		return itemEndRefusal(refusal)
	}
	if token, ok := s.tokens.get(e.SessionID); e.Token != 0 && (!ok || token != e.Token) {
		return playback.ErrItemEndDropped
	}
	reason := ""
	if e.Err != nil {
		reason = e.Err.Error()
	}
	s.log.LogAttrs(ctx, slog.LevelWarn, "file source failed; ending the session", slog.String("session_id", e.SessionID.String()),
		slog.String("reason", reason))
	now := s.now()
	if _, err := t.q.SetSessionSourceStatus(dctx, db.SetSessionSourceStatusParams{ID: id, SourceStatus: string(appapi.PlaybackSessionSourceStatusSourceError), SourceDeadlineAt: &now}); err != nil {
		return err
	}
	aud, err := audience.Origin(dctx, t.q, t.origin)
	if err != nil {
		return err
	}
	if err := tx.Commit(dctx); err != nil {
		return err
	}
	s.tokens.forget(e.SessionID)
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, e.SessionID), aud)
	if err := s.endDue(ctx, e.SessionID); err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "failed file session not ended; the deadline job tries again",
			slog.String("session_id", e.SessionID.String()), slog.String("error", err.Error()))
		s.deadlines.Kick()
	}
	return nil
}

// mediaReady refuses a start (file or Bluetooth), or a place to be added
// (operation op), while the media pipeline is not ready (CON-AUDIO-001: a snapserver of another version, or none,
// starts no session): 503 audio_engine_unavailable with Retry-After
// (mediaNotReadyRetryAfter), the reason logged. nil when ready.
func (s *appServer) mediaReady(ctx context.Context, op string) startAnswer {
	if err := s.media.Ready(); err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "start refused: audio engine not ready",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return errMediaNotReady
	}
	return nil
}

// openFirstItem is the decoder's decisive check of a file start (ADR 0073
// point 3), after the probe and before any reservation: the first queued
// file is opened through the library root (confinement and mount check,
// FR-AUDIO-013, FR-AUDIO-015) within library.check_timeout and handed to
// the decoder at position 0, whose own bound (FirstPCMTimeout, also
// library.check_timeout) is the only one on the decode. The stream it returns is kept for the
// activation, which hands it to the engine; every other path closes it
// (firstItem.close). decodeRefusal maps the failures.
// A stream opened ahead (beginFirstItem) is taken when it is of this file.
func (s *appServer) openFirstItem(ctx context.Context, fq *fileQueue) (playback.PCMStream, startAnswer) {
	if stream, answer := fq.ahead.take(fq.items[0].rel); stream != nil || answer != nil {
		return stream, answer
	}
	return s.openForStart(ctx, fq.library, fq.items[0].rel)
}

// openForStart opens the file at rel of the library for the decoder.
func (s *appServer) openForStart(ctx context.Context, l db.AudioLibrary, rel string) (playback.PCMStream, startAnswer) {
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not usable", slog.String("operation", opStart), slog.String("reason", err.Error()))
		return nil, errLibraryUnavailable
	}
	octx, cancel := context.WithTimeout(ctx, s.checkTimeout())
	f, err := root.OpenFile(octx, rel)
	cancel()
	if err != nil {
		return nil, s.fileReadFailure(ctx, opStart, err)
	}
	stream, err := s.media.Open(ctx, f, 0)
	_ = f.Close() // the decoder holds its own duplicate
	if answer := s.decodeRefusal(ctx, err); answer != nil {
		return nil, answer
	}
	return stream, nil
}

// decodeRefusal maps the decoder's answer on open to the start's answer:
// nil when it decodes; a refusal of the file (*decoder.Error: unsupported,
// corrupt or unreadable) 400 item_unsupported, the file error of
// FR-AUDIO-011; a busy decoder, or no PCM within the bound (a slow host,
// BUG-086), 503 audio_engine_unavailable with Retry-After (errDecoderBusy); any
// other failure (the decoder not reachable) 500 internal_error. The reason
// goes only to the log.
func (s *appServer) decodeRefusal(ctx context.Context, err error) startAnswer {
	if err == nil {
		return nil
	}
	if errors.Is(err, decoder.ErrBusy) {
		// A capacity refusal, never a file error: the same retryable
		// answer as an audio engine that is not ready.
		s.log.LogAttrs(ctx, slog.LevelWarn, "decoder busy", slog.String("operation", opStart))
		return errDecoderBusy
	}
	var de *decoder.Error
	if errors.As(err, &de) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "file refused by the decoder", slog.String("operation", opStart),
			slog.String("kind", string(de.Kind)), slog.String("reason", de.Reason))
		if de.Timeout {
			return errDecoderBusy
		}
		return errItemUnsupported
	}
	level := slog.LevelError
	if ctx.Err() != nil {
		level = slog.LevelDebug // the client went away
	}
	s.log.LogAttrs(ctx, level, "decoder failed", slog.String("operation", opStart), slog.String("error", err.Error()))
	return errDecoderFailed
}

// aheadItem is the file a start will most likely begin with, opened while the
// rest of its queue is still being looked at (ADR 0171).
type aheadItem struct {
	rel    string
	cancel context.CancelFunc
	done   chan struct{} // closed once stream and answer are set
	stream playback.PCMStream
	answer startAnswer
}

// beginFirstItem opens the file at rel in the background, after the same probe
// that comes before every decode. A file that does not pass it is left to the
// start itself, which skips or refuses it. The caller hands the result to
// openFirstItem or calls abandon.
func (s *appServer) beginFirstItem(ctx context.Context, l db.AudioLibrary, root *library.Root, rel string) *aheadItem {
	ctx, cancel := context.WithCancel(ctx)
	a := &aheadItem{rel: rel, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(a.done)
		_ = supervise.Recover(s.log, "first item of a start", func() error { // a panic leaves it to the start
			if res, err := checkLibraryFile(ctx, root, rel); err == nil && res.Verdict == library.ProbeSupported {
				a.stream, a.answer = s.openForStart(ctx, l, rel)
			}
			return nil
		})
	}()
	return a
}

// take waits for the file and returns its stream or refusal; both are nil
// when another file is wanted or this one was not opened.
func (a *aheadItem) take(rel string) (playback.PCMStream, startAnswer) {
	if a == nil {
		return nil, nil
	}
	if a.rel != rel {
		a.abandon()
		return nil, nil
	}
	<-a.done
	return a.stream, a.answer
}

// abandon ends the opening and closes its stream, without waiting for it.
func (a *aheadItem) abandon() {
	a.cancel()
	go func() {
		<-a.done
		if a.stream != nil {
			_ = a.stream.Close()
		}
	}()
}

// abandonUnless abandons ahead unless fq, the queue it was begun for, has it: a
// refusal or a panic in between leaves no decoder running.
func abandonUnless(fq *fileQueue, ahead *aheadItem) {
	if fq == nil || fq.ahead != ahead {
		ahead.abandon()
	}
}

// firstItem holds the decoded first item of a file start from the decisive
// check to the activation, which hands it to the engine (take).
type firstItem struct{ s playback.PCMStream }

// take returns the stream and leaves the holder empty.
func (f *firstItem) take() playback.PCMStream {
	s := f.s
	f.s = nil
	return s
}

// close closes the stream unless the engine took it: every path of a start
// that does not activate (a refusal, a failed prepare, compensation, a
// superseded start).
func (f *firstItem) close() {
	if s := f.take(); s != nil {
		_ = s.Close()
	}
}

// startMedia registers an activating session with the media pipeline (ADR
// 0073 point 4; a Bluetooth session too, ADR 0077 point 6): every member's
// media client with its output volume (NFR-AUDIO-005; individual level at
// start is the saved volume, master 100 for a room or group), the capture
// node's included, then, for a file session, the decoded first item from
// position 0. A Bluetooth session plays nothing yet: its audio comes with
// the capture node's upload. It runs inside the activation transaction, so
// a failure activates nothing and compensates (a.mediaAdded tells it to
// release). The start answer does not wait for audio (NFR-PLAY-002).
func (s *appServer) startMedia(ctx context.Context, a *admitted, incarnation int64) error {
	var master *int
	if a.origin.Kind != appapi.TargetKindSpeaker {
		full := 100
		master = &full
	}
	members := make(map[uuid.UUID]audio.Member, len(a.members))
	for _, m := range a.members {
		members[store.UUIDOf(m.ID)] = audio.Member{
			MediaClientID: a.media[m.ID],
			VolumePercent: playback.OutputVolume(int(m.SavedVolume), master),
		}
	}
	sid := store.UUIDOf(a.session)
	a.mediaAdded = true // a failed AddSession may leave the session registered
	if err := s.media.AddSession(ctx, sid, members); err != nil {
		return err
	}
	if a.file == nil {
		return nil // live sound comes later: client_capture.go, spotify_session.go
	}
	// The engine owns the stream from here, also on an error.
	token, err := s.media.Play(sid, incarnation, a.first.take(), 0)
	if err == nil {
		s.metrics.SongStarted()
		s.tokens.set(sid, token)
	}
	return err
}

// releaseMedia releases a file session's media, in ADR 0069/0073 order: the
// feed stops, then snapserver moves its clients to lobby, deletes them,
// removes the stream and the FIFO. A failure is logged and never fails the
// end; snapserver's reconcile loop removes what is left.
func (s *appServer) releaseMedia(ctx context.Context, id pgtype.UUID) {
	sid := store.UUIDOf(id)
	s.media.StopFeed(sid)
	s.tokens.forget(sid)
	s.next.Forget(sid) // before the drop: it stops the preparation from adding
	s.ready.drop(sid)
	s.pauseHolds.take(sid)
	s.songBreaks.forget(sid)
	s.fileWaits.forget(sid)
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	if err := s.media.RemoveSession(rctx, sid); err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "session media not fully released",
			slog.String("session_id", sid.String()), slog.String("error", err.Error()))
	}
}

// releaseMemberMedia takes speakers off the media of a session that goes on,
// as releaseMedia does at its end: bounded, not ended by the request, and a
// failure is logged only; snapserver's reconcile loop takes the clients off.
// clients are their media client IDs in the membership that ended.
func (s *appServer) releaseMemberMedia(ctx context.Context, sid uuid.UUID, clients map[uuid.UUID]string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	if err := s.media.RemoveMembers(rctx, sid, clients); err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "session members not fully released",
			slog.String("session_id", sid.String()), slog.String("error", err.Error()))
	}
}

// addMemberMedia registers speakers just added to a live session with the
// media pipeline, after the commit that made them members. A removal, or a
// removal and another addition, may have overtaken this call. So it reads
// the stored media client IDs again after each registration and corrects what
// it registered until both agree: whoever registers last also checks last. A
// session that ended meanwhile takes no members and stays released.
func (s *appServer) addMemberMedia(ctx context.Context, id pgtype.UUID, members map[uuid.UUID]audio.Member) {
	sid := store.UUIDOf(id)
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	for len(members) > 0 {
		err := s.media.AddMembers(sid, members)
		if errors.Is(err, audio.ErrUnknownSession) {
			return
		}
		var gone map[uuid.UUID]string
		if err == nil {
			members, gone, err = s.outdatedMemberMedia(rctx, id, members)
		}
		if err != nil {
			s.log.LogAttrs(ctx, slog.LevelError, "added session members not fully registered",
				slog.String("session_id", sid.String()), slog.String("error", err.Error()))
			return
		}
		if len(gone) > 0 {
			s.releaseMemberMedia(rctx, sid, gone)
		}
	}
}

// outdatedMemberMedia compares registered members with the stored session:
// changed are those that joined again under another media client ID, with
// that ID and their level, and gone the clients of those that left.
func (s *appServer) outdatedMemberMedia(ctx context.Context, id pgtype.UUID, registered map[uuid.UUID]audio.Member) (changed map[uuid.UUID]audio.Member, gone map[uuid.UUID]string, err error) {
	changed, gone = map[uuid.UUID]audio.Member{}, map[uuid.UUID]string{}
	tx, err := s.pool.BeginTx(ctx, readSnapshot)
	if err != nil {
		return nil, nil, err
	}
	defer store.RollbackLive(tx, ctx)
	q := s.queries.WithTx(tx)
	var stored playback.SessionTransport
	var master *int
	row, err := q.GetPlaybackSession(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // ended: every one is gone
	case err != nil:
		return nil, nil, err
	default:
		if stored, err = sessionTransport(row.PlaybackSession); err != nil {
			return nil, nil, err
		}
		master = percentOf(row.PlaybackSession.MasterVolume)
	}
	volumes, err := q.SessionVolumeTargets(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	for speaker, m := range registered {
		switch now := stored.MediaClientIDs[speaker.String()]; now {
		case m.MediaClientID:
		case "":
			gone[speaker] = m.MediaClientID
		default:
			for _, v := range volumes {
				if store.UUIDOf(v.ID) == speaker {
					changed[speaker] = audio.Member{MediaClientID: now, VolumePercent: playback.OutputVolume(int(v.IndividualVolume), master)}
				}
			}
		}
	}
	return changed, gone, nil
}

// sessionTransport reads the stored transport of a session.
func sessionTransport(p db.PlaybackSession) (playback.SessionTransport, error) {
	var t playback.SessionTransport
	err := json.Unmarshal(p.Transport, &t)
	return t, err
}

// percentOf is a stored volume as the volume rules take it; nil stays nil.
func percentOf(v *int16) *int {
	if v == nil {
		return nil
	}
	p := int(*v)
	return &p
}
