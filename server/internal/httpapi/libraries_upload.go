package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("uploadLibraryFile", "createLibraryFolder", "deleteLibraryItem")
}

// Writes into a library (FR-AUDIO-018, FR-AUDIO-019, FR-AUDIO-021, ADR 0063
// points 3 to 7): uploadLibraryFile, createLibraryFolder and
// deleteLibraryItem. The router has admitted the caller with Manage on the
// library (manage:library: no Use is 404, Use only 403). Every handler then
// runs the same gates in this order (writableLibrary): the library is read
// (404), a nas_mount library is refused with 409 library_read_only before
// anything is written (FR-AUDIO-015), the availability is refreshed (409
// library_unavailable). The write itself decides whether the root is
// writable (library.ErrReadOnly, 409 library_read_only). After a successful
// write one `library` change event goes to the library's audience.

func (e apiError) VisitUploadLibraryFileResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitCreateLibraryFolderResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteLibraryItemResponse(w http.ResponseWriter) error   { return e.write(w) }
func (a jsonCreated) VisitUploadLibraryFileResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}
func (a jsonCreated) VisitCreateLibraryFolderResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}
func (a noContent) VisitDeleteLibraryItemResponse(w http.ResponseWriter) error { return a.write(w) }

// defaultUploadIdle is the read deadline an upload renews before every read
// of its body (ADR 0063 point 5): a client that sends nothing for this long
// is given up, however long the whole body takes.
const defaultUploadIdle = 30 * time.Second

// uploadRetryAfter is the Retry-After of 429 rate_limited while the
// configured number of uploads is running.
const uploadRetryAfter = time.Second

// ProblemNotEmpty is the problem when deleteLibraryItem names a folder that
// still has entries (field itemId).
const ProblemNotEmpty = "not_empty"

var (
	errLibraryReadOnly = apiError{code: errcode.LibraryReadOnly, msg: "This library accepts no uploads, folders or removals."}
	errUploadRead      = apiError{code: errcode.InvalidRequest, msg: "The upload ended before its Content-Length was received."}
	errUploadTooLarge  = apiError{code: errcode.BodyTooLarge, msg: "The file is larger than the maximum upload size."}
	errUploadsBusy     = apiError{code: errcode.RateLimited, msg: "Too many uploads are running; try again shortly.", retryAfter: uploadRetryAfter}
	errImageName       = apiError{code: errcode.ItemUnsupported, msg: "An image is accepted only as a folder image named cover, folder or front (.jpg, .jpeg or .png)."}
)

// uploadSlots counts the running uploads of one server (library.
// upload_max_concurrent). The zero value is ready.
type uploadSlots struct {
	mu      sync.Mutex
	running int
}

// acquire takes a slot when fewer than limit uploads run; the caller
// releases it on every path.
func (u *uploadSlots) acquire(limit int) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running >= limit {
		return false
	}
	u.running++
	return true
}

func (u *uploadSlots) release() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running--
}

// deadlineWarnOnce limits the warning about a missing read deadline to one
// per process.
var deadlineWarnOnce sync.Once

// uploadAnswerWindow bounds writing the answer once an upload body is read.
const uploadAnswerWindow = 30 * time.Second

// uploadBody reads an upload's body. Before every read it renews the
// connection's read deadline by idle (a rolling deadline instead of one for
// the whole body, ADR 0063 point 5); at the end of the body it clears it
// again, so the time Commit takes is not cut short by a deadline on the
// connection that a background read of net/http would hit. It keeps the
// first bytes for the image check and the first read error.
type uploadBody struct {
	r  io.Reader
	rc *http.ResponseController // nil once the deadline is not supported
	// noDeadline, when set, is called once when the writer chain turns out
	// to have no read deadline.
	noDeadline func()
	idle       time.Duration
	head       [8]byte
	headN      int
	writeFree  bool // the server-wide write deadline was lifted
	readErr    error
}

func (b *uploadBody) Read(p []byte) (int, error) {
	if b.rc != nil {
		if !b.writeFree {
			// The upload may outlast requests.write_timeout, which counts from
			// the request headers; the answer gets its own window at the end.
			b.writeFree = true
			_ = b.rc.SetWriteDeadline(time.Time{})
		}
		if err := b.rc.SetReadDeadline(time.Now().Add(b.idle)); err != nil {
			b.rc = nil // not supported by this writer: no deadline
			if b.noDeadline != nil {
				b.noDeadline()
			}
		}
	}
	n, err := b.r.Read(p)
	if b.headN < len(b.head) {
		b.headN += copy(b.head[b.headN:], p[:n])
	}
	switch {
	case errors.Is(err, io.EOF):
		if b.rc != nil {
			_ = b.rc.SetReadDeadline(time.Time{})
			_ = b.rc.SetWriteDeadline(time.Now().Add(uploadAnswerWindow))
		}
	case err != nil:
		b.readErr = err
	}
	return n, err //nolint:wrapcheck // io.Copy expects the reader's own errors
}

