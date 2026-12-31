// Package install holds the files only an installed server needs (db-owner.sql,
// compose.music.yaml) and the tests of server/install.sh. The tests run the
// real script against a folder that stands for / and stubs of docker, ip, ss,
// systemctl, sleep, uname, df and id; they need root, as in the toolchain container.
package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// stubs are the host commands the script asks about the machine. They read
// their answers from files in $STUB.
var stubs = map[string]string{
	// The real one waits for everything the whole host still has to write.
	"sync": "exit 0",
	"docker": `
echo "$*" >>"$STUB/docker.log"
image() { printf '%s/image-%s' "$STUB" "$(printf %s "$1" | tr '/:@' '___')"; }
for last; do :; done
case "$*" in
"info "*) [ ! -e "$STUB/no-daemon" ] && cat "$STUB/info" ;;
"version "*) cat "$STUB/arch" ;;
"compose version "*) [ -s "$STUB/compose-version" ] && cat "$STUB/compose-version" ;;
"buildx version") [ ! -e "$STUB/no-buildx" ] ;;
"ps --format "*) cat "$STUB/containers" ;;
"ps --all "*ancestor=*) [ ! -e "$(image "${last#ancestor=}")-used" ] || echo 0123 ;;
"ps --all "*) cat "$STUB/project-containers" ;;
"image ls "*) (cd "$STUB" && ls -d image-motif-*_installed-* 2>/dev/null) | sed 's/^image-//; s/_installed/:installed/; /-used$/d' ;;
"image rm "*) shift 2; for name; do rm "$(image "$name")"; done ;;
"volume ls "*_spotify-data*) [ ! -e "$STUB/volumes-fail" ] || exit 1; [ ! -e "$STUB/spotify-data" ] || echo motif_spotify-data ;;
"volume rm "*) [ "$last" != motif_spotify-data ] || rm "$STUB/spotify-data" ;;
"volume ls "*name=*) cat "$STUB/db-volume" ;;
"volume ls "*) cat "$STUB/db-volume" ;;
"image inspect sha256:"*) grep -qsx "$last" "$STUB"/image-* ;;
"image inspect "*) cat "$(image "$last")" ;;
"tag sha256:"*) echo "$2" >"$(image "$3")" ;;
"tag "*) cp "$(image "$2")" "$(image "$3")" ;;
"pull "*) [ ! -e "$STUB/pull-fails" ] && echo "sha256:${2##*:}" >"$(image "$2")" ;;
"load "*) name=$(cat "$last") && echo "sha256:$name" >"$(image "$name")" ;;
"run "*)
	dir=${*##*source=}
	dir=${dir%%,target=*}
	[ "$(stat -c %u "$dir")" = 65532 ] || exit 1 # the server's user must be able to write there
	[ ! -e "$STUB/init-fails" ] || { rm -f "$dir/browser.key"; exit 1; }
	pair=$(cut -c 1-4 "$dir/browser.crt" 2>/dev/null) || pair=
	for f in browser.crt browser.key control.crt control.key hmac.key db-password; do # as motif-server init does
		case $pair:$f in
		old-:browser.*) rm "$dir/$f" && echo "authority-$f" >"$dir/$f" && echo "replaced /secrets/$f" ;;
		*) [ -e "$dir/$f" ] || { echo "secret-$f" >"$dir/$f" && echo "created /secrets/$f"; } ;;
		esac
	done
	;;
"volume inspect "*_db-data) cat "$STUB/db-files" ;;
"volume inspect "*) cat "$STUB/music" ;;
"start "* | "stop "*) ;;
"ps --quiet --filter "*) echo "id-${last##*=}" ;;
"compose --project-name motif logs "*) echo "messages of the containers" ;;
"exec --interactive motif-db-1 pg_dump "*) [ ! -e "$STUB/dump-fails" ] && echo "dump of schema $(cat "$STUB/schema")" ;;
"exec --interactive motif-db-1 pg_restore --list") grep -q "^dump of" ;;
"exec --interactive motif-db-1 pg_restore "*) [ ! -e "$STUB/restore-fails" ] && sed 's/dump of/restored:/' >>"$STUB/docker.log" ;;
"exec --interactive motif-db-1 psql "*to_regclass*) [ ! -e "$STUB/new-database" ] && echo t || echo f ;;
"exec --interactive motif-db-1 psql "*version_id*) cat "$STUB/schema" ;;
"exec --interactive motif-db-1 psql "*RENAME*) echo "$*" >>"$STUB/docker.log"; rm -f "$STUB/new-database" ;;
"exec --interactive motif-db-1 psql "*) ;;
"inspect --format {{.Config.Image}} motif-db-1") [ -e "$STUB/db-image" ] && cat "$STUB/db-image" ;;
"rm motif-db-1") ;;
"inspect --format {{.Config.Image}}"*) [ -e "$STUB/server-state" ] && cat "$STUB/server-state" ;;
"inspect --format "*) [ -e "$STUB/db-state" ] && cat "$STUB/db-state" ;;
*" up "*" db")
	echo motif_db-data >"$STUB/db-volume"
	sed -n 's/^ *image: \(postgres:.*\)/\1/p' "$MOTIF_INSTALL_TEST_ROOT/etc/motif/compose/compose.yaml" >"$STUB/db-image"
	major=$(sed -n 's/^ *image: postgres:\([0-9]*\).*/\1/p' "$MOTIF_INSTALL_TEST_ROOT/etc/motif/compose/compose.yaml")
	files=$(cat "$STUB/db-files")
	[ -d "$files/$major" ] || { mkdir -p "$files/$major" && touch "$STUB/new-database"; } # as the image does
	[ ! -e "$STUB/up-fails" ] && echo "running healthy 0" >"$STUB/db-state"
	;;
*" up "*)
	case "$*" in *compose.spotify.yaml*) touch "$STUB/spotify-data" ;; esac # Compose makes the volume
	rm -f "$STUB/server-state" "$STUB/new-database" # the server sets it up
	[ ! -e "$STUB/hangup" ] || { rm "$STUB/hangup"; kill -HUP "$PPID"; } # the connection to the machine is lost
	image=$(sed -n "s/^MOTIF_SERVER_IMAGE='\(.*\)'/\1/p" "$MOTIF_INSTALL_TEST_ROOT/etc/motif/env")
	[ ! -e "$STUB/up-fails" ] && [ ! -e "$STUB/services-fail" ] && [ "$image" != "$(cat "$STUB/broken")" ] &&
		echo "$image healthy" >"$STUB/server-state" && echo "running healthy 0" >"$STUB/db-state"
	;;
*"motif-server fingerprint")
	echo "browser certificate SHA-256 (as browsers show it): AB:CD:EF"
	case $(cat "$MOTIF_INSTALL_TEST_ROOT/etc/motif/secrets/browser.crt") in
	secret-* | authority-*) echo "home certificate authority SHA-256 (as devices show it): 12:34:56" ;;
	esac
	;;
*"motif-server public-certificate --wait 6m") cat "$STUB/public-certificate"; grep -q "valid until" "$STUB/public-certificate" ;;
"volume rm "*) ;;
*"motif-server setup-admin") cat "$STUB/setup-admin" >&2; exit 2 ;;
*psql*) cat "$STUB/administrator" ;;
*) echo "docker stub: $*" >&2; exit 99 ;;
esac`,
	"ip": `
case "$*" in
*route*) cat "$STUB/route" ;;
*addr*) echo "2: eth0    inet 192.168.1.77/24 brd 192.168.1.255 scope global eth0" ;;
esac`,
	"ss":        `cat "$STUB/listening"`,
	"getent":    `cat "$STUB/hosts" 2>/dev/null`,
	"sleep":     `[ ! -e "$STUB/db-state-next" ] || mv "$STUB/db-state-next" "$STUB/db-state"`,
	"systemctl": `cat "$STUB/enabled"`,
	"uname":     `case "$1" in -m) cat "$STUB/machine" ;; -s) echo Linux ;; *) echo pi-lounge ;; esac`,
	"id":        `cat "$STUB/uid"`,
	"df":        `echo "Filesystem 1024-blocks Used Available Capacity Mounted on"; echo "/dev/x 1 1 $(cat "$STUB/disk") 1% /"`,
}

