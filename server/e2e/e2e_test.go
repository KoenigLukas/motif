//go:build e2e

// Package e2e holds the end-to-end tests of the server (ADR 0019): they run
// the real Compose files of deploy/compose and talk to the running server over
// HTTPS, the way a browser does. Run them with `go tool task test:e2e`, which
// first builds the binaries and images they need (dist/dev and motif-server:local).
package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// The images under test: the builds of `task image:host`, `image:audio` and
// `image:node-sim`, or with MOTIF_E2E_IMAGE_TAG=race those of `task images:race`.
var (
	releaseImage = "motif-server:" + imageTag()
	audioImage   = "motif-audio:" + imageTag()
	nodeSimImage = "motif-node-sim:" + imageTag()
)

const (
	// devImage is the tag the development stack builds in the tests, so they
	// never overwrite a developer's motif-server:dev.
	devImage = "motif-server:e2e-dev"
	// Ports distinct from the development (18xxx) and staging (28xxx) ones, so
	// the tests run next to a developer's stacks. All stay below 49152: Windows
	// reserves ranges of the dynamic ports above it at boot, and Docker cannot
	// publish a reserved port (BUG-016).
	devHTTPS, devHTTP, devClient, devDB = 38443, 38080, 39443, 35432
	prodHTTPS, prodHTTP, prodClient     = 48443, 48080, 47443
)

// stack is one Compose project started by a test.
type stack struct {
	t       *testing.T
	project string
	files   []string
	env     []string
	// profiles are Compose profiles started besides `app`, for example `sim`.
	profiles []string
}

// profileArgs returns the --profile arguments of the stack: always `app`.
func (s *stack) profileArgs() []string {
	args := []string{"--profile", "app"}
	for _, p := range s.profiles {
		args = append(args, "--profile", p)
	}
	return args
}

func serverDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd() // server/e2e
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(wd)
}

// composeCmd builds a docker compose command for the project; the caller
// sets its standard streams.
func (s *stack) composeCmd(args ...string) *exec.Cmd {
	full := []string{"compose", "-p", s.project}
	for _, f := range slices.Concat(s.files, []string{"compose.e2e.yaml"}) {
		full = append(full, "-f", filepath.Join(serverDir(s.t), "deploy", "compose", f))
	}
	full = append(full, args...)
	cmd := exec.Command("docker", full...) // #nosec G204 -- fixed arguments of a test.
	cmd.Env = append(append(os.Environ(), "MOTIF_AUDIO_IMAGE="+audioImage), s.env...)
	return cmd
}

func (s *stack) compose(args ...string) (string, error) {
	cmd := s.composeCmd(args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// up starts the project, waits until every service is healthy and registers
// the teardown, which also removes the volumes.
func (s *stack) up(args ...string) {
	s.t.Helper()
	s.t.Cleanup(func() {
		s.failOnRaces()
		if out, err := s.compose(append(s.profileArgs(), "down", "--volumes", "--remove-orphans")...); err != nil {
			s.t.Logf("teardown of %s failed: %v\n%s", s.project, err, out)
		}
	})
	all := append(append(s.profileArgs(), "up", "-d", "--wait", "--wait-timeout", "240"), args...)
	if out, err := s.compose(all...); err != nil {
		logs, _ := s.compose(append(s.profileArgs(), "logs", "--no-color", "--tail", "60")...)
		s.t.Fatalf("docker compose up failed: %v\n%s\n--- logs ---\n%s", err, out, logs)
	}
}

// secrets creates a secrets folder with the stackinit program of the
// deployment tools, as `task dev:init` and `task staging:init` do.
func secrets(t *testing.T, kind string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "secrets")
	cmd := exec.Command("go", "run", "./deploy/stackinit", "-dir", dir, "-kind", kind) // #nosec G204
	cmd.Dir = serverDir(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("stackinit: %v\n%s", err, out)
	}
	return dir
}

// pinnedClient trusts only a server that belongs to the browser certificate of
// the secrets folder (keys.Presents, NFR-SEC-008).
func pinnedClient(t *testing.T, secretsDir string) (*http.Client, string) {
	t.Helper()
	cert, err := keys.ReadCertificate("browser", filepath.Join(secretsDir, keys.BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	want := keys.CertFingerprint(cert)
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: true, // #nosec G402 -- the pin below replaces CA verification.
				VerifyConnection: func(cs tls.ConnectionState) error {
					if leaf := cs.PeerCertificates[0]; !keys.Presents(cert, leaf) {
						return &pinError{got: keys.CertFingerprint(leaf), want: want}
					}
					return nil
				},
			},
		},
	}, want
}

