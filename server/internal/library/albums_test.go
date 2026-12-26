//go:build linux

package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func isFLAC(name string) bool { return strings.HasSuffix(name, ".flac") }

// setAges gives the folders (paths below dir) a modification time that many
// hours ago.
func setAges(t *testing.T, dir string, hours map[string]int) {
	t.Helper()
	now := time.Now()
	for rel, h := range hours {
		at := now.Add(-time.Duration(h) * time.Hour)
		if err := os.Chtimes(filepath.Join(dir, rel), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// relsOf are the paths of the entries, the root as ".".
func relsOf(es []Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Rel
		if e.Rel == "" {
			out[i] = "."
		}
	}
	return out
}

// Verifies: FR-AUDIO-021 (which folders are albums, their order, and what
// the walk passes over)
func TestNewestFolders(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		links map[string]string // link: target
		ages  map[string]int
		keep  int
		want  []string
	}{
		{
			name:  "newest first, a nested album and one of its parent, no audio passed over",
			files: []string{"old/a.flac", "artist/new/a.flac", "artist/a.flac", "scans/x.jpg", "empty/"},
			ages:  map[string]int{"old": 9, "artist/new": 1, "artist": 5, "scans": 0, "empty": 0},
			keep:  4,
			want:  []string{"artist/new", "artist", "old"},
		},
		{
			name:  "one time: by name, then by path, and only the best kept",
			files: []string{"x/beta/a.flac", "y/Alpha/a.flac", "a/beta/a.flac", "gamma/a.flac"},
			ages:  map[string]int{"x/beta": 2, "y/Alpha": 2, "a/beta": 2, "gamma": 2},
			keep:  3,
			want:  []string{"y/Alpha", "a/beta", "x/beta"},
		},
		{
			name:  "the root is an album and comes first in a tie",
			files: []string{"a.flac", "b/a.flac", "c/a.flac"},
			ages:  map[string]int{"b": 3, "c": 1, "": 3},
			keep:  4,
			want:  []string{"c", ".", "b"},
		},
		{
			name:  "hidden folders and files, and a folder named like a song",
			files: []string{".trash/a.flac", "a/.b.flac", "dir/x.flac/", "ok/a.flac"},
			keep:  4,
			want:  []string{"ok"},
		},
		{
			name:  "loops, a folder reached twice and links that leave the library",
			files: []string{"b/sub/a.flac", "c/note.txt"},
			links: map[string]string{
				"b/sub/up": "../..", "b/sub/self": ".", "a": "b", "out": "OUTSIDE", "c/out.flac": "OUTSIDE/a.flac",
				"c/broken.flac": "gone.flac", "d.flac": "d.flac",
			},
			keep: 4,
			want: []string{"a/sub"},
		},
		{
			name:  "a link to a song inside counts",
			files: []string{"songs/a.flac", "mix/"},
			links: map[string]string{"mix/a.flac": "../songs/a.flac"},
			ages:  map[string]int{"songs": 2, "mix": 1},
			keep:  4,
			want:  []string{"mix", "songs"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outside, dir := t.TempDir(), t.TempDir()
			writeTree(t, outside, "a.flac")
			writeTree(t, dir, tc.files...)
			for link, target := range tc.links {
				symlink(t, strings.Replace(target, "OUTSIDE", outside, 1), filepath.Join(dir, link))
			}
			setAges(t, dir, tc.ages)
			got, incomplete, err := newRoot(t, KindServerFolder, dir, "", Options{}).NewestFolders(t.Context(), tc.keep, isFLAC)
			if err != nil || incomplete || !equal(relsOf(got), tc.want) {
				t.Fatalf("NewestFolders = %v, %v, %v; want %v", relsOf(got), incomplete, err, tc.want)
			}
			for _, e := range got {
				fi, err := os.Stat(filepath.Join(dir, e.Rel))
				if err != nil {
					t.Fatal(err)
				}
				id, _ := EncodeItemID(e.Rel)
				if e.ItemID != id || e.Type != EntryFolder || !e.ModifiedAt.Equal(fi.ModTime()) || e.Rel != "" && e.Name != filepath.Base(e.Rel) {
					t.Errorf("entry %+v, want ID %q and time %s", e, id, fi.ModTime())
				}
			}
		})
	}
}

// Verifies: FR-AUDIO-021 (a walk ends at its limits with what it saw)
func TestNewestFoldersLimits(t *testing.T) {
	dir := t.TempDir()
	deepest := strings.Repeat("d/", MaxNewestDepth)
	writeTree(t, dir, "a/a.flac", "b/a.flac", deepest+"a.flac")
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	setAges(t, dir, map[string]int{"a": 1, "b": 2, deepest: 3})
	all := []string{"a", "b", strings.TrimSuffix(deepest, "/")}
	const folders = 3 + MaxNewestDepth // the root, a, b and the chain
	check := func(name string, depth, limit int, want []string, wantIncomplete bool) {
		t.Helper()
		got, incomplete, err := r.newestFolders(t.Context(), 4, isFLAC, depth, limit)
		if err != nil || incomplete != wantIncomplete || !equal(relsOf(got), want) {
			t.Errorf("%s: %v, %v, %v; want %v, %v", name, relsOf(got), incomplete, err, want, wantIncomplete)
		}
	}
	check("exactly at both limits", MaxNewestDepth, folders, all, false)
	check("one level too deep", MaxNewestDepth-1, folders, all[:2], true)
	check("one folder too many", MaxNewestDepth, folders-1, all[:2], true)
	check("more in one folder than a walk takes", MaxNewestDepth, 2, all[:1], true)

	writeTree(t, dir, deepest+"e/a.flac")
	got, incomplete, err := r.NewestFolders(t.Context(), 4, isFLAC)
	if err != nil || !incomplete || len(got) != 3 {
		t.Errorf("NewestFolders below the deepest level = %v, %v, %v; want 3 folders, incomplete", relsOf(got), incomplete, err)
	}
}

// expiring is a context whose deadline passes when done is closed.
type expiring struct {
	context.Context //nolint:containedctx // a context itself
	done            chan struct{}
}

func (c expiring) Done() <-chan struct{} { return c.done }

func (c expiring) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// Verifies: FR-AUDIO-021 (what ends the walk between and inside folders: a
// deadline keeps what was seen, a cancellation and a failing share do not)
func TestNewestFoldersEndEarly(t *testing.T) {
	for _, tc := range []struct {
		name string
		// at runs when the walk is inside folder b; hang then blocks it.
		at      func(dir string, cancel, expire func())
		hang    bool
		timeout time.Duration
		want    []string
		err     error
	}{
		{name: "deadline while a folder hangs", at: func(_ string, _, expire func()) { expire() }, hang: true, want: []string{"a"}},
		{name: "canceled", at: func(_ string, cancel, _ func()) { cancel() }, hang: true, err: context.Canceled},
		{name: "library gone", at: func(dir string, _, _ func()) { _ = os.Rename(dir, dir+"-gone") }, err: ErrUnavailable},
		{name: "folder hangs past the root's timeout", at: func(string, func(), func()) {}, hang: true, timeout: 300 * time.Millisecond, err: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "lib")
			writeTree(t, dir, "a/a.flac", "b/stop.flac", "c/a.flac")
			release := make(chan struct{})
			defer close(release)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			expire := func() {}
			if tc.err == nil {
				e := expiring{Context: t.Context(), done: make(chan struct{})}
				ctx, expire = e, func() { close(e.done) }
			}
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			got, incomplete, err := newRoot(t, KindServerFolder, dir, "", Options{Timeout: timeout}).NewestFolders(ctx, 4, func(name string) bool {
				if name == "stop.flac" {
					tc.at(dir, cancel, expire)
					if tc.hang {
						<-release
					}
				}
				return isFLAC(name)
			})
			if !errors.Is(err, tc.err) || incomplete != (tc.err == nil) || !equal(relsOf(got), tc.want) {
				t.Errorf("NewestFolders = %v, %v, %v; want %v, %v", relsOf(got), incomplete, err, tc.want, tc.err)
			}
		})
	}
}

