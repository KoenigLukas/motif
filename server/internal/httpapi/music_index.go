package httpapi

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/music"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Bounds of the music index (ADR 0182).
const (
	// musicAge is the age from which a request for music starts a new look at
	// the files. Nobody asks at night, so the disks of a NAS sleep.
	musicAge = 10 * time.Minute
	// musicRetry is the wait after a look that failed; after further ones in a
	// row it is musicAge, so a dead share is not asked all the time.
	musicRetry = time.Minute
	// musicSettle is the wait after a change by motif, so that an upload of
	// many files makes few looks.
	musicSettle = 2 * time.Second
	// musicLookTime bounds one look.
	musicLookTime = 2 * time.Hour
	// musicFolders bounds the folders of one look.
	musicFolders = 50_000
	// musicReaders is how many songs are read at once: gentle on a small
	// board that plays music at the same time.
	musicReaders = 4
	// musicBatch is how many songs are read before they are stored.
	musicBatch = 200
	// musicHeard is how long a song plays until it counts as heard, and
	// musicPlaysEvery how often the playing songs are looked at.
	// musicForgetEvery is how often old songs heard are deleted.
	musicHeard       = 15 * time.Second
	musicPlaysEvery  = 5 * time.Second
	musicForgetEvery = time.Hour
)

const musicIndexOp = "music index"

// MusicIndexOptions configures MusicIndex.
type MusicIndexOptions struct {
	Pool   *pgxpool.Pool
	Events *events.Hub
	// Library is the file access configuration, the same as the browser
	// listener's.
	Library library.Options
	Logger  *slog.Logger
}

// MusicIndex keeps the songs of all libraries in the database (package music,
// ADR 0182). Handlers ask for looks and read the progress, which only touches
// memory; Run does the looks, one library after the other. The methods of the
// handlers accept a nil *MusicIndex.
type MusicIndex struct {
	srv  *appServer
	wake chan struct{}

	mu      sync.Mutex
	libs    map[uuid.UUID]*musicLibrary
	reading bool
	read    int
}

// musicLibrary is when a library is looked at next; zero: at once.
type musicLibrary struct {
	place libraryPlace
	due   time.Time // of a look nobody has to ask for; zero: none
	fresh time.Time // until then a request starts none
	// failures are the looks that failed since the last one that did not.
	failures int
}

// NewMusicIndex returns an index; Run keeps it.
func NewMusicIndex(o MusicIndexOptions) *MusicIndex {
	return &MusicIndex{
		srv: &appServer{
			pool: o.Pool, queries: db.New(o.Pool), events: o.Events, library: o.Library, now: time.Now, log: logging.OrDiscard(o.Logger),
		},
		wake: make(chan struct{}, 1),
		libs: map[uuid.UUID]*musicLibrary{},
	}
}

func (m *MusicIndex) kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// ask starts a look at the libraries whose last one is too old, or with now
// at every one.
func (m *MusicIndex) ask(libs []db.AudioLibrary, now bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := time.Now()
	for _, l := range libs {
		id, place := store.UUIDOf(l.ID), placeOf(l)
		e := m.libs[id]
		if e == nil || e.place != place {
			e = &musicLibrary{place: place}
			m.libs[id] = e
		}
		if now || t.After(e.fresh) {
			e.due = t
			m.kick()
		}
	}
}

// markChanged asks for a look at a library whose files motif has changed.
func (m *MusicIndex) markChanged(id pgtype.UUID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.libs[store.UUIDOf(id)]; e != nil {
		e.due = time.Now().Add(musicSettle)
		m.kick()
	}
}

// forget drops a deleted library.
func (m *MusicIndex) forget(id pgtype.UUID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.libs, store.UUIDOf(id))
}

