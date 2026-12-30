package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

const (
	// spotifyInactiveGrace is how long a session outlives that no Spotify app
	// has its receiver chosen: a reconnect or a change of account is shorter.
	spotifyInactiveGrace = 5 * time.Second
	// spotifyReturnLimit is how long a session waits for a receiver that went
	// away with its processes, or with the whole service, to play again.
	spotifyReturnLimit = 60 * time.Second
	// spotifyFreeing is how long a target stays offered after its session
	// ended while the speakers still stop. One that refuses to is hidden then.
	spotifyFreeing = 30 * time.Second
	// spotifyDeactivateAgain is when a receiver that is still active after a
	// deactivate gets another.
	spotifyDeactivateAgain = 5 * time.Second
	// spotifyForgetAfterSession: after a session the listener's sign-in is
	// removed, so that no account stays on the server. The owner has not
	// confirmed it yet (FEAT-066, question 2).
	spotifyForgetAfterSession = true

	// spotifyPassEvery is the longest time between two passes, spotifyPassGap
	// the shortest, which makes one pass of a burst of changes.
	spotifyPassEvery = 30 * time.Second
	spotifyPassGap   = 50 * time.Millisecond
	// The wait after something failed starts at spotifyRetryFirst and doubles up
	// to spotifyRetryLast.
	spotifyRetryFirst = time.Second
	spotifyRetryLast  = 30 * time.Second
)

