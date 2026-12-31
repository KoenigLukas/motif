//go:build integration

package httpapi

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/spotify/spotifytest"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The Spotify job against real PostgreSQL, the real sessions and the fake
// Spotify service. A test makes the passes itself (settle), so nothing happens
// between its steps and the clock moves only when it says so.

type spotifyJobFixture struct {
	*spotifySessionFixture
	service *spotifytest.Service
	svc     *SpotifyService
	job     *SpotifyJob
	ends    atomic.Pointer[SpotifyJob] // the job that hears of ends, job for other goroutines
	seen    int                        // of the service's calls
	end     func()                     // of the server
}

// offeredSet is the watcher, with the set it was given last.
type offeredSet struct {
	*spotify.Watcher
	mu  sync.Mutex
	set []spotify.WantedReceiver
}

func (o *offeredSet) SetReceivers(set []spotify.WantedReceiver, keep []uuid.UUID) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.set = set
	return o.Watcher.SetReceivers(set, keep)
}

func newSpotifyJobFixture(t *testing.T) *spotifyJobFixture {
	t.Helper()
	f := &spotifyJobFixture{spotifySessionFixture: newSpotifySessionFixture(t), service: spotifytest.New(t)}
	f.service.Ready()
	// Set once: the goroutines of the sessions read it while a second server begins.
	f.x.onEnd = func(e SpotifySessionEnd) { f.ends.Load().Ended(e) }
	f.begin()
	t.Cleanup(func() { f.end() })
	return f
}

// begin starts the job and the watcher, as a server that starts does.
func (f *spotifyJobFixture) begin() {
	f.svc = NewSpotifyService(f.service.SocketPath(), discard())
	f.job = NewSpotifyJob(SpotifyJobOptions{
		Service: f.svc, Sessions: f.x, Queries: f.app.queries, Online: f.app.liveness.Online, Events: f.app.events, Now: f.clock.Now, Logger: discard(),
	})
	f.job.receivers = &offeredSet{Watcher: f.svc.Watcher}
	f.ends.Store(f.job)
	f.app.spotify = f.svc
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.svc.Watcher.Run(ctx) }()
	f.end = func() {
		stop()
		<-done
		f.job.ops.Wait()
	}
}

// settle makes passes until none begins anything and the service and the
// server know the same.
func (f *spotifyJobFixture) settle() {
	f.t.Helper()
	offered := f.job.receivers.(*offeredSet)
	same := func() bool {
		view, now := f.svc.Watcher.Latest(), f.service.Snapshot()
		var ids []uuid.UUID
		for _, r := range now.Receivers {
			ids = append(ids, r.ID)
		}
		var want []uuid.UUID
		for _, w := range offered.set {
			want = append(want, w.ID)
		}
		return view.Available && slices.Equal(ids, want) && reflect.DeepEqual(slices.Concat(view.Snapshot.Receivers), slices.Concat(now.Receivers))
	}
	for again := true; again; {
		f.pass()
		waitFor(f.t, "the service and the server to agree", same)
		select {
		case <-f.job.kick:
		default:
			again = false
		}
	}
}

func (f *spotifyJobFixture) pass() {
	f.job.pass(f.t.Context())
	f.job.ops.Wait()
}

// offers checks the names that Spotify shows.
func (f *spotifyJobFixture) offers(what string, names ...string) {
	f.t.Helper()
	f.settle()
	got := []string{}
	for _, w := range f.job.receivers.(*offeredSet).set {
		got = append(got, w.Name)
	}
	if !slices.Equal(got, names) {
		f.t.Errorf("%s: offered %q, want %q", what, got, names)
	}
}

func (f *spotifyJobFixture) show(kind string, id pgtype.UUID, visible bool) {
	f.t.Helper()
	checkAnswer(f.t, f.send("PUT", visibilityPath(kind, id), fmt.Sprintf(`{"visible":%t}`, visible), f.admin), 200, "")
}

