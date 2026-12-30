package httpapi

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The next item of a playing file session is opened ahead (ADR 0165): while
// an item plays, playback.Preparations calls prepareNext, which opens the
// item that would follow at its natural end and keeps the decode waiting.
// At that end the engine goes on with it at once (readyItems.lend) and the
// advance adopts it (ADR 0167). Any other advance, or the choice of that
// item, takes it (takeReady) instead of opening the file while nobody hears
// anything.

const opPrepareNext = "prepareNext"

const (
	// maxReadyItems bounds the prepared items of all sessions together, since
	// each holds a place of the decoder; motif-decoder's -max-procs counts
	// them in. A session beyond it opens its next item at the advance.
	maxReadyItems = 4
	// maxLookAhead is how many items after the current one are tried until
	// one opens.
	maxLookAhead = 10
	// readyRecheck is the wait before items that may only have been slow are
	// tried again behind one that opened; readyRetry the wait after a look in
	// which nothing opened.
	readyRecheck = 10 * time.Second
	readyRetry   = 30 * time.Second
	// An item prepared longer than readyMaxAge ago is opened anew readyLead
	// before the current one ends: its disk may sleep again by then.
	readyMaxAge = 5 * time.Minute
	readyLead   = 30 * time.Second
	// readyTries is how often an item that may only have been slow must fail,
	// readyRecheck apart, before an advance skips it without another try.
	readyTries = 2
	// readyHangs is how many looks at one item's successors may end on a
	// share that does not answer; then only a change leads to another one,
	// since each can leave calls stuck on the share (library.MaxCallsPerRoot).
	readyHangs = 2
)

// itemKey names the file of a queue item.
type itemKey struct {
	library pgtype.UUID
	ref     string
}

func keyOf(it db.ListQueueItemsRow) itemKey { return itemKey{library: it.LibraryID, ref: it.ItemRef} }

// preparedFile is an opened next item: its waiting decode, and the file it
// was opened from.
type preparedFile struct {
	key        itemKey
	file       fs.FileInfo
	durationMs *int64
	stream     playback.PCMStream
	at         time.Time
	// lent: the engine has the stream and plays it behind the current item.
	lent bool
}

// aheadFailure is why an item did not open ahead.
type aheadFailure struct {
	code appapi.PlaybackSessionFileLastItemErrorCode
	// slow is openedItem.slow.
	slow bool
	// tries counts the looks in which it failed while a later item was open;
	// at is the last failure, and fresh marks one of the present look, which
	// settle counts or discards.
	tries int
	at    time.Time
	fresh bool
}

// doubtful reports whether the failure may be the host's or the share's
// fault (no audio in time, not readable) rather than the file's.
func (f aheadFailure) doubtful() bool {
	return f.code == appapi.PlaybackSessionFileLastItemErrorCodeUnreadable
}

// readySession is what was prepared for a session while the item with token
// plays.
type readySession struct {
	token   uint64
	next    *preparedFile
	refused map[itemKey]aheadFailure
	// lap is the drawn order of the next lap for the queue at lapRevision
	// (lapOrder), so that the item prepared is the one the advance finds.
	lap         []int
	lapRevision int64
	lapCurrent  int32
	// hangs counts the looks a share without an answer ended.
	hangs int
	// changes counts the session's changes, and seen is their number when the
	// present look began. settled: a look ended with next as the item that
	// follows for certain.
	changes, seen uint64
	settled       bool
}

func (r *readySession) firm(k itemKey) bool {
	f, ok := r.refused[k]
	return ok && (!f.doubtful() || f.tries >= readyTries && r.next != nil)
}

func (r *readySession) closeNext() {
	if r.next != nil && !r.next.lent {
		_ = r.next.stream.Close()
	}
	r.next, r.settled = nil, false
}

// readyItems holds the prepared items. Only a session's own preparation adds
// to it; an advance takes from it and an end drops it at any time.
type readyItems struct {
	mu sync.Mutex
	m  map[uuid.UUID]*readySession
	// opening counts the places reserved for items being opened.
	opening int
}

// entry returns the session's entry, a new one when it has none; r.mu is held.
func (r *readyItems) entry(id uuid.UUID) *readySession {
	e := r.m[id]
	if e == nil {
		e = &readySession{}
		if r.m == nil {
			r.m = map[uuid.UUID]*readySession{}
		}
		r.m[id] = e
	}
	return e
}

