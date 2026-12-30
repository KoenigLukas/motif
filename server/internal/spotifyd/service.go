// Package spotifyd is the Spotify service (ADR 0168), the program behind
// cmd/motif-spotify: for each receiver the server asks for it runs one
// PipeWire, one WirePlumber and one Spotify Soloist, follows Soloist's
// WebSocket and reports what happens in the protocol of the package spotify.
//
// Files, all readable for the service's user only:
//
//	<RunDir>/service.sock          the protocol's socket
//	<RunDir>/<receiver>.pcm        the sound of a receiver, a pipe
//	<RunDir>/<receiver>/           PipeWire's configuration and sockets
//	<DataDir>/api-key              the owner's Spotify key
//	<DataDir>/soloist/             the downloaded builds (Downloader)
//	<DataDir>/receivers/<receiver>/{data,cache}
//	                               Soloist's folders, the sign-in among them
//
// A receiver that is no longer wanted loses its files in RunDir. Those in DataDir
// stay while the server names it as kept: a speaker that is busy or offline.
package spotifyd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Config is what a Service needs.
type Config struct {
	// RunDir is the folder shared with the server, DataDir the service's own.
	// Both are absolute.
	RunDir, DataDir string
	// PipeWire and WirePlumber are the programs; PipeWireConfig is the file
	// deploy/spotify/pipewire.conf.in.
	PipeWire, WirePlumber, PipeWireConfig string
	Binary                                Binary
	// CoverTransport fetches the covers; nil is http.DefaultTransport.
	CoverTransport http.RoundTripper
	// Logger may be nil (no log).
	Logger *slog.Logger

	// Tests replace the clock and what removes a folder.
	clk    clock.Clock
	remove func(path string) error
}

// quietTime is how long nobody has to use a receiver before a new build stops
// it. A change of account or a reconnect leaves it unused for some seconds
// while its session goes on (httpapi, spotifyInactiveGrace).
const quietTime = time.Minute

// usage tells whether something is used, or for how long it has not been.
type usage struct {
	busy bool
	// since is the end of the last use, zero before the first.
	since time.Time
}

func (u *usage) note(busy bool, now time.Time) {
	if u.busy && !busy {
		u.since = now
	}
	u.busy = busy
}

// quietIn is the shortest time until quietTime has passed without a use; zero
// or less when it has.
func (u usage) quietIn(now time.Time) time.Duration {
	if u.busy {
		return quietTime
	}
	return u.since.Add(quietTime).Sub(now)
}

// Service implements spotify.Service.
type Service struct {
	*spotify.Publisher
	cfg            Config
	log            *slog.Logger
	clk            clock.Clock
	pipeWireConfig string
	loader         *Downloader // nil with another Binary
	keyFile        keyFile
	covers         *http.Client

	// ops is held by everything that starts or stops receivers, one at a time.
	ops    sync.Mutex
	closed bool

	mu        sync.Mutex
	key       spotify.Key
	receivers []*receiver // in the server's order
	// expired is a build that Soloist itself calls expired. A Downloader keeps
	// that itself.
	expired Build
	last    spotify.Snapshot
}

var _ spotify.Service = (*Service)(nil)

