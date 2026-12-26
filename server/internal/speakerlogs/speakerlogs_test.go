package speakerlogs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var at = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

func open(t *testing.T, kept int) *Store {
	t.Helper()
	s, err := Open(Options{Directory: filepath.Join(t.TempDir(), "logs"), MaxFileMiB: 1, KeptFiles: kept})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func texts(ls []Line) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Text)
	}
	return out
}

// Verifies: FR-OPS-013 (lines attributed to one speaker's file, newest last),
// FR-APP-015 (tail with a limit)
func TestAppendAndTail(t *testing.T) {
	s := open(t, 3)
	a, b := uuid.New(), uuid.New()
	if err := s.Append(a, at, []Line{{Level: "info", Text: "one"}, {Level: "error", Text: "two"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(a, at.Add(time.Second), []Line{{Level: "debug", Text: "three"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(b, at, []Line{{Level: "info", Text: "other"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Tail(a, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := "two,three"; strings.Join(texts(got), ",") != want {
		t.Errorf("tail %v, want %s", texts(got), want)
	}
	if !got[1].ReceivedAt.Equal(at.Add(time.Second)) || got[1].Level != "debug" {
		t.Errorf("line %+v", got[1])
	}
	if _, err := os.Stat(filepath.Join(s.dir, a.String()+".log")); err != nil {
		t.Errorf("file named by the speaker ID: %v", err)
	}
	none, err := s.Tail(uuid.New(), 5)
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("unknown speaker tail %v %v", none, err)
	}
}

// Verifies: FR-OPS-012 (size rotation, bounded kept files), FR-APP-015 (tail
// across the current and the previous file)
func TestRotationBoundsFilesAndTailSpansThem(t *testing.T) {
	s := open(t, 1)
	id := uuid.New()
	big := strings.Repeat("x", 4000)
	const n = 600 // about 2.4 MB: two rotations of 1 MiB files
	for i := 0; i < n; i++ {
		if err := s.Append(id, at, []Line{{Level: "info", Text: fmt.Sprintf("%05d %s", i, big)}}); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(s.dir, id.String()+"*"))
	if len(files) != 2 { // current + 1 kept, the oldest was deleted
		t.Fatalf("%d files kept, want 2: %v", len(files), files)
	}
	const want = 300 // more than the current file holds
	got, err := s.Tail(id, want)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != want || !strings.HasPrefix(got[want-1].Text, fmt.Sprintf("%05d", n-1)) || !strings.HasPrefix(got[0].Text, fmt.Sprintf("%05d", n-want)) {
		t.Errorf("tail of %d lines from %.5s to %.5s", len(got), got[0].Text, got[len(got)-1].Text)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Text[:5] <= got[i-1].Text[:5] {
			t.Fatalf("lines out of order at %d", i)
		}
	}
}

// Verifies: NFR-OPS-002, NFR-SEC-004 (secrets never reach the file)
func TestRedaction(t *testing.T) {
	secrets := []string{
		"hunter2-secret-value",
		"7K3M-Q9TB-X2HD-4WNE",
		"7KQ2-M9XD",
		"abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", // 43 characters
		"c2VjcmV0LWNyZWRlbnRpYWw",
		"$argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHQ$aGFzaGhhc2hoYXNo",
		"MIIEvQIBADANBgkq",
	}
	lines := []string{
		"login password=hunter2-secret-value ok",
		`{"password": "hunter2-secret-value", "x": 1}`,
		"reset code 7K3M-Q9TB-X2HD-4WNE sent",
		"pairing code 7KQ2-M9XD shown",
		"token abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG used",
		"Authorization: Bearer c2VjcmV0LWNyZWRlbnRpYWw",
		"stored hash $argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHQ$aGFzaGhhc2hoYXNo end",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkq\n-----END PRIVATE KEY-----",
		"refresh_token: 'hunter2-secret-value'",
	}
	s := open(t, 1)
	id := uuid.New()
	var in []Line
	for _, l := range lines {
		in = append(in, Line{Level: "info", Text: l})
	}
	if err := s.Append(id, at, in); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, id.String()+".log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if strings.Contains(string(raw), secret) {
			t.Errorf("stored file contains %q", secret)
		}
	}
	got, _ := s.Tail(id, 20)
	if len(got) != len(lines) || !strings.Contains(got[0].Text, "password="+Redacted+" ok") {
		t.Errorf("redacted lines %v", texts(got))
	}
	// Ordinary text survives.
	plain := "node started, output method usb, volume 40"
	if Redact(plain) != plain {
		t.Errorf("plain line changed: %q", Redact(plain))
	}
}

// Verifies: NFR-SEC-004 (retention: lines older than the configured age are
// not returned), FR-OPS-012 (age limit)
func TestRetentionDropsOldLines(t *testing.T) {
	now := at
	s, err := Open(Options{Directory: t.TempDir(), MaxFileMiB: 1, KeptFiles: 2, MaxAge: 48 * time.Hour, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	id := uuid.New()
	_ = s.Append(id, at.Add(-72*time.Hour), []Line{{Level: "info", Text: "old"}})
	_ = s.Append(id, at.Add(-47*time.Hour), []Line{{Level: "info", Text: "recent"}})
	_ = s.Append(id, at, []Line{{Level: "info", Text: "new"}})
	got, _ := s.Tail(id, 10)
	if strings.Join(texts(got), ",") != "recent,new" {
		t.Errorf("lines = %v, want recent,new", texts(got))
	}
	now = at.Add(2 * time.Hour) // "recent" is now 49 h old
	got, _ = s.Tail(id, 10)
	if strings.Join(texts(got), ",") != "new" {
		t.Errorf("after 2 h lines = %v, want new", texts(got))
	}
}

// Verifies: FR-OPS-012 (an unwritable directory stops the start)
func TestOpenRefusesReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a read-only directory is the case under test
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restores the test directory so it can be removed
	if _, err := Open(Options{Directory: dir, MaxFileMiB: 1}); err == nil {
		t.Error("Open accepted a read-only directory")
	}
}
