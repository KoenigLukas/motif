// Package deploy holds only tests: they check that the deployment files keep
// the pins and settings other code relies on.
package deploy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type composeFile struct {
	Services map[string]struct {
		Image      string `yaml:"image"`
		PullPolicy string `yaml:"pull_policy"`
	} `yaml:"services"`
}

func readCompose(t *testing.T) composeFile {
	t.Helper()
	data, err := os.ReadFile("compose/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c composeFile
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// postgresImage returns the PostgresImage constant of storetest. The package
// builds only with the integration tag, so its source is parsed instead.
func postgresImage(t *testing.T) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../internal/store/storetest/storetest.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			v := s.(*ast.ValueSpec) //nolint:forcetypeassert // const specs are value specs.
			if len(v.Names) == 1 && v.Names[0].Name == "PostgresImage" && len(v.Values) == 1 {
				lit, ok := v.Values[0].(*ast.BasicLit)
				if !ok {
					t.Fatal("PostgresImage is not a string literal")
				}
				img, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
		}
	}
	t.Fatal("no PostgresImage constant in storetest.go")
	return ""
}

// Verifies: CON-SYS-003 (the integration tests use the PostgreSQL image of the Compose file, ADR 0008,
// ADR 0019)
func TestPostgresPinMatchesIntegrationTests(t *testing.T) {
	db := readCompose(t).Services["db"].Image
	if want := postgresImage(t); db != want {
		t.Errorf("compose.yaml db image %q, storetest.PostgresImage %q: update both together", db, want)
	}
	if !regexp.MustCompile(`^postgres:[0-9.]+@sha256:[0-9a-f]{64}$`).MatchString(db) {
		t.Errorf("db image %q is not pinned by tag and digest", db)
	}
}

// Verifies: CON-OPS-001 (the server image is installed, never pulled at runtime)
func TestServerImageNeverPulled(t *testing.T) {
	if p := readCompose(t).Services["server"].PullPolicy; p != "never" {
		t.Errorf("server pull_policy = %q, want never", p)
	}
}

// Verifies: NFR-SEC-005 (an accepted critical finding names the advisory, a reason and an expiry of at
// most 90 days, ADR 0018)
func TestTrivyIgnoreEntries(t *testing.T) {
	data, err := os.ReadFile(".trivyignore")
	if err != nil {
		t.Fatal(err)
	}
	checkTrivyIgnore(t, string(data), time.Now())

	// The check itself.
	now := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	for name, content := range map[string]string{
		"no reason":      "CVE-2026-0001 exp:2026-12-01\n",
		"no expiry":      "# reason\nCVE-2026-0001\n",
		"expiry too far": "# reason\nCVE-2026-0001 exp:2027-03-01\n",
		"bad date":       "# reason\nCVE-2026-0001 exp:2026-13-01\n",
	} {
		ft := &fakeT{}
		checkTrivyIgnore(ft, content, now)
		if !ft.failed {
			t.Errorf("%s: accepted %q", name, content)
		}
	}
	ft := &fakeT{}
	checkTrivyIgnore(ft, "# not reachable: reason\nCVE-2026-0001 exp:2027-02-17\n", now)
	if ft.failed {
		t.Error("a valid entry was refused")
	}
}

type errorReporter interface {
	Helper()
	Errorf(format string, args ...any)
}

type fakeT struct{ failed bool }

func (*fakeT) Helper()                 {}
func (f *fakeT) Errorf(string, ...any) { f.failed = true }

var trivyEntry = regexp.MustCompile(`^(\S+) exp:(\d{4}-\d{2}-\d{2})$`)

func checkTrivyIgnore(t errorReporter, content string, now time.Time) {
	t.Helper()
	reason := false
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			reason = false
		case strings.HasPrefix(line, "#"):
			reason = strings.TrimSpace(strings.TrimPrefix(line, "#")) != ""
		default:
			m := trivyEntry.FindStringSubmatch(line)
			if m == nil {
				t.Errorf(".trivyignore line %d %q: want \"<advisory> exp:<YYYY-MM-DD>\"", i+1, line)
				continue
			}
			if !reason {
				t.Errorf(".trivyignore line %d: %s has no reason comment above it", i+1, m[1])
			}
			exp, err := time.Parse(time.DateOnly, m[2])
			if err != nil {
				t.Errorf(".trivyignore line %d: %v", i+1, err)
				continue
			}
			if exp.After(now.AddDate(0, 0, 90)) {
				t.Errorf(".trivyignore line %d: %s expires %s, more than 90 days ahead", i+1, m[1], m[2])
			}
		}
	}
}