// answers of a machine on which the installation succeeds.
var answers = map[string]string{
	"info":               "Debian GNU/Linux 13 (trixie)|/var/lib/docker|[name=apparmor name=seccomp,profile=builtin name=cgroupns]",
	"arch":               "arm64",
	"compose-version":    "2.40.3",
	"containers":         "",
	"project-containers": "",
	"db-volume":          "",
	"setup-admin":        "motif-server setup-admin: input is not a terminal; run it interactively",
	"administrator":      "f",
	"schema":             "9",
	"broken":             "no image",
	"route":              "default via 10.9.0.1 dev wlan0 proto dhcp src 10.9.0.5 metric 600\ndefault via 192.168.1.1 dev eth0 proto dhcp src 192.168.1.20 metric 100",
	"listening":          `LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=1,fd=3))`,
	"enabled":            "enabled",
	"machine":            "aarch64",
	"uid":                "0",
	"disk":               "20971520",
}

// rootMount is the root file system in /proc/self/mountinfo.
const rootMount = "1 0 8:1 / / rw,relatime shared:1 - ext4 /dev/root rw\n"

// machine is one simulated host with a clone of the repository.
type machine struct {
	t                    *testing.T
	root, clone, bin, st string
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	if os.Getuid() != 0 {
		t.Skip("needs root: run it in the toolchain container")
	}
	base := filepath.Join(t.TempDir(), "with space")
	m := &machine{t: t, root: filepath.Join(base, "root"), clone: filepath.Join(base, "clone"), bin: filepath.Join(base, "bin"), st: filepath.Join(base, "stub")}
	for _, d := range []string{m.root + "/etc", m.root + "/run", m.root + "/proc/self", m.bin, m.st, m.clone + "/server/deploy/compose", m.clone + "/server/deploy/install", m.clone + "/server/deploy/monitoring"} {
		if err := os.MkdirAll(d, 0o755); err != nil { // #nosec G301 -- the simulated / of a host.
			t.Fatal(err)
		}
	}
	m.write(m.root+"/motif-install-test-root", "")
	m.write(m.root+"/proc/meminfo", "MemTotal: 4000000 kB\nMemAvailable: 3500000 kB\n")
	m.write(m.root+"/proc/self/mountinfo", rootMount)
	for name, body := range stubs {
		m.write(filepath.Join(m.bin, name), "#!/bin/sh\n"+body+"\n")
	}
	for name, content := range answers {
		m.set(name, content)
	}
	m.set("db-files", filepath.Join(base, "db-files"))
	for _, f := range []string{"install.sh", "backup.sh", "deploy/compose/compose.yaml", "deploy/compose/compose.install.yaml", "deploy/compose/compose.spotify.yaml", "deploy/compose/compose.monitoring.yaml", "deploy/monitoring/scrape.yml", "deploy/monitoring/vector.yaml", "deploy/install/compose.music.yaml", "deploy/install/compose.duckdns.yaml", "deploy/install/db-owner.sql"} {
		m.write(filepath.Join(m.clone, "server", f), read(t, "../../"+f))
	}
	m.write(m.clone+"/server/toolchain.sh", `echo "$*" >>"$STUB/build.log"
[ ! -e "$STUB/build-fails" ] || exit 1
echo "sha256:server-$(wc -l <"$STUB/build.log")" >"$STUB/image-motif-server_local"
echo "sha256:audio-$(wc -l <"$STUB/build.log")" >"$STUB/image-motif-audio_local"
case "$*" in *image:spotify*) echo "sha256:spotify-$(wc -l <"$STUB/build.log")" >"$STUB/image-motif-spotify_local" ;; esac
`)
	m.git("init", "--quiet")
	m.commit()
	return m
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// write holds the fork lock: a test that starts a program at this moment would
// hand it the open file, and running a stub then fails with "text file busy".
func (m *machine) write(path, content string) {
	m.t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil { // #nosec G306 -- the stubs are run.
		m.t.Fatal(err)
	}
}

// set gives a stub another answer.
func (m *machine) set(name, content string) {
	m.t.Helper()
	m.write(filepath.Join(m.st, name), content+"\n")
}

func (m *machine) env() []string {
	return []string{"PATH=" + m.bin + ":" + os.Getenv("PATH"), "STUB=" + m.st, "MOTIF_INSTALL_TEST_ROOT=" + m.root, "HOME=" + m.st}
}

func (m *machine) git(args ...string) {
	m.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", m.clone, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Env = m.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		m.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (m *machine) commit() {
	m.t.Helper()
	m.git("add", ".")
	m.git("commit", "--quiet", "--allow-empty", "-m", "c")
}

// command runs a prepared command and returns its output and exit status.
func (m *machine) command(cmd *exec.Cmd) (string, int) {
	m.t.Helper()
	cmd.Env = append(m.env(), cmd.Env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		m.t.Fatal(err)
	}
	return out.String(), cmd.ProcessState.ExitCode()
}

func (m *machine) install(args ...string) (string, int) {
	m.t.Helper()
	return m.command(exec.Command("dash", append([]string{m.clone + "/server/install.sh"}, args...)...))
}

// terminal runs the script on a terminal with an answer to its question.
func (m *machine) terminal(answer string, args ...string) (string, int) {
	m.t.Helper()
	cmd := exec.Command("script", "--quiet", "--return", "--command", "dash '"+m.clone+"/server/install.sh' "+strings.Join(args, " "), "/dev/null") // #nosec G204 -- fixed arguments.
	cmd.Stdin = strings.NewReader(answer + "\n")
	return m.command(cmd)
}

// installed runs the script and requires success.
func (m *machine) installed(args ...string) string {
	m.t.Helper()
	out, code := m.install(args...)
	if code != 0 {
		m.t.Fatalf("install.sh %v: exit %d\n%s", args, code, out)
	}
	return out
}

// tree lists the simulated host's files with mode, owner and content, and what
// the stubs were told to change.
func (m *machine) tree() string {
	m.t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(m.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == m.root+"/run" {
			return fs.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		uid, gid := owner(info)
		fmt.Fprintf(&b, "%s %s %d:%d", strings.TrimPrefix(path, m.root), info.Mode(), uid, gid)
		if !d.IsDir() && !strings.HasSuffix(path, ".tar") {
			fmt.Fprintf(&b, " %q", read(m.t, path))
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		m.t.Fatal(err)
	}
	for _, line := range strings.Split(m.log("docker.log"), "\n") {
		for _, change := range []string{"tag ", "pull ", "run ", "compose --project-name"} {
			if strings.HasPrefix(line, change) {
				b.WriteString(line + "\n")
			}
		}
	}
	return b.String() + m.log("build.log")
}

func (m *machine) log(name string) string {
	data, err := os.ReadFile(filepath.Join(m.st, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.t.Fatal(err)
	}
	return string(data)
}

func owner(info fs.FileInfo) (uid, gid uint32) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return st.Uid, st.Gid
}

// refused requires exit 2, the message and an unchanged host.
func (m *machine) refused(want string, args ...string) {
	m.t.Helper()
	before := m.tree()
	out, code := m.install(args...)
	if code != 2 || !strings.Contains(out, want) || !strings.Contains(out, "Nothing was changed") {
		m.t.Errorf("exit %d, want 2 and %q:\n%s", code, want, out)
	}
	if after := m.tree(); after != before {
		m.t.Errorf("the refused run changed the host:\n%s\nbefore:\n%s", after, before)
	}
}

func (m *machine) contains(text string, wants ...string) {
	m.t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			m.t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

// Verifies: FR-OPS-001, FR-SEC-005, CON-OPS-001 (every failing check is named, exit 2, nothing changed)
func TestFailedCheckChangesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ stub, answer, want string }{
		"no root":            {"uid", "1000", "needs root"},
		"32-bit":             {"machine", "armv7l", "Linux on armv7l"},
		"32-bit engine":      {"arch", "arm", "not a 64-bit version"},
		"engine down":        {"no-daemon", "", "does not answer"},
		"Docker Desktop":     {"info", "Docker Desktop|/var/lib/docker|[]", "This is Docker Desktop"},
		"rootless":           {"info", "Debian|/var/lib/docker|[name=seccomp name=rootless]", "rootless"},
		"no Compose":         {"compose-version", "", "Compose"},
		"old Compose":        {"compose-version", "v2.24.7", "2.24.7 is too old"},
		"no Buildx":          {"no-buildx", "", "Buildx plugin is missing"},
		"not at boot":        {"enabled", "disabled", "systemctl enable docker"},
		"port 80":            {"listening", `LISTEN 0 511 *:80 *:* users:(("nginx",pid=7,fd=6))`, "TCP port 80 is in use by nginx"},
		"port 443":           {"listening", "LISTEN 0 511 [::]:443 [::]:*", "TCP port 443 is in use by another program"},
		"port 1704":          {"listening", "LISTEN 0 5 192.168.1.20:1704 0.0.0.0:*", "TCP port 1704"},
		"port of a stranger": {"containers", "other|web|0.0.0.0:9443->9443/tcp", "TCP port 9443 is in use by another container"},
		"no network":         {"route", "", "No IPv4 address"},
		"public address":     {"route", "default via 203.0.113.1 dev eth0 src 203.0.113.9", "203.0.113.9 is not a private one"},
		"little disk":        {"disk", "1048576", "Only 1024 MB are free"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			if c.stub == "compose-version" && c.answer == "" {
				m.write(m.st+"/compose-version", "")
			} else {
				m.set(c.stub, c.answer)
			}
			m.refused(c.want)
		})
	}
	t.Run("little memory", func(t *testing.T) {
		m := newMachine(t)
		m.write(m.root+"/proc/meminfo", "MemTotal: 4000000 kB\nMemAvailable: 900000 kB\n")
		m.refused("MB of memory are free")
	})
	t.Run("no clone", func(t *testing.T) {
		m := newMachine(t)
		if err := os.RemoveAll(m.clone + "/.git"); err != nil {
			t.Fatal(err)
		}
		m.refused("is not a git clone")
	})
	t.Run("no Docker", func(t *testing.T) {
		m := newMachine(t)
		// A PATH without the stub, and without a docker of the container.
		if err := os.Remove(m.bin + "/docker"); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("dash", m.clone+"/server/install.sh")
		cmd.Env = []string{"PATH=" + m.bin + ":/usr/bin:/bin"}
		out, code := m.command(cmd)
		if code != 2 {
			t.Errorf("exit %d, want 2", code)
		}
		m.contains(out, "Docker is missing", "https://docs.docker.com/engine/install/", "Nothing was changed")
	})
	t.Run("another run", func(t *testing.T) {
		m := newMachine(t)
		f, err := os.Create(m.root + "/run/motif-install.lock")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		m.refused("Another run")
	})
}

// Verifies: FR-OPS-001 (one run names every failed check)
func TestFailedChecksAreReportedTogether(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("machine", "armv7l")
	m.set("no-buildx", "")
	m.set("listening", "LISTEN 0 5 0.0.0.0:80 0.0.0.0:*\nLISTEN 0 5 0.0.0.0:443 0.0.0.0:*")
	out, code := m.install("--music", "/does/not/exist")
	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	m.contains(out, "armv7l", "Buildx", "TCP port 80", "TCP port 443", "/does/not/exist does not exist")
}

// Verifies: FR-OPS-001 (the role is explicit, an unavailable role or a wrong option changes nothing)
func TestWrongArgumentsChangeNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"--role speaker is not available: this script installs only the server", []string{"--role", "speaker"}},
		{"--role both is not available: this script installs only the server", []string{"--role", "both"}},
		{"--role must be", []string{"--role", "client"}},
		{"--role needs a value", []string{"--role"}},
		{"--music needs a value", []string{"--music", ""}},
		{"--sound-buffer must be", []string{"--sound-buffer", "99"}},
		{"--sound-buffer must be", []string{"--sound-buffer", "10001"}},
		{"--sound-buffer must be", []string{"--sound-buffer", "0400"}},
		{"--sound-buffer must be", []string{"--sound-buffer", "0.4"}},
		{"unknown option --port", []string{"--port", "1"}},
		{"unknown option now", []string{"now"}},
		{"exclude each other", []string{"--music", "/", "--no-music"}},
		{"--address must be", []string{"--address", "https://motif.local"}},
		{"--address must be", []string{"--address", "192.168.1.999"}},
		{"--address must be", []string{"--address", "motif.local:443"}},
		{"--address must be", []string{"--address", "fd00::1"}},
		{"--address must be", []string{"--address", "a'b"}},
		{"--address must be", []string{"--address", "-motif"}},
		{"8.8.8.8 is not a private one", []string{"--address", "8.8.8.8"}},
	} {
		m.refused(c.want, c.args...)
	}
	m.set("uid", "1000")
	if out := m.installed("--help"); !strings.Contains(out, "--allow-public-address") {
		t.Errorf("--help prints %s", out)
	}
}