// SpotifyJobOptions configures NewSpotifyJob.
type SpotifyJobOptions struct {
	Service  *SpotifyService
	Sessions *SpotifySessions
	Queries  *db.Queries
	// Online tells whether a speaker is connected.
	Online func(speaker uuid.UUID) bool
	// StartWait is how long the speakers have to report after the start of the
	// server. Until then receivers that run already are left alone.
	StartWait time.Duration
	// Events tells of changed speakers, rooms and sessions.
	Events *events.Hub
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// spotifyPlayer, spotifyReceivers, spotifyCommands and spotifyTargets are what
// the job needs of SpotifySessions, spotify.Watcher, spotify.Client and
// db.Queries.
type (
	spotifyPlayer interface {
		Listen(receivers []uuid.UUID)
		Start(ctx context.Context, t db.ListSpotifyTargetsRow) (uuid.UUID, error)
		SetPlaying(ctx context.Context, session uuid.UUID, playing bool) error
		SetVolume(ctx context.Context, session uuid.UUID, t db.ListSpotifyTargetsRow, volume int) error
		SetTrack(ctx context.Context, session uuid.UUID, track *spotify.Track, controls spotify.Controls) error
		End(ctx context.Context, session uuid.UUID, reason appapi.PlaybackSessionEndReason) error
	}
	spotifyReceivers interface {
		Latest() spotify.View
		SetReceivers(set []spotify.WantedReceiver, keep []uuid.UUID) error
	}
	spotifyCommands interface {
		Command(ctx context.Context, receiver uuid.UUID, cmd spotify.Command) error
		Forget(ctx context.Context, receiver uuid.UUID) error
	}
	spotifyTargets interface {
		ListSpotifyTargets(ctx context.Context) ([]db.ListSpotifyTargetsRow, error)
		SpotifySessionStates(ctx context.Context, ids []pgtype.UUID) ([]db.SpotifySessionStatesRow, error)
	}
)

// SpotifyJob makes what Spotify offers and plays agree with motif (FR-AUDIO-004,
// ADR 0168): it offers the visible, free and online targets, starts a session
// when someone plays to one, follows play, pause and volume, and frees the
// target afterwards. See server/docs/internals/playback-spotify.md, "The job".
//
// Everything is decided in one goroutine, in passes that compare the whole
// state. What takes time runs beside it, one operation per receiver at a time.
type SpotifyJob struct {
	sessions  spotifyPlayer
	receivers spotifyReceivers
	commands  spotifyCommands
	targets   spotifyTargets
	online    func(uuid.UUID) bool
	hub       *events.Hub
	now       func() time.Time
	log       *slog.Logger

	// settled: every speaker had the time to report since the server's start.
	startWait time.Duration
	begun     time.Time
	settled   bool

	kick chan struct{}
	ops  sync.WaitGroup

	mu     sync.Mutex
	inbox  spotifyInbox
	states map[uuid.UUID]*receiverState // by receiver, of the pass only
	wait   time.Duration                // of the pass only
}

// spotifyInbox is what happened since the last pass.
type spotifyInbox struct {
	ended   []SpotifySessionEnd
	results []func(now time.Time)
	// left are the receivers that were reported not active, if only for a moment.
	left   map[uuid.UUID]bool
	endAll bool
}

// spotifyOp is an operation that takes time.
type spotifyOp string

const (
	spotifyStart      spotifyOp = "start"
	spotifyEnd        spotifyOp = "end"
	spotifySetPlaying spotifyOp = "set playing"
	spotifySetVolume  spotifyOp = "set volume"
	spotifySetTrack   spotifyOp = "set track"
	spotifySendVolume spotifyOp = "send volume"
	spotifyDeactivate spotifyOp = "deactivate"
	spotifyForget     spotifyOp = "forget"
)

// receiverState is what the job knows of one receiver.
type receiverState struct {
	id     uuid.UUID
	name   string // as last offered
	target db.ListSpotifyTargetsRow
	listed bool // its target is visible
	busy   bool // an operation runs
	seen   bool // it was reported running once
	retry  map[spotifyOp]spotifyRetry

	// session is the one that runs, uuid.Nil without one. early are sessions
	// that ended while starting is true, so before their start has answered.
	session  uuid.UUID
	starting bool
	early    []uuid.UUID
	// endReason, when set, ends the session, also one that is just starting.
	endReason appapi.PlaybackSessionEndReason
	// inactive is since when no Spotify app has the receiver chosen, away since
	// when it does not run. Zero: it is chosen.
	inactive, away time.Time
	volume         spotifyVolume
	track          spotify.Track // as SetTrack got it, like controls
	controls       spotify.Controls

	// held: motif ended the session or refused it. What the receiver still
	// plays starts none until it was not active, or idle after deactivated.
	held, left, deactivated bool
	deactivateAt            time.Time
	freeUntil               time.Time // spotifyFreeing
	forget                  bool      // its sign-in is to be removed
}

type spotifyRetry struct {
	at   time.Time
	wait time.Duration
}

// NewSpotifyJob returns the job and binds the service's reports and the
// administrator's changes (setSpotifyVisibility, SetSpotifyKey,
// DeleteSpotifyKey) to it. Call it before the watcher runs, and Run once.
func NewSpotifyJob(o SpotifyJobOptions) *SpotifyJob {
	j := &SpotifyJob{
		sessions: o.Sessions, receivers: o.Service.Watcher, commands: o.Service.Client, targets: o.Queries,
		online: o.Online, startWait: o.StartWait, hub: o.Events, now: o.Now, log: logging.OrDiscard(o.Logger),
		kick: make(chan struct{}, 1), states: map[uuid.UUID]*receiverState{},
	}
	if j.now == nil {
		j.now = time.Now
	}
	o.Service.job = j
	return j
}

// Kick asks for a pass. It never blocks and does nothing on a nil job.
func (j *SpotifyJob) Kick() {
	if j == nil {
		return
	}
	select {
	case j.kick <- struct{}{}:
	default:
	}
}

// Ended takes the end of a session (SpotifySessionsOptions.OnEnd).
func (j *SpotifyJob) Ended(e SpotifySessionEnd) {
	j.tell(func(in *spotifyInbox) { in.ended = append(in.ended, e) })
}

// EndSessions ends every Spotify session, also one that is just starting. It
// does nothing on a nil job.
func (j *SpotifyJob) EndSessions() {
	if j != nil {
		j.tell(func(in *spotifyInbox) { in.endAll = true })
	}
}

// report takes a snapshot of the service (spotify.NewWatcher).
func (j *SpotifyJob) report(v spotify.View) {
	if j == nil {
		return
	}
	j.tell(func(in *spotifyInbox) {
		for _, r := range v.Snapshot.Receivers {
			if v.Available && !r.Active {
				if in.left == nil {
					in.left = map[uuid.UUID]bool{}
				}
				in.left[r.ID] = true
			}
		}
	})
}

func (j *SpotifyJob) tell(what func(*spotifyInbox)) {
	j.mu.Lock()
	what(&j.inbox)
	j.mu.Unlock()
	j.Kick()
}

// Run makes passes until ctx ends, and returns once no operation runs any more.
func (j *SpotifyJob) Run(ctx context.Context) {
	defer j.ops.Wait()
	var sub *events.Subscription
	defer func() {
		if sub != nil {
			sub.Close()
		}
	}()
	for ctx.Err() == nil {
		var changes <-chan events.Event
		var lost <-chan struct{}
		if sub == nil {
			// It fails once the hub is closed, at the end of the server.
			sub, _ = j.hub.Subscribe(events.Identity{Admin: true}, "")
		}
		if sub != nil {
			changes, lost = sub.Events(), sub.Done()
		}
		t := time.NewTimer(j.pass(ctx))
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				waiting = false
			case <-t.C:
				waiting = false
			case <-j.kick:
				waiting = false
			case <-lost: // it was too slow; the next pass sees everything
				sub, waiting = nil, false
			case e := <-changes:
				waiting = !concernsSpotify(e.Change)
			}
		}
		t.Stop()
		gap := time.NewTimer(spotifyPassGap)
		select {
		case <-ctx.Done():
		case <-gap.C:
		}
		gap.Stop()
	}
}

