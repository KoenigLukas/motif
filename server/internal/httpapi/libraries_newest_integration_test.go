//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/sys/mountinfo"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// newestTree writes files (path to content) below dir and dates each of the
// albums, oldest first.
func newestTree(t *testing.T, dir string, files map[string][]byte, albums ...string) {
	t.Helper()
	for rel, data := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i, a := range albums {
		at := time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(dir, a), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// shareAt is a mount table with share as the mount of "//nas/music"; opened
// runs on every access.
func shareAt(t *testing.T, share string, opened func() error) library.MountLister {
	major, minor := deviceOf(t, share)
	return func(mp string) ([]*mountinfo.Info, error) {
		if mp != share {
			return nil, nil
		}
		return []*mountinfo.Info{{Mountpoint: share, Source: "//nas/music", FSType: "cifs", Major: major, Minor: minor}}, opened()
	}
}

func itemIDsOf(rels ...string) []string {
	ids := []string{}
	for _, rel := range rels {
		ids = append(ids, itemIDOf(rel))
	}
	return ids
}

// Verifies: FR-AUDIO-021 (Covers of the newest albums: newest first, the
// folder image before an embedded picture, the root too, at most four, albums
// without a cover passed over)
func TestFindNewestCovers(t *testing.T) {
	t.Parallel()
	jpeg, song := covJPEG(100), covFLAC("image/jpeg", covJPEG(100))
	files := map[string][]byte{
		"root.flac": song,
		"a/1.flac":  song, "a/cover.jpg": jpeg,
		"b/1.flac": song, "b/folder.jpg": jpeg,
		"c/1.flac": {}, "c/2.flac": song,
		"d/1.flac":        {},
		"e/f/1.flac":      song,
		"scans/cover.jpg": jpeg,
	}
	for _, tc := range []struct {
		name   string
		albums []string // oldest first
		want   []string
	}{
		{"four of five", []string{"e/f", "a", "", "c", "b", "d", "scans"}, []string{"b/folder.jpg", "c/2.flac", "root.flac", "a/cover.jpg"}},
		{"other order", []string{"b", "", "a", "c", "e/f"}, []string{"e/f/1.flac", "c/2.flac", "a/cover.jpg", "root.flac"}},
	} {
		dir := t.TempDir()
		newestTree(t, dir, files, append([]string{"e/f", "d"}, tc.albums...)...)
		root, err := library.New(library.KindServerFolder, dir, "", library.Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, incomplete, err := findNewestCovers(t.Context(), root)
		if err != nil || incomplete || !slices.Equal(got, itemIDsOf(tc.want...)) {
			t.Errorf("%s: %v, %v, %v; want %v", tc.name, got, incomplete, err, itemIDsOf(tc.want...))
		}
	}
}

// Verifies: FR-AUDIO-021 (a share that fails or hangs during a look: the
// deadline gives the covers of what was seen, everything else is an error)
func TestFindNewestCoversOnFailingShare(t *testing.T) {
	t.Parallel()
	// The share is opened for the root, a and b, then for the image of b,
	// the newer album, and of a.
	dead := errors.New("host is down")
	for _, tc := range []struct {
		name  string
		at    int // the access that fails or hangs
		fails bool
		want  []string
		err   error
	}{
		{name: "walk fails", at: 3, fails: true, err: library.ErrUnavailable},
		{name: "cover fails", at: 5, fails: true, err: library.ErrUnavailable},
		{name: "walk hangs at once", at: 1, err: context.DeadlineExceeded},
		{name: "walk hangs later", at: 3, want: []string{"a/cover.jpg"}},
		{name: "first cover hangs", at: 4, err: context.DeadlineExceeded},
		{name: "second cover hangs", at: 5, want: []string{"b/cover.jpg"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				newestTree(t, dir, map[string][]byte{
					"a/1.flac": {}, "a/cover.jpg": covJPEG(100), "b/1.flac": {}, "b/cover.jpg": covJPEG(100),
				}, "a", "b")
				release := make(chan struct{})
				defer func() { close(release); synctest.Wait() }()
				var opened atomic.Int32
				root, err := library.New(library.KindNASMount, dir, "//nas/music", library.Options{
					Timeout: time.Hour,
					Mounts: shareAt(t, dir, func() error {
						if int(opened.Add(1)) != tc.at {
							return nil
						}
						if tc.fails {
							return dead
						}
						<-release
						return nil
					}),
				})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), newestLookTime)
				defer cancel()
				got, incomplete, err := findNewestCovers(ctx, root)
				if !errors.Is(err, tc.err) || incomplete != (tc.err == nil) || !slices.Equal(got, itemIDsOf(tc.want...)) {
					t.Errorf("= %v, %v, %v; want %v, %v", got, incomplete, err, itemIDsOf(tc.want...), tc.err)
				}
			})
		})
	}
}

// newestCovers attaches a store that looks only when the test says so.
func (f *speakerFixture) newestCovers() *NewestCovers {
	n := NewNewestCovers(NewestCoversOptions{Pool: f.pool, Events: f.app.events, Library: f.app.library, Now: f.clock.Now, Logger: discard()})
	f.app.newest = n
	return n
}

