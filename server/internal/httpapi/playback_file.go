package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// File sources of playback sessions (A6.6; FR-AUDIO-013, FR-AUDIO-014,
// FR-PLAY-009, DR-AUDIO-003, ADR 0054): resolving a start's library item to
// a queue snapshot before any node is prepared, writing the queue when the
// session activates, and the helpers the queue operations share (loading the
// queue and the current item, the media position, the decisive check of
// an item when it becomes current).

var (
	errLibraryUnpublished = apiError{code: errcode.LibraryUnavailable, msg: "The library is not published."}
	errItemNotFound       = apiError{code: errcode.NotFound, msg: "No item in this library has this ID."}
	errItemUnsupported    = apiError{code: errcode.ItemUnsupported, msg: "The item is not a supported audio file."}
	errFolderNoFile       = apiError{code: errcode.ItemUnsupported, msg: "The folder holds no supported audio file."}
)

// fileItem is one item of a queue snapshot. rel is the path relative to the
// library root, for the server only; itemID and name are what clients see.
type fileItem struct {
	rel, itemID, name string
	// tags are the file's title and artist from its probe (ADR 0096), empty
	// when the probe did not reach it; stored as queue_items.title, artist.
	tags library.Tags
	// cover is the item ID of the item's cover in its library, "" for none
	// (FR-AUDIO-021); stored as queue_items.cover_ref.
	cover string
	// probed and covered are whether the tags and the cover were looked for,
	// found or not. QueueDetails looks for the others later (ADR 0148).
	probed, covered bool
	// original is the item's place in the order without shuffle.
	original int32
	// library is the item's own library in a queue of the music index.
	library pgtype.UUID
}

// complete reports whether nothing is left to look for.
func (it fileItem) complete() bool { return it.probed && it.covered }

// fileQueue is the queue a file start resolved before preparation: the
// library as it was checked, and the items in queue order. The first item
// passed the probe; later ones are either supported or were not reached by
// the probe deadline, and are checked again when they become current.
// caller is who asked, so the library right is checked again under the
// session lock.
type fileQueue struct {
	library db.AudioLibrary
	items   []fileItem
	// durationMs is the first item's duration; nil: not known (FR-AUDIO-022).
	durationMs *int64
	// shuffle is whether the session starts with shuffle on (folders only).
	shuffle bool
	// limited is whether files beyond maxQueueItems were left out (D-251);
	// only the answer to the start says so.
	limited bool
	caller  Caller
	// music marks a queue of the music index: every item names its library,
	// one of libraries as they were checked.
	music     bool
	libraries map[pgtype.UUID]db.AudioLibrary
	// ahead is the first file being opened, nil when it was not begun.
	ahead *aheadItem
}

// libraryForFiles is the library check of a file start and of an append
// (FR-AUDIO-013, D-176): effective Use on the library (Rights.Library) and
// the library enabled, both else 404 not_found as for a missing library
// (FR-PERM-004), and published for an administrator (unpublishedForAdmin).
// It returns the library, or the answer.
func libraryForFiles(ctx context.Context, q *db.Queries, c Caller, id pgtype.UUID) (db.AudioLibrary, apiError, error) {
	ir, err := RightsOn(q).Library(ctx, c, id)
	if err != nil {
		return db.AudioLibrary{}, apiError{}, err
	}
	if !ir.Use {
		return db.AudioLibrary{}, errLibraryNotFound, nil
	}
	l, err := q.GetLibrary(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return db.AudioLibrary{}, errLibraryNotFound, nil
	case err != nil:
		return db.AudioLibrary{}, apiError{}, err
	case !l.Enabled:
		return db.AudioLibrary{}, errLibraryNotFound, nil
	case unpublishedForAdmin(c, l.Published):
		return db.AudioLibrary{}, errLibraryUnpublished, nil
	}
	return l, apiError{}, nil
}

