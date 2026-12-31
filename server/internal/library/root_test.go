//go:build linux

package library

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/moby/sys/mountinfo"
)

const nasSource = "nas.local:/music"

// writeTree creates files (with content = their name) and folders (names
// ending in "/") below dir.
func writeTree(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if strings.HasSuffix(n, "/") {
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func newRoot(t *testing.T, kind Kind, dir, source string, opts Options) *Root {
	t.Helper()
	r, err := New(kind, dir, source, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func names(es []Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = string(e.Type) + ":" + e.Name
	}
	return out
}

func equal(a, b []string) bool { return strings.Join(a, "|") == strings.Join(b, "|") }

// Verifies: FR-AUDIO-020 (the order a folder is displayed in: case-insensitive,
// original name as tie-break, direct entries only)
func TestListOrderAndNoRecursion(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "b.flac", "A.flac", "a.flac", "Zed/", "music/", "music/nested.flac", "c.wav")
	r := newRoot(t, KindServerFolder, dir, "", Options{})

	got, err := r.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"file:A.flac", "file:a.flac", "file:b.flac", "file:c.wav", "folder:music", "folder:Zed"}
	if !equal(names(got), want) {
		t.Errorf("List(root) = %v, want %v", names(got), want)
	}
	for _, e := range got {
		rel, err := DecodeItemID(e.ItemID)
		if err != nil || rel != e.Rel || rel != e.Name {
			t.Errorf("entry %+v: DecodeItemID = %q, %v", e, rel, err)
		}
	}

	files, err := r.ListFolderFiles(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"file:A.flac", "file:a.flac", "file:b.flac", "file:c.wav"}; !equal(names(files), want) {
		t.Errorf("ListFolderFiles(root) = %v, want %v (no nested file)", names(files), want)
	}

	sub, err := r.List(t.Context(), "music")
	if err != nil {
		t.Fatal(err)
	}
	if len(sub) != 1 || sub[0].Rel != "music/nested.flac" {
		t.Errorf("List(music) = %+v, want only music/nested.flac", sub)
	}
}

// Verifies: FR-AUDIO-013 "Root escape" (a symlink or traversal outside the
// root is refused without reading the escaped file; one inside is followed),
// FR-AUDIO-014 (the walk of a folder with its subfolders and its limit)
func TestConfinement(t *testing.T) {
	outside := t.TempDir()
	writeTree(t, outside, "secret.flac", "secretdir/x.flac")
	dir := t.TempDir()
	writeTree(t, dir, "real/inner.flac", "top.flac")
	symlink(t, filepath.Join(outside, "secret.flac"), filepath.Join(dir, "escape.flac"))
	symlink(t, "../"+filepath.Base(outside)+"/secret.flac", filepath.Join(dir, "relescape.flac"))
	symlink(t, filepath.Join(outside, "secretdir"), filepath.Join(dir, "escapedir"))
	symlink(t, "real/inner.flac", filepath.Join(dir, "alias.flac"))
	symlink(t, "real", filepath.Join(dir, "aliasdir"))
	symlink(t, "missing.flac", filepath.Join(dir, "broken.flac"))
	r := newRoot(t, KindServerFolder, dir, "", Options{})

	got, err := r.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"file:alias.flac", "folder:aliasdir", "folder:real", "file:top.flac"}
	if !equal(names(got), want) {
		t.Errorf("List(root) = %v, want %v (escaping and broken links left out)", names(got), want)
	}

	t.Run("inside symlinks followed", func(t *testing.T) {
		f, err := r.OpenFile(t.Context(), "alias.flac")
		if err != nil {
			t.Fatalf("OpenFile(alias.flac) = %v", err)
		}
		b, _ := io.ReadAll(f)
		_ = f.Close()
		if string(b) != "real/inner.flac" {
			t.Errorf("alias.flac read %q", b)
		}
		files, err := r.ListFolderFiles(t.Context(), "aliasdir")
		if err != nil || len(files) != 1 || files[0].Rel != "aliasdir/inner.flac" {
			t.Errorf("ListFolderFiles(aliasdir) = %+v, %v", files, err)
		}
	})

	// The walk of a started folder or library root (D-224, D-251): escaping
	// links stay out, a folder reached twice (an alias, a loop) is walked
	// once, a link to a folder above the start is not followed, and the walk
	// says when it left files out.
	t.Run("walk", func(t *testing.T) {
		writeTree(t, dir, "real/deep/x.flac")
		symlink(t, "..", filepath.Join(dir, "real", "loop"))
		symlink(t, "../..", filepath.Join(dir, "real", "deep", "top"))
		byType := func(_ string, es []Entry) (files, folders []Entry) {
			for _, e := range es {
				if e.Type == EntryFile {
					files = append(files, e)
				} else {
					folders = append(folders, e)
				}
			}
			return files, folders
		}
		for _, tc := range []struct {
			start   string
			limit   int
			want    []string
			limited bool
			err     error
		}{
			{"", 10, []string{"alias.flac", "top.flac", "aliasdir/inner.flac", "aliasdir/deep/x.flac"}, false, nil},
			{"", 4, []string{"alias.flac", "top.flac", "aliasdir/inner.flac", "aliasdir/deep/x.flac"}, false, nil},
			{"", 3, []string{"alias.flac", "top.flac", "aliasdir/inner.flac"}, true, nil},
			{"real", 2, []string{"real/inner.flac", "real/deep/x.flac"}, false, nil},
			{"real", 1, []string{"real/inner.flac"}, true, nil},
			{"real/deep", 10, []string{"real/deep/x.flac"}, false, nil},
			// A start folder that is a link: the folders above its target.
			{"aliasdir", 10, []string{"aliasdir/inner.flac", "aliasdir/deep/x.flac"}, false, nil},
			{"real/loop", 2, []string{"real/loop/alias.flac", "real/loop/top.flac"}, true, nil},
			{"top.flac", 10, nil, false, ErrNotFolder},
			{"escapedir", 10, nil, false, ErrNotFound},
			{"../" + filepath.Base(outside), 10, nil, false, ErrNotFound},
		} {
			got, limited, err := r.WalkFiles(t.Context(), tc.start, tc.limit, byType)
			rels := make([]string, len(got))
			for i, e := range got {
				rels[i] = e.Rel
			}
			if !errors.Is(err, tc.err) || !equal(rels, tc.want) || limited != tc.limited {
				t.Errorf("WalkFiles(%q, limit %d) = %v, %v, %v; want %v, %v, %v", tc.start, tc.limit, rels, limited, err, tc.want, tc.limited, tc.err)
			}
		}
	})

	for _, tc := range []struct {
		name string
		rel  string
		list bool
	}{
		{"absolute symlink to a file", "escape.flac", false},
		{"relative symlink to a file", "relescape.flac", false},
		{"symlink to a folder", "escapedir", true},
		{"file through an escaping folder", "escapedir/x.flac", false},
		{"traversal", "../" + filepath.Base(outside) + "/secret.flac", false},
		{"inner traversal", "real/../../" + filepath.Base(outside) + "/secret.flac", false},
		{"absolute", filepath.ToSlash(filepath.Join(outside, "secret.flac")), false},
		{"empty segment", "real//inner.flac", false},
		{"broken symlink", "broken.flac", false},
		{"missing", "nothing.flac", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := r.OpenFile(t.Context(), tc.rel)
			if f != nil {
				_ = f.Close()
			}
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("OpenFile(%q) = %v, want ErrNotFound", tc.rel, err)
			}
			if tc.list {
				if es, err := r.List(t.Context(), tc.rel); !errors.Is(err, ErrNotFound) {
					t.Errorf("List(%q) = %v, %v; want ErrNotFound", tc.rel, names(es), err)
				}
			}
		})
	}
}

