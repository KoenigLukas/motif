package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
)

func init() {
	implementApp("getLibraryCover")
}

// Covers (FR-AUDIO-021, ADR 0064): resolving the cover of folders and files
// for listings and queue snapshots (coverFinder), and getLibraryCover, which
// serves the image a coverItemId stands for.

// Bounds of the cover lookups. A step is one directory read (a folder image
// lookup or a folder's file list) or one opened audio file (the embedded
// picture locator reads at most library.MaxPictureScanBytes of it). An
// entry the steps do not reach has no cover; a later request may reach it.
const (
	// listingCoverSteps bounds one browseLibrary or setLibraryFolderOrder
	// answer: with a folder image the folder's files cost nothing but the
	// one lookup, so 500 files in a folder with an image are covered.
	listingCoverSteps = 48
	// queueCoverSteps bounds the snapshot of one start or append.
	queueCoverSteps = 100
	// maxCoverFileTries is how many audio files, in name order, are opened
	// to find the embedded picture of a folder that has no image.
	maxCoverFileTries = 3
	// coverChunk is the size of one bounded read while serving a cover.
	coverChunk = 64 << 10
	// queueCoverDeadline is the overall time of the queue cover lookups, half
	// the default library timeout like Root.ProbeFiles, so a slow share does
	// not hold up the start; the items left get their cover later.
	queueCoverDeadline = library.DefaultCheckTimeout / 2
)

// coverFinder resolves covers below one root within a step budget, caching
// what it found so a folder and its files share the work.
type coverFinder struct {
	root  *library.Root
	steps int
	// deadline, when not zero, ends the lookups once now() reaches it.
	deadline time.Time
	now      func() time.Time
	imgs     map[string]coverImage
	pics     map[string]bool
}

type coverImage struct {
	id string
	ok bool
}

func newCoverFinder(root *library.Root, steps int) *coverFinder {
	return &coverFinder{root: root, steps: steps, imgs: map[string]coverImage{}, pics: map[string]bool{}}
}

func (c *coverFinder) spend() bool {
	if !c.deadline.IsZero() && !c.now().Before(c.deadline) {
		c.steps = 0
	}
	if c.steps <= 0 {
		return false
	}
	c.steps--
	return true
}

// stop ends the lookups after an error that is no property of one item.
func (c *coverFinder) stop(ctx context.Context, err error) bool {
	if errors.Is(err, library.ErrUnavailable) || ctx.Err() != nil {
		c.steps = 0
		return true
	}
	return false
}

// folderRelOf is the folder of the item at rel ("" for the root).
func folderRelOf(rel string) string {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// image is the item ID of the folder image of the folder at folderRel.
func (c *coverFinder) image(ctx context.Context, folderRel string) (string, bool) {
	if r, done := c.imgs[folderRel]; done {
		return r.id, r.ok
	}
	if !c.spend() {
		return "", false
	}
	img, ok, err := c.root.FindFolderImage(ctx, folderRel)
	if err != nil {
		c.stop(ctx, err)
		return "", false
	}
	r := coverImage{ok: ok}
	if ok {
		r.id = img.Entry.ItemID
	}
	c.imgs[folderRel] = r
	return r.id, r.ok
}

// embedded reports whether the file at rel has an embedded picture.
func (c *coverFinder) embedded(ctx context.Context, rel string) bool {
	if v, done := c.pics[rel]; done {
		return v
	}
	if !c.spend() {
		return false
	}
	_, ok, err := c.root.EmbeddedPicture(ctx, rel)
	if err != nil && c.stop(ctx, err) {
		return false
	}
	c.pics[rel] = ok && err == nil
	return c.pics[rel]
}

// fileCover is the cover of the file at rel: its folder's image, otherwise
// its own embedded picture (itemID is the file's own item ID); "" for none.
func (c *coverFinder) fileCover(ctx context.Context, rel, itemID string) string {
	if id, ok := c.image(ctx, folderRelOf(rel)); ok {
		return id
	}
	if c.embedded(ctx, rel) {
		return itemID
	}
	return ""
}

// isAudioName reports whether name has the extension of a format whose
// embedded picture the locator reads (MP3, FLAC, MP4 audio) or that the player plays.
func isAudioName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3", ".flac", ".m4a", ".m4b", ".mp4", ".wav", ".ogg", ".opus", ".aac":
		return true
	}
	return false
}