type pinError struct{ got, want string }

func (e *pinError) Error() string { return "certificate " + e.got + " does not belong to " + e.want }

// getReadiness waits for 200 from getReadiness and returns its decoded body.
func getReadiness(t *testing.T, c *http.Client, port int) map[string]any {
	t.Helper()
	url := "https://127.0.0.1:" + strconv.Itoa(port) + "/api/v1/health/ready"
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := c.Get(url)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var doc map[string]any
				if err := json.Unmarshal(body, &doc); err != nil {
					t.Fatalf("readiness body %q: %v", body, err)
				}
				return doc
			}
			err = &statusError{code: resp.StatusCode, body: string(body)}
		}
		if time.Now().After(deadline) {
			t.Fatalf("getReadiness at %s never answered 200: %v", url, err)
		}
		time.Sleep(time.Second)
	}
}

type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string { return "status " + strconv.Itoa(e.code) + ": " + e.body }

// Verifies: CON-SYS-003, CON-OPS-001, FR-OPS-008 (the development stack with the app profile reaches
// readiness: the server migrated the database and answers getReadiness over HTTPS)
func TestDevStackReadiness(t *testing.T) {
	dir := secrets(t, "dev")
	s := &stack{
		t: t, project: "motif-e2e-dev",
		files: []string{"compose.yaml", "compose.dev.yaml"},
		env: []string{
			"MOTIF_SECRETS_DIR=" + dir, "MOTIF_DEV_IMAGE=" + devImage,
			"MOTIF_DEV_HTTPS_PORT=" + strconv.Itoa(devHTTPS), "MOTIF_DEV_HTTP_PORT=" + strconv.Itoa(devHTTP),
			"MOTIF_DEV_CLIENT_PORT=" + strconv.Itoa(devClient), "MOTIF_DEV_DB_PORT=" + strconv.Itoa(devDB),
		},
	}
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", devImage).Run() }) // #nosec G204 -- fixed arguments.
	s.up("--build")
	client, _ := pinnedClient(t, dir)
	doc := getReadiness(t, client, devHTTPS)
	if doc["ready"] != true || doc["database"] != "reachable" {
		t.Errorf("readiness = %v, want ready and database reachable", doc)
	}

	// A different certificate must not be accepted by a pinned client.
	other := secrets(t, "dev")
	wrong, _ := pinnedClient(t, other)
	if _, err := wrong.Get("https://127.0.0.1:" + strconv.Itoa(devHTTPS) + "/api/v1/health/ready"); err == nil {
		t.Error("a client pinning another certificate accepted the server")
	}
}

// docker runs a docker command and returns its trimmed output.
func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput() // #nosec G204 -- arguments of a test.
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// container returns the id of the running container of a service.
func (s *stack) container(service string) string {
	s.t.Helper()
	out, err := s.compose("ps", "-q", service)
	id := strings.TrimSpace(out)
	if err != nil || id == "" || strings.Contains(id, "\n") {
		s.t.Fatalf("container of %s: %v %q", service, err, out)
	}
	return id
}

// psql runs one SQL statement in the db container as the application user
// and returns the unaligned result.
func (s *stack) psql(sql string) string {
	s.t.Helper()
	return docker(s.t, "exec", s.container("db"), "psql", "--username=motif", "--dbname=motif", "--no-psqlrc", "--tuples-only", "--no-align", "--set=ON_ERROR_STOP=1", "--command="+sql)
}