// fromLines returns the FROM lines of a Dockerfile.
func fromLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.EqualFold(f[0], "FROM") {
			from = append(from, strings.TrimSpace(line))
		}
	}
	return from
}

// Verifies: CON-OPS-007 (the Go toolchain container runs the Go version of go.mod, pinned by digest,
// ADR 0036, ADR 0040)
func TestToolchainImageMatchesGoMod(t *testing.T) {
	mod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^toolchain go([0-9]+\.[0-9]+\.[0-9]+)\s*$`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no toolchain go<version> line")
	}
	goVersion := string(m[1])

	from := fromLines(t, "../toolchain/Dockerfile")
	docker := regexp.MustCompile(`^FROM docker:[0-9.]+-cli@sha256:[0-9a-f]{64} AS docker-cli$`)
	golang := regexp.MustCompile(`^FROM golang:` + regexp.QuoteMeta(goVersion) + `-bookworm@sha256:[0-9a-f]{64}$`)
	if len(from) != 2 || !docker.MatchString(from[0]) || !golang.MatchString(from[1]) {
		t.Errorf("toolchain/Dockerfile FROM lines %q, want %s then %s: bump go.mod's toolchain line and the golang image together",
			from, docker, golang)
	}
}

// Verifies: NFR-SEC-005 (the base image is a literal, digest-pinned FROM that Dependabot bumps and the
// image job scans, ADR 0018)
func TestDockerfileBaseIsPinnedLiteral(t *testing.T) {
	from := fromLines(t, "Dockerfile")
	re := regexp.MustCompile(`^FROM gcr\.io/distroless/static-debian13:nonroot@sha256:[0-9a-f]{64}$`)
	if len(from) != 1 || !re.MatchString(from[0]) {
		t.Errorf("FROM lines %q, want exactly one matching %s", from, re)
	}
}

// Verifies: ADR 0027 (the stack-control image uses the server's pinned base)
func TestStackControlImageBaseMatchesServer(t *testing.T) {
	if sc, server := fromLines(t, "stackcontrol.Dockerfile"), fromLines(t, "Dockerfile"); !slices.Equal(sc, server) {
		t.Errorf("stackcontrol.Dockerfile FROM lines %q, want the server's %q", sc, server)
	}
}

// Verifies: ADR 0027, ADR 0019 (the node-sim image uses the server image's pinned base and runs as the
// non-root user; its control interface, which has no authentication, is published on 127.0.0.1 only)
func TestNodeSimImageAndControlPort(t *testing.T) {
	if sim, server := fromLines(t, "node-sim.Dockerfile"), fromLines(t, "Dockerfile"); !slices.Equal(sim, server) {
		t.Errorf("node-sim.Dockerfile FROM lines %q, want the server's %q", sim, server)
	}
	data, err := os.ReadFile("node-sim.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^USER 65532:65532\r?$`).Match(data) {
		t.Error("node-sim.Dockerfile does not run as 65532:65532")
	}
	raw, err := os.ReadFile("compose/compose.sim.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Services map[string]struct {
			Profiles []string `yaml:"profiles"`
			Ports    []string `yaml:"ports"`
			Networks []string `yaml:"networks"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	sim, ok := c.Services["node-sim"]
	if !ok {
		t.Fatal("compose.sim.yaml has no node-sim service")
	}
	if !slices.Equal(sim.Profiles, []string{"sim"}) {
		t.Errorf("node-sim profiles %v, want [sim]", sim.Profiles)
	}
	for _, p := range sim.Ports {
		if !strings.HasPrefix(p, "127.0.0.1:") {
			t.Errorf("node-sim publishes %q, want 127.0.0.1 only", p)
		}
	}
	if len(sim.Ports) == 0 || slices.Contains(sim.Networks, "database") {
		t.Errorf("node-sim ports %v, networks %v: want the control port and no database network", sim.Ports, sim.Networks)
	}
}

// Verifies: ADR 0027 (the lab node relay image uses the server's pinned base and runs as the non-root
// user)
func TestNodeRelayImageBaseMatchesServer(t *testing.T) {
	if nr, server := fromLines(t, "noderelay.Dockerfile"), fromLines(t, "Dockerfile"); !slices.Equal(nr, server) {
		t.Errorf("noderelay.Dockerfile FROM lines %q, want the server's %q", nr, server)
	}
	data, err := os.ReadFile("noderelay.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^USER 65532:65532\r?$`).Match(data) {
		t.Error("noderelay.Dockerfile does not run as 65532:65532")
	}
}

