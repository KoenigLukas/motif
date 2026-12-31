package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("getQueue", "editQueue") }

// Queue read and edit of file sessions (A6.8; FR-AUDIO-013, FR-AUDIO-014,
// FR-APP-016, DR-AUDIO-003, IR-AUDIO-003, NFR-PERM-001). See
// server/docs/internals.md, "Playback".

const (
	opGetQueue  = "getQueue"
	opEditQueue = "editQueue"
)

// editAnswer is every answer of editQueue.
type editAnswer = appapi.EditQueueResponseObject

var (
	errQueueWrongSource = apiError{code: errcode.WrongSource, msg: "The session does not play files."}
	errQueueNotActive   = apiError{code: errcode.SessionNotActive, msg: "The session has no active queue."}
)

func (e apiError) VisitGetQueueResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitEditQueueResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitEditQueueResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitEditQueueResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}

// staleQueueRevision answers 409 stale_queue_revision with the queue's
// current revision (IR-AUDIO-003): editQueue, and nextQueueItem bound to a
// queue revision (D-230). It is a transportAnswer; only Next gives it.
type staleQueueRevision struct{ current int }

func (e staleQueueRevision) write(w http.ResponseWriter) error {
	writeErrorDetails(w, errcode.StaleQueueRevision, "The queue changed since it was read; read it again.",
		&common.ErrorDetails{CurrentQueueRevision: &e.current})
	return nil
}

func (e staleQueueRevision) VisitEditQueueResponse(w http.ResponseWriter) error { return e.write(w) }
func (e staleQueueRevision) VisitNextQueueItemResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e staleQueueRevision) VisitPausePlaybackResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e staleQueueRevision) VisitResumePlaybackResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e staleQueueRevision) VisitPreviousQueueItemResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e staleQueueRevision) VisitSetRepeatModeResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// queueRow is one queue item as stored.
type queueRow struct {
	libraryID pgtype.UUID
	itemRef   string
	fileName  string
	// title and artist are the file's tags when it was queued, "" for none
	// (ADR 0096).
	title, artist string
	// coverRef is the item ID of the cover in the item's library, "" for none.
	coverRef string
	// original is the item's place in the order without shuffle; gaps are
	// allowed, ties go by position (data-model.md).
	original int32
	// itemError is the code of the check that last skipped the item, "" for
	// none since it last played (QueueItem.error, D-207).
	itemError string
}

// shuffleOn is the session's shuffle state, off when none is stored.
func shuffleOn(p db.PlaybackSession) bool { return p.Shuffle != nil && *p.Shuffle }

// queueView maps the stored queue to the Queue answer. libs holds the
// libraries the caller has effective Use on, with their names: only their
// items announce their cover (FR-AUDIO-021), library name and folder names
// (D-207). An item a check skipped carries its error code.
func queueView(session pgtype.UUID, incarnation int64, revision int64, current int, shuffle bool, rows []queueRow, libs map[pgtype.UUID]string) appapi.Queue {
	items := make([]appapi.QueueItem, len(rows))
	for i, r := range rows {
		items[i] = appapi.QueueItem{Position: i, LibraryId: store.UUIDOf(r.libraryID), ItemId: r.itemRef, FileName: r.fileName,
			Title: optionalText(r.title), Artist: optionalText(r.artist)}
		if r.itemError != "" {
			code := appapi.QueueItemError(r.itemError)
			items[i].Error = &code
		}
		name, use := libs[r.libraryID]
		if !use {
			continue
		}
		items[i].LibraryName = &name
		if folders, ok := folderNamesOf(r.itemRef); ok {
			items[i].FolderNames = &folders
		}
		if r.coverRef != "" {
			cover := r.coverRef
			items[i].CoverItemId = &cover
		}
	}
	return appapi.Queue{
		SessionId: store.UUIDOf(session), Incarnation: int(incarnation), QueueRevision: int(revision),
		CurrentPosition: current, Shuffle: shuffle, Items: items,
	}
}

// folderNamesOf is the names of the folders that hold the item, outermost
// first, empty for a file in the library root, from its item ID (never a
// host path); false when the ID does not decode.
func folderNamesOf(itemRef string) ([]string, bool) {
	rel, err := library.DecodeItemID(itemRef)
	if err != nil {
		return nil, false
	}
	dir := path.Dir(rel)
	if dir == "." {
		return []string{}, true
	}
	return strings.Split(library.ShownName(dir), "/"), true
}

