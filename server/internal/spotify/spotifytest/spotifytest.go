// Package spotifytest is a fake of the Spotify service (ADR 0168) for tests:
// the real protocol on a temporary socket, with receivers that a test plays the
// listener of. It needs no Soloist and makes no sound.
package spotifytest

import (
	"context"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// Call is one request the service got. Request is "PutReceivers", "PutKey",
// "DeleteKey", "Command" or "Forget"; the other fields are what belongs to it.
type Call struct {
	Request   string
	Receivers []spotify.WantedReceiver
	Keep      []uuid.UUID
	Key       spotify.Key
	Receiver  uuid.UUID
	Command   spotify.Command
}

// Service is the fake. It starts without a key. Its methods fail the test when
// they name a receiver that the server did not ask for.
type Service struct {
	t    testing.TB
	dir  string
	feed *spotify.Publisher

	mu        sync.Mutex
	server    *http.Server // nil while stopped
	served    chan struct{}
	soloist   spotify.Soloist
	receivers []spotify.Receiver
	signedIn  map[uuid.UUID]bool // while a receiver is wanted or kept
	names     map[uuid.UUID]string
	covers    map[uuid.UUID]spotify.Cover
	calls     []Call
}

// New starts a fake service, which stops with the test.
func New(t testing.TB) *Service {
	t.Helper()
	// Not t.TempDir: its path is too long for a socket (TI-045).
	dir, err := os.MkdirTemp("", "sp")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{
		t:        t,
		dir:      dir,
		soloist:  spotify.Soloist{State: spotify.SoloistNone},
		signedIn: map[uuid.UUID]bool{},
		names:    map[uuid.UUID]string{},
		covers:   map[uuid.UUID]spotify.Cover{},
	}
	s.feed = spotify.NewPublisher(spotify.Snapshot{Soloist: s.soloist})
	t.Cleanup(func() {
		s.Stop()
		_ = os.RemoveAll(dir)
	})
	s.Start()
	return s
}

// SocketPath is the socket for spotify.ClientFor.
func (s *Service) SocketPath() string { return filepath.Join(s.dir, spotify.SocketName) }

// Stop ends the service and every connection, as a crash would. The key, the
// sign-ins and the covers stay; the receivers are gone until the server asks
// for them again.
func (s *Service) Stop() {
	s.mu.Lock()
	server, served := s.server, s.served
	s.server = nil
	s.mu.Unlock()
	if server == nil {
		return
	}
	_ = server.Close()
	<-served
	// Only now, so that no client sees the receivers go before the connection.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.receivers = nil
	s.publish()
}

// Start starts the service again after Stop.
func (s *Service) Start() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		return
	}
	l, err := net.Listen("unix", s.SocketPath())
	if err != nil {
		s.t.Fatal(err)
	}
	server := &http.Server{
		Handler:           spotify.NewHandler(&requests{s}, slog.New(slog.DiscardHandler)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = server.Serve(l) // ends with Stop
	}()
	s.server, s.served = server, served
}

// Ready gives the service a key and an installed build, as after PutKey.
func (s *Service) Ready() {
	s.SetSoloist(spotify.Soloist{
		KeySet:    true,
		State:     spotify.SoloistReady,
		Version:   "2.1.1",
		ExpiresAt: time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second),
	})
}

// SetSoloist sets the state of the receiver software. Receivers run only while
// it is ready.
func (s *Service) SetSoloist(state spotify.Soloist) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setSoloist(state)
	s.publish()
}

func (s *Service) setSoloist(state spotify.Soloist) {
	s.soloist = state
	for i, r := range s.receivers {
		if running := state.State == spotify.SoloistReady; running != r.Running {
			s.receivers[i] = s.fresh(r.ID)
		}
	}
}

// SignIn is a listener choosing the receiver in a Spotify app.
func (s *Service) SignIn(receiver uuid.UUID) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) {
		s.signedIn[receiver] = true
		r.LoggedIn, r.Active = true, true
	})
}

// Play is the listener playing; it signs in when needed.
func (s *Service) Play(receiver uuid.UUID) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) {
		s.signedIn[receiver] = true
		r.LoggedIn, r.Active, r.Status = true, true, spotify.StatusPlaying
	})
}

// Pause is the listener pausing.
func (s *Service) Pause(receiver uuid.UUID) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) { r.Status = spotify.StatusPaused })
}

// SetTrack changes what the receiver plays.
func (s *Service) SetTrack(receiver uuid.UUID, track spotify.Track) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) { r.Track = &track })
}

// SetControls changes what the receiver takes.
func (s *Service) SetControls(receiver uuid.UUID, controls spotify.Controls) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) { r.Controls = controls })
}

// SetVolume is the listener moving the volume slider.
func (s *Service) SetVolume(receiver uuid.UUID, volume int) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) { r.Volume = &volume })
}

// AddCover stores a picture and returns its ID for a track.
func (s *Service) AddCover(data []byte) uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := uuid.New()
	s.covers[id] = spotify.Cover{Data: data}
	return id
}

