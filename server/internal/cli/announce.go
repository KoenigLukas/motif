package cli

import (
	"context"
	"flag"
	"fmt"
	"net"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/discovery"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/logging"
)

// runAnnounce implements `motif-server announce`: it announces a server that
// runs in another container over DNS-SD while that server is ready, until ctx
// ends (FR-DISC-006, ADR 0122). With --origin it announces the App API too
// (FR-DISC-008, ADR 0161). It also ends, with ExitOK, after the bounded
// number of withdrawals of discovery.Watcher, so that its restart policy starts
// it fresh. It reads no configuration file and no secret,
// only the server's browser certificate.
func runAnnounce(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server announce", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	addr := fs.String("server", "", "host:port of the server's HTTPS listener, polled for readiness (required)")
	cert := fs.String("cert", "", "the server's browser certificate file; only what it stands for is trusted (required)")
	port := fs.Int("port", 0, "announced Client API port (required)")
	origin := fs.String("origin", "", "public https origin of the server; also announces the App API")
	iface := fs.String("interface", "", "network interface to announce on (default: the one of the IPv4 default route)")
	name := fs.String("name", "", "instance name speakers see (default: motif <host name>)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *addr == "" || *cert == "" || *port == 0 || fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server announce --server <host:port> --cert <file> --port <n> [--origin <https origin>] [--interface <name>] [--name <instance>]")
		_, _ = fmt.Fprintln(env.Stderr, "It ends with status 0 after 20 withdrawn announcements: run it under a policy that always restarts it.")
		return ExitUsage
	}
	if _, _, err := net.SplitHostPort(*addr); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server announce: --server %q is not host:port\n", *addr)
		return ExitUsage
	}
	if *port < 1 || *port > 65535 {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server announce: --port %d is not a port\n", *port)
		return ExitUsage
	}
	if *origin != "" {
		if _, _, err := discovery.ParseOrigin(*origin); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "motif-server announce: --origin %q: %v\n", *origin, err)
			return ExitUsage
		}
	}
	if len(*name) > config.MaxInstanceNameBytes || !utf8.ValidString(*name) || strings.ContainsFunc(*name, unicode.IsControl) {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server announce: --name must be at most %d bytes of text without control characters\n", config.MaxInstanceNameBytes)
		return ExitUsage
	}
	log := logging.Component(logging.New(env.Stdout, "info"), "discovery")
	w := discovery.Watcher{
		Ready:   readyWithCertificate(*addr, *cert),
		Link:    func() (discovery.Link, error) { return discovery.CurrentLink(*iface) },
		Options: discovery.Options{InstanceName: *name, Port: *port, Origin: *origin, Logger: log, Hostname: env.Hostname},
	}
	log.Info("watching the server", "server", *addr)
	w.Run(ctx)
	log.Info("stopped")
	return ExitOK
}

// readyWithCertificate returns a readiness check of the server at addr that
// reads the pinned certificate on every call, so a certificate that a
// reinstall replaced, or wrote late, needs no restart.
func readyWithCertificate(addr, certFile string) func(context.Context) error {
	return func(ctx context.Context) error {
		cert, err := keys.ReadCertificate("--cert", certFile)
		if err != nil {
			return err
		}
		return checkReady(ctx, addr, cert)
	}
}
