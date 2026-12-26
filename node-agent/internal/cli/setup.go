package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/discovery"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/lifecycle"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

var fingerprintRE = common.RuleKeyFingerprint

// parseServerURL checks the -server value (FR-DISC-006): https, a host and
// an optional port, nothing else. The agent adds the Client API's path
// itself, so a path, query or user information is refused rather than
// guessed at. The result has no trailing slash.
func parseServerURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return "", fmt.Errorf("server address %q: %w", s, err)
	}
	if u.Scheme != "https" || u.Hostname() == "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return "", fmt.Errorf("server address %q must be https://host or https://host:port, without a path", s)
	}
	return "https://" + u.Host, nil
}

// keyGroups writes a key fingerprint as the web interface shows it, sha256:
// and the digits in groups of four, so both are easy to compare.
func keyGroups(fp string) string {
	digits := strings.TrimPrefix(fp, "sha256:")
	var b strings.Builder
	b.WriteString(fp[:len(fp)-len(digits)])
	for i, r := range digits {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// reporter shows setup's results on standard output, the lines the
// hardware check parses. The two keys have the names of the web interface's
// comparison (web/design/flows/adopt-speaker.md, AD-3). Codes go only here, never to the logger.
type reporter struct {
	mu     sync.Mutex
	out    io.Writer
	pinned string
}

func (r *reporter) line(format string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = fmt.Fprintf(r.out, format+"\n", a...)
}

func (r *reporter) Pinned(fp string) {
	r.mu.Lock()
	if r.pinned == fp {
		r.mu.Unlock()
		return
	}
	r.pinned = fp
	r.mu.Unlock()
	r.line("Key of this server: %s", keyGroups(fp))
}

func (r *reporter) PairingCode(code string, expires time.Time) {
	r.line("Pairing code: %s (expires %s)", code, expires.UTC().Format(time.RFC3339))
}

func (r *reporter) Refused(next time.Time) {
	r.line("The server takes no new speaker now; next try at %s. If many speakers wait in the web interface, add or reject some and run setup again with -force to try at once", next.UTC().Format(time.RFC3339))
}

func (r *reporter) Adopted(speakerID string) { r.line("Adopted: speaker %s", speakerID) }

// browseServers is the DNS-SD browse of setup without -server and of the
// service's search for a server that moved; tests replace it.
var browseServers discovery.Browser = discovery.Browse

// discover finds the server for setup without -server (FR-DISC-006,
// ADR 0022): it browses until exactly one compatible server answers and
// returns its address, or, when several answer, lists them and reports
// !ok, so the administrator enters one with -server. Instances that
// announce another Client API are named once and ignored.
func discover(ctx context.Context, rep *reporter, log *slog.Logger) (serverURL string, ok bool) {
	rep.line("Searching for the server by DNS-SD (%s); to enter it by hand, stop and run setup with -server https://host:port", discovery.ServiceType)
	named := map[string]bool{}
	notYet := false
	res, err := discovery.Find(ctx, browseServers, time.After, time.Now, func(seen []discovery.Entry, err error) {
		if err != nil {
			log.Warn("server discovery failed, browsing again", "err", err)
		}
		for _, e := range seen {
			if !named[e.Instance] {
				named[e.Instance] = true
				rep.line("Ignored server: %s at %s (announces another Client API: path %q, api %q)", e.Instance, e.URL(), e.Text["path"], e.Text["api"])
			}
		}
		if !notYet {
			notYet = true
			rep.line("No server found yet; still searching")
		}
	})
	if err != nil {
		return "", false
	}
	if res.Several != nil {
		rep.line("Found several servers; run setup with -server and the address of one:")
		for _, e := range res.Several {
			note := ""
			if !e.Compatible() {
				note = " (announces another Client API)"
			}
			rep.line("  %s: %s%s", e.Instance, e.URL(), note)
		}
		return "", false
	}
	rep.line("Found server: %s at %s", res.Server.Instance, res.Server.URL())
	return res.Server.URL(), true
}

func setupNode(ctx context.Context, args, environ []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	server := fs.String("server", "", "server address, https://host[:port]; without it setup finds the server by DNS-SD")
	pin := fs.String("server-fingerprint", "", "pin the server control key, sha256:<64 hex digits>")
	force := fs.Bool("force", false, "replace an existing node identity with a new one")
	cfg, status, ok := loadConfig(fs, args, environ, stderr)
	if !ok {
		return status
	}
	var serverURL string
	if *server != "" {
		u, err := parseServerURL(*server)
		if err != nil {
			return fail(stderr, ExitUsage, err)
		}
		serverURL = u
	}
	// Spaces are dropped, so a key copied in groups of four works.
	fp := strings.ToLower(strings.Join(strings.Fields(*pin), ""))
	if fp != "" && !fingerprintRE.MatchString(fp) {
		_, _ = fmt.Fprintf(stderr, "motif-node: -server-fingerprint %q is not sha256: and 64 hex digits\n", *pin)
		return ExitUsage
	}
	// Setup logs to stderr so that stdout carries only the lines below.
	log, err := logging.New(stderr, cfg.Log.Level, "setup")
	if err != nil {
		return fail(stderr, ExitUsage, err)
	}

	dir, unlock, status, ok := openLocked(cfg.StateDir, stderr)
	if !ok {
		return status
	}
	defer unlock()

	if _, err := os.Stat(filepath.Join(dir.Path(), identity.KeyFile)); err == nil && !*force {
		_, _ = fmt.Fprintf(stderr, "motif-node: %s already holds a node identity; "+
			"setup again with -force to replace it with a new one (the server sees a new node)\n", dir.Path())
		return ExitUsage
	}
	rep := &reporter{out: stdout}
	if serverURL == "" {
		u, found := discover(ctx, rep, log)
		switch {
		case ctx.Err() != nil:
			_, _ = fmt.Fprintln(stderr, "motif-node: setup interrupted while searching for the server")
			return ExitFailure
		case !found:
			return ExitUsage
		}
		serverURL = u
	}
	if err := dir.Wipe(); err != nil {
		return fail(stderr, ExitFailure, err)
	}
	id, err := identity.Generate()
	if err == nil {
		err = id.Save(dir.Path())
	}
	if err == nil {
		err = dir.Save(state.State{ServerURL: serverURL, ServerFingerprint: fp})
	}
	if err != nil {
		return fail(stderr, ExitFailure, err)
	}
	rep.line("Key of this speaker: %s", keyGroups(id.Fingerprint()))

	lc, err := lifecycle.New(lifecycle.Deps{
		Dir: dir, Identity: id, NodeAPIPort: cfg.NodeAPI.Port, Logger: log, Reporter: rep,
	})
	if err != nil {
		return fail(stderr, ExitFailure, err)
	}
	err = lc.Setup(ctx)
	var ns *lifecycle.NeedsSetupError
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &ns):
		_, _ = fmt.Fprintf(stderr, "motif-node: setup ended: the node needs a fresh setup (%s)\n", ns.Reason)
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(stderr, "motif-node: setup interrupted before the node was adopted")
	default:
		_, _ = fmt.Fprintf(stderr, "motif-node: setup: %v\n", err)
	}
	return ExitFailure
}