// unpublishedForAdmin reports whether a file start or an append is refused
// because the library is not published (409 library_unavailable). An
// administrator sees and previews every library, but plays from a published
// one only (FR-AUDIO-014). Anyone else with Use on an unpublished library
// holds it through a library grant, which opens it to them (D-176).
func unpublishedForAdmin(c Caller, published bool) bool {
	return c.IsAdmin && !published
}

// stillUsable checks under the session lock that the library a start or an
// append admitted is still enabled and still usable by the caller (rights
// can change between admission and activation). False answers 404.
func stillUsable(ctx context.Context, q *db.Queries, c Caller, id pgtype.UUID, enabled bool) (bool, error) {
	if !enabled {
		return false, nil
	}
	ir, err := RightsOn(q).Library(ctx, c, id)
	return ir.Use, err
}

// resolveFileStart checks a file start before any session or node exists
// (FR-AUDIO-013, FR-AUDIO-014, FR-PLAY-009): Use on the target (none, or no
// target: 404, as admitStart answers it again under its lock), Use on an
// enabled library (else 404, libraryForFiles), its availability refreshed
// now (not available: 409 library_unavailable), the item inside the root
// (else 404), and the file, or the files of the folder and its subfolders
// (walkFolder), probed (ADR 0054). Without an item ID the source is the
// library root; the session's display name stays the origin's, so it never
// names the library to a caller without Use on it.
func (s *appServer) resolveFileStart(ctx context.Context, c Caller, target appapi.Target, src appapi.StartPlaybackRequest_Source) (*fileQueue, startAnswer) {
	fs, err := src.AsStartPlaybackRequestSource1()
	if err != nil {
		return nil, fieldErrors(errcode.ValidationFailed, "A file source needs libraryId and itemId.",
			FieldProblem{Field: "/source", Problem: ProblemInvalidFormat})
	}
	qctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	use, err := canUseOrigin(qctx, s.queries, c, target)
	var l db.AudioLibrary
	var refusal apiError
	if err == nil && use {
		l, refusal, err = libraryForFiles(qctx, s.queries, c, pgtype.UUID{Bytes: fs.LibraryId, Valid: true})
	}
	cancel()
	switch {
	case err != nil:
		return nil, s.storeFailure(ctx, opStart, err)
	case !use:
		return nil, errNotFound
	case refusal.refused():
		return nil, refusal
	}
	var rel string
	if fs.ItemId != nil {
		if rel, err = library.DecodeItemID(*fs.ItemId); err != nil {
			return nil, errItemNotFound
		}
	}

	l, err = s.refreshLibraryAvailability(ctx, opStart, l)
	switch {
	case errors.Is(err, errLibraryGone):
		return nil, errLibraryNotFound
	case err != nil:
		return nil, s.storeFailure(ctx, opStart, err)
	case !l.Enabled:
		return nil, errLibraryNotFound
	case l.Availability != string(appapi.LibraryAvailabilityAvailable):
		return nil, errLibraryUnavailable
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not usable", slog.String("operation", opStart), slog.String("reason", err.Error()))
		return nil, errLibraryUnavailable
	}

	files, limited, err := s.walkFolder(ctx, l, root, rel, fs.Sort)
	switch {
	case errors.Is(err, library.ErrNotFolder):
		return s.singleFileQueue(ctx, c, l, root, rel, fs.Sort, fs.ContinueFolder != nil && *fs.ContinueFolder)
	case err != nil:
		return nil, s.fileReadFailure(ctx, opStart, err)
	}
	var ranks map[string]int32
	if fs.Shuffle != nil && *fs.Shuffle {
		files, ranks = s.shuffled(files)
	}
	fq, answer := s.folderQueue(ctx, c, l, root, files, ranks)
	if answer != nil {
		return nil, answer
	}
	fq.limited = limited
	return fq, nil
}

// maxQueueItems is how many files one start or append of a folder or library
// root takes at most, playable or not (D-224, D-251).
const maxQueueItems = 5000