// concernsSpotify: a speaker's connection, name and room, a room's name and
// every session change what may be offered.
func concernsSpotify(e events.ChangeEvent) bool {
	return e.ResourceType != nil &&
		slices.Contains([]events.ResourceType{events.ResourceSpeaker, events.ResourceRoom, events.ResourcePlaybackSession}, *e.ResourceType)
}

// pass compares the targets, the sessions and what Spotify reports, begins what
// is missing and returns how long the next pass may wait.
func (j *SpotifyJob) pass(ctx context.Context) time.Duration {
	now := j.now()
	j.wait = spotifyPassEvery
	j.takeInbox(now)
	rows, sessions, err := j.read(ctx)
	if err != nil {
		if ctx.Err() == nil {
			j.log.LogAttrs(ctx, slog.LevelError, "spotify targets not read", slog.String("error", err.Error()))
		}
		return spotifyRetryFirst
	}
	view := j.receivers.Latest()
	for _, s := range j.states {
		s.listed = false
	}
	for _, row := range rows {
		s := j.state(store.UUIDOf(row.ID))
		s.target, s.listed = row, true
	}
	for _, s := range j.states {
		if s.session == uuid.Nil {
			continue
		}
		p, found := sessions[s.session]
		if !found || !playbackRuns(p) {
			j.ended(s, now)
		}
	}
	offered := j.offer(rows, view, now)
	for id, s := range j.states {
		r, reported := view.Snapshot.Receiver(id)
		reported = reported && view.Available
		if s.session != uuid.Nil {
			j.follow(ctx, s, r, reported, sessions[s.session], now)
		} else {
			j.rest(ctx, s, r, reported, view.Available, offered[id], now)
		}
	}
	// What is hidden is forgotten with its session and its receiver. The service
	// removes the sign-in, also when it learns of it later (offer).
	maps.DeleteFunc(j.states, func(id uuid.UUID, s *receiverState) bool {
		_, reported := view.Snapshot.Receiver(id)
		return !s.listed && !s.busy && s.session == uuid.Nil && view.Available && !reported
	})
	return max(j.wait, time.Millisecond)
}

func playbackRuns(p db.SpotifySessionStatesRow) bool {
	return p.Lifecycle == string(appapi.PlaybackSessionLifecycleActive)
}

// takeInbox applies what happened since the last pass.
func (j *SpotifyJob) takeInbox(now time.Time) {
	j.mu.Lock()
	in := j.inbox
	j.inbox = spotifyInbox{}
	j.mu.Unlock()
	for id := range in.left {
		if s := j.states[id]; s != nil {
			s.left = true
		}
	}
	for _, result := range in.results {
		result(now)
	}
	for _, e := range in.ended {
		switch s := j.states[e.Receiver]; {
		case s == nil:
		case s.starting:
			s.early = append(s.early, e.Session)
		case s.session == e.Session:
			j.ended(s, now)
		}
	}
	for _, s := range j.states {
		if in.endAll && (s.starting || s.session != uuid.Nil) {
			s.endReason = appapi.PlaybackSessionEndReasonStopped
		}
	}
}

