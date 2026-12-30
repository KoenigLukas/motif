package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// jobWorld is everything around a running SpotifyJob, on the virtual time of a
// synctest bubble: the database, the sessions and the Spotify service.
type jobWorld struct {
	t   *testing.T
	job *SpotifyJob

	mu       sync.Mutex
	rows     []db.ListSpotifyTargetsRow
	sessions map[uuid.UUID]*db.SpotifySessionStatesRow
	offline  map[uuid.UUID]bool
	view     spotify.View
	set      []spotify.WantedReceiver
	keep     []uuid.UUID
	calls    []string
	// fail refuses an operation as often as it says; -1: always.
	fail map[string]int
	// onStart runs in Start with the new session, before that answers.
	onStart func(SpotifySessionEnd)
	// deaf: deactivate succeeds, but the receiver plays on.
	deaf bool
}

// inJobWorld runs test beside a job on a visible speaker "Deck", idle in
// Spotify, whose receiver it passes.
func inJobWorld(t *testing.T, test func(t *testing.T, w *jobWorld, deck uuid.UUID)) {
	synctest.Test(t, func(t *testing.T) {
		w := &jobWorld{t: t, sessions: map[uuid.UUID]*db.SpotifySessionStatesRow{}, offline: map[uuid.UUID]bool{}, fail: map[string]int{}}
		w.view.Available = true
		hub := events.New(events.Options{})
		w.job = &SpotifyJob{
			sessions: w, receivers: w, commands: w, targets: w, hub: hub, now: time.Now, log: discard(),
			online: func(id uuid.UUID) bool { w.mu.Lock(); defer w.mu.Unlock(); return !w.offline[id] },
			kick:   make(chan struct{}, 1), states: map[uuid.UUID]*receiverState{},
		}
		deck := w.show("Deck")
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.job.Run(ctx) }()
		w.settle()
		w.take()
		test(t, w, deck)
		stop()
		<-done
	})
}

func (w *jobWorld) show(name string) uuid.UUID {
	w.mu.Lock()
	defer w.mu.Unlock()
	speaker := newJobID()
	w.rows = append(w.rows, db.ListSpotifyTargetsRow{ID: newJobID(), Kind: "speaker", TargetID: speaker, Name: name, SpeakerIds: []pgtype.UUID{speaker}})
	return store.UUIDOf(w.rows[len(w.rows)-1].ID)
}

func newJobID() pgtype.UUID { return pgtype.UUID{Bytes: uuid.New(), Valid: true} }

func (w *jobWorld) hide(receiver uuid.UUID) {
	w.mu.Lock()
	w.rows = slices.DeleteFunc(w.rows, func(r db.ListSpotifyTargetsRow) bool { return store.UUIDOf(r.ID) == receiver })
	w.mu.Unlock()
	w.job.Kick()
}

// settle gives the job time for everything that is not waiting for a limit.
func (w *jobWorld) settle() { time.Sleep(500 * time.Millisecond); synctest.Wait() }

// report changes what Spotify says of a receiver; nil: it is missing.
func (w *jobWorld) report(receiver uuid.UUID, r *spotify.Receiver) {
	w.mu.Lock()
	w.reportLocked(receiver, r)
	v := w.view
	w.mu.Unlock()
	w.job.report(v)
}

func (w *jobWorld) reportLocked(receiver uuid.UUID, r *spotify.Receiver) {
	rs := slices.DeleteFunc(slices.Clone(w.view.Snapshot.Receivers), func(o spotify.Receiver) bool { return o.ID == receiver })
	if r != nil {
		r.ID = receiver
		rs = append(rs, *r)
	}
	w.view.Snapshot.Receivers = rs
}

func listener(status spotify.Status) *spotify.Receiver {
	volume := 0 // motif's level in this world until something changes it
	return &spotify.Receiver{Running: true, LoggedIn: true, Active: true, Status: status, Volume: &volume}
}

func notChosen() *spotify.Receiver {
	return &spotify.Receiver{Running: true, LoggedIn: true, Status: spotify.StatusIdle}
}

func (w *jobWorld) available(yes bool) {
	w.mu.Lock()
	w.view.Available = yes
	v := w.view
	w.mu.Unlock()
	w.job.report(v)
}

// take returns the calls since the last take.
func (w *jobWorld) take() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.calls
	w.calls = nil
	return c
}

