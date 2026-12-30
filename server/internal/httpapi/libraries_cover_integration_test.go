//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Fixture builders for covers: audio files that carry an embedded picture
// (FLAC, MP3 and M4A containers, only as far as the locator reads them).

func covJPEG(n int) []byte {
	b := bytes.Repeat([]byte{0x11}, n)
	copy(b, []byte{0xFF, 0xD8, 0xFF, 0xE0})
	return b
}

func covPNG(n int) []byte {
	b := bytes.Repeat([]byte{0x22}, n)
	copy(b, pngBytes()[:8])
	return b
}

func covU32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) } //nolint:gosec // test builder

// covFLAC is a supported FLAC (44.1 kHz stereo 16 bit STREAMINFO) with the
// picture as its last metadata block.
func covFLAC(mime string, img []byte) []byte {
	si := make([]byte, 34)
	si[10], si[11], si[12], si[13] = 0x0A, 0xC4, 0x42, 0xF0
	pic := slicesConcat(covU32(3), covU32(len(mime)), []byte(mime), covU32(0), make([]byte, 16), covU32(len(img)), img)
	n := len(pic)
	return slicesConcat([]byte("fLaC"), []byte{0, 0, 0, 34}, si, []byte{0x86, byte(n >> 16), byte(n >> 8), byte(n)}, pic, []byte{0xFF, 0xF8, 0, 0}) //nolint:gosec // test builder
}

func slicesConcat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func covSyncsafe(v int) []byte {
	return []byte{byte(v >> 21 & 0x7f), byte(v >> 14 & 0x7f), byte(v >> 7 & 0x7f), byte(v & 0x7f)}
}

// covMP3 is an ID3v2.3 tag with an APIC frame, then an MP3 frame header.
func covMP3(mime string, img []byte) []byte {
	apic := slicesConcat([]byte{0}, []byte(mime), []byte{0, 3, 0}, img)
	frame := slicesConcat([]byte("APIC"), covU32(len(apic)), []byte{0, 0}, apic)
	return slicesConcat([]byte("ID3"), []byte{3, 0, 0}, covSyncsafe(len(frame)), frame, []byte{0xFF, 0xFB, 0x90, 0})
}

func covBox(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	return slicesConcat(covU32(8+len(body)), []byte(typ), body)
}

// covM4A is an MP4 file with a covr atom.
func covM4A(img []byte) []byte {
	data := covBox("data", covU32(13), covU32(0), img)
	meta := covBox("meta", covU32(0), covBox("ilst", covBox("covr", data)))
	return slicesConcat(covBox("ftyp", []byte("M4A "), covU32(0)), covBox("moov", covBox("udta", meta)), covBox("mdat", []byte{1, 2, 3}))
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (f *startFixture) cover(lib, rel string, d device, header map[string]string) *http.Response {
	f.t.Helper()
	return f.sizedCover(lib, rel, "", d, header)
}

// sizedCover is cover with the size parameter, left out when empty.
func (f *startFixture) sizedCover(lib, rel, size string, d device, header map[string]string) *http.Response {
	f.t.Helper()
	h := map[string]string{}
	if d.access != "" {
		h["Cookie"] = access(d.access)
	}
	for k, v := range header {
		h[k] = v
	}
	url := f.srv.URL + "/api/v1/libraries/" + lib + "/covers/" + itemIDOf(rel)
	if size != "" {
		url += "?size=" + size
	}
	return do(f.t, f.loose, "GET", url, "", h)
}

func (f *startFixture) wantCover(lib, rel, media string, want []byte) *http.Response {
	f.t.Helper()
	resp := f.cover(lib, rel, f.admin, nil)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		f.t.Fatalf("cover %s = %d %s", rel, resp.StatusCode, body)
	}
	body, _ := io.ReadAll(resp.Body)
	if got := resp.Header.Get("Content-Type"); got != media {
		f.t.Errorf("cover %s Content-Type = %q, want %q", rel, got, media)
	}
	if !bytes.Equal(body, want) {
		f.t.Errorf("cover %s body = %d bytes, want %d", rel, len(body), len(want))
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
		f.t.Errorf("cover %s Content-Length = %q, want %d", rel, got, len(want))
	}
	return resp
}