// read returns the visible targets and the sessions the job follows.
func (j *SpotifyJob) read(ctx context.Context) ([]db.ListSpotifyTargetsRow, map[uuid.UUID]db.SpotifySessionStatesRow, error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := j.targets.ListSpotifyTargets(ctx)
	if err != nil {
		return nil, nil, err
	}
	var ids []pgtype.UUID
	for _, s := range j.states {
		if s.session != uuid.Nil {
			ids = append(ids, pgtype.UUID{Bytes: s.session, Valid: true})
		}
	}
	if len(ids) == 0 {
		return rows, nil, nil
	}
	found, err := j.targets.SpotifySessionStates(ctx, ids)
	sessions := make(map[uuid.UUID]db.SpotifySessionStatesRow, len(found))
	for _, p := range found {
		sessions[store.UUIDOf(p.ID)] = p
	}
	return rows, sessions, err
}

func (j *SpotifyJob) state(id uuid.UUID) *receiverState {
	s := j.states[id]
	if s == nil {
		s = &receiverState{id: id, retry: map[spotifyOp]spotifyRetry{}}
		j.states[id] = s
	}
	return s
}

// offer hands the targets that Spotify may show to the service and to the
// readers of their sound, and returns them. The other visible ones keep their
// sign-in; the service removes that of every receiver it is not told of. rows
// must therefore be complete.
func (j *SpotifyJob) offer(rows []db.ListSpotifyTargetsRow, view spotify.View, now time.Time) map[uuid.UUID]bool {
	var playing, free []spotify.WantedReceiver
	for _, row := range rows {
		w := spotify.WantedReceiver{ID: store.UUIDOf(row.ID), Name: row.Name}
		s := j.states[w.ID]
		if s.name != "" && (s.session != uuid.Nil || s.starting) {
			w.Name = s.name // a new name restarts the receiver, so it waits
		}
		switch {
		case library.TagText(w.Name) == "": // no Spotify app could show it
		case s.session != uuid.Nil || s.starting:
			playing = append(playing, w)
		case row.Playing && now.Before(s.freeUntil):
			j.until(now, s.freeUntil)
			free = append(free, w)
		case !row.InUse && slices.ContainsFunc(row.SpeakerIds, func(id pgtype.UUID) bool { return j.online(store.UUIDOf(id)) }):
			free = append(free, w)
		}
	}
	set := slices.Concat(playing, free)
	if len(set) > spotify.MaxReceivers {
		j.log.Warn("too many speakers and rooms for Spotify, the last are not offered", "visible", len(set), "most", spotify.MaxReceivers)
		set = set[:spotify.MaxReceivers]
	}
	offered := make(map[uuid.UUID]bool, len(set))
	ids := make([]uuid.UUID, len(set))
	for i, w := range set {
		offered[w.ID], ids[i] = true, w.ID
		j.states[w.ID].name = w.Name
	}
	var keep []uuid.UUID
	for _, row := range rows {
		if id := store.UUIDOf(row.ID); !offered[id] {
			keep = append(keep, id)
		}
	}
	j.sessions.Listen(ids)
	if !j.speakersReported(rows, view, now) {
		return offered
	}
	if err := j.receivers.SetReceivers(set, keep); err != nil {
		j.log.Error("spotify receivers not set", "error", err)
	}
	return offered
}

// speakersReported reports whether the set may go to the service. Every speaker
// counts as offline when the server starts, and a set without its target would
// throw out who is connected to it.
func (j *SpotifyJob) speakersReported(rows []db.ListSpotifyTargetsRow, view spotify.View, now time.Time) bool {
	if j.begun.IsZero() {
		j.begun = now
	}
	online := func(id pgtype.UUID) bool { return j.online(store.UUIDOf(id)) }
	waits := func(row db.ListSpotifyTargetsRow) bool {
		_, runs := view.Snapshot.Receiver(store.UUIDOf(row.ID))
		return (runs || !view.Available) && !slices.ContainsFunc(row.SpeakerIds, online)
	}
	j.settled = j.settled || !slices.ContainsFunc(rows, waits) || j.passed(now, j.begun.Add(j.startWait))
	return j.settled
}