// readFile returns the content of a deployment file.
// Verifies: FR-AUDIO-004 (the Spotify image builds its program with the audio image's Go stage, runs on
// that image's pinned Debian base as the unprivileged user, and Soloist, which Spotify forbids to redistribute, is neither copied nor
// downloaded into it, ADR 0082)
func TestSpotifyImagePins(t *testing.T) {
	if from, want := fromLines(t, "spotify.Dockerfile"), fromLines(t, "audio.Dockerfile"); !slices.Equal(from, want) {
		t.Errorf("spotify.Dockerfile FROM lines %q, want audio.Dockerfile's %q", from, want)
	}
	df := readFile(t, "spotify.Dockerfile")
	if !regexp.MustCompile(`(?m)^USER 65532:65532\r?$`).MatchString(df) {
		t.Error("spotify.Dockerfile does not run as 65532:65532")
	}
	allowed := []string{
		"COPY go.mod go.sum ./", "COPY cmd/motif-spotify/ ./cmd/motif-spotify/", "COPY internal/ ./internal/",
		"COPY --from=build --chmod=0555 /out/motif-spotify /usr/local/bin/motif-spotify",
		"COPY deploy/speaker-logs/.keep dis[t]/license[s]/* /licenses/",
	}
	for _, line := range strings.Split(df, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ADD ") || strings.HasPrefix(line, "COPY ") && !strings.HasPrefix(line, "COPY deploy/spotify/") && !slices.Contains(allowed, line) {
			t.Errorf("spotify.Dockerfile brings in more than its program and configuration: %s", line)
		}
	}
	if m := regexp.MustCompile(`(?i)spotifycdn|\b(curl|wget)\b`).FindString(df); m != "" {
		t.Errorf("spotify.Dockerfile downloads something (%s)", m)
	}
}

// Verifies: FR-AUDIO-004 (the build context of the Spotify image
// holds every package of its program, so it builds where the tests pass)
func TestSpotifyImageContextHoldsItsPackages(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "../cmd/motif-spotify").Output()
	if err != nil {
		t.Fatal(err)
	}
	ignore := readFile(t, "spotify.Dockerfile.dockerignore")
	for _, pkg := range strings.Fields(string(out)) {
		dir, own := strings.CutPrefix(pkg, "github.com/KoenigLukas/motif/server/internal/")
		if !own {
			continue
		}
		top, _, _ := strings.Cut(dir, "/")
		if !strings.Contains(ignore, "\n!internal/"+top+"/\n") {
			t.Errorf("spotify.Dockerfile.dockerignore leaves out internal/%s", top)
		}
	}
}