// look begins a look at the session.
func (r *readyItems) look(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.entry(id)
	e.seen, e.settled = e.changes, false
}

// changed notes that the session changed: until the next look, nothing is
// known to follow.
func (r *readyItems) changed(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil {
		e.changes++
	}
}

// follow brings the session's entry in line with the item playing (token)
// and the items that may follow it. Another item playing forgets the
// refusals and the drawn lap; what no longer follows is forgotten, and a
// prepared file closed.
func (r *readyItems) follow(id uuid.UUID, token uint64, items []db.ListQueueItemsRow) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.entry(id)
	if e.token != token || e.refused == nil {
		e.token, e.refused, e.lap, e.hangs = token, map[itemKey]aheadFailure{}, nil, 0
		if e.next != nil && e.next.lent {
			e.closeNext() // it plays, or was given up
		}
	}
	follows := make(map[itemKey]bool, len(items))
	for _, it := range items {
		follows[keyOf(it)] = true
	}
	maps.DeleteFunc(e.refused, func(k itemKey, _ aheadFailure) bool { return !follows[k] })
	if e.next != nil && !follows[e.next.key] {
		e.closeNext()
	}
}

// setLap keeps the order drawn for the queue at revision while its item at
// current plays.
func (r *readyItems) setLap(id uuid.UUID, order []int, revision int64, current int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil {
		e.lap, e.lapRevision, e.lapCurrent = order, revision, current
	}
}

// lapOf returns the order kept for n items of the queue at revision while the
// item with token plays at current; nil: none. A look between a new item's
// Play and its commit draws for the item before, so the token alone does not do.
func (r *readyItems) lapOf(id uuid.UUID, token uint64, revision *int64, current int32, n int) []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil || revision == nil || e.token != token || e.lapRevision != *revision || e.lapCurrent != current || len(e.lap) != n {
		return nil
	}
	return e.lap
}

// ready reports whether k is the session's prepared file.
func (r *readyItems) ready(id uuid.UUID, k itemKey) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	return e != nil && e.next != nil && e.next.key == k
}

// state reports whether the session has a prepared file, and whether one of
// items before it is worth another try. Without such a one, the file is the
// one to follow (lend).
func (r *readyItems) state(id uuid.UUID, items []db.ListQueueItemsRow) (ready, doubt bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil {
		return false, false
	}
	for _, it := range items {
		k := keyOf(it)
		if e.next != nil && e.next.key == k {
			break
		}
		if _, failed := e.refused[k]; failed && !e.firm(k) {
			doubt = true
		}
	}
	e.settled = e.next != nil && !doubt
	return e.next != nil, doubt
}

// lend is playback.EngineOptions.Follow: it gives the engine the prepared
// file to play behind the item with token, unless the session changed since
// it was found or an item before it may still open. The entry stays, for the
// advance to find (lentItem).
func (r *readyItems) lend(id uuid.UUID, token uint64) (playback.PCMStream, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil || e.next == nil || e.next.lent || e.token != token || !e.settled || e.seen != e.changes {
		return nil, false
	}
	e.next.lent = true
	return e.next.stream, true
}

// lentItem reports whether the engine plays k behind the session's current
// item, and its duration.
func (r *readyItems) lentItem(id uuid.UUID, k itemKey) (durationMs *int64, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil || e.next == nil || !e.next.lent || e.next.key != k {
		return nil, false
	}
	return e.next.durationMs, true
}

// reserve takes a place for an item about to be opened; false: every place is
// held. put or free gives it back.
func (r *readyItems) reserve() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.opening
	for _, e := range r.m {
		if e.next != nil {
			n++
		}
	}
	if n >= maxReadyItems {
		return false
	}
	r.opening++
	return true
}

func (r *readyItems) free() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opening--
}

// expire closes a prepared file opened at or before t.
func (r *readyItems) expire(id uuid.UUID, t time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil && e.next != nil && !e.next.lent && !e.next.at.After(t) {
		e.closeNext()
	}
}

// put keeps p as the session's prepared file in place of any other one; it
// uses the place of reserve. It closes p when ctx, the preparation's, has
// ended: whoever ended it drops the session's entry only after that, so
// nothing stays behind.
func (r *readyItems) put(ctx context.Context, id uuid.UUID, p *preparedFile) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opening--
	e := r.m[id]
	if ctx.Err() != nil || e == nil {
		_ = p.stream.Close()
		return
	}
	e.closeNext()
	e.next = p
	delete(e.refused, p.key)
}

