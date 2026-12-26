package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("setLibraryFolderOrder")
}

// The saved order of a folder and the sorts (FR-AUDIO-020, DR-AUDIO-004,
// ADR 0063). The order is the server's own data in library_folder_order, so
// setLibraryFolderOrder works for every library kind, read-only and NAS
// libraries included, and is not refused as a write into the folder.

func (e apiError) VisitSetLibraryFolderOrderResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitSetLibraryFolderOrderResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// ProblemNotInFolder is the problem when an itemIds member is no listed
// entry of the folder (field /itemIds).
const ProblemNotInFolder = "not_in_folder"

// parseSort reads the optional sort parameter: absent is default; a value
// outside the enum is 400 invalid_request.
func parseSort(p *appapi.LibrarySort) (library.Sort, apiError, bool) {
	if p == nil {
		return library.SortDefault, apiError{}, true
	}
	if s := library.Sort(*p); s.Valid() {
		return s, apiError{}, true
	}
	return "", apiError{code: errcode.InvalidRequest, msg: "A path, query or header parameter is malformed."}, false
}

// folderRef is the folder_ref of a folder item ID: empty for the root.
func folderRef(folderID *string) string {
	if folderID == nil {
		return ""
	}
	return *folderID
}

// savedOrder reads the saved order of a folder: the item IDs in position
// order, empty when the folder has none.
func (s *appServer) savedOrder(ctx context.Context, libID pgtype.UUID, folderRef string) ([]string, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	refs, err := s.queries.GetLibraryFolderOrder(dctx, db.GetLibraryFolderOrderParams{LibraryID: libID, FolderRef: folderRef})
	if err != nil {
		return nil, err //nolint:wrapcheck // callers pass it to storeFailure
	}
	return refs, nil
}

// SetLibraryFolderOrder saves or resets the manual order of one folder
// (setLibraryFolderOrder; FR-AUDIO-020, DR-AUDIO-004). The router has
// admitted a caller with Manage (manage:library). Then: the folder ID (404),
// the availability (409 library_unavailable), the folder read (404 when it
// is none, 409 when unreadable), and the members (400 validation_failed
// field /itemIds: duplicate for an ID named twice, not_in_folder for one
// that is not a listed entry of the folder). An empty list deletes the saved
// order. The change holds the library's row lock, then one `library` event
// goes out and the folder is answered in its default order.
func (s *appServer) SetLibraryFolderOrder(ctx context.Context, req appapi.SetLibraryFolderOrderRequestObject) (appapi.SetLibraryFolderOrderResponseObject, error) {
	const op = "setLibraryFolderOrder"
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /itemIds.", FieldProblem{Field: "/itemIds", Problem: ProblemRequired}), nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	l, aerr, ok := s.loadLibrary(dctx, s.queries, op, pgtype.UUID{Bytes: req.LibraryId, Valid: true})
	cancel()
	if !ok {
		return aerr, nil
	}
	folderRel := ""
	if req.Body.FolderId != nil {
		rel, err := library.DecodeItemID(*req.Body.FolderId)
		if err != nil {
			return errFolderNotFound, nil
		}
		folderRel = rel
	}
	l, err := s.refreshLibraryAvailability(ctx, op, l)
	switch {
	case errors.Is(err, errLibraryGone):
		return errLibraryNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, op, err), nil
	case l.Availability != string(appapi.LibraryAvailabilityAvailable):
		return errLibraryUnavailable, nil
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		return errLibraryUnavailable, nil
	}
	entries, err := root.List(ctx, folderRel)
	if err != nil {
		return s.libraryReadFailure(ctx, op, err), nil
	}
	if aerr, ok := validateOrderMembers(req.Body.ItemIds, entries); !ok {
		return aerr, nil
	}

	ref := folderRef(req.Body.FolderId)
	tctx, tcancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer tcancel()
	tx, err := s.pool.Begin(tctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, tctx)
	q := s.queries.WithTx(tx)
	if _, err := q.LockLibrary(tctx, l.ID); errors.Is(err, pgx.ErrNoRows) {
		return errLibraryNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := q.DeleteLibraryFolderOrder(tctx, db.DeleteLibraryFolderOrderParams{LibraryID: l.ID, FolderRef: ref}); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if len(req.Body.ItemIds) > 0 {
		if err := q.InsertLibraryFolderOrder(tctx, db.InsertLibraryFolderOrderParams{LibraryID: l.ID, FolderRef: ref, ItemRefs: req.Body.ItemIds}); err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
	}
	if err := tx.Commit(tctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	s.publishWrite(ctx, op, l)

	view, aerr, ok := s.folderView(ctx, op, l, root, folderRel, req.Body.FolderId, library.SortDefault)
	if !ok {
		return aerr, nil
	}
	return jsonOK{body: appapi.SetLibraryFolderOrder200JSONResponse(view)}, nil
}

// validateOrderMembers checks the itemIds of an order against the listed
// entries of the folder: each once, each a direct entry (the folder image
// and hidden names are not listed, so they are refused).
func validateOrderMembers(ids []string, entries []library.Entry) (apiError, bool) {
	listed := make(map[string]bool, len(entries))
	for _, e := range entries {
		listed[e.ItemID] = true
	}
	seen := make(map[string]bool, len(ids))
	var problems []FieldProblem
	var dup, missing bool
	for _, id := range ids {
		switch {
		case seen[id]:
			if !dup {
				problems = append(problems, FieldProblem{Field: "/itemIds", Problem: ProblemDuplicate})
			}
			dup = true
		case !listed[id]:
			if !missing {
				problems = append(problems, FieldProblem{Field: "/itemIds", Problem: ProblemNotInFolder})
			}
			missing = true
		}
		seen[id] = true
	}
	if len(problems) == 0 {
		return apiError{}, true
	}
	return fieldErrors(errcode.ValidationFailed, "itemIds must name each direct entry of the folder at most once.", problems...), false
}