// receiverOf returns the receiver of a visible speaker or room.
func (f *spotifyJobFixture) receiverOf(target pgtype.UUID) uuid.UUID {
	f.t.Helper()
	rows, err := f.app.queries.ListSpotifyTargets(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, r := range rows {
		if r.TargetID == target {
			return store.UUIDOf(r.ID)
		}
	}
	f.t.Fatalf("%s is not visible", target)
	return uuid.Nil
}

// told returns what the service was told since the last call, without the sets.
func (f *spotifyJobFixture) told() []string {
	calls := f.service.Calls()
	out := []string{}
	for _, c := range calls[f.seen:] {
		switch {
		case c.Request == "PutReceivers":
		case c.Command.Volume != nil:
			out = append(out, fmt.Sprintf("volume %d", *c.Command.Volume))
		case c.Request == "Command":
			out = append(out, string(c.Command.Name))
		default:
			out = append(out, c.Request)
		}
	}
	f.seen = len(calls)
	return out
}

func (f *spotifyJobFixture) wantTold(what string, want ...string) {
	f.t.Helper()
	f.settle()
	if got := f.told(); !slices.Equal(got, append([]string{}, want...)) {
		f.t.Errorf("%s: the service was told %q, want %q", what, got, want)
	}
}

// onlySession returns the one session that runs, "" without one.
func (f *spotifyJobFixture) onlySession() string {
	f.t.Helper()
	l := f.sessionList(f.admin)
	if len(l) > 1 {
		f.t.Fatalf("%d sessions", len(l))
	}
	if len(l) == 0 {
		return ""
	}
	id, _ := l[0].(map[string]any)["id"].(string)
	return id
}

// later moves the clock; the speakers stay online.
func (f *spotifyJobFixture) later(d time.Duration, speakers ...pgtype.UUID) {
	f.clock.Advance(d)
	for _, id := range speakers {
		f.online(id)
	}
}

// playTo plays to a receiver in Spotify and returns the session.
func (f *spotifyJobFixture) playTo(receiver uuid.UUID) string {
	f.t.Helper()
	f.service.Play(receiver)
	f.settle()
	id := f.onlySession()
	if id == "" {
		f.t.Fatal("no session started")
	}
	return id
}

// Verifies: FR-AUDIO-004 (only visible, free and online targets are offered),
// FR-PLAY-005 (a speaker and its room hide each other)
func TestSpotifyJobOffersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyJobFixture(t)
	patio := f.rdb.room("Patio")
	deck, den := f.speaker("Deck", patio), f.speaker("Den", pgtype.UUID{})
	f.speaker("Lamp", patio)
	f.offers("nothing visible")
	f.show("speaker", deck, true)
	f.show("speaker", den, true)
	f.show("room", patio, true)
	f.offers("all free", "Deck", "Den", "Patio")

	file := decodeStarted(t, f.start("speaker", deck, f.admin))
	f.offers("a speaker plays another source", "Den")
	decodeStop(t, f.stop(file.ID, "", f.admin))
	f.offers("free again", "Deck", "Den", "Patio")

	room := f.playTo(f.receiverOf(patio))
	f.offers("Spotify plays in the room", "Patio", "Den")
	decodeStop(t, f.stop(room, "", f.admin))
	f.offers("the room was stopped", "Deck", "Den", "Patio")
	speaker := f.playTo(f.receiverOf(deck))
	f.offers("Spotify plays on the speaker", "Deck", "Den")
	decodeStop(t, f.stop(speaker, "", f.admin))

	f.app.liveness.Forget(store.UUIDOf(den))
	f.app.liveness.Forget(store.UUIDOf(deck))
	f.offers("two speakers offline, the room has another", "Patio")
	f.online(den)
	f.rdb.exec(`UPDATE speakers SET name = 'Office' WHERE id = $1`, den)
	f.offers("one back, with a new name", "Office", "Patio")
	f.show("room", patio, false)
	f.offers("the room hidden", "Office")
}