// Verifies: FR-AUDIO-012 (a server_folder root must be a readable directory)
func TestServerFolderCheck(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "lib/a.flac", "file.flac")
	for _, tc := range []struct {
		name string
		path string
		want bool
	}{
		{"readable directory", filepath.Join(dir, "lib"), true},
		{"missing", filepath.Join(dir, "gone"), false},
		{"a file", filepath.Join(dir, "file.flac"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoot(t, KindServerFolder, tc.path, "", Options{})
			a, err := r.Check(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if a.Available != tc.want {
				t.Errorf("Check = %+v, want available %v", a, tc.want)
			}
			if !tc.want && a.Reason == "" {
				t.Error("unavailable without a reason")
			}
			if !tc.want {
				if _, err := r.List(t.Context(), ""); !errors.Is(err, ErrUnavailable) {
					t.Errorf("List = %v, want ErrUnavailable", err)
				}
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every directory")
		}
		p := filepath.Join(dir, "locked")
		writeTree(t, dir, "locked/a.flac")
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o700) }) //nolint:gosec // a test directory, restored so it can be removed
		a, err := newRoot(t, KindServerFolder, p, "", Options{}).Check(t.Context())
		if err != nil || a.Available {
			t.Errorf("Check(unreadable) = %+v, %v; want unavailable", a, err)
		}
	})
}