// Verifies: FR-AUDIO-021 (one folder that cannot be read any more is passed
// over, a library that cannot be read is unavailable). No permissions: the
// tests run as root, which reads every folder.
func TestNewestFoldersUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name string
		// at runs while folder a is read: b is listed by then, but not read.
		at   func(b string) error
		root string // the library, below the test's folder
		want []string
		err  error
	}{
		{name: "folder replaced by a file", root: "lib", want: []string{"c", "a"}, at: func(b string) error {
			return errors.Join(os.RemoveAll(b), os.WriteFile(b, nil, 0o600))
		}},
		{name: "folder removed", root: "lib", want: []string{"c", "a"}, at: os.RemoveAll},
		{name: "library is a file", root: "lib/a/a.flac", err: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			lib := filepath.Join(dir, "lib")
			writeTree(t, lib, "a/a.flac", "b/b.flac", "c/c.flac")
			setAges(t, lib, map[string]int{"a": 2, "b": 0, "c": 1})
			got, incomplete, err := newRoot(t, KindServerFolder, filepath.Join(dir, tc.root), "", Options{}).NewestFolders(t.Context(), 4, func(name string) bool {
				if name == "a.flac" {
					if err := tc.at(filepath.Join(lib, "b")); err != nil {
						t.Error(err)
					}
				}
				return isFLAC(name)
			})
			if !errors.Is(err, tc.err) || incomplete || !equal(relsOf(got), tc.want) {
				t.Errorf("NewestFolders = %v, %v, %v; want %v, %v", relsOf(got), incomplete, err, tc.want, tc.err)
			}
		})
	}
}

