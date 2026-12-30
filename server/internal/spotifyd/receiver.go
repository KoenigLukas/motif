package spotifyd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

const (
	// sinkName is the PipeWire sink of deploy/spotify/pipewire.conf.in.
	sinkName = "motif"
	// cacheMB bounds Soloist's cache of one receiver; it takes no less.
	cacheMB = 100
	// expiredCode is Soloist's exit code once its build has expired.
	expiredCode = 10
	// startTimeout bounds the start of PipeWire and the key setup.
	startTimeout = 10 * time.Second
	// startPoll is how often PipeWire's socket is looked for.
	startPoll = 20 * time.Millisecond
)

// errExpired ends a receiver whose Soloist says that its build has expired.
var errExpired = errors.New("this build of soloist has expired")

// soloistError is a receiver's end through Soloist, not through PipeWire.
type soloistError struct{ error }

func (e soloistError) Unwrap() error { return e.error }

// receiver is one receiver the server asked for: a group of PipeWire,
// WirePlumber and Soloist (ADR 0168 point 2).
type receiver struct {
	s   *Service
	id  uuid.UUID
	log *slog.Logger

	// Guarded by Service.ops: the goroutine that keeps the group running. done
	// is nil before the first start and closed when it has ended.
	cancel context.CancelFunc
	done   chan struct{}

	// tasks are the goroutines of the running group.
	tasks sync.WaitGroup

	// Guarded by Service.mu.
	name string
	live spotify.Receiver
	conn *soloistConn // nil while not connected
	// build is the one the group runs or ran last.
	build Build
	usage usage
	// volume is the last one known. A restarted Soloist begins with it, not
	// with its own 40 %.
	volume *int
	cover  coverState
}

func (r *receiver) runtimeDir() string { return filepath.Join(r.s.cfg.RunDir, r.id.String()) }
func (r *receiver) pcm() string        { return filepath.Join(r.s.cfg.RunDir, spotify.PCMName(r.id)) }

// home holds the sign-in and the cache.
func (r *receiver) home() string    { return filepath.Join(r.s.receiversDir(), r.id.String()) }
func (r *receiver) dataDir() string { return filepath.Join(r.home(), "data") }

