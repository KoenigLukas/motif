//go:build linux

package library

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fixtures: headers the probe and the image check accept.
func flacFile() []byte { return append(probeFLACInfo(44100, 2, 16), make([]byte, 100)...) }

func pngFile(extra int) []byte {
	return append(append([]byte(nil), pngMagic...), make([]byte, extra)...)
}

func jpegFile(extra int) []byte {
	return append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, extra)...)
}

func writerRoot(t *testing.T) (*Root, string) {
	t.Helper()
	dir := t.TempDir()
	return newRoot(t, KindServerFolder, dir, "", Options{Timeout: time.Minute}), dir
}

// upload stores data as name in folderRel and returns the outcome.
func upload(t *testing.T, r *Root, folderRel, name string, data []byte, o UploadOptions) (Uploaded, error) {
	t.Helper()
	u, err := r.BeginUpload(t.Context(), folderRel, name, o)
	if err != nil {
		return Uploaded{}, err
	}
	defer u.Abort()
	if _, err := io.Copy(u, bytes.NewReader(data)); err != nil {
		return Uploaded{}, err
	}
	return u.Commit(t.Context())
}

// leftovers lists every entry below dir, slash-separated.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Verifies: FR-AUDIO-013 (a file or folder whose name is no UTF-8 is listed
// with a name that JSON and the database take, and its ID still finds it)
func TestListNamesOfOldComputers(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "J\xfcrgen/", "J\xfcrgen/Gr\xfc\xdfe \x96 ü.flac")
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	for folder, want := range map[string]string{"": "folder:Jürgen", "J\xfcrgen": "file:Grüße \ufffd ü.flac"} {
		got, err := r.List(t.Context(), folder)
		if err != nil || !equal(names(got), []string{want}) {
			t.Fatalf("List(%q) = %v, %v, want %s", folder, names(got), err, want)
		}
		if rel, err := DecodeItemID(got[0].ItemID); err != nil || rel != got[0].Rel {
			t.Errorf("the ID of %s = %q, %v, want %q", want, rel, err, got[0].Rel)
		}
	}
}

// Verifies: FR-AUDIO-018, NFR-SEC-001 (a name is one safe path segment)
func TestValidateName(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{"song.flac", true},
		{"Song – 01 ünï.flac", true},
		{"a b", true},
		{strings.Repeat("a", 255), true},
		{"", false},
		{".", false},
		{"..", false},
		{".hidden", false},
		{".motif-upload-1.part", false},
		{"a/b", false},
		{"/a", false},
		{`a\b`, false},
		{"../a", false},
		{"a\x00b", false},
		{"a\nb", false},
		{"a\tb", false},
		{"a\x7fb", false},
		{"a\u0085b", false},
		{"bad\xffutf8", false},
		{strings.Repeat("a", 256), false},
	} {
		err := ValidateName(tc.name)
		if tc.ok != (err == nil) || (!tc.ok && !errors.Is(err, ErrInvalidName)) {
			t.Errorf("ValidateName(%q) = %v, ok want %v", tc.name, err, tc.ok)
		}
	}
	// The relative path keeps the 960-byte limit of ADR 0180.
	folder := strings.Repeat(strings.Repeat("f", 199)+"/", 3) + strings.Repeat("g", 200)
	if _, err := ChildRel(folder, strings.Repeat("a", 160)); !errors.Is(err, ErrInvalidName) {
		t.Errorf("ChildRel over 960 bytes = %v, want ErrInvalidName", err)
	}
	if rel, err := ChildRel(folder, strings.Repeat("a", 159)); err != nil || len(rel) != 960 {
		t.Errorf("ChildRel at 960 bytes = %q, %v", rel, err)
	}
	if _, err := ChildRel("../x", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ChildRel bad folder = %v, want ErrNotFound", err)
	}
}

