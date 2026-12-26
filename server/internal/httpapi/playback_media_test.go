package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Verifies: CON-AUDIO-001 (without a media pipeline every file start is
// refused), FR-PLAY-002 (ending a session never fails on its media)
func TestNoMediaRefusesFileStarts(t *testing.T) {
	s := &appServer{log: discard(), media: noMedia{}}
	if got := s.mediaReady(t.Context(), opStart); got == nil || got.(apiError).code != errcode.AudioEngineUnavailable {
		t.Errorf("mediaReady = %+v, want audio_engine_unavailable", got)
	}
	p := &fakePCM{}
	if _, err := (noMedia{}).Play(uuid.New(), 1, p, 0); err == nil || !p.closed.Load() {
		t.Errorf("Play = %v, closed %v: want an error and the stream closed", err, p.closed.Load())
	}
	s.releaseMedia(t.Context(), pgtype.UUID{Bytes: uuid.New(), Valid: true}) // no panic, nothing to release
}

// Verifies: FR-PLAY-002 (release stops the feed before snapserver releases
// the clients and the stream; a failure is only logged)
func TestReleaseMediaOrder(t *testing.T) {
	m := newFakeMedia()
	m.removeErr = errors.New("snapserver down")
	s := &appServer{log: discard(), media: m}
	id := uuid.New()
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // a client that went away does not stop the release
	s.releaseMedia(ctx, pgtype.UUID{Bytes: id, Valid: true})
	got := m.takeCalls()
	if len(got) != 2 || got[0] != "stop "+id.String() || got[1] != "remove "+id.String() {
		t.Errorf("calls = %q, want stop then remove", got)
	}
}

// Verifies: FR-PLAY-013 (members are released even when the request has
// ended; a media failure is logged and not returned)
func TestReleaseMemberMedia(t *testing.T) {
	media := newFakeMedia()
	media.removeErr = errNoMedia
	var logs strings.Builder
	s := &appServer{log: slog.New(slog.NewTextHandler(&logs, nil)), media: media}
	sid, speaker := uuid.New(), uuid.New()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.releaseMemberMedia(ctx, sid, map[uuid.UUID]string{speaker: "client"})
	want := []string{fmt.Sprintf("remove-members %s map[%s:client]", sid, speaker)}
	if got := media.takeCalls(); !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
	if !strings.Contains(logs.String(), "not fully released") {
		t.Errorf("failure not logged: %q", logs.String())
	}
}