// refuse records that k did not open at at.
func (r *readyItems) refuse(id uuid.UUID, k itemKey, code appapi.PlaybackSessionFileLastItemErrorCode, slow bool, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil {
		e.refused[k] = aheadFailure{code: code, slow: slow, tries: e.refused[k].tries, at: at, fresh: true}
	}
}

// settle ends a look. With a verdict, its failures count when a later item is
// open; when none is, the host or the share may be at fault, and they and
// those before them say nothing about the files.
func (r *readyItems) settle(id uuid.UUID, verdict bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil {
		return
	}
	for k, f := range e.refused {
		if !f.fresh {
			continue
		}
		f.fresh = false
		switch {
		case verdict && e.next != nil:
			f.tries++
		case verdict:
			f.tries = 0
		}
		e.refused[k] = f
	}
}

// pass reports whether a look at now leaves k out: it is refused, or it
// failed less than readyRecheck ago.
func (r *readyItems) pass(id uuid.UUID, k itemKey, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil {
		return false
	}
	f, failed := e.refused[k]
	return failed && (e.firm(k) || now.Sub(f.at) < readyRecheck)
}

// hung records a look that a share without an answer ended, and reports
// whether another one is worth it.
func (r *readyItems) hung(id uuid.UUID) (again bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil {
		return false
	}
	e.hangs++
	return e.hangs < readyHangs
}

// refused returns why an advance may skip k without trying it again.
func (r *readyItems) refused(id uuid.UUID, k itemKey) (aheadFailure, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil && e.firm(k) {
		return e.refused[k], true
	}
	return aheadFailure{}, false
}

// take returns the session's prepared file when it is k; the caller owns it.
func (r *readyItems) take(id uuid.UUID, k itemKey) *preparedFile {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[id]
	if e == nil || e.next == nil || e.next.lent || e.next.key != k {
		return nil
	}
	p := e.next
	e.next, e.settled = nil, false
	return p
}

// drop closes and forgets what was prepared for the session.
func (r *readyItems) drop(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[id]; e != nil {
		e.closeNext()
		delete(r.m, id)
	}
}

// nextPlan is what may follow the current item of a session at its natural
// end, as the preparation sees it.
type nextPlan struct {
	items []db.ListQueueItemsRow
	// left is the time until the current item ends; nil when its duration is
	// not known.
	left *time.Duration
	// ended: the session is gone, or plays no file and never will.
	ended bool
}

// prepareAgain has the session's next item looked for again after a change of
// what it plays or of its queue.
func (s *appServer) prepareAgain(id uuid.UUID) {
	s.ready.changed(id)
	s.next.Kick(id)
}

// planNext reads the plan of a session that plays a file; false when it does
// not (paused, ended, another source).
func (s *appServer) planNext(ctx context.Context, id uuid.UUID) (plan nextPlan, plays bool, fail *apiError) {
	type read struct {
		p     *db.PlaybackSession
		items []db.ListQueueItemsRow
	}
	sid := pgtype.UUID{Bytes: id, Valid: true}
	token, playing := s.tokens.get(id)
	r, fail := readTx(ctx, s, opPrepareNext, func(ctx context.Context, q *db.Queries) (read, error) {
		row, err := q.GetPlaybackSession(ctx, sid)
		if errors.Is(err, pgx.ErrNoRows) {
			return read{}, nil
		}
		if err != nil {
			return read{}, err
		}
		items, err := q.ListQueueItems(ctx, sid)
		return read{p: &row.PlaybackSession, items: items}, err
	})
	if fail != nil {
		return nextPlan{}, false, fail
	}
	p := r.p
	if p == nil || p.Source != string(appapi.SourceKindFile) || p.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) {
		return nextPlan{ended: true}, false, nil
	}
	if !playing || p.SourceStatus != string(appapi.PlaybackSessionSourceStatusConnected) || p.QueueCurrentPosition == nil || p.QueueRevision == nil {
		return nextPlan{}, false, nil
	}
	t := lockedFile{id: sid, p: *p}
	c := s.advanceCandidates(t, advanceRequest{op: opPrepareNext, trigger: playback.TriggerNaturalEnd}, queueRowsOf(r.items))
	for _, pos := range c.candidates[:min(len(c.candidates), maxLookAhead)] {
		plan.items = append(plan.items, r.items[pos])
	}
	s.ready.follow(id, token, plan.items)
	if c.order != nil {
		s.ready.setLap(id, c.order, *p.QueueRevision, *p.QueueCurrentPosition)
	}
	if p.MediaDurationMs != nil {
		left := time.Duration(*p.MediaDurationMs-s.mediaPosition(t)) * time.Millisecond
		plan.left = &left
	}
	return plan, true, nil
}