// Verifies: FR-AUDIO-018, FR-AUDIO-021 (stored without overwriting, judged by content)
func TestUploadCommit(t *testing.T) {
	r, dir := writerRoot(t)
	writeTree(t, dir, "Album/")

	got, err := upload(t, r, "Album", "song.bin", flacFile(), UploadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != ClassAudio || got.Size != int64(len(flacFile())) || got.Entry.Rel != "Album/song.bin" || got.Entry.Type != EntryFile {
		t.Errorf("Uploaded = %+v", got)
	}
	if id, _ := EncodeItemID("Album/song.bin"); got.Entry.ItemID != id {
		t.Errorf("ItemID = %q, want %q", got.Entry.ItemID, id)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Album", "song.bin")); !bytes.Equal(b, flacFile()) {
		t.Error("stored content differs")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "Album", "song.bin")); fi.Mode().Perm() != fileMode {
		t.Errorf("file mode = %v, want %v", fi.Mode().Perm(), fs.FileMode(fileMode))
	}

	img, err := upload(t, r, "", "x.dat", jpegFile(10), UploadOptions{})
	if err != nil || img.Class != ClassImage {
		t.Errorf("jpeg upload = %+v, %v", img, err)
	}
	if _, err := upload(t, r, "", "x.png", pngFile(10), UploadOptions{}); err != nil {
		t.Errorf("png upload: %v", err)
	}
	if want := []string{"Album", "Album/song.bin", "x.dat", "x.png"}; !equal(leftovers(t, dir), want) {
		t.Errorf("tree = %v, want %v (no temporary file)", leftovers(t, dir), want)
	}
}