// firstEmbedded is the first of the files, in the order given, with an
// embedded picture, trying at most maxCoverFileTries of them.
func (c *coverFinder) firstEmbedded(ctx context.Context, files []library.Entry) string {
	tried := 0
	for _, e := range files {
		if e.Type != library.EntryFile {
			continue
		}
		if !isAudioName(e.Rel) {
			continue // scans and booklets do not use up the tries
		}
		if tried == maxCoverFileTries || c.steps <= 0 {
			break
		}
		tried++
		if c.embedded(ctx, e.Rel) {
			return e.ItemID
		}
	}
	return ""
}

// folderCover is the cover of the folder at folderRel whose listed entries
// are given (any order): its image, otherwise the embedded picture of the
// first file in name order that has one. kind is image or embedded; "" id
// for none.
func (c *coverFinder) folderCover(ctx context.Context, folderRel string, entries []library.Entry) (string, appapi.LibraryFolderCoverKind) {
	if id, ok := c.image(ctx, folderRel); ok {
		return id, appapi.Image
	}
	if id := c.firstEmbedded(ctx, library.SortEntries(entries, library.SortName, nil)); id != "" {
		return id, appapi.Embedded
	}
	return "", ""
}

// subfolderCover is folderCover for a folder that is not listed yet.
func (c *coverFinder) subfolderCover(ctx context.Context, folderRel string) string {
	if id, ok := c.image(ctx, folderRel); ok {
		return id
	}
	if c.steps <= 0 || !c.spend() {
		return ""
	}
	files, err := c.root.ListFolderFiles(ctx, folderRel)
	if err != nil {
		c.stop(ctx, err)
		return ""
	}
	return c.firstEmbedded(ctx, library.SortEntries(files, library.SortName, nil))
}

// addCovers sets the cover of the folder and of its entries in the listing
// (view.Entries is in the order of entries). probed tells for a file
// whether the probe found it unsupported (such a file has no cover).
func addCovers(ctx context.Context, c *coverFinder, folderRel string, entries []library.Entry, view *appapi.LibraryFolder, unsupported func(library.Entry) bool) {
	var files []library.Entry
	for _, e := range entries {
		if e.Type == library.EntryFile && !unsupported(e) {
			files = append(files, e)
		}
	}
	if id, kind := c.folderCover(ctx, folderRel, files); id != "" {
		view.CoverItemId, view.CoverKind = &id, &kind
	}
	for i, e := range entries {
		var id string
		switch {
		case e.Type == library.EntryFolder:
			id = c.subfolderCover(ctx, e.Rel)
		case !unsupported(e):
			id = c.fileCover(ctx, e.Rel, e.ItemID)
		}
		if id != "" {
			view.Entries[i].CoverItemId = &id
		}
	}
}

// queueCovers sets the cover reference of the queue items of a start or an
// append (FR-AUDIO-021, ADR 0064 point 5), as far as its bounds allow;
// QueueDetails finds the rest (ADR 0148).
func queueCovers(ctx context.Context, root *library.Root, items []fileItem) {
	findCovers(ctx, newCoverFinder(root, 0), queueCoverSteps, items)
}

// findCovers looks for the cover of each item not covered yet, within the
// steps and queueCoverDeadline; "" for none. An item that was not reached, or
// that met an error of the share, stays not covered.
func findCovers(ctx context.Context, c *coverFinder, steps int, items []fileItem) {
	c.steps = steps
	c.deadline = time.Now().Add(queueCoverDeadline)
	c.now = time.Now
	for i := range items {
		it := &items[i]
		if it.covered {
			continue
		}
		it.cover = c.fileCover(ctx, it.rel, it.itemID)
		// Without steps left an empty answer may only mean "not reached".
		it.covered = it.cover != "" || c.steps > 0
	}
}

// ---------------------------------------------------------------------------
// getLibraryCover

var errNoCover = apiError{code: errcode.NotFound, msg: "The item has no cover image."}

func (e apiError) VisitGetLibraryCoverResponse(w http.ResponseWriter) error { return e.write(w) }

const coverCacheControl = "private, max-age=300"

// coverNotModified answers 304 with the validators of the image.
type coverNotModified struct{ etag string }

func (c coverNotModified) VisitGetLibraryCoverResponse(w http.ResponseWriter) error {
	h := w.Header()
	h.Set("ETag", c.etag)
	h.Set("Cache-Control", coverCacheControl)
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotModified)
	return nil
}