// Verifies: FR-AUDIO-015 "Unresponsive share" (a hung check returns
// unavailable within the bound and blocks nothing else)
func TestHungShareBounded(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	hung := func(string) ([]*mountinfo.Info, error) {
		<-release
		return nil, nil
	}
	const timeout = 50 * time.Millisecond
	r := newRoot(t, KindNASMount, dir, nasSource, Options{Timeout: timeout, Mounts: hung})

	ops := map[string]func() error{
		"Check": func() error {
			a, err := r.Check(t.Context())
			if err == nil && a.Available {
				return errors.New("available")
			}
			if err == nil {
				return ErrUnavailable
			}
			return err
		},
		"List": func() error { _, err := r.List(t.Context(), ""); return err },
		"OpenFile": func() error {
			f, err := r.OpenFile(t.Context(), "a.flac")
			if f != nil {
				_ = f.Close()
			}
			return err
		},
	}
	var wg sync.WaitGroup
	for name, op := range ops {
		wg.Go(func() {
			start := time.Now()
			err := op()
			if d := time.Since(start); d > timeout+2*time.Second {
				t.Errorf("%s took %s with a timeout of %s", name, d, timeout)
			}
			if !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s = %v, want ErrUnavailable", name, err)
			}
		})
	}
	wg.Wait()

	// An unrelated library answers while the hung calls are still blocked.
	other := newRoot(t, KindServerFolder, t.TempDir(), "", Options{Timeout: timeout})
	if a, err := other.Check(t.Context()); err != nil || !a.Available {
		t.Errorf("unrelated Check = %+v, %v", a, err)
	}
}

func TestNewRefuses(t *testing.T) {
	for _, tc := range []struct {
		name         string
		kind         Kind
		path, source string
	}{
		{"unknown kind", "usb", "/music", ""},
		{"relative path", KindServerFolder, "music", ""},
		{"nas without source", KindNASMount, "/mnt/music", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.kind, tc.path, tc.source, Options{}); !errors.Is(err, ErrInvalidRoot) {
				t.Errorf("New = %v, want ErrInvalidRoot", err)
			}
		})
	}
}

// Verifies: FR-AUDIO-014 (files before subfolders, in order), D-224 (the
// limit): the folders a walk reads ahead come in the order of the listing.
func TestWalkKeepsTheOrderOfFoldersReadAhead(t *testing.T) {
	dir := t.TempDir()
	var want []string
	for a := range 12 {
		for b := range 12 {
			rel := fmt.Sprintf("artist %02d/album %02d/song.flac", a, b)
			writeTree(t, dir, rel)
			want = append(want, rel)
		}
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	order := func(_ string, es []Entry) (files, folders []Entry) {
		for _, e := range es {
			if e.Type == EntryFile {
				files = append(files, e)
			} else {
				folders = append(folders, e)
			}
		}
		return files, folders
	}
	walk := func(limit int) {
		t.Helper()
		got, limited, err := r.WalkFiles(t.Context(), "", limit, order)
		if err != nil || limited != (limit < len(want)) {
			t.Fatalf("limit %d: limited = %v, %v", limit, limited, err)
		}
		rels := make([]string, len(got))
		for i, e := range got {
			rels[i] = e.Rel
		}
		if !equal(rels, want[:limit]) {
			t.Errorf("limit %d: %v", limit, rels)
		}
	}
	walk(len(want))
	walk(30)
	// The same while other calls hold every extra reader: the walk reads alone.
	g, err := enter(r.path)
	if err != nil {
		t.Fatal(err)
	}
	defer leave(r.path, g)
	got, free := r.takeReaders(ExtraReaders + 1)
	if got != ExtraReaders {
		t.Fatalf("took %d readers, want %d", got, ExtraReaders)
	}
	defer free(got)
	walk(len(want))
}

// Verifies: FR-AUDIO-013: a storage that fails on one entry hides that one, not
// its folder.
func TestLookLeavesOutWhatCannotBeLookedAt(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "a.flac", "b.flac")
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	failing := func(bad ...string) func(string) (fs.FileInfo, error) {
		return func(name string) (fs.FileInfo, error) {
			if slices.Contains(bad, name) {
				return nil, syscall.EIO
			}
			return os.Lstat(filepath.Join(dir, name))
		}
	}
	all := []string{"a.flac", "b.flac"}
	infos, err := r.look(all, failing("a.flac"))
	if err != nil || infos[0] != nil || infos[1] == nil {
		t.Errorf("one bad entry: infos = %v, err = %v", infos, err)
	}
	if _, err := r.look(all, failing(all...)); !errors.Is(err, syscall.EIO) {
		t.Errorf("only bad entries: err = %v, want EIO", err)
	}
	if infos, err := r.look([]string{"gone.flac"}, failing()); err != nil || infos[0] != nil {
		t.Errorf("an entry that is gone: infos = %v, err = %v", infos, err)
	}
}

