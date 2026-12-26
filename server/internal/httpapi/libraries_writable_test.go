package httpapi

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-AUDIO-015 (writable is always false for a nas_mount and while
// unavailable), FR-AUDIO-014 (canUpload needs a writable server_folder and
// Manage; serverCreated and writable are administrator-only)
func TestLibraryWritableRules(t *testing.T) {
	ctx := t.Context()
	// A nil root would panic if it were asked: neither case reaches it.
	for _, tc := range []struct{ kind string }{{"nas_mount"}, {"server_folder"}} {
		avail := tc.kind == "nas_mount" // nas_mount available, server_folder not
		if got, err := libraryWritable(ctx, nil, tc.kind, avail); got || err != nil {
			t.Errorf("%s available=%v: writable = %v, %v; want false", tc.kind, avail, got, err)
		}
	}

	folder := db.AudioLibrary{Kind: "server_folder", Writable: true, ServerCreated: true}
	nas := db.AudioLibrary{Kind: "nas_mount", Writable: true}
	if v := libraryView(folder, true); !v.CanUpload || v.ServerCreated == nil || !*v.ServerCreated || v.Writable == nil || !*v.Writable {
		t.Errorf("admin view = %+v", v)
	}
	if v := libraryView(nas, true); v.CanUpload {
		t.Error("a nas_mount offers upload")
	}
	if v := readerLibraryView(folder, true); !v.CanUpload || v.ServerCreated != nil || v.Writable != nil {
		t.Errorf("manage holder view = %+v", v)
	}
	if v := readerLibraryView(folder, false); v.CanUpload {
		t.Error("a Use-only reader can upload")
	}
	if v := readerLibraryView(db.AudioLibrary{Kind: "server_folder"}, true); v.CanUpload {
		t.Error("a read-only library offers upload")
	}
}
