// Command stackinit writes the secrets of a local stack: `task dev:init` (kind
// dev, folder .dev/) and `task staging:init` (kind staging, folder .staging/),
// ADR 0021 and ADR 0025. It runs the same key and password
// generation as `motif-server init --db-password` and adds the development marks
// and the staging environment file. It is idempotent and never overwrites an existing file,
// except for the browser pair of a version before ADR 0149 (keys.Init).
// `-remove -dir <folder>` deletes the folder instead (`task staging:reset`).
//
// Only kind dev writes development marks (keys.InitOptions.Development and the
// DevelopmentSecretPrefix of the database password); kind staging refuses a
// folder that already holds any of them.
//
// It is a Go program rather than shell so the tasks behave the same on Windows
// and Linux.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/KoenigLukas/motif/server/deploy/internal/stackfiles"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "stackinit: %v\n", err)
		os.Exit(1)
	}
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

var errUsage = errors.New("usage: stackinit -dir <folder> -kind dev|staging [-host <name>] [-ip <address>], or stackinit -dir <folder> -remove")

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("stackinit", flag.ContinueOnError)
	dir := flags.String("dir", "", "folder for the secrets (required)")
	kind := flags.String("kind", "", "dev or staging (required unless -remove)")
	remove := flags.Bool("remove", false, "delete the folder (staging:reset) instead of creating secrets")
	var hosts, ips list
	flags.Var(&hosts, "host", "accepted for older commands, without effect: the certificate follows the public origin")
	flags.Var(&ips, "ip", "like -host, for an address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() > 0 {
		return errUsage
	}
	if *remove {
		if *kind != "" || len(hosts) > 0 || len(ips) > 0 {
			return errUsage
		}
		return removeFolder(*dir)
	}
	if *kind != "dev" && *kind != "staging" {
		return errUsage
	}
	development := *kind == "dev"
	for _, s := range ips {
		if net.ParseIP(s) == nil {
			return fmt.Errorf("-ip %q is not an IP address", s)
		}
	}

	if !development {
		// Checked before anything is written: staging never completes a
		// development folder with release secrets.
		marks, err := keys.DevelopmentMarks(*dir)
		if err != nil {
			return err
		}
		if len(marks) > 0 {
			return fmt.Errorf("%s holds development secrets (%s); staging needs its own folder", *dir, strings.Join(marks, ", "))
		}
	}

	hostname, _ := os.Hostname()
	res, err := keys.Init(keys.InitOptions{Dir: *dir, Hostname: hostname, Development: development})
	for _, f := range res.Replaced {
		fmt.Fprintf(stdout, "replaced %s\n", f)
	}
	for _, f := range res.Created {
		fmt.Fprintf(stdout, "created %s\n", f)
	}
	if err != nil {
		return err
	}

	if development {
		marker := filepath.Join(*dir, keys.DevelopmentMarkerFile)
		if err := createIfMissing(stdout, marker, func() ([]byte, error) {
			return []byte("Development secrets: the server uses them only in development mode (ADR 0021).\n"), nil
		}); err != nil {
			return err
		}
	}

	password, err := keys.InitDatabasePassword(*dir, development)
	if err != nil {
		return err
	}
	if password != "" {
		fmt.Fprintf(stdout, "created %s\n", password)
	}

	if !development {
		env := filepath.Join(*dir, "env")
		if err := createIfMissing(stdout, env, func() ([]byte, error) { return []byte(stagingEnv), nil }); err != nil {
			return err
		}
	}
	return setModes(*dir)
}

const stagingEnv = `# Settings of the staging stack (ADR 0025). Read by the staging tasks.
# Publish staging on the LAN, for example for a phone or a real node on the lab
# Pi (FEAT-031). The public origin must be an address the phone can reach; the
# server's certificate follows it at the next staging:up.
# staging:up seeds through this origin. The staging login is the well-known
# admin / adminadmin (ADR 0059) and the seeded users' password is "password",
# so with a bind other than 127.0.0.1 staging:up refuses until
# MOTIF_STAGING_ADMIN_PASSWORD gives the administrator and every seeded user an
# own password (at least 8 characters, no spaces; ADR 0111). It takes effect
# when they are created: after a first staging:up, run staging:reset.
# MOTIF_STAGING_BIND=0.0.0.0
# MOTIF_STAGING_ADMIN_PASSWORD=
# MOTIF_PUBLIC_ORIGIN=https://192.168.1.20:28443
#
# A real node (not node-sim) must be told an audio address it can reach. The
# default is the host of the public origin with port 1704, which fails for a
# localhost origin or one with an IPv6 zone. Staging publishes the media port
# as 21704, so give the host's LAN address and that port:
# MOTIF_AUDIO_MEDIA_HOST=192.168.1.20
# MOTIF_AUDIO_MEDIA_PORT=21704
#
# Playback timings (FEAT-062). Unset, staging behaves as production: authority
# valid 30s (at most 35s), renewal within a third of it, source wait 2m,
# reconnect grace 60s. A hardware check (TestBluetoothOnPi) sets shorter values
# so a run takes minutes, not a quarter of an hour; uncomment to change them.
# Durations are Go durations; the renewal time must be shorter than the validity
# (set 0s for a third of it).
# MOTIF_PLAYBACK_AUTHORITY_VALIDITY=30s
# MOTIF_PLAYBACK_AUTHORITY_RENEW_WITHIN=0s
# MOTIF_PLAYBACK_SOURCE_WAIT=2m
# MOTIF_PLAYBACK_RECONNECT_GRACE=60s
`

