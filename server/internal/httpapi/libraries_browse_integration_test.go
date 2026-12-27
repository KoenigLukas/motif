//go:build integration

package httpapi

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

type folderJSON struct {
	LibraryID      string `json:"libraryId"`
	FolderID       *string
	ParentFolderID *string
	Entries        []struct {
		ItemID    string
		Name      string
		Type      string
		Supported *bool
		Title     *string
		Artist    *string
	}
}

func (f *speakerFixture) browse(libID, folder string, d device) folderJSON {
	f.t.Helper()
	path := "/libraries/" + libID + "/items"
	if folder != "" {
		path += "?folderId=" + folder
	}
	resp := f.get(path, d)
	checkAnswer(f.t, resp, 200, "")
	var out folderJSON
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f folderJSON) names() []string {
	var out []string
	for _, e := range f.Entries {
		out = append(out, e.Name)
	}
	return out
}

func itemIDOf(rel string) string { return base64.RawURLEncoding.EncodeToString([]byte(rel)) }

// minimalWAV is a 44.1 kHz 16-bit stereo PCM WAV header without samples.
func minimalWAV() []byte {
	le32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	le16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	fmtChunk := slices.Concat([]byte("fmt "), le32(16), le16(1), le16(2), le32(44100), le32(44100*4), le16(4), le16(16))
	return slices.Concat([]byte("RIFF"), le32(uint32(4+len(fmtChunk))), []byte("WAVE"), fmtChunk, []byte("data"), le32(0)) //nolint:gosec // test builder
}