// Verifies: FR-AUDIO-021 (getLibraryCover serves a folder image or the
// embedded picture of FLAC, MP3 and M4A by its magic bytes; other items,
// images over 10 MiB and files with a lying name are not served; the
// headers, ETag and If-None-Match), FR-AUDIO-013 (no Use is 404),
// NFR-SEC-001 (nosniff, no host path)
func TestGetLibraryCoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	dir := t.TempDir()
	jpg, png := covJPEG(5000), covPNG(70000) // the PNG spans several chunks
	write(t, filepath.Join(dir, "a", "cover.jpg"), jpg)
	write(t, filepath.Join(dir, "a", "t.wav"), minimalWAV())
	write(t, filepath.Join(dir, "emb", "t.flac"), covFLAC("image/jpeg", jpg))
	write(t, filepath.Join(dir, "emb", "t.mp3"), covMP3("image/png", png))
	write(t, filepath.Join(dir, "emb", "t.m4a"), covM4A(jpg))
	write(t, filepath.Join(dir, "emb", "lie.flac"), covFLAC("image/jpeg", png)) // the tag says JPEG
	write(t, filepath.Join(dir, "lie", "cover.png"), jpg)                       // the name says PNG
	write(t, filepath.Join(dir, "text", "cover.jpg"), []byte("not an image"))
	write(t, filepath.Join(dir, "big", "cover.jpg"), append(covJPEG(8), make([]byte, library.MaxImageBytes)...))
	write(t, filepath.Join(dir, "emb", ".hidden.flac"), covFLAC("image/jpeg", jpg))
	write(t, filepath.Join(dir, "emb", "plain.flac"), covFLAC("image/jpeg", nil)[:4])
	lib := f.fileLibrary("Music", dir)

	resp := f.wantCover(lib, "a/cover.jpg", "image/jpeg", jpg)
	etag := resp.Header.Get("ETag")
	if etag == "" || resp.Header.Get("Cache-Control") != "private, max-age=300" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", resp.Header)
	}
	f.wantCover(lib, "emb/t.flac", "image/jpeg", jpg)
	f.wantCover(lib, "emb/t.mp3", "image/png", png)
	f.wantCover(lib, "emb/t.m4a", "image/jpeg", jpg)
	f.wantCover(lib, "emb/lie.flac", "image/png", png) // the content decides, not the tag
	f.wantCover(lib, "lie/cover.png", "image/jpeg", jpg)

	// If-None-Match: a match is 304 without a body, anything else 200.
	r := f.cover(lib, "a/cover.jpg", f.admin, map[string]string{"If-None-Match": etag})
	if body, _ := io.ReadAll(r.Body); r.StatusCode != 304 || len(body) != 0 || r.Header.Get("ETag") != etag {
		t.Errorf("If-None-Match = %d, %d bytes, etag %q", r.StatusCode, len(body), r.Header.Get("ETag"))
	}
	if r := f.cover(lib, "a/cover.jpg", f.admin, map[string]string{"If-None-Match": `"other"`}); r.StatusCode != 200 {
		t.Errorf("If-None-Match other = %d", r.StatusCode)
	}

	// Items that are no cover: 404 not_found.
	for _, rel := range []string{"a/t.wav", "a", "emb/plain.flac", "text/cover.jpg", "big/cover.jpg", "missing.flac", "emb/.hidden.flac", "../a/cover.jpg"} {
		checkAnswer(t, f.cover(lib, rel, f.admin, nil), 404, errcode.NotFound)
	}
	badID := do(t, f.loose, "GET", f.srv.URL+"/api/v1/libraries/"+lib+"/covers/!!!", "", map[string]string{"Cookie": access(f.admin.access)})
	checkAnswer(t, badID, 404, errcode.NotFound)

	// Denials: a reader of an unpublished library, no session.
	f.rdb.exec(`UPDATE audio_libraries SET published = false WHERE id = $1`, lib)
	checkAnswer(t, f.cover(lib, "a/cover.jpg", f.bert, nil), 404, errcode.NotFound)
	checkAnswer(t, f.cover(lib, "a/cover.jpg", f.dora, nil), 404, errcode.NotFound)
	checkAnswer(t, f.cover(lib, "a/cover.jpg", device{}, nil), 401, errcode.Unauthenticated)
	f.wantCover(lib, "a/cover.jpg", "image/jpeg", jpg) // the administrator still reads it

	// A folder image removed later: the stale ID is 404.
	if err := os.Remove(filepath.Join(dir, "a", "cover.jpg")); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.cover(lib, "a/cover.jpg", f.admin, nil), 404, errcode.NotFound)
}

