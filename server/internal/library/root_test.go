//go:build linux

package library

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