// Verifies: FR-AUDIO-014 (the displayed order), FR-AUDIO-013 (a link that
// leaves the root), FR-AUDIO-021 (the folder image is no entry): a folder so
// large that several readers look at it lists as a small one does.
func TestListFolderOfManyEntries(t *testing.T) {
	dir := t.TempDir()
	var want []string
	for i := range 3 * looksPerReader {
		name := fmt.Sprintf("Song %03d.flac", i)
		if i%2 == 1 {
			name = strings.ToLower(name)
		}
		writeTree(t, dir, name)
		want = append(want, "file:"+name)
	}
	writeTree(t, dir, ".hidden.flac", "sub/x.flac")
	want = append(want, "folder:sub")
	symlink(t, t.TempDir(), filepath.Join(dir, "outside"))
	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), jpegFile(5), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	l, err := r.ListFolder(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(l.Entries); !equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
	if !l.HasImage || l.Image.Entry.Name != "cover.jpg" || l.Image.MediaType != MediaJPEG {
		t.Errorf("image = %+v, %v; want cover.jpg", l.Image, l.HasImage)
	}
	if e := l.Entries[0]; e.Size == 0 || e.ModifiedAt.IsZero() {
		t.Errorf("%s has no size or time: %+v", e.Name, e)
	}
}

// Verifies: FR-AUDIO-003 (each folder once, also behind links, and never fewer
// without a word)
func TestEachFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTree(t, dir, "Ada/Orbit/1.wav", "Bo/1.wav")
	symlink(t, "../Ada/Orbit", filepath.Join(dir, "Bo", "again"))
	symlink(t, "..", filepath.Join(dir, "Bo", "up"))
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	walk := func(limit int) (files []string, incomplete bool) {
		incomplete, err := r.EachFolder(t.Context(), limit, func(l Listing) {
			for _, e := range l.Entries {
				if e.Type == EntryFile {
					files = append(files, e.Rel)
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return files, incomplete
	}
	if files, incomplete := walk(100); !slices.Equal(files, []string{"Bo/1.wav", "Ada/Orbit/1.wav"}) || incomplete {
		t.Errorf("files = %v, incomplete %v", files, incomplete)
	}
	if files, incomplete := walk(2); len(files) != 0 || !incomplete {
		t.Errorf("with two folders: %v, incomplete %v", files, incomplete)
	}
}

// Verifies: FR-AUDIO-012 (a share that fails while a song is read is no song
// without details; another read error costs only what it hit)
func TestReadTaggedTellsOfAFailedShare(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "1.mp3"), []byte("song"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	read := func(behind, own error) error {
		_, err := readTagged(t.Context(), r, "1.mp3", func(_ *os.File, _ int64, p *tagPieces) (string, error) {
			p.err = behind
			return string(p.window), own
		})
		return err
	}
	for _, err := range []error{read(syscall.EIO, nil), read(nil, errors.Join(nil, syscall.ESTALE))} {
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("a failed share = %v, want ErrUnavailable", err)
		}
	}
	if err := read(syscall.EACCES, io.ErrUnexpectedEOF); err != nil {
		t.Errorf("another error = %v, want none", err)
	}
}