// prepareNext is the playback.PrepareFunc: it opens the first item that
// would follow the current one and keeps it ready (lookAhead).
func (s *appServer) prepareNext(ctx context.Context, id uuid.UUID) time.Duration {
	ctx = context.WithValue(ctx, advanceRetryKey{}, true) // failures here are the advance's to report
	s.ready.look(id)
	plan, plays, fail := s.planNext(ctx, id)
	switch {
	case fail != nil:
		return readyRetry
	case !plays:
		s.ready.drop(id)
		if plan.ended {
			return playback.NothingToPrepare
		}
		return 0
	}
	ending := plan.left == nil || *plan.left <= readyLead
	if ending {
		s.ready.expire(id, s.now().Add(-readyMaxAge))
	}
	err := s.lookAhead(ctx, id, plan.items)
	s.ready.settle(id, err == nil)
	switch {
	case errors.Is(err, errItemCheckDeadline) && !s.ready.hung(id):
		return 0
	case err != nil:
		return readyRetry
	}
	ready, doubt := s.ready.state(id, plan.items)
	switch {
	case ready && doubt:
		return readyRecheck
	case doubt:
		return readyRetry
	case !ready:
		return 0
	case plan.left == nil:
		return readyMaxAge
	case !ending:
		return *plan.left - readyLead
	}
	return 0
}

// errNoReadyPlace ends a look without a verdict: other sessions hold every
// place (maxReadyItems).
var errNoReadyPlace = errors.New("no place for another prepared item")

// lookAhead opens the first of items that opens, unless one before it is
// ready already. Items that do not open are passed and remembered, so the
// advance skips them at once; one that may only have been slow is tried again
// by a later look. An error is no verdict on any item: a busy decoder, a
// share that hangs, the database. It holds no session lock and no database
// connection while it opens files.
func (s *appServer) lookAhead(ctx context.Context, id uuid.UUID, items []db.ListQueueItemsRow) error {
	roots := map[pgtype.UUID]*library.Root{}
	for _, it := range items {
		k := keyOf(it)
		if s.ready.ready(id, k) {
			return nil
		}
		if s.ready.pass(id, k, s.now()) {
			continue
		}
		if !s.ready.reserve() {
			return errNoReadyPlace
		}
		p, failed, err := s.openAhead(ctx, roots, it)
		if p != nil {
			s.ready.put(ctx, id, p)
			return nil
		}
		s.ready.free()
		if err != nil {
			return err
		}
		s.ready.refuse(id, k, failed.code, failed.slow, s.now())
	}
	return nil
}

// openAhead opens it as an advance would (openCandidate). The file's
// identity is read before, so a file replaced meanwhile is noticed when the
// prepared one is taken. p is nil for an item that does not open (failed).
func (s *appServer) openAhead(ctx context.Context, roots map[pgtype.UUID]*library.Root, it db.ListQueueItemsRow) (p *preparedFile, failed openedItem, err error) {
	at := s.now()
	ictx, cancel := context.WithTimeout(ctx, s.checkTimeout())
	defer cancel()
	file, infoErr := s.queueFileInfo(ictx, opPrepareNext, s.queries, roots, it)
	if infoErr != nil && (ictx.Err() != nil || errors.Is(infoErr, library.ErrHung)) {
		return nil, openedItem{}, errItemCheckDeadline // a second call would only hang too
	}
	opened, err := s.openCandidate(ctx, s.checkTimeout(), opPrepareNext, s.queries, roots, it)
	switch {
	case err != nil:
		return nil, openedItem{}, err
	case !opened.ok:
		return nil, opened, nil
	case infoErr != nil:
		opened.close()
		return nil, openedItem{}, infoErr
	}
	return &preparedFile{key: keyOf(it), file: file, durationMs: opened.durationMs, stream: opened.take(), at: at}, openedItem{}, nil
}

