//go:build integration

package server

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

// The cleanup job against real PostgreSQL: it deletes exactly the sessions
// whose refresh idle lifetime has ended and keeps the others.
//
// Verifies: data-model.md auth_sessions (a periodic job deletes rows past
// refresh_idle_expires_at), CON-APP-002 (Stream ends with the session: the
// open streams of exactly the deleted sessions end)
func TestSessionCleanupWithPostgreSQL(t *testing.T) {
	pool := storetest.MigratedPool(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		WITH u AS (INSERT INTO users (id, username, password_hash) VALUES (uuidv7(), 'alice', 'x') RETURNING id),
		     p AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u)
		INSERT INTO auth_sessions (id, user_id, access_hmac, access_expires_at, refresh_hmac,
		                           refresh_idle_expires_at, created_at, last_refreshed_at)
		SELECT uuidv7(), u.id, s.tag || 'a', $1::timestamptz, s.tag || 'r', s.idle, $1::timestamptz, $1::timestamptz
		FROM u, (VALUES ('\x01'::bytea, $1::timestamptz - interval '1 second'),
		                ('\x02'::bytea, $1::timestamptz),
		                ('\x03'::bytea, $1::timestamptz + interval '1 second')) AS s(tag, idle)`, now); err != nil {
		t.Fatal(err)
	}

	hub := events.New(events.Options{})
	streams := map[string]*events.Subscription{}
	rows, err := pool.Query(ctx, `SELECT id, substr(access_hmac, 1, 1) FROM auth_sessions`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		var tag []byte
		if err := rows.Scan(&id, &tag); err != nil {
			t.Fatal(err)
		}
		streams[string(tag)] = subscribe(t, hub, id)
	}
	if rows.Close(); rows.Err() != nil || len(streams) != 3 {
		t.Fatalf("sessions: %d, %v", len(streams), rows.Err())
	}

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runSessionCleanup(ctx, db.New(pool), hub, time.Hour, func() time.Time { return now }, slog.New(slog.DiscardHandler))
	}()
	// Wait for the streams, not the rows: the rows are gone as soon as the
	// delete commits, but the streams end only after it returns (TI-010).
	deadline := time.Now().Add(30 * time.Second)
	for streams["\x01"].Reason() == events.ReasonOpen || streams["\x02"].Reason() == events.ReasonOpen {
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	var tags []byte
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(substr(access_hmac, 1, 1), ''::bytea ORDER BY access_hmac) FROM auth_sessions`).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if string(tags) != "\x03" {
		t.Errorf("sessions left %x, want only the one still within its idle lifetime (03)", tags)
	}
	for tag, want := range map[string]events.Reason{"\x01": events.ReasonSignedOut, "\x02": events.ReasonSignedOut, "\x03": events.ReasonOpen} {
		if r := streams[tag].Reason(); r != want {
			t.Errorf("stream of session %x: %v, want %v", tag, r, want)
		}
	}
}