// Verifies: FR-OPS-002, FR-SEC-005 (state that lost a part is refused with its cause, never completed)
func TestHalfStatesAreRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breakIt func(m *machine)
		want    string
	}{
		"password lost": {func(m *machine) { m.remove("secrets/db-password") }, "its password file"},
		"secrets lost":  {func(m *machine) { m.remove("secrets") }, "The database exists"},
		"half a pair":   {func(m *machine) { m.remove("secrets/browser.key") }, "Only one half of the key pair"},
		"signing key":   {func(m *machine) { m.remove("secrets/hmac.key") }, "Secrets are missing in"},
		"marked as dev": {func(m *machine) { m.write(m.root+"/etc/motif/secrets/DEVELOPMENT-ONLY", "") }, "development keys"},
		"dev password":  {func(m *machine) { m.write(m.root+"/etc/motif/secrets/db-password", "motif-dev-1") }, "development keys"},
		"foreign project": {func(m *machine) {
			m.remove("")
			m.set("db-volume", "")
			m.set("project-containers", "0123456789ab")
		}, "already has a Compose project named motif"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.installed()
			c.breakIt(m)
			m.refused(c.want)
		})
	}
}

func (m *machine) remove(state string) {
	m.t.Helper()
	if err := os.RemoveAll(filepath.Join(m.root, "etc/motif", state)); err != nil {
		m.t.Fatal(err)
	}
}