// queueFileInfo is the identity, size and modification time of a queue
// item's file, read through its library's root.
func (s *appServer) queueFileInfo(ctx context.Context, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, it db.ListQueueItemsRow) (fs.FileInfo, error) {
	root, err := s.queueRoot(ctx, op, q, roots, it.LibraryID)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, library.ErrUnavailable
	}
	rel, err := library.DecodeItemID(it.ItemRef)
	if err != nil {
		return nil, err
	}
	f, err := root.OpenFile(ctx, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // safe while a read that outlived Do runs (checkLibraryFile)
	info := make(chan fs.FileInfo, 1)
	if err := root.Do(ctx, func() error {
		fi, err := f.Stat()
		if err == nil {
			info <- fi
		}
		return err
	}); err != nil {
		return nil, err
	}
	return <-info, nil
}

// takeReady returns the session's prepared item when it is it and its file
// is still the one it was opened from; false: open it as usual. The library
// is read again (queueRoot, under the caller's transaction), and a file that
// cannot be looked at before pctx ends counts as changed.
func (s *appServer) takeReady(pctx context.Context, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, session pgtype.UUID, it db.ListQueueItemsRow) (openedItem, bool) {
	sid := store.UUIDOf(session)
	p := s.ready.take(sid, keyOf(it))
	if p == nil {
		return openedItem{}, false
	}
	now, err := s.queueFileInfo(pctx, op, q, roots, it)
	if err != nil || !os.SameFile(p.file, now) || p.file.Size() != now.Size() || !p.file.ModTime().Equal(now.ModTime()) {
		_ = p.stream.Close()
		s.log.LogAttrs(pctx, slog.LevelInfo, "prepared item not used: its file changed or did not answer", slog.String("operation", op),
			slog.String("session_id", sid.String()))
		return openedItem{}, false
	}
	s.log.LogAttrs(pctx, slog.LevelInfo, "prepared item taken", slog.String("operation", op), slog.String("session_id", sid.String()))
	return openedItem{ok: true, durationMs: p.durationMs, stream: p.stream}, true
}

// adoptable returns the item the engine plays behind the ended one when it is
// it and its library still allows it; the engine keeps the stream. false:
// another item is to play.
func (s *appServer) adoptable(ctx context.Context, op string, q *db.Queries, roots map[pgtype.UUID]*library.Root, sid uuid.UUID, it db.ListQueueItemsRow) (openedItem, bool, error) {
	durationMs, ok := s.ready.lentItem(sid, keyOf(it))
	if !ok || !s.media.Following(sid) {
		return openedItem{}, false, nil
	}
	root, err := s.queueRoot(ctx, op, q, roots, it.LibraryID)
	if err != nil || root == nil { // root nil: the usual open answers why
		return openedItem{}, false, err
	}
	return openedItem{ok: true, durationMs: durationMs, heard: true}, true, nil
}

// openNext is openCandidate for an advance: no second try of an item the
// preparation found not to open; at a natural end the item heard already
// (adoptable), else the prepared item when it is it. other is called before
// any item but the one heard already is opened. The look at the prepared file
// and a usual open after it share one check bound, so a candidate takes no
// longer than candidateTimeout.
func (s *appServer) openNext(dctx context.Context, check time.Duration, op string, natural bool, other func(), q *db.Queries, roots map[pgtype.UUID]*library.Root, session pgtype.UUID, it db.ListQueueItemsRow) (openedItem, error) {
	if f, ok := s.ready.refused(store.UUIDOf(session), keyOf(it)); ok {
		s.log.LogAttrs(dctx, slog.LevelInfo, "queue item skipped: it did not open ahead", slog.String("operation", op),
			slog.String("session_id", store.UUIDOf(session).String()), slog.String("code", string(f.code)))
		return openedItem{code: f.code, slowAhead: f.slow}, nil
	}
	if natural {
		if opened, ok, err := s.adoptable(dctx, op, q, roots, store.UUIDOf(session), it); ok || err != nil {
			return opened, err
		}
	}
	other()
	pctx, cancel := context.WithTimeout(dctx, check)
	defer cancel()
	if opened, ok := s.takeReady(pctx, op, q, roots, session, it); ok {
		return opened, nil
	}
	return s.openQueueItem(dctx, pctx, op, q, roots, it, 0)
}
