package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("browseLibrary")
}

// browseLibrary lists one folder of a library (FR-AUDIO-003, FR-AUDIO-011,
// FR-AUDIO-013, FR-AUDIO-015). The router has applied use:library.

func (e apiError) VisitBrowseLibraryResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitBrowseLibraryResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

var errLibraryUnavailable = apiError{code: errcode.LibraryUnavailable, msg: "The library is not available right now."}

// libraryFolderView maps the entries of a listing to the LibraryFolder
// answer. probe is a file's probe result: whether it is in the input profile
// and its title and artist tags (ADR 0096), all omitted when the probe did
// not reach it (Done false); it is not asked for a folder. Neither Entry.Rel
// nor a host path is copied.
func libraryFolderView(libraryID openapi_types.UUID, folderID, parentID *string, custom bool, sort library.Sort, entries []library.Entry, probe func(library.Entry) library.FileProbe) appapi.LibraryFolder {
	order := appapi.LibraryFolderOrderName
	if custom {
		order = appapi.LibraryFolderOrderCustom
	}
	out := appapi.LibraryFolder{LibraryId: libraryID, Order: order, Sort: appapi.LibrarySort(sort), Entries: make([]appapi.LibraryEntry, 0, len(entries))}
	out.FolderId, out.ParentFolderId = folderID, parentID
	for _, e := range entries {
		item := appapi.LibraryEntry{ItemId: e.ItemID, Name: e.Name, Type: appapi.LibraryEntryType(e.Type)}
		if !e.ModifiedAt.IsZero() {
			m := e.ModifiedAt.UTC()
			item.ModifiedAt = &m
		}
		if e.Type == library.EntryFile {
			if p := probe(e); p.Done {
				item.Supported = &p.Supported
				item.Title, item.Artist = optionalText(p.Tags.Title), optionalText(p.Tags.Artist)
			}
		}
		out.Entries = append(out.Entries, item)
	}
	return out
}

// parentItemID is the item ID of the parent folder of the folder at rel;
// nil when the parent is the root.
func parentItemID(rel string) *string {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return nil
	}
	id, ok := library.EncodeItemID(dir)
	if !ok {
		return nil
	}
	return &id
}

// BrowseLibrary lists the direct entries of a folder (browseLibrary).
// The router has admitted the caller with Use on the library (use:library,
// D-176): administrators and grant holders browse any library, readers
// through publication a published and enabled one; everyone else got 404.
// Availability is refreshed next (ADR 0054): a library that is not
// available answers 409 library_unavailable, also to a reader whose library
// turned unavailable since it was listed, because it was readable a moment
// ago.
func (s *appServer) BrowseLibrary(ctx context.Context, req appapi.BrowseLibraryRequestObject) (appapi.BrowseLibraryResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	const op = "browseLibrary"
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	l, aerr, ok := s.loadLibrary(dctx, s.queries, op, pgtype.UUID{Bytes: req.LibraryId, Valid: true})
	cancel()
	if !ok {
		return aerr, nil
	}

	sort, aerr, ok := parseSort(req.Params.Sort)
	if !ok {
		return aerr, nil
	}
	// Decode the folder first: a bad ID needs no file access.
	folderRel := ""
	var folderID *string
	if req.Params.FolderId != nil {
		rel, err := library.DecodeItemID(*req.Params.FolderId)
		if err != nil {
			return errLibraryNotFound, nil
		}
		folderRel, folderID = rel, req.Params.FolderId
	}

	l, err := s.refreshLibraryAvailability(ctx, op, l)
	switch {
	case errors.Is(err, errLibraryGone):
		return errLibraryNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, op, err), nil
	}
	if l.Availability != string(appapi.LibraryAvailabilityAvailable) {
		return errLibraryUnavailable, nil
	}

	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not usable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return errLibraryUnavailable, nil
	}
	view, aerr, ok := s.folderView(ctx, op, l, root, folderRel, folderID, sort)
	if !ok {
		return aerr, nil
	}
	return jsonOK{body: appapi.BrowseLibrary200JSONResponse(view)}, nil
}

