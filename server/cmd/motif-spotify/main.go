//go:build linux

// Command motif-spotify is the Spotify service of ADR 0168, the program of the
// image motif-spotify: it runs one PipeWire, one WirePlumber and one Spotify
// Soloist for each receiver the server asks for (internal/spotifyd), over the
// Unix socket service.sock in the folder it shares with the server.
//
//	motif-spotify -run /run/motif-spotify -data /var/lib/motif-spotify
//
// Once it has a key it downloads Soloist from Spotify into the data folder and
// keeps it current. -soloist names a Soloist for tests and development instead.
package main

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
	"syscall"

	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/spotifyd"
	"github.com/KoenigLukas/motif/server/internal/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("motif-spotify", flag.ContinueOnError)
	fl.SetOutput(stderr)
	runDir := fl.String("run", "/run/motif-spotify", "folder shared with the server, for the socket and the sound")
	dataDir := fl.String("data", "/var/lib/motif-spotify", "folder for the key and the sign-ins, for this service only")
	soloist := fl.String("soloist", "", "path of a Spotify Soloist to use as it is, for tests and development; without it Soloist is downloaded from Spotify")
	pipewire := fl.String("pipewire", "/usr/bin/pipewire", "path of PipeWire")
	wireplumber := fl.String("wireplumber", "/usr/bin/wireplumber", "path of WirePlumber")
	pipewireConf := fl.String("pipewire-config", "/usr/share/motif-spotify/pipewire.conf.in", "PipeWire configuration of one receiver, with @FIFO@ for its pipe")
	logLevel := fl.String("log-level", "info", "debug, info, warn or error")
	showVersion := fl.Bool("version", false, "print the version and exit")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		_, _ = fmt.Fprintf(stdout, "motif-spotify %s\n", version.Version)
		return 0
	}
	if fl.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "motif-spotify: takes no arguments")
		return 2
	}
	log := logging.Component(logging.New(stdout, *logLevel), "spotify")

	// Soloist writes the key readable for everyone under the usual umask. The
	// processes it starts inherit this one.
	syscall.Umask(0o077)
	binary, err := chooseBinary(ctx, *soloist, *dataDir, log)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	service, err := spotifyd.New(spotifyd.Config{
		RunDir: *runDir, DataDir: *dataDir,
		PipeWire: *pipewire, WirePlumber: *wireplumber, PipeWireConfig: *pipewireConf,
		Binary: binary,
		Logger: log,
	})
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	socket := filepath.Join(*runDir, spotify.SocketName)
	ln, err := listenPrivate(socket)
	if err != nil {
		log.Error("cannot listen", "socket", socket, "error", err)
		return 1
	}
	snap, _ := service.Snapshot()
	log.Info("listening", "socket", socket, "soloist", snap.Soloist, "version", version.Version)
	if err := service.Serve(ctx, ln); err != nil {
		log.Error("serving stopped", "error", err)
		return 1
	}
	log.Info("stopped")
	return 0
}

func chooseBinary(ctx context.Context, path, dataDir string, log *slog.Logger) (spotifyd.Binary, error) {
	if path != "" {
		return spotifyd.FixedBinary(ctx, path), nil
	}
	d, err := spotifyd.NewDownloader(filepath.Join(dataDir, "soloist"), log)
	if err != nil {
		return nil, fmt.Errorf("open the folder of soloist: %w", err)
	}
	return d, nil
}

// listenPrivate binds the socket for this service's user, who is the server's
// too. It replaces the socket a crash left behind, but no other kind of file.
// The listener removes the socket when it closes.
func listenPrivate(path string) (net.Listener, error) {
	switch fi, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case fi.Mode().Type() != fs.ModeSocket:
		return nil, errors.New("path exists and is not a socket")
	default:
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	return net.Listen("unix", path) // mode 0700 under the umask above
}