// Verifies: FR-OPS-002, FR-OPS-003, NFR-SEC-008, FR-AUTH-001, FR-SEC-005 (a first installation: owners
// and modes, the certificate's names, the hand-off, no secret in the output or a command line)
func TestFirstInstallation(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(m.root+"/etc/keep", "")
	out := m.installed("--address", "Music.Home.arpa")
	m.contains(out,
		"role server (the default", "Web address:   https://music.home.arpa\n",
		"Set up each phone and computer once: http://music.home.arpa/trust\n", "  12:34:56\n",
		"  sudo docker compose -p motif exec server /motif-server setup-admin\n",
		"TCP 443", "TCP 80", "TCP 9443", "TCP 1704", "UDP 5353", "firewall was not changed", "bypass ufw",
		"fixed address in your router", "192.168.1.20",
		"works only at this address. https://motif.local may open too", "with --address motif.local.")

	state := m.root + "/etc/motif/"
	for path, want := range map[string]string{ // #nosec G101 -- file modes.
		"": "drwxr-xr-x 0:0", "compose": "drwxr-xr-x 0:0", "secrets": "drwx------ 0:0",
		"env": "-rw-r--r-- 0:0", "release": "-rw-r--r-- 0:0",
		"compose/compose.yaml": "-rw-r--r-- 0:0", "compose/compose.install.yaml": "-rw-r--r-- 0:0",
		"compose/compose.music.yaml": "-rw-r--r-- 0:0", "compose/db-owner.sql": "-rw-r--r-- 0:0",
		"compose/compose.monitoring.yaml": "-rw-r--r-- 0:0", "compose/scrape.yml": "-rw-r--r-- 0:0", "compose/vector.yaml": "-rw-r--r-- 0:0",
		"secrets/browser.crt": "-r-------- 65532:65532", "secrets/browser.key": "-r-------- 65532:65532",
		"secrets/control.crt": "-r-------- 65532:65532", "secrets/control.key": "-r-------- 65532:65532",
		"secrets/hmac.key": "-r-------- 65532:65532", "secrets/db-password": "-r--r----- 65532:999",
	} {
		info, err := os.Stat(state + path)
		if err != nil {
			t.Error(err)
			continue
		}
		uid, gid := owner(info)
		if got := fmt.Sprintf("%s %d:%d", info.Mode(), uid, gid); got != want {
			t.Errorf("/etc/motif/%s is %s, want %s", path, got, want)
		}
	}
	entries, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Errorf("/etc/motif holds %v, want compose, env, release and secrets", entries)
	}

	m.contains(read(t, state+"env"), "MOTIF_PUBLIC_ORIGIN='https://music.home.arpa'\n", "MOTIF_LAN_ADDRESS='192.168.1.20'\n", "MOTIF_SERVER_IMAGE='motif-server:installed-")
	m.contains(read(t, state+"release"), "dirty=no\n", "server_image=sha256:server-1\n", "audio_image=sha256:audio-1\n")
	log := m.log("docker.log")
	m.contains(log, "--hostname pi-lounge", "init --dir /secrets --db-password\n", "--wait")
	if strings.Contains(log, "compose.music.yaml") {
		t.Error("the music mount is there without a folder")
	}
	if !strings.Contains(read(t, state+"secrets/db-password"), "secret-db-password") {
		t.Error("the stub made no recognisable password")
	}
	if strings.Contains(out+log+read(t, state+"env")+read(t, state+"release"), "secret-") {
		t.Error("a secret reached the output, a command line or a file that everybody may read")
	}
}

// Verifies: FR-OPS-003, FR-AUTH-001 (no hand-off without a working command, none needed with an
// administrator)
func TestAdministratorHandOff(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("administrator", "t")
	if out := m.installed(); !strings.Contains(out, "An administrator exists already") || strings.Contains(out, "exec server") {
		t.Errorf("with an administrator:\n%s", out)
	}
	m.set("setup-admin", "usage: motif-server")
	out, code := m.install()
	if code != 1 || !strings.Contains(out, "does not work") || strings.Contains(out, "is running") {
		t.Errorf("with a broken setup-admin: exit %d\n%s", code, out)
	}
}

