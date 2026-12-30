package httpapi

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/library"
)

// opened is an aheadItem of the file at rel whose opening has ended.
func opened(rel string) (*aheadItem, *fakePCM) {
	s := &fakePCM{}
	a := &aheadItem{rel: rel, cancel: func() {}, done: make(chan struct{}), stream: s}
	close(a.done)
	return a, s
}

// The file opened ahead is the start's first item, or is closed again when
// the queue begins with another one.
// Verifies: FR-AUDIO-014 (the first supported file begins), FR-AUDIO-011.
func TestFirstItemOpenedAhead(t *testing.T) {
	a, s := opened("album/a.wav")
	if got, answer := a.take("album/a.wav"); got != s || answer != nil {
		t.Errorf("take of the same file = %v, %v; want its stream", got, answer)
	}
	if s.closed.Load() {
		t.Error("the taken stream is closed")
	}

	a, s = opened("album/notes.wav")
	if got, answer := a.take("album/a.wav"); got != nil || answer != nil {
		t.Errorf("take of another file = %v, %v; want nothing", got, answer)
	}
	waitFor(t, "the stream nobody takes to close", s.closed.Load)

	var none *aheadItem
	if got, answer := none.take("album/a.wav"); got != nil || answer != nil {
		t.Errorf("take of nothing = %v, %v", got, answer)
	}
}

// Verifies: FR-AUDIO-014 (the supported files of a folder are queued): a start
// takes what an earlier look read from an unchanged file, but reads the one it
// begins with (ADR 0171).
func TestStartOfAFolderReadsUnchangedFilesOnce(t *testing.T) {
	dir := t.TempDir()
	s := &appServer{log: discard(), library: library.Options{Probes: library.NewProbeMemory()}}
	song, note, other := filepath.Join(dir, "a.wav"), filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.wav")
	before := time.Now().Add(-time.Hour).Truncate(time.Second)
	put := func(path string, b []byte, at time.Time) {
		t.Helper()
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	queued := func() string {
		t.Helper()
		root, err := s.libraryRoot("server_folder", dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		files, err := root.ListFolderFiles(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		items, _, answer := s.resolveFolder(t.Context(), opStart, root, files)
		if answer != nil {
			return "none"
		}
		names := make([]string, len(items))
		for i, item := range items {
			names[i] = item.name
		}
		return strings.Join(names, " ")
	}
	put(song, minimalWAV(), before)
	put(note, []byte("no music"), before)
	put(other, minimalWAV(), before)
	if got := queued(); got != "a.wav c.wav" {
		t.Fatalf("first start = %s", got)
	}
	// Other content, same size and time: only another read tells.
	put(other, make([]byte, len(minimalWAV())), before)
	if got := queued(); got != "a.wav c.wav" {
		t.Errorf("an unchanged file was read again: %s", got)
	}
	put(song, make([]byte, len(minimalWAV())), before)
	put(other, minimalWAV(), before)
	if got := queued(); got != "c.wav" {
		t.Errorf("the start begins with a file that is no song any more: %s", got)
	}
	put(other, make([]byte, len(minimalWAV())), before.Add(time.Minute))
	if got := queued(); got != "none" {
		t.Errorf("a changed file was not read again: %s", got)
	}
}

// Verifies: FR-AUDIO-014: a refusal or a panic after the first file was begun
// leaves no decoder running.
func TestFirstItemOfARefusedStartIsClosed(t *testing.T) {
	a, s := opened("album/a.wav")
	abandonUnless(&fileQueue{ahead: a}, a)
	if s.closed.Load() {
		t.Error("the stream of the queue is closed")
	}
	abandonUnless(nil, a)
	waitFor(t, "the stream of a refused start to close", s.closed.Load)
}

// minimalWAV is a 44.1 kHz 16-bit stereo PCM WAV header without samples.
func minimalWAV() []byte {
	le32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	le16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	fmtChunk := slices.Concat([]byte("fmt "), le32(16), le16(1), le16(2), le32(44100), le32(44100*4), le16(4), le16(16))
	return slices.Concat([]byte("RIFF"), le32(uint32(4+len(fmtChunk))), []byte("WAVE"), fmtChunk, []byte("data"), le32(0)) //nolint:gosec // test builder
}