// walkFolder gives the files a folder stands for, in a start and in an append
// (FR-AUDIO-014, D-251; rel "" is the library root, D-224): the regular files
// of the folder and all its subfolders (Root.WalkFiles, at most
// maxQueueItems), in each folder its files and then its subfolders, both in
// the order a viewer sees for sort (absent means default; FR-AUDIO-020).
// limited reports that files beyond the limit were left out. It returns the
// errors of WalkFiles, so a file item is library.ErrNotFolder and a walk that
// does not finish within the library check timeout library.ErrUnavailable.
func (s *appServer) walkFolder(ctx context.Context, l db.AudioLibrary, root *library.Root, rel string, sortParam *appapi.LibrarySort) (files []library.Entry, limited bool, err error) {
	sort, _, ok := parseSort(sortParam)
	if !ok {
		return nil, false, errors.New("invalid sort") // the request validation refuses it first
	}
	var saved map[string][]string
	if sort == library.SortDefault {
		if saved, err = s.folderOrders(ctx, l.ID); err != nil {
			return nil, false, err
		}
	}
	return root.WalkFiles(ctx, rel, s.fileLimit(), walkOrder(sort, saved)) //nolint:wrapcheck // callers inspect it with errors.Is
}

// fileLimit is the file limit of one start or append.
func (s *appServer) fileLimit() int {
	if s.queueLimit > 0 {
		return s.queueLimit
	}
	return maxQueueItems
}

// singleFileQueue is the queue of a start of the file at rel: the file alone,
// or with continueFolder (FR-AUDIO-014, D-264) followed by the files after it
// in its folder, in the order of sortParam. The pressed file is checked first
// and refused as a file alone is, and its duration is read before the others are
// looked at. No error of listing or probing the files after it refuses the
// start (only the end of ctx does): without the listing it starts alone, and
// files that could not be probed are queued unverified.
func (s *appServer) singleFileQueue(ctx context.Context, c Caller, l db.AudioLibrary, root *library.Root, rel string, sortParam *appapi.LibrarySort, continueFolder bool) (fq *fileQueue, _ startAnswer) {
	// The check of the file and its duration share one bound.
	dctx, dcancel := context.WithTimeout(ctx, s.checkTimeout())
	defer dcancel()
	item, answer := s.resolveFile(ctx, opStart, root, rel)
	if answer != nil {
		return nil, answer
	}
	duration := s.itemDuration(dctx, opStart, root, rel)
	items := []fileItem{item}
	limited := false
	var ahead *aheadItem
	if continueFolder {
		ahead = s.beginFirstItem(ctx, l, root, rel)
		defer func() { abandonUnless(fq, ahead) }()
		after, err := s.filesAfter(ctx, l, root, rel, sortParam)
		if err != nil {
			s.log.LogAttrs(ctx, slog.LevelInfo, "files after the pressed one not listed",
				slog.String("operation", opStart), slog.String("reason", err.Error()))
		}
		if most := s.fileLimit() - 1; len(after) > most {
			after, limited = after[:most], true
		}
		probe := s.probeFollowing
		if probe == nil {
			probe = func(ctx context.Context, root *library.Root, files []library.Entry) ([]library.FileProbe, error) {
				return root.ProbeEntries(ctx, files)
			}
		}
		var probes []library.FileProbe
		if len(after) > 0 { // an empty probe would still wait for a storage that hangs
			probes, err = probe(ctx, root, after)
			if err != nil {
				s.log.LogAttrs(ctx, slog.LevelInfo, "files after the pressed one not probed",
					slog.String("operation", opStart), slog.String("reason", err.Error()))
				probes = make([]library.FileProbe, len(after)) // none is Done
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, s.fileReadFailure(ctx, opStart, err)
		}
		rest, skipped := queueableItems(after, probes)
		s.logLeftOut(ctx, opStart, skipped)
		items = append(items, rest...)
	}
	fq = s.startQueue(ctx, c, l, root, items, nil, duration)
	fq.limited, fq.ahead = limited, ahead
	return fq, nil
}

// filesAfter are the files that follow the file at rel in its folder, without
// the subfolders, in the order a viewer sees for sortParam; none when the
// folder does not list it.
func (s *appServer) filesAfter(ctx context.Context, l db.AudioLibrary, root *library.Root, rel string, sortParam *appapi.LibrarySort) ([]library.Entry, error) {
	sort, _, ok := parseSort(sortParam)
	if !ok {
		return nil, errors.New("invalid sort") // the request validation refuses it first
	}
	folder := folderRelOf(rel)
	list := s.listFolder
	if list == nil {
		list = func(ctx context.Context, root *library.Root, folder string) ([]library.Entry, error) {
			return root.ListFolderFiles(ctx, folder)
		}
	}
	files, err := list(ctx, root, folder)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller maps it
	}
	var saved []string
	if sort == library.SortDefault {
		ref := ""
		if folder != "" {
			ref, _ = library.EncodeItemID(folder) // part of a valid item ID
		}
		if saved, err = s.savedOrder(ctx, l.ID, ref); err != nil {
			return nil, err
		}
	}
	files = library.SortEntries(files, sort, saved)
	i := slices.IndexFunc(files, func(e library.Entry) bool { return e.Rel == rel })
	if i < 0 {
		return nil, nil
	}
	return files[i+1:], nil
}