// Verifies: FR-AUDIO-018 (an existing entry is never overwritten)
func TestUploadNeverOverwrites(t *testing.T) {
	r, dir := writerRoot(t)
	writeTree(t, dir, "a.flac", "d/")
	for _, name := range []string{"a.flac", "d"} {
		if _, err := r.BeginUpload(t.Context(), "", name, UploadOptions{}); !errors.Is(err, ErrNameTaken) {
			t.Errorf("BeginUpload(%q) = %v, want ErrNameTaken", name, err)
		}
	}

	// The name appears while the body streams: the commit refuses and the
	// other file stays.
	u, err := r.BeginUpload(t.Context(), "", "b.flac", UploadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Abort()
	if _, err := u.Write(flacFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.flac"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Commit(t.Context()); !errors.Is(err, ErrNameTaken) {
		t.Errorf("Commit = %v, want ErrNameTaken", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.flac")); string(b) != "other" {
		t.Errorf("existing file now %q", b)
	}
	if want := []string{"a.flac", "b.flac", "d"}; !equal(leftovers(t, dir), want) {
		t.Errorf("tree = %v, want %v", leftovers(t, dir), want)
	}

	// A dangling symlink at the final name is taken too and is not written through.
	outside := filepath.Join(t.TempDir(), "target")
	symlink(t, outside, filepath.Join(dir, "c.flac"))
	if _, err := upload(t, r, "", "c.flac", flacFile(), UploadOptions{}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("upload onto a symlink = %v, want ErrNameTaken", err)
	}
	if _, err := os.Lstat(outside); err == nil {
		t.Error("a file was created through the symlink")
	}
}

// Verifies: FR-AUDIO-018 (a refused or interrupted upload leaves nothing)
func TestUploadAbortAndRefusals(t *testing.T) {
	r, dir := writerRoot(t)

	u, err := r.BeginUpload(t.Context(), "", "a.flac", UploadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Write(flacFile()); err != nil {
		t.Fatal(err)
	}
	if u.Written() != int64(len(flacFile())) {
		t.Errorf("Written = %d", u.Written())
	}
	if got := leftovers(t, dir); len(got) != 1 || !isTempName(got[0]) {
		t.Errorf("during the upload: %v, want one temporary file", got)
	}
	if es, _ := r.List(t.Context(), ""); len(es) != 0 {
		t.Errorf("the listing shows the temporary file: %v", names(es))
	}
	u.Abort()
	u.Abort()
	if got := leftovers(t, dir); len(got) != 0 {
		t.Errorf("after Abort: %v", got)
	}
	if _, err := u.Write([]byte("x")); err == nil {
		t.Error("Write after Abort succeeded")
	}

	// Content that is neither profile audio nor an image.
	for name, data := range map[string][]byte{
		"text.flac":      []byte("not audio at all"),
		"empty.flac":     nil,
		"ogg.flac":       probeCat([]byte("OggS"), make([]byte, 5)),
		"bigimage.png":   pngFile(MaxImageBytes),
		"truncated.flac": []byte("fLaC"),
	} {
		if _, err := upload(t, r, "", name, data, UploadOptions{}); !errors.Is(err, ErrUnsupportedContent) {
			t.Errorf("upload %s = %v, want ErrUnsupportedContent", name, err)
		}
	}
	if got := leftovers(t, dir); len(got) != 0 {
		t.Errorf("after refused uploads: %v", got)
	}

	// The byte cap: a streamed body over the maximum, and a declared size.
	limit := int64(len(flacFile()))
	if _, err := upload(t, r, "", "ok.flac", flacFile(), UploadOptions{MaxBytes: limit}); err != nil {
		t.Errorf("upload at the cap: %v", err)
	}
	if _, err := upload(t, r, "", "big.flac", append(flacFile(), 0), UploadOptions{MaxBytes: limit}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("upload over the cap = %v, want ErrTooLarge", err)
	}
	if _, err := r.BeginUpload(t.Context(), "", "decl.flac", UploadOptions{MaxBytes: limit, Size: limit + 1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("declared size over the cap = %v, want ErrTooLarge", err)
	}
	if want := []string{"ok.flac"}; !equal(leftovers(t, dir), want) {
		t.Errorf("tree = %v, want %v", leftovers(t, dir), want)
	}

	// A failed write stays failed.
	u, err = r.BeginUpload(t.Context(), "", "x.flac", UploadOptions{MaxBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Abort()
	_, _ = u.Write([]byte("12345"))
	if _, err := u.Write([]byte("1")); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Write after the cap = %v, want ErrTooLarge", err)
	}
	if _, err := u.Commit(t.Context()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Commit after a failed write = %v, want ErrTooLarge", err)
	}
	if want := []string{"ok.flac"}; !equal(leftovers(t, dir), want) {
		t.Errorf("tree = %v, want %v", leftovers(t, dir), want)
	}
}

// Verifies: NFR-SEC-001, FR-AUDIO-013 (writes cannot leave the library root)
func TestWritesConfined(t *testing.T) {
	r, dir := writerRoot(t)
	outside := t.TempDir()
	symlink(t, outside, filepath.Join(dir, "link"))
	symlink(t, "../"+filepath.Base(outside), filepath.Join(dir, "rellink"))
	writeTree(t, dir, "real/")
	symlink(t, outside, filepath.Join(dir, "real", "inner"))

	for _, folder := range []string{"link", "rellink", "real/inner", "link/sub"} {
		if _, err := r.BeginUpload(t.Context(), folder, "a.flac", UploadOptions{}); err == nil {
			t.Errorf("BeginUpload into %s succeeded", folder)
		}
		if _, err := r.MakeFolder(t.Context(), folder, "d"); err == nil {
			t.Errorf("MakeFolder in %s succeeded", folder)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "victim.flac"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"link/victim.flac", "real/inner/victim.flac"} {
		if err := r.RemoveFile(t.Context(), rel); err == nil {
			t.Errorf("RemoveFile(%s) succeeded", rel)
		}
	}
	if got := leftovers(t, outside); !equal(got, []string{"victim.flac"}) {
		t.Errorf("outside the root: %v, want only the victim", got)
	}
	// Removing the symlink itself is allowed and leaves the target alone.
	if err := r.RemoveFile(t.Context(), "link"); err != nil {
		t.Errorf("RemoveFile(symlink): %v", err)
	}
	if got := leftovers(t, outside); !equal(got, []string{"victim.flac"}) {
		t.Errorf("outside the root after removing the link: %v", got)
	}
	// Names that try to climb out.
	for _, name := range []string{"..", "../x", "a/b", `a\b`} {
		if _, err := r.MakeFolder(t.Context(), "", name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("MakeFolder(%q) = %v, want ErrInvalidName", name, err)
		}
	}
	if err := r.RemoveFile(t.Context(), "../x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveFile(../x) = %v, want ErrNotFound", err)
	}
}

// Verifies: FR-AUDIO-019 (create a folder, remove a file, remove an empty folder)
func TestFolderOperations(t *testing.T) {
	r, dir := writerRoot(t)
	f, err := r.MakeFolder(t.Context(), "", "Album")
	if err != nil || f.Rel != "Album" || f.Type != EntryFolder {
		t.Fatalf("MakeFolder = %+v, %v", f, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "Album")); fi.Mode().Perm() != dirMode {
		t.Errorf("folder mode = %v", fi.Mode().Perm())
	}
	if _, err := r.MakeFolder(t.Context(), "", "Album"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("MakeFolder again = %v, want ErrNameTaken", err)
	}
	if _, err := r.MakeFolder(t.Context(), "Album", "Disc 1"); err != nil {
		t.Errorf("nested MakeFolder: %v", err)
	}
	if _, err := r.MakeFolder(t.Context(), "Nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MakeFolder in a missing parent = %v, want ErrNotFound", err)
	}
	writeTree(t, dir, "f.flac")
	if _, err := r.MakeFolder(t.Context(), "f.flac", "x"); !errors.Is(err, ErrNotFolder) {
		t.Errorf("MakeFolder under a file = %v, want ErrNotFolder", err)
	}

	writeTree(t, dir, "Album/Disc 1/t.flac")
	if err := r.RemoveFolder(t.Context(), "Album"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("RemoveFolder non-empty = %v, want ErrNotEmpty", err)
	}
	if err := r.RemoveFolder(t.Context(), "f.flac"); !errors.Is(err, ErrNotFolder) {
		t.Errorf("RemoveFolder of a file = %v, want ErrNotFolder", err)
	}
	if err := r.RemoveFile(t.Context(), "Album"); !errors.Is(err, ErrNotFile) {
		t.Errorf("RemoveFile of a folder = %v, want ErrNotFile", err)
	}
	for _, rel := range []string{"", "missing.flac", "Album/../f.flac"} {
		if err := r.RemoveFile(t.Context(), rel); !errors.Is(err, ErrNotFound) {
			t.Errorf("RemoveFile(%q) = %v, want ErrNotFound", rel, err)
		}
		if err := r.RemoveFolder(t.Context(), rel); !errors.Is(err, ErrNotFound) {
			t.Errorf("RemoveFolder(%q) = %v, want ErrNotFound", rel, err)
		}
	}
	if err := r.RemoveFile(t.Context(), "Album/Disc 1/t.flac"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Album/Disc 1", "Album"} {
		if err := r.RemoveFolder(t.Context(), rel); err != nil {
			t.Errorf("RemoveFolder(%s): %v", rel, err)
		}
	}
	if err := r.RemoveFile(t.Context(), "f.flac"); err != nil {
		t.Error(err)
	}
	if got := leftovers(t, dir); len(got) != 0 {
		t.Errorf("tree = %v, want empty", got)
	}
}

// Verifies: FR-AUDIO-021, D-176 (folder image: name, magic bytes, size)
func TestFindFolderImage(t *testing.T) {
	r, dir := writerRoot(t)
	put := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	find := func(folder string) (FolderImage, bool) {
		t.Helper()
		img, ok, err := r.FindFolderImage(t.Context(), folder)
		if err != nil {
			t.Fatal(err)
		}
		return img, ok
	}

	if _, ok := find(""); ok {
		t.Error("image found in an empty folder")
	}
	for _, tc := range []struct {
		file string
		data []byte
		typ  string
	}{
		{"a/cover.jpg", jpegFile(5), MediaJPEG},
		{"b/Cover.JPG", jpegFile(5), MediaJPEG},
		{"c/FOLDER.png", pngFile(5), MediaPNG},
		{"d/front.jpeg", jpegFile(5), MediaJPEG},
		{"e/Front.PNG", pngFile(5), MediaPNG},
		{"f/cover.png", jpegFile(5), MediaJPEG}, // the content decides, not the extension
		{"g/cover.jpg", pngFile(5), MediaPNG},
	} {
		put(tc.file, tc.data)
		img, ok := find(filepath.ToSlash(filepath.Dir(tc.file)))
		if !ok || img.MediaType != tc.typ || img.Entry.Rel != tc.file || img.Size != int64(len(tc.data)) {
			t.Errorf("%s: %+v, %v", tc.file, img, ok)
		}
		if id, _ := EncodeItemID(tc.file); img.Entry.ItemID != id {
			t.Errorf("%s: ItemID %q", tc.file, img.Entry.ItemID)
		}
	}
	// Not an image: wrong names, wrong magic bytes, an oversize file, a folder.
	put("h/cover.jpg", []byte("<html>not an image</html>"))
	put("h/cover2.jpg", jpegFile(5))
	put("h/artwork.png", pngFile(5))
	put("h/cover.gif", pngFile(5))
	put("h/cover.jpg.bak", jpegFile(5))
	put("h/.cover.jpg", jpegFile(5))
	put("h/folder.jpg", append([]byte{0xFF, 0xD8}, 1)) // two magic bytes only
	if err := os.MkdirAll(filepath.Join(dir, "h", "front.png"), 0o750); err != nil {
		t.Fatal(err)
	}
	if img, ok := find("h"); ok {
		t.Errorf("h: found %+v", img)
	}
	put("i/cover.jpg", jpegFile(MaxImageBytes)) // over 10 MiB
	put("i/folder.png", pngFile(MaxImageBytes-len(pngMagic)))
	if img, ok := find("i"); !ok || img.Entry.Name != "folder.png" || img.Size != MaxImageBytes {
		t.Errorf("i: %+v, %v (the oversize cover is skipped, the one at 10 MiB is served)", img, ok)
	}
	// A candidate that fails the check is skipped for the next in order.
	put("j/cover.jpg", []byte("nope"))
	put("j/front.png", pngFile(1))
	put("j/folder.jpg", jpegFile(1))
	if img, ok := find("j"); !ok || img.Entry.Name != "folder.jpg" {
		t.Errorf("j: %+v, %v", img, ok)
	}
	put("k/front.png", pngFile(1))
	put("k/folder.png", pngFile(1))
	put("k/cover.png", pngFile(1))
	if img, _ := find("k"); img.Entry.Name != "cover.png" {
		t.Errorf("k: %+v, want cover first", img)
	}
	// A preferred candidate that cannot be opened (gone since the listing)
	// says so, with and without another image (ADR 0158).
	osRoot, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer osRoot.Close()
	gone := Entry{Name: "cover.jpg", Rel: "gone/cover.jpg", Type: EntryFile}
	other := Entry{Name: "folder.jpg", Rel: "j/folder.jpg", Type: EntryFile}
	if img, ok := pickFolderImage(osRoot, []Entry{gone}); ok || !img.Unread {
		t.Errorf("gone alone: %+v, %v; want none, unread", img, ok)
	}
	if img, ok := pickFolderImage(osRoot, []Entry{gone, other}); !ok || !img.Unread || img.Entry.Rel != other.Rel {
		t.Errorf("gone before folder.jpg: %+v, %v; want folder.jpg, unread", img, ok)
	}
	if img, _ := find("j"); img.Unread {
		t.Errorf("j: content that is no image is not unread: %+v", img)
	}
	// A symlink out of the root is not followed.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "cover.jpg"), jpegFile(5), 0o600); err != nil {
		t.Fatal(err)
	}
	put("l/x", nil)
	symlink(t, filepath.Join(outside, "cover.jpg"), filepath.Join(dir, "l", "cover.jpg"))
	if img, ok := find("l"); ok {
		t.Errorf("l: followed a symlink out of the root: %+v", img)
	}
	if _, _, err := r.FindFolderImage(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing folder = %v, want ErrNotFound", err)
	}
	if _, _, err := r.FindFolderImage(t.Context(), "../x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad folder = %v, want ErrNotFound", err)
	}
}

// Verifies: FR-AUDIO-018 (a real write refused by the file system)
func TestWriteRefusedByFileSystem(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	r, dir := writerRoot(t)
	writeTree(t, dir, "ro/")
	if err := os.Chmod(filepath.Join(dir, "ro"), 0o500); err != nil { //nolint:gosec // a test of permissions
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "ro"), 0o700) }) //nolint:gosec // a test of permissions
	if _, err := r.BeginUpload(t.Context(), "ro", "a.flac", UploadOptions{}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("BeginUpload = %v, want ErrReadOnly", err)
	}
	if _, err := r.MakeFolder(t.Context(), "ro", "d"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("MakeFolder = %v, want ErrReadOnly", err)
	}
}

