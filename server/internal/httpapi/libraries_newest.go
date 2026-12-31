package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Bounds of the looks for the newest covers (ADR 0141).
const (
	// newestCoversAge is the age from which the last result is too old, and
	// the wait after a second and each further failed look in a row.
	newestCoversAge = 10 * time.Minute
	// newestCoversRetry is the wait after a first failed look: the disks of a
	// NAS that slept through it are awake by then.
	newestCoversRetry = time.Minute
	// newestLookTime bounds one look. Its walk over the folders ends
	// newestLookupTime earlier, so what it saw still gets its covers.
	newestLookTime   = 5 * time.Minute
	newestLookupTime = 30 * time.Second
	// newestAlbums is how many albums are asked for a cover, newest first,
	// until appapi.RuleLibraryNewestCoversMaxItems have one.
	newestAlbums = 24
	// newestCoverSteps is one more than the albums can use (the image
	// lookup, the file list and the opened files of each), so a coverFinder
	// without steps was stopped by an error or the end of the context.
	newestCoverSteps = newestAlbums*(2+maxCoverFileTries) + 1
)

const newestCoversOp = "newest covers"

// NewestCoversOptions configures NewestCovers.
type NewestCoversOptions struct {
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

// NewestCovers keeps the covers of each library's newest albums in memory
// (Library.newestCovers; FR-AUDIO-021, D-252, D-256, ADR 0141, ADR 0146). The
// browser listener asks for looks (ask, markChanged) and reads the results (covers),
// which only touch memory; Run does the looks, one after the other. The
// methods of the handlers accept a nil *NewestCovers, which knows no covers.
type NewestCovers struct {
	srv *appServer
	// load reads a library with its availability checked now, and find looks
	// through its files; unit tests replace them.
	load func(ctx context.Context, id uuid.UUID) (db.AudioLibrary, error)
	find func(ctx context.Context, l db.AudioLibrary) ([]string, error)
	// changed tells those who see the library that its covers are others; unit
	// tests replace it too.
	changed func(ctx context.Context, id uuid.UUID)

	wake chan struct{} // holds one token when the queue may have grown

	mu    sync.Mutex
	libs  map[uuid.UUID]*newestEntry
	queue []uuid.UUID // libraries that wait for a look, each at most once
}

// libraryPlace is where a library's files are. Covers belong to it, so a
// library that is pointed elsewhere never shows those of its old place.
type libraryPlace struct{ kind, root, source string }

func placeOf(l db.AudioLibrary) libraryPlace {
	p := libraryPlace{kind: l.Kind, root: l.RootPath}
	if l.ExpectedMountSource != nil {
		p.source = *l.ExpectedMountSource
	}
	return p
}

// newestEntry is what is known about one library, guarded by
// NewestCovers.mu. A new entry takes its place when the library is found
// pointed elsewhere, so a look that still runs for the old one stores
// nothing.
type newestEntry struct {
	place libraryPlace
	// covers is the last result, never changed in place.
	covers []string
	// next is the time after which a look is due without a change; zero
	// before the first. After a failed look it is also when a change from
	// before that look is looked for again.
	next     time.Time
	failures int  // failed looks since the last result
	changed  bool // motif changed the files since the last look began
	waiting  bool // in the queue
	looking  bool // a look runs
}

// NewNewestCovers returns an empty store; Run does its looks.
func NewNewestCovers(o NewestCoversOptions) *NewestCovers {
	if o.Now == nil {
		o.Now = time.Now
	}
	n := &NewestCovers{
		srv: &appServer{
			queries: db.New(o.Pool), events: o.Events, library: o.Library, now: o.Now, log: logging.OrDiscard(o.Logger),
		},
		wake: make(chan struct{}, 1),
		libs: map[uuid.UUID]*newestEntry{},
	}
	n.load, n.find, n.changed = n.loadChecked, n.findCovers, n.publishChange
	return n
}

// ask queues a look at each available library whose last result is older than
// newestCoversAge, whose failed look may be repeated (finish), or that motif
// changed since the last look began. It does no file or database work and
// never waits for a look.
func (n *NewestCovers) ask(libs []db.AudioLibrary) {
	if n == nil {
		return
	}
	now := n.srv.now()
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, l := range libs {
		if l.Availability != string(appapi.LibraryAvailabilityAvailable) {
			continue
		}
		id, place := store.UUIDOf(l.ID), placeOf(l)
		e := n.libs[id]
		if e == nil || e.place != place {
			e = &newestEntry{place: place, waiting: e != nil && e.waiting}
			n.libs[id] = e
		}
		due := e.changed || (!e.looking && now.After(e.next))
		if e.waiting || !due {
			continue
		}
		e.waiting = true
		n.queue = append(n.queue, id)
	}
	if len(n.queue) > 0 {
		select {
		case n.wake <- struct{}{}:
		default:
		}
	}
}

// covers are the item IDs of the last look at the library where l is now,
// newest first; nil without any and while it is not available.
func (n *NewestCovers) covers(l db.AudioLibrary) []string {
	if n == nil || l.Availability != string(appapi.LibraryAvailabilityAvailable) {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	e := n.libs[store.UUIDOf(l.ID)]
	if e == nil || e.place != placeOf(l) {
		return nil
	}
	return e.covers
}

// markChanged makes the next request ask for a look at the library, whose
// files motif has just changed.
func (n *NewestCovers) markChanged(id pgtype.UUID) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if e := n.libs[store.UUIDOf(id)]; e != nil {
		e.changed = true
	}
}

// forget drops a deleted library.
func (n *NewestCovers) forget(id pgtype.UUID) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.libs, store.UUIDOf(id))
}