// coverImageResponse is the 200 answer. It writes the headers and the body
// itself: a client that goes away or a failing read ends the stream after
// the headers are sent, so it is logged without the error text (which may
// hold a host path, NFR-SEC-001) and is not returned, since the error
// handler would write a second answer.
type coverImageResponse struct {
	op     string // the operation, for logging
	media  string
	length int64
	etag   string
	body   io.ReadCloser
	log    *slog.Logger
	ctx    context.Context //nolint:containedctx // the request's, for logging
}

func (c coverImageResponse) VisitGetLibraryCoverResponse(w http.ResponseWriter) error {
	defer c.body.Close()
	h := w.Header()
	h.Set("Content-Type", c.media)
	h.Set("Content-Length", strconv.FormatInt(c.length, 10))
	h.Set("Cache-Control", coverCacheControl)
	h.Set("ETag", c.etag)
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, c.body); err != nil {
		level, msg := slog.LevelWarn, "cover stream failed"
		if c.ctx.Err() != nil || errors.Is(err, context.Canceled) {
			level, msg = slog.LevelDebug, "cover stream ended by the client"
		}
		c.log.LogAttrs(c.ctx, level, msg, slog.String("operation", c.op))
	}
	return nil
}

// coverBody reads a byte range of an opened file in bounded chunks, through
// the root, so a stalled share ends the answer instead of hanging it.
type coverBody struct {
	ctx       context.Context
	root      *library.Root
	f         *os.File
	off, left int64
	buf       []byte
}

func newCoverBody(ctx context.Context, root *library.Root, f *os.File, off, length int64) *coverBody {
	return &coverBody{ctx: ctx, root: root, f: f, off: off, left: length, buf: make([]byte, coverChunk)}
}

func (b *coverBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), b.left, coverChunk)
	var got int
	var rerr error
	err := b.root.Do(b.ctx, func() error {
		got, rerr = b.f.ReadAt(b.buf[:n], b.off)
		return nil
	})
	if err != nil {
		return 0, err //nolint:wrapcheck // ends the response
	}
	if got < int(n) && rerr != nil {
		if errors.Is(rerr, io.EOF) {
			rerr = io.ErrUnexpectedEOF
		}
		return 0, rerr //nolint:wrapcheck // ends the response
	}
	copy(p, b.buf[:got])
	b.off += int64(got)
	b.left -= int64(got)
	return got, nil
}

func (b *coverBody) Close() error { return b.f.Close() }

// coverETag is the validator of the image: the item, the file's size and its
// modification time, and for size=small that size.
func coverETag(itemID string, size, mtime int64, small bool) string {
	in := itemID + "|" + strconv.FormatInt(size, 10) + "|" + strconv.FormatInt(mtime, 10)
	if small {
		in += "|small"
	}
	sum := sha256.Sum256([]byte(in))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// etagMatches reports whether an If-None-Match header names etag (weak
// comparison, "*" matches).
func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}