// Verifies: FR-AUDIO-004, FR-PLAY-009 (play, pause for the limit, stop and play
// again on a visible room), D-207 (the reason)
func TestSpotifyJobFollowsPlayAndPauseWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyJobFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.show("room", patio, true)
	f.settle()
	r := f.receiverOf(patio)
	const limit = time.Minute
	f.x.pauseLimit = limit

	id := f.playTo(r)
	if s := f.read(id, f.bert); s.StartedBy != nil || s.Source.Kind != "spotify" || s.SourceStatus != "connected" || s.SourceDeadlineAt != nil {
		t.Errorf("session = %+v", s)
	}
	paused := f.clock.Now()
	for range 2 { // the second time the limit has not moved
		f.service.Pause(r)
		f.settle()
		if s := f.read(id, f.bert); s.SourceStatus != "paused" || s.SourceDeadlineAt == nil || !s.SourceDeadlineAt.Equal(paused.Add(limit)) {
			t.Errorf("paused at %s: %s until %v", paused, s.SourceStatus, s.SourceDeadlineAt)
		}
		f.later(limit-time.Second, deck)
	}
	f.service.Play(r)
	f.settle()
	if s := f.read(id, f.bert); s.SourceStatus != "connected" || s.SourceDeadlineAt != nil {
		t.Errorf("played again: %s until %v", s.SourceStatus, s.SourceDeadlineAt)
	}
	f.later(2*limit, deck)
	f.deadlines.Pass(t.Context(), f.clock.Now, discard())
	f.settle()

	// Paused too long. The node refuses the end first, so its reason can be read.
	f.service.Pause(r)
	f.settle()
	f.told()
	f.later(limit, deck)
	f.nodes[deck].failStop(refuse(500, "cleanup_failed"))
	f.deadlines.Pass(t.Context(), f.clock.Now, discard())
	if got := readJSON(t, f.sessionGet(id, f.admin)); got["lifecycle"] != "stopping" || got["endReason"] != "wait_expired" {
		t.Errorf("after the limit: %v %v", got["lifecycle"], got["endReason"])
	}
	f.wantTold("paused too long", "deactivate", "Forget")
	f.offers("while the speaker stops", "Patio")
	f.later(spotifyFreeing, deck)
	f.offers("a speaker that does not stop")
	f.nodes[deck].failStop(nil)
	decodeStop(t, f.stop(id, "", f.bert))
	f.offers("free", "Patio")

	id = f.playTo(r)
	decodeStop(t, f.stop(id, "", f.bert))
	f.wantTold("stopped in motif", "volume 100", "deactivate", "Forget")
	if got := f.onlySession(); got != "" {
		t.Errorf("session %s after the stop", got)
	}
	f.playTo(r)
}

// Verifies: FR-AUDIO-004 (Spotify's slider is the speaker's volume or the
// room's master volume, both ways), FR-AUDIO-009, FR-AUDIO-010
func TestSpotifyJobVolumeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyJobFixture(t)
	patio := f.rdb.room("Patio")
	deck, den := f.speaker("Deck", patio), f.speaker("Den", pgtype.UUID{})
	f.volumeNodes(deck, den)
	f.show("speaker", den, true)
	f.show("room", patio, true)
	f.settle()
	for _, tc := range []struct {
		name   string
		target pgtype.UUID
		member pgtype.UUID
		start  int
		// level is what the slider stands for.
		level func(s sessionJSON) int
		set   func(id string, volume int)
	}{
		{"speaker", den, den, 40, func(s sessionJSON) int { return s.Members[0].IndividualVolume },
			func(_ string, v int) { checkAnswer(t, f.speakerVolume(den, v, f.admin), 200, "") }},
		{"room", patio, deck, 100, func(s sessionJSON) int { return *s.MasterVolume },
			func(id string, v int) { checkAnswer(t, f.master(id, f.incarnation(id), v, f.admin), 200, "") }},
	} {
		r := f.receiverOf(tc.target)
		f.service.SetVolume(r, 80) // before the start
		id := f.playTo(r)
		want := func(what string, level int, told ...string) {
			t.Helper()
			f.wantTold(tc.name+", "+what, told...)
			if got := tc.level(f.read(id, f.admin)); got != level {
				t.Errorf("%s, %s: level %d, want %d", tc.name, what, got, level)
			}
		}
		want("start", tc.start, fmt.Sprintf("volume %d", tc.start))
		f.media.takeCalls()
		f.service.SetVolume(r, 60)
		want("Spotify's slider", 60)
		if c := f.media.takeCalls(); !slices.ContainsFunc(c, func(c string) bool { return strings.HasPrefix(c, "volume "+id+" "+tc.member.String()) }) {
			t.Errorf("%s: the speaker's volume was not set: %v", tc.name, c)
		}
		before := f.incarnation(id)
		f.service.SetVolume(r, 60)
		want("the same again", 60)
		if after := f.incarnation(id); after != before {
			t.Errorf("%s: the same level raised the incarnation", tc.name)
		}
		tc.set(id, 20)
		tc.set(id, 30)
		want("motif's slider", 30, "volume 30")
		decodeStop(t, f.stop(id, "", f.admin))
		// A late report of a session that ended changes nothing.
		if err := f.x.SetVolume(t.Context(), uuid.MustParse(id), f.job.states[r].target, 5); err != nil {
			t.Error(err)
		}
		f.wantTold(tc.name+", stopped", "deactivate", "Forget")
	}
}