// covPhoto is a decodable JPEG of w by h pixels, over the size up to which
// covers are served as stored; seed varies the picture.
func covPhoto(t *testing.T, w, h int, seed uint32) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		seed = seed*1664525 + 1013904223
		m.Pix[i] = byte(seed >> 24)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// smallCover asks for the small cover; none and a wrong media type fail.
func (f *startFixture) smallCover(lib, rel string) (body []byte, etag string) {
	f.t.Helper()
	resp := f.sizedCover(lib, rel, "small", f.admin, nil)
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" ||
		resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) ||
		resp.Header.Get("Cache-Control") != "private, max-age=300" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		f.t.Fatalf("small cover %s = %d, %d bytes, %v", rel, resp.StatusCode, len(body), resp.Header)
	}
	return body, resp.Header.Get("ETag")
}

// Verifies: FR-AUDIO-021 (size=small is a scaled picture with its own ETag,
// a changed file gives a new one, a picture that does not decode is served
// as stored, one replaced during the answer is shown whole, an unknown size
// is 400), FR-AUDIO-013 (no Use is 404 although
// the cache holds the picture; two libraries share no entry)
func TestGetLibraryCoverSmallWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	dir, twin := t.TempDir(), t.TempDir()
	photo, broken := covPhoto(t, 900, 700, 1), covJPEG(2*library.ShrinkMinBytes)
	cover := filepath.Join(dir, "a", "cover.jpg")
	write(t, cover, photo)
	write(t, filepath.Join(dir, "emb", "t.flac"), covFLAC("image/jpeg", photo))
	write(t, filepath.Join(dir, "bad", "cover.jpg"), broken)
	lib := f.fileLibrary("Music", dir)

	small, etag := f.smallCover(lib, "a/cover.jpg")
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(small))
	if err != nil || cfg.Width != 658 || cfg.Height != 512 {
		t.Errorf("small cover = %d x %d, %v", cfg.Width, cfg.Height, err)
	}
	if full := f.wantCover(lib, "a/cover.jpg", "image/jpeg", photo).Header.Get("ETag"); etag == "" || etag == full {
		t.Errorf("ETag small %q, stored %q", etag, full)
	}
	r := f.sizedCover(lib, "a/cover.jpg", "small", f.admin, map[string]string{"If-None-Match": etag})
	if body, _ := io.ReadAll(r.Body); r.StatusCode != 304 || len(body) != 0 || r.Header.Get("ETag") != etag {
		t.Errorf("If-None-Match = %d, %d bytes", r.StatusCode, len(body))
	}
	if embedded, _ := f.smallCover(lib, "emb/t.flac"); !bytes.Equal(embedded, small) {
		t.Error("the embedded picture is scaled differently")
	}
	for range 2 { // made, then remembered
		if stored, _ := f.smallCover(lib, "bad/cover.jpg"); !bytes.Equal(stored, broken) {
			t.Errorf("undecodable picture = %d bytes, want it as stored", len(stored))
		}
	}
	checkAnswer(t, f.sizedCover(lib, "a/cover.jpg", "huge", f.admin, nil), 400, errcode.InvalidRequest)

	// Another library with another picture of the same name, size and time.
	other := bytes.Clone(photo)
	copy(other[len(other)/2:], bytes.Repeat([]byte{0x55}, 2000))
	write(t, filepath.Join(twin, "a", "cover.jpg"), other)
	at := time.Unix(1700000000, 0)
	for _, p := range []string{cover, filepath.Join(twin, "a", "cover.jpg")} {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	mine, mineTag := f.smallCover(lib, "a/cover.jpg")
	theirs, theirTag := f.smallCover(f.fileLibrary("Twin", twin), "a/cover.jpg")
	if mineTag != theirTag || bytes.Equal(mine, theirs) {
		t.Errorf("two libraries: ETags %q and %q, same picture %v", mineTag, theirTag, bytes.Equal(mine, theirs))
	}

	// A changed file is a new picture.
	write(t, cover, covPhoto(t, 700, 700, 2))
	if changed, tag := f.smallCover(lib, "a/cover.jpg"); tag == mineTag || bytes.Equal(changed, mine) {
		t.Errorf("a changed file kept its small cover (ETag %q)", tag)
	}

	// A file replaced while it is being answered is shown whole, under the
	// ETag of the new file.
	next := covPhoto(t, 800, 1000, 3)
	f.app.beforeCoverOpen = func() {
		write(t, cover+".new", next)
		if err := os.Rename(cover+".new", cover); err != nil {
			t.Fatal(err)
		}
		f.app.beforeCoverOpen = nil
	}
	during, duringTag := f.smallCover(lib, "a/cover.jpg")
	after, afterTag := f.smallCover(lib, "a/cover.jpg")
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(during)); err != nil || cfg.Width != 512 || cfg.Height != 640 {
		t.Errorf("replaced meanwhile = %d x %d, %v", cfg.Width, cfg.Height, err)
	}
	if duringTag != afterTag || !bytes.Equal(during, after) {
		t.Errorf("replaced meanwhile: ETag %q then %q", duringTag, afterTag)
	}

	// Without Use the cached picture is not found, with or without its ETag.
	f.rdb.exec(`UPDATE audio_libraries SET published = false WHERE id = $1`, lib)
	_, tag := f.smallCover(lib, "a/cover.jpg")
	checkAnswer(t, f.sizedCover(lib, "a/cover.jpg", "small", f.bert, nil), 404, errcode.NotFound)
	checkAnswer(t, f.sizedCover(lib, "a/cover.jpg", "small", f.bert, map[string]string{"If-None-Match": tag}), 404, errcode.NotFound)
}