func (w *jobWorld) want(what string, calls ...string) {
	w.t.Helper()
	w.settle()
	if got := w.take(); !slices.Equal(got, calls) {
		w.t.Errorf("%s: calls %q, want %q", what, got, calls)
	}
}

func (w *jobWorld) offers() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var names []string
	for _, r := range w.set {
		names = append(names, r.Name)
	}
	return strings.Join(names, " ")
}

// called records an operation and says whether it is to fail; w.mu is held.
func (w *jobWorld) called(op, detail string) error {
	w.calls = append(w.calls, strings.TrimSpace(op+" "+detail))
	if w.fail[op] == 0 {
		return nil
	}
	w.fail[op]--
	return errors.New(op + " failed")
}

func (w *jobWorld) row(match func(db.ListSpotifyTargetsRow) bool) *db.ListSpotifyTargetsRow {
	if i := slices.IndexFunc(w.rows, match); i >= 0 {
		return &w.rows[i]
	}
	return &db.ListSpotifyTargetsRow{}
}

func (w *jobWorld) ListSpotifyTargets(context.Context) ([]db.ListSpotifyTargetsRow, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail["read"] != 0 {
		return nil, errors.New("read failed")
	}
	return slices.Clone(w.rows), nil
}

func (w *jobWorld) SpotifySessionStates(_ context.Context, ids []pgtype.UUID) (out []db.SpotifySessionStatesRow, _ error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range ids {
		if s := w.sessions[store.UUIDOf(id)]; s != nil {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (w *jobWorld) Listen([]uuid.UUID)   {}
func (w *jobWorld) Latest() spotify.View { w.mu.Lock(); defer w.mu.Unlock(); return w.view }

func (w *jobWorld) SetReceivers(set []spotify.WantedReceiver, keep []uuid.UUID) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.set, w.keep = set, keep
	return nil
}

func (w *jobWorld) Start(_ context.Context, t db.ListSpotifyTargetsRow) (uuid.UUID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.called("start", ""); err != nil {
		return uuid.Nil, err
	}
	id := newJobID()
	w.sessions[store.UUIDOf(id)] = &db.SpotifySessionStatesRow{ID: id, Lifecycle: "active", SourceStatus: "connected"}
	r := w.row(func(r db.ListSpotifyTargetsRow) bool { return r.ID == t.ID })
	r.InUse, r.Playing = true, true
	if w.onStart != nil {
		w.onStart(SpotifySessionEnd{Session: store.UUIDOf(id), Receiver: store.UUIDOf(t.ID)})
	}
	return store.UUIDOf(id), nil
}

func (w *jobWorld) SetPlaying(_ context.Context, session uuid.UUID, playing bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.called("playing", fmt.Sprint(playing)); err != nil {
		return err
	}
	w.sessions[session].SourceStatus = map[bool]string{true: "connected", false: "paused"}[playing]
	return nil
}

func (w *jobWorld) SetVolume(_ context.Context, session uuid.UUID, _ db.ListSpotifyTargetsRow, volume int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.called("volume", fmt.Sprint(volume)); err != nil {
		return err
	}
	w.sessions[session].Volume = int32(volume) //nolint:gosec // 0 to 100
	return nil
}

func (w *jobWorld) SetTrack(_ context.Context, _ uuid.UUID, track *spotify.Track, controls spotify.Controls) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	detail := track.Title
	if controls != (spotify.Controls{}) {
		detail += fmt.Sprintf(" %+v", controls)
	}
	return w.called("track", detail)
}

func (w *jobWorld) End(_ context.Context, session uuid.UUID, reason appapi.PlaybackSessionEndReason) error {
	w.mu.Lock()
	err := w.called("end", string(reason))
	w.mu.Unlock()
	if err == nil {
		w.ended(session, true)
	}
	return err
}

// ended is the end of a session, whose speakers are free when free is set.
func (w *jobWorld) ended(session uuid.UUID, free bool) {
	w.mu.Lock()
	delete(w.sessions, session)
	w.mu.Unlock()
	w.job.Ended(SpotifySessionEnd{Session: session, Receiver: w.receiverOf(session)})
	if free {
		w.free()
	}
}

func (w *jobWorld) receiverOf(uuid.UUID) uuid.UUID {
	w.mu.Lock()
	defer w.mu.Unlock()
	return store.UUIDOf(w.row(func(r db.ListSpotifyTargetsRow) bool { return r.Playing }).ID)
}

func (w *jobWorld) free() {
	w.mu.Lock()
	for i := range w.rows {
		w.rows[i].InUse, w.rows[i].Playing = false, false
	}
	w.mu.Unlock()
	w.job.Kick()
}

func (w *jobWorld) session() uuid.UUID {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.sessions {
		return id
	}
	w.t.Fatal("no session runs")
	return uuid.Nil
}

func (w *jobWorld) Command(_ context.Context, receiver uuid.UUID, cmd spotify.Command) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	detail := ""
	if cmd.Volume != nil {
		detail = fmt.Sprint(*cmd.Volume)
	}
	if err := w.called(string(cmd.Name), detail); err != nil {
		return err
	}
	if cmd.Name == spotify.CommandDeactivate && !w.deaf {
		w.reportLocked(receiver, notChosen())
		w.job.report(w.view)
	}
	return nil
}