// Verifies: FR-AUDIO-004, NFR-SEC-005 (the fake Soloist of the test stacks is mounted read-only and in no
// image, its control, which has no authentication, is published on 127.0.0.1 only, and Spotify's address
// for covers leads to the fake)
func TestFakeSpotifyStaysInTheTests(t *testing.T) {
	var c struct {
		Services map[string]struct {
			Image   string `yaml:"image"`
			Volumes []struct {
				Source   string `yaml:"source"`
				ReadOnly bool   `yaml:"read_only"`
			} `yaml:"volumes"`
			Ports      []string `yaml:"ports"`
			ExtraHosts []string `yaml:"extra_hosts"`
		} `yaml:"services"`
	}
	raw := strings.ReplaceAll(readFile(t, "compose/compose.fakespotify.yaml"), "!reset ", "")
	if err := yaml.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	s := c.Services["spotify"]
	if s.Image != "" || len(s.Volumes) != 1 || s.Volumes[0].Source != "../../dist/fakesoloist" || !s.Volumes[0].ReadOnly {
		t.Errorf("image %q, volumes %+v: want the image of compose.spotify.yaml with the fake mounted read-only", s.Image, s.Volumes)
	}
	if len(s.Ports) != 1 || !strings.HasPrefix(s.Ports[0], "127.0.0.1:") || !slices.Equal(s.ExtraHosts, []string{"i.scdn.co:127.0.0.1"}) {
		t.Errorf("ports %v, extra hosts %v", s.Ports, s.ExtraHosts)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// stages returns the Go stage (first FROM line) and the Debian stage (last FROM line) of a two-stage
// Dockerfile.
func stages(t *testing.T, dockerfile string) (golang, debian string) {
	t.Helper()
	from := fromLines(t, dockerfile)
	if len(from) != 2 {
		t.Fatalf("%s FROM lines %q, want a Go stage and a Debian stage", dockerfile, from)
	}
	return from[0], from[1]
}

// Verifies: CON-AUDIO-001, FR-AUDIO-003, FR-AUDIO-015, NFR-AUDIO-004 (the audio image builds the decoder
// with the toolchain's Go image, runs on the receiver's pinned Debian base with snapserver 0.31.0 and
// FFmpeg of the 7.1 series, and runs as the unprivileged user, ADR 0073)
func TestAudioImagePins(t *testing.T) {
	toolchain := fromLines(t, "../toolchain/Dockerfile")
	golangFrom, debianFrom := stages(t, "audio.Dockerfile")
	if want := toolchain[1] + " AS build"; golangFrom != want {
		t.Errorf("audio.Dockerfile Go stage %q, want the toolchain's %q", golangFrom, want)
	}
	receiverFrom := fromLines(t, "receiver.Dockerfile")
	receiverDebian := receiverFrom[len(receiverFrom)-1]
	if debianFrom != receiverDebian {
		t.Errorf("audio.Dockerfile base %q, want receiver.Dockerfile's %q", debianFrom, receiverDebian)
	}
	if !regexp.MustCompile(`^FROM debian:13-slim@sha256:[0-9a-f]{64}$`).MatchString(debianFrom) {
		t.Errorf("audio.Dockerfile base %q is not debian:13-slim pinned by digest", debianFrom)
	}
	df := readFile(t, "audio.Dockerfile")
	if !regexp.MustCompile(`\bsnapserver=0\.31\.0-1\b`).MatchString(df) {
		t.Error("audio.Dockerfile does not pin snapserver=0.31.0-1")
	}
	// FFmpeg is pinned to its upstream release series, not to a Debian revision: the mirror keeps
	// only the newest revision, so an exact pin breaks the build at the next security update and,
	// until then, holds back fixes to the program that parses untrusted media (BUG-073).
	if !regexp.MustCompile(`\bffmpeg=7:7\.1\.\*['"]?(\s|$)`).MatchString(df) {
		t.Error("audio.Dockerfile does not pin ffmpeg to the 7.1 series as ffmpeg=7:7.1.*")
	}
	if m := regexp.MustCompile(`\bffmpeg=[^\s*]*-[^\s]*`).FindString(df); m != "" {
		t.Errorf("audio.Dockerfile pins the Debian revision %q, which the mirror drops at the next update", m)
	}
	if !strings.Contains(df, "--no-install-recommends") {
		t.Error("audio.Dockerfile installs recommended packages")
	}
	if !regexp.MustCompile(`(?m)^USER 65532:65532\r?$`).MatchString(df) {
		t.Error("audio.Dockerfile does not run as 65532:65532")
	}
}

// Verifies: ADR 0073 (the software receiver image builds with the toolchain's Go image, pins snapclient
// 0.31.0 and runs unprivileged), ADR 0151 (it runs that version built from pinned source with the file
// player fix, on the same Debian base)
func TestReceiverImagePins(t *testing.T) {
	toolchain := fromLines(t, "../toolchain/Dockerfile")
	from := fromLines(t, "receiver.Dockerfile")
	if len(from) != 3 {
		t.Fatalf("receiver.Dockerfile FROM lines %q, want a Go, a snapclient and a Debian stage", from)
	}
	golangFrom := from[0]
	if want := from[2] + " AS snapclient"; from[1] != want {
		t.Errorf("receiver.Dockerfile snapclient stage %q, want the runtime's base %q", from[1], want)
	}
	if want := toolchain[1] + " AS build"; golangFrom != want {
		t.Errorf("receiver.Dockerfile Go stage %q, want the toolchain's %q", golangFrom, want)
	}
	df := readFile(t, "receiver.Dockerfile")
	if !regexp.MustCompile(`\bsnapclient=0\.31\.0-1\b`).MatchString(df) {
		t.Error("receiver.Dockerfile does not pin snapclient=0.31.0-1")
	}
	for _, want := range []string{
		`ADD --checksum=sha256:[0-9a-f]{64} \\\s+https://github\.com/badaix/snapcast/archive/refs/tags/v0\.31\.0\.tar\.gz `,
		`patch -p1 --fuzz=0 < \.\./snapclient-file-player\.patch`,
		`COPY --from=snapclient /out/snapclient /usr/bin/snapclient`,
	} {
		if !regexp.MustCompile(want).MatchString(df) {
			t.Errorf("receiver.Dockerfile lacks %s: Debian's snapclient crashes on a stream change (BUG-108)", want)
		}
	}
	if !regexp.MustCompile(`(?m)^USER 65532:65532\r?$`).MatchString(df) {
		t.Error("receiver.Dockerfile does not run as 65532:65532")
	}
}

// Verifies: CON-AUDIO-001, ADR 0069, ADR 0073 (snapserver's stream buffer equals the server's
// audio.stream_buffer_ms, the raw TCP control port stays off, the control API has no web UI)
func TestSnapserverConfig(t *testing.T) {
	sections := map[string]map[string]string{}
	section := ""
	for line := range strings.SplitSeq(readFile(t, "audio/snapserver.conf"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "["):
			section = strings.Trim(line, "[]")
			sections[section] = map[string]string{}
		default:
			k, v, _ := strings.Cut(line, "=")
			sections[section][strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	var cfg struct {
		Audio struct {
			StreamBufferMs int `yaml:"stream_buffer_ms"`
		} `yaml:"audio"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "config/motif-server.yaml")), &cfg); err != nil {
		t.Fatal(err)
	}
	if got, want := sections["stream"]["buffer"], strconv.Itoa(cfg.Audio.StreamBufferMs); got != want || want == "0" {
		t.Errorf("snapserver.conf [stream] buffer = %q, audio.stream_buffer_ms = %q: keep them equal", got, want)
	}
	// An installation may set another value; both get it from one variable.
	type service struct {
		Command     []string          `yaml:"command"`
		Environment map[string]string `yaml:"environment"`
	}
	var stack struct {
		Services map[string]service `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "compose/compose.yaml")), &stack); err != nil {
		t.Fatal(err)
	}
	value := "${MOTIF_STREAM_BUFFER_MS:-" + sections["stream"]["buffer"] + "}"
	if got := stack.Services["audio"].Command; !slices.Contains(got, "--stream.buffer="+value) {
		t.Errorf("command of audio = %q, want --stream.buffer=%s", got, value)
	}
	if got := stack.Services["server"].Environment["MOTIF_AUDIO_STREAM_BUFFER_MS"]; got != value {
		t.Errorf("MOTIF_AUDIO_STREAM_BUFFER_MS of server = %q, want %s", got, value)
	}
	if got := sections["tcp"]["enabled"]; got != "false" {
		t.Errorf("snapserver.conf [tcp] enabled = %q, want false", got)
	}
	if got, ok := sections["http"]["doc_root"]; !ok || got != "" {
		t.Errorf("snapserver.conf [http] doc_root = %q (set %v), want set and empty (no web UI)", got, ok)
	}
}

// Verifies: FR-AUDIO-015, ADR 0073 (the decoder runs without network, capabilities or library mounts and
// mounts only the shared volume; snapserver's control port is published in no stack)
func TestAudioComposeConfinement(t *testing.T) {
	type service struct {
		NetworkMode string   `yaml:"network_mode"`
		ReadOnly    bool     `yaml:"read_only"`
		CapDrop     []string `yaml:"cap_drop"`
		SecurityOpt []string `yaml:"security_opt"`
		User        string   `yaml:"user"`
		Volumes     []string `yaml:"volumes"`
		Ports       []string `yaml:"ports"`
	}
	type file struct {
		Services map[string]service `yaml:"services"`
	}
	load := func(name string) file {
		var c file
		if err := yaml.Unmarshal([]byte(readFile(t, "compose/"+name)), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, name := range []string{"compose.yaml", "compose.dev.yaml", "compose.staging.yaml", "compose.integration.yaml", "compose.sim.yaml"} {
		for svc, s := range load(name).Services {
			for _, p := range s.Ports {
				if strings.HasSuffix(p, ":1780") {
					t.Errorf("%s: service %s publishes the snapserver control port %q", name, svc, p)
				}
			}
		}
	}
	d, ok := load("compose.yaml").Services["decoder"]
	if !ok {
		t.Fatal("compose.yaml has no decoder service")
	}
	if d.NetworkMode != "none" || !d.ReadOnly || !slices.Equal(d.CapDrop, []string{"ALL"}) ||
		!slices.Contains(d.SecurityOpt, "no-new-privileges:true") || d.User != "65532:65532" {
		t.Errorf("decoder service %+v: want network none, read-only root, cap_drop ALL, no-new-privileges, user 65532", d)
	}
	if !slices.Equal(d.Volumes, []string{"audio-run:/run/motif-audio"}) {
		t.Errorf("decoder volumes %v, want only audio-run:/run/motif-audio", d.Volumes)
	}
}

// installService is what the tests of compose.install.yaml read of a service.
type installService struct {
	Image       string            `yaml:"image"`
	PullPolicy  string            `yaml:"pull_policy"`
	Restart     string            `yaml:"restart"`
	User        string            `yaml:"user"`
	NetworkMode string            `yaml:"network_mode"`
	ReadOnly    bool              `yaml:"read_only"`
	CapDrop     []string          `yaml:"cap_drop"`
	CapAdd      []string          `yaml:"cap_add"`
	Privileged  bool              `yaml:"privileged"`
	SecurityOpt []string          `yaml:"security_opt"`
	Command     []string          `yaml:"command"`
	Environment map[string]string `yaml:"environment"`
	Ports       yaml.Node         `yaml:"ports"`
	Volumes     []yaml.Node       `yaml:"volumes"`
	Secrets     []struct {
		Source string `yaml:"source"`
	} `yaml:"secrets"`
	Logging struct {
		Driver  string            `yaml:"driver"`
		Options map[string]string `yaml:"options"`
	} `yaml:"logging"`
}

func readInstallServices(t *testing.T) map[string]installService {
	t.Helper()
	var c struct {
		Services map[string]installService `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "compose/compose.install.yaml")), &c); err != nil {
		t.Fatal(err)
	}
	return c.Services
}

// Verifies: FR-DISC-006, NFR-SEC-005, ADR 0122 (the announcer is on the host network, so it has no
// other right: no capability, no writable file, no key, only the public certificate)
func TestAnnouncerIsConfined(t *testing.T) {
	services := readInstallServices(t)
	a, ok := services["announcer"]
	if !ok {
		t.Fatal("compose.install.yaml has no announcer")
	}
	if a.NetworkMode != "host" || a.User != "65532:65532" || !a.ReadOnly || a.Privileged || a.Restart != "unless-stopped" ||
		!slices.Equal(a.CapDrop, []string{"ALL"}) || len(a.CapAdd) > 0 ||
		!slices.Equal(a.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Errorf("announcer is not confined: %+v", a)
	}
	if len(a.Secrets) != 1 || a.Secrets[0].Source != "browser_cert" || len(a.Volumes) > 0 {
		t.Errorf("announcer mounts secrets %v and %d volumes, want only browser_cert", a.Secrets, len(a.Volumes))
	}
	if len(a.Command) == 0 || a.Command[0] != "announce" || !slices.Contains(a.Command, "127.0.0.1:${MOTIF_HTTPS_PORT:-443}") {
		t.Errorf("announcer command %q", a.Command)
	}
	// The announced origin is the one the server is given (compose.yaml, FR-DISC-008).
	origin := "${MOTIF_PUBLIC_ORIGIN:-https://motif.local}"
	if i := slices.Index(a.Command, "--origin"); i < 0 || i+1 >= len(a.Command) || a.Command[i+1] != origin ||
		!strings.Contains(readFile(t, "compose/compose.yaml"), "MOTIF_PUBLIC_ORIGIN: "+origin) {
		t.Errorf("announcer command %q does not give the server's origin", a.Command)
	}
	for name, s := range services {
		if name != "announcer" && s.NetworkMode != "" {
			t.Errorf("%s has network_mode %q", name, s.NetworkMode)
		}
	}
	if d := services["server"].Environment["MOTIF_DISCOVERY_ENABLED"]; d != "false" {
		t.Errorf("the server announces itself too: MOTIF_DISCOVERY_ENABLED=%q", d)
	}
}

// Verifies: FR-SEC-005 (an installation publishes exactly the four motif ports, on IPv4 only, and never
// the database)
func TestInstalledPorts(t *testing.T) {
	want := map[string][]string{
		"server": {"0.0.0.0:${MOTIF_HTTPS_PORT:-443}:8443", "0.0.0.0:${MOTIF_HTTP_PORT:-80}:8080", "0.0.0.0:${MOTIF_CLIENT_PORT:-9443}:9443"},
		"audio":  {"0.0.0.0:${MOTIF_AUDIO_PORT:-1704}:1704"},
	}
	for name, s := range readInstallServices(t) {
		var ports []string
		if s.Ports.Kind != 0 {
			if err := s.Ports.Decode(&ports); err != nil {
				t.Fatal(err)
			}
			// Without the tag Compose appends the list to the one of compose.yaml.
			if s.Ports.Tag != "!override" {
				t.Errorf("%s: ports without !override", name)
			}
		}
		if !slices.Equal(ports, want[name]) {
			t.Errorf("%s publishes %q, want %q", name, ports, want[name])
		}
	}
	var base struct {
		Services map[string]installService `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "compose/compose.yaml")), &base); err != nil {
		t.Fatal(err)
	}
	for name, s := range base.Services {
		if published := s.Ports.Kind != 0; published != (want[name] != nil) {
			t.Errorf("compose.yaml: %s publishes ports: %v", name, published)
		}
	}
}

// Verifies: CON-OPS-001, FR-OPS-002 (every installed service has bounded logs and an image that is
// pinned or built here and never pulled at start; the server's role is not the image's superuser)
func TestInstalledServicesLogsAndImages(t *testing.T) {
	installed := readInstallServices(t)
	base := readCompose(t).Services
	for name := range base {
		if _, ok := installed[name]; !ok {
			t.Errorf("compose.install.yaml does not bound the logs of %s", name)
		}
	}
	image := regexp.MustCompile(`^(\$\{MOTIF_(SERVER|AUDIO)_IMAGE:-motif-(server|audio):[a-z]+\}|[a-z/]+:[0-9.]+@sha256:[0-9a-f]{64})$`)
	for name, s := range installed {
		if s.Logging.Driver != "json-file" || s.Logging.Options["max-size"] != "10m" || s.Logging.Options["max-file"] != "3" {
			t.Errorf("%s logging %+v, want json-file with at most three files of 10m", name, s.Logging)
		}
		img, pull := s.Image, s.PullPolicy
		if img == "" {
			img = base[name].Image
		}
		if pull == "" {
			pull = base[name].PullPolicy
		}
		if !image.MatchString(img) || pull != "never" {
			t.Errorf("%s: image %q, pull_policy %q: want a pinned or local image and never", name, img, pull)
		}
	}
	if u := installed["db"].Environment["POSTGRES_USER"]; u == "" || u == "motif" {
		t.Errorf("POSTGRES_USER %q makes the server's role a superuser", u)
	}
}

// Verifies: FR-SEC-005 (the music folder is mounted read-only and never created)
func TestMusicMountIsReadOnly(t *testing.T) {
	var c struct {
		Services map[string]struct {
			Volumes []struct {
				Source   string `yaml:"source"`
				Target   string `yaml:"target"`
				ReadOnly bool   `yaml:"read_only"`
				Bind     struct {
					Propagation string `yaml:"propagation"`
					Create      *bool  `yaml:"create_host_path"`
				} `yaml:"bind"`
			} `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "install/compose.music.yaml")), &c); err != nil {
		t.Fatal(err)
	}
	v := c.Services["server"].Volumes
	if len(c.Services) != 1 || len(v) != 1 || !strings.HasPrefix(v[0].Source, "${MOTIF_MUSIC_BIND:?") || v[0].Target != "/srv/motif-music" || !v[0].ReadOnly ||
		v[0].Bind.Propagation != "rslave" || v[0].Bind.Create == nil || *v[0].Bind.Create {
		t.Errorf("compose.music.yaml: %+v", c)
	}
}

// Verifies: NFR-SEC-005, CON-OPS-001 (the services of the charts and logs have pinned images, bounded logs
// and memory, no port and no way out; only the filter has the Docker socket, and it has no network)
func TestMonitoringIsConfined(t *testing.T) {
	type service struct {
		installService `yaml:",inline"`
		Networks       []string `yaml:"networks"`
		MemLimit       string   `yaml:"mem_limit"`
	}
	var c struct {
		Services map[string]service `yaml:"services"`
		Networks map[string]struct {
			Internal bool `yaml:"internal"`
		} `yaml:"networks"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "compose/compose.monitoring.yaml")), &c); err != nil {
		t.Fatal(err)
	}
	if !c.Networks["monitoring"].Internal || len(c.Services) != 5 {
		t.Errorf("network %+v, %d services", c.Networks["monitoring"], len(c.Services))
	}
	pinned := regexp.MustCompile(`^[a-z/-]+:[a-z0-9.-]+@sha256:[0-9a-f]{64}$`)
	for name, s := range c.Services {
		if s.Ports.Kind != 0 {
			t.Errorf("%s publishes a port", name)
		}
		if name == "server" {
			continue
		}
		if !s.ReadOnly || s.Privileged || s.PullPolicy != "never" || s.MemLimit == "" || !slices.Equal(s.CapDrop, []string{"ALL"}) || len(s.CapAdd) > 0 ||
			!slices.Equal(s.SecurityOpt, []string{"no-new-privileges:true"}) || s.Logging.Options["max-size"] != "10m" || s.Logging.Options["max-file"] != "3" {
			t.Errorf("%s is not confined: %+v", name, s)
		}
		volumes := ""
		for _, v := range s.Volumes {
			volumes += v.Value + "\n"
		}
		if name == "docker-logs" {
			if s.NetworkMode != "none" || s.Image != "${MOTIF_SERVER_IMAGE:-motif-server:unreleased}" || !strings.Contains(volumes, "/var/run/docker.sock:") {
				t.Errorf("the filter: network %q, image %q, volumes\n%s", s.NetworkMode, s.Image, volumes)
			}
			continue
		}
		if s.User != "65532:65532" || !slices.Equal(s.Networks, []string{"monitoring"}) || !pinned.MatchString(s.Image) || strings.Contains(volumes, "docker.sock") {
			t.Errorf("%s: user %q, networks %q, image %q, volumes\n%s", name, s.User, s.Networks, s.Image, volumes)
		}
	}
	// Staging builds the server's image under a name of its own.
	if err := yaml.Unmarshal([]byte(strings.ReplaceAll(readFile(t, "compose/compose.staging.yaml"), "!override", "")), &c); err != nil {
		t.Fatal(err)
	}
	if got, want := c.Services["docker-logs"].Image, c.Services["server"].Image; got != want {
		t.Errorf("staging runs the filter from %q, not from %q", got, want)
	}
}
