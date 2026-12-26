package logging

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
)

func TestOrDiscard(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, "info")
	if got := OrDiscard(l); got != l {
		t.Fatal("OrDiscard replaced a set logger")
	}
	d := OrDiscard(nil)
	if d == nil || d.Enabled(context.Background(), slog.LevelError) {
		t.Fatal("OrDiscard(nil) is not a discarding logger")
	}
}