// Run does the looks asked for, one at a time, until ctx ends, which also
// ends the running one.
func (n *NewestCovers) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if n.lookNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-n.wake:
		}
	}
}

// lookNext does the look that has waited longest; false when none waits.
func (n *NewestCovers) lookNext(ctx context.Context) bool {
	id, e := n.begin()
	if e == nil {
		return false
	}
	var covers []string
	// A panic here is logged by supervise.Recover and counts as a failed look.
	// One inside a call to the files does not reach this goroutine: package
	// library recovers it and returns an error.
	err := supervise.Recover(n.srv.log, "newest covers look", func() (err error) {
		lctx, cancel := context.WithTimeout(ctx, newestLookTime)
		defer cancel()
		covers, err = n.look(lctx, id, e)
		return err
	})
	if n.finish(id, e, covers, err) {
		n.changed(ctx, id)
	}
	return true
}

// publishChange is NewestCovers.changed.
func (n *NewestCovers) publishChange(ctx context.Context, id uuid.UUID) {
	n.srv.publishLibrary(ctx, newestCoversOp, id)
}

// publishLibrary sends a `library` event to those who see the library now. It
// may have been published, disabled or deleted while the job op looked at it.
func (s *appServer) publishLibrary(ctx context.Context, op string, id uuid.UUID) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	l, err := s.queries.GetLibrary(dctx, pgtype.UUID{Bytes: id, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		s.storeFailure(dctx, op+" event", err)
	default:
		s.publishLibraryEvent(dctx, op, l.ID, l.Published, l.Enabled)
	}
}

// begin takes the first library that is still known off the queue; a nil
// entry means none.
func (n *NewestCovers) begin() (uuid.UUID, *newestEntry) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for len(n.queue) > 0 {
		id := n.queue[0]
		n.queue = n.queue[1:]
		if e := n.libs[id]; e != nil && e.waiting {
			// A change from here on may be missed by the look, so it counts
			// for the next one. An earlier one is covered by this look, or by
			// its repetition when it fails (finish).
			e.waiting, e.changed, e.looking = false, false, true
			return id, e
		}
	}
	return uuid.UUID{}, nil
}

// look finds the covers of the library as it is stored now. Every error is
// logged here.
func (n *NewestCovers) look(ctx context.Context, id uuid.UUID, e *newestEntry) ([]string, error) {
	l, err := n.load(ctx, id)
	switch {
	case errors.Is(err, errLibraryGone), errors.Is(err, context.Canceled):
		return nil, err
	case err != nil:
		n.srv.storeFailure(ctx, newestCoversOp, err)
		return nil, err
	case l.Availability != string(appapi.LibraryAvailabilityAvailable):
		return nil, library.ErrUnavailable // logged by the check
	}
	n.mu.Lock()
	if place := placeOf(l); e.place != place { // pointed elsewhere since the request
		e.place, e.covers = place, nil
	}
	n.mu.Unlock()
	covers, err := n.find(ctx, l)
	if err != nil && !errors.Is(err, context.Canceled) {
		msg := "look for the newest covers failed"
		if errors.Is(err, library.ErrUnavailable) {
			msg = "library unavailable"
		}
		n.srv.log.LogAttrs(ctx, slog.LevelInfo, msg,
			slog.String("operation", newestCoversOp), slog.String("library_id", id.String()), slog.String("reason", err.Error()))
	}
	return covers, err
}

