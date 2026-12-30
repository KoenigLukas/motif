//go:build integration

package server

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/spotify/spotifytest"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// Verifies: FR-AUDIO-004 (the server starts and stops without its Spotify
// service, connects once that runs and tells it what to offer, and leaves no
// goroutine behind; without the setting nothing of the experiment runs)
func TestServerRunsWithoutItsSpotifyService(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{{"off", false}, {"service comes later", true}} {
		t.Run(tc.name, func(t *testing.T) {
			service := spotifytest.New(t)
			service.Stop()
			socket := ""
			if tc.enabled {
				socket = service.SocketPath()
			}
			cfg, material := runConfig(t, socket)

			var mu sync.Mutex
			var buf bytes.Buffer
			logs := func() string {
				mu.Lock()
				defer mu.Unlock()
				return buf.String()
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ready, ended := make(chan struct{}), make(chan error, 1)
			go func() {
				ended <- Run(ctx, Options{
					Config: cfg, Keys: material, Logger: slog.New(slog.NewJSONHandler(&lockedWriter{w: &buf, mu: &mu}, nil)),
					Ready: func(Addresses) { close(ready) },
				})
			}()
			select {
			case <-ready:
			case err := <-ended:
				t.Fatalf("Run ended early: %v", err)
			case <-time.After(time.Minute):
				t.Fatalf("not ready:\n%s", logs())
			}
			service.Start()
			if tc.enabled {
				deadline := time.Now().Add(30 * time.Second)
				told := func(c spotifytest.Call) bool { return c.Request == "PutReceivers" && len(c.Receivers) == 0 }
				for !strings.Contains(logs(), "spotify service connected") || !slices.ContainsFunc(service.Calls(), told) {
					if time.Now().After(deadline) {
						t.Fatalf("never connected:\n%s", logs())
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			stop()
			select {
			case err := <-ended:
				if err != nil {
					t.Errorf("Run = %v, want nil", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the server did not stop")
			}
			stacks := make([]byte, 1<<20)
			stacks = stacks[:runtime.Stack(stacks, true)]
			for _, left := range []string{"httpapi.(*Spotify", "spotify.(*Watcher)", "playback.(*LivePipe)"} {
				if bytes.Contains(stacks, []byte(left)) {
					t.Errorf("a goroutine of %s) is left:\n%s", left, stacks)
				}
			}
			if !tc.enabled && strings.Contains(logs(), "spotify") {
				t.Errorf("the experiment is off but was logged:\n%s", logs())
			}
		})
	}
}

// runConfig is the configuration of a whole server on a database of its own,
// with free ports on the loopback address and no announcement.
func runConfig(t *testing.T, spotifySocket string) (*config.Config, *keys.Material) {
	t.Helper()
	_, dsn := storetest.MigratedDSN(t)
	database, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.InitDatabasePassword(dir, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "motif-server.yaml")
	if err := os.WriteFile(path, fmt.Appendf(nil, `
public_origin: https://motif.local
listen: {https: "127.0.0.1:0", http: "", client_api: "127.0.0.1:0"}
keys:
  browser_cert_file: browser.crt
  browser_key_file: browser.key
  control_cert_file: control.crt
  control_key_file: control.key
  hmac_key_file: hmac.key
database: {host: %q, port: %d, name: %q, user: %q, password_file: db-password, sslmode: disable}
discovery: {enabled: false}
speaker_logs: {directory: %q}
library: {data_root: %q}
audio: {control_url: "http://127.0.0.1:1", fifo_dir: %q, decoder_socket: %q}
spotify: {socket: %q}
`, database.Host, database.Port, database.Database, database.User,
		filepath.Join(dir, "logs"), filepath.Join(dir, "libraries"), dir, filepath.Join(dir, "decoder.sock"), spotifySocket), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	material, err := keys.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	material.DatabasePassword = database.Password
	return cfg, material
}
