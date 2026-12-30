//go:build linux

package media_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
)

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "snapclient")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { // #nosec G306 -- test script
		t.Fatal(err)
	}
	return p
}

// Verifies: IR-AUDIO-001, NFR-PLAY-002: a `--version` run that hangs, even
// with a child holding its output open, is refused within about 2 s, well
// inside the server's 5 s node-call limit.
func TestRealVersionRunBounded(t *testing.T) {
	s := media.New(media.Config{Asound: asound(), Binary: script(t, `sleep 30 & sleep 30`)})
	start := time.Now()
	if err := s.CheckVersion(context.Background()); err == nil {
		t.Error("a hanging --version accepted")
	}
	if d := time.Since(start); d > 3*time.Second { // versionTimeout (2 s) plus slack
		t.Errorf("the check took %v", d)
	}
}

// Verifies: IR-AUDIO-001, CON-AUDIO-001 (a program that passed the version
// check runs again only once it was changed; one that failed, every time)
func TestVersionCheckedOncePerProgram(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	program := func(version string) string {
		return "#!/bin/sh\necho x >> " + runs + "\necho 'snapclient v" + version + "'\n"
	}
	bin := script(t, "")
	s := media.New(media.Config{Asound: asound(), Binary: bin})
	for i, step := range []struct {
		install string // "": the program stays
		ok      bool
		runs    int
	}{{"0.31.0", true, 1}, {"", true, 1}, {"0.30.0-beta", false, 2}, {"", false, 3}, {"0.31.0", true, 4}, {"", true, 4}} {
		if step.install != "" {
			if err := os.WriteFile(bin, []byte(program(step.install)), 0o700); err != nil { // #nosec G306 -- test script
				t.Fatal(err)
			}
		}
		if err := s.CheckVersion(t.Context()); (err == nil) != step.ok {
			t.Errorf("step %d: CheckVersion = %v, want ok %v", i, err, step.ok)
		}
		if out, _ := os.ReadFile(runs); len(out) != 2*step.runs { // #nosec G304 -- the test's own file
			t.Errorf("step %d: the program ran %d times, want %d", i, len(out)/2, step.runs)
		}
	}
}

// Verifies: FR-AUDIO-008
func TestRealProcessKillAndExit(t *testing.T) {
	s := media.New(media.Config{Asound: asound(), Binary: script(t, `echo "x [Info] (Snapclient) Version 0.31.0" >&2; exec sleep 60`)})
	c, err := s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := c.Kill(); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("kill took too long")
	}
	_ = c.Kill()
	if _, ok := <-c.Events(); ok {
		t.Error("event after kill")
	}

	s = media.New(media.Config{Asound: asound(), Binary: script(t, `echo "x [Fatal] (Snapclient) Exception: Can't open d, error: No such device" >&2; exit 1`)})
	c, err = s.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := next(t, c).(media.DeviceMissing); !ok {
		t.Error("want DeviceMissing from the stderr line")
	}
	ex, ok := next(t, c).(media.Exited)
	if !ok || ex.Code != 1 || ex.LastFatal == "" {
		t.Errorf("exit = %+v", ex)
	}
}

// Verifies: FR-AUDIO-008 (ADR 0076 point 2: when the agent dies, the kernel
// kills its media client, so no orphan keeps the sound card open). The test
// binary runs itself again as a stand-in agent that starts the media client
// and blocks; the test kills that agent with SIGKILL and waits for the client
// to be gone.
func TestRealProcessDiesWithAgent(t *testing.T) {
	if pidFile := os.Getenv("MOTIF_TEST_AGENT_PIDFILE"); pidFile != "" {
		s := media.New(media.Config{Asound: asound(), Binary: script(t, `echo $$ > `+pidFile+`; echo "x [Info] (Snapclient) Version 0.31.0" >&2; exec sleep 60`)})
		if _, err := s.Start(spec); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	pidFile := filepath.Join(t.TempDir(), "client.pid")
	agent := exec.Command(os.Args[0], "-test.run=^TestRealProcessDiesWithAgent$")                // #nosec G204 G702 -- the test binary itself
	agent.Env = append(os.Environ(), "MOTIF_TEST_AGENT_PIDFILE="+pidFile, "TMPDIR="+t.TempDir()) // killed, it cannot remove its own
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Process.Kill(); _ = agent.Wait() })
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stand-in agent never started its media client")
		}
		b, _ := os.ReadFile(pidFile) // #nosec G304 -- the test's own temp file
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if !alive(pid) {
		t.Fatalf("media client %d not running before the agent dies", pid)
	}
	if err := agent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = agent.Wait()
	for deadline := time.Now().Add(2 * time.Second); alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("media client %d still runs 2 s after its agent died", pid)
		}
	}
}

// Verifies: NFR-AUDIO-002 (ADR 0120): with a real port and a real process the
// test sees the stream header, and the client is reaped before the answer.
func TestRealPathTest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	pidFile := filepath.Join(t.TempDir(), "client.pid")
	s := media.New(media.Config{Asound: asound(), Binary: script(t, `[ "$1" = --version ] && { echo "snapclient v0.31.0"; exit; }
echo $$ > `+pidFile+`; echo "`+strings.Join(mediatest.StreamHeaderLines, "\n")+`" >&2; exec sleep 60`)})
	target := pathTarget
	target.Host, target.Port = "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
	res, err := s.TestPath(context.Background(), target)
	if err != nil || !res.StreamReceived {
		t.Fatalf("result %+v, %v; want the stream header", res, err)
	}
	b, err := os.ReadFile(pidFile) // #nosec G304 -- the test's own temp file
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err != nil || alive(pid) {
		t.Errorf("client %q still runs after the answer (%v)", b, err)
	}
}

// alive reports whether pid runs; a zombie waiting for its new parent to reap
// it counts as gone.
func alive(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)) // #nosec G304 -- procfs
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z'
}
