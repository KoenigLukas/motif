//go:build integration

package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// uploadFixture is a libraryManageFixture with a server-created library
// "Uploads" in a temporary data root: cara holds a Use grant on it, dora a
// Manage grant; bert (Use on a room) and erin have no Use on the
// unpublished library.
type uploadFixture struct {
	*libraryManageFixture
	lib  libraryJSON
	root string
	id   pgtype.UUID
	ev   change
}

func newUploadFixture(t *testing.T) *uploadFixture {
	t.Helper()
	m := newLibraryManageFixture(t)
	dataRootFixture(t, m.speakerFixture)
	lib := decodeLibrary(t, m.send("POST", "/libraries", `{"name":"Uploads","kind":"server_folder"}`, m.admin), 201)
	f := &uploadFixture{libraryManageFixture: m, lib: lib, root: *lib.RootPath, id: libraryID(t, lib.ID)}
	f.ev = change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, lib.ID)}
	f.rdb.libraryGrant(f.caraID, f.id, false)
	f.rdb.libraryGrant(f.doraID, f.id, true)
	f.drain()
	return f
}

func uploadHeaders(d device, contentType string) map[string]string {
	h := map[string]string{"Origin": testOrigin, "Cookie": access(d.access)}
	if contentType != "" {
		h["Content-Type"] = contentType
	}
	return h
}

func (f *uploadFixture) uploadURL(lib, folder, name string) string {
	u := f.srv.URL + "/api/v1/libraries/" + lib + "/files?name=" + url.QueryEscape(name)
	if folder != "" {
		u += "&folderId=" + folder
	}
	return u
}

// upload sends data as name into folder through the validating client.
func (f *uploadFixture) upload(folder, name string, data []byte, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.uploadURL(f.lib.ID, folder, name), string(data), uploadHeaders(d, "application/octet-stream"))
}