// newestIn is newestCovers of a Library answer, nil without the member.
func newestIn(t *testing.T, library map[string]any) []string {
	t.Helper()
	v, there := library["newestCovers"]
	if !there {
		return nil
	}
	ids := []string{}
	for _, id := range v.([]any) {
		ids = append(ids, id.(string))
	}
	return ids
}

func (f *speakerFixture) listedNewest(name string, d device) []string {
	f.t.Helper()
	_, raw := readLibraries(f.t, f.get("/libraries", d))
	for _, l := range raw {
		if l["name"] == name {
			return newestIn(f.t, l)
		}
	}
	f.t.Fatalf("%s is not listed", name)
	return nil
}

func answeredNewest(t *testing.T, resp *http.Response, status int) []string {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var l map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		t.Fatal(err)
	}
	return newestIn(t, l)
}

// Verifies: FR-AUDIO-021 (Covers of the newest albums for everyone the
// library is listed for, whose request starts the look, with an event to them;
// a listener on a published library included; administrators get them in every
// Library answer; uploads,
// folders and removals start a new look; an unavailable library, and one
// pointed elsewhere, shows none)
func TestNewestCoversWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newUploadFixture(t)
	n := f.newestCovers()
	looks := func(step string, want int) {
		t.Helper()
		got := 0
		for n.lookNext(t.Context()) {
			got++
		}
		if got != want {
			t.Errorf("%s: %d looks, want %d", step, got, want)
		}
	}
	wantNewest := func(step string, got []string, rels ...string) {
		t.Helper()
		if (got == nil) != (len(rels) == 0) || !slices.Equal(got, itemIDsOf(rels...)) {
			t.Errorf("%s: newestCovers = %v, want those of %v", step, got, rels)
		}
	}
	newestTree(t, f.root, map[string][]byte{
		"Old/1.flac": {}, "Old/cover.jpg": covJPEG(100), "New/1.flac": {}, "New/cover.jpg": covJPEG(100),
	}, "Old", "New", "")

	wantNewest("first list", f.listedNewest("Uploads", f.cara))
	looks("a grant holder's list", 1) // Uploads, the only one listed for cara
	expect(t, "anna", f.adminSub, f.ev)
	expect(t, "cara", f.caraSub, f.ev)
	expect(t, "bert", f.bertSub)
	f.listedNewest("Uploads", f.admin)
	looks("an administrator's list", 2) // Books, Music
	expect(t, "anna", f.adminSub)
	wantNewest("second list", f.listedNewest("Uploads", f.admin), "New/cover.jpg", "Old/cover.jpg")
	wantNewest("a reader", f.listedNewest("Uploads", f.cara), "New/cover.jpg", "Old/cover.jpg")
	wantNewest("a manager", f.listedNewest("Uploads", f.dora), "New/cover.jpg", "Old/cover.jpg")
	looks("re-read", 0)
	expect(t, "anna", f.adminSub)
	checkAnswer(t, f.get("/libraries/"+f.lib.ID+"/covers/"+f.listedNewest("Uploads", f.admin)[0], f.cara), 200, "")

	// Every write by motif leads to a look at the next list.
	third := itemIDOf("Third")
	for _, w := range []struct {
		name  string
		write func() *http.Response
		code  int
		want  []string
		event bool
	}{
		{"new folder", func() *http.Response {
			return f.send("POST", "/libraries/"+f.lib.ID+"/folders", `{"parentFolderId":null,"name":"Third"}`, f.admin)
		}, 201, []string{"New/cover.jpg", "Old/cover.jpg"}, false},
		{"uploaded song", func() *http.Response {
			return f.upload(third, "1.flac", covFLAC("image/jpeg", covJPEG(100)), f.admin)
		}, 201, []string{"Third/1.flac", "New/cover.jpg", "Old/cover.jpg"}, true},
		{"removed song", func() *http.Response {
			return f.send("DELETE", "/libraries/"+f.lib.ID+"/items/"+itemIDOf("Third/1.flac"), "", f.admin)
		}, 204, []string{"New/cover.jpg", "Old/cover.jpg"}, true},
	} {
		checkAnswer(t, w.write(), w.code, "")
		f.drain()
		f.listedNewest("Uploads", f.admin)
		looks(w.name, 1)
		if w.event {
			expect(t, "anna after "+w.name, f.adminSub, f.ev)
			expect(t, "cara after "+w.name, f.caraSub, f.ev)
		} else {
			expect(t, "anna after "+w.name, f.adminSub)
		}
		wantNewest(w.name, f.listedNewest("Uploads", f.admin), w.want...)
	}

	// Published while a look runs: those who see the library now are told.
	find := n.find
	during := func(step, change string) {
		t.Helper()
		n.find = func(_ context.Context, _ db.AudioLibrary) ([]string, error) {
			f.rdb.exec(change, f.id)
			return []string{itemIDOf(step)}, nil
		}
		n.markChanged(f.id)
		f.listedNewest("Uploads", f.admin)
		looks(step, 1)
		expect(t, "anna, "+step, f.adminSub, f.ev)
	}
	during("published meanwhile", `UPDATE audio_libraries SET published = true WHERE id = $1`)
	expect(t, "bert, published", f.bertSub, f.ev)
	expect(t, "cara, published", f.caraSub, f.ev)
	wantNewest("a listener", f.listedNewest("Uploads", f.bert), "published meanwhile")
	during("disabled meanwhile", `UPDATE audio_libraries SET enabled = false WHERE id = $1`)
	expect(t, "bert, disabled", f.bertSub)
	expect(t, "cara, disabled", f.caraSub)
	f.rdb.exec(`UPDATE audio_libraries SET published = false, enabled = true WHERE id = $1`, f.id)
	n.find = find
	n.markChanged(f.id)
	f.listedNewest("Uploads", f.admin)
	looks("as before", 1)
	f.drain()

	// The other Library answers, and a disabled library.
	wantNewest("published", answeredNewest(t, f.send("POST", "/libraries/"+f.lib.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200), "New/cover.jpg", "Old/cover.jpg")
	wantNewest("disabled", answeredNewest(t, f.send("PATCH", "/libraries/"+f.lib.ID, `{"enabled":false}`, f.admin), 200), "New/cover.jpg", "Old/cover.jpg")
	wantNewest("disabled, listed", f.listedNewest("Uploads", f.admin), "New/cover.jpg", "Old/cover.jpg")

	// Pointed elsewhere: nothing of the old place, then the new covers.
	for i, picture := range []string{"cover.jpg", "folder.jpg"} {
		dir := musicDir(t)
		newestTree(t, dir, map[string][]byte{picture: covJPEG(100)})
		body, _ := json.Marshal(map[string]string{"rootPath": dir})
		wantNewest("pointed elsewhere", answeredNewest(t, f.send("PATCH", "/libraries/"+f.music.ID, string(body), f.admin), 200))
		wantNewest("listed elsewhere", f.listedNewest("Music", f.admin))
		looks("pointed elsewhere", 1)
		wantNewest("looked elsewhere", f.listedNewest("Music", f.admin), []string{"cover.jpg", "folder.jpg"}[i])
	}

	// The folder is away: the look finds that out, and then the library is
	// neither shown with covers nor asked for.
	if err := os.Rename(f.root, f.root+"-away"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(newestCoversAge + time.Second)
	wantNewest("stale", f.listedNewest("Uploads", f.admin), "New/cover.jpg", "Old/cover.jpg")
	looks("stale", 3)
	wantNewest("unavailable", f.listedNewest("Uploads", f.admin))
	n.markChanged(f.id)
	f.listedNewest("Uploads", f.admin)
	looks("unavailable", 0)
	if err := os.Rename(f.root+"-away", f.root); err != nil {
		t.Fatal(err)
	}
	l, err := f.app.queries.GetLibrary(t.Context(), f.id)
	if err == nil {
		_, err = f.app.refreshLibraryAvailability(t.Context(), "test", l)
	}
	if err != nil {
		t.Fatal(err)
	}
	wantNewest("back", f.listedNewest("Uploads", f.admin), "New/cover.jpg", "Old/cover.jpg")

	checkAnswer(t, f.send("DELETE", "/libraries/"+f.lib.ID+"?deleteFiles=true", "", f.admin), 204, "")
	if len(n.libs) != 2 {
		t.Errorf("%d libraries known after a deletion, want 2", len(n.libs))
	}
}

// Verifies: FR-AUDIO-021 (The list does not wait for a slow share: it is
// answered while a look at a NAS hangs)
func TestListLibrariesDuringHangingLook(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	share := musicDir(t)
	newestTree(t, share, map[string][]byte{"cover.jpg": covJPEG(100)})
	entered, release := make(chan struct{}), make(chan struct{})
	hangs := false
	f.app.library.Timeout = time.Minute
	f.app.library.Mounts = shareAt(t, share, func() error {
		if hangs {
			entered <- struct{}{}
			<-release
		}
		return nil
	})
	nas := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Share", "nas_mount", share, `"expectedMountSource":"//nas/music"`), f.admin), 201)
	f.drain()
	n := f.newestCovers()
	f.listedNewest("Share", f.admin)
	hangs = true
	done := make(chan struct{})
	go func() { n.lookNext(t.Context()); close(done) }()
	<-entered
	hangs = false
	if got := f.listedNewest("Share", f.admin); got != nil {
		t.Errorf("newestCovers during the first look = %v", got)
	}
	expect(t, "anna", f.adminSub)
	close(release)
	<-done
	expect(t, "anna", f.adminSub, change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, nas.ID)})
	if got := f.listedNewest("Share", f.admin); !slices.Equal(got, itemIDsOf("cover.jpg")) {
		t.Errorf("newestCovers after the look = %v", got)
	}
}