// start keeps the group running until halt, or until there is no key or build
// for it. The caller holds Service.ops.
func (r *receiver) start() {
	if r.done != nil {
		select {
		case <-r.done:
		default:
			return // runs
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	go func() {
		defer close(done)
		defer cancel()
		supervise.Loop(ctx, r.log, "spotify receiver", r.run)
	}()
}

// halt stops receivers together and waits for them. The caller holds
// Service.ops.
func halt(rs []*receiver) {
	for _, r := range rs {
		if r.done != nil {
			r.cancel()
		}
	}
	for _, r := range rs {
		if r.done != nil {
			<-r.done
		}
	}
}

// run starts the group again whenever it ends.
func (r *receiver) run(ctx context.Context) {
	backoff := supervise.MinBackoff
	for {
		build, key, ok := r.s.runnable()
		if !ok {
			r.s.update(func() {}) // the build may just have expired
			return
		}
		r.s.update(func() { r.build = build })
		start := r.s.clk.Now()
		err := r.runGroup(ctx, build, key)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errExpired) {
			r.log.Error("spotify receiver stopped", "error", err)
			r.s.markExpired(build)
			return
		}
		if fault := (soloistError{}); errors.As(err, &fault) {
			r.s.loader.reportFailure(build)
		}
		if r.s.clk.Now().Sub(start) >= supervise.MaxBackoff {
			backoff = supervise.MinBackoff
		}
		r.log.Warn("spotify receiver restarts", "error", err, "restart_in", backoff)
		if r.s.clk.Sleep(ctx, backoff) != nil {
			return
		}
		backoff = min(2*backoff, supervise.MaxBackoff)
	}
}

// runGroup runs the three processes until one of them ends or ctx does, and
// ends the others.
func (r *receiver) runGroup(ctx context.Context, build Build, key spotify.Key) error {
	dir := r.runtimeDir()
	if err := r.prepare(); err != nil {
		return err
	}
	if err := r.setupKey(ctx, build, key); err != nil {
		return soloistError{err}
	}
	ended := make(chan *process, 3)
	begin := func(name, path string, args ...string) (*process, error) {
		p := program{name: name, path: path, args: args, home: dir}
		if name == "soloist" {
			p.onLine = func(line string) { r.compareExpiry(build, line) }
		}
		return startProcess(p, key, r.log, ended)
	}
	var sound []*process
	defer func() { stop(sound...) }()
	pipewire, err := begin("pipewire", r.s.cfg.PipeWire, "-c", filepath.Join(dir, "pipewire.conf"))
	if err != nil {
		return err
	}
	sound = append(sound, pipewire)
	if err := r.awaitSocket(ctx, filepath.Join(dir, "pipewire-0"), ended); err != nil {
		return err
	}
	wireplumber, err := begin("wireplumber", r.s.cfg.WirePlumber, "-p", "motif")
	if err != nil {
		return err
	}
	sound = append(sound, wireplumber)
	soloist, err := begin("soloist", build.Path, r.soloistArgs()...)
	if err != nil {
		return soloistError{err}
	}
	// Soloist ends before its PipeWire does.
	defer stop(soloist)

	taskCtx, cancel := context.WithCancel(ctx)
	lost := make(chan error, 1)
	r.tasks.Go(func() {
		lost <- supervise.Recover(r.log, "spotify follow", func() error { return r.follow(taskCtx) })
	})
	defer func() {
		cancel()
		r.tasks.Wait()
		r.s.update(func() { r.reset(taskCtx) })
	}()
	r.log.Info("spotify receiver started", "soloist", build.Version)
	select {
	case p := <-ended:
		if p == soloist && p.exitCode() == expiredCode {
			return errExpired
		}
		if p == soloist {
			return soloistError{p.failure()}
		}
		return p.failure()
	case err := <-lost:
		return soloistError{err}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// expiryLine is what Soloist prints at its start (e2e/testdata/spotify).
var expiryLine = regexp.MustCompile(`client expires in (\d{1,5}) days`)

// compareExpiry warns when Soloist counts other days than motif, which takes
// buildLife from Spotify's documentation.
func (r *receiver) compareExpiry(build Build, line string) {
	m := expiryLine.FindStringSubmatch(line)
	if m == nil || build.ExpiresAt.IsZero() {
		return
	}
	days, _ := strconv.Atoi(m[1])
	if off := build.ExpiresAt.Sub(r.s.clk.Now()) - time.Duration(days)*24*time.Hour; off.Abs() > 48*time.Hour {
		r.log.Warn("soloist expires at another time than expected", "days", days, "expected", build.ExpiresAt)
	}
}

// reset is the state of a receiver whose processes do not run.
func (r *receiver) reset(ctx context.Context) {
	r.setTrack(ctx, nil)
	r.live = idle(r.id)
}

func idle(id uuid.UUID) spotify.Receiver {
	return spotify.Receiver{ID: id, Status: spotify.StatusIdle}
}

// soloistArgs are Soloist's arguments. With --volume-passthrough it sends its
// sound at full level and only reports its slider; motif sets the level where
// it is played. The key is never among them.
func (r *receiver) soloistArgs() []string {
	r.s.mu.Lock()
	name, volume := r.name, r.volume
	r.s.mu.Unlock()
	args := []string{
		"--device-name", name,
		"--data-dir", r.dataDir(),
		"--cache-dir", filepath.Join(r.home(), "cache"), "--cache-size", strconv.Itoa(cacheMB),
		"--audio-device", sinkName,
		"--ws", "127.0.0.1:0",
		"--volume-passthrough", "--volume-normalization", "auto",
		"--integrator-name", "motif",
	}
	if volume != nil {
		args = append(args, "--initial-volume", strconv.Itoa(*volume))
	}
	return args
}

// prepare makes the folders of the group, its PipeWire configuration and its
// pipe, and removes what a killed group left behind.
func (r *receiver) prepare() error {
	dir := r.runtimeDir()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(r.dataDir(), 0o700); err != nil {
		return err
	}
	for _, f := range []string{"ws.addr", "ws.port", "soloist.pid"} {
		if err := os.Remove(filepath.Join(r.dataDir(), f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	// PipeWire would make the pipe itself, but remove it again at its end. The
	// server keeps this one open over restarts.
	if fi, err := os.Lstat(r.pcm()); err != nil || fi.Mode().Type() != fs.ModeNamedPipe {
		if err := os.RemoveAll(r.pcm()); err != nil {
			return err
		}
		if err := syscall.Mkfifo(r.pcm(), 0o600); err != nil {
			return fmt.Errorf("make the pipe: %w", err)
		}
	}
	conf := strings.ReplaceAll(r.s.pipeWireConfig, "@FIFO@", r.pcm())
	return os.WriteFile(filepath.Join(dir, "pipewire.conf"), []byte(conf), 0o600)
}

// setupKey gives Soloist the key for this data directory. It runs before every
// start, because Soloist's own copy does not show which key it is.
func (r *receiver) setupKey(ctx context.Context, build Build, key spotify.Key) error {
	ended := make(chan *process, 1)
	p, err := startProcess(program{
		name: "soloist setup-api-key", path: build.Path, args: []string{"setup-api-key", "--data-dir", r.dataDir()},
		home: r.runtimeDir(), stdin: strings.NewReader(string(key) + "\n"), silent: true,
	}, key, r.log, ended)
	if err != nil {
		return err
	}
	defer stop(p)
	select {
	case <-ended:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(startTimeout):
		return errors.New("soloist setup-api-key does not end")
	}
	switch code := p.exitCode(); code {
	case 0:
		return nil
	case expiredCode:
		return errExpired
	default:
		return fmt.Errorf("soloist setup-api-key: exit code %d", code)
	}
}

// awaitSocket waits for PipeWire's socket: WirePlumber gives up without it.
func (r *receiver) awaitSocket(ctx context.Context, path string, ended <-chan *process) error {
	timeout := time.NewTimer(startTimeout)
	defer timeout.Stop()
	poll := time.NewTicker(startPoll)
	defer poll.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		select {
		case p := <-ended:
			return p.failure()
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return errors.New("pipewire makes no socket")
		case <-poll.C:
		}
	}
}
