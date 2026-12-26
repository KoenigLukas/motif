package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// fakeClock advances only when the retry loop sleeps.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

func dbConfig(retry time.Duration) config.Database {
	return config.Database{Host: "db", Port: 5432, Name: "motif", User: "motif", SSLMode: "disable", ConnectRetry: config.Duration(retry)}
}

// Verifies: FR-OPS-008 (Database starts late: reachable after 20 s with a 60 s window)
func TestConnectWaitsForALateDatabase(t *testing.T) {
	c := &fakeClock{now: time.Unix(0, 0)}
	start := c.now
	attempts := 0
	pool := &pgxpool.Pool{}
	open := func(context.Context, string) (*pgxpool.Pool, error) {
		attempts++
		if c.now.Sub(start) < 20*time.Second {
			return nil, errors.New("connection refused")
		}
		return pool, nil
	}
	var logs bytes.Buffer
	got, err := connectWith(t.Context(), dbConfig(60*time.Second), "a-long-database-password", slog.New(slog.NewJSONHandler(&logs, nil)), c, open)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if got != pool || attempts < 3 {
		t.Errorf("pool %p after %d attempts", got, attempts)
	}
	if waited := c.now.Sub(start); waited < 20*time.Second || waited > 26*time.Second {
		t.Errorf("connected after %s, want shortly after 20s", waited)
	}
	if strings.Contains(logs.String(), "a-long-database-password") {
		t.Error("the retry log contains the password")
	}
}