// walkOrder is the order of a walk in one folder: its files and its
// subfolders in the order of sort, with the folder's saved order (saved, by
// folder_ref).
func walkOrder(sort library.Sort, saved map[string][]string) library.WalkOrder {
	return func(rel string, entries []library.Entry) (files, folders []library.Entry) {
		ref := ""
		if rel != "" {
			ref, _ = library.EncodeItemID(rel) // a listed folder has an item ID
		}
		for _, e := range library.SortEntries(entries, sort, saved[ref]) {
			if e.Type == library.EntryFile {
				files = append(files, e)
			} else {
				folders = append(folders, e)
			}
		}
		return files, folders
	}
}

// folderOrders reads every saved folder order of a library, by folder_ref.
func (s *appServer) folderOrders(ctx context.Context, libID pgtype.UUID) (map[string][]string, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListLibraryFolderOrders(dctx, libID)
	if err != nil {
		return nil, err //nolint:wrapcheck // callers pass it to storeFailure
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.FolderRef] = append(out[r.FolderRef], r.ItemRef)
	}
	return out, nil
}

// folderQueue is the queue of a folder start (or a root start) from its
// walked files in queue order (resolveFolder), with the first item's duration
// and the covers; ranks is each entry's place in the unshuffled order, nil
// without shuffle.
func (s *appServer) folderQueue(ctx context.Context, c Caller, l db.AudioLibrary, root *library.Root, files []library.Entry, ranks map[string]int32) (fq *fileQueue, _ startAnswer) {
	// The check of the first item and its duration share one bound.
	dctx, dcancel := context.WithTimeout(ctx, s.checkTimeout())
	defer dcancel()
	var ahead *aheadItem
	if len(files) > 0 {
		ahead = s.beginFirstItem(ctx, l, root, files[0].Rel)
		defer func() { abandonUnless(fq, ahead) }()
	}
	items, _, answer := s.resolveFolder(ctx, opStart, root, files)
	if answer != nil {
		return nil, answer
	}
	duration := s.itemDuration(dctx, opStart, root, items[0].rel)
	fq = s.startQueue(ctx, c, l, root, items, ranks, duration)
	fq.ahead = ahead
	return fq, nil
}

// startQueue completes the queue of a start from its checked items in play
// order and the first item's duration: the covers, and each item's place
// without shuffle (ranks, as folderQueue takes them).
func (s *appServer) startQueue(ctx context.Context, c Caller, l db.AudioLibrary, root *library.Root, items []fileItem, ranks map[string]int32, duration *int64) *fileQueue {
	queueCovers(ctx, root, items)
	for i := range items {
		items[i].original = int32(i)
		if ranks != nil {
			items[i].original = ranks[items[i].itemID]
		}
	}
	return &fileQueue{library: l, items: items, durationMs: duration, shuffle: ranks != nil, caller: c}
}