// Verifies: FR-OPS-002, NFR-SEC-008 (a rerun of the same commit asks and builds nothing, keeps keys and
// settings, and accepts the ports its own containers hold)
func TestRerunKeepsKeysAndSettings(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	music := filepath.Join(filepath.Dir(m.root), "My $HOME music # 1")
	if err := os.Mkdir(music, 0o755); err != nil { // #nosec G301 -- another user must read it.
		t.Fatal(err)
	}
	m.installed("--address", "motif.example", "--music", music)
	m.contains(m.log("docker.log"), "compose/compose.music.yaml")
	before := m.stateFiles()

	m.set("containers", "motif|server|0.0.0.0:80->8080/tcp, 0.0.0.0:443->8443/tcp, 0.0.0.0:9443->9443/tcp\nmotif|audio|0.0.0.0:1704->1704/tcp\nmotif|db|5432/tcp")
	m.set("listening", "LISTEN 0 5 0.0.0.0:80 0.0.0.0:*\nLISTEN 0 5 0.0.0.0:443 0.0.0.0:*\nLISTEN 0 5 0.0.0.0:9443 0.0.0.0:*\nLISTEN 0 5 0.0.0.0:1704 0.0.0.0:*")
	m.set("disk", "1")
	m.contains(m.installed(), "https://motif.example", music)
	if after := m.stateFiles(); after != before {
		t.Errorf("the rerun changed the state:\n%s\nbefore:\n%s", after, before)
	}
	if n := strings.Count(m.log("build.log"), "\n"); n != 1 {
		t.Errorf("%d builds, want 1", n)
	}

	m.contains(m.installed("--address", "192.168.1.20", "--no-music"), "https://192.168.1.20\n", "no folder", "http://192.168.1.20/trust\n")
	if out := m.installed("--address", "motif.local"); strings.Contains(out, "signing in\nfails") || !strings.Contains(out, "Signing in works only at this address.\n") {
		t.Errorf("with the address motif.local:\n%s", out)
	}
	if strings.Contains(read(t, m.root+"/etc/motif/env"), music) {
		t.Error("--no-music kept the folder")
	}
}

// Verifies: FR-OPS-002, CON-AUDIO-001 (the sound buffer is Snapcast's 1000 ms until it is given; a later run keeps it)
func TestSoundBufferOption(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, c := range []struct {
		want string
		args []string
	}{{"1000", nil}, {"400", []string{"--sound-buffer", "400"}}, {"400", nil}} {
		m.installed(c.args...)
		m.contains(read(t, m.root+"/etc/motif/env"), "MOTIF_STREAM_BUFFER_MS='"+c.want+"'\n")
	}
}

func (m *machine) stateFiles() string {
	state, _, _ := strings.Cut(m.tree(), "\n/proc")
	return state
}

// Verifies: FR-OPS-002 (an update names the backup and asks; without an answer nothing changes)
func TestUpdateAsksFirst(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.commit()
	m.refused("are saved first in")

	before := m.tree()
	if out, code := m.terminal("n"); code != 2 || !strings.Contains(out, "Update now?") || m.tree() != before {
		t.Errorf("answer n: exit %d\n%s", code, out)
	}
	if out, code := m.terminal("y"); code != 0 || !strings.Contains(out, "is running") {
		t.Errorf("answer y: exit %d\n%s", code, out)
	}
	m.commit()
	out := m.installed("--yes")
	m.contains(out, "are saved first in")
	if strings.Contains(out, "Update now?") {
		t.Error("--yes asked")
	}
	m.contains(read(t, m.root+"/etc/motif/release"), "server_image=sha256:server-3\n")
}

// Verifies: FR-OPS-002, FR-OPS-003 (an update names the published versions, not only their commits, reminds of the
// speakers and does not repeat the first setup of the phones)
func TestUpdateHandOff(t *testing.T) {
	t.Parallel()
	const setup = "Set up each phone and computer once"
	m := newMachine(t)
	m.set("administrator", "t")
	m.git("tag", "v1.0.0")
	m.contains(m.installed(), "Version:  1.0.0, commit ", setup)
	m.commit()
	m.git("tag", "v1.1.0")
	out := m.installed("--yes")
	m.contains(out, "Version:  1.1.0, commit ", "installed server (1.0.0, commit ", "/trust\n", "server /motif-server fingerprint\n", "new speaker package")
	if strings.Contains(out, setup) {
		t.Errorf("the update repeats the first setup:\n%s", out)
	}
	// A state between two versions has no number, and a new address needs the setup again.
	m.commit()
	m.contains(m.installed("--yes", "--address", "music.home.arpa"), "Version:  commit ", setup)
}

// Verifies: CON-OPS-001 (a successful update removes the images of earlier commits, except one that a
// container uses; a failed one and other images leave them)
func TestUpdateRemovesEarlierImages(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	images := func() []string {
		var names []string
		found, err := filepath.Glob(m.st + "/image-*_installed-*")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			names = append(names, strings.TrimPrefix(filepath.Base(f), "image-"))
		}
		return names
	}
	m.installed()
	old := images()
	if len(old) != 2 {
		t.Fatalf("images %v, want the server's and the audio one", old)
	}
	m.set("image-motif-other_installed-x", "")
	m.commit()
	m.set("up-fails", "")
	if _, code := m.install("--yes"); code != 1 || len(images()) != 5 {
		t.Errorf("failed update: exit %d, images %v", code, images())
	}
	if err := os.Remove(m.st + "/up-fails"); err != nil {
		t.Fatal(err)
	}
	m.set("image-"+old[0]+"-used", "") // old[0] is the audio image
	m.installed("--yes")
	left := images()
	if !slices.Contains(left, old[0]) || slices.Contains(left, old[1]) || !slices.Contains(left, "motif-other_installed-x") || len(left) != 5 {
		t.Errorf("images after the update %v, before %v", left, old)
	}
}