// queueLibraries reads, for the libraries of the queue's items, whether the
// caller has effective Use on them, and the current name of those it has:
// the libraries whose items show their cover and names (queueView).
func queueLibraries(ctx context.Context, q *db.Queries, c Caller, rows []queueRow) (map[pgtype.UUID]string, error) {
	libs := map[pgtype.UUID]string{}
	seen := map[pgtype.UUID]bool{}
	for _, r := range rows {
		if seen[r.libraryID] {
			continue
		}
		seen[r.libraryID] = true
		ir, err := RightsOn(q).Library(ctx, c, r.libraryID)
		if err != nil {
			return nil, err
		}
		if !ir.Use {
			continue
		}
		l, err := q.GetLibrary(ctx, r.libraryID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue // a queued item's library cannot go (ON DELETE RESTRICT)
		case err != nil:
			return nil, err
		}
		libs[r.libraryID] = l.Name
	}
	return libs, nil
}

func loadQueueRows(ctx context.Context, q *db.Queries, session pgtype.UUID) ([]queueRow, error) {
	rs, err := q.ListQueueItems(ctx, session)
	if err != nil {
		return nil, err
	}
	return queueRowsOf(rs), nil
}

func queueRowsOf(rs []db.ListQueueItemsRow) []queueRow {
	rows := make([]queueRow, len(rs))
	for i, r := range rs {
		rows[i] = queueRow{libraryID: r.LibraryID, itemRef: r.ItemRef, fileName: r.FileName, original: r.OriginalPosition,
			title: storedText(r.Title), artist: storedText(r.Artist)}
		if r.CoverRef != nil {
			rows[i].coverRef = *r.CoverRef
		}
		if r.ItemError != nil {
			rows[i].itemError = *r.ItemError
		}
	}
	return rows
}

// writeQueueRows stores rows at consecutive positions from first; none is no
// write.
func writeQueueRows(ctx context.Context, q *db.Queries, session pgtype.UUID, first int, rows []queueRow) error {
	if len(rows) == 0 {
		return nil
	}
	p := db.AppendQueueItemsParams{SessionID: session, FirstPosition: int32(first)} //nolint:gosec // a queue is far below 2^31 items
	for _, r := range rows {
		p.LibraryIds = append(p.LibraryIds, r.libraryID)
		p.ItemRefs = append(p.ItemRefs, r.itemRef)
		p.FileNames = append(p.FileNames, r.fileName)
		p.Titles = append(p.Titles, r.title)
		p.Artists = append(p.Artists, r.artist)
		p.CoverRefs = append(p.CoverRefs, r.coverRef)
		p.OriginalPositions = append(p.OriginalPositions, r.original)
		p.ItemErrors = append(p.ItemErrors, r.itemError)
	}
	_, err := q.AppendQueueItems(ctx, p)
	return err
}

// rewriteQueueRows stores rows in place of old, all that a queue holds. It
// writes only the positions between the first and the last one that differ, so
// moving a song by one place in a queue of thousands writes two rows.
func rewriteQueueRows(ctx context.Context, q *db.Queries, session pgtype.UUID, old, rows []queueRow) error {
	first := 0
	for first < min(len(old), len(rows)) && old[first] == rows[first] {
		first++
	}
	last, end := len(old), len(rows) // behind the last one that differs
	if last == end {
		for end > first && old[end-1] == rows[end-1] {
			end--
		}
		last = end
	}
	if first < last {
		if err := q.DeleteQueueItemsBetween(ctx, db.DeleteQueueItemsBetweenParams{SessionID: session, First: int32(first), Last: int32(last - 1)}); err != nil { //nolint:gosec // a queue is far below 2^31 items
			return err
		}
	}
	return writeQueueRows(ctx, q, session, first, rows[first:end])
}