// resolveFile is the decisive check of a single-file start: the file must
// open inside the root and pass the probe.
func (s *appServer) resolveFile(ctx context.Context, op string, root *library.Root, rel string) (fileItem, startAnswer) {
	res, err := probeLibraryFile(ctx, root, rel, library.ProbeOpened)
	if err != nil {
		return fileItem{}, s.fileReadFailure(ctx, op, err)
	}
	if res.Verdict != library.ProbeSupported {
		s.log.LogAttrs(ctx, slog.LevelInfo, "file refused by the probe", slog.String("verdict", res.Verdict.String()),
			slog.String("format", res.Format), slog.String("detail", res.Detail))
		return fileItem{}, errItemUnsupported
	}
	id, _ := library.EncodeItemID(rel) // rel came from a valid item ID
	return fileItem{rel: rel, itemID: id, name: library.ShownName(path.Base(rel)), tags: res.Tags, probed: true}, nil
}

// resolveFolder builds the queue items of a folder start or append from its
// walked files in queue order (FR-AUDIO-014): one Root.ProbeEntries call,
// which reads only the files it does not know (ADR 0171); supported files stay,
// and so do files the probe did not reach before its deadline. The first item
// must be read now (checkFirstQueued), all within one library check timeout
// from the start of the folder's probing; when it passes first, the answer is
// 409 library_unavailable. No file left is 400
// item_unsupported. skipped counts the files left out as not supported or not
// readable.
func (s *appServer) resolveFolder(ctx context.Context, op string, root *library.Root, files []library.Entry) (_ []fileItem, skipped int, _ startAnswer) {
	deadline := time.Now().Add(s.checkTimeout())
	probes, err := root.ProbeEntries(ctx, files)
	if err == nil {
		err = checkFirstQueued(probes, func(from int) ([]library.FileProbe, error) {
			return root.ProbeEntries(ctx, files[from:])
		}, func(i int) ([]library.FileProbe, error) {
			return root.ProbeFiles(ctx, []string{files[i].Rel})
		}, deadline, time.Now)
	}
	switch {
	case errors.Is(err, errNoQueueableFile):
		return nil, 0, errFolderNoFile
	case errors.Is(err, errProbeDeadline):
		s.log.LogAttrs(ctx, slog.LevelInfo, "folder: first file not checked in time", slog.String("operation", op))
		return nil, 0, errLibraryUnavailable
	case err != nil:
		return nil, 0, s.fileReadFailure(ctx, op, err)
	}
	items, skipped := queueableItems(files, probes)
	s.logLeftOut(ctx, op, skipped)
	return items, skipped, nil
}

// logLeftOut logs the files of a folder that were not queued.
func (s *appServer) logLeftOut(ctx context.Context, op string, skipped int) {
	if skipped > 0 {
		s.log.LogAttrs(ctx, slog.LevelInfo, "folder left out files", slog.String("operation", op), slog.Int("left_out", skipped))
	}
}

// queueableItems are the items of the files that the probe found supported or
// did not reach (not probed yet: QueueDetails reads their tags later), and the
// number of the others.
func queueableItems(files []library.Entry, probes []library.FileProbe) (items []fileItem, skipped int) {
	for i, p := range probes {
		if p.Done && !p.Supported {
			skipped++
			continue
		}
		items = append(items, fileItem{rel: files[i].Rel, itemID: files[i].ItemID, name: files[i].Name, tags: p.Tags, probed: p.Done})
	}
	return items, skipped
}

var (
	errNoQueueableFile = errors.New("no supported or unprobed file")
	errProbeDeadline   = errors.New("first queued file not probed before the deadline")
)

