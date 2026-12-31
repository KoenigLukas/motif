// Package cli is the command line of motif-server (ADR 0028):
//
//	motif-server [-config <file>]           serve (default /etc/motif/motif-server.yaml)
//	motif-server -version                   print the version
//	motif-server init --dir <dir> [--db-password] [--host <name>]... [--ip <address>]...
//	motif-server fingerprint --config <file>
//	motif-server public-certificate [--config <file>] [--wait <time>]   the certificate of the public name (ADR 0191)
//	motif-server healthcheck [--config <file>]   exit 0 when getReadiness answers 200
//	motif-server announce --server <host:port> --cert <file> --port <n> [--interface <name>] [--name <instance>]
//	motif-server docker-logs --listen <socket> (--project <name> [--docker <socket>] | --check)
//	motif-server setup-admin [--config <file>]   create the first administrator (FR-AUTH-001)
//
// Builds with the dev tag add `dev-seed` (devseed_dev.go); release builds
// lack it.
//
// Exit status: 0 success, 1 a runtime failure (database, migration,
// listener), 2 invalid usage, configuration or key material.
package cli

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/server"
	"github.com/KoenigLukas/motif/server/internal/version"
)

// Exit statuses.
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
)

// Env is what a command reads from and writes to the process.
type Env struct {
	Stdout, Stderr io.Writer
	// Environ is os.Environ(); configuration overrides come from it.
	Environ []string
	// Hostname returns the machine name for `init`; nil means os.Hostname.
	Hostname func() (string, error)
	// Ready is passed to server.Options.Ready (tests).
	Ready func(server.Addresses)
	// Terminal is the interactive input of setup-admin; nil means the
	// process's standard input.
	Terminal Terminal
}

// command is a subcommand of motif-server.
type command func(ctx context.Context, args []string, env Env) int

// Run executes the command line args (without the program name).
func Run(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "init":
			return runInit(args[1:], env)
		case "fingerprint":
			return runFingerprint(args[1:], env)
		case "public-certificate":
			return runPublicCertificate(ctx, args[1:], env)
		case "healthcheck":
			return runHealthcheck(ctx, args[1:], env)
		case "announce":
			return runAnnounce(ctx, args[1:], env)
		case "docker-logs":
			return runDockerLogs(ctx, args[1:], env)
		case "setup-admin":
			return runSetupAdmin(ctx, args[1:], env)
		}
		if cmd, ok := devCommands[args[0]]; ok {
			return cmd(ctx, args[1:], env)
		}
	}
	return runServe(ctx, args, env)
}