// taggedFLAC is a supported FLAC (44.1 kHz stereo 16 bit STREAMINFO) with a
// VORBIS_COMMENT block naming its title and artist (ADR 0096).
func taggedFLAC(title, artist string) []byte {
	le32 := func(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) } //nolint:gosec // test builder
	si := make([]byte, 34)
	si[10], si[11], si[12], si[13] = 0x0A, 0xC4, 0x42, 0xF0
	t, a := "TITLE="+title, "ARTIST="+artist
	vc := slices.Concat(le32(4), []byte("test"), le32(2), le32(len(t)), []byte(t), le32(len(a)), []byte(a))
	n := len(vc)
	return slices.Concat([]byte("fLaC"), []byte{0, 0, 0, 34}, si, []byte{0x84, byte(n >> 16), byte(n >> 8), byte(n)}, vc, []byte{0xFF, 0xF8, 0, 0}) //nolint:gosec // test builder
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Verifies: FR-AUDIO-003 (browse one level at a time), FR-AUDIO-011
// (supported flag from the file's header), FR-AUDIO-013 (opaque IDs,
// confinement, no unpublished library for readers, administrator preview),
// FR-AUDIO-015 (unavailable root is 409), NFR-PERM-001 (denials), FR-APP-016
// (title and artist tags, ADR 0096)
func TestBrowseLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	room := d.room("Office")
	d.roomGrant(f.bertID, room, true)
	f.drain()

	dir := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(dir, "b.wav"), minimalWAV())
	write(t, filepath.Join(dir, "A.txt"), []byte("not audio"))
	write(t, filepath.Join(dir, "d.flac"), taggedFLAC("Dawn Song", "The Testers"))
	write(t, filepath.Join(dir, "sub", "deep", "c.wav"), minimalWAV())
	write(t, filepath.Join(dir, "sub", "notes.txt"), []byte("x"))
	write(t, filepath.Join(outside, "secret.wav"), minimalWAV())
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.wav"), filepath.Join(dir, "leak.wav")); err != nil {
		t.Fatal(err)
	}

	lib := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Music", "server_folder", dir), f.admin), 201)
	f.drain()
	base := "/libraries/" + lib.ID + "/items"

	// Administrator preview of an unpublished library; readers get 404
	// (never revealed), and so does a user with no grant at all
	// (use:library, D-176); no session is 401.
	root := f.browse(lib.ID, "", f.admin)
	checkAnswer(t, f.get(base, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.get(base, f.dora), 404, errcode.NotFound)
	checkAnswer(t, f.get(base, device{}), 401, errcode.Unauthenticated)

	// Root: direct entries only, folders first then case-insensitive name order (FR-AUDIO-020), escaping symlinks
	// left out, supported from the header.
	if got := root.names(); !slices.Equal(got, []string{"sub", "A.txt", "b.wav", "d.flac"}) {
		t.Fatalf("root entries = %v", got)
	}
	if root.FolderID != nil || root.ParentFolderID != nil || root.LibraryID != lib.ID {
		t.Errorf("root = %+v", root)
	}
	for _, e := range root.Entries {
		switch e.Name {
		case "A.txt":
			if e.Type != "file" || e.Supported == nil || *e.Supported {
				t.Errorf("A.txt = %+v", e)
			}
		case "b.wav":
			if e.Type != "file" || e.Supported == nil || !*e.Supported || e.ItemID != itemIDOf("b.wav") || e.Title != nil || e.Artist != nil {
				t.Errorf("b.wav = %+v", e)
			}
		case "d.flac":
			if e.Supported == nil || !*e.Supported || str(e.Title) != "Dawn Song" || str(e.Artist) != "The Testers" {
				t.Errorf("d.flac = %+v, title %q, artist %q", e, str(e.Title), str(e.Artist))
			}
		case "sub":
			if e.Type != "folder" || e.Supported != nil || e.ItemID != itemIDOf("sub") {
				t.Errorf("sub = %+v", e)
			}
		}
	}

	// One level down, and its parent link.
	sub := f.browse(lib.ID, itemIDOf("sub"), f.admin)
	if got := sub.names(); !slices.Equal(got, []string{"deep", "notes.txt"}) || sub.ParentFolderID != nil ||
		sub.FolderID == nil || *sub.FolderID != itemIDOf("sub") {
		t.Errorf("sub = %+v", sub)
	}
	deep := f.browse(lib.ID, itemIDOf("sub/deep"), f.admin)
	if got := deep.names(); !slices.Equal(got, []string{"c.wav"}) || deep.ParentFolderID == nil || *deep.ParentFolderID != itemIDOf("sub") {
		t.Errorf("deep = %+v", deep)
	}

	// Bad folders: escaping symlink, a file, a missing folder, undecodable
	// and non-relative IDs are all 404 not_found.
	for _, id := range []string{itemIDOf("escape"), itemIDOf("b.wav"), itemIDOf("nope"), "A", itemIDOf("../x"), itemIDOf("/etc")} {
		checkAnswer(t, f.get(base+"?folderId="+id, f.admin), 404, errcode.NotFound)
	}
	checkAnswer(t, f.get("/libraries/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/items", f.admin), 404, errcode.NotFound)

	// Published: the reader browses; no host path in any answer.
	decodeLibrary(t, f.send("POST", "/libraries/"+lib.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	f.drain()
	resp := f.get(base, f.bert)
	checkAnswer(t, resp, 200, "")
	if b, _ := json.Marshal(f.browse(lib.ID, "", f.bert)); strings.Contains(string(b), dir) {
		t.Errorf("answer names the root path: %s", b)
	}
	// Disabled: readers get 404, administrators still preview.
	d.exec(`UPDATE audio_libraries SET enabled = false WHERE id = $1`, lib.ID)
	checkAnswer(t, f.get(base, f.bert), 404, errcode.NotFound)
	f.browse(lib.ID, "", f.admin)
	d.exec(`UPDATE audio_libraries SET enabled = true WHERE id = $1`, lib.ID)

	// The root disappears: 409 library_unavailable for everyone, and the
	// stored availability follows (refresh on every browse).
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.get(base, f.bert), 409, errcode.LibraryUnavailable)
	checkAnswer(t, f.get(base, f.admin), 409, errcode.LibraryUnavailable)
	if n := f.count(`SELECT count(*) FROM audio_libraries WHERE availability = 'unavailable'`); n != 1 {
		t.Errorf("unavailable libraries = %d, want 1", n)
	}
}