// checkFirstQueued makes sure the first file a folder start keeps (supported,
// or not reached by the probe) is a probed, supported one: while the first
// kept file is unprobed, reprobe(from) probes the files from it on again and
// its results replace those in probes. Its verdict may be a remembered one of a
// file that cannot be read any more, so read(i) reads the file itself, and one
// that fails is left out like any other. It returns errNoQueueableFile when no
// file is kept, errProbeDeadline when now() reaches deadline (or a pass
// reaches no file) before the first kept file is probed, or reprobe's error.
func checkFirstQueued(probes []library.FileProbe, reprobe, read func(i int) ([]library.FileProbe, error), deadline time.Time, now func() time.Time) error {
	for {
		first := -1
		for i, p := range probes {
			if !p.Done || p.Supported {
				first = i
				break
			}
		}
		switch {
		case first < 0:
			return errNoQueueableFile
		case !now().Before(deadline):
			return errProbeDeadline
		}
		wasProbed, look := probes[first].Done, reprobe
		if wasProbed {
			look = read
		}
		more, err := look(first)
		if err != nil {
			return err
		}
		if len(more) == 0 || !more[0].Done {
			return errProbeDeadline // no progress: too slow to check even one file
		}
		copy(probes[first:], more)
		if wasProbed && more[0].Supported {
			return nil
		}
	}
}

// fileReadFailure maps an error of package library while resolving a file: an
// unavailable share or root is 409 library_unavailable, a missing or
// escaping item 404, an item that is neither folder nor regular file 400
// item_unsupported, anything else a store-style failure. Texts go only to
// the log.
func (s *appServer) fileReadFailure(ctx context.Context, op string, err error) startAnswer {
	switch {
	case errors.Is(err, library.ErrUnavailable):
		s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable", slog.String("operation", op), slog.String("reason", err.Error()))
		return errLibraryUnavailable
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrNotFolder):
		return errItemNotFound
	case errors.Is(err, library.ErrNotFile):
		return errItemUnsupported
	}
	return s.storeFailure(ctx, op, err)
}

// checkLibraryFile is the decisive check of one file on open (ADR 0054,
// FR-AUDIO-013): opened confined to the root, its header read and probed
// within the root's bound. The error is library.ErrNotFound, ErrNotFile,
// ErrUnavailable (also for a read that failed because the share did, see
// library.IsShareError, or blocked past the bound) or the end of ctx; a
// file that opened but could not be read otherwise is ProbeCorrupt with Err
// set. For the start and for an item that becomes current (A6.7).
func checkLibraryFile(ctx context.Context, root *library.Root, rel string) (library.ProbeResult, error) {
	return probeLibraryFile(ctx, root, rel, func(f *os.File) library.ProbeResult { return library.Probe(f) })
}

// probeLibraryFile is checkLibraryFile with the probe to use:
// library.ProbeOpened when the tags count, which may read more of the file.
func probeLibraryFile(ctx context.Context, root *library.Root, rel string, probe func(*os.File) library.ProbeResult) (library.ProbeResult, error) {
	f, err := root.OpenFile(ctx, rel)
	if err != nil {
		return library.ProbeResult{}, err
	}
	// Close is safe while a read that outlived Do still runs: the descriptor
	// is released when that read returns.
	defer func() { _ = f.Close() }()
	done := make(chan library.ProbeResult, 1)
	if err := root.Do(ctx, func() error {
		done <- probe(f)
		return nil
	}); err != nil {
		return library.ProbeResult{}, err
	}
	res := <-done
	if res.Err != nil && library.IsShareError(res.Err) {
		return res, fmt.Errorf("%w: %w", library.ErrUnavailable, res.Err)
	}
	return res, nil
}

// itemDuration is the duration of an item that passed checkLibraryFile, for
// media_duration_ms; nil when it is not known, also when reading it fails or
// does not finish within ctx, the bound of the item's check: it never fails
// the item (FR-AUDIO-022, ADR 0066).
func (s *appServer) itemDuration(ctx context.Context, op string, root *library.Root, rel string) *int64 {
	d, known, err := root.ItemDuration(ctx, rel)
	switch {
	case err != nil:
		s.log.LogAttrs(ctx, slog.LevelInfo, "duration not read", slog.String("operation", op), slog.String("reason", err.Error()))
		return nil
	case !known:
		return nil
	}
	ms := d.Milliseconds()
	return &ms
}