func runServe(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server [-config <file>] | -version | init --dir <dir> [--db-password] [--host <name>]... [--ip <address>]... | fingerprint --config <file> | public-certificate [--config <file>] [--wait <time>] | healthcheck [--config <file>] | announce --server <host:port> --cert <file> --port <n> [--interface <name>] [--name <instance>] | docker-logs --listen <socket> (--project <name> [--docker <socket>] | --check) | setup-admin [--config <file>]")
		fs.PrintDefaults()
	}
	showVersion := fs.Bool("version", false, "print the version and exit")
	path := fs.String("config", config.DefaultPath, "configuration file")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *showVersion {
		_, _ = fmt.Fprintf(env.Stdout, "motif-server %s\n%s\n", version.Version, version.Current())
		return ExitOK
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return ExitUsage
	}

	// Until the configuration names a level, log at info.
	log := logging.Component(logging.New(env.Stdout, "info"), "startup")
	cfg, err := config.Load(*path, env.Environ)
	if err != nil {
		log.Error("invalid configuration, not starting", "error", err.Error())
		return ExitUsage
	}
	root := logging.New(env.Stdout, cfg.Log.Level)
	log = logging.Component(root, "startup")
	material, err := keys.Load(cfg)
	if err != nil {
		log.Error("key material missing or invalid, not starting", "error", err.Error())
		return ExitUsage
	}
	log.Info("starting", "version", version.Version, "mode", string(cfg.Mode))
	err = server.Run(ctx, server.Options{Config: cfg, Keys: material, Logger: root, Ready: env.Ready})
	// A signal during the database wait or the migration is a stop request,
	// not a failure.
	if err != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
		err = nil
	}
	if err != nil {
		log.Error("server stopped with an error", "error", err.Error())
		return ExitFailure
	}
	log.Info("stopped")
	return ExitOK
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func runInit(args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server init", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	dir := fs.String("dir", "", "directory for the key material (required)")
	dbPassword := fs.Bool("db-password", false, "also create the database password file "+keys.DatabasePasswordFile+" when it is missing")
	var hosts, ips stringList
	fs.Var(&hosts, "host", "accepted for older installers, without effect: the certificate follows public_origin and audio.media_host")
	fs.Var(&ips, "ip", "like -host, for an address")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *dir == "" || fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server init --dir <dir> [--db-password] [--host <name>]... [--ip <address>]...")
		return ExitUsage
	}
	for _, s := range ips {
		if net.ParseIP(s) == nil {
			_, _ = fmt.Fprintf(env.Stderr, "motif-server init: --ip %q is not an IP address\n", s)
			return ExitUsage
		}
	}
	hostname := env.Hostname
	if hostname == nil {
		hostname = os.Hostname
	}
	name, err := hostname()
	if err != nil {
		name = ""
	}
	res, err := keys.Init(keys.InitOptions{Dir: *dir, Hostname: name})
	created := res.Created
	if err == nil && *dbPassword {
		var f string
		if f, err = keys.InitDatabasePassword(*dir, false); f != "" {
			created = append(created, f)
		}
	}
	for _, f := range res.Replaced {
		_, _ = fmt.Fprintf(env.Stdout, "replaced %s\n", f)
	}
	for _, f := range created {
		_, _ = fmt.Fprintf(env.Stdout, "created %s\n", f)
	}
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server %v\n", err)
		// Key-material faults (a half pair) exit 2 like the rest of the
		// package doc says; I/O faults are runtime failures.
		var ke *keys.Error
		if errors.As(err, &ke) {
			return ExitUsage
		}
		return ExitFailure
	}
	if len(created)+len(res.Replaced) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, "nothing to do: all key material exists")
	}
	return ExitOK
}

func runFingerprint(args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server fingerprint", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	path := fs.String("config", config.DefaultPath, "configuration file")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server fingerprint --config <file>")
		return ExitUsage
	}
	cfg, err := config.Load(*path, env.Environ)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server fingerprint: %v\n", err)
		return ExitUsage
	}
	browser, err := keys.ReadCertificate("keys.browser_cert_file", cfg.Keys.BrowserCertFile)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server fingerprint: %v\n", err)
		return ExitUsage
	}
	control, err := keys.ReadCertificate("keys.control_cert_file", cfg.Keys.ControlCertFile)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server fingerprint: %v\n", err)
		return ExitUsage
	}
	presented := browser
	if keys.IsHomeCA(browser) {
		if presented, err = currentLeaf(cfg); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "motif-server fingerprint: %v\n", err)
			return ExitUsage
		}
	}
	b := keys.CertFingerprint(presented)
	_, _ = fmt.Fprintf(env.Stdout, "browser certificate SHA-256: %s\n", b)
	_, _ = fmt.Fprintf(env.Stdout, "browser certificate SHA-256 (as browsers show it): %s\n", keys.DisplayFingerprint(b))
	if keys.IsHomeCA(browser) {
		_, _ = fmt.Fprintf(env.Stdout, "home certificate authority SHA-256 (as devices show it): %s\n", keys.DisplayFingerprint(keys.CertFingerprint(browser)))
	}
	_, _ = fmt.Fprintf(env.Stdout, "control key SHA-256 (SPKI): %s\n", keys.SPKIFingerprint(control))
	return ExitOK
}

// currentLeaf is the certificate that a server with cfg presents now.
func currentLeaf(cfg *config.Config) (*x509.Certificate, error) {
	pair, err := keys.LoadBrowser(cfg)
	if err != nil {
		return nil, err
	}
	certs, err := keys.NewBrowserCertificates(cfg, pair, nil)
	if err != nil {
		return nil, err
	}
	current, err := certs.Current()
	if err != nil {
		return nil, err
	}
	return current.Leaf, nil
}