func (f *startFixture) coverRefs(sessionID string) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT coalesce(cover_ref, '') FROM queue_items WHERE session_id = $1 ORDER BY position`, sessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

type coverQueue struct {
	Items []struct {
		FileName    string
		CoverItemID *string
	}
}

func (f *startFixture) queueCovers(sessionID string, d device) []string {
	f.t.Helper()
	resp := f.getQueue(sessionID, d)
	checkAnswer(f.t, resp, 200, "")
	var q coverQueue
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for _, it := range q.Items {
		out = append(out, str(it.CoverItemID))
	}
	return out
}

// Verifies: FR-AUDIO-021, ADR 0158 (the deadline cuts the lookups and says so,
// a cut subfolder is not remembered as having no cover, the next reading
// completes it, and a remembered cover needs no file)
func TestCoverFinderCutAndRemembered(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "album")
	if err := os.Mkdir(album, 0o700); err != nil {
		t.Fatal(err)
	}
	// The first song has no picture, the second one has.
	for name, b := range map[string][]byte{"1.flac": []byte("fLaC"), "2.flac": covFLAC("image/jpeg", covJPEG(100))} {
		if err := os.WriteFile(filepath.Join(album, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{"1.flac", "2.flac", "."} {
		if err := os.Chtimes(filepath.Join(album, p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	root, err := library.New(library.KindServerFolder, dir, "", library.Options{Covers: library.NewCoverMemory()})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := root.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	folder := entries[0]

	// Every look at the clock is a second: with 8 s the deadline is 4 s on,
	// enough for the folder image, the file list and the first song only.
	var at time.Time
	tick := func() time.Time { at = at.Add(time.Second); return at }
	cut := newListingCoverFinder(root, 8*time.Second, tick)
	if id := cut.subfolderCover(t.Context(), folder); id != "" || !cut.cut {
		t.Fatalf("cut reading = %q, cut %t; want no cover, cut", id, cut.cut)
	}
	frozen := func() time.Time { return old }
	next := newListingCoverFinder(root, time.Second, frozen)
	want := itemIDOf("album/2.flac")
	if id := next.subfolderCover(t.Context(), folder); id != want || next.cut {
		t.Fatalf("next reading = %q, cut %t; want %q", id, next.cut, want)
	}

	// Remembered: no file is needed, and no step or time either.
	if err := os.RemoveAll(album); err != nil {
		t.Fatal(err)
	}
	gone := newCoverFinder(root, 0)
	if id := gone.subfolderCover(t.Context(), folder); id != want {
		t.Errorf("remembered = %q, want %q", id, want)
	}
	// A look-up of a listing that did not answer in time is cut; an ended
	// request is not, and neither is a finder without a deadline.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name   string
		finder *coverFinder
		ctx    context.Context
		cut    bool
	}{
		{"listing", newListingCoverFinder(root, time.Second, frozen), t.Context(), true},
		{"ended request", newListingCoverFinder(root, time.Second, frozen), ended, false},
		{"no deadline", newCoverFinder(root, 1), t.Context(), false},
	} {
		tc.finder.stop(tc.ctx, library.ErrUnavailable)
		if tc.finder.spend() || tc.finder.cut != tc.cut {
			t.Errorf("%s: stopped finder: cut %t, want %t", tc.name, tc.finder.cut, tc.cut)
		}
	}
}

// Verifies: FR-AUDIO-021, ADR 0158 (a folder's cover is not remembered when a
// song was changed a moment ago or the folder image could not be read)
func TestCoverFinderRemembersNothingUnsure(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name   string
		song   []byte
		young  bool
		unread bool
	}{
		{name: "half copied song", song: []byte("fLaC"), young: true},
		{name: "young song with a picture", song: covFLAC("image/jpeg", covJPEG(100)), young: true},
		{name: "folder image not read", song: covFLAC("image/jpeg", covJPEG(100)), unread: true},
	} {
		dir := t.TempDir()
		song := filepath.Join(dir, "album", "1.flac")
		write(t, song, tc.song)
		if !tc.young {
			touch(t, song, old)
		}
		touch(t, filepath.Dir(song), old)
		memory := library.NewCoverMemory()
		root, err := library.New(library.KindServerFolder, dir, "", library.Options{Covers: memory})
		if err != nil {
			t.Fatal(err)
		}
		entries, err := root.List(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		c := newCoverFinder(root, 10)
		if tc.unread {
			c.findImage = func(context.Context, string) (library.FolderImage, bool, error) {
				return library.FolderImage{Unread: true}, false, nil
			}
		}
		c.subfolderCover(t.Context(), entries[0])
		if id, known := root.RememberedFolderCover(entries[0]); known {
			t.Errorf("%s: remembered %q", tc.name, id)
		}
	}
}

// Verifies: FR-AUDIO-021, ADR 0158 (folders whose "no cover" expired are
// looked at after those never looked at)
func TestAddCoversLooksAtExpiredFoldersLast(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		touch(t, filepath.Join(dir, name), old)
	}
	memory := library.NewCoverMemory()
	root, err := library.New(library.KindServerFolder, dir, "", library.Options{Covers: memory})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := root.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	root.RememberFolderCover(entries[0], "")
	memory.Now = func() time.Time { return time.Now().Add(time.Hour) }

	var looked []string
	c := newCoverFinder(root, 10)
	c.findImage = func(ctx context.Context, rel string) (library.FolderImage, bool, error) {
		looked = append(looked, rel)
		return root.FindFolderImage(ctx, rel)
	}
	view := appapi.LibraryFolder{Entries: make([]appapi.LibraryEntry, len(entries))}
	addCovers(t.Context(), nil, c, "", entries, &view, func(library.Entry) bool { return false })
	// The listed folder first, then b, never looked at, then a.
	if want := []string{"", "b", "a"}; !slices.Equal(looked, want) {
		t.Errorf("looked at %q, want %q", looked, want)
	}
}

// albumsOf writes n album folders below dir/kind, each with the files of
// album, all changed an hour ago.
func albumsOf(t *testing.T, dir, kind string, n int, album map[string][]byte) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for i := range n {
		folder := filepath.Join(dir, kind, fmt.Sprintf("%03d", i))
		for name, b := range album {
			write(t, filepath.Join(folder, name), b)
			touch(t, filepath.Join(folder, name), old)
		}
		touch(t, folder, old)
	}
}

// listedCovers browses a folder and counts its entries with a cover.
func (f *startFixture) listedCovers(lib, rel string) (covered int, incomplete bool) {
	f.t.Helper()
	resp := f.get("/libraries/"+lib+"/items?folderId="+itemIDOf(rel), f.admin)
	checkAnswer(f.t, resp, 200, "")
	var view struct {
		CoversIncomplete *bool
		Entries          []struct{ CoverItemID *string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
		f.t.Fatal(err)
	}
	for _, e := range view.Entries {
		if e.CoverItemID != nil {
			covered++
		}
	}
	return covered, orZero(view.CoversIncomplete)
}

// Verifies: FR-AUDIO-021 (D-265: every album of a large folder gets its cover,
// from its image or a song; a listing whose time ran out says so and the next
// ones complete it)
func TestBrowseLibraryCoversLargeFolderWithPostgreSQL(t *testing.T) {
	f := newStartFixture(t)
	dir := t.TempDir()
	const albums = 400
	albumsOf(t, dir, "image", albums, map[string][]byte{"cover.jpg": covJPEG(100), "t.wav": minimalWAV()})
	albumsOf(t, dir, "embedded", albums, map[string][]byte{"t.flac": covFLAC("image/jpeg", covJPEG(100))})
	lib := f.fileLibrary("Music", dir)

	now := time.Now()
	for _, kind := range []string{"image", "embedded"} {
		// A clock that stands: nothing is cut, nothing remembered.
		f.app.library.Covers = nil
		f.app.coverNow = func() time.Time { return now }
		if covered, incomplete := f.listedCovers(lib, kind); covered != albums || incomplete {
			t.Errorf("%s: %d covered, incomplete %t", kind, covered, incomplete)
		}
		// Each look at the clock takes 10 ms of the 2.5 s.
		f.app.library.Covers = library.NewCoverMemory()
		f.app.coverNow = func() time.Time { now = now.Add(10 * time.Millisecond); return now }
		covered, incomplete := f.listedCovers(lib, kind)
		if covered == 0 || covered >= albums || !incomplete {
			t.Errorf("%s: first reading: %d covered, incomplete %t", kind, covered, incomplete)
		}
		for reading := 0; incomplete && reading < 10; reading++ {
			before := covered
			if covered, incomplete = f.listedCovers(lib, kind); covered <= before {
				t.Fatalf("%s: a reading got no further: %d after %d", kind, covered, before)
			}
		}
		if covered != albums || incomplete {
			t.Errorf("%s: last reading: %d covered, incomplete %t", kind, covered, incomplete)
		}
	}
}