// New returns a service without receivers, with the key a former run stored.
func New(cfg Config) (*Service, error) {
	log := logging.OrDiscard(cfg.Logger)
	// The path of the pipe stands in quotes in PipeWire's configuration.
	if !filepath.IsAbs(cfg.RunDir) || !filepath.IsAbs(cfg.DataDir) || strings.ContainsAny(cfg.RunDir, "\"\\\n") {
		return nil, errors.New("the folders must be absolute paths without quotes")
	}
	conf, err := os.ReadFile(cfg.PipeWireConfig)
	if err != nil {
		return nil, err
	}
	s := &Service{
		cfg: cfg, log: log, clk: cfg.clk, pipeWireConfig: string(conf),
		keyFile: keyFile(filepath.Join(cfg.DataDir, "api-key")),
		covers:  coverClient(cfg.CoverTransport),
	}
	if s.clk == nil {
		s.clk = clock.Real{}
	}
	if s.cfg.remove == nil {
		s.cfg.remove = os.RemoveAll
	}
	if err := os.MkdirAll(s.receiversDir(), 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil { // #nosec G302 -- a folder.
		return nil, err
	}
	if s.key, err = s.keyFile.read(); err != nil {
		return nil, fmt.Errorf("read the key: %w", err)
	}
	s.loader, _ = cfg.Binary.(*Downloader)
	s.loader.setKey(s.key != "")
	s.last = s.snapshot()
	s.Publisher = spotify.NewPublisher(s.last)
	return s, nil
}

func (s *Service) receiversDir() string { return filepath.Join(s.cfg.DataDir, "receivers") }

// Serve answers the server on ln until ctx ends, and then stops every
// receiver. A Service serves once.
func (s *Service) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	srv := &http.Server{
		Handler:           spotify.NewHandler(s, s.log),
		BaseContext:       func(net.Listener) context.Context { return ctx }, // ends the event streams
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	var tasks sync.WaitGroup
	tasks.Go(func() { supervise.Loop(ctx, s.log, "spotify build", s.followBinary) })
	if s.loader != nil {
		tasks.Go(func() { supervise.Loop(ctx, s.log, "soloist download", s.loader.run) })
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	var err error
	select {
	case err = <-served:
	case <-ctx.Done():
	}
	cancel()
	tasks.Wait()
	s.close()
	stopCtx, stopped := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer stopped()
	if srv.Shutdown(stopCtx) != nil {
		_ = srv.Close()
	}
	return err
}

func (s *Service) close() {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.closed = true
	halt(s.list())
}

// followBinary gives the receivers the current build when it changes. A Soloist
// whose build has just expired goes on until it ends by itself.
func (s *Service) followBinary(ctx context.Context) {
	for {
		s.ops.Lock()
		_, build, changed := s.cfg.Binary.Current()
		wait := s.takeBuild(build)
		s.ops.Unlock()
		var again <-chan time.Time
		if wait > 0 {
			again = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-again:
		}
	}
}

// takeBuild restarts the receivers that run another build than next and starts
// those that do not run. A receiver that is used goes on until it was quiet, or
// until its build is about to end: the Downloader looked at them a moment ago,
// and someone may have connected since. takeBuild returns when to come back for
// those, zero for never. The caller holds ops.
func (s *Service) takeBuild(next Build) time.Duration {
	var stopping []*receiver
	var again time.Duration
	s.mu.Lock()
	now := s.clk.Now()
	for _, r := range s.receivers {
		if r.build.equal(next) {
			continue
		}
		ends := !r.build.ExpiresAt.IsZero() && r.build.ExpiresAt.Sub(now) <= latestSwitch
		if wait := r.usage.quietIn(now); wait <= 0 || ends {
			stopping = append(stopping, r)
		} else if again == 0 || wait < again {
			again = wait
		}
	}
	s.mu.Unlock()
	halt(stopping)
	s.startAll()
	s.update(func() {})
	return again
}

// update changes state under mu and publishes the new snapshot.
func (s *Service) update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
	s.noteUsage()
	if snap := s.snapshot(); !reflect.DeepEqual(snap, s.last) {
		s.last = snap
		s.Publish(snap)
	}
}

// noteUsage notes which receivers are used and tells the downloader. The caller
// holds mu. A receiver is used as long as a Spotify app has it chosen, whatever
// it plays: the server's session goes on through a pause and through idle.
func (s *Service) noteUsage() {
	now := s.clk.Now()
	used := false
	var running []string
	for _, r := range s.receivers {
		r.usage.note(r.live.Active || r.live.Status == spotify.StatusPlaying || r.live.Status == spotify.StatusBuffering, now)
		used = used || r.usage.busy
		if r.live.Running {
			running = append(running, r.build.Path)
		}
	}
	s.loader.observe(used, running)
}

// snapshot describes the current state. The caller holds mu. It shares no
// memory that changes: a track or a volume is replaced, never written.
func (s *Service) snapshot() spotify.Snapshot {
	state, build, _ := s.cfg.Binary.Current()
	if state == spotify.SoloistReady && s.isExpired(build) {
		state = spotify.SoloistExpired
	}
	snap := spotify.Snapshot{
		Soloist:   spotify.Soloist{KeySet: s.key != "", State: state, Version: build.Version, ExpiresAt: build.ExpiresAt},
		Receivers: make([]spotify.Receiver, 0, len(s.receivers)),
	}
	for _, r := range s.receivers {
		snap.Receivers = append(snap.Receivers, r.live)
	}
	return snap
}

// isExpired reports a build that must not start. The caller holds mu.
func (s *Service) isExpired(b Build) bool {
	return b.equal(s.expired) || !b.ExpiresAt.IsZero() && !s.clk.Now().Before(b.ExpiresAt)
}

func (s *Service) markExpired(b Build) {
	s.update(func() {
		if s.loader != nil {
			s.loader.reportEnded(b)
		} else {
			s.expired = b
		}
	})
}

// runnable returns what a receiver needs to run, or false.
func (s *Service) runnable() (Build, spotify.Key, bool) {
	state, build, _ := s.cfg.Binary.Current()
	s.mu.Lock()
	defer s.mu.Unlock()
	return build, s.key, s.key != "" && state == spotify.SoloistReady && !s.isExpired(build)
}

func (s *Service) list() []*receiver {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.receivers)
}