func (w *jobWorld) Forget(_ context.Context, receiver uuid.UUID) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.called("forget", w.row(func(r db.ListSpotifyTargetsRow) bool { return store.UUIDOf(r.ID) == receiver }).Name)
}

// Verifies: FR-AUDIO-004, FR-PLAY-009 (a session starts when someone plays, a
// stop in motif is final until Spotify let go, and nobody stays signed in)
func TestSpotifyJobHoldsBackWhatMotifEnded(t *testing.T) {
	playing := listener(spotify.StatusPlaying)
	for name, tc := range map[string]struct {
		prepare func(w *jobWorld)
		calls   []string // of the start and the end
	}{
		"stopped, the speakers free later": {func(*jobWorld) {}, []string{"start", "deactivate"}},
		"ended before the start answered": {func(w *jobWorld) {
			w.onStart = func(e SpotifySessionEnd) { delete(w.sessions, e.Session); w.job.Ended(e) }
		}, []string{"start", "deactivate"}},
		"refused": {func(w *jobWorld) { w.fail["start"] = 1 }, []string{"start", "deactivate"}},
	} {
		t.Run(name, func(t *testing.T) {
			inJobWorld(t, func(t *testing.T, w *jobWorld, deck uuid.UUID) {
				w.deaf = true
				tc.prepare(w)
				w.report(deck, listener(spotify.StatusPaused))
				w.want("paused without a session")
				w.report(deck, playing)
				w.settle()
				if len(w.take()) == 1 { // it plays
					w.calls = []string{"start"}
					w.ended(w.session(), false)
				} else {
					w.calls = tc.calls
				}
				w.want("the end", tc.calls...)
				if got := w.offers(); got != "Deck" {
					t.Errorf("offered while the speakers stop: %q", got)
				}
				w.free()
				w.report(deck, playing) // a late report
				w.want("Spotify still plays")
				time.Sleep(spotifyDeactivateAgain)
				w.want("still active", "deactivate")

				// Not active only for a moment, which no pass sees.
				w.onStart = nil
				w.job.report(spotify.View{Available: true, Snapshot: spotify.Snapshot{Receivers: []spotify.Receiver{{ID: deck, Running: true}}}})
				w.want("someone plays again", "start")

				w.report(deck, notChosen())
				time.Sleep(spotifyInactiveGrace)
				w.want("the listener left", "end stopped", "forget Deck")
				time.Sleep(time.Hour)
				w.want("afterwards")
			})
		})
	}
	// A receiver that is idle but still chosen has let go too.
	inJobWorld(t, func(_ *testing.T, w *jobWorld, deck uuid.UUID) {
		w.fail["deactivate"], w.deaf = 2, true
		w.report(deck, playing)
		w.want("play", "start")
		w.report(deck, listener(spotify.StatusIdle))
		w.want("idle", "playing false")
		w.ended(w.session(), true)
		time.Sleep(3 * time.Second)
		w.want("the end", "deactivate", "deactivate", "deactivate")
		w.report(deck, playing)
		w.want("play again", "start")
	})
}

