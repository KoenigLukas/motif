package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/deploy/internal/stackfiles"
)

// fakeDocker answers like a staging stack that also mounts a folder of the host.
type fakeDocker struct {
	password, volumeProject, volumeUsers string
	fail                                 string // the command that fails
	calls                                []string
}

func (f *fakeDocker) run(args ...string) (string, error) {
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.fail != "" && strings.Contains(line, f.fail) {
		return "", errors.New("failed")
	}
	switch {
	case strings.HasPrefix(line, "ps -a -q"):
		return "c1\nc2\n", nil
	case strings.HasPrefix(line, "ps -a --filter volume="):
		return f.volumeUsers, nil
	case strings.HasPrefix(line, "inspect"):
		return `[{"Id":"c1","Config":{"Image":"postgres","Labels":{"com.docker.compose.service":"db"}},"Mounts":[{"Type":"volume","Name":"x_db-data"}]},
			{"Id":"c2","Config":{"Image":"server","Labels":{"com.docker.compose.service":"server"}},"Mounts":[{"Type":"bind","Source":"/home/me/music"},{"Type":"volume","Name":"x_library-data"}]}]`, nil
	case strings.HasPrefix(line, "volume inspect"):
		return `[{"Name":"x_db-data","Labels":{"com.docker.compose.project":"` + f.volumeProject + `"}},{"Name":"x_library-data","Labels":{"com.docker.compose.project":"` + f.volumeProject + `"}}]`, nil
	case strings.Contains(line, "/run/secrets/db-password"):
		return f.password + "\n", nil
	}
	return "", nil
}

func (f *fakeDocker) changed() bool {
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "compose") || strings.Contains(c, "-delete") })
}

func stagingFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"db-password": "secret\n", "env": "", stackfiles.SeededFile: "fixed\n",
		stackfiles.AdminUsernameFile: "admin\n", stackfiles.AdminPasswordFile: "adminadmin\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Verifies: ADR 0025, ADR 0060 (staging is emptied as a whole and nothing else is)
func TestStagingIsEmptiedAndStartedAgain(t *testing.T) {
	f := &fakeDocker{password: "secret", volumeProject: "motif-staging", volumeUsers: "motif-staging\n"}
	dir := stagingFolder(t)
	if err := run([]string{"-project", "motif-staging", "-dir", dir}, io.Discard, f.run); err != nil {
		t.Fatal(err)
	}
	n := len(f.calls)
	stop, wipe, start := f.calls[n-3], f.calls[n-2], f.calls[n-1]
	if !strings.HasSuffix(stop, " stop") || !strings.Contains(wipe, "-delete") || !strings.Contains(start, " start --wait") {
		t.Fatalf("calls: %q", f.calls[n-3:])
	}
	for _, v := range []string{"x_db-data", "x_library-data"} {
		if !strings.Contains(wipe, "source="+v+",") {
			t.Errorf("%s is not emptied: %s", v, wipe)
		}
	}
	if strings.Contains(wipe, "/home/me/music") || strings.Contains(wipe, "volumes-from") {
		t.Errorf("a folder of the host is within reach: %s", wipe)
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"db-password", "env"}) {
		t.Errorf("left in the folder: %v", names)
	}
}

// Verifies: ADR 0025 (no other stack can be emptied, and a refusal changes nothing)
func TestAnythingButStagingIsRefused(t *testing.T) {
	const own = "motif-staging"
	for name, c := range map[string]struct {
		project string
		docker  fakeDocker
	}{
		"the night build":            {"motif-night", fakeDocker{password: "secret", volumeProject: "motif-night", volumeUsers: "motif-night"}},
		"an installation":            {"motif", fakeDocker{password: "secret", volumeProject: "motif", volumeUsers: "motif"}},
		"secrets of another folder":  {own, fakeDocker{password: "other", volumeProject: own, volumeUsers: own}},
		"a volume of another stack":  {own, fakeDocker{password: "secret", volumeProject: "motif-night", volumeUsers: own}},
		"a volume used by two":       {own, fakeDocker{password: "secret", volumeProject: own, volumeUsers: own + "\nmotif-night\n"}},
		"a volume used outside too":  {own, fakeDocker{password: "secret", volumeProject: own, volumeUsers: own + "\n\n" + own}},
		"no answer about the volume": {own, fakeDocker{password: "secret", volumeProject: own, volumeUsers: own, fail: "volume inspect"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := stagingFolder(t)
			if err := run([]string{"-project", c.project, "-dir", dir}, io.Discard, c.docker.run); err == nil {
				t.Error("not refused")
			}
			if c.docker.changed() {
				t.Errorf("something was changed: %q", c.docker.calls)
			}
			if _, err := os.Stat(filepath.Join(dir, stackfiles.SeededFile)); err != nil {
				t.Error("the marker is gone")
			}
		})
	}
}

// Verifies: ADR 0060 (after a failure half-way the next fill does not skip the data)
func TestFailedEmptyingLeavesNoMarker(t *testing.T) {
	f := &fakeDocker{password: "secret", volumeProject: "motif-staging", volumeUsers: "motif-staging", fail: "-delete"}
	dir := stagingFolder(t)
	if err := run([]string{"-project", "motif-staging", "-dir", dir}, io.Discard, f.run); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(filepath.Join(dir, stackfiles.SeededFile)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the marker is still there")
	}
}