// containerFiles are the files the containers read through Compose per-file
// secrets: the server (uid 65532) all of them, PostgreSQL (uid 999) the
// database password.
var containerFiles = map[string]bool{
	keys.BrowserCertFile: true, keys.BrowserKeyFile: true,
	keys.ControlCertFile: true, keys.ControlKeyFile: true,
	keys.HMACKeyFile: true, keys.DatabasePasswordFile: true,
}

// setModes restricts the folder to its owner (0700) and every file to 0600,
// except the files the containers read, which stay 0644.
//
// Why 0644: outside Swarm, Docker Compose bind-mounts a file secret with the
// host file's owner and mode and ignores the uid, gid and mode of the long
// secret syntax. On Linux (CI, a Linux developer machine) the files belong to
// the developer's uid, so a 0600 file is unreadable for the server's uid 65532
// and PostgreSQL's uid 999 and the stack does not start. The folder's 0700
// still keeps the files from every other host user, because a bind mount is
// set up by the Docker daemon, not by the container user, and does not need
// the folder to be searchable. On Windows and macOS Docker Desktop ignores
// host modes. Production secrets are not made by this program: the installer
// sets their ownership.
func setModes(dir string) error {
	if err := os.Chmod(dir, 0o700); err != nil { // #nosec G302 -- a folder needs its search bit.
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		mode := fs.FileMode(0o600)
		if containerFiles[e.Name()] {
			mode = 0o644
		}
		if err := os.Chmod(filepath.Join(dir, e.Name()), mode); err != nil { // #nosec G302 -- see above.
			return err
		}
	}
	return nil
}

// ownFiles are the only names -remove deletes: those stackinit writes into
// its folder, the administrator credentials stackadmin adds to it during
// staging:up and stackseed's marker.
var ownFiles = map[string]bool{
	stackfiles.AdminUsernameFile: true,
	stackfiles.AdminPasswordFile: true,
	stackfiles.SeededFile:        true,

	keys.BrowserCertFile:       true,
	keys.BrowserKeyFile:        true,
	keys.ControlCertFile:       true,
	keys.ControlKeyFile:        true,
	keys.HMACKeyFile:           true,
	keys.DatabasePasswordFile:  true,
	keys.DevelopmentMarkerFile: true,
	"env":                      true,
}

// removeFolder deletes dir. It refuses the current folder, any ancestor of
// it, the user's home folder and a file-system root, and it deletes only a
// folder that holds nothing but the files in ownFiles, so a mistyped
// -dir cannot delete a working copy or other data.
func removeFolder(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if filepath.Dir(abs) == abs || isSameOrAncestor(abs, wd) {
		return fmt.Errorf("-remove refuses to delete %s: it is the working folder, one of its ancestors or a root", abs)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if h, err := filepath.Abs(home); err == nil && sameFolder(abs, h) {
			return fmt.Errorf("-remove refuses to delete %s: it is the home folder", abs)
		}
	}
	entries, err := os.ReadDir(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !e.Type().IsRegular() || !ownFiles[e.Name()] {
			return fmt.Errorf("-remove refuses to delete %s: it holds %s, which neither stackinit nor stackadmin wrote", abs, e.Name())
		}
	}
	for _, e := range entries {
		if err := os.Remove(filepath.Join(abs, e.Name())); err != nil {
			return err
		}
	}
	return os.Remove(abs)
}

func sameFolder(a, b string) bool {
	if a == b {
		return true
	}
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// isSameOrAncestor reports whether dir is path itself or contains it.
func isSameOrAncestor(dir, path string) bool {
	if sameFolder(dir, path) {
		return true
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// createIfMissing writes what content returns into path with mode 0600 when
// path does not exist yet, and reports the file it created.
func createIfMissing(stdout io.Writer, path string, content func() ([]byte, error)) error {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	data, err := content()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- a file of the folder the task names.
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "created %s\n", path)
	return nil
}