// Verifies: NFR-SEC-001, FR-AUDIO-013 (a hidden entry, such as an upload's
// temporary file, is out of reach of every primitive, as listings hide it)
func TestHiddenRelRefused(t *testing.T) {
	r, dir := writerRoot(t)
	writeTree(t, dir, ".hidden/", ".hidden/a.flac", ".hidden/empty/")
	tmp := ".motif-upload-0011223344556677.part"
	if err := os.WriteFile(filepath.Join(dir, tmp), flacFile(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{tmp, ".hidden/a.flac"} {
		if f, err := r.OpenFile(t.Context(), rel); !errors.Is(err, ErrNotFound) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("OpenFile(%q) = %v, want ErrNotFound", rel, err)
		}
		if err := r.RemoveFile(t.Context(), rel); !errors.Is(err, ErrNotFound) {
			t.Errorf("RemoveFile(%q) = %v, want ErrNotFound", rel, err)
		}
		ps, err := r.ProbeFiles(t.Context(), []string{rel})
		if err != nil || len(ps) != 1 || !errors.Is(ps[0].Err, ErrNotFound) {
			t.Errorf("ProbeFiles(%q) = %+v, %v; want ErrNotFound for the item", rel, ps, err)
		}
	}
	if _, err := r.List(t.Context(), ".hidden"); !errors.Is(err, ErrNotFound) {
		t.Errorf("List(.hidden) = %v, want ErrNotFound", err)
	}
	if _, err := r.ListFolderFiles(t.Context(), ".hidden"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ListFolderFiles(.hidden) = %v, want ErrNotFound", err)
	}
	if err := r.RemoveFolder(t.Context(), ".hidden/empty"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveFolder(.hidden/empty) = %v, want ErrNotFound", err)
	}
	if _, err := r.MakeFolder(t.Context(), ".hidden", "d"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MakeFolder in .hidden = %v, want ErrNotFound", err)
	}
	if u, err := r.BeginUpload(t.Context(), ".hidden", "b.flac", UploadOptions{}); !errors.Is(err, ErrNotFound) {
		if u != nil {
			u.Abort()
		}
		t.Errorf("BeginUpload into .hidden = %v, want ErrNotFound", err)
	}
	want := []string{".hidden", ".hidden/a.flac", ".hidden/empty", tmp}
	if got := leftovers(t, dir); !equal(got, want) {
		t.Errorf("after the refusals: %v, want %v untouched", got, want)
	}
}

// Verifies: FR-AUDIO-018 (a refused or interrupted upload leaves nothing:
// a commit step that was given up but links the file once the share answers
// removes the stored file again, so it never appears in the library)
func TestAbandonedCommitLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	const timeout = 200 * time.Millisecond
	r := newRoot(t, KindServerFolder, dir, "", Options{Timeout: timeout})
	u, err := r.BeginUpload(t.Context(), "", "late.flac", UploadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Write(flacFile()); err != nil {
		t.Fatal(err)
	}
	release, entered := make(chan struct{}), make(chan struct{})
	commitStepHook = func() { close(entered); <-release }
	released := false
	unblock := func() {
		if !released {
			released = true
			close(release)
		}
	}
	t.Cleanup(func() { unblock(); commitStepHook = nil })

	if _, err := u.Commit(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Commit = %v, want ErrUnavailable", err)
	}
	u.Abort()
	<-entered
	unblock() // the step now classifies, links and removes the temporary file
	deadline := time.Now().Add(10 * time.Second)
	for len(leftovers(t, dir)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the abandoned upload left %v, want nothing", leftovers(t, dir))
		}
		time.Sleep(10 * time.Millisecond)
	}
}
