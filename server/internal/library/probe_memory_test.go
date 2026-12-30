package library

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// probeFolder writes files with the given contents, last changed an hour ago,
// and gives the root with a memory and a function that lists and probes them.
func probeFolder(t *testing.T, memory *ProbeMemory, files map[string][]byte) (string, func() map[string]FileProbe) {
	t.Helper()
	dir := t.TempDir()
	for name, b := range files {
		writeAged(t, filepath.Join(dir, name), b, time.Hour)
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{Probes: memory})
	return dir, func() map[string]FileProbe {
		t.Helper()
		entries, err := r.List(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		probed, err := r.ProbeEntries(t.Context(), entries)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]FileProbe{}
		for i, e := range entries {
			out[e.Name] = probed[i]
		}
		return out
	}
}

func writeAged(t *testing.T, path string, b []byte, age time.Duration) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age).Truncate(time.Second)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// memorySong is a playable file with a title of one digit, so that two of them
// have the same size.
func memorySong(n int) []byte {
	info := probeFLACInfo(44100, 2, 16)
	return cat(info, picFlacBlock(4, true, tagVC("TITLE=Song "+strconv.Itoa(n), "ARTIST=Band")))
}

// Verifies: FR-APP-017, ADR 0156 (a listing reads only files that are new or
// changed, and a file that became readable or was replaced shows its new state)
func TestProbeEntriesReadsOnlyChangedFiles(t *testing.T) {
	memory := NewProbeMemory()
	dir, list := probeFolder(t, memory, map[string][]byte{"a.flac": memorySong(1), "b.flac": memorySong(2), "note.txt": []byte("no music")})
	at := func(name string) string { return filepath.Join(dir, name) }
	title := func(got map[string]FileProbe, name, want string, supported bool) {
		t.Helper()
		if p := got[name]; !p.Done || p.Supported != supported || p.Tags.Title != want {
			t.Errorf("%s = %+v, want title %q, supported %v", name, p, want, supported)
		}
	}
	first := list()
	title(first, "a.flac", "Song 1", true)
	title(first, "b.flac", "Song 2", true)
	title(first, "note.txt", "", false)

	// Same size and time, other content: only a read would show it.
	info, err := os.Stat(at("a.flac"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at("a.flac"), memorySong(3), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(at("a.flac"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	title(list(), "a.flac", "Song 1", true)

	writeAged(t, at("a.flac"), memorySong(4), time.Minute)  // another time
	writeAged(t, at("b.flac"), []byte("broken"), time.Hour) // another size
	writeAged(t, at("c.flac"), memorySong(5), time.Hour)    // new
	got := list()
	title(got, "a.flac", "Song 4", true)
	title(got, "b.flac", "", false)
	title(got, "c.flac", "Song 5", true)
}

// Verifies: FR-APP-017, ADR 0156 (a file changed a moment ago is read again,
// and so is every file without a memory)
func TestProbeEntriesReadsAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		memory *ProbeMemory
		age    time.Duration
	}{
		"just written": {NewProbeMemory(), 0},
		"no memory":    {nil, time.Hour},
	} {
		dir, list := probeFolder(t, tc.memory, map[string][]byte{"a.flac": nil})
		at := time.Now().Add(-tc.age)
		for n := 1; n <= 2; n++ {
			if err := os.WriteFile(filepath.Join(dir, "a.flac"), memorySong(n), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(dir, "a.flac"), at, at); err != nil {
				t.Fatal(err)
			}
			if got, want := list()["a.flac"].Tags.Title, "Song "+strconv.Itoa(n); got != want {
				t.Errorf("%s: title = %q, want %q", name, got, want)
			}
		}
	}
}

// Verifies: FR-AUDIO-021, ADR 0169 (what a listing reads of a song also tells
// whether it has a picture, and only when the bytes read are enough)
func TestProbeEntriesRemembersPictures(t *testing.T) {
	info := probeFLACInfo(44100, 2, 16)
	picture := picFlacBlock(6, true, picFlacPic(3, "image/jpeg", "", picJPEG(200)))
	dir := t.TempDir()
	for name, b := range map[string][]byte{
		"with.flac":    cat(info, picture),
		"without.flac": memorySong(1),
		// The picture stands behind what a probe reads.
		"behind.flac": cat(info, picFlacBlock(1, false, make([]byte, ProbeWindow)), picture),
	} {
		writeAged(t, filepath.Join(dir, name), b, time.Hour)
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{Probes: NewProbeMemory(), Covers: NewCoverMemory()})
	entries, err := r.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ProbeEntries(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		has, known := r.RememberedPicture(e)
		if wantHas, wantKnown := e.Name == "with.flac", e.Name != "behind.flac"; has != wantHas || known != wantKnown {
			t.Errorf("%s: picture %v, known %v; want %v, %v", e.Name, has, known, wantHas, wantKnown)
		}
		if _, ok, err := r.EmbeddedPicture(t.Context(), e.Rel); err != nil || ok != (e.Name != "without.flac") {
			t.Errorf("%s: a look-up finds %v (%v)", e.Name, ok, err)
		}
	}
}

// Verifies: FR-APP-017, ADR 0169 (the files of a folder are read several at
// once, and each result stands at its own file)
func TestProbeFilesKeepsTheOrder(t *testing.T) {
	dir := t.TempDir()
	rels := make([]string, 60)
	for i := range rels {
		rels[i] = strconv.Itoa(i) + ".flac"
		if i%10 != 7 {
			writeAged(t, filepath.Join(dir, rels[i]), memorySong(i), time.Hour)
		}
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	got, err := r.ProbeFiles(t.Context(), rels)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range got {
		missing := i%10 == 7
		if !p.Done || errors.Is(p.Err, ErrNotFound) != missing || p.Supported == missing || !missing && p.Tags.Title != "Song "+strconv.Itoa(i) {
			t.Errorf("%s = %+v", rels[i], p)
		}
	}
}

// Verifies: NFR-SEC-001, ADR 0156 (the memory stays within its limit and keeps the files
// used last)
func TestProbeMemoryIsBounded(t *testing.T) {
	m := NewProbeMemory()
	m.files.limit = 10
	key := func(i int) probeKey { return probeKey{root: "/music", rel: strconv.Itoa(i)} }
	for i := range 1000 {
		m.store(key(i), FileProbe{Done: true, Supported: true})
		if _, ok := m.lookup(key(0)); !ok {
			t.Fatalf("the file used every time is gone after %d others", i)
		}
		if n := len(m.files.recent) + len(m.files.older); n > 2*m.files.limit {
			t.Fatalf("%d files held, want at most %d", n, 2*m.files.limit)
		}
	}
	if _, ok := m.lookup(key(500)); ok {
		t.Error("a file not used for long is still held")
	}
	m.store(key(-1), FileProbe{Done: true, Err: ErrNotFile})
	m.store(key(-2), FileProbe{})
	for _, i := range []int{-1, -2} {
		if _, ok := m.lookup(key(i)); ok {
			t.Errorf("a file that was not read is remembered (%d)", i)
		}
	}
}