// queueGate is the check every queue operation shares, on a session as read:
// Use on its origin (none, or no such session: 404, never telling the two
// apart), a file source (else 409 wrong_source), and a written queue (a
// session that is still starting has none: 409 session_not_active).
func queueGate(ctx context.Context, q *db.Queries, c Caller, p db.PlaybackSession) (apiError, error) {
	use, err := canUseOrigin(ctx, q, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	switch {
	case err != nil:
		return apiError{}, err
	case !use:
		return errNotFound, nil
	case p.Source != string(appapi.SourceKindFile):
		return errQueueWrongSource, nil
	case p.QueueRevision == nil || p.QueueCurrentPosition == nil:
		return errQueueNotActive, nil
	}
	return apiError{}, nil
}

// GetQueue reads a file session's queue (getQueue; FR-AUDIO-014, FR-APP-016,
// DR-AUDIO-003): the items in position order, the current position, the
// queue revision and the incarnation, from one snapshot. The router admits
// every signed-in caller, so queueGate checks Use on the origin.
func (s *appServer) GetQueue(ctx context.Context, req appapi.GetQueueRequestObject) (appapi.GetQueueResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}
	view, fail := readTx(ctx, s, opGetQueue, func(ctx context.Context, q *db.Queries) (appapi.GetQueue200JSONResponse, error) {
		row, err := q.GetPlaybackSession(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return appapi.GetQueue200JSONResponse{}, txRefusal(errNotFound)
		} else if err != nil {
			return appapi.GetQueue200JSONResponse{}, err
		}
		p := row.PlaybackSession
		if refusal, err := queueGate(ctx, q, c, p); err != nil {
			return appapi.GetQueue200JSONResponse{}, err
		} else if refusal.refused() {
			return appapi.GetQueue200JSONResponse{}, txRefusal(refusal)
		}
		rows, err := loadQueueRows(ctx, q, id)
		if err != nil {
			return appapi.GetQueue200JSONResponse{}, err
		}
		libs, err := queueLibraries(ctx, q, c, rows)
		if err != nil {
			return appapi.GetQueue200JSONResponse{}, err
		}
		return appapi.GetQueue200JSONResponse(queueView(id, p.Incarnation, *p.QueueRevision, int(*p.QueueCurrentPosition), shuffleOn(p), rows, libs)), nil
	})
	if fail != nil {
		return *fail, nil
	}
	return view, nil
}

// queueOp is one decoded edit.
type queueOp struct {
	kind   string // "append", "add", "move", "remove" or "shuffle"
	add    appapi.QueueEditEdit4
	app    appapi.QueueEditEdit0
	move   appapi.QueueEditEdit1
	remove appapi.QueueEditEdit2
	// shuffle is the state a shuffle edit asks for.
	shuffle bool
}