// writableLibrary runs the gates every write shares (see the top of the
// file). ok is false with the answer to return.
func (s *appServer) writableLibrary(ctx context.Context, op string, id openapi_types.UUID) (db.AudioLibrary, *library.Root, apiError, bool) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return db.AudioLibrary{}, nil, errUnauthenticated, false
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	l, aerr, ok := s.loadLibrary(dctx, s.queries, op, pgtype.UUID{Bytes: id, Valid: true})
	cancel()
	if !ok {
		return l, nil, aerr, false
	}
	if l.Kind == string(library.KindNASMount) {
		return l, nil, errLibraryReadOnly, false
	}
	l, err := s.refreshLibraryAvailability(ctx, op, l)
	switch {
	case errors.Is(err, errLibraryGone):
		return l, nil, errLibraryNotFound, false
	case err != nil:
		return l, nil, s.storeFailure(ctx, op, err), false
	case l.Availability != string(appapi.LibraryAvailabilityAvailable):
		return l, nil, errLibraryUnavailable, false
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not usable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return l, nil, errLibraryUnavailable, false
	}
	return l, root, apiError{}, true
}

// libraryWriteFailure maps an error of a library write to its answer.
// nameField is the details.fields entry of an invalid name ("name" for the
// query parameter, "/name" for a body member); missing is the 404 of an
// item that is not there. A client that went away gets 400
// invalid_request, which nobody reads. The text goes only to the log.
func (s *appServer) libraryWriteFailure(ctx context.Context, op, nameField string, missing apiError, err error) apiError {
	switch {
	case errors.Is(err, library.ErrInvalidName):
		return fieldErrors(errcode.ValidationFailed, "The name must be one path segment without control characters or a leading dot, and at most 255 bytes, 960 with its folder.",
			FieldProblem{Field: nameField, Problem: ProblemInvalidFormat})
	case errors.Is(err, library.ErrUnsupportedContent):
		return apiError{code: errcode.ItemUnsupported, msg: "The file is neither audio in the supported format nor a JPEG or PNG image."}
	case errors.Is(err, library.ErrNameTaken):
		return apiError{code: errcode.NameTaken, msg: "An entry with this name already exists in the folder."}
	case errors.Is(err, library.ErrReadOnly):
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not writable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return errLibraryReadOnly
	case errors.Is(err, library.ErrNotEmpty):
		return fieldErrors(errcode.ValidationFailed, "The folder is not empty.", FieldProblem{Field: "itemId", Problem: ProblemNotEmpty})
	case errors.Is(err, library.ErrTooLarge):
		return errUploadTooLarge
	case errors.Is(err, library.ErrStorageFull):
		s.log.LogAttrs(ctx, slog.LevelWarn, "library storage full",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return apiError{code: errcode.StorageFull, msg: "The library's storage is too full for this upload."}
	case errors.Is(err, library.ErrUnavailable):
		s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return errLibraryUnavailable
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrNotFolder):
		return missing
	case ctx.Err() != nil:
		return apiError{code: errcode.InvalidRequest, msg: "The request was cancelled."}
	}
	return s.storageFailure(ctx, op, err)
}

// publishWrite publishes the `library` change event of a committed write,
// also when the client has gone meanwhile.
func (s *appServer) publishWrite(ctx context.Context, op string, l db.AudioLibrary) {
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	s.publishLibraryEvent(ectx, op, l.ID, l.Published, l.Enabled)
}

// isOctetStream reports whether the single Content-Type header names
// application/octet-stream.
func isOctetStream(values []string) bool {
	if len(values) != 1 {
		return false
	}
	mt, _, err := mime.ParseMediaType(values[0])
	return err == nil && mt == "application/octet-stream"
}

