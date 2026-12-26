// Command node-sim runs simulated speaker nodes for tests (ADR 0043). It is
// test infrastructure and never shipped. See server/node-sim/README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/internal/version"
	"github.com/KoenigLukas/motif/server/node-sim/internal/sim"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "node-sim:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("node-sim", flag.ContinueOnError)
	serverURL := fs.String("server", "", "Client API address of the server, e.g. https://127.0.0.1:8443 (required)")
	fingerprint := fs.String("server-fingerprint", "", `expected server control-key fingerprint "sha256:<hex>"; empty pins the key seen on first registration`)
	control := fs.String("control", "127.0.0.1:9090", "listen address of the control interface (no authentication: loopback or test network only)")
	scenario := fs.String("scenario", "", "YAML scenario file that creates nodes at start")
	unit := fs.Duration("interval-unit", time.Second, "length of one second of the server's heartbeat period (tests shorten it)")
	portBase := fs.Int("node-api-port-base", 18000, "first Node API port reported by nodes created without one")
	nodeAPIBind := fs.String("node-api-bind", "127.0.0.1", "IP address the Node API listeners bind to (0.0.0.0 in a container, so the server reaches the container address it recorded)")
	stateDir := fs.String("state-dir", "", "directory that keeps each node's state (key, credential, port) across restarts; empty keeps nodes in memory only")
	mediaReceiver := fs.String("media-receiver", "", "base URL of the software receiver (for example http://receiver:9091); when set, a node joins it to its session's media stream while it holds playback authority")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println("node-sim", version.Version)
		return nil
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	m, err := sim.NewManager(sim.ManagerConfig{
		ServerURL: *serverURL, ServerFingerprint: *fingerprint,
		IntervalUnit: *unit, NodeAPIPortBase: *portBase, NodeAPIHost: *nodeAPIBind,
		StateDir: *stateDir, MediaReceiver: *mediaReceiver, Logger: log,
	})
	if err != nil {
		return err
	}
	defer m.Close()
	restored, err := sim.Seed(m, *scenario)
	if err != nil {
		return err
	}
	if restored > 0 {
		log.Info(fmt.Sprintf("restored %d nodes; scenario skipped", restored), "stateDir", *stateDir)
	}
	srv := &http.Server{Addr: *control, Handler: sim.ControlHandler(m), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("node-sim started", "version", version.Version, "control", *control, "server", *serverURL)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