// folderView reads one folder and renders it in sort (browseLibrary and the
// answer of setLibraryFolderOrder): the entries in that order with
// `supported` of the files probed, the folder's `order` custom whenever a
// saved order exists.
func (s *appServer) folderView(ctx context.Context, op string, l db.AudioLibrary, root *library.Root, folderRel string, folderID *string, sort library.Sort) (appapi.LibraryFolder, apiError, bool) {
	listing, err := root.ListFolder(ctx, folderRel)
	entries := listing.Entries
	if err != nil {
		return appapi.LibraryFolder{}, s.libraryReadFailure(ctx, op, err), false
	}
	saved, err := s.savedOrder(ctx, l.ID, folderRef(folderID))
	if err != nil {
		return appapi.LibraryFolder{}, s.storeFailure(ctx, op, err), false
	}
	saved = presentSavedOrder(saved, entries)
	entries = library.SortEntries(entries, sort, saved)
	// One bounded call probes the files in order. Files left when the probe
	// budget ends keep `supported` omitted; that is no unavailability. A file
	// that did not change since an earlier listing is not read again.
	var files []library.Entry
	for _, e := range entries {
		if e.Type == library.EntryFile {
			files = append(files, e)
		}
	}
	probed, err := root.ProbeEntries(ctx, files)
	if err != nil {
		return appapi.LibraryFolder{}, s.libraryReadFailure(ctx, op, err), false
	}
	byRel := make(map[string]library.FileProbe, len(files))
	unreadable, skipped := 0, 0
	for i, e := range files {
		byRel[e.Rel] = probed[i]
		switch {
		case !probed[i].Done:
			skipped++
		case probed[i].Err != nil:
			unreadable++
		}
	}
	if unreadable > 0 || skipped > 0 {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library files not fully probed",
			slog.String("operation", op), slog.Int("unreadable", unreadable), slog.Int("not_probed", skipped))
	}
	view := libraryFolderView(openapi_types.UUID(l.ID.Bytes), folderID, nil, len(saved) > 0, sort, entries, func(e library.Entry) library.FileProbe {
		return byRel[e.Rel]
	})
	if folderRel != "" {
		view.ParentFolderId = parentItemID(folderRel)
	}
	// Covers within their time (FR-AUDIO-021, ADR 0158); a file the probe
	// found unsupported has none.
	covers := newListingCoverFinder(root, s.checkTimeout(), s.coverNow)
	covers.keepImage(folderRel, listing.Image, listing.HasImage)
	addCovers(ctx, s.log, covers, folderRel, entries, &view, func(e library.Entry) bool {
		p, probedFile := byRel[e.Rel]
		return probedFile && p.Done && !p.Supported
	})
	return view, apiError{}, true
}

// presentSavedOrder keeps the saved-order rows of a folder that name an
// entry of this listing, so `order` is custom only while a saved row names a
// present entry (FEAT-024). A listing never writes: a row whose entry is
// missing (removed outside motif, or hidden by a glitch for one listing) stays
// and is ignored, and its position is back when the entry reappears. Saving an
// order replaces the folder's rows, and removing an entry through the API
// deletes its row.
func presentSavedOrder(saved []string, entries []library.Entry) []string {
	if len(saved) == 0 {
		return saved
	}
	listed := make(map[string]bool, len(entries))
	for _, e := range entries {
		listed[e.ItemID] = true
	}
	var kept []string
	for _, ref := range saved {
		if listed[ref] {
			kept = append(kept, ref)
		}
	}
	return kept
}

// libraryReadFailure maps an error of package library to the answer: an
// unavailable root is 409, an item that is missing, outside the root or not
// a folder is 404, the end of ctx and anything else a store-style failure.
// The text goes only to the log.
func (s *appServer) libraryReadFailure(ctx context.Context, op string, err error) apiError {
	switch {
	case errors.Is(err, library.ErrUnavailable):
		s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return errLibraryUnavailable
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrNotFolder):
		return errFolderNotFound
	}
	return s.storeFailure(ctx, op, err)
}

// errFolderNotFound: the folder does not exist in this library.
var errFolderNotFound = apiError{code: errcode.NotFound, msg: "No folder in this library has this ID."}
