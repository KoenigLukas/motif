//go:build unix

package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The helper listens with the socket mode the server needs, replaces a stale
// socket, and stops cleanly (exit 0, socket removed) when its context ends,
// as on SIGTERM.
//
// Verifies: FR-AUDIO-011 (ADR 0073: the decoder is a helper of its own behind a socket)
func TestRunServesAndStops(t *testing.T) {
	dir, err := os.MkdirTemp("", "decm")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "d.sock")
	stale, err := listen(sock) // a socket a crashed run left behind
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	_ = stale.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	var stdout, stderr bytes.Buffer
	args := []string{"-socket", sock, "-ffmpeg", "/bin/false", "-ffprobe", "/bin/false"}
	go func() { done <- run(ctx, args, &stdout, &stderr) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		fi, err := os.Stat(sock)
		if err == nil && fi.Mode().Type() == fs.ModeSocket && fi.Mode().Perm() == socketMode {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("socket not ready: %v %v", fi, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code %d, stderr %q", code, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop")
	}
	if _, err := os.Stat(sock); err == nil {
		t.Error("socket left behind after a clean stop")
	}
	if !strings.Contains(stdout.String(), `"msg":"stopped"`) {
		t.Errorf("no stop record in %q", stdout.String())
	}
}

// Verifies: FR-AUDIO-011 (ADR 0073: only a stale socket is replaced, never another file)
func TestListenRefusesNonSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listen(path); err == nil {
		t.Fatal("listen replaced a regular file")
	}
}
