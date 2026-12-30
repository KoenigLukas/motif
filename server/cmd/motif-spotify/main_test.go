//go:build linux

package main

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// The service listens for its own user only, replaces the socket of a crashed
// run, answers without a Soloist, and ends cleanly.
//
// Verifies: FR-OPS-002
func TestRunServesAndStops(t *testing.T) {
	dir, err := os.MkdirTemp("", "sp") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, spotify.SocketName)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	_ = stale.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := filepath.Join(dir, "data")
	args := []string{"-run", dir, "-data", data, "-pipewire-config", "../../deploy/spotify/pipewire.conf.in",
		"-soloist", filepath.Join(dir, "missing")} // no download
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, args, &stdout, &stderr) }()
	client := spotify.ClientFor(sock)
	for deadline := time.Now().Add(10 * time.Second); client.PutReceivers(ctx, nil, nil) != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the service does not answer")
		}
	}
	if err := client.PutKey(ctx, "dummy-key"); err != nil {
		t.Error(err)
	}
	for path, mode := range map[string]fs.FileMode{sock: fs.ModeSocket | 0o700, data: fs.ModeDir | 0o700, filepath.Join(data, "api-key"): 0o600} {
		if fi, err := os.Stat(path); err != nil || fi.Mode() != mode {
			t.Errorf("%s: %v %v, want %v", path, fi, err, mode)
		}
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(stdout.String(), `"msg":"stopped"`) || strings.Contains(stdout.String(), "dummy-key") {
			t.Errorf("exit code %d, stderr %q, log %q", code, stderr.String(), stdout.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop")
	}
	if _, err := os.Stat(sock); err == nil {
		t.Error("socket left behind after a clean stop")
	}
}

// Verifies: FR-OPS-002
func TestRefusedStarts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, spotify.SocketName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	conf := []string{"-data", t.TempDir(), "-pipewire-config", "../../deploy/spotify/pipewire.conf.in", "-run"}
	for name, c := range map[string]struct {
		args []string
		code int
	}{
		"another file in place of the socket": {append(conf, dir), 1},
		"a relative folder":                   {append(conf, "run"), 1},
		"an argument":                         {[]string{"extra"}, 2},
	} {
		if code := run(t.Context(), c.args, &bytes.Buffer{}, &bytes.Buffer{}); code != c.code {
			t.Errorf("%s: exit code %d, want %d", name, code, c.code)
		}
	}
}