// follow brings the session of s and what Spotify reports of its receiver
// together, by at most one operation.
func (j *SpotifyJob) follow(ctx context.Context, s *receiverState, r spotify.Receiver, reported bool, p db.SpotifySessionStatesRow, now time.Time) {
	active := reported && r.Running && r.Active
	switch {
	case active:
		s.inactive, s.away = time.Time{}, time.Time{}
	case !reported || !r.Running:
		if s.inactive = (time.Time{}); s.away.IsZero() {
			s.away = now
		}
	case s.away.IsZero() && s.inactive.IsZero():
		s.inactive = now
	}
	if !active {
		s.volume = spotifyVolume{} // who comes back gets motif's level
	}

	switch {
	case s.endReason != "":
	case !s.listed:
		s.endReason = appapi.PlaybackSessionEndReasonStopped // hidden
	case !s.inactive.IsZero() && j.passed(now, s.inactive.Add(spotifyInactiveGrace)):
		s.endReason = appapi.PlaybackSessionEndReasonStopped // by the listener
	case !s.away.IsZero() && j.passed(now, s.away.Add(spotifyReturnLimit)):
		s.endReason = appapi.PlaybackSessionEndReasonSourceError
	}
	session, target := s.session, s.target
	if s.endReason != "" {
		reason := s.endReason
		j.begin(ctx, s, spotifyEnd, now, func(ctx context.Context) error { return j.sessions.End(ctx, session, reason) }, nil)
		return
	}
	if !active && s.controls != (spotify.Controls{}) {
		// Nobody is there to take them; who comes back names them again.
		last := s.track
		j.begin(ctx, s, spotifySetTrack, now,
			func(ctx context.Context) error { return j.sessions.SetTrack(ctx, session, &last, spotify.Controls{}) },
			func(_ time.Time, err error) {
				if err == nil && s.session == session {
					s.controls = spotify.Controls{}
				}
			})
	}
	if !active || s.busy {
		return
	}
	stored := appapi.PlaybackSessionSourceStatus(p.SourceStatus)
	playing := r.Status == spotify.StatusPlaying
	if playing && stored == appapi.PlaybackSessionSourceStatusPaused ||
		(r.Status == spotify.StatusPaused || r.Status == spotify.StatusIdle) && stored == appapi.PlaybackSessionSourceStatusConnected {
		if j.begin(ctx, s, spotifySetPlaying, now, func(ctx context.Context) error { return j.sessions.SetPlaying(ctx, session, playing) }, nil) {
			return
		}
	}
	var track spotify.Track
	if r.Track != nil {
		track = *r.Track
	}
	controls := r.Controls
	if (track != s.track || controls != s.controls) && j.begin(ctx, s, spotifySetTrack, now,
		func(ctx context.Context) error { return j.sessions.SetTrack(ctx, session, &track, controls) },
		func(_ time.Time, err error) {
			if err == nil && s.session == session {
				s.track, s.controls = track, controls
			}
		}) {
		return
	}
	switch move, level := s.volume.next(now, int(p.Volume), r.Volume); move {
	case volumeToMotif:
		// A failure leaves motif's level, which then goes back to Spotify.
		j.run(ctx, s, spotifySetVolume, func(ctx context.Context) error { return j.sessions.SetVolume(ctx, session, target, level) }, nil)
	case volumeToSpotify:
		// spotifyVolume sends it again when Spotify does not report it.
		j.run(ctx, s, spotifySendVolume, func(ctx context.Context) error { return j.commands.Command(ctx, s.id, spotify.VolumeCommand(level)) }, nil)
	}
	if len(s.volume.sent) > 0 {
		j.until(now, s.volume.due())
	}
}

// rest does what is due for a receiver without a session: it lets go what motif
// ended, removes sign-ins and starts a session for who plays.
func (j *SpotifyJob) rest(ctx context.Context, s *receiverState, r spotify.Receiver, reported, available, offered bool, now time.Time) {
	if !s.listed {
		return // the service removes it with its sign-in
	}
	running := reported && r.Running
	active := running && r.Active
	if running && !s.seen {
		// The sign-in of a session that a stopped server left.
		s.seen = true
		s.forget = s.forget || spotifyForgetAfterSession && r.LoggedIn && !r.Active
	}
	if s.held && (s.left || running && !r.Active || active && s.deactivated && r.Status == spotify.StatusIdle) {
		s.held = false
	}
	switch {
	case s.busy:
	case s.forget && available && !active:
		j.begin(ctx, s, spotifyForget, now, func(ctx context.Context) error {
			if err := j.commands.Forget(ctx, s.id); !errors.Is(err, spotify.ErrNotFound) {
				return err
			}
			return nil // it had none
		}, func(_ time.Time, err error) { s.forget = err != nil })
	case s.held:
		if active && j.passed(now, s.deactivateAt) {
			j.begin(ctx, s, spotifyDeactivate, now, func(ctx context.Context) error {
				return j.commands.Command(ctx, s.id, spotify.Command{Name: spotify.CommandDeactivate})
			}, func(now time.Time, err error) {
				if err == nil {
					s.deactivated, s.deactivateAt = true, now.Add(spotifyDeactivateAgain)
				}
			})
		}
	case active && r.Status == spotify.StatusPlaying && offered && !s.target.InUse:
		j.start(ctx, s)
	}
}