// Verifies: CON-SYS-003, CON-OPS-001, NFR-SEC-005, NFR-OPS-003, FR-OPS-008 (production shape: release
// image, Docker secrets, readiness as health check; server non-root with a read-only root file system,
// no capabilities and no-new-privileges; database only on the internal network with no published port;
// data survives recreating both containers; the release image serves the built web interface, not the
// placeholder page of internal/web/dist, BUG-074)
func TestProductionShape(t *testing.T) {
	if out, err := exec.Command("docker", "image", "inspect", releaseImage).CombinedOutput(); err != nil {
		t.Fatalf("image %s missing (run `go tool task image:host`): %v\n%s", releaseImage, err, out)
	}
	dir := secrets(t, "staging") // release secrets: no development marks
	s := &stack{
		t: t, project: "motif-e2e-prod",
		files: []string{"compose.yaml"},
		env: []string{
			"MOTIF_SERVER_IMAGE=" + releaseImage, "MOTIF_SECRETS_DIR=" + dir,
			"MOTIF_PUBLIC_ORIGIN=https://localhost:" + strconv.Itoa(prodHTTPS),
			"MOTIF_HTTPS_PORT=" + strconv.Itoa(prodHTTPS), "MOTIF_HTTP_PORT=" + strconv.Itoa(prodHTTP),
			"MOTIF_CLIENT_PORT=" + strconv.Itoa(prodClient),
		},
	}
	s.up()
	client, _ := pinnedClient(t, dir)
	if doc := getReadiness(t, client, prodHTTPS); doc["ready"] != true {
		t.Errorf("readiness = %v", doc)
	}

	// The release image embeds the web bundle (BUG-074): its index.html loads the built assets,
	// where the committed placeholder of internal/web/dist has none.
	if resp, err := client.Get("https://127.0.0.1:" + strconv.Itoa(prodHTTPS) + "/"); err != nil {
		t.Errorf("GET /: %v", err)
	} else {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "/assets/") {
			t.Errorf("GET / answered %d without the web bundle's assets (the placeholder page?):\n%.300s", resp.StatusCode, body)
		}
	}

	// The HTTP listener redirects to the public origin (it is not a second way in).
	noRedirect := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if resp, err := noRedirect.Get("http://127.0.0.1:" + strconv.Itoa(prodHTTP) + "/"); err != nil {
		t.Errorf("redirect listener: %v", err)
	} else {
		_ = resp.Body.Close()
		if resp.StatusCode < 300 || resp.StatusCode > 399 || !strings.HasPrefix(resp.Header.Get("Location"), "https://localhost:"+strconv.Itoa(prodHTTPS)) {
			t.Errorf("HTTP listener answered %d, Location %q", resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	// No port of the database is published, and every service is healthy.
	out, err := s.compose("ps", "--format", "json")
	if err != nil {
		t.Fatalf("compose ps: %v\n%s", err, out)
	}
	var seenDB bool
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		var c struct {
			Service    string
			Health     string
			Publishers []struct{ PublishedPort int }
		}
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("compose ps line %q: %v", line, err)
		}
		if c.Service == "db" {
			seenDB = true
			for _, p := range c.Publishers {
				if p.PublishedPort != 0 {
					t.Errorf("database publishes host port %d (ADR 0008)", p.PublishedPort)
				}
			}
		}
		if c.Health != "healthy" {
			t.Errorf("service %s health = %q, want healthy", c.Service, c.Health)
		}
	}
	if !seenDB {
		t.Error("no db service in compose ps")
	}

	// Hardening of the server container, as Docker applied it.
	var server struct {
		Config     struct{ User string }
		HostConfig struct {
			ReadonlyRootfs bool
			CapDrop        []string
			SecurityOpt    []string
		}
	}
	if err := json.Unmarshal([]byte(docker(t, "inspect", "--format", "{{json .}}", s.container("server"))), &server); err != nil {
		t.Fatal(err)
	}
	if server.Config.User != "65532:65532" && server.Config.User != "65532" {
		t.Errorf("server user %q, want 65532", server.Config.User)
	}
	if !server.HostConfig.ReadonlyRootfs {
		t.Error("server root file system is writable")
	}
	if len(server.HostConfig.CapDrop) != 1 || !strings.EqualFold(server.HostConfig.CapDrop[0], "ALL") {
		t.Errorf("server CapDrop %v, want [ALL]", server.HostConfig.CapDrop)
	}
	if !slices.ContainsFunc(server.HostConfig.SecurityOpt, func(o string) bool {
		return o == "no-new-privileges:true" || o == "no-new-privileges"
	}) {
		t.Errorf("server SecurityOpt %v lacks no-new-privileges", server.HostConfig.SecurityOpt)
	}

	// The database's only network is the internal one.
	var networks map[string]json.RawMessage
	if err := json.Unmarshal([]byte(docker(t, "inspect", "--format", "{{json .NetworkSettings.Networks}}", s.container("db"))), &networks); err != nil {
		t.Fatal(err)
	}
	if len(networks) != 1 {
		t.Errorf("db networks %v, want only the internal one", slices.Collect(maps.Keys(networks)))
	}
	for name := range networks {
		if internal := docker(t, "network", "inspect", "--format", "{{.Internal}}", name); internal != "true" {
			t.Errorf("db network %s internal = %s, want true", name, internal)
		}
	}

	// CON-SYS-003 scenario 3: a row written before both containers are
	// recreated is still there afterwards (the named volume keeps the data).
	s.psql("CREATE TABLE e2e_persistence (note text NOT NULL); INSERT INTO e2e_persistence VALUES ('before recreate')")
	oldDB := s.container("db")
	s.failOnRaces() // the recreated server's log is gone
	if out, err := s.compose("up", "-d", "--wait", "--wait-timeout", "240", "--force-recreate", "db", "server"); err != nil {
		t.Fatalf("recreate: %v\n%s", err, out)
	}
	if s.container("db") == oldDB {
		t.Fatal("the db container was not recreated")
	}
	if got := s.psql("SELECT note FROM e2e_persistence"); got != "before recreate" {
		t.Errorf("after recreate the row is %q, want %q", got, "before recreate")
	}
	if doc := getReadiness(t, client, prodHTTPS); doc["ready"] != true {
		t.Errorf("readiness after recreate = %v", doc)
	}
}

