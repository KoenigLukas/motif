package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/music"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Playing a selection of the music index (ADR 0182): the start source `music`
// and the queue edit `add`. The session is a file session like any other; its
// items come from the index instead of a walk through folders and may be in
// several libraries.

// sourceMusic is the kind of the start source of a selection. It is no
// SourceKind: the session it starts is a file session.
const sourceMusic = "music"

// maxFirstTries is how many songs at the front of a selection may turn out to
// be gone or unreadable before a start gives up.
const maxFirstTries = 10

// musicItems reads the songs of a selection as queue items, each with its
// library, at most fileLimit of them: those from the song of startAt on, or
// with around, some that have it among them. at is its place in items; 0
// without startAt or when it is not in the selection. Nothing is left to look
// for: the index has read every file.
func (s *appServer) musicItems(ctx context.Context, op string, sel appapi.MusicSelection, startAt *appapi.MusicSongRef, around bool) (items []fileItem, at int, limited bool, m musicCaller, _ *apiError) {
	in := selectionOf(sel)
	if bad := checkSelection(in, "/selection/key"); bad != nil {
		return nil, 0, false, m, bad
	}
	page := music.Page{Limit: s.fileLimit()}
	var l music.SongList
	m, e := withMusic(ctx, s, op, func(ctx context.Context, m musicCaller) (_ musicCaller, err error) {
		if startAt != nil {
			if at, err = m.read.Place(ctx, in, musicRefs([]appapi.MusicSongRef{*startAt})[0]); err != nil {
				return m, err //nolint:wrapcheck // says what failed
			}
			if page.Offset = at; around {
				page.Offset = max(0, at-page.Limit+1)
			}
			at -= page.Offset
		}
		l, err = m.read.Songs(ctx, in, page)
		return m, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return nil, 0, false, m, e
	}
	if len(l.Songs) == 0 {
		return nil, 0, false, m, &errNoSong
	}
	left := l.Total - len(l.Songs)
	if !around {
		left -= page.Offset // the songs before the first one are left out on purpose
	}
	return queueItemsOf(l.Songs), at, left > 0, m, nil
}

// queueItemsOf are the songs as queue items.
func queueItemsOf(songs []music.Song) (items []fileItem) {
	for i, song := range songs {
		rel, err := library.DecodeItemID(song.ItemID)
		if err != nil {
			continue // the index holds valid IDs only
		}
		items = append(items, fileItem{
			rel: rel, itemID: song.ItemID, name: library.ShownName(song.FileName), tags: song.QueueTags(), cover: song.CoverItemID,
			probed: true, covered: true, original: int32(i), library: song.LibraryID,
		})
	}
	return items
}

var errNoSong = apiError{code: errcode.ItemUnsupported, msg: "The selection holds no song."}

// resolveMusicStart is resolveFileStart for a selection. The songs before
// startAt are left out; with shuffle it plays first and the others follow in
// a random order.
func (s *appServer) resolveMusicStart(ctx context.Context, c Caller, target appapi.Target, src appapi.StartPlaybackRequest_Source) (*fileQueue, startAnswer) {
	ms, err := src.AsStartPlaybackRequestSource3()
	if err != nil {
		return nil, fieldErrors(errcode.ValidationFailed, "A music source needs a selection.", FieldProblem{Field: "/source", Problem: ProblemInvalidFormat})
	}
	qctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	use, err := canUseOrigin(qctx, s.queries, c, target)
	cancel()
	switch {
	case err != nil:
		return nil, s.storeFailure(ctx, opStart, err)
	case !use:
		return nil, errNotFound
	}
	shuffle := ms.Shuffle != nil && *ms.Shuffle
	items, at, limited, m, e := s.musicItems(ctx, opStart, ms.Selection, ms.StartAt, shuffle)
	if e != nil {
		return nil, *e
	}
	if shuffle {
		first := 0
		if ms.StartAt != nil {
			items[0], items[at] = items[at], items[0]
			first = 1
		}
		s.permute(len(items)-first, func(i, j int) { items[first+i], items[first+j] = items[first+j], items[first+i] })
	}
	for range min(maxFirstTries, len(items)) {
		l := m.libs[items[0].library]
		root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
		if err != nil {
			return nil, errLibraryUnavailable
		}
		dctx, dcancel := context.WithTimeout(ctx, s.checkTimeout())
		res, err := checkLibraryFile(dctx, root, items[0].rel)
		if err == nil && res.Verdict == library.ProbeSupported {
			fq := &fileQueue{library: l, items: items, shuffle: shuffle, limited: limited, caller: c, music: true, libraries: m.libs,
				durationMs: s.itemDuration(dctx, opStart, root, items[0].rel)}
			dcancel()
			return fq, nil
		}
		dcancel()
		if errors.Is(err, library.ErrUnavailable) || ctx.Err() != nil {
			return nil, s.fileReadFailure(ctx, opStart, err)
		}
		s.log.LogAttrs(ctx, slog.LevelInfo, "song of the music index left out: not there or not readable", slog.String("operation", opStart))
		s.music.markChanged(l.ID)
		if items = items[1:]; len(items) == 0 {
			break
		}
	}
	return nil, errNoSong
}

// resolveAdd is resolveAppend for the edit `add`.
func (s *appServer) resolveAdd(ctx context.Context, c Caller, id pgtype.UUID, body *appapi.QueueEdit, edit appapi.QueueEditEdit4) (*appendPlan, editAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	row, err := s.queries.GetPlaybackSession(dctx, id)
	var refusal apiError
	if err == nil {
		refusal, err = queueGate(dctx, s.queries, c, row.PlaybackSession)
	}
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, errNotFound
	case err != nil:
		return nil, s.storeFailure(ctx, opEditQueue, err)
	case refusal.refused():
		return nil, refusal
	}
	if stale := staleBinding(row.PlaybackSession, body); stale != nil {
		return nil, stale
	}
	items, _, limited, m, e := s.musicItems(ctx, opEditQueue, edit.Selection, nil, false)
	if e != nil {
		return nil, *e
	}
	if edit.Shuffle != nil && *edit.Shuffle {
		s.permute(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	}
	return &appendPlan{items: items, limited: limited, next: edit.Next != nil && *edit.Next, libraries: m.libs}, nil
}

// shareLibraries takes the share lock on every library of the items, in the
// order of their IDs so that two of these transactions cannot block each
// other, and checks each one again as activateFileQueue does. A refused
// answer ends the transaction.
func shareLibraries(ctx context.Context, q *db.Queries, c Caller, items []fileItem, checked map[pgtype.UUID]db.AudioLibrary) (apiError, error) {
	var ids []pgtype.UUID
	for _, it := range items {
		if !slices.Contains(ids, it.library) {
			ids = append(ids, it.library)
		}
	}
	slices.SortFunc(ids, func(a, b pgtype.UUID) int { return bytes.Compare(a.Bytes[:], b.Bytes[:]) })
	for _, id := range ids {
		if refusal, err := shareLibrary(ctx, q, c, checked[id]); err != nil || refusal.refused() {
			return refusal, err
		}
	}
	return apiError{}, nil
}

// shareLibrary takes the share lock on a library that was checked before the
// transaction and checks it again: one deleted, disabled or taken from the
// caller meanwhile answers 404, one unpublished or pointed elsewhere 409.
func shareLibrary(ctx context.Context, q *db.Queries, c Caller, checked db.AudioLibrary) (apiError, error) {
	l, err := q.ShareLibrary(ctx, checked.ID)
	usable := false
	if err == nil {
		usable, err = stillUsable(ctx, q, c, l.ID, l.Enabled)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errLibraryNotFound, nil
	case err != nil:
		return apiError{}, err
	case !usable:
		return errLibraryNotFound, nil
	case unpublishedForAdmin(c, l.Published):
		return errLibraryUnpublished, nil
	case l.Kind != checked.Kind || l.RootPath != checked.RootPath || !equalStrings(l.ExpectedMountSource, checked.ExpectedMountSource):
		return errLibraryUnavailable, nil
	}
	return apiError{}, nil
}

// musicRows are the queue rows of items; from is the place of the first one in
// the order without shuffle, or -1 to take the items' own.
func musicRows(items []fileItem, from int32) []queueRow {
	rows := make([]queueRow, len(items))
	for i, it := range items {
		rows[i] = queueRow{libraryID: it.library, itemRef: it.itemID, fileName: it.name, title: it.tags.Title, artist: it.tags.Artist, coverRef: it.cover, original: it.original}
		if from >= 0 {
			rows[i].original = from + int32(i)
		}
	}
	return rows
}

// insertNext puts items right after the current one, in the order without
// shuffle too.
func insertNext(rows []queueRow, current int, items []fileItem) []queueRow {
	at := rows[current].original
	out := slices.Clone(rows)
	for i := range out {
		if out[i].original > at {
			out[i].original += int32(len(items)) //nolint:gosec // below maxQueueItems
		}
	}
	return slices.Insert(out, current+1, musicRows(items, at+1)...)
}