// parseQueueEdit decodes the edit union. The router does not look inside a
// union, so the members of the chosen branch are checked here: an unknown
// member or a missing required one is a field problem under /edit.
func parseQueueEdit(e appapi.QueueEdit_Edit) (queueOp, *apiError) {
	bad := func(p FieldProblem, msg string) (queueOp, *apiError) {
		a := fieldErrors(errcode.ValidationFailed, msg, p)
		return queueOp{}, &a
	}
	raw, err := e.MarshalJSON()
	if err != nil {
		return bad(FieldProblem{Field: "/edit", Problem: ProblemInvalidFormat}, "The edit is not an append, add, move, remove or shuffle.")
	}
	var head struct {
		Op string `json:"op"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return bad(FieldProblem{Field: "/edit", Problem: ProblemInvalidFormat}, "The edit is not an append, add, move, remove or shuffle.")
	}
	op := queueOp{kind: head.Op}
	var t reflect.Type
	switch head.Op {
	case "append":
		t = reflect.TypeOf(op.app)
	case "add":
		t = reflect.TypeOf(op.add)
	case "move":
		t = reflect.TypeOf(op.move)
	case "remove":
		t = reflect.TypeOf(op.remove)
	case "shuffle":
		t = reflect.TypeOf(appapi.QueueEditEdit3{})
	default:
		return bad(FieldProblem{Field: "/edit/op", Problem: ProblemUnknownValue}, "The edit is not an append, add, move, remove or shuffle.")
	}
	if name, pointer, found := unknownMemberPath(raw, t); found {
		return bad(FieldProblem{Field: "/edit" + pointer, Problem: ProblemUnknownMember},
			"The edit has a member the operation does not define: "+quoteMember(name)+".")
	}
	if v, ok := decodeJSON(raw); ok {
		if p, found := missingMember(v, t); found {
			p.Field = "/edit" + p.Field
			return bad(p, "The edit lacks the required member "+p.Field+".")
		}
	}
	switch head.Op {
	case "append":
		op.app, err = e.AsQueueEditEdit0()
		if err == nil && op.app.Sort != nil && !library.Sort(*op.app.Sort).Valid() {
			return bad(FieldProblem{Field: "/edit/sort", Problem: ProblemUnknownValue}, "The sort is not default, name or newest.")
		}
	case "add":
		op.add, err = e.AsQueueEditEdit4()
	case "move":
		op.move, err = e.AsQueueEditEdit1()
	case "remove":
		op.remove, err = e.AsQueueEditEdit2()
	case "shuffle":
		// A pointer takes null as absent; the contract allows only a boolean.
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) == nil && string(members["enabled"]) == "null" {
			return bad(FieldProblem{Field: "/edit/enabled", Problem: ProblemInvalidFormat}, "enabled must be true or false.")
		}
		var e3 appapi.QueueEditEdit3
		e3, err = e.AsQueueEditEdit3()
		op.shuffle = e3.Enabled == nil || *e3.Enabled
	}
	if err != nil {
		return bad(FieldProblem{Field: "/edit", Problem: ProblemInvalidFormat}, "The edit has a member of the wrong type.")
	}
	return op, nil
}

// pendingProblem checks that a position names a pending item: after the
// current one (the current and the played items never change, FR-AUDIO-014:
// not_allowed) and inside the queue (out_of_range, also below 1).
func pendingProblem(field string, pos, length, current int) []FieldProblem {
	switch {
	case pos < 1:
		return []FieldProblem{{Field: field, Problem: ProblemOutOfRange}}
	case pos <= current:
		return []FieldProblem{{Field: field, Problem: ProblemNotAllowed}}
	case pos >= length:
		return []FieldProblem{{Field: field, Problem: ProblemOutOfRange}}
	}
	return nil
}

// reorderQueue applies a move or a removal to the queue and returns the new
// queue, or the field problems of a position that is not a pending item. A
// move with shuffle off also moves the item in the original order: the
// pending original positions, sorted, are assigned in the new order.
func reorderQueue(rows []queueRow, current int, shuffle bool, op queueOp) ([]queueRow, []FieldProblem) {
	out := slices.Clone(rows)
	switch op.kind {
	case "remove":
		if pr := pendingProblem("/edit/position", op.remove.Position, len(rows), current); pr != nil {
			return nil, pr
		}
		return slices.Delete(out, op.remove.Position, op.remove.Position+1), nil
	case "move":
		pr := append(pendingProblem("/edit/fromPosition", op.move.FromPosition, len(rows), current),
			pendingProblem("/edit/toPosition", op.move.ToPosition, len(rows), current)...)
		if pr != nil {
			return nil, pr
		}
		it := out[op.move.FromPosition]
		out = slices.Delete(out, op.move.FromPosition, op.move.FromPosition+1)
		out = slices.Insert(out, op.move.ToPosition, it)
		if !shuffle {
			pending := out[current+1:]
			originals := make([]int32, len(pending))
			for i, r := range pending {
				originals[i] = r.original
			}
			slices.Sort(originals)
			for i := range pending {
				pending[i].original = originals[i]
			}
		}
		return out, nil
	}
	return nil, []FieldProblem{{Field: "/edit/op", Problem: ProblemUnknownValue}}
}

// maxShuffleDraws bounds the re-draws of shufflePending before it falls back
// to a rotation; with two distinct items a draw repeats the old order with
// probability at most 1/2, so the fallback is for a broken permute only.
const maxShuffleDraws = 64

// permute permutes n elements (Fisher-Yates) with the server's source.
func (s *appServer) permute(n int, swap func(i, j int)) {
	if s.shuffle != nil {
		s.shuffle(n, swap)
		return
	}
	rand.Shuffle(n, swap) //nolint:gosec // a play order, not security-relevant
}

// shufflePending returns the queue with the pending items (after current)
// in a random order (FR-AUDIO-014): the current and played items and the set
// of items stay, each row with its own cover. With two or more pending items
// that are not all the same item (library and item ID; file name and cover do
// not count) the order differs from the old one: a draw that
// repeats it is drawn again, and after maxShuffleDraws the old order is
// rotated by one, which differs whenever two items differ. Fewer than two
// pending items stay as they are.
func shufflePending(rows []queueRow, current int, permute func(n int, swap func(i, j int))) []queueRow {
	out := slices.Clone(rows)
	if current+1 >= len(out)-1 {
		return out
	}
	pending := out[current+1:]
	old := slices.Clone(pending)
	if !slices.ContainsFunc(old, func(r queueRow) bool { return !sameItem(r, old[0]) }) {
		return out // all alike: no order differs
	}
	swap := func(i, j int) { pending[i], pending[j] = pending[j], pending[i] }
	for range maxShuffleDraws {
		permute(len(pending), swap)
		if !slices.EqualFunc(pending, old, sameItem) {
			return out
		}
	}
	copy(pending, old[1:])
	pending[len(pending)-1] = old[0]
	return out
}

// unshufflePending returns the queue with the pending items in their original
// order (FR-AUDIO-014), ties by position.
func unshufflePending(rows []queueRow, current int) []queueRow {
	out := slices.Clone(rows)
	if current+1 < len(out) {
		slices.SortStableFunc(out[current+1:], func(a, b queueRow) int { return cmp.Compare(a.original, b.original) })
	}
	return out
}

// sameItem tells whether two rows are the same item for the shuffle: the same
// library and item ID, as the client sees them.
func sameItem(a, b queueRow) bool {
	return a.libraryID == b.libraryID && a.itemRef == b.itemRef
}

// shuffled is entries permuted (FR-AUDIO-014), with each entry's place in
// entries by item ID: the original order of a start with shuffle.
func (s *appServer) shuffled(entries []library.Entry) ([]library.Entry, map[string]int32) {
	out := slices.Clone(entries)
	ranks := make(map[string]int32, len(out))
	for i, e := range out {
		ranks[e.ItemID] = int32(i)
	}
	s.permute(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out, ranks
}

// appendPlan is what an append resolved before the transaction: the library
// as checked, and the items to append in order.
type appendPlan struct {
	library db.AudioLibrary
	items   []fileItem
	// skipped counts the files of the folder and its subfolders left out as
	// not supported or not readable (Queue.skipped, D-207).
	skipped int
	// limited is whether files beyond maxQueueItems were left out
	// (Queue.limited, D-251); they are not in skipped.
	limited bool
	// next puts the items right after the current one.
	next bool
	// libraries are the libraries of the items as they were checked.
	libraries map[pgtype.UUID]db.AudioLibrary
}

// EditQueue appends, moves or removes one pending item of a file session, or
// switches shuffle on or off (editQueue; FR-AUDIO-013, FR-AUDIO-014,
// IR-AUDIO-003). Outside any
// transaction: Use on the origin (none, or no session: 404), a file source
// (else 409 wrong_source), and for an append the library gate and probing
// (resolveAppend). Then one transaction under the session lock: the checks
// again, the incarnation (409 stale_incarnation) and the queue revision
// (409 stale_queue_revision), the edit, and the revision incremented once.
// The queue event and the session event go to the origin's audience after
// the commit. Shuffle off while it is off changes nothing and sends none.
func (s *appServer) EditQueue(ctx context.Context, req appapi.EditQueueRequestObject) (appapi.EditQueueResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs incarnation, queueRevision and edit.",
			FieldProblem{Field: "/edit", Problem: ProblemRequired}), nil
	}
	op, refusal := parseQueueEdit(req.Body.Edit)
	if refusal != nil {
		return *refusal, nil
	}
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}

	var plan *appendPlan
	if op.kind == "append" {
		var answer editAnswer
		if plan, answer = s.resolveAppend(ctx, c, id, req.Body, op.app); answer != nil {
			return answer, nil
		}
	}
	if op.kind == "add" {
		var answer editAnswer
		if plan, answer = s.resolveAdd(ctx, c, id, req.Body, op.add); answer != nil {
			return answer, nil
		}
	}
	q, aud, changed, answer := s.applyQueueEdit(ctx, c, id, req.Body, op, plan)
	if answer != nil {
		return answer, nil
	}
	if plan != nil {
		s.details.add(id, plan.library, plan.items)
	}
	if changed {
		s.queueChanged(ctx, store.UUIDOf(id), aud)
	}
	return appapi.EditQueue200JSONResponse(q), nil
}

// queueChanged prepares the next item again and tells of the new queue.
func (s *appServer) queueChanged(ctx context.Context, session uuid.UUID, aud events.Audience) {
	s.prepareAgain(session)
	s.publish(ctx, events.Changed(events.ResourceQueue, session), aud)
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, session), aud)
}

// resolveAppend is the part of an append that needs no lock and may take the
// library check timeout (as resolveFileStart does for a start): Use on the
// origin and a file source (as under the lock), a stale revision or
// incarnation (cheap, so no probing is wasted; checked again under the
// lock), Use on an enabled library (else 404, libraryForFiles; D-176), its
// availability refreshed (409 library_unavailable), the item inside the
// root (404) and the file, or the files of the folder and its subfolders
// (walkFolder), probed with the bounds of a start (400 item_unsupported).
func (s *appServer) resolveAppend(ctx context.Context, c Caller, id pgtype.UUID, body *appapi.QueueEdit, edit appapi.QueueEditEdit0) (*appendPlan, editAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	row, err := s.queries.GetPlaybackSession(dctx, id)
	var refusal, libRefusal apiError
	var l db.AudioLibrary
	if err == nil {
		p := row.PlaybackSession
		if refusal, err = queueGate(dctx, s.queries, c, p); err == nil && !refusal.refused() {
			if stale := staleBinding(p, body); stale != nil {
				cancel()
				return nil, stale
			}
			l, libRefusal, err = libraryForFiles(dctx, s.queries, c, pgtype.UUID{Bytes: edit.LibraryId, Valid: true})
		}
	}
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, errNotFound
	case err != nil:
		return nil, s.storeFailure(ctx, opEditQueue, err)
	case refusal.refused():
		return nil, refusal
	case libRefusal.refused():
		return nil, libRefusal
	}
	rel, err := library.DecodeItemID(edit.ItemId)
	if err != nil {
		return nil, errItemNotFound
	}
	l, err = s.refreshLibraryAvailability(ctx, opEditQueue, l)
	switch {
	case errors.Is(err, errLibraryGone):
		return nil, errLibraryNotFound
	case err != nil:
		return nil, s.storeFailure(ctx, opEditQueue, err)
	case !l.Enabled:
		return nil, errLibraryNotFound
	case l.Availability != string(appapi.LibraryAvailabilityAvailable):
		return nil, errLibraryUnavailable
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root not usable", slog.String("operation", opEditQueue), slog.String("reason", err.Error()))
		return nil, errLibraryUnavailable
	}

	var items []fileItem
	skipped := 0
	shuffle := edit.Shuffle != nil && *edit.Shuffle
	sort := edit.Sort
	if shuffle {
		sort = nil // ignored: the default order decides which files the limit takes
	}
	files, limited, err := s.walkFolder(ctx, l, root, rel, sort)
	switch {
	case errors.Is(err, library.ErrNotFolder):
		item, a := s.resolveFile(ctx, opEditQueue, root, rel)
		if a != nil {
			return nil, asEditAnswer(a)
		}
		items = []fileItem{item}
	case err != nil:
		return nil, asEditAnswer(s.fileReadFailure(ctx, opEditQueue, err))
	default:
		if shuffle {
			files, _ = s.shuffled(files)
		}
		var a startAnswer
		if items, skipped, a = s.resolveFolder(ctx, opEditQueue, root, files); a != nil {
			return nil, asEditAnswer(a)
		}
	}
	queueCovers(ctx, root, items)
	for i := range items {
		items[i].library = l.ID
	}
	return &appendPlan{library: l, items: items, skipped: skipped, limited: limited, libraries: map[pgtype.UUID]db.AudioLibrary{l.ID: l}}, nil
}

// asEditAnswer carries an error answer of the shared file helpers over; they
// only give apiError values.
func asEditAnswer(a startAnswer) editAnswer {
	if e, ok := a.(apiError); ok {
		return e
	}
	return apiError{code: errcode.InternalError, msg: "Internal server error."}
}

// staleBinding is the stale_incarnation or stale_queue_revision answer when
// the request does not match the session as read, otherwise nil.
func staleBinding(p db.PlaybackSession, body *appapi.QueueEdit) editAnswer {
	switch {
	case int64(body.Incarnation) != p.Incarnation:
		return staleIncarnation{current: int(p.Incarnation)}
	case p.QueueRevision != nil && int64(body.QueueRevision) != *p.QueueRevision:
		return staleQueueRevision{current: int(*p.QueueRevision)}
	}
	return nil
}

// applyQueueEdit is the transaction of an edit. Lock order: the session row
// (as nextQueueItem), then, for an append, the library row FOR SHARE
// (ShareLibrary), then the queue rows; a library change takes only its own
// row, so no cycle. changed is false when the edit changed nothing.
func (s *appServer) applyQueueEdit(ctx context.Context, c Caller, id pgtype.UUID, body *appapi.QueueEdit, op queueOp, plan *appendPlan) (_ appapi.Queue, _ events.Audience, changed bool, _ editAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return appapi.Queue{}, nil, false, s.storeFailure(ctx, opEditQueue, err)
	}
	defer store.RollbackLive(tx, dctx)
	fail := func(err error) (appapi.Queue, events.Audience, bool, editAnswer) {
		return appapi.Queue{}, nil, false, s.storeFailure(ctx, opEditQueue, err)
	}
	refuse := func(a editAnswer) (appapi.Queue, events.Audience, bool, editAnswer) {
		return appapi.Queue{}, nil, false, a
	}
	q := s.queries.WithTx(tx)

	l, err := q.LockPlaybackSession(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(errNotFound)
	} else if err != nil {
		return fail(err)
	}
	row, err := q.GetPlaybackSession(dctx, id)
	if err != nil {
		return fail(err)
	}
	p := row.PlaybackSession
	if refusal, err := queueGate(dctx, q, c, p); err != nil {
		return fail(err)
	} else if refusal.refused() {
		return refuse(refusal)
	}
	if l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) {
		return refuse(errQueueNotActive)
	}
	if stale := staleBinding(p, body); stale != nil {
		return refuse(stale)
	}
	cur := int(*p.QueueCurrentPosition)
	shuffle := shuffleOn(p)
	rows, err := loadQueueRows(dctx, q, id)
	if err != nil {
		return fail(err)
	}

	old := rows
	if plan != nil {
		if refusal, err := shareLibraries(dctx, q, c, plan.items, plan.libraries); err != nil {
			return fail(err)
		} else if refusal.refused() {
			return refuse(refusal)
		}
		// Appended items come last in the original order too.
		next := int32(0)
		for _, r := range rows {
			next = max(next, r.original+1)
		}
		if plan.next {
			rows = insertNext(rows, cur, plan.items)
		} else {
			rows = append(rows, musicRows(plan.items, next)...)
		}
		if err := rewriteQueueRows(dctx, q, id, old, rows); err != nil {
			return fail(err)
		}
	} else {
		switch {
		case op.kind == "shuffle" && !op.shuffle && !shuffle:
			libs, err := queueLibraries(dctx, q, c, rows)
			if err != nil {
				return fail(err)
			}
			return queueView(id, p.Incarnation, *p.QueueRevision, cur, false, rows, libs), nil, false, nil
		case op.kind == "shuffle":
			if op.shuffle {
				rows = shufflePending(rows, cur, s.permute)
			} else {
				rows = unshufflePending(rows, cur)
			}
			if shuffle != op.shuffle {
				shuffle = op.shuffle
				if err := q.SetSessionShuffle(dctx, db.SetSessionShuffleParams{ID: id, Shuffle: shuffle}); err != nil {
					return fail(err)
				}
			}
		default:
			out, problems := reorderQueue(rows, cur, shuffle, op)
			if problems != nil {
				return refuse(fieldErrors(errcode.ValidationFailed, "Only pending items after the current one can be moved or removed.", problems...))
			}
			rows = out
		}
		if err := rewriteQueueRows(dctx, q, id, old, rows); err != nil {
			return fail(err)
		}
	}
	rev, err := q.BumpQueueRevision(dctx, id)
	if err != nil {
		return fail(err)
	}
	aud, err := audience.Origin(dctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	if err != nil {
		return fail(err)
	}
	libs, err := queueLibraries(dctx, q, c, rows)
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(dctx); err != nil {
		return fail(err)
	}
	view := queueView(id, p.Incarnation, *rev, cur, shuffle, rows, libs)
	if plan != nil {
		// Only the answer to an append carries the counts (D-207) and says
		// that files were left out (D-251).
		added, skipped := len(plan.items), plan.skipped
		view.Added, view.Skipped = &added, &skipped
		if plan.limited {
			view.Limited = &plan.limited
		}
	}
	return view, aud, true, nil
}

// refused reports whether e is an answer rather than the zero apiError that
// the queue gates return when the request may go on.
func (e apiError) refused() bool {
	var none errcode.Code
	return e.code != none
}