// lastItemErrorCode is the PlaybackSession lastItemError code for an item
// that failed checkLibraryFile; false when the item is playable or the
// error is no item problem (an unavailable library or the end of ctx).
func lastItemErrorCode(res library.ProbeResult, err error) (appapi.PlaybackSessionFileLastItemErrorCode, bool) {
	switch {
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrNotFile):
		return appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, true
	case err != nil:
		return "", false
	case res.Err != nil:
		return appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, true
	case res.Verdict == library.ProbeCorrupt:
		return appapi.PlaybackSessionFileLastItemErrorCodeCorrupt, true
	case res.Verdict == library.ProbeUnsupported:
		return appapi.PlaybackSessionFileLastItemErrorCodeUnsupported, true
	}
	return "", false
}

// activateFileQueue runs inside the activation transaction, under the
// session lock (activateStart): it takes FOR SHARE on the library row, so an
// update or deletion of the library serializes against the start
// (FR-AUDIO-012), checks that the library is still the one admission
// checked, writes the queue and marks the source connected at media position
// 0 (ADR 0054: no source wait). A library deleted or disabled meanwhile, or
// one the caller lost Use on (unpublished, grant removed), answers 404
// not_found as at admission (FR-AUDIO-013: never revealed), one re-pointed
// (kind, root or mount source changed), or unpublished under an
// administrator, 409 library_unavailable; the caller then compensates the
// prepared nodes.
func (s *appServer) activateFileQueue(ctx context.Context, q *db.Queries, session pgtype.UUID, fq *fileQueue) (startAnswer, error) {
	if fq.music {
		if refusal, err := shareLibraries(ctx, q, fq.caller, fq.items, fq.libraries); err != nil || refusal.refused() {
			return refusedStart(refusal), err
		}
		if err := writeQueueRows(ctx, q, session, 0, musicRows(fq.items, -1)); err != nil {
			return nil, err
		}
		_, err := q.StartFileSessionQueue(ctx, db.StartFileSessionQueueParams{ID: session, MediaDurationMs: fq.durationMs, Shuffle: fq.shuffle})
		return nil, err
	}
	if refusal, err := shareLibrary(ctx, q, fq.caller, fq.library); err != nil || refusal.refused() {
		return refusedStart(refusal), err
	}
	refs := make([]string, len(fq.items))
	names := make([]string, len(fq.items))
	titles := make([]string, len(fq.items))
	artists := make([]string, len(fq.items))
	covers := make([]string, len(fq.items))
	originals := make([]int32, len(fq.items))
	for i, it := range fq.items {
		refs[i], names[i], covers[i], originals[i] = it.itemID, it.name, it.cover, it.original
		titles[i], artists[i] = it.tags.Title, it.tags.Artist
	}
	if _, err := q.InsertQueueItems(ctx, db.InsertQueueItemsParams{
		SessionID: session, LibraryID: fq.library.ID, ItemRefs: refs, FileNames: names, Titles: titles, Artists: artists,
		CoverRefs: covers, OriginalPositions: originals,
	}); err != nil {
		return nil, err
	}
	if _, err := q.StartFileSessionQueue(ctx, db.StartFileSessionQueueParams{ID: session, MediaDurationMs: fq.durationMs, Shuffle: fq.shuffle}); err != nil {
		return nil, err
	}
	return nil, nil
}

// refusedStart is a refusal as the answer of a start; nil for none.
func refusedStart(e apiError) startAnswer {
	if e.refused() {
		return e
	}
	return nil
}