// finish records the end of a look and reports whether the covers changed. A
// failed look keeps the last result and is repeated by a request after
// newestCoversRetry, each further one in a row after newestCoversAge, so a dead
// share is not asked on every request.
func (n *NewestCovers) finish(id uuid.UUID, e *newestEntry, covers []string, err error) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	wait := newestCoversAge
	if err == nil {
		e.failures = 0
	} else if e.failures++; e.failures == 1 {
		wait = newestCoversRetry
	}
	e.looking, e.next = false, n.srv.now().Add(wait)
	switch {
	case n.libs[id] != e: // deleted or pointed elsewhere meanwhile
		return false
	case errors.Is(err, errLibraryGone):
		delete(n.libs, id)
		return false
	case err != nil, slices.Equal(e.covers, covers):
		return false
	}
	e.covers = covers
	return true
}

// loadChecked is NewestCovers.load: errLibraryGone for a deleted library.
func (n *NewestCovers) loadChecked(ctx context.Context, id uuid.UUID) (db.AudioLibrary, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	l, err := n.srv.queries.GetLibrary(dctx, pgtype.UUID{Bytes: id, Valid: true})
	cancel()
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return l, errLibraryGone
	case err != nil:
		return l, fmt.Errorf("read library: %w", err)
	}
	return n.srv.refreshLibraryAvailability(ctx, newestCoversOp, l)
}

// findCovers is NewestCovers.find.
func (n *NewestCovers) findCovers(ctx context.Context, l db.AudioLibrary) ([]string, error) {
	root, err := n.srv.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		return nil, err
	}
	covers, incomplete, err := findNewestCovers(ctx, root)
	if incomplete {
		n.srv.log.LogAttrs(ctx, slog.LevelInfo, "newest albums taken from a part of the library",
			slog.String("library_id", store.UUIDOf(l.ID).String()))
	}
	return covers, err
}

// findNewestCovers returns the item IDs of the covers of the newest albums
// below root, newest first, each once, as getLibraryCover takes them. Albums
// without a cover are passed over. incomplete reports that a limit of the
// walk or the deadline of ctx left albums out; without any cover by then the
// deadline is an error.
func findNewestCovers(ctx context.Context, root *library.Root) (covers []string, incomplete bool, err error) {
	wctx, cancel := context.WithTimeout(ctx, newestLookTime-newestLookupTime)
	defer cancel()
	albums, incomplete, err := root.NewestFolders(wctx, newestAlbums, isAudioName)
	if err != nil {
		return nil, false, err //nolint:wrapcheck // logged by the caller
	}
	c := newCoverFinder(root, newestCoverSteps)
	for _, a := range albums {
		id := c.subfolderCover(ctx, a)
		if c.steps <= 0 { // stopped (newestCoverSteps)
			switch err := ctx.Err(); {
			case errors.Is(err, context.DeadlineExceeded) && len(covers) > 0:
				return covers, true, nil
			case err != nil:
				return nil, false, err //nolint:wrapcheck // the end of ctx
			}
			return nil, false, fmt.Errorf("%w: no answer while looking for covers", library.ErrUnavailable)
		}
		if id == "" || slices.Contains(covers, id) {
			continue
		}
		covers = append(covers, id)
		if len(covers) == appapi.RuleLibraryNewestCoversMaxItems {
			break
		}
	}
	if err := wctx.Err(); err != nil && len(covers) == 0 {
		return nil, false, err //nolint:wrapcheck // too little seen to say there is none
	}
	return covers, incomplete, nil
}

// adminLibraryView is the Library answer for an administrator: libraryView
// with the newest covers.
func (s *appServer) adminLibraryView(l db.AudioLibrary) appapi.Library {
	return s.withNewestCovers(libraryView(l, true), l)
}

// withNewestCovers adds the newest covers of l, where there are any, to its
// answer.
func (s *appServer) withNewestCovers(v appapi.Library, l db.AudioLibrary) appapi.Library {
	if covers := s.newest.covers(l); len(covers) > 0 {
		v.NewestCovers = &covers
	}
	return v
}