// Verifies: FR-OPS-002, CON-OPS-001 (a failed step exits 1; a failed build leaves the installation as it
// was, failed key creation starts nothing)
func TestFailureOnTheWay(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("init-fails", "")
	if out, code := m.install(); code != 1 || !strings.Contains(out, "No service was started") || strings.Contains(m.log("docker.log"), " up ") {
		t.Errorf("failed init: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(m.root + "/etc/motif/secrets"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("failed init left secrets: %v", err)
	}
	if err := os.Remove(m.st + "/init-fails"); err != nil {
		t.Fatal(err)
	}
	m.installed()

	m.commit()
	before := m.stateFiles()
	m.set("build-fails", "")
	if out, code := m.install("--yes"); code != 1 || !strings.Contains(out, "installation was not changed") || m.stateFiles() != before {
		t.Errorf("failed build: exit %d\n%s", code, out)
	}
	if err := os.Remove(m.st + "/build-fails"); err != nil {
		t.Fatal(err)
	}
	m.set("up-fails", "")
	release := read(t, m.root+"/etc/motif/release")
	if out, code := m.install("--yes"); code != 1 || !strings.Contains(out, "Going back failed too") {
		t.Errorf("failed start: exit %d\n%s", code, out)
	}
	if read(t, m.root+"/etc/motif/release") != release {
		t.Error("a commit that did not start is recorded as the installed one")
	}
	m.refused("are saved first") // the new commit still asks
	m.git("checkout", "--quiet", "HEAD~1")
	m.refused("are saved first") // and so does the way back: the database may be migrated
	m.git("checkout", "--quiet", "-")
	if err := os.Remove(m.st + "/up-fails"); err != nil {
		t.Fatal(err)
	}
	m.installed("--yes")
	m.contains(m.installed(), "is running") // now it is installed: no question
}

const deleteDatabase = "docker volume rm motif_db-data"

// release makes the clone's next commit one that publishes images with the
// digests of the given digit.
func (m *machine) release(digit string) {
	m.t.Helper()
	digest := "@sha256:" + strings.Repeat(digit, 64)
	m.write(m.clone+"/server/deploy/install/release-images",
		"# images\nversion=0."+digit+".0\nserver=ghcr.io/x/motif-server"+digest+"\naudio=ghcr.io/x/motif-audio"+digest+"\nspotify=ghcr.io/x/motif-spotify"+digest+"\n")
	m.commit()
}

// Verifies: FR-OPS-005, CON-OPS-001 (a published commit downloads its images by digest instead of building
// them, needs neither Buildx nor the space of a build, and keeps no second name of an image)
func TestReleaseDownloadsItsImages(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.release("1")
	m.set("no-buildx", "")
	m.set("disk", "4194304")
	m.write(m.root+"/proc/meminfo", "MemTotal: 1000000 kB\nMemAvailable: 500000 kB\n")
	m.contains(m.installed(), "Downloading the images")
	one := strings.Repeat("1", 64)
	m.contains(m.log("docker.log"), "pull ghcr.io/x/motif-server@sha256:"+one, "pull ghcr.io/x/motif-audio@sha256:"+one)
	m.contains(read(t, m.root+"/etc/motif/release"), "server_image=sha256:"+one+"\n", "audio_image=sha256:"+one+"\n")
	if left, err := filepath.Glob(m.st + "/image-ghcr*"); err != nil || len(left) != 0 || m.log("build.log") != "" {
		t.Errorf("kept names %v (%v), builds %q", left, err, m.log("build.log"))
	}

	m.set("pull-fails", "")
	if out := m.installed(); strings.Contains(out, "Downloading") { // a rerun has them already
		t.Errorf("the rerun downloaded:\n%s", out)
	}
	m.oldPair() // the downloaded image replaces it, before it has its installed name
	m.release("2")
	before := m.stateFiles()
	if out, code := m.install("--yes"); code != 1 || !strings.Contains(out, "installation was not changed") || m.stateFiles() != before {
		t.Errorf("failed download: exit %d\n%s", code, out)
	}
	if err := os.Remove(m.st + "/pull-fails"); err != nil {
		t.Fatal(err)
	}
	m.installed("--yes")
	m.contains(read(t, m.root+"/etc/motif/release"), "server_image=sha256:"+strings.Repeat("2", 64)+"\n")
	m.contains(m.log("docker.log"), "ghcr.io/x/motif-server@sha256:"+strings.Repeat("2", 64)+" init --dir /secrets\n")
	m.contains(m.browserPair(), "authority-browser.key")
	m.set("disk", "1048576")
	m.release("3")
	m.refused("Downloading needs 3072 MB")
}

// Verifies: FR-OPS-005 (everything that is not exactly the published commit is built, and a name without a
// digest is refused)
func TestOnlyThePublishedCommitDownloads(t *testing.T) {
	t.Parallel()
	builds := func(m *machine, what string, args ...string) {
		t.Helper()
		if m.contains(m.installed(append(args, "--yes")...), "Building the images"); strings.Contains(m.log("docker.log"), "pull ghcr") {
			t.Errorf("%s: downloaded", what)
		}
	}
	m := newMachine(t)
	m.release("1")
	builds(m, "--build", "--build")
	m.commit()
	builds(m, "a later commit")
	m.release("2")
	m.write(m.clone+"/server/toolchain.sh", read(t, m.clone+"/server/toolchain.sh")+"\n")
	builds(m, "a local change")

	m = newMachine(t)
	m.write(m.clone+"/server/deploy/install/release-images", "server=ghcr.io/x/motif-server:0.1.0\naudio=ghcr.io/x/motif-audio:0.1.0\n")
	m.commit()
	m.refused("does not name its images by digest")
}

// PostgreSQL sets up an empty volume only once, so a first start that was cut
// off fails in every later run.
//
// Verifies: FR-OPS-002 (a half set up database is named with the way out, nothing deletes it, and the
// advice never appears for a database that worked)
func TestInterruptedFirstStart(t *testing.T) {
	t.Parallel()
	const cause = "only half set up"
	for name, c := range map[string]struct {
		state, next string
		advice      bool
	}{
		"role missing":              {"running unhealthy 0", "", true},
		"container keeps ending":    {"restarting starting 3", "", true},
		"broken after a wait":       {"running starting 0", "running unhealthy 0", true},
		"usable after a wait":       {"running starting 0", "running healthy 0", false},
		"still starting":            {"running starting 0", "", false},
		"the container never ran":   {"created none 0", "", false},
		"there is not even a trace": {"", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.set("up-fails", "")
			if c.state != "" {
				m.set("db-state", c.state)
			}
			if c.next != "" {
				m.set("db-state-next", c.next)
			}
			for range 2 {
				out, code := m.install("--address", "music.home.arpa")
				if code != 1 || strings.Contains(out, deleteDatabase) != c.advice || strings.Contains(out, cause) != c.advice || strings.Contains(out, "saved first") {
					t.Fatalf("exit %d, advice wanted: %v\n%s", code, c.advice, out)
				}
				if c.advice {
					m.contains(out, "sudo docker compose -p motif down\n", "sudo '"+m.clone+"/server/install.sh'\n", "no account exists")
				}
			}
			if strings.Contains(m.log("docker.log"), "volume rm") {
				t.Error("the script deleted the database")
			}
			keys := read(t, m.root+"/etc/motif/secrets/browser.crt")
			if err := os.Remove(m.st + "/up-fails"); err != nil {
				t.Fatal(err)
			}
			if c.advice {
				m.set("db-volume", "") // the advice was followed
			}
			m.contains(m.installed(), "https://music.home.arpa\n")
			if read(t, m.root+"/etc/motif/secrets/browser.crt") != keys {
				t.Error("the keys were replaced")
			}
		})
	}
	// The server may have run from the moment its start began: whoever loses the
	// connection then can create accounts before the script runs again.
	for name, stub := range map[string]string{"connection lost while the services start": "hangup", "another service failed": "services-fail"} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.set(stub, "")
			if out, code := m.install(); code != 1 {
				t.Fatalf("exit %d\n%s", code, out)
			}
			m.set("up-fails", "")
			m.set("db-state", "running unhealthy 0")
			if out, code := m.install(); code != 1 || strings.Contains(out, deleteDatabase) || strings.Contains(out, cause) {
				t.Errorf("exit %d\n%s", code, out)
			}
			m.commit()
			m.set("db-state", "exited none 0")
			m.refused("are saved first") // another commit asks first
		})
	}
	t.Run("a database that worked", func(t *testing.T) {
		m := newMachine(t)
		m.installed()
		m.set("up-fails", "")
		m.set("db-state", "running unhealthy 0")
		// Each time with less of the settings: a doubt counts as data.
		for _, lost := range []string{"nothing", "release", "env"} {
			m.remove(lost)
			if out, code := m.install("--yes"); code != 1 || strings.Contains(out, deleteDatabase) {
				t.Errorf("without %s: exit %d\n%s", lost, code, out)
			}
		}
	})
}