// GetLibraryCover serves the image a coverItemId stands for
// (getLibraryCover; FR-AUDIO-021, FR-AUDIO-013, NFR-SEC-001). The router has
// applied use:library. The item is served only when it is the folder image
// of its folder or an audio file with an embedded picture; anything else is
// 404, as is a picture of another type than JPEG or PNG by its magic bytes
// or over library.MaxImageBytes. With size=small the picture is scaled down
// (smallCover, ADR 0130), after every check including If-None-Match.
func (s *appServer) GetLibraryCover(ctx context.Context, req appapi.GetLibraryCoverRequestObject) (appapi.GetLibraryCoverResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	const op = "getLibraryCover"
	small, aerr, ok := parseCoverSize(req.Params.Size)
	if !ok {
		return aerr, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	l, aerr, ok := s.loadLibrary(dctx, s.queries, op, pgtype.UUID{Bytes: req.LibraryId, Valid: true})
	cancel()
	if !ok {
		return aerr, nil
	}
	rel, err := library.DecodeItemID(req.ItemId)
	if err != nil || rel == "" {
		return errNoCover, nil
	}
	l, err = s.refreshLibraryAvailability(ctx, op, l)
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

	c, err := s.openCover(ctx, root, rel)
	if err != nil {
		if errors.Is(err, library.ErrUnavailable) {
			s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable",
				slog.String("operation", op), slog.String("reason", err.Error()))
			return errLibraryUnavailable, nil
		}
		return s.storeFailure(ctx, op, err), nil
	}
	if c == nil {
		return errNoCover, nil
	}
	f, off, length := c.f, c.off, c.length
	media, etag, ok := coverHead(ctx, root, c, req.ItemId, small)
	if !ok {
		_ = f.Close()
		return errNoCover, nil
	}
	if inm := requestInfoFrom(ctx).ifNoneMatch; inm != "" && etagMatches(inm, etag) {
		_ = f.Close()
		return coverNotModified{etag: etag}, nil
	}
	ct := "image/jpeg"
	if media == library.MediaPNG {
		ct = "image/png"
	}
	resp := coverImageResponse{op: op, media: ct, length: length, etag: etag, log: s.log, ctx: ctx}
	if small {
		data, failed := s.smallCover(ctx, op, smallCoverKey{library: req.LibraryId, etag: etag}, root, f, off, length)
		if failed != nil || data != nil {
			_ = f.Close()
		}
		switch {
		case failed != nil:
			return *failed, nil
		case data != nil:
			resp.length, resp.body = int64(len(data)), io.NopCloser(bytes.NewReader(data))
			return resp, nil
		}
	}
	resp.body = newCoverBody(ctx, root, f, off, length)
	return resp, nil
}

// openedCover is an opened file with the range of its picture. size and mtime
// were read before the picture was located in that same file, so a file that
// is replaced or written meanwhile never puts its picture under the ETag of
// another state.
type openedCover struct {
	f           *os.File
	size, mtime int64
	off, length int64
}

// openCover opens the file at rel and finds the image bytes it stands for:
// the whole file for the folder image of its folder, else the embedded
// picture. Nil without one; the error is ErrUnavailable. The caller closes
// the file.
func (s *appServer) openCover(ctx context.Context, root *library.Root, rel string) (*openedCover, error) {
	whole := false
	if library.IsFolderImageName(path.Base(rel)) {
		img, ok, err := root.FindFolderImage(ctx, folderRelOf(rel))
		if errors.Is(err, library.ErrUnavailable) {
			return nil, err //nolint:wrapcheck // the caller maps it
		}
		whole = err == nil && ok && img.Entry.Rel == rel
	}
	if s.beforeCoverOpen != nil {
		s.beforeCoverOpen() // tests: a file replaced meanwhile
	}
	f, err := root.OpenFile(ctx, rel)
	if err != nil {
		return nil, unavailableOnly(err)
	}
	var fi os.FileInfo
	err = root.Do(ctx, func() error {
		var err error
		fi, err = f.Stat()
		return err //nolint:wrapcheck // only ErrUnavailable counts
	})
	found := err == nil
	c := &openedCover{f: f}
	if found {
		c.size, c.mtime, c.length = fi.Size(), fi.ModTime().UnixNano(), fi.Size()
	}
	if found && !whole {
		var pic library.Picture
		pic, found, err = root.PictureIn(ctx, f)
		c.off, c.length = pic.Offset, pic.Length
	}
	if !found {
		_ = f.Close()
		return nil, unavailableOnly(err)
	}
	return c, nil
}

// unavailableOnly is err when it is ErrUnavailable, else nil: "no picture".
func unavailableOnly(err error) error {
	if errors.Is(err, library.ErrUnavailable) {
		return err
	}
	return nil
}

// coverHead decides the media type from the first bytes of the range and
// builds the ETag from the item and the file's size and modification time.
// False when the range does not start with JPEG or PNG magic bytes, is over
// MaxImageBytes, or the file cannot be read.
func coverHead(ctx context.Context, root *library.Root, c *openedCover, itemID string, small bool) (media, etag string, ok bool) {
	if c.length <= 0 || c.length > library.MaxImageBytes || c.off+c.length > c.size {
		return "", "", false
	}
	head := make([]byte, min(8, c.length))
	err := root.Do(ctx, func() error {
		_, err := c.f.ReadAt(head, c.off)
		return err //nolint:wrapcheck // only its presence counts
	})
	if err != nil {
		return "", "", false
	}
	media = library.ImageType(head)
	if media == "" {
		return "", "", false
	}
	return media, coverETag(itemID, c.size, c.mtime, small), true
}