func (s *Service) find(id uuid.UUID) *receiver {
	rs := s.list()
	if i := slices.IndexFunc(rs, func(r *receiver) bool { return r.id == id }); i >= 0 {
		return rs[i]
	}
	return nil
}

// startAll starts every receiver that does not run and can. The caller holds
// ops.
func (s *Service) startAll() {
	if _, _, ok := s.runnable(); !ok || s.closed {
		return
	}
	for _, r := range s.list() {
		r.start()
	}
}

// PutReceivers implements spotify.Service. It goes on when the client has
// given up, like the other changes: the client then asks again. It asks again
// after a failed removal too.
func (s *Service) PutReceivers(_ context.Context, set []spotify.WantedReceiver, keep []uuid.UUID) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	next := make([]*receiver, 0, len(set))
	names := make(map[*receiver]string, len(set))
	var stopping []*receiver
	for _, w := range set {
		r := s.find(w.ID)
		if r == nil {
			r = &receiver{s: s, id: w.ID, name: w.Name, live: idle(w.ID), log: s.log.With("receiver", w.ID.String())}
		} else if r.name != w.Name { // written under ops only
			stopping = append(stopping, r)
		}
		next = append(next, r)
		names[r] = w.Name
	}
	for _, r := range s.list() {
		if !slices.Contains(next, r) {
			stopping = append(stopping, r)
		}
	}
	halt(stopping)
	s.update(func() {
		s.receivers = next
		for r, name := range names {
			r.name = name
		}
	})
	err := s.removeStale(keep)
	s.startAll()
	return err
}

// removeStale removes the runtime files of the receivers that are not wanted and
// the sign-in and cache of those that are not kept either, also those of a former
// run. Files with other names stay. The caller holds ops and has stopped the
// receivers.
func (s *Service) removeStale(keep []uuid.UUID) error {
	var errs []error
	remove := func(dir, suffix string, keep []uuid.UUID) {
		entries, err := os.ReadDir(dir)
		errs = append(errs, err)
		for _, e := range entries {
			name := strings.TrimSuffix(e.Name(), suffix)
			id, err := uuid.Parse(name)
			// Parse also takes forms that no receiver's files have.
			if err == nil && id.String() == name && s.find(id) == nil && !slices.Contains(keep, id) {
				errs = append(errs, s.cfg.remove(filepath.Join(dir, e.Name())))
			}
		}
	}
	remove(s.cfg.RunDir, ".pcm", nil)
	remove(s.receiversDir(), "", keep)
	return errors.Join(errs...)
}

// PutKey implements spotify.Service. Another key restarts the receivers; their
// sign-ins stay.
func (s *Service) PutKey(_ context.Context, key spotify.Key) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	if s.key != key { // written under ops only
		if err := s.keyFile.write(key); err != nil {
			s.log.Error("spotify key not stored", "error", err)
			return err
		}
		halt(s.list())
	}
	s.update(func() {
		s.key = key
		s.loader.setKey(true)
	})
	s.startAll()
	return nil
}

// DeleteKey implements spotify.Service.
func (s *Service) DeleteKey(context.Context) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	halt(s.list())
	if err := s.keyFile.remove(); err != nil {
		return err
	}
	s.update(func() {
		s.key = ""
		s.loader.setKey(false)
		for _, r := range s.receivers {
			r.volume = nil
		}
	})
	return errors.Join(os.RemoveAll(s.receiversDir()), os.MkdirAll(s.receiversDir(), 0o700))
}

// Command implements spotify.Service.
func (s *Service) Command(_ context.Context, id uuid.UUID, cmd spotify.Command) error {
	r := s.find(id)
	if r == nil {
		return spotify.ErrNotFound
	}
	s.mu.Lock()
	conn := r.conn
	s.mu.Unlock()
	if conn == nil {
		return errNotConnected
	}
	return conn.command(cmd)
}

// Forget implements spotify.Service. It works for a receiver that is not
// wanted now too, whose sign-in is still there.
func (s *Service) Forget(_ context.Context, id uuid.UUID) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	home := filepath.Join(s.receiversDir(), id.String())
	r := s.find(id)
	if r == nil {
		if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
			return spotify.ErrNotFound
		}
		return os.RemoveAll(home)
	}
	halt([]*receiver{r})
	s.update(func() { r.volume = nil })
	err := os.RemoveAll(home)
	s.startAll()
	return err
}

// Cover implements spotify.Service.
func (s *Service) Cover(_ context.Context, id uuid.UUID) (spotify.Cover, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.receivers {
		if id != uuid.Nil && r.cover.id == id {
			return r.cover.cover, nil
		}
	}
	return spotify.Cover{}, spotify.ErrNotFound
}
