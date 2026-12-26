package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Bounds of the later lookups of queue details (ADR 0148).
const (
	// detailsChunk is how many items one turn of a queue looks at, and how
	// many one transaction stores.
	detailsChunk = 200
	// detailsFirstWait is the least time between the first two stores of one
	// queue; it doubles up to detailsMaxWait, since every store makes the
	// open pages read the whole queue again.
	detailsFirstWait = 2 * time.Second
	detailsMaxWait   = 16 * time.Second
	// detailsRetry is the wait after a failed turn (a share that does not
	// answer, one unreadable file, a store that failed), detailsTries how many
	// of them in a row end the work. After each one the next turn takes
	// detailsNarrow times fewer items, so one bad file is soon alone.
	detailsRetry  = 30 * time.Second
	detailsTries  = 5
	detailsNarrow = 8
)

const queueDetailsOp = "queue details"

// QueueDetailsOptions configures QueueDetails.
type QueueDetailsOptions struct {
	Pool *pgxpool.Pool
	// Events is the hub of the browser listener (ADR 0012).
	Events *events.Hub
	// Library is the file access configuration, the same as the browser
	// listener's.
	Library library.Options
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// QueueDetails finds the titles, artists and covers that a start or an append
// had no time for (FR-APP-016, FR-AUDIO-021, ADR 0148). The browser listener
// hands the items over (add), which only touches memory; Run reads the files,
// one turn per queue after the other, so a long queue on a slow share does
// not hold up a short one. The work is lost at a restart, as the sessions are.
// add accepts a nil *QueueDetails, which finds nothing.
type QueueDetails struct {
	srv *appServer
	// probe is Root.ProbeFiles; tests replace it.
	probe func(ctx context.Context, root *library.Root, rels []string) ([]library.FileProbe, error)
	wake  chan struct{} // holds one token when there may be new work

	mu    sync.Mutex
	works []*detailsWork // in the order of their turns
}

// detailsWork is what is left to find for the items of one start or append.
// Only Run changes it after add.
type detailsWork struct {
	session pgtype.UUID
	library db.AudioLibrary
	items   []fileItem // not looked at completely, in queue order
	found   []fileItem // looked at, with something to store
	covers  *coverFinder
	size    int       // items of the next turn
	next    time.Time // no turn before
	store   time.Time // no store before, unless the work ends
	wait    time.Duration
	failed  int // failed turns in a row
}

// NewQueueDetails returns an empty QueueDetails; Run does its work.
func NewQueueDetails(o QueueDetailsOptions) *QueueDetails {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &QueueDetails{
		srv: &appServer{
			pool: o.Pool, queries: db.New(o.Pool), events: o.Events, library: o.Library, now: o.Now, log: logging.OrDiscard(o.Logger),
		},
		probe: func(ctx context.Context, root *library.Root, rels []string) ([]library.FileProbe, error) {
			return root.ProbeFiles(ctx, rels)
		},
		wake: make(chan struct{}, 1),
	}
}

// add takes over the items of a committed start or append that were not
// looked at completely. It does no file or database work.
func (d *QueueDetails) add(session pgtype.UUID, l db.AudioLibrary, items []fileItem) {
	if d == nil {
		return
	}
	var open []fileItem
	for _, it := range items {
		if !it.complete() {
			open = append(open, it)
		}
	}
	if len(open) == 0 {
		return
	}
	d.mu.Lock()
	d.works = append(d.works, &detailsWork{session: session, library: l, items: open, size: detailsChunk, wait: detailsFirstWait})
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run looks for the details until ctx ends.
func (d *QueueDetails) Run(ctx context.Context) {
	for ctx.Err() == nil {
		w, wait := d.take()
		if w != nil {
			d.turn(ctx, w)
			continue
		}
		if wait <= 0 {
			wait = time.Hour // no work: add wakes it
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-d.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// take removes the first work whose turn is due. Without one it returns the
// time until the next is, zero when there is no work.
func (d *QueueDetails) take() (*detailsWork, time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.srv.now()
	var wait time.Duration
	for i, w := range d.works {
		left := w.next.Sub(now)
		if left <= 0 {
			d.works = append(d.works[:i:i], d.works[i+1:]...)
			return w, 0
		}
		if wait == 0 || left < wait {
			wait = left
		}
	}
	return nil, wait
}

// turn looks at the next items of w, stores what is due and puts w back at
// the end unless it is done, given up or its session is over.
func (d *QueueDetails) turn(ctx context.Context, w *detailsWork) {
	again := false
	// A panic is logged by supervise.Recover and ends this work only.
	_ = supervise.Recover(d.srv.log, "queue details turn", func() error {
		again = d.step(ctx, w)
		return nil
	})
	if again && ctx.Err() == nil {
		d.mu.Lock()
		d.works = append(d.works, w)
		d.mu.Unlock()
	}
}

// step is one turn; it reports whether w has more to do.
func (d *QueueDetails) step(ctx context.Context, w *detailsWork) bool {
	live, err := d.plays(ctx, w)
	if err == nil && !live {
		return false
	}
	if err == nil && len(w.items) > 0 {
		if err = d.look(ctx, w); err == nil {
			w.failed = 0
		}
	}
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		d.fail(ctx, w, err)
	}
	givenUp := w.failed >= detailsTries
	if givenUp {
		// The tags of files whose cover was never reached are still good.
		for _, it := range w.items {
			if it.tags != (library.Tags{}) {
				w.found = append(w.found, it)
			}
		}
	}
	if len(w.found) > 0 && (givenUp || len(w.items) == 0 || !d.srv.now().Before(w.store)) {
		live, err := d.storeFound(ctx, w)
		switch {
		case err != nil && ctx.Err() != nil, err == nil && !live:
			return false
		case err != nil:
			d.fail(ctx, w, err)
			return w.failed < detailsTries
		}
		w.store = d.srv.now().Add(w.wait)
		w.wait = min(2*w.wait, detailsMaxWait)
	}
	return !givenUp && len(w.items) > 0
}

// fail counts and logs a failed turn and puts the next one off.
func (d *QueueDetails) fail(ctx context.Context, w *detailsWork, err error) {
	w.failed++
	w.next = d.srv.now().Add(detailsRetry)
	d.srv.log.LogAttrs(ctx, slog.LevelInfo, "queue details turn failed", slog.String("operation", queueDetailsOp),
		slog.String("session_id", store.UUIDOf(w.session).String()), slog.Int("items_left", len(w.items)), slog.String("reason", err.Error()))
}

// plays reports whether the session is still active, so no file is read for a
// playback that is over.
func (d *QueueDetails) plays(ctx context.Context, w *detailsWork) (bool, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	row, err := d.srv.queries.GetPlaybackSession(dctx, w.session)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && row.PlaybackSession.Lifecycle == string(appapi.PlaybackSessionLifecycleActive), err
}

// look reads the tags and covers of the next items, as far as one turn gets,
// and moves the completed ones to w.found. The error says why the turn got
// nowhere; its items then wait behind the others, since one of them alone may
// be the reason (a file with a read error fails the whole call).
func (d *QueueDetails) look(ctx context.Context, w *detailsWork) error {
	if w.covers == nil {
		l := w.library
		root, err := d.srv.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
		if err != nil {
			return err
		}
		w.covers = newCoverFinder(root, 0)
	}
	chunk := w.items[:min(w.size, len(w.items))]
	var at []int
	var rels []string
	for i, it := range chunk {
		if !it.probed {
			at, rels = append(at, i), append(rels, it.rel)
		}
	}
	var err error
	progress := false
	if len(rels) > 0 {
		var probes []library.FileProbe
		probes, err = d.probe(ctx, w.covers.root, rels)
		for i, p := range probes {
			if p.Done {
				chunk[at[i]].probed, chunk[at[i]].tags = true, p.Tags
				progress = true
			}
		}
	}
	if err == nil {
		// A folder's image and a file's picture each, and one to spare: no
		// steps left would mean "not reached".
		findCovers(ctx, w.covers, 2*len(chunk)+1, chunk)
	}
	// The items keep their order; the completed ones leave.
	left := make([]fileItem, 0, len(w.items))
	for _, it := range chunk {
		switch {
		case !it.complete():
			left = append(left, it)
		case it.cover != "" || it.tags != (library.Tags{}):
			w.found = append(w.found, it)
		}
	}
	if err == nil && !progress && len(left) == len(chunk) {
		err = library.ErrUnavailable
	}
	rest := w.items[len(chunk):]
	if err != nil {
		w.size = max(1, w.size/detailsNarrow)
		w.items = append(slices.Clone(rest), left...)
		return err
	}
	w.size = min(2*w.size, detailsChunk)
	w.items = append(left, rest...)
	return nil
}

// storeFound stores what was found and tells the pages, also when only a part
// was stored; the rest stays in w.found. live is false when the session is
// over.
func (d *QueueDetails) storeFound(ctx context.Context, w *detailsWork) (live bool, err error) {
	var aud events.Audience
	live = true
	for live && err == nil && len(w.found) > 0 {
		n := min(detailsChunk, len(w.found))
		var a events.Audience
		if a, live, err = d.storeItems(ctx, w, w.found[:n]); err != nil {
			break
		}
		w.found = w.found[n:]
		if a != nil {
			aud = a
		}
	}
	if aud != nil {
		id := store.UUIDOf(w.session)
		d.srv.publish(ctx, events.Changed(events.ResourceQueue, id), aud)
		d.srv.publish(ctx, events.Changed(events.ResourcePlaybackSession, id), aud)
	}
	return live, err
}

// storeItems fills the empty title, artist and cover of the queue's rows of
// the items, under the session lock: an edit rewrites rows from what it read
// under that lock, so neither loses the other's work. The queue revision
// stays, since the order does (ADR 0148). live is false when the session no
// longer plays; the audience is nil when nothing changed.
func (d *QueueDetails) storeItems(ctx context.Context, w *detailsWork, items []fileItem) (_ events.Audience, live bool, _ error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := d.srv.pool.Begin(dctx)
	if err != nil {
		return nil, false, err
	}
	defer store.RollbackLive(tx, dctx)
	q := d.srv.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(dctx, w.session)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	case l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive):
		return nil, false, nil
	}
	p := db.FillQueueItemDetailsParams{SessionID: w.session, LibraryID: w.library.ID}
	for _, it := range items {
		p.ItemRefs = append(p.ItemRefs, it.itemID)
		p.Titles = append(p.Titles, it.tags.Title)
		p.Artists = append(p.Artists, it.tags.Artist)
		p.CoverRefs = append(p.CoverRefs, it.cover)
	}
	n, err := q.FillQueueItemDetails(dctx, p)
	if err != nil || n == 0 {
		return nil, err == nil, err
	}
	row, err := q.GetPlaybackSession(dctx, w.session)
	if err != nil {
		return nil, false, err
	}
	s := row.PlaybackSession
	aud, err := audience.Origin(dctx, q, playback.SessionOrigin(s.OriginSpeakerID, s.OriginRoomID, s.OriginGroupID))
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(dctx); err != nil {
		return nil, false, err
	}
	return aud, true, nil
}