// Crash ends one receiver until Restart.
func (s *Service) Crash(receiver uuid.UUID) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) {
		*r = s.fresh(receiver)
		r.Running = false
	})
}

// Restart starts a receiver again; it is idle and keeps its sign-in.
func (s *Service) Restart(receiver uuid.UUID) {
	s.t.Helper()
	s.change(receiver, func(r *spotify.Receiver) { *r = s.fresh(receiver) })
}

// Snapshot is what the service reports now.
func (s *Service) Snapshot() spotify.Snapshot {
	snap, _ := s.feed.Snapshot()
	return snap
}

// SignedIn reports whether the service holds a sign-in for the receiver, also
// one that does not run.
func (s *Service) SignedIn(receiver uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signedIn[receiver]
}

// Calls returns every request so far, oldest first.
func (s *Service) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func (s *Service) change(receiver uuid.UUID, edit func(*spotify.Receiver)) {
	s.t.Helper()
	if !s.edit(receiver, edit) {
		s.t.Errorf("spotifytest: the server asked for no receiver %s", receiver)
	}
}

func (s *Service) edit(receiver uuid.UUID, edit func(*spotify.Receiver)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.receivers, func(r spotify.Receiver) bool { return r.ID == receiver })
	if i < 0 {
		return false
	}
	edit(&s.receivers[i])
	s.publish()
	return true
}

// fresh is a receiver just after its start. s.mu is held.
func (s *Service) fresh(receiver uuid.UUID) spotify.Receiver {
	return spotify.Receiver{
		ID:       receiver,
		Running:  s.soloist.State == spotify.SoloistReady,
		LoggedIn: s.signedIn[receiver],
		Status:   spotify.StatusIdle,
	}
}

// publish reports the state. s.mu is held.
func (s *Service) publish() {
	s.feed.Publish(spotify.Snapshot{Soloist: s.soloist, Receivers: slices.Clone(s.receivers)})
}

func (s *Service) record(c Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c)
}

// requests is the side of the fake that the protocol's handler calls.
type requests struct{ s *Service }

func (q *requests) Snapshot() (spotify.Snapshot, <-chan struct{}) { return q.s.feed.Snapshot() }

func (q *requests) PutReceivers(_ context.Context, set []spotify.WantedReceiver, keep []uuid.UUID) error {
	s := q.s
	s.record(Call{Request: "PutReceivers", Receivers: set, Keep: keep})
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]spotify.Receiver, 0, len(set))
	for _, w := range set {
		i := slices.IndexFunc(s.receivers, func(r spotify.Receiver) bool { return r.ID == w.ID })
		if i >= 0 && s.names[w.ID] == w.Name { // a new name restarts it
			next = append(next, s.receivers[i])
		} else {
			next = append(next, s.fresh(w.ID))
		}
		s.names[w.ID] = w.Name
	}
	s.receivers = next
	maps.DeleteFunc(s.signedIn, func(id uuid.UUID, _ bool) bool {
		return !slices.Contains(keep, id) && !slices.ContainsFunc(next, func(r spotify.Receiver) bool { return r.ID == id })
	})
	s.publish()
	return nil
}

func (q *requests) PutKey(_ context.Context, key spotify.Key) error {
	q.s.record(Call{Request: "PutKey", Key: key})
	q.s.Ready()
	return nil
}

func (q *requests) DeleteKey(context.Context) error {
	s := q.s
	s.record(Call{Request: "DeleteKey"})
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.signedIn)
	s.soloist = spotify.Soloist{State: spotify.SoloistNone}
	for i, r := range s.receivers {
		s.receivers[i] = s.fresh(r.ID)
	}
	s.publish()
	return nil
}

func (q *requests) Command(_ context.Context, receiver uuid.UUID, cmd spotify.Command) error {
	q.s.record(Call{Request: "Command", Receiver: receiver, Command: cmd})
	return known(q.s.edit(receiver, func(r *spotify.Receiver) {
		switch cmd.Name {
		case spotify.CommandPlay:
			r.Status = spotify.StatusPlaying
		case spotify.CommandPause:
			r.Status = spotify.StatusPaused
		case spotify.CommandNext:
			r.Track = &spotify.Track{Title: "Next song"}
		case spotify.CommandPrevious:
			r.Track = &spotify.Track{Title: "Previous song"}
		case spotify.CommandDeactivate:
			r.Active, r.Status, r.Track, r.Controls = false, spotify.StatusIdle, nil, spotify.Controls{}
		case spotify.CommandSetVolume:
			r.Volume = cmd.Volume
		}
	}))
}

func (q *requests) Forget(_ context.Context, receiver uuid.UUID) error {
	q.s.record(Call{Request: "Forget", Receiver: receiver})
	return known(q.s.edit(receiver, func(r *spotify.Receiver) {
		delete(q.s.signedIn, receiver)
		*r = q.s.fresh(receiver)
	}))
}

func (q *requests) Cover(_ context.Context, id uuid.UUID) (spotify.Cover, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()
	c, ok := q.s.covers[id]
	return c, known(ok)
}

func known(ok bool) error {
	if !ok {
		return spotify.ErrNotFound
	}
	return nil
}