// progress tells whether songs are read now and how many were so far. A
// library that waits for its first look counts, so that nobody is told that it
// is empty.
func (m *MusicIndex) progress() (reading bool, read int) {
	if m == nil {
		return false, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	reading = m.reading
	for _, e := range m.libs {
		reading = reading || e.fresh.IsZero()
	}
	return reading, m.read
}

func (m *MusicIndex) setProgress(reading bool, more int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !reading || !m.reading {
		m.read = 0
	}
	m.reading = reading
	m.read += more
}

// Run looks at every library once and then at those that are due, until ctx
// ends.
func (m *MusicIndex) Run(ctx context.Context) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	libs, err := m.srv.queries.ListLibraries(dctx)
	cancel()
	if err != nil {
		m.srv.storeFailure(ctx, musicIndexOp, err)
	}
	m.ask(libs, true)
	for ctx.Err() == nil {
		id, wait := m.next()
		if wait == 0 {
			m.look(ctx, id)
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-m.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// next is the library that is due, with no wait, or the wait until one is.
func (m *MusicIndex) next() (id uuid.UUID, wait time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wait = time.Hour
	for i, e := range m.libs {
		if e.due.IsZero() {
			continue
		}
		if left := time.Until(e.due); left < wait {
			id, wait = i, max(left, 0)
		}
	}
	if wait == 0 {
		// A change from here on may be missed by the look, so it asks again.
		m.libs[id].due = time.Time{}
	}
	return id, wait
}

func (m *MusicIndex) look(ctx context.Context, id uuid.UUID) {
	m.mu.Lock()
	e := m.libs[id]
	m.mu.Unlock()
	began := time.Now()
	read, changed := 0, false
	err := supervise.Recover(m.srv.log, "music index look", func() (err error) {
		lctx, cancel := context.WithTimeout(ctx, musicLookTime)
		defer cancel()
		read, changed, err = m.lookAt(lctx, id)
		return err
	})
	m.setProgress(false, 0)
	m.mu.Lock()
	if e != nil && m.libs[id] == e { // not deleted or pointed elsewhere meanwhile
		wait := musicAge
		if err == nil {
			e.failures = 0
		} else if e.failures++; e.failures == 1 {
			wait = musicRetry
		}
		e.fresh = time.Now().Add(wait)
	}
	m.mu.Unlock()
	if err != nil && !errors.Is(err, errLibraryGone) && ctx.Err() == nil {
		m.srv.log.LogAttrs(ctx, slog.LevelInfo, "music index not brought up to date",
			slog.String("library_id", id.String()), slog.String("reason", err.Error()))
	}
	if changed {
		m.srv.log.LogAttrs(ctx, slog.LevelInfo, "music index brought up to date", slog.String("library_id", id.String()),
			slog.Int("read", read), slog.Duration("took", time.Since(began)))
		m.publish(ctx, id)
	}
}

func (m *MusicIndex) publish(ctx context.Context, id uuid.UUID) {
	if m == nil {
		return
	}
	m.srv.publishLibrary(ctx, musicIndexOp, id)
}

// musicFile is a file found by a look, with the image of its folder.
type musicFile struct {
	library.Entry
	image string
}

// lookAt brings the index of one library up to date: it lists all folders,
// follows files that moved, reads the files that are new, changed or back, and
// hides the songs of those that are gone. A library that cannot be read keeps its songs.
func (m *MusicIndex) lookAt(ctx context.Context, id uuid.UUID) (read int, changed bool, err error) {
	lib := pgtype.UUID{Bytes: id, Valid: true}
	l, err := m.srv.queries.GetLibrary(ctx, lib)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		m.forget(lib)
		return 0, false, errLibraryGone
	case err != nil:
		return 0, false, err //nolint:wrapcheck // logged by look
	case !l.Enabled:
		return 0, false, nil
	}
	if l, err = m.srv.refreshLibraryAvailability(ctx, musicIndexOp, l); err != nil {
		return 0, false, err
	}
	if l.Availability != string(appapi.LibraryAvailabilityAvailable) {
		return 0, false, library.ErrUnavailable
	}
	root, err := m.srv.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		return 0, false, err
	}
	files, incomplete, err := musicFiles(ctx, root)
	if err != nil {
		return 0, false, err
	}
	known, err := music.Tracks(ctx, m.srv.pool, lib)
	if err != nil {
		return 0, false, err //nolint:wrapcheck // says what failed
	}
	p := planMusic(files, known)
	if incomplete {
		p.gone = nil // it may be in a folder that was not listed
	}
	for _, mv := range p.moved {
		if err := music.MoveTrack(ctx, m.srv.pool, lib, mv.from, mv.to); err != nil {
			return 0, false, err //nolint:wrapcheck // says what failed
		}
	}
	now := time.Now()
	if err := music.MissTracks(ctx, m.srv.pool, lib, p.gone, now); err != nil {
		return 0, false, err //nolint:wrapcheck // says what failed
	}
	if len(p.covers) > 0 {
		if err := music.SetCovers(ctx, m.srv.pool, lib, p.covers); err != nil {
			return 0, false, err //nolint:wrapcheck // says what failed
		}
	}
	var failed error // of single files; the look goes on, but is repeated soon
	for part := range slices.Chunk(p.read, musicBatch) {
		m.setProgress(true, 0)
		infos := make([]*library.TrackInfo, len(part))
		var missed atomic.Int32
		if err := supervise.Each(m.srv.log, "music index", len(part), musicReaders, func(i int) (err error) {
			infos[i], err = readMusic(ctx, root, part[i])
			// One bad file must not keep the others out; more are a dead share.
			if errors.Is(err, library.ErrUnavailable) && missed.Add(1) <= musicReaders {
				return nil
			}
			return err
		}); err != nil {
			return read, read > 0, err //nolint:wrapcheck // logged by look
		}
		if missed.Load() > 0 {
			failed = library.ErrUnavailable
		}
		// Read only now, so that a correction made meanwhile is not lost.
		edits, err := music.Edits(ctx, m.srv.pool, lib)
		if err != nil {
			return read, read > 0, err //nolint:wrapcheck // says what failed
		}
		var save []music.Track
		for i, info := range infos {
			if info == nil {
				continue
			}
			t := trackOf(id, part[i], *info, edits[part[i].ItemID])
			// The first look at a library takes the age of the files, so the
			// newest music is what was newest before.
			if t.AddedAt = now; len(known) == 0 && t.ModifiedAt.Before(now) {
				t.AddedAt = t.ModifiedAt
			}
			save = append(save, t)
		}
		if err := music.SaveTracks(ctx, m.srv.pool, lib, save); err != nil {
			return read, read > 0, err //nolint:wrapcheck // says what failed
		}
		read += len(save)
		m.setProgress(true, len(part))
	}
	if err := music.FreeCopies(ctx, m.srv.pool, lib); err != nil {
		return read, read > 0, err //nolint:wrapcheck // says what failed
	}
	return read, len(p.moved)+len(p.gone)+len(p.covers)+read > 0, failed
}

// readMusic reads one file; nil without an error for one that went away or
// cannot be opened.
func readMusic(ctx context.Context, root *library.Root, f musicFile) (*library.TrackInfo, error) {
	info, err := root.ReadTrack(ctx, f.Rel)
	switch {
	case errors.Is(err, library.ErrUnavailable), ctx.Err() != nil:
		return nil, cmp.Or(err, ctx.Err()) //nolint:wrapcheck // logged by look
	case err != nil:
		return nil, nil //nolint:nilerr // the next look finds out whether it is still there
	}
	return &info, nil
}

// trackOf is the track of a file with what was read of it and its correction.
func trackOf(lib uuid.UUID, f musicFile, info library.TrackInfo, edit *music.Edit) music.Track {
	t := music.NewTrack(lib.String(), f.Entry, info, edit)
	if t.CoverItemID = f.image; f.image == "" && info.HasCover {
		t.CoverItemID = f.ItemID
	}
	return t
}

// musicFiles lists the audio files of all folders; incomplete: there are more
// folders than one look takes.
func musicFiles(ctx context.Context, root *library.Root) (files []musicFile, incomplete bool, err error) {
	incomplete, err = root.EachFolder(ctx, musicFolders, func(l library.Listing) {
		image := ""
		if l.HasImage {
			image = l.Image.Entry.ItemID
		}
		for _, e := range l.Entries {
			if e.Type != library.EntryFolder && isAudioName(e.Rel) {
				e.ModifiedAt = e.ModifiedAt.Truncate(time.Microsecond) // as the database keeps it
				files = append(files, musicFile{Entry: e, image: image})
			}
		}
	})
	return files, incomplete, err //nolint:wrapcheck // logged by look
}

// musicPlan is what a look has to do.
type musicPlan struct {
	read   []musicFile
	moved  []musicMove
	gone   []string
	covers map[string]string // tracks whose folder got another image
}

type musicMove struct{ from, to string }

// planMusic compares the files with the index. A file that is new and has the
// size and time of one that is gone is that file, moved or renamed.
func planMusic(files []musicFile, known map[string]music.Known) musicPlan {
	p := musicPlan{covers: map[string]string{}}
	type mark struct {
		size int64
		time int64
	}
	there := make(map[string]bool, len(files))
	for _, f := range files {
		there[f.ItemID] = true
	}
	lost := map[mark][]string{}
	for id, k := range known {
		if !there[id] {
			m := mark{k.Size, k.ModifiedAt.UnixMicro()}
			lost[m] = append(lost[m], id)
		}
	}
	for _, f := range files {
		k, ok := known[f.ItemID]
		if !ok {
			m := mark{f.Size, f.ModifiedAt.UnixMicro()}
			if from := lost[m]; len(from) > 0 {
				p.moved = append(p.moved, musicMove{from[0], f.ItemID})
				lost[m] = from[1:]
			}
			p.read = append(p.read, f)
			continue
		}
		switch {
		case k.Gone, k.Size != f.Size, !k.ModifiedAt.Equal(f.ModifiedAt):
			p.read = append(p.read, f)
		case f.image != "" && k.CoverItemID != f.image:
			p.covers[f.ItemID] = f.image
		case f.image == "" && k.CoverItemID != "" && k.CoverItemID != f.ItemID:
			p.read = append(p.read, f) // its folder lost its image; it may have an own one
		}
	}
	for _, ids := range lost {
		for _, id := range ids {
			if !known[id].Gone {
				p.gone = append(p.gone, id)
			}
		}
	}
	return p
}

// RunPlays remembers for each user the songs they heard, until ctx ends: a
// song counts once it played for musicHeard. It only looks at the playing
// sessions from the outside, so playback does not depend on it. What was heard
// more than a year ago is forgotten.
func (m *MusicIndex) RunPlays(ctx context.Context) {
	type heard struct {
		music.Playing
		since  time.Time
		stored bool
	}
	playing := map[uuid.UUID]*heard{}
	var forgot time.Time
	tick := time.NewTicker(musicPlaysEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		qctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
		now, err := music.PlayingNow(qctx, m.srv.pool)
		if err == nil {
			seen := map[uuid.UUID]bool{}
			for _, p := range now {
				seen[p.Session] = true
				h := playing[p.Session]
				if h == nil || h.Playing != p {
					playing[p.Session] = &heard{Playing: p, since: time.Now()}
					continue
				}
				if !h.stored && time.Since(h.since) >= musicHeard-musicPlaysEvery {
					h.stored = true
					if err := music.AddPlay(qctx, m.srv.pool, p.User, p.Song, time.Now()); err != nil {
						m.srv.log.LogAttrs(ctx, slog.LevelInfo, "song heard not stored", slog.String("reason", err.Error()))
					}
				}
			}
			for id := range playing {
				if !seen[id] {
					delete(playing, id)
				}
			}
		}
		if time.Since(forgot) >= musicForgetEvery {
			forgot = time.Now()
			if _, err := music.ForgetPlays(qctx, m.srv.pool, forgot); err != nil {
				m.srv.log.LogAttrs(ctx, slog.LevelInfo, "old songs heard not deleted", slog.String("reason", err.Error()))
			}
		}
		cancel()
	}
}

// readCorrections reads the files of items again and puts the changes on top of
// what was corrected before. Nothing is stored.
func (s *appServer) readCorrections(ctx context.Context, lib pgtype.UUID, items map[string]*appapi.MusicTagChange) ([]music.Correction, error) {
	l, err := s.queries.GetLibrary(ctx, lib)
	if err != nil {
		return nil, err //nolint:wrapcheck // logged by the handler
	}
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		return nil, library.ErrUnavailable
	}
	known, err := music.Tracks(ctx, s.pool, lib)
	if err != nil {
		return nil, err //nolint:wrapcheck // says what failed
	}
	edits, err := music.Edits(ctx, s.pool, lib)
	if err != nil {
		return nil, err //nolint:wrapcheck // says what failed
	}
	var out []music.Correction
	for item, b := range items {
		k, ok := known[item]
		rel, err := library.DecodeItemID(item)
		if !ok || err != nil {
			continue
		}
		f := musicFile{Entry: library.Entry{ItemID: item, Rel: rel, Name: k.FileName, Size: k.Size, ModifiedAt: k.ModifiedAt}}
		if k.CoverItemID != item {
			f.image = k.CoverItemID
		}
		info, err := readMusic(ctx, root, f)
		if err != nil {
			return nil, err
		}
		if info == nil {
			continue
		}
		var e music.Edit
		if old := edits[item]; old != nil {
			e = *old
		}
		e = corrected(e, b)
		out = append(out, music.Correction{LibraryID: lib, Edit: e, Track: trackOf(store.UUIDOf(lib), f, *info, &e)})
	}
	return out, nil
}