// fileSessionView is the `file` part of a PlaybackSession for a file
// session (DR-AUDIO-003): queue revision, item count, current position and file
// name, repeat mode and shuffle (off when none is stored), duration (absent when not
// known, FR-AUDIO-022) and the media position (mediaPositionMs: the
// engine's heard position while the source is connected, the retained one
// while paused, never above the duration; ADR 0073 point 5). nil for other
// sources, or a file session whose queue is
// not written yet (still starting).
func (s *appServer) fileSessionView(ctx context.Context, q *db.Queries, p db.PlaybackSession) (*fileView, error) {
	if p.Source != string(appapi.SourceKindFile) || p.QueueRevision == nil || p.QueueCurrentPosition == nil {
		return nil, nil
	}
	cur, err := q.GetQueueItem(ctx, db.GetQueueItemParams{SessionID: p.ID, Position: *p.QueueCurrentPosition})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The current position is past the queue (an advance that
			// exhausted it ends the session): no name to show.
			cur = db.GetQueueItemRow{}
		} else {
			return nil, err
		}
	}
	count, err := q.CountQueueItems(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	v := &fileView{QueueRevision: int(*p.QueueRevision), CurrentPosition: int(*p.QueueCurrentPosition), CurrentFileName: cur.FileName,
		CurrentTitle: cur.Title, CurrentArtist: cur.Artist,
		ItemCount: max(1, int(count)), RepeatMode: appapi.RepeatMode("off"), Shuffle: shuffleOn(p)}
	if p.RepeatMode != nil {
		v.RepeatMode = appapi.RepeatMode(*p.RepeatMode)
	}
	if p.MediaDurationMs != nil {
		ms := int(*p.MediaDurationMs)
		v.MediaDurationMs = &ms
	}
	if p.MediaPositionMs != nil {
		ms := int(s.mediaPositionMs(p.ID, *p.MediaPositionMs, p.SourceStatus == string(appapi.PlaybackSessionSourceStatusConnected), p.MediaDurationMs))
		v.MediaPositionMs = &ms
	}
	// The library and folder names and the cover of the current item, from
	// its snapshot, for a caller with Use on its library (QueueItem's rule,
	// FR-AUDIO-021, D-270); none for a view without a caller.
	if c, ok := CallerFrom(ctx); ok && cur.LibraryID.Valid {
		libs, err := queueLibraries(ctx, q, c, []queueRow{{libraryID: cur.LibraryID}})
		if err != nil {
			return nil, err
		}
		if name, use := libs[cur.LibraryID]; use {
			v.LibraryName = &name
			if folders, ok := folderNamesOf(cur.ItemRef); ok {
				v.FolderNames = &folders
			}
			if cur.CoverRef != nil {
				v.Cover = &struct {
					ItemId    appapi.ItemId `json:"itemId"`    //nolint:revive // mirrors the generated anonymous struct
					LibraryId common.Id     `json:"libraryId"` //nolint:revive // mirrors the generated anonymous struct
				}{ItemId: *cur.CoverRef, LibraryId: store.UUIDOf(cur.LibraryID)}
			}
		}
	}
	return v, nil
}

// fileView is the type of PlaybackSession.file.
type fileView = struct {
	Cover *struct {
		ItemId    appapi.ItemId `json:"itemId"`    //nolint:revive // mirrors the generated anonymous struct
		LibraryId common.Id     `json:"libraryId"` //nolint:revive // mirrors the generated anonymous struct
	} `json:"cover,omitempty"`
	CurrentArtist   *string   `json:"currentArtist,omitempty"`
	CurrentFileName string    `json:"currentFileName"`
	CurrentPosition int       `json:"currentPosition"`
	CurrentTitle    *string   `json:"currentTitle,omitempty"`
	FolderNames     *[]string `json:"folderNames,omitempty"`
	ItemCount       int       `json:"itemCount"`
	LastItemError   *struct {
		Code     appapi.PlaybackSessionFileLastItemErrorCode `json:"code"`
		FileName string                                      `json:"fileName"`
		Position int                                         `json:"position"`
		Title    *string                                     `json:"title,omitempty"`
	} `json:"lastItemError,omitempty"`
	LibraryName     *string           `json:"libraryName,omitempty"`
	Limited         *bool             `json:"limited,omitempty"`
	MediaDurationMs *int              `json:"mediaDurationMs,omitempty"`
	MediaPositionMs *int              `json:"mediaPositionMs,omitempty"`
	QueueRevision   int               `json:"queueRevision"`
	RepeatMode      appapi.RepeatMode `json:"repeatMode"`
	Shuffle         bool              `json:"shuffle"`
}