type uploadJSON struct {
	ItemID string `json:"itemId"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}

func decodeUpload(t *testing.T, resp *http.Response) uploadJSON {
	t.Helper()
	checkAnswer(t, resp, 201, "")
	var u uploadJSON
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		t.Fatal(err)
	}
	return u
}

// expectWrite checks that the write sent one library event to the audience:
// anna (administrator) and cara (grant holder), not bert or erin.
func (f *uploadFixture) expectWrite(what string) {
	f.t.Helper()
	expect(f.t, "anna after "+what, f.adminSub, f.ev)
	expect(f.t, "cara after "+what, f.caraSub, f.ev)
	expect(f.t, "bert after "+what, f.bertSub)
	expect(f.t, "erin after "+what, f.erinSub)
}

// expectNoEvent checks that a refusal published nothing.
func (f *uploadFixture) expectNoEvent(what string) {
	f.t.Helper()
	expect(f.t, "anna after "+what, f.adminSub)
	expect(f.t, "cara after "+what, f.caraSub)
}

// tree lists every entry below the library root, slash-separated.
func (f *uploadFixture) tree() []string {
	f.t.Helper()
	var out []string
	err := filepath.WalkDir(f.root, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != f.root {
			rel, _ := filepath.Rel(f.root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func pngBytes() []byte {
	return append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 32)...)
}

// Verifies: FR-AUDIO-018 (upload audio into a writable library; judged by
// content; duplicates are 409 name_taken; refused uploads leave nothing; a
// declared size over the maximum is 413 before reading; the raw body needs
// application/octet-stream and a Content-Length), FR-AUDIO-021 (an image
// named cover/folder/front is stored as the folder image, role cover; any
// other image is refused), FR-AUDIO-015 (a NAS library is read-only),
// FR-PERM-006 (Manage needed: Use only is 403, no Use 404), NFR-SEC-001
// (the stated exception to the JSON and 1 MiB rules), NFR-PERM-001
// (denials)
func TestUploadLibraryFileWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newUploadFixture(t)
	wav := minimalWAV()

	// Audio by a Manage grant holder, listed by browse.
	song := decodeUpload(t, f.upload("", "song.wav", wav, f.dora))
	if song.Role != "audio" || song.Name != "song.wav" || song.ItemID != itemIDOf("song.wav") {
		t.Errorf("audio upload = %+v", song)
	}
	f.expectWrite("audio upload")
	if got := f.browse(f.lib.ID, "", f.admin).names(); !slices.Equal(got, []string{"song.wav"}) {
		t.Errorf("browse after upload = %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "song.wav")); !bytes.Equal(b, wav) {
		t.Error("stored content differs")
	}

	// A folder image in a folder: role cover.
	checkAnswer(t, f.send("POST", "/libraries/"+f.lib.ID+"/folders", `{"parentFolderId":null,"name":"Album"}`, f.admin), 201, "")
	f.expectWrite("folder")
	cover := decodeUpload(t, f.upload(itemIDOf("Album"), "cover.png", pngBytes(), f.admin))
	if cover.Role != "cover" || cover.ItemID != itemIDOf("Album/cover.png") {
		t.Errorf("cover upload = %+v", cover)
	}
	f.expectWrite("cover upload")

	// Refusals keep nothing and publish nothing.
	before := f.tree()
	checkAnswer(t, f.upload("", "art.png", pngBytes(), f.admin), 400, errcode.ItemUnsupported)
	checkAnswer(t, f.upload("", "album.cue", []byte("FILE \"song.wav\" WAVE\n"), f.admin), 400, errcode.ItemUnsupported)
	checkAnswer(t, f.upload("", "notes.txt", []byte("hello"), f.admin), 400, errcode.ItemUnsupported)
	checkAnswer(t, f.upload("", "song.wav", append(wav, 0), f.admin), 409, errcode.NameTaken)
	checkFields(t, f.upload("", ".hidden.wav", wav, f.admin), []fieldJSON{{"name", ProblemInvalidFormat}})
	checkAnswer(t, f.upload(itemIDOf("Nope"), "a.wav", wav, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.upload(itemIDOf("song.wav"), "a.wav", wav, f.admin), 404, errcode.NotFound) // a file is no folder
	checkAnswer(t, f.upload(itemIDOf(".hidden"), "a.wav", wav, f.admin), 404, errcode.NotFound)

	// The body's own rules, sent without request validation.
	plain := newClient(t, f.srv, "")
	checkAnswer(t, do(t, plain, "POST", f.uploadURL(f.lib.ID, "", "empty.wav"), "", uploadHeaders(f.admin, "application/octet-stream")), 400, errcode.ItemUnsupported)
	checkAnswer(t, do(t, plain, "POST", f.uploadURL(f.lib.ID, "", "b.wav"), string(wav), uploadHeaders(f.admin, "application/json")), 400, errcode.InvalidContentType)
	checkAnswer(t, do(t, plain, "POST", f.uploadURL(f.lib.ID, "", "b.wav"), string(wav), uploadHeaders(f.admin, "")), 400, errcode.InvalidContentType)
	chunked, err := http.NewRequestWithContext(t.Context(), "POST", f.uploadURL(f.lib.ID, "", "b.wav"), io.MultiReader(bytes.NewReader(wav)))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range uploadHeaders(f.admin, "application/octet-stream") {
		chunked.Header.Set(k, v)
	}
	resp, err := plain.Do(chunked)
	if err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, resp, 400, errcode.InvalidRequest) // no Content-Length
	_ = resp.Body.Close()

	// Over the maximum: 413 from the declared length, before any byte is
	// read (the body never arrives).
	f.app.upload.MaxFileBytes = 1 << 20
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	big, err := http.NewRequestWithContext(t.Context(), "POST", f.uploadURL(f.lib.ID, "", "big.wav"), pr)
	if err != nil {
		t.Fatal(err)
	}
	big.ContentLength = 3 << 20
	for k, v := range uploadHeaders(f.admin, "application/octet-stream") {
		big.Header.Set(k, v)
	}
	resp, err = plain.Do(big)
	if err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, resp, 413, errcode.BodyTooLarge)
	_ = resp.Body.Close()
	f.app.upload.MaxFileBytes = 0
	if got := f.tree(); !slices.Equal(got, before) {
		t.Errorf("tree after refusals = %v, want %v", got, before)
	}
	f.expectNoEvent("refusals")

	// Denials: Use only is 403, no Use 404, no session 401.
	checkAnswer(t, f.upload("", "c.wav", wav, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.upload("", "c.wav", wav, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.upload("", "c.wav", wav, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.upload("", "c.wav", wav, device{}), 401, errcode.Unauthenticated)

	// A NAS library is never written to (FR-AUDIO-015), even by an
	// administrator and with a writable mount.
	nasRoot := t.TempDir()
	nas := f.rdb.id(`
		INSERT INTO audio_libraries (id, name, kind, root_path, expected_mount_source, enabled, published, availability, created_at, updated_at)
		VALUES (uuidv7(), 'Share', 'nas_mount', $1, '//nas/music', true, false, 'available', now(), now())
		RETURNING id`, nasRoot)
	nasID := store.UUIDOf(nas).String()
	checkAnswer(t, do(t, f.c, "POST", f.uploadURL(nasID, "", "n.wav"), string(wav), uploadHeaders(f.admin, "application/octet-stream")), 409, errcode.LibraryReadOnly)
	if entries, _ := os.ReadDir(nasRoot); len(entries) != 0 {
		t.Errorf("NAS root has %d entries after a refused upload", len(entries))
	}
	f.drain()
}

// Verifies: FR-AUDIO-019 (create folders: 201 LibraryEntry, duplicates 409
// name_taken, invalid names 400, unknown parent 404; remove a file, the
// folder image or an empty folder: 204; a queued file is 409
// library_in_use; a folder with entries is 400 validation_failed field
// itemId), FR-AUDIO-015 (a NAS library is read-only), FR-PERM-006,
// NFR-PERM-001 (denials of createLibraryFolder and deleteLibraryItem)
func TestLibraryFoldersAndRemovalWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newUploadFixture(t)
	folders := "/libraries/" + f.lib.ID + "/folders"

	resp := f.send("POST", folders, `{"parentFolderId":null,"name":"Album"}`, f.dora)
	checkAnswer(t, resp, 201, "")
	var entry struct {
		ItemID     string `json:"itemId"`
		Name, Type string
		ModifiedAt *time.Time `json:"modifiedAt"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&entry); err != nil {
		t.Fatal(err)
	}
	if entry.ItemID != itemIDOf("Album") || entry.Name != "Album" || entry.Type != "folder" || entry.ModifiedAt == nil {
		t.Errorf("created folder = %+v", entry)
	}
	f.expectWrite("create folder")
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":"`+itemIDOf("Album")+`","name":"Disc 1"}`, f.admin), 201, "")
	f.expectWrite("create subfolder")
	if st, err := os.Stat(filepath.Join(f.root, "Album", "Disc 1")); err != nil || !st.IsDir() {
		t.Errorf("Album/Disc 1: %v", err)
	}
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":null,"name":"Album"}`, f.admin), 409, errcode.NameTaken)
	checkFields(t, f.send("POST", folders, `{"parentFolderId":null,"name":".x"}`, f.admin), []fieldJSON{{"/name", ProblemInvalidFormat}})
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":"`+itemIDOf("Nope")+`","name":"x"}`, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":null,"name":"x"}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":null,"name":"x"}`, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("POST", folders, `{"parentFolderId":null,"name":"x"}`, f.erin), 404, errcode.NotFound)
	f.expectNoEvent("refused folders")

	// Removal.
	write(t, filepath.Join(f.root, "Album", "a.wav"), minimalWAV())
	write(t, filepath.Join(f.root, "Album", "cover.jpg"), []byte{0xFF, 0xD8, 0xFF, 0xE0, 0})
	item := func(rel string) string { return "/libraries/" + f.lib.ID + "/items/" + itemIDOf(rel) }

	checkAnswer(t, f.send("DELETE", item("Album/a.wav"), "", f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", item("Album/a.wav"), "", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", item("Album/a.wav"), "", f.erin), 404, errcode.NotFound)

	f.rdb.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, original_position) VALUES ($1, 0, $2, $3, 'a.wav', 0)`, f.session, f.id, itemIDOf("Album/a.wav"))
	f.checkInUse(f.send("DELETE", item("Album/a.wav"), "", f.admin))
	checkFields(t, f.send("DELETE", item("Album"), "", f.admin), []fieldJSON{{"itemId", ProblemNotEmpty}})
	checkAnswer(t, f.send("DELETE", item("Album/none.wav"), "", f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", item(".hidden"), "", f.admin), 404, errcode.NotFound)
	checkAnswer(t, do(t, newClient(t, f.srv, ""), "DELETE", f.srv.URL+"/api/v1/libraries/"+f.lib.ID+"/items/a.b", "", stateChanging(access(f.admin.access))), 400, errcode.InvalidRequest)
	f.expectNoEvent("refused removals")
	if _, err := os.Stat(filepath.Join(f.root, "Album", "a.wav")); err != nil {
		t.Errorf("the queued file was removed: %v", err)
	}

	f.rdb.exec(`DELETE FROM queue_items`)
	checkAnswer(t, f.send("DELETE", item("Album/a.wav"), "", f.dora), 204, "")
	f.expectWrite("remove file")
	checkAnswer(t, f.send("DELETE", item("Album/cover.jpg"), "", f.admin), 204, "") // the folder image is a file
	f.expectWrite("remove folder image")
	checkAnswer(t, f.send("DELETE", item("Album/Disc 1"), "", f.admin), 204, "")
	f.expectWrite("remove empty subfolder")
	checkAnswer(t, f.send("DELETE", item("Album"), "", f.admin), 204, "")
	f.expectWrite("remove empty folder")
	if got := f.tree(); len(got) != 0 {
		t.Errorf("tree after removals = %v, want empty", got)
	}

	// A NAS library: folders and removals are refused before any write.
	nasRoot := t.TempDir()
	write(t, filepath.Join(nasRoot, "t.wav"), minimalWAV())
	nas := store.UUIDOf(f.rdb.id(`
		INSERT INTO audio_libraries (id, name, kind, root_path, expected_mount_source, enabled, published, availability, created_at, updated_at)
		VALUES (uuidv7(), 'Share', 'nas_mount', $1, '//nas/music', true, false, 'available', now(), now())
		RETURNING id`, nasRoot)).String()
	checkAnswer(t, f.send("POST", "/libraries/"+nas+"/folders", `{"parentFolderId":null,"name":"x"}`, f.admin), 409, errcode.LibraryReadOnly)
	checkAnswer(t, f.send("DELETE", "/libraries/"+nas+"/items/"+itemIDOf("t.wav"), "", f.admin), 409, errcode.LibraryReadOnly)
	if _, err := os.Stat(filepath.Join(nasRoot, "t.wav")); err != nil {
		t.Errorf("NAS file removed: %v", err)
	}
}
