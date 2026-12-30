// Package cli is the command line of motif-node: `version`, `setup`, `run`
// and `status`.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/config"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/lifecycle"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/nodeserver"
	"github.com/KoenigLukas/motif/node-agent/internal/outputs"
	"github.com/KoenigLukas/motif/node-agent/internal/phones"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
	"github.com/KoenigLukas/motif/node-agent/internal/systemd"
	"github.com/KoenigLukas/motif/node-agent/internal/version"
)

// Exit statuses.
const (
	ExitOK = 0
	// ExitFailure is a failed or interrupted command, or a node that needs
	// a fresh setup.
	ExitFailure = 1
	ExitUsage   = 2
)

const usage = `usage: motif-node <command>

commands:
  version                          print the version, branch and commit
  setup -server URL [-server-fingerprint sha256:HEX] [-force] [-config FILE]
                                   register with the server and show the pairing code
                                   until the node is adopted
  run [-config FILE]               run the agent until SIGTERM or SIGINT
  status [-config FILE]            print the node's state as one JSON line
`

// busyMessage is what a command prints when the state directory is locked.
const busyMessage = "another motif-node setup or run holds the state directory: stop the motif-node service first"

// Main runs the command line with the process's environment and signals.
func Main(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return Run(ctx, args, os.Environ(), stdout, stderr)
}

// Run runs one command. The setup and run commands return when ctx is
// cancelled.
func Run(ctx context.Context, args, environ []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	switch args[0] {
	case "version":
		_, _ = fmt.Fprintln(stdout, version.Line())
		return ExitOK
	case "setup":
		return setupNode(ctx, args[1:], environ, stdout, stderr)
	case "run":
		return runAgent(ctx, args[1:], environ, stdout, stderr)
	case "status":
		return statusNode(args[1:], environ, stdout, stderr)
	case "-h", "-help", "--help", "help":
		_, _ = fmt.Fprint(stdout, usage)
		return ExitOK
	}
	_, _ = fmt.Fprintf(stderr, "motif-node: unknown command %q\n%s", args[0], usage)
	return ExitUsage
}

// fail prints err to stderr and returns the exit code.
func fail(stderr io.Writer, code int, err error) int {
	_, _ = fmt.Fprintf(stderr, "motif-node: %v\n", err)
	return code
}

// loadConfig parses the flags every command shares and loads the
// configuration. ok is false when the command must exit with the status.
func loadConfig(fs *flag.FlagSet, args, environ []string, stderr io.Writer) (cfg *config.Config, status int, ok bool) {
	fs.SetOutput(stderr)
	path := fs.String("config", config.DefaultPath, "configuration file")
	if err := fs.Parse(args); err != nil {
		return nil, ExitUsage, false
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "motif-node: unexpected argument %q\n", fs.Arg(0))
		return nil, ExitUsage, false
	}
	cfg, err := config.Load(*path, environ)
	if err != nil {
		return nil, fail(stderr, ExitUsage, err), false
	}
	return cfg, ExitOK, true
}

// openLocked opens the state directory and takes its lock; the caller
// releases it. ok is false when the command must exit with the status.
func openLocked(path string, stderr io.Writer) (dir *state.Dir, unlock func(), status int, ok bool) {
	dir, err := state.Open(path)
	if err != nil {
		return nil, nil, fail(stderr, ExitFailure, err), false
	}
	unlock, err = dir.Lock()
	if errors.Is(err, state.ErrBusy) {
		_, _ = fmt.Fprintf(stderr, "motif-node: %s\n", busyMessage)
		return nil, nil, ExitFailure, false
	}
	if err != nil {
		return nil, nil, fail(stderr, ExitFailure, err), false
	}
	return dir, unlock, ExitOK, true
}

// defaultOutput is the output of a first start (ADR 0075 point 3): the
// default if listed, else the first listed, else the default anyway.
func defaultOutput(asound fs.FS) string {
	list, err := outputs.List(asound)
	if err != nil || len(list) == 0 {
		return outputs.Default
	}
	for _, o := range list {
		if o.ID == outputs.Default {
			return o.ID
		}
	}
	return list[0].ID
}

// openSettings opens settings.json. On a first start (no file yet) it saves
// the computed default output once, so a node without a jack keeps it on
// the next boot even when the listed outputs change (ADR 0075 point 3). A
// failed save is logged; the default still applies in memory.
func openSettings(dir string, log *slog.Logger, asound fs.FS) *settings.Store {
	_, err := os.Stat(filepath.Join(dir, state.SettingsFile))
	first := errors.Is(err, fs.ErrNotExist)
	store := settings.Open(dir, log, defaultOutput(asound))
	if first {
		if err := store.SetOutput(store.Get().SelectedOutputID); err != nil {
			log.Warn("save the first-start settings", "err", err)
		}
	}
	return store
}

