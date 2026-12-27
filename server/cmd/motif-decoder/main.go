//go:build unix

// Command motif-decoder is the confined decoder of ADR 0073: it receives open
// library files from the server over a Unix socket and decodes them with
// ffprobe and ffmpeg (internal/decoder), and in its raw mode converts the raw
// PCM of a pipe the server passes the same way (the Bluetooth capture stream,
// ADR 0077 point 6). It runs in the decoder container
// without network, library mounts or capabilities; its only mount is the
// shared socket and FIFO volume.
//
//	motif-decoder -socket /run/motif-audio/decoder.sock -ffmpeg /usr/bin/ffmpeg \
//	    -ffprobe /usr/bin/ffprobe -max-procs 20
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/version"
)

// socketMode lets the server, which runs as another user in another
// container, connect. 0666 rather than 0660: the containers share no group by
// default, and the socket's only exposure is the shared volume, which only
// the server, decoder and audio services mount; the decoder container has no
// network. What a peer can do with it is decode a file or pipe it already holds open.
const socketMode fs.FileMode = 0o666

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("motif-decoder", flag.ContinueOnError)
	fl.SetOutput(stderr)
	socket := fl.String("socket", "/run/motif-audio/decoder.sock", "Unix socket to listen on")
	ffmpeg := fl.String("ffmpeg", "/usr/bin/ffmpeg", "path of ffmpeg")
	ffprobe := fl.String("ffprobe", "/usr/bin/ffprobe", "path of ffprobe")
	// One decode per playing session, plus one per concurrent next/previous
	// while the old one closes, plus the next items the server holds ready
	// (httpapi's maxReadyItems; decoder.Helper.MaxProcs).
	maxProcs := fl.Int("max-procs", 20, "decodes that may run at once (playing sessions, concurrent switches and the next items opened ahead); more are refused as busy")
	logLevel := fl.String("log-level", "info", "debug, info, warn or error")
	showVersion := fl.Bool("version", false, "print the version and exit")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		_, _ = fmt.Fprintf(stdout, "motif-decoder %s\n", version.Version)
		return 0
	}
	if fl.NArg() > 0 || *socket == "" || *ffmpeg == "" || *ffprobe == "" || *maxProcs < 1 {
		_, _ = fmt.Fprintln(stderr, "motif-decoder: -socket, -ffmpeg and -ffprobe must be set, -max-procs at least 1, no arguments")
		return 2
	}
	log := logging.Component(logging.New(stdout, *logLevel), "decoder")

	ln, err := listen(*socket)
	if err != nil {
		log.Error("cannot listen", "socket", *socket, "error", err)
		return 1
	}
	log.Info("listening", "socket", *socket, "maxProcs", *maxProcs, "version", version.Version)
	h := &decoder.Helper{FFmpeg: *ffmpeg, FFprobe: *ffprobe, MaxProcs: *maxProcs, Logger: log}
	if err := h.Serve(ctx, ln); err != nil {
		log.Error("serving stopped", "error", err)
		return 1
	}
	log.Info("stopped")
	return 0
}

// listen binds the socket, replacing a stale socket a crash left behind (but
// no other kind of file), and opens it to the server (socketMode). The
// listener removes the socket when it closes.
func listen(path string) (*net.UnixListener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode().Type() != fs.ModeSocket {
			return nil, errors.New("path exists and is not a socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, socketMode); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
