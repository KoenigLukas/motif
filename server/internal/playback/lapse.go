package playback

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/logging"
)

// The authority lapse (ADR 0078 point 1, NFR-AUDIO-006, BUG-001): a member
// counts as playing only while it holds playback authority. A playing or
// starting member whose last grant (Registry.SetGranted), or its activation
// (the job's first sighting of it in an active session) when it was never
// granted, is older than the authority validity plus one
// sweep tick becomes recovering; by then its node is silent by its own
// authority. The job decides; the store (httpapi) changes the session.

// DefaultLapseTick is the sweep interval of the lapse job.
const DefaultLapseTick = time.Second

// Member statuses the lapse job reads (appapi.SessionMemberStatus values;
// this package does not import the generated App API).
const (
	memberPlaying  = "playing"
	memberStarting = "starting"
	// lifecycleStarting is appapi.PlaybackSessionLifecycleStarting.
	lifecycleStarting = "starting"
)

// LapseMember is one member of a live session as the lapse job reads it.
type LapseMember struct {
	SessionID, SpeakerID uuid.UUID
	// JoinedAt tells this membership from an earlier one of the speaker in
	// the same session (session_members.joined_at).
	JoinedAt time.Time
	// Status is the member status (session_members.member_status).
	Status string
	// Lifecycle is the session's lifecycle (playback_sessions.lifecycle).
	Lifecycle string
	// Capture is true for the session's capture node, its required source.
	Capture bool
}

// LapseStore reads and changes the sessions for the lapse job.
type LapseStore interface {
	// Members returns every member of the sessions of this runtime.
	Members(ctx context.Context) ([]LapseMember, error)
	// Lapse makes one member recovering in a transaction under the session
	// lock, after it checked that the session is live, of this runtime and
	// not stopping, that the member is still this one (JoinedAt) and playing
	// or starting, and that
	// still reports true there (the renewal records its grant under the same
	// lock). endSource ends the session as a lost capture node does
	// (source_error with the deadline now, FR-PLAY-011). It publishes the
	// playbackSession change and reports whether it changed the member.
	Lapse(ctx context.Context, m LapseMember, endSource bool, still func() bool) (bool, error)
}

// LapseOptions configures a Lapses job.
type LapseOptions struct {
	Registry *Registry
	Store    LapseStore
	// Validity is playback.authority_validity.
	Validity time.Duration
	// Tick is the sweep interval; zero or less means DefaultLapseTick.
	Tick time.Duration
	// Now is the clock of the grants (the renewal's clock); nil means
	// time.Now, whose monotonic reading the comparisons use.
	Now func() time.Time
	// OnLapse, when set, is called after a member lapsed, outside any lock
	// (the rejoin trigger of ADR 0078 point 2). It runs synchronously on the
	// sweep, so it must only hand the work off (jobs.Rejoiner.Trigger
	// starts a goroutine) and never block on a node call.
	OnLapse func(sessionID, speakerID uuid.UUID)
	Logger  *slog.Logger
}

type memberKey struct{ session, speaker uuid.UUID }

// firstSeen is when the job first saw the membership that began at joined.
type firstSeen struct{ joined, at time.Time }

// Lapses is the authority-lapse job. Pass and Run are not safe for
// concurrent use with each other; internal/server runs one Run.
type Lapses struct {
	reg      *Registry
	store    LapseStore
	limit    time.Duration // validity plus one tick
	tick     time.Duration
	now      func() time.Time
	onLapse  func(sessionID, speakerID uuid.UUID)
	log      *slog.Logger
	activity map[memberKey]firstSeen
}

// NewLapses returns the job.
func NewLapses(o LapseOptions) *Lapses {
	if o.Tick <= 0 {
		o.Tick = DefaultLapseTick
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	return &Lapses{
		reg: o.Registry, store: o.Store, limit: o.Validity + o.Tick, tick: o.Tick, now: o.Now,
		onLapse: o.OnLapse, log: o.Logger, activity: make(map[memberKey]firstSeen),
	}
}

// Run sweeps every tick until ctx ends. A failed pass is logged and the next
// tick tries again.
func (l *Lapses) Run(ctx context.Context) {
	t := time.NewTicker(l.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := l.Pass(ctx); err != nil && ctx.Err() == nil {
				l.log.LogAttrs(ctx, slog.LevelError, "authority lapse sweep failed", slog.String("error", err.Error()))
			}
		}
	}
}

// Pass runs one sweep. A member the job sees for the first time in an active
// session (or granted already) counts as activated then (at most one tick
// after its real activation), so a member that is never granted lapses too;
// a never-granted member of a starting session is not timed yet, so a slow
// prepare never lapses it during its own start. Only playing and starting members of
// starting or active sessions lapse; output_fault, stop_unconfirmed and
// recovering members, skipped speakers (no members) and stopping sessions
// are never touched. A lapse is not "offline": the every-output-offline rule
// of D-068 never runs here, and only the capture node's lapse ends the
// session. Errors of single members are returned after the others ran.
func (l *Lapses) Pass(ctx context.Context) error {
	members, err := l.store.Members(ctx)
	if err != nil {
		return err
	}
	now := l.now()
	seen := make(map[memberKey]struct{}, len(members))
	var first error
	for _, m := range members {
		k := memberKey{m.SessionID, m.SpeakerID}
		seen[k] = struct{}{}
		if _, granted := l.reg.GrantedAt(k.session, k.speaker); !granted && m.Lifecycle == lifecycleStarting {
			continue // its clock starts once the session is active
		}
		if a, ok := l.activity[k]; !ok || !a.joined.Equal(m.JoinedAt) {
			l.activity[k] = firstSeen{joined: m.JoinedAt, at: now} // new, or taken out and added again
		}
		if !lapsable(m) || !l.expired(k, now) {
			continue
		}
		lapsed, err := l.store.Lapse(ctx, m, m.Capture, func() bool { return l.expired(k, l.now()) })
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if lapsed {
			l.log.LogAttrs(ctx, slog.LevelInfo, "session member lost its authority",
				slog.String("session_id", m.SessionID.String()), slog.String("speaker_id", m.SpeakerID.String()))
			if l.onLapse != nil {
				l.onLapse(m.SessionID, m.SpeakerID)
			}
		}
	}
	for k := range l.activity {
		if _, ok := seen[k]; !ok {
			delete(l.activity, k) // the member or its session is gone
		}
	}
	return first
}

// lapsable reports whether the member is one the job may lapse.
func lapsable(m LapseMember) bool {
	live := m.Lifecycle == "starting" || m.Lifecycle == "active"
	return live && (m.Status == memberPlaying || m.Status == memberStarting)
}

// expired reports whether the member's last grant, or its first sighting
// when it was never granted, is older than the validity plus one tick.
func (l *Lapses) expired(k memberKey, now time.Time) bool {
	last, ok := l.reg.GrantedAt(k.session, k.speaker)
	if !ok {
		a, seen := l.activity[k]
		if !seen {
			return false // never granted and not yet seen active
		}
		last = a.at
	}
	return now.Sub(last) > l.limit
}
