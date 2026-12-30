//go:build integration

package httpapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
)

type orderedFolderJSON struct {
	Order   string
	Sort    string
	Entries []struct {
		ItemID     string
		Name       string
		Type       string
		Supported  *bool
		ModifiedAt *time.Time
	}
}

func (o orderedFolderJSON) names() []string {
	var out []string
	for _, e := range o.Entries {
		out = append(out, e.Name)
	}
	return out
}

func decodeOrdered(t *testing.T, resp interface {
	Read([]byte) (int, error)
}) orderedFolderJSON {
	t.Helper()
	var out orderedFolderJSON
	if err := json.NewDecoder(resp).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Verifies: FR-AUDIO-013, FR-AUDIO-020, ADR 0180 (a path of 960 bytes is
// listed, ordered and kept in the database; a longer one is left out)
func TestLongestLibraryPathWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newUploadFixture(t)
	folder := strings.Join([]string{strings.Repeat("k", 230), strings.Repeat("w", 230), strings.Repeat("x", 230), strings.Repeat("s", 230)}, "/")
	first, last := strings.Repeat("1", 32)+".wav", strings.Repeat("2", 32)+".wav"
	if n := len(folder) + 1 + len(first); n != library.MaxRelLen {
		t.Fatalf("the path has %d bytes", n)
	}
	for _, name := range []string{first, last, "x" + first} {
		write(t, filepath.Join(f.root, folder, name), minimalWAV())
	}
	id := func(name string) string { return itemIDOf(folder + "/" + name) }
	if got := f.browse(f.lib.ID, itemIDOf(folder), f.cara).names(); !slices.Equal(got, []string{first, last}) {
		t.Fatalf("listing = %v, want the two names that fit", got)
	}
	f.putOrder(itemIDOf(folder), []string{id(last), id(first)}, f.dora)
	if got := f.browse(f.lib.ID, itemIDOf(folder), f.cara).names(); !slices.Equal(got, []string{last, first}) {
		t.Errorf("listing after the order = %v", got)
	}
}

func (f *uploadFixture) orderURL() string { return "/libraries/" + f.lib.ID + "/order" }

func (f *uploadFixture) putOrder(folder string, ids []string, d device) orderedFolderJSON {
	f.t.Helper()
	resp := f.send("PUT", f.orderURL(), orderBody(folder, ids), d)
	checkAnswer(f.t, resp, 200, "")
	return decodeOrdered(f.t, resp.Body)
}

func orderBody(folder string, ids []string) string {
	fid := "null"
	if folder != "" {
		fid = `"` + folder + `"`
	}
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = `"` + id + `"`
	}
	return `{"folderId":` + fid + `,"itemIds":[` + strings.Join(list, ",") + `]}`
}

func (f *uploadFixture) browseSorted(lib, folder, sort string, d device) orderedFolderJSON {
	f.t.Helper()
	q := "?sort=" + sort
	if folder != "" {
		q += "&folderId=" + folder
	}
	resp := f.get("/libraries/"+lib+"/items"+q, d)
	checkAnswer(f.t, resp, 200, "")
	return decodeOrdered(f.t, resp.Body)
}