// start opens a session for who plays to s.
func (j *SpotifyJob) start(ctx context.Context, s *receiverState) {
	s.starting = true
	target := s.target
	var session uuid.UUID
	j.run(ctx, s, spotifyStart, func(ctx context.Context) error {
		var err error
		session, err = j.sessions.Start(ctx, target)
		return err
	}, func(now time.Time, err error) {
		early := s.early
		s.starting, s.early = false, nil
		if err != nil {
			s.release(now)
			return
		}
		s.session = session
		if slices.Contains(early, session) {
			j.ended(s, now)
		}
	})
}

// ended forgets the session of s, which takes no more sound. Its speakers may
// still be stopping.
func (j *SpotifyJob) ended(s *receiverState, now time.Time) {
	s.session = uuid.Nil
	s.inactive, s.away = time.Time{}, time.Time{}
	s.volume, s.track, s.controls = spotifyVolume{}, spotify.Track{}, spotify.Controls{}
	s.freeUntil = now.Add(spotifyFreeing)
	delete(s.retry, spotifyEnd)
	s.release(now)
}

// release makes the receiver let go of its listener, whom motif no longer or
// never plays.
func (s *receiverState) release(now time.Time) {
	s.endReason = ""
	s.held, s.left, s.deactivated, s.deactivateAt = true, false, false, now
	s.forget = spotifyForgetAfterSession
}

// begin runs an operation of s unless one runs or its last failure was just
// now, and reports whether it did.
func (j *SpotifyJob) begin(ctx context.Context, s *receiverState, op spotifyOp, now time.Time, do func(context.Context) error, done func(time.Time, error)) bool {
	if s.busy || !j.passed(now, s.retry[op].at) {
		return false
	}
	j.run(ctx, s, op, do, done)
	return true
}

// run runs an operation of s beside the passes; done gets its result in the
// next one.
func (j *SpotifyJob) run(ctx context.Context, s *receiverState, op spotifyOp, do func(context.Context) error, done func(time.Time, error)) {
	s.busy = true
	j.ops.Go(func() {
		err := supervise.Recover(j.log, "spotify "+string(op), func() error { return do(ctx) })
		j.tell(func(in *spotifyInbox) {
			in.results = append(in.results, func(now time.Time) {
				s.busy = false
				j.note(ctx, s, op, now, err)
				if done != nil {
					done(now, err)
				}
			})
		})
	})
}

// note logs a failure, once per series, and sets when to try again.
func (j *SpotifyJob) note(ctx context.Context, s *receiverState, op spotifyOp, now time.Time, err error) {
	last := s.retry[op]
	if err == nil {
		delete(s.retry, op)
		return
	}
	wait := min(max(2*last.wait, spotifyRetryFirst), spotifyRetryLast)
	s.retry[op] = spotifyRetry{at: now.Add(wait), wait: wait}
	level := slog.LevelWarn
	if last.wait > 0 || ctx.Err() != nil {
		level = slog.LevelDebug
	}
	j.log.LogAttrs(ctx, level, "spotify operation failed", slog.String("operation", string(op)),
		slog.String("receiver_id", s.id.String()), slog.String("target", s.target.Name), slog.String("error", err.Error()))
}

// passed reports whether at is over; if not, the next pass comes then.
func (j *SpotifyJob) passed(now, at time.Time) bool {
	if !now.Before(at) {
		return true
	}
	j.until(now, at)
	return false
}

func (j *SpotifyJob) until(now, at time.Time) { j.wait = min(j.wait, at.Sub(now)) }
