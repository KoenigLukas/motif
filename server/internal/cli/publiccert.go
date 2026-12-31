package cli

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/publiccert"
)

// runPublicCertificate implements `motif-server public-certificate`: it says
// until when the certificate of the public name is valid and why the running
// server's last attempt failed, if it did (ADR 0191). With --wait it first waits
// for that server to finish an attempt. It exits 0 only when both are fine, 2
// when there is no public name.
func runPublicCertificate(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server public-certificate", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	path := fs.String("config", config.DefaultPath, "configuration file")
	wait := fs.Duration("wait", 0, "how long to wait for the server's first attempt")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server public-certificate [--config <file>] [--wait <time>]")
		return ExitUsage
	}
	cfg, err := config.Load(*path, env.Environ)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server public-certificate: %v\n", err)
		return ExitUsage
	}
	host := cfg.PublicHost()
	if host == "" {
		_, _ = fmt.Fprintln(env.Stderr, "motif-server public-certificate: no public name is set up")
		return ExitUsage
	}
	state := publiccert.Status(cfg.PublicCertificate.Directory, host)
	for end := time.Now().Add(*wait); !state.Checked && time.Now().Before(end); {
		if (clock.Real{}).Sleep(ctx, time.Second) != nil {
			return ExitFailure
		}
		state = publiccert.Status(cfg.PublicCertificate.Directory, host)
	}
	if c := state.Certificate; c != nil {
		_, _ = fmt.Fprintf(env.Stdout, "certificate of %s: valid until %s\n", host, c.NotAfter.UTC().Format("2006-01-02 15:04 UTC"))
	} else {
		_, _ = fmt.Fprintf(env.Stdout, "certificate of %s: none yet\n", host)
	}
	switch {
	case state.Problem != "":
		_, _ = fmt.Fprintf(env.Stdout, "last attempt: %s\n", state.Problem)
	case !state.Checked:
		_, _ = fmt.Fprintln(env.Stdout, "last attempt: not finished")
	case state.Certificate != nil && time.Now().Before(state.Certificate.NotAfter):
		return ExitOK
	}
	return ExitFailure
}