// UploadLibraryFile stores one file in a library folder (uploadLibraryFile;
// FR-AUDIO-018, FR-AUDIO-021, NFR-SEC-001). After the shared gates: the
// name and folder (400 validation_failed field name, 404), then the body's
// headers (the router left them to this handler, rawBodyOperations):
// Content-Type application/octet-stream (400 invalid_content_type), a
// Content-Length (400 invalid_request) within upload_max_file_bytes (413
// body_too_large, before any byte is read), then a free upload slot (429
// rate_limited). The body streams into a hidden temporary file under a
// rolling read deadline; a body that ends early, stalls or is cut off
// leaves nothing and answers 400 invalid_request. Audio is stored with role
// audio; an image only under a folder image name (cover, folder, front),
// with role cover, since the folder image is no library entry (ADR 0064
// point 6) and any other image would be stored but never shown.
func (s *appServer) UploadLibraryFile(ctx context.Context, req appapi.UploadLibraryFileRequestObject) (appapi.UploadLibraryFileResponseObject, error) {
	const op = "uploadLibraryFile"
	rb, ok := rawBodyFrom(ctx)
	if !ok {
		return s.storageFailure(ctx, op, errors.New("the router passed no raw body")), nil
	}
	l, root, aerr, ok := s.writableLibrary(ctx, op, req.LibraryId)
	if !ok {
		return aerr, nil
	}
	name := req.Params.Name
	folderRel := ""
	if req.Params.FolderId != nil {
		rel, err := library.DecodeItemID(*req.Params.FolderId)
		if err != nil {
			return errFolderNotFound, nil
		}
		folderRel = rel
	}
	if _, err := library.ChildRel(folderRel, name); err != nil {
		return s.libraryWriteFailure(ctx, op, "name", errFolderNotFound, err), nil
	}

	if !isOctetStream(rb.contentType) {
		return apiError{code: errcode.InvalidContentType, msg: "The upload body must be application/octet-stream."}, nil
	}
	if rb.length < 0 {
		return apiError{code: errcode.InvalidRequest, msg: "An upload needs a Content-Length."}, nil
	}
	maxBytes := s.upload.MaxFileBytes
	if maxBytes > 0 && rb.length > maxBytes {
		return errUploadTooLarge, nil
	}
	limit := s.upload.MaxConcurrent
	if limit <= 0 {
		limit = config.DefaultUploadMaxConcurrent
	}
	if !s.uploads.acquire(limit) {
		return errUploadsBusy, nil
	}
	defer s.uploads.release()

	u, err := root.BeginUpload(ctx, folderRel, name, library.UploadOptions{MaxBytes: maxBytes, MinFreeBytes: s.upload.MinFreeBytes, Size: rb.length})
	if err != nil {
		return s.libraryWriteFailure(ctx, op, "name", errFolderNotFound, err), nil
	}
	defer u.Abort()
	src := req.Body
	if src == nil {
		src = http.NoBody
	}
	idle := s.uploadIdle
	if idle <= 0 {
		idle = defaultUploadIdle
	}
	body := &uploadBody{r: src, rc: rb.controller, idle: idle, noDeadline: func() {
		deadlineWarnOnce.Do(func() {
			s.log.LogAttrs(ctx, slog.LevelWarn, "upload read deadline not supported by the response writer; stalled uploads are not cut off",
				slog.String("operation", op))
		})
	}}
	n, err := io.Copy(u, body)
	switch {
	case body.readErr != nil:
		s.log.LogAttrs(ctx, slog.LevelInfo, "upload interrupted",
			slog.String("operation", op), slog.Int64("received", n), slog.String("reason", body.readErr.Error()))
		return errUploadRead, nil
	case err != nil:
		return s.libraryWriteFailure(ctx, op, "name", errFolderNotFound, err), nil
	case n != rb.length:
		return errUploadRead, nil
	case library.ImageType(body.head[:body.headN]) != "" && !library.IsFolderImageName(name):
		return errImageName, nil
	}
	res, err := u.Commit(ctx)
	if err != nil {
		return s.libraryWriteFailure(ctx, op, "name", errFolderNotFound, err), nil
	}
	role := appapi.LibraryUploadRoleAudio
	if res.Class == library.ClassImage {
		role = appapi.LibraryUploadRoleCover
	}
	s.newest.markChanged(l.ID)
	s.music.markChanged(l.ID)
	s.publishWrite(ctx, op, l)
	return jsonCreated{body: appapi.UploadLibraryFile201JSONResponse{ItemId: res.Entry.ItemID, Name: res.Entry.Name, Role: role}}, nil
}