// Verifies: FR-AUDIO-004 (a restart of the service keeps a session; hiding or
// deleting its target and deleting the key end it and remove the sign-in)
func TestSpotifyJobServiceRestartAndRemovalWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyJobFixture(t)
	patio := f.rdb.room("Patio")
	den, deck := f.speaker("Den", pgtype.UUID{}), f.speaker("Deck", patio)
	f.show("speaker", den, true)
	f.show("room", patio, true)
	f.settle()
	r := f.receiverOf(den)
	id := f.playTo(r)
	away := func() {
		f.service.Stop()
		waitFor(t, "a lost service", func() bool { return !f.svc.Watcher.Latest().Available })
		f.pass()
	}
	back := func() {
		f.service.Start()
		waitFor(t, "the service", func() bool { return f.svc.Watcher.Latest().Available })
	}
	away()
	f.later(spotifyReturnLimit-time.Second, den, deck)
	f.pass()
	back()
	f.settle() // its receivers are there again and idle
	if got := f.playTo(r); got != id {
		t.Errorf("after the restart: session %s, want %s", got, id)
	}
	away()
	f.later(spotifyReturnLimit, den, deck)
	f.pass()
	f.waitGone(id)
	back()
	f.told()
	f.wantTold("the service came too late", "Forget")
	signedIn := func(what string, receiver uuid.UUID, want bool) {
		t.Helper()
		if got := f.service.SignedIn(receiver); got != want {
			t.Errorf("%s: signed in = %t, want %t", what, got, want)
		}
	}

	id = f.playTo(r)
	f.show("speaker", den, false)
	f.wantTold("hidden while it plays", "volume 40")
	signedIn("hidden while it plays", r, false)
	f.waitGone(id)
	f.offers("hidden", "Patio")

	room := f.receiverOf(patio)
	id = f.playTo(room)
	checkAnswer(t, f.send("DELETE", "/spotify/key", "", f.admin), 204, "")
	f.wantTold("the key deleted", "volume 100", "DeleteKey", "Forget")
	f.waitGone(id)
	checkAnswer(t, f.send("PUT", "/spotify/key", `{"key":"`+spotifyTestKey+`","acceptTerms":true}`, f.admin), 200, "")
	f.offers("a new key", "Patio")
	f.told()

	// A listener who has chosen the room and not played yet.
	f.service.SignIn(room)
	file := decodeStarted(t, f.start("speaker", deck, f.admin))
	f.offers("its speaker plays a file")
	signedIn("busy", room, true)
	decodeStop(t, f.stop(file.ID, "", f.admin))
	f.offers("free again", "Patio")
	signedIn("free again", room, true)

	// Nothing but the database remembers the room when the service is back.
	away()
	checkAnswer(t, f.plain("DELETE", "/rooms/"+patio.String(), "", f.admin), 200, "")
	f.pass()
	f.end()
	f.begin()
	f.pass()
	signedIn("deleted while the service is away", room, true)
	back()
	// No receivers are wanted and none run, so offers cannot tell when the service has been told so.
	waitFor(t, "the sign-in of the deleted room to go", func() bool { return !f.service.SignedIn(room) })
	f.offers("deleted")
	f.wantTold("deleted while the service was away")
}

// Verifies: FR-AUDIO-004 (the running job acts on every kind of change by
// itself: a visibility, a change event, a snapshot and an end)
func TestSpotifyJobRunsByItselfWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyJobFixture(t)
	den := f.speaker("Den", pgtype.UUID{})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan struct{})
	go func() { defer close(done); f.job.Run(ctx) }()
	offered := func(what string, want bool) {
		t.Helper()
		waitFor(t, what, func() bool { return (len(f.service.Snapshot().Receivers) == 1) == want })
	}
	f.show("speaker", den, true)
	offered("a shown speaker", true)
	r := f.receiverOf(den)
	f.app.liveness.Forget(store.UUIDOf(den))
	f.app.publish(t.Context(), events.Changed(events.ResourceSpeaker, store.UUIDOf(den)), events.Administrators())
	offered("an offline speaker", false)
	f.online(den)
	f.app.publish(t.Context(), events.Changed(events.ResourceSpeaker, store.UUIDOf(den)), events.Administrators())
	offered("an online speaker", true)
	f.service.Play(r)
	waitFor(t, "a session", func() bool { return f.onlySession() != "" })
	id := f.onlySession()
	waitFor(t, "an active session", func() bool { return f.state(id).lifecycle == "active" })
	decodeStop(t, f.stop(id, "", f.admin))
	waitFor(t, "the listener let go", func() bool {
		s, ok := f.service.Snapshot().Receiver(r)
		return ok && !s.Active && !s.LoggedIn
	})
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not stop")
	}
}