func runAgent(ctx context.Context, args, environ []string, stdout, stderr io.Writer) int {
	sd := systemd.Take(environ) // before any child process starts
	cfg, status, ok := loadConfig(flag.NewFlagSet("run", flag.ContinueOnError), args, environ, stderr)
	if !ok {
		return status
	}
	// The logs stay in memory (ADR 0075 point 5): the ring for readNodeLogs
	// and the upload queue.
	logs := logging.NewSink()
	log, err := logging.NewWithSink(stdout, cfg.Log.Level, "agent", logs)
	if err != nil {
		return fail(stderr, ExitUsage, err)
	}
	dir, unlock, status, ok := openLocked(cfg.StateDir, stderr)
	if !ok {
		return status
	}
	defer unlock()
	id, err := identity.Load(dir.Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_, _ = fmt.Fprintf(stderr, "motif-node: no node identity in %s: run motif-node setup\n", dir.Path())
		} else {
			_, _ = fmt.Fprintf(stderr, "motif-node: %v\n", err)
		}
		return ExitFailure
	}
	lc, err := lifecycle.New(lifecycle.Deps{
		Dir: dir, Identity: id, NodeAPIPort: cfg.NodeAPI.Port, Logger: log.With("component", "lifecycle"),
		Logs:   logs, // shipped after each heartbeat while paired
		Browse: browseServers,
	})
	if err != nil {
		return fail(stderr, ExitFailure, err)
	}
	asound := os.DirFS(cfg.Media.Asound)
	store := openSettings(dir.Path(), log.With("component", "settings"), asound)
	sup := media.New(media.Config{Binary: cfg.Media.Snapclient, Asound: asound, Logger: log.With("component", "media")})
	// The local session (FEAT-041): snapclient runs only while the server
	// grants authority; Close kills it when the agent stops. A node with a
	// Bluetooth controller also takes the capture role (FEAT-044): it
	// uploads the phone's audio to the server (uploadCaptureAudio) and
	// reports the source's events with their payloads.
	auth := &authority{id: id, state: lc.Current}
	scfg := session.Config{
		Runner:     session.NewMediaRunner(sup),
		Authority:  auth,
		Credential: credential(lc.Current),
		Volumes:    store,
		Log:        log.With("component", "session"),
		Capture:    &captureUpload{auth: auth, credential: credential(lc.Current), log: log.With("component", "capture")},
	}
	// The capture role is offered once the controller was found and
	// brought to rest (ADR 0077 point 1); a bluetoothd that starts later
	// is found on a capture prepare.
	covers := bluetooth.NewCovers(bluetooth.CoverLog(log.With("component", "covers")))
	scfg.Covers = covers
	remembered := phones.Open(dir.Path(), func() string { return lc.Current().SpeakerID }, log.With("component", "phones"))
	bt, closeBus := openBluetooth(ctx, log.With("component", "bluetooth"), bluetooth.NewFDRfkill(sd), covers, remembered)
	defer closeBus()
	scfg.Bluetooth, scfg.CaptureReady = bt, bt.Ready
	sessions := session.New(scfg)
	defer sessions.Close()
	srv := nodeserver.New(nodeserver.Options{
		Identity:         id,
		Settings:         store,
		Outputs:          asound,
		Sessions:         sessions,
		CheckMediaClient: sup.CheckVersion,
		TestMediaPath:    sup.TestPath,
		Status: func() nodeserver.Status {
			st := lc.Current()
			return nodeserver.Status{
				SpeakerID: st.SpeakerID, Paired: st.Paired, PinnedControllerFingerprint: st.ServerFingerprint,
			}
		},
		Logs:                logs,
		AgentVersion:        version.Version,
		Logger:              log.With("component", "nodeserver"),
		ControllerPerMinute: cfg.NodeAPI.ControllerPerMinute,
		OthersPerMinute:     cfg.NodeAPI.OthersPerMinute,
	})
	addr := net.JoinHostPort(cfg.NodeAPI.Bind, strconv.Itoa(cfg.NodeAPI.Port))
	log.Info("starting", "version", version.Version, "state_dir", cfg.StateDir, "node_api", addr)

	var listen net.ListenConfig
	// ctx ends the serving, not the listen call.
	ln, err := listen.Listen(context.WithoutCancel(ctx), "tcp", addr)
	if err != nil {
		log.Error("agent failed", "err", err)
		return fail(stderr, ExitFailure, fmt.Errorf("node api listener: %w", err))
	}
	if err := sd.Ready(); err != nil {
		log.Warn("tell systemd that the agent is ready", "err", err)
	}
	// The first playback after a boot need not wait until snapclient was read
	// from the SD card (ADR 0175 point 3). What fails here fails there too.
	go func(ctx context.Context) { _ = sup.CheckVersion(ctx) }(ctx)
	// Pings matter while the unit runs: once it stops, systemd no longer
	// looks at them and TimeoutStopSec= bounds the shutdown. Nothing waits for
	// this goroutine: it may be stuck in AuthorityLeft.
	watch, endWatch := context.WithCancel(context.WithoutCancel(ctx))
	defer endWatch()
	go sd.Watch(watch, log, sessions.WatchdogWake(), sessions.AuthorityLeft)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	failed := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := srv.ServeListener(ctx, ln); err != nil {
			failed <- err
		}
	}()
	go func() {
		defer wg.Done()
		err := lc.Run(ctx)
		var ns *lifecycle.NeedsSetupError
		if errors.As(err, &ns) {
			// The node keeps answering its Node API until it is stopped
			// (ADR 0072 point 5).
			log.Error("the node needs a fresh setup: run motif-node setup", "reason", ns.Reason)
			return
		}
		if err != nil {
			failed <- err
		}
	}()
	code := ExitOK
	select {
	case <-ctx.Done():
	case err := <-failed:
		log.Error("agent failed", "err", err)
		_, _ = fmt.Fprintf(stderr, "motif-node: %v\n", err)
		code = ExitFailure
		cancel()
	}
	if err := sd.Stopping(); err != nil {
		log.Warn("tell systemd that the agent is stopping", "err", err)
	}
	// End the session first, so the media client stops and the server
	// hears local_session_cleared before the Node API's graceful shutdown
	// can delay it (ADR 0078 point 8); the deferred Close is a no-op then.
	sessions.Close()
	wg.Wait()
	log.Info("stopped")
	return code
}
