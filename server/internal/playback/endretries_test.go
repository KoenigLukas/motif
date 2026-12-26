package playback

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Verifies: FR-PLAY-002, BUG-008 (a failed ending is tried again until it
// succeeds; a repeated failure is logged at Debug, the success at Info; a
// session the routine reports done leaves the set)
func TestEndRetriesPass(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := NewEndRetries()
	failing, done := uuid.New(), uuid.New()
	if !r.Add(failing) || r.Add(failing) || !r.Add(done) {
		t.Fatal("Add does not report a new session once")
	}
	r.Pass(t.Context(), log) // unbound: nothing runs
	if r.Len() != 2 {
		t.Fatalf("unbound pass changed the set: %d", r.Len())
	}
	fails := 2
	var tried []uuid.UUID
	r.Bind(func(_ context.Context, id uuid.UUID) (bool, error) {
		tried = append(tried, id)
		if id == failing && fails > 0 {
			fails--
			return false, errors.New("database down")
		}
		return id == failing, nil // done: nothing left to end
	})
	r.Pass(t.Context(), log)
	if r.Len() != 1 || len(tried) != 2 {
		t.Fatalf("after one pass: %d pending, tried %v", r.Len(), tried)
	}
	r.Pass(t.Context(), log)
	r.Pass(t.Context(), log)
	if r.Len() != 0 {
		t.Fatalf("still pending after the routine succeeded: %d", r.Len())
	}
	out := buf.String()
	if n := strings.Count(out, "level=DEBUG msg=\"session end failed again"); n != 2 {
		t.Errorf("repeated failures logged %d times at Debug:\n%s", n, out)
	}
	if strings.Contains(out, "level=WARN") || strings.Contains(out, "level=ERROR") {
		t.Errorf("a retry logged above Debug:\n%s", out)
	}
	if !strings.Contains(out, "failed_tries=3") {
		t.Errorf("success after retries not logged with its tries:\n%s", out)
	}
	if n := strings.Count(out, "level=INFO msg=\"session ended after retries"); n != 1 {
		t.Errorf("a real end logged %d times at Info:\n%s", n, out)
	}
	if n := strings.Count(out, "level=DEBUG msg=\"session no longer needs an end retry"); n != 1 {
		t.Errorf("a session needing no end logged %d times at Debug:\n%s", n, out)
	}
	var none *EndRetries
	if none.Add(failing) || none.Len() != 0 {
		t.Error("a nil job takes sessions")
	}
}

// Verifies: FR-PLAY-002 (a session added while its own try runs is tried
// again, so a second speaker's late clear is not lost), BUG-088
func TestEndRetriesAddedDuringTry(t *testing.T) {
	id := uuid.New()
	r := NewEndRetries()
	tries := 0
	r.Bind(func(context.Context, uuid.UUID) (bool, error) {
		if tries++; tries == 1 {
			r.Add(id)
			return false, nil // a speaker refused again
		}
		return true, nil
	})
	r.Add(id)
	log := slog.New(slog.DiscardHandler)
	r.Pass(t.Context(), log)
	if r.Len() != 1 {
		t.Fatal("the session added during its try was dropped")
	}
	r.Pass(t.Context(), log)
	if r.Len() != 0 || tries != 2 {
		t.Errorf("%d sessions left after %d tries, want none after 2", r.Len(), tries)
	}
}