// Verifies: ADR 0021, NFR-SEC-005 (the release server started from the production compose.yaml, whose
// per-file secrets carry no DEVELOPMENT-ONLY marker, refuses development secrets by their own marks)
func TestReleaseServerRefusesDevelopmentSecrets(t *testing.T) {
	if out, err := exec.Command("docker", "image", "inspect", releaseImage).CombinedOutput(); err != nil {
		t.Fatalf("image %s missing (run `go tool task image:host`): %v\n%s", releaseImage, err, out)
	}
	dir := secrets(t, "dev")
	s := &stack{
		t: t, project: "motif-e2e-refuse",
		files: []string{"compose.yaml"},
		env: []string{
			"MOTIF_SERVER_IMAGE=" + releaseImage, "MOTIF_SECRETS_DIR=" + dir,
			"MOTIF_PUBLIC_ORIGIN=https://localhost:" + strconv.Itoa(prodHTTPS),
		},
	}
	t.Cleanup(func() {
		if out, err := s.compose("down", "--volumes", "--remove-orphans"); err != nil {
			t.Logf("teardown of %s failed: %v\n%s", s.project, err, out)
		}
	})
	// `run` starts the server service with its Compose secrets and returns
	// its exit status; without the database the server refuses before it
	// would connect, so no port is published and none is needed.
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	full := []string{"compose", "-p", s.project, "-f", filepath.Join(serverDir(t), "deploy", "compose", "compose.yaml"), "run", "--rm", "--no-deps", "server"}
	cmd := exec.CommandContext(ctx, "docker", full...) // #nosec G204 -- fixed arguments of a test.
	cmd.Env = append(os.Environ(), s.env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !asExit(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "development secret") || !strings.Contains(string(out), "keys.browser_cert_file") {
		t.Fatalf("release server with development secrets: err %v, output %s", err, out)
	}
}

func asExit(err error, target **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError) //nolint:errorlint // exec returns it directly.
	if ok {
		*target = e
	}
	return ok
}
