// Command motif-server is the motif central server (ADR 0006). The command
// line, the configuration and the start sequence live in internal/cli,
// internal/config and internal/server; main only wires the process to them.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/KoenigLukas/motif/server/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return cli.Run(ctx, args, cli.Env{Stdout: stdout, Stderr: stderr, Environ: os.Environ()})
}