// Verifies: FR-DISC-006, FR-OPS-001 (an address that the machine no longer has is a failed check with the
// command that repairs it)
func TestAddressTheMachineDoesNotHave(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	music := t.TempDir()
	if err := os.Chmod(music, 0o755); err != nil { // #nosec G302 -- another user must read it.
		t.Fatal(err)
	}
	m.installed("--address", "192.168.1.20", "--music", music)
	m.set("route", "default via 192.168.1.1 dev eth0 src 192.168.1.30")
	again := "sudo '" + m.clone + "/server/install.sh'"
	m.refused("does not have the address 192.168.1.20 (kept from an earlier run); its address is 192.168.1.30. Run: " + again + " --address 192.168.1.30\n")
	m.refused("192.168.1.21 (given with --address); its address is 192.168.1.30. Run: "+again+" --music '"+music+"' --address 192.168.1.30\n",
		"--address", "192.168.1.21", "--music", music)
	m.contains(m.installed("--address", "192.168.1.30"), "https://192.168.1.30\n")
	m.contains(m.installed("--address", "192.168.1.77"), "https://192.168.1.77\n") // its second address
}

// Verifies: FR-OPS-001 (local changes are allowed and named)
func TestUncommittedChangesAreNamed(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(m.clone+"/server/extra", "")
	for range 2 {
		m.contains(m.installed("--yes"), "local changes that are not committed")
	}
	m.contains(read(t, m.root+"/etc/motif/release"), "dirty=yes\n")
	if n := strings.Count(m.log("build.log"), "\n"); n != 2 {
		t.Errorf("%d builds, want one per run", n)
	}
}

// Verifies: FR-SEC-005 (the music folder must be readable for the server's user; its files are not
// changed)
func TestMusicFolderChecks(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	home := filepath.Join(filepath.Dir(m.root), "home")
	for path, mode := range map[string]fs.FileMode{"open": 0o755, "closed": 0o750, "it's": 0o755, "new\nline": 0o755} {
		if err := os.MkdirAll(filepath.Join(home, path), mode); err != nil {
			t.Fatal(err)
		}
	}
	m.refused("cannot read the music folder", "--music", home+"/closed")
	m.refused("holds a quote", "--music", home+"/it's")
	m.refused("control character", "--music", home+"/new\nline")
	m.refused("whole file system", "--music", "/")
	// Only the folder is mounted, so a closed folder above it does not matter.
	if err := os.Chmod(home, 0o700); err != nil { // #nosec G302 -- a folder needs its search bit.
		t.Fatal(err)
	}
	m.installed("--music", home+"/open")
	if err := os.Remove(home + "/open"); err != nil {
		t.Fatal(err)
	}
	m.refused("of the earlier installation is gone")
}

// Verifies: FR-DISC-006, NFR-SEC-008 (a certificate restored from a backup recreates the containers that
// mounted the old file, an unchanged one does not)
func TestReplacedCertificateRecreatesItsUsers(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	env := m.root + "/etc/motif/env"
	before := read(t, env)
	m.installed()
	if read(t, env) != before {
		t.Error("the certificate's checksum changed without a new certificate")
	}
	m.write(m.root+"/etc/motif/secrets/browser.crt", "restored")
	m.installed()
	if read(t, env) == before {
		t.Error("a replaced certificate left the settings as they were")
	}
}

// Verifies: FR-DISC-006 (a machine named motif is installed, with a warning about the shared name)
func TestMachineNamedLikeTheServerIsWarned(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(m.bin+"/uname", "#!/bin/sh\ncase \"$1\" in -m) echo aarch64 ;; -s) echo Linux ;; *) echo motif ;; esac\n")
	m.contains(m.installed(), "Warning: this machine is named motif")
}

// Verifies: FR-SEC-005 (a public address needs the explicit option)
func TestPublicAddressNeedsTheOption(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("route", "default via 203.0.113.1 dev eth0 src 203.0.113.9")
	m.contains(m.installed("--allow-public-address"), "https://203.0.113.9\n")
}

// Verifies: FR-DISC-006 (without a source address in the route the interface's address counts)
func TestAddressOfTheDefaultInterface(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("route", "default via 192.168.1.1 dev eth0")
	m.contains(m.installed(), "https://192.168.1.77\n")
}

// Verifies: CON-OPS-007 (a toolchain run as root hands its files to the owner of the checkout, or to a
// preset user)
func TestToolchainRunAsRootKeepsTheOwner(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(m.bin+"/docker", `#!/bin/sh
case "$1" in
info) echo Debian ;;
volume) echo /tmp ;;
compose) echo "owner $MOTIF_HOST_UID:$MOTIF_HOST_GID" ;;
esac
`)
	m.write(m.clone+"/server/toolchain.sh", read(t, "../../toolchain.sh"))
	if err := os.Chown(m.clone, 1234, 2345); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		env  []string
		want string
	}{
		{nil, "owner 1234:2345\n"},
		{[]string{"MOTIF_HOST_UID=7", "MOTIF_HOST_GID=8"}, "owner 7:8\n"},
	} {
		cmd := exec.Command("dash", m.clone+"/server/toolchain.sh", "true")
		cmd.Env = slices.Concat(c.env, []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*"})
		if out, code := m.command(cmd); code != 0 || out != c.want {
			t.Errorf("exit %d, %q, want %q", code, out, c.want)
		}
	}
}