// fakeDir gives its entries, then err.
type fakeDir struct {
	fs.ReadDirFile
	entries []fs.DirEntry
	err     error
}

func (d *fakeDir) ReadDir(int) ([]fs.DirEntry, error) {
	if len(d.entries) == 0 {
		return nil, d.err
	}
	des := d.entries[:1]
	d.entries = d.entries[1:]
	return des, nil
}

// fakeEntry is a directory entry that must not be looked up.
type fakeEntry struct {
	t    *testing.T
	name string
	mode fs.FileMode
}

func (e fakeEntry) Name() string      { return e.name }
func (e fakeEntry) IsDir() bool       { return e.mode.IsDir() }
func (e fakeEntry) Type() fs.FileMode { return e.mode }
func (e fakeEntry) Info() (fs.FileInfo, error) {
	e.t.Errorf("Info() of %s", e.name)
	return nil, fs.ErrInvalid
}

// Verifies: FR-AUDIO-021 (regular files are never looked up, so a large
// library costs one listing per folder; a share error while listing or
// following a link is ErrUnavailable)
func TestNewestFoldersLookUpOnlyLinks(t *testing.T) {
	scan := func(end, statErr error) (albumFolder, []string, error) {
		dir := &fakeDir{err: end, entries: []fs.DirEntry{
			fakeEntry{t, "b", fs.ModeDir},
			fakeEntry{t, "1.flac", 0},
			fakeEntry{t, "cover.jpg", 0},
			fakeEntry{t, "link", fs.ModeSymlink},
			fakeEntry{t, "A", fs.ModeDir},
		}}
		var looked []string
		w := albumWalk{isMember: isFLAC, maxFolders: 10}
		f, err := w.scan(t.Context(), "x", dir, func(rel string) (fs.FileInfo, error) {
			looked = append(looked, rel)
			return nil, statErr
		})
		return f, looked, err
	}
	f, looked, err := scan(io.EOF, fs.ErrNotExist)
	if err != nil || !f.album || !equal(f.sub, []string{"x/A", "x/b"}) || !equal(looked, []string{"x/link"}) {
		t.Errorf("scan = %+v, looked up %v, %v; want an album with x/A and x/b, only x/link looked up", f, looked, err)
	}
	if _, _, err := scan(syscall.EIO, fs.ErrNotExist); !errors.Is(err, ErrUnavailable) {
		t.Errorf("listing fails: %v, want ErrUnavailable", err)
	}
	if _, _, err := scan(io.EOF, syscall.ESTALE); !errors.Is(err, ErrUnavailable) {
		t.Errorf("link fails: %v, want ErrUnavailable", err)
	}
}