// savedRefs reads the saved order of a folder from the database.
func (f *uploadFixture) savedRefs(lib, folderRef string) []string {
	f.t.Helper()
	rows, err := f.rdb.pool.Query(f.t.Context(), `SELECT item_ref FROM library_folder_order WHERE library_id = $1::uuid AND folder_ref = $2 ORDER BY position`, lib, folderRef)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, ref)
	}
	return out
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// Verifies: FR-AUDIO-020 (a saved order per folder, set with Manage, read
// back by every viewer; a part of the entries; reset by an empty list; the
// sorts name and newest ignore it; folders before files), DR-AUDIO-004 (the
// order is database data: refusals leave it alone, delete prunes it),
// FR-AUDIO-021 (the folder image is not listed), FR-PERM-006 (404 without
// Use, 403 with Use only), one library event per save
func TestSetLibraryFolderOrderWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newUploadFixture(t)
	root := f.root
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	write(t, filepath.Join(root, "Album", "t1.wav"), minimalWAV())
	write(t, filepath.Join(root, "Album", "t2.wav"), minimalWAV())
	write(t, filepath.Join(root, "Other", "x.wav"), minimalWAV())
	for i, n := range []string{"c.wav", "art.png", "b.wav", "a.wav"} { // oldest first
		if strings.HasSuffix(n, ".png") {
			write(t, filepath.Join(root, n), pngBytes())
		} else {
			write(t, filepath.Join(root, n), minimalWAV())
		}
		touch(t, filepath.Join(root, n), base.Add(time.Duration(i)*time.Hour))
	}
	write(t, filepath.Join(root, "cover.jpg"), []byte{0xFF, 0xD8, 0xFF, 0xE0, 0})
	a, c := itemIDOf("a.wav"), itemIDOf("c.wav")
	album, other := itemIDOf("Album"), itemIDOf("Other")

	// No saved order: name order, folders first, the folder image is not
	// listed (art.png is another image and stays), modifiedAt on every entry.
	v := f.browseSorted(f.lib.ID, "", "default", f.cara)
	if !slices.Equal(v.names(), []string{"Album", "Other", "a.wav", "art.png", "b.wav", "c.wav"}) || v.Order != "name" || v.Sort != "default" {
		t.Errorf("initial browse = %+v", v)
	}
	for _, e := range v.Entries {
		if e.ModifiedAt == nil || e.ModifiedAt.IsZero() {
			t.Errorf("%s has no modifiedAt", e.Name)
		}
	}
	if v.Entries[2].Supported == nil || !*v.Entries[2].Supported {
		t.Error("a.wav supported lost")
	}
	// Browse without sort is default.
	if got := f.browse(f.lib.ID, "", f.cara).names(); !slices.Equal(got, v.names()) {
		t.Errorf("browse without sort = %v", got)
	}
	f.expectNoEvent("setup")

	// Save a part of the entries; the others follow in name order.
	v = f.putOrder("", []string{c, other, a}, f.dora)
	if !slices.Equal(v.names(), []string{"Other", "Album", "c.wav", "a.wav", "art.png", "b.wav"}) || v.Order != "custom" || v.Sort != "default" {
		t.Errorf("after save = %+v", v)
	}
	f.expectWrite("save")
	expect(t, "anna after save (single event)", f.adminSub)
	if got := f.savedRefs(f.lib.ID, ""); !slices.Equal(got, []string{c, other, a}) {
		t.Errorf("stored order = %v", got)
	}
	// Positions are 0-based (data model).
	var positions []int
	prows, err := f.rdb.pool.Query(t.Context(), `SELECT position FROM library_folder_order WHERE library_id = $1::uuid AND folder_ref = '' ORDER BY position`, f.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	for prows.Next() {
		var p int
		if err := prows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		positions = append(positions, p)
	}
	prows.Close()
	if !slices.Equal(positions, []int{0, 1, 2}) {
		t.Errorf("stored positions = %v, want [0 1 2]", positions)
	}
	// Every viewer reads it back; the other sorts ignore it but report custom.
	if got := f.browseSorted(f.lib.ID, "", "default", f.cara); !slices.Equal(got.names(), v.names()) || got.Order != "custom" {
		t.Errorf("cara default = %+v", got)
	}
	v = f.browseSorted(f.lib.ID, "", "name", f.cara)
	if !slices.Equal(v.names(), []string{"Album", "Other", "a.wav", "art.png", "b.wav", "c.wav"}) || v.Order != "custom" || v.Sort != "name" {
		t.Errorf("name sort = %+v", v)
	}
	v = f.browseSorted(f.lib.ID, "", "newest", f.cara)
	if v.Sort != "newest" || !slices.Equal(v.names()[2:], []string{"a.wav", "b.wav", "art.png", "c.wav"}) {
		t.Errorf("newest sort = %v", v.names())
	}
	if resp := f.plain("GET", "/libraries/"+f.lib.ID+"/items?sort=oldest", "", f.cara); resp.StatusCode != 400 {
		t.Errorf("sort=oldest = %d, want 400", resp.StatusCode)
	}

	// A subfolder has its own order; the root's is untouched.
	t1, t2 := itemIDOf("Album/t1.wav"), itemIDOf("Album/t2.wav")
	v = f.putOrder(album, []string{t2, t1}, f.admin)
	if !slices.Equal(v.names(), []string{"t2.wav", "t1.wav"}) || v.Order != "custom" {
		t.Errorf("album order = %+v", v)
	}
	f.expectWrite("album save")
	if got := f.browseSorted(f.lib.ID, other, "default", f.cara); got.Order != "name" {
		t.Errorf("other folder order = %q", got.Order)
	}

	// Refusals change nothing and publish nothing.
	checkFields(t, f.send("PUT", f.orderURL(), orderBody("", []string{a, a}), f.dora), []fieldJSON{{"/itemIds", ProblemDuplicate}})
	checkFields(t, f.send("PUT", f.orderURL(), orderBody("", []string{a, itemIDOf("nope.wav")}), f.dora), []fieldJSON{{"/itemIds", ProblemNotInFolder}})
	checkFields(t, f.send("PUT", f.orderURL(), orderBody("", []string{itemIDOf("cover.jpg")}), f.dora), []fieldJSON{{"/itemIds", ProblemNotInFolder}})
	checkFields(t, f.send("PUT", f.orderURL(), orderBody("", []string{t1}), f.dora), []fieldJSON{{"/itemIds", ProblemNotInFolder}}) // a grandchild
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody(itemIDOf("Nope"), []string{}), f.dora), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody(a, []string{}), f.dora), 404, errcode.NotFound) // a file is no folder
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody("", []string{a}), f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody("", []string{a}), f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody("", []string{a}), f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody("", []string{a}), device{}), 401, errcode.Unauthenticated)
	f.expectNoEvent("refused saves")
	if got := f.savedRefs(f.lib.ID, ""); !slices.Equal(got, []string{c, other, a}) {
		t.Errorf("order after refusals = %v", got)
	}

	// Deleting an item prunes it from its folder's order; deleting a folder
	// takes its own order along.
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+a, "", f.dora), 204, "")
	f.expectWrite("delete")
	if got := f.savedRefs(f.lib.ID, ""); !slices.Equal(got, []string{c, other}) {
		t.Errorf("order after delete = %v", got)
	}
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+t1, "", f.dora), 204, "")
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+t2, "", f.dora), 204, "")
	if got := f.savedRefs(f.lib.ID, album); len(got) != 0 {
		t.Errorf("album order after emptying = %v", got)
	}
	f.drain()
	f.putOrder(album, []string{}, f.dora) // resets an absent order: fine
	f.expectWrite("reset of an absent order")
	f.putOrder(other, []string{itemIDOf("Other/x.wav")}, f.dora)
	f.drain()
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+itemIDOf("Other/x.wav"), "", f.dora), 204, "")
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+other, "", f.dora), 204, "")
	if got := f.savedRefs(f.lib.ID, other); len(got) != 0 {
		t.Errorf("deleted folder's order = %v", got)
	}

	// An empty list resets.
	v = f.putOrder("", []string{}, f.dora)
	if v.Order != "name" || !slices.Equal(v.names(), []string{"Album", "art.png", "b.wav", "c.wav"}) {
		t.Errorf("after reset = %+v", v)
	}
	if got := f.savedRefs(f.lib.ID, ""); len(got) != 0 {
		t.Errorf("rows after reset = %v", got)
	}

	// The library becomes unreadable: 409, nothing stored.
	f.drain()
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.send("PUT", f.orderURL(), orderBody("", []string{}), f.dora), 409, errcode.LibraryUnavailable)
}