// Verifies: FR-AUDIO-004 (a reconnect, a change of account and a restart of the
// service keep the session; a listener or a service that stays away ends it)
func TestSpotifyJobEndsWhatSpotifyLeft(t *testing.T) {
	playing := listener(spotify.StatusPlaying)
	stopped := &spotify.Receiver{Status: spotify.StatusIdle}
	for name, tc := range map[string]struct {
		leave func(w *jobWorld, deck uuid.UUID)
		limit time.Duration
		end   string
	}{
		"not chosen":     {func(w *jobWorld, deck uuid.UUID) { w.report(deck, notChosen()) }, spotifyInactiveGrace, "end stopped"},
		"crashed":        {func(w *jobWorld, deck uuid.UUID) { w.report(deck, stopped) }, spotifyReturnLimit, "end source_error"},
		"missing":        {func(w *jobWorld, deck uuid.UUID) { w.report(deck, nil) }, spotifyReturnLimit, "end source_error"},
		"service away":   {func(w *jobWorld, _ uuid.UUID) { w.available(false) }, spotifyReturnLimit, "end source_error"},
		"back, but idle": {func(w *jobWorld, deck uuid.UUID) { w.report(deck, nil); w.settle(); w.report(deck, notChosen()) }, spotifyReturnLimit - 500*time.Millisecond, "end source_error"},
	} {
		t.Run(name, func(t *testing.T) {
			inJobWorld(t, func(_ *testing.T, w *jobWorld, deck uuid.UUID) {
				w.fail["end"] = 1
				w.report(deck, playing)
				w.want("play", "start")
				for range 2 { // each absence counts on its own
					tc.leave(w, deck)
					time.Sleep(tc.limit - 2*time.Second)
					w.want("a short absence")
					w.available(true)
					w.report(deck, playing)
					w.want("back")
				}
				tc.leave(w, deck)
				time.Sleep(tc.limit)
				w.want("a long absence", tc.end)
				time.Sleep(spotifyRetryFirst)
				w.settle()
				if got := w.take(); len(got) == 0 || got[0] != tc.end {
					t.Errorf("the end failed once: calls %q, want %q again", got, tc.end)
				}
			})
		})
	}
}

// Verifies: FR-AUDIO-004 (the service is told of every visible target, so a busy
// or offline one keeps its sign-in and a hidden one does not), FR-OPS-002 (what
// could not be read removes nothing)
func TestSpotifyJobNamesWhatKeepsItsSignIn(t *testing.T) {
	inJobWorld(t, func(t *testing.T, w *jobWorld, deck uuid.UUID) {
		told := func(what string, offered, kept int) { // of the only target
			t.Helper()
			w.mu.Lock()
			defer w.mu.Unlock()
			if len(w.set) != offered || len(w.keep) != kept || kept == 1 && w.keep[0] != deck {
				t.Errorf("%s: %v offered and %v kept, want %d and %d", what, w.set, w.keep, offered, kept)
			}
		}
		reads := func(failures int) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.fail["read"] = failures
		}
		w.report(deck, notChosen()) // the first time it runs: left by an earlier server
		w.want("a sign-in from before", "forget Deck")
		w.report(deck, notChosen())
		for what, busy := range map[string]func(yes bool){
			"busy":    func(yes bool) { w.rows[0].InUse = yes },
			"offline": func(yes bool) { w.offline[store.UUIDOf(w.rows[0].TargetID)] = yes },
			"unnamed": func(yes bool) { w.rows[0].Name = map[bool]string{false: "Deck", true: "\u200b"}[yes] },
		} {
			w.mu.Lock()
			busy(true)
			w.mu.Unlock()
			w.job.Kick()
			w.want(what)
			told(what, 0, 1)
			w.report(deck, nil)
			w.mu.Lock()
			busy(false)
			w.mu.Unlock()
			w.report(deck, notChosen())
			w.want(what + " no more")
			told(what+" no more", 1, 0)
		}

		w.report(deck, listener(spotify.StatusPlaying))
		w.want("play", "start")
		reads(-1)
		w.hide(deck)
		w.want("not read")
		told("not read", 1, 0)
		reads(0)
		time.Sleep(spotifyRetryFirst)
		w.want("hidden", "end stopped") // the service still has it
		told("hidden", 0, 0)
		w.available(false)
		w.report(deck, nil)
		time.Sleep(time.Hour)
		w.want("the service is away")
		w.available(true)
		time.Sleep(time.Hour)
		w.want("the service is back")
		if len(w.job.states) != 0 {
			t.Errorf("%d receivers remembered", len(w.job.states))
		}

		for range spotify.MaxReceivers + 3 {
			w.show("Deck")
		}
		w.job.Kick()
		w.settle()
		if len(w.set) != spotify.MaxReceivers || len(w.keep) != 3 {
			t.Errorf("%d offered and %d kept, want %d and 3", len(w.set), len(w.keep), spotify.MaxReceivers)
		}
	})
}