// CreateLibraryFolder creates one folder (createLibraryFolder,
// FR-AUDIO-019): in the root when parentFolderId is null, else in that
// folder (404 when it is not one). The name follows the rules of the upload
// (400 validation_failed field /name); an existing entry is 409 name_taken.
func (s *appServer) CreateLibraryFolder(ctx context.Context, req appapi.CreateLibraryFolderRequestObject) (appapi.CreateLibraryFolderResponseObject, error) {
	const op = "createLibraryFolder"
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /name.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	l, root, aerr, ok := s.writableLibrary(ctx, op, req.LibraryId)
	if !ok {
		return aerr, nil
	}
	parentRel := ""
	if req.Body.ParentFolderId != nil {
		rel, err := library.DecodeItemID(*req.Body.ParentFolderId)
		if err != nil {
			return errFolderNotFound, nil
		}
		parentRel = rel
	}
	entry, err := root.MakeFolder(ctx, parentRel, req.Body.Name)
	if err != nil {
		return s.libraryWriteFailure(ctx, op, "/name", errFolderNotFound, err), nil
	}
	s.newest.markChanged(l.ID)
	s.music.markChanged(l.ID)
	s.publishWrite(ctx, op, l)
	modified := s.now().UTC()
	return jsonCreated{body: appapi.CreateLibraryFolder201JSONResponse{
		ItemId: entry.ItemID, Name: entry.Name, Type: appapi.LibraryEntryTypeFolder, ModifiedAt: &modified,
	}}, nil
}

// validItemIDParam reports whether a path item ID has the form of the
// contract's ItemId; a malformed one is 400 invalid_request like a malformed
// UUID ("Request rules").
func validItemIDParam(id string) bool {
	return len(id) <= library.MaxItemIDLen && appapi.RuleItemId.MatchString(id)
}

// DeleteLibraryItem removes one file, folder image included, or one empty
// folder (deleteLibraryItem, FR-AUDIO-019, ADR 0063 point 7). It holds the
// library's row lock (LockLibrary) while it checks the queues and removes,
// so a file start or queue append (FOR SHARE) cannot queue the file in
// between: a file a queue references is 409 library_in_use naming the
// session; a folder with entries is 400 validation_failed field itemId. The
// item is removed from the saved order of its folder, a deleted folder's own
// saved order too, in the same transaction.
func (s *appServer) DeleteLibraryItem(ctx context.Context, req appapi.DeleteLibraryItemRequestObject) (appapi.DeleteLibraryItemResponseObject, error) {
	const op = "deleteLibraryItem"
	if !validItemIDParam(req.ItemId) {
		return apiError{code: errcode.InvalidRequest, msg: "A path, query or header parameter is malformed."}, nil
	}
	l, root, aerr, ok := s.writableLibrary(ctx, op, req.LibraryId)
	if !ok {
		return aerr, nil
	}
	rel, err := library.DecodeItemID(req.ItemId)
	if err != nil {
		return errItemNotFound, nil
	}
	if s.pool == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout+s.checkTimeout())
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	if _, err := q.LockLibrary(dctx, l.ID); errors.Is(err, pgx.ErrNoRows) {
		return errLibraryNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	// Item IDs are canonical (strict decoding), so req.ItemId is the ID a
	// queue stored for this path.
	switch session, err := q.LibraryItemQueueSession(dctx, db.LibraryItemQueueSessionParams{ID: l.ID, ItemRef: req.ItemId}); {
	case err == nil:
		e := apiError{code: errcode.LibraryInUse, msg: "A queue still references this file."}
		// details.sessionId only for a caller with Use on the session's
		// origin (common.yaml ErrorDetails.sessionId, FR-GRP-004, as busyCheck).
		c, _ := CallerFrom(ctx)
		p, err := q.GetPlaybackSession(dctx, session)
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		use, err := canUseOrigin(dctx, q, c, playback.SessionOrigin(p.PlaybackSession.OriginSpeakerID, p.PlaybackSession.OriginRoomID, p.PlaybackSession.OriginGroupID))
		if err != nil {
			return s.storeFailure(ctx, op, err), nil
		}
		if use {
			sid := store.UUIDOf(session)
			e.sessionID = &sid
		}
		return e, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return s.storeFailure(ctx, op, err), nil
	}
	err = root.RemoveFile(dctx, rel)
	if errors.Is(err, library.ErrNotFile) {
		err = root.RemoveFolder(dctx, rel)
	}
	if err != nil {
		return s.libraryWriteFailure(ctx, op, "itemId", errItemNotFound, err), nil
	}
	// The item leaves the saved order of its folder, and a deleted folder
	// its own (FR-AUDIO-020). Names in a saved order that are no entry are
	// ignored on read, so a failure here only leaves harmless rows.
	if err := q.PruneLibraryItemOrder(dctx, db.PruneLibraryItemOrderParams{LibraryID: l.ID, ItemRef: req.ItemId}); err != nil {
		s.storeFailure(ctx, op+" order", err)
	}
	if err := tx.Commit(dctx); err != nil {
		// The item is gone already; the lock only guarded the check.
		s.storeFailure(ctx, op+" commit", err)
	}
	s.newest.markChanged(l.ID)
	s.music.markChanged(l.ID)
	s.publishWrite(ctx, op, l)
	return noContent{}, nil
}