// mounted puts a file system on folder in the simulated mount table.
func (m *machine) mounted(folder, kind, source string) {
	m.t.Helper()
	escape := strings.NewReplacer(" ", `\040`, "#", `\043`)
	m.write(m.root+"/proc/self/mountinfo", rootMount+
		"2 1 0:9 / "+escape.Replace(folder)+" rw shared:2 - autofs systemd-1 rw\n"+
		"3 1 0:10 / "+escape.Replace(folder)+" rw,nosuid shared:3 master:1 - "+kind+" "+escape.Replace(source)+" rw\n")
}

// sharedFolder makes a folder below parent, a place of the real file system
// tree, for the test.
func sharedFolder(t *testing.T, parent string, mode fs.FileMode) string {
	t.Helper()
	dir, err := os.MkdirTemp(parent, "motif $HOME test ")
	if err != nil {
		t.Skipf("no test folder in %s: %v", parent, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

// project returns the Compose project that the real Docker Compose makes of the
// installed files and the named overrides, or skips without Compose.
func (m *machine) project(overrides ...string) []byte {
	m.t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		m.t.Skipf("no Docker Compose: %v", err)
	}
	dir := m.root + "/etc/motif/"
	args := []string{"compose", "--project-name", "motif", "--env-file", dir + "env", "-f", dir + "compose/compose.yaml", "-f", dir + "compose/compose.install.yaml"}
	for _, o := range overrides {
		args = append(args, "-f", dir+"compose/"+o)
	}
	cmd := exec.Command("docker", append(args, "config", "--format", "json")...) // #nosec G204 -- fixed arguments.
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	data, err := cmd.Output()
	if err != nil {
		m.t.Fatalf("docker compose config: %v\n%s", err, &errOut)
	}
	return bytes.ReplaceAll(data, []byte("$$"), []byte("$")) // the output is a Compose file again
}

// render returns the music mounts of the server in the installed project.
func (m *machine) render(music bool) []composeMount {
	m.t.Helper()
	var overrides []string
	if music {
		overrides = []string{"compose.music.yaml"}
	}
	var c struct {
		Services map[string]struct {
			Volumes []composeMount `json:"volumes"`
		} `json:"services"`
	}
	if err := json.Unmarshal(m.project(overrides...), &c); err != nil {
		m.t.Fatal(err)
	}
	return slices.DeleteFunc(c.Services["server"].Volumes, func(v composeMount) bool { return v.Type != "bind" })
}

type composeMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
	Bind     struct {
		Propagation string `json:"propagation"`
	} `json:"bind"`
}

// Verifies: FR-AUDIO-015, FR-OPS-002 (a folder on another disk or share is mounted through the parent of
// its mount point, so that a missing disk cannot keep the server from starting; system folders never
// are; the output names the path and source to type)
func TestMusicOnAnotherMount(t *testing.T) {
	t.Parallel()
	const restart = "docker compose -p motif restart server"
	for name, c := range map[string]struct {
		parent string
		mode   fs.FileMode // of the parent
		folder string      // below the mount point
		kind   string      // "" is the root file system
		direct bool        // the folder itself is mounted
		wants  []string
	}{
		"root file system":            {"/mnt", 0o755, "", "", true, []string{"Type:  Folder on the server"}},
		"a share":                     {"/mnt", 0o755, "", "cifs", false, []string{"Type:                   NAS share", "Expected mount source:  //nas/my music#1\n"}},
		"a folder in a share":         {"/srv", 0o755, "/rock & pop", "nfs4", false, []string{"Type:  Folder on the server"}},
		"a disk":                      {"/media", 0o755, "", "ext4", false, []string{"Type:  Folder on the server", "name a folder on the disk"}},
		"a folder on a disk":          {"/media", 0o755, "/songs", "ext4", false, []string{"Type:  Folder on the server"}},
		"a desktop's private folder":  {"/media", 0o700, "/songs", "ext4", true, []string{"Type:  Folder on the server", restart}},
		"a disk in a home folder":     {"/home", 0o755, "/songs", "ext4", true, []string{restart}},
		"a share in a system folder":  {"/var/tmp", 0o755, "/songs", "nfs", true, []string{restart, "Expected mount source:  //nas/my music#1\n"}},
		"a share that vanishes early": {"/run", 0o755, "", "cifs", true, []string{restart, "Expected mount source:"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			parent := sharedFolder(t, c.parent, c.mode)
			mount := parent + "/disk 1"
			music := mount + c.folder
			if err := os.MkdirAll(music, 0o755); err != nil { // #nosec G301 -- another user must read it.
				t.Fatal(err)
			}
			if c.kind != "" {
				m.mounted(mount, c.kind, "//nas/my music#1")
			}
			want := composeMount{Type: "bind", Source: parent, Target: "/srv/motif-music", ReadOnly: true}
			path := "/srv/motif-music/disk 1" + c.folder
			if c.direct {
				want.Source, path = music, "/srv/motif-music"
			}
			want.Bind.Propagation = "rslave"

			out := m.installed("--music", music)
			m.contains(out, append(c.wants, " "+path+"\n")...)
			if strings.Contains(out, restart) != slices.Contains(c.wants, restart) || strings.Contains(out, "read-only (option ro)") {
				t.Errorf("a warning is missing or too much:\n%s", out)
			}
			if got := m.render(true); len(got) != 1 || got[0] != want {
				t.Errorf("mounts %+v, want %+v", got, want)
			}

			if c.direct {
				return
			}
			// The disk is missing in a later run: the path in the server must not change silently.
			m.write(m.root+"/proc/self/mountinfo", rootMount)
			m.refused("is not mounted")
			m.contains(m.installed("--music", music), "Path:  /srv/motif-music\n")
		})
	}
	t.Run("no folder", func(t *testing.T) {
		m := newMachine(t)
		if out := m.installed(); strings.Contains(out, "Your music") {
			t.Errorf("a path without a folder:\n%s", out)
		}
		if got := m.render(false); len(got) != 0 {
			t.Errorf("mounts %+v, want none", got)
		}
	})
	t.Run("writable for everybody", func(t *testing.T) {
		m := newMachine(t)
		music := sharedFolder(t, "/mnt", 0o777)
		m.mounted(music, "ext4", "/dev/sda1")
		m.contains(m.installed("--music", music), "read-only (option ro)")
	})
}
