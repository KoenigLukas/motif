package spotify_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/spotify/spotifytest"
)

// Verifies: FR-AUDIO-004
func TestRequestsReachTheService(t *testing.T) {
	fake := spotifytest.New(t)
	client := spotify.ClientFor(fake.SocketPath())
	ctx := t.Context()
	kitchen := spotify.WantedReceiver{ID: uuid.New(), Name: "Kitchen"}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	receiver := func() spotify.Receiver {
		t.Helper()
		r, ok := fake.Snapshot().Receiver(kitchen.ID)
		if !ok {
			t.Fatal("no receiver")
		}
		return r
	}

	busy := uuid.New()
	do(client.PutReceivers(ctx, []spotify.WantedReceiver{kitchen}, []uuid.UUID{busy}))
	if receiver().Running {
		t.Error("a receiver runs without a key")
	}
	do(client.PutKey(ctx, "s3cret-key"))
	fake.Play(kitchen.ID)
	do(client.Command(ctx, kitchen.ID, spotify.Command{Name: spotify.CommandPause}))
	do(client.Command(ctx, kitchen.ID, spotify.VolumeCommand(0)))
	if r := receiver(); !r.Running || !r.LoggedIn || r.Status != spotify.StatusPaused || r.Volume == nil || *r.Volume != 0 {
		t.Errorf("after play, pause and volume 0: %+v", r)
	}
	fake.Crash(kitchen.ID)
	if r := receiver(); r.Running || r.Active || !r.LoggedIn {
		t.Errorf("after a crash: %+v", r)
	}
	fake.Restart(kitchen.ID)
	do(client.Forget(ctx, kitchen.ID))
	if r := receiver(); !r.Running || r.LoggedIn {
		t.Errorf("after forget: %+v", r)
	}
	if err := client.Forget(ctx, uuid.New()); !errors.Is(err, spotify.ErrNotFound) {
		t.Errorf("an unknown receiver: %v", err)
	}

	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, spotify.MaxCoverBytes-8)...)
	cover, err := client.Cover(ctx, fake.AddCover(png))
	do(err)
	if cover.MediaType != library.MediaPNG || !bytes.Equal(cover.Data, png) {
		t.Errorf("cover: %s, %d bytes", cover.MediaType, len(cover.Data))
	}
	do(client.DeleteKey(ctx))
	do(client.PutReceivers(ctx, nil, nil))
	if s := fake.Snapshot(); s.Soloist.KeySet || len(s.Receivers) != 0 {
		t.Errorf("at the end: %+v", s)
	}

	var requests []string
	for _, c := range fake.Calls() {
		requests = append(requests, c.Request)
	}
	want := []string{"PutReceivers", "PutKey", "Command", "Command", "Forget", "Forget", "DeleteKey", "PutReceivers"}
	if !slices.Equal(requests, want) {
		t.Errorf("recorded %v, want %v", requests, want)
	}
	if keep := fake.Calls()[0].Keep; !slices.Equal(keep, []uuid.UUID{busy}) {
		t.Errorf("to keep: %v, want %v", keep, busy)
	}
	if key := fake.Calls()[1].Key; string(key) != "s3cret-key" {
		t.Error("another key arrived")
	}
}

// Verifies: FR-OPS-002
func TestReconnectSendsTheReceivers(t *testing.T) {
	fake := spotifytest.New(t)
	fake.Ready()
	views := make(chan spotify.View, 100)
	watcher := spotify.NewWatcher(spotify.ClientFor(fake.SocketPath()), slog.New(slog.DiscardHandler),
		func(v spotify.View) { views <- v })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); watcher.Run(ctx) }()
	defer func() { cancel(); <-done }()
	await := func(what string, ok func(spotify.View) bool) {
		t.Helper()
		deadline := time.After(30 * time.Second)
		for {
			select {
			case v := <-views:
				if ok(v) {
					return
				}
			case <-deadline:
				t.Fatalf("never seen: %s; now %+v", what, watcher.Latest())
			}
		}
	}

	kitchen := uuid.New()
	if err := watcher.SetReceivers([]spotify.WantedReceiver{{ID: kitchen, Name: "Kitchen"}}, nil); err != nil {
		t.Fatal(err)
	}
	runs := func(v spotify.View) bool {
		r, ok := v.Snapshot.Receiver(kitchen)
		return v.Available && ok && r.Running
	}
	await("the receiver", runs)
	fake.SetTrack(kitchen, spotify.Track{Title: "Song", Artist: "Band"})
	await("the track", func(v spotify.View) bool {
		r, _ := v.Snapshot.Receiver(kitchen)
		return r.Track != nil && *r.Track == spotify.Track{Title: "Song", Artist: "Band"}
	})
	fake.Stop()
	await("the loss", func(v spotify.View) bool { return !v.Available })
	fake.Start()
	await("the receiver after the restart", runs)
	if calls := fake.Calls(); len(calls) != 2 {
		t.Errorf("%d requests, want the receivers once per connection", len(calls))
	}
}
