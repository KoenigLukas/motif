package httpapi

import (
	"testing"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/library"
)

// Verifies: FR-AUDIO-011 (supported only for files), FR-AUDIO-013 (no host
// path in the answer), FR-APP-016 (title and artist tags of probed files
// only, ADR 0096)
func TestLibraryFolderView(t *testing.T) {
	entries := []library.Entry{
		{ItemID: "Zg", Name: "sub", Type: library.EntryFolder, Rel: "/host/secret/sub"},
		{ItemID: "Zm9v", Name: "a.flac", Type: library.EntryFile, Rel: "/host/secret/a.flac"},
		{ItemID: "YmFy", Name: "b.txt", Type: library.EntryFile, Rel: "/host/secret/b.txt"},
		{ItemID: "YmF6", Name: "c.flac", Type: library.EntryFile, Rel: "/host/secret/c.flac"},
	}
	asked := 0
	v := libraryFolderView(openapi_types.UUID{}, nil, nil, false, library.SortDefault, entries, func(e library.Entry) library.FileProbe {
		asked++
		switch e.Name {
		case "a.flac":
			return library.FileProbe{Done: true, Supported: true, Tags: library.Tags{Title: "Song A", Artist: "Band"}}
		case "c.flac": // the probe budget ended before it
			return library.FileProbe{}
		}
		return library.FileProbe{Done: true}
	})
	if asked != 3 || len(v.Entries) != 4 {
		t.Fatalf("asked = %d, entries = %d", asked, len(v.Entries))
	}
	if e := v.Entries[1]; e.Title == nil || *e.Title != "Song A" || e.Artist == nil || *e.Artist != "Band" {
		t.Errorf("a.flac title, artist = %v, %v", e.Title, e.Artist)
	}
	if e := v.Entries[2]; e.Title != nil || e.Artist != nil {
		t.Error("an untagged file has a title or artist")
	}
	if e := v.Entries[3]; e.Supported != nil || e.Title != nil {
		t.Error("a file the probe did not reach has supported or a title")
	}
	if v.Entries[0].Supported != nil {
		t.Error("a folder has supported")
	}
	if s := v.Entries[1].Supported; s == nil || !*s {
		t.Error("a.flac not supported")
	}
	if s := v.Entries[2].Supported; s == nil || *s {
		t.Error("b.txt supported")
	}
	if v.FolderId != nil || v.ParentFolderId != nil {
		t.Error("root has folder or parent")
	}
}