// Verifies: FR-AUDIO-004 (a new name waits for the end of the session, because
// it restarts the receiver)
func TestSpotifyJobKeepsTheNameWhileItPlays(t *testing.T) {
	inJobWorld(t, func(t *testing.T, w *jobWorld, deck uuid.UUID) {
		offered := func(what, want string) {
			t.Helper()
			w.settle()
			if got := w.offers(); got != want {
				t.Errorf("%s: offered %q, want %q", what, got, want)
			}
		}
		w.report(deck, listener(spotify.StatusPlaying))
		w.want("play", "start")
		w.mu.Lock()
		w.rows[0].Name = "Patio"
		w.mu.Unlock()
		w.job.Kick()
		offered("renamed while it plays", "Deck")
		w.job.EndSessions()
		offered("after the session", "Patio")
	})
}

// Verifies: FR-AUDIO-004 (a server that starts again throws nobody out while
// its speakers have not reported yet)
func TestSpotifyJobWaitsForTheSpeakersAtItsStart(t *testing.T) {
	const wait = 30 * time.Second
	start := time.Now()
	target := db.ListSpotifyTargetsRow{ID: newJobID(), SpeakerIds: []pgtype.UUID{newJobID(), newJobID()}}
	runs := spotify.View{Available: true, Snapshot: spotify.Snapshot{Receivers: []spotify.Receiver{{ID: store.UUIDOf(target.ID)}}}}
	for name, tc := range map[string]struct {
		view   spotify.View
		online bool
		after  time.Duration
		want   bool
	}{
		"its receiver runs, no speaker reported": {view: runs, after: wait - 1},
		"the service has not reported either":    {after: wait - 1},
		"one speaker is back":                    {view: runs, online: true, want: true},
		"the time is over":                       {view: runs, after: wait, want: true},
		"no receiver runs":                       {view: spotify.View{Available: true}, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			online := tc.online
			j := &SpotifyJob{startWait: wait, wait: time.Hour, online: func(id uuid.UUID) bool { return online && id == store.UUIDOf(target.SpeakerIds[1]) }}
			if j.speakersReported([]db.ListSpotifyTargetsRow{target}, spotify.View{}, start) != tc.online {
				t.Error("wrong at the start")
			}
			if got := j.speakersReported([]db.ListSpotifyTargetsRow{target}, tc.view, start.Add(tc.after)); got != tc.want {
				t.Errorf("reported = %t, want %t", got, tc.want)
			}
			online = false
			if got := j.speakersReported([]db.ListSpotifyTargetsRow{target}, runs, start.Add(tc.after)); got != tc.want {
				t.Errorf("a speaker that goes offline later changes it to %t", got)
			}
		})
	}
}

// Verifies: FR-AUDIO-004 (deleting the key ends every Spotify session, one that
// is just starting too), FR-PLAY-007 (a new song and changed controls are told
// once, and again after an error)
func TestSpotifyJobEndSessionsAndTracks(t *testing.T) {
	inJobWorld(t, func(_ *testing.T, w *jobWorld, deck uuid.UUID) {
		song := func(title string) {
			r := listener(spotify.StatusPlaying)
			if title != "" {
				r.Track = &spotify.Track{Title: title}
			}
			w.report(deck, r)
		}
		w.onStart = func(SpotifySessionEnd) { w.job.EndSessions() }
		song("early")
		w.want("a start meanwhile", "start", "end stopped", "deactivate", "forget Deck")
		w.onStart = nil
		song("one")
		w.want("the first song", "start", "track one")
		skips := listener(spotify.StatusPlaying)
		skips.Track, skips.Controls = &spotify.Track{Title: "one"}, spotify.Controls{Next: true}
		w.report(deck, skips)
		w.want("other controls of the same song", "track one {Toggle:false Next:true Previous:false}")
		w.report(deck, skips)
		w.want("the same song")
		w.report(deck, notChosen())
		w.want("no controls while nobody has it chosen", "track one")
		w.report(deck, skips)
		w.want("back", "track one {Toggle:false Next:true Previous:false}")
		w.available(false)
		w.want("no controls while the service is away", "track one")
		w.available(true)
		w.report(deck, skips)
		w.want("back again", "track one {Toggle:false Next:true Previous:false}")
		w.fail["track"] = 1
		song("two")
		w.want("the next song, refused", "track two")
		time.Sleep(spotifyRetryFirst)
		w.want("tried again", "track two")
		song("")
		w.want("no song", "track")
		w.job.EndSessions()
		w.want("the end", "end stopped", "deactivate", "forget Deck")
	})
}
