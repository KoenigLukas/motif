package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/KoenigLukas/motif/server/internal/store"
)

// Known is what the index holds of a file, to tell whether it changed.
type Known struct {
	Size        int64
	ModifiedAt  time.Time
	CoverItemID string
	FileName    string
	Gone        bool // the file was not there at the last look
}

// Tracks reads what the index holds of a library, by item ID.
func Tracks(ctx context.Context, db Querier, lib pgtype.UUID) (map[string]Known, error) {
	rows, err := db.Query(ctx, `SELECT item_id, size_bytes, modified_at, cover_item_id, file_name, gone_at IS NOT NULL FROM music_tracks WHERE library_id = $1`, lib)
	if err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	defer rows.Close()
	out := map[string]Known{}
	for rows.Next() {
		var id string
		var k Known
		if err := rows.Scan(&id, &k.Size, &k.ModifiedAt, &k.CoverItemID, &k.FileName, &k.Gone); err != nil {
			return nil, fmt.Errorf("read index: %w", err)
		}
		out[id] = k
	}
	return out, rows.Err() //nolint:wrapcheck // from this package's statement
}

// Edits reads the corrections of a library, by item ID.
func Edits(ctx context.Context, db Querier, lib pgtype.UUID) (map[string]*Edit, error) {
	rows, err := db.Query(ctx, `SELECT item_id, title, artist, album, album_artist, genre, year, track_number FROM music_edits WHERE library_id = $1`, lib)
	if err != nil {
		return nil, fmt.Errorf("read edits: %w", err)
	}
	defer rows.Close()
	out := map[string]*Edit{}
	for rows.Next() {
		var id string
		e := &Edit{}
		if err := rows.Scan(&id, &e.Title, &e.Artist, &e.Album, &e.AlbumArtist, &e.Genre, &e.Year, &e.TrackNumber); err != nil {
			return nil, fmt.Errorf("read edit: %w", err)
		}
		out[id] = e
	}
	return out, rows.Err() //nolint:wrapcheck // from this package's statement
}

// batcher is a pool or a transaction.
type batcher interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// SaveTracks writes tracks, new ones and ones that changed. A track that is
// there keeps the time it was added.
func SaveTracks(ctx context.Context, db batcher, lib pgtype.UUID, tracks []Track) error {
	b := &pgx.Batch{}
	for _, t := range tracks {
		b.Queue(`INSERT INTO music_tracks (library_id, item_id, folder, file_name, title, tagged, artist, artist_name, artist_id, album, album_artist,
 album_artist_id, album_id, genre, year, track_number, disc_number, duration_ms, size_bytes, modified_at, added_at, cover_item_id, playable,
 artist_key, sort_title, sort_artist, sort_album, search)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)
 ON CONFLICT (library_id, item_id) DO UPDATE SET folder = excluded.folder, file_name = excluded.file_name, title = excluded.title, tagged = excluded.tagged,
 artist = excluded.artist, artist_name = excluded.artist_name, artist_id = excluded.artist_id, album = excluded.album, album_artist = excluded.album_artist,
 album_artist_id = excluded.album_artist_id, album_id = excluded.album_id, genre = excluded.genre, year = excluded.year, track_number = excluded.track_number,
 disc_number = excluded.disc_number, duration_ms = excluded.duration_ms, size_bytes = excluded.size_bytes, modified_at = excluded.modified_at,
 cover_item_id = excluded.cover_item_id, playable = excluded.playable AND music_tracks.copy_of IS NULL, artist_key = excluded.artist_key, sort_title = excluded.sort_title,
 sort_artist = excluded.sort_artist, sort_album = excluded.sort_album, search = excluded.search, gone_at = NULL`,
			lib, t.ItemID, t.Folder, t.FileName, t.Title, t.Tagged, t.Artist, t.ArtistName, t.ArtistID, t.Album, t.AlbumArtist, t.AlbumArtistID, t.AlbumID,
			t.Genre, t.Year, t.TrackNumber, t.DiscNumber, t.Duration.Milliseconds(), t.Size, t.ModifiedAt, t.AddedAt, t.CoverItemID, t.Playable,
			t.ArtistKey, t.SortTitle, t.SortArtist, t.SortAlbum, t.Search)
	}
	return wrap("save index", db.SendBatch(ctx, b).Close())
}

// SetCovers changes the covers of tracks whose folder got or lost its image.
func SetCovers(ctx context.Context, pool *pgxpool.Pool, lib pgtype.UUID, covers map[string]string) error {
	items := make([]string, 0, len(covers))
	refs := make([]string, 0, len(covers))
	for i, c := range covers {
		items, refs = append(items, i), append(refs, c)
	}
	_, err := pool.Exec(ctx, `UPDATE music_tracks t SET cover_item_id = c.cover FROM unnest($2::text[], $3::text[]) AS c(item, cover)
 WHERE t.library_id = $1 AND t.item_id = c.item`, lib, items, refs)
	return wrap("save covers", err)
}

// MoveTrack gives a track the item ID of the file it became, so favourites,
// playlists and plays go with a file that was renamed or moved.
func MoveTrack(ctx context.Context, pool *pgxpool.Pool, lib pgtype.UUID, from, to string) error {
	_, err := pool.Exec(ctx, `UPDATE music_tracks SET item_id = $3 WHERE library_id = $1 AND item_id = $2`, lib, from, to)
	return wrap("move track", err)
}

// keepGone is how long a song waits for its file: a drive may be away for a
// while, and its songs come back with their favourites, playlists and corrections.
const keepGone = 90 * 24 * time.Hour

// MissTracks marks the tracks whose files are gone, so that no list shows
// them, and removes those that were gone for long.
func MissTracks(ctx context.Context, pool *pgxpool.Pool, lib pgtype.UUID, items []string, now time.Time) error {
	if _, err := pool.Exec(ctx, `DELETE FROM music_tracks WHERE library_id = $1 AND gone_at < $2`, lib, now.Add(-keepGone)); err != nil {
		return fmt.Errorf("drop tracks: %w", err)
	}
	if len(items) == 0 {
		return nil
	}
	_, err := pool.Exec(ctx, `UPDATE music_tracks SET playable = false, gone_at = $3 WHERE library_id = $1 AND item_id = ANY($2)`, lib, items, now)
	return wrap("miss tracks", err)
}

// HideCopies keeps one song in the lists and hides its copies behind it.
// Their favourites, playlist entries and plays become those of the kept song.
func HideCopies(ctx context.Context, pool *pgxpool.Pool, lib pgtype.UUID, keep string, copies []string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { //nolint:wrapcheck // says what failed
		rows, err := tx.Query(ctx, `UPDATE music_tracks t SET copy_of = $2, playable = false WHERE t.library_id = $1 AND t.item_id <> $2
 AND (t.item_id = ANY($3) AND t.playable OR t.copy_of = ANY($3))
 AND EXISTS (SELECT FROM music_tracks k WHERE k.library_id = $1 AND k.item_id = $2 AND k.playable AND k.item_id <> ALL($3)) RETURNING t.item_id`, lib, keep, copies)
		if err != nil {
			return fmt.Errorf("hide copies: %w", err)
		}
		hidden, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("hide copies: %w", err)
		}
		for _, q := range []string{
			`INSERT INTO music_favourites (user_id, library_id, item_id, created_at) SELECT user_id, library_id, $2, min(created_at)
 FROM music_favourites WHERE library_id = $1 AND item_id = ANY($3) GROUP BY user_id, library_id ON CONFLICT DO NOTHING`,
			// A playlist that has the kept song, or two copies, holds it once.
			`DELETE FROM playlist_items i WHERE i.library_id = $1 AND i.item_id = ANY($3) AND EXISTS (SELECT FROM playlist_items k WHERE k.playlist_id = i.playlist_id
 AND k.library_id = $1 AND (k.item_id = $2 OR k.item_id = ANY($3) AND k.position < i.position))`,
			`UPDATE playlist_items SET item_id = $2 WHERE library_id = $1 AND item_id = ANY($3)`,
			`UPDATE music_plays SET item_id = $2 WHERE library_id = $1 AND item_id = ANY($3)`,
		} {
			if _, err := tx.Exec(ctx, q, lib, keep, hidden); err != nil {
				return fmt.Errorf("move to the kept song: %w", err)
			}
		}
		return nil
	})
}

// ShowCopies brings the hidden copies of the libraries back.
func ShowCopies(ctx context.Context, pool *pgxpool.Pool, libraries []pgtype.UUID) error {
	_, err := pool.Exec(ctx, `UPDATE music_tracks SET copy_of = NULL, playable = gone_at IS NULL WHERE library_id = ANY($1) AND copy_of IS NOT NULL`, libraries)
	return wrap("show copies", err)
}

// FreeCopies brings back the copies of a library whose kept song cannot be
// played any more.
func FreeCopies(ctx context.Context, pool *pgxpool.Pool, lib pgtype.UUID) error {
	_, err := pool.Exec(ctx, `UPDATE music_tracks t SET copy_of = NULL, playable = true FROM music_tracks k
 WHERE t.library_id = $1 AND t.gone_at IS NULL AND k.library_id = $1 AND k.item_id = t.copy_of AND NOT k.playable`, lib)
	return wrap("free copies", err)
}

// ForgetMissing removes the tracks of the libraries whose files are away, with
// all that belongs to them.
func ForgetMissing(ctx context.Context, pool *pgxpool.Pool, libraries []pgtype.UUID) error {
	_, err := pool.Exec(ctx, `DELETE FROM music_tracks WHERE library_id = ANY($1) AND gone_at IS NOT NULL`, libraries)
	return wrap("forget missing tracks", err)
}

// Correction is a song with the details the user gave it; no detail at all is
// the song as its file says.
type Correction struct {
	LibraryID pgtype.UUID
	Edit      Edit
	Track     Track
}

// Correct stores corrections and what the lists show of them, all or none, and
// remembers how the songs were for Undo.
func Correct(ctx context.Context, pool *pgxpool.Pool, user pgtype.UUID, corrections []Correction, now time.Time) error {
	songs := make([]Ref, len(corrections))
	tracks := map[pgtype.UUID][]Track{}
	for i, c := range corrections {
		songs[i] = Ref{LibraryID: c.LibraryID, ItemID: c.Track.ItemID}
		tracks[c.LibraryID] = append(tracks[c.LibraryID], c.Track)
	}
	return wrap("correct songs", pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := Remember(ctx, tx, user, songs, now); err != nil {
			return err
		}
		for i, c := range corrections {
			if err := saveEdit(ctx, tx, songs[i], c.Edit, now); err != nil {
				return err
			}
		}
		for lib, l := range tracks {
			if err := SaveTracks(ctx, tx, lib, l); err != nil {
				return err
			}
		}
		return nil
	}))
}

// saveEdit stores a correction; every field nil removes it.
func saveEdit(ctx context.Context, db execer, song Ref, e Edit, now time.Time) error {
	if e == (Edit{}) {
		_, err := db.Exec(ctx, `DELETE FROM music_edits WHERE library_id = $1 AND item_id = $2`, song.LibraryID, song.ItemID)
		return wrap("remove edit", err)
	}
	_, err := db.Exec(ctx, `INSERT INTO music_edits (library_id, item_id, title, artist, album, album_artist, genre, year, track_number, edited_at)
 SELECT library_id, item_id, $3, $4, $5, $6, $7, $8, $9, $10 FROM music_tracks WHERE library_id = $1 AND item_id = $2
 ON CONFLICT (library_id, item_id) DO UPDATE SET title = excluded.title, artist = excluded.artist, album = excluded.album,
 album_artist = excluded.album_artist, genre = excluded.genre, year = excluded.year, track_number = excluded.track_number, edited_at = excluded.edited_at`,
		song.LibraryID, song.ItemID, e.Title, e.Artist, e.Album, e.AlbumArtist, e.Genre, e.Year, e.TrackNumber, now)
	return wrap("save edit", err)
}

// SetFavourites marks songs the reader sees as favourites or takes the mark away.
func (r Reader) SetFavourites(ctx context.Context, pool *pgxpool.Pool, songs []Ref, favourite bool, now time.Time) error {
	libs, items := split(songs)
	var err error
	if favourite {
		_, err = pool.Exec(ctx, `INSERT INTO music_favourites (user_id, library_id, item_id, created_at)
 SELECT $1, t.library_id, t.item_id, $5 FROM unnest($2::uuid[], $3::text[]) AS w(library_id, item_id) JOIN music_tracks t USING (library_id, item_id)
 WHERE t.library_id = ANY($4) ON CONFLICT DO NOTHING`, r.UserID, libs, items, r.Libraries, now)
	} else {
		_, err = pool.Exec(ctx, `DELETE FROM music_favourites f USING unnest($2::uuid[], $3::text[]) AS w(library_id, item_id)
 WHERE f.user_id = $1 AND f.library_id = w.library_id AND f.item_id = w.item_id`, r.UserID, libs, items)
	}
	return wrap("save favourites", err)
}

func split(songs []Ref) (libs []pgtype.UUID, items []string) {
	libs, items = make([]pgtype.UUID, len(songs)), make([]string, len(songs))
	for i, s := range songs {
		libs[i], items[i] = s.LibraryID, s.ItemID
	}
	return libs, items
}

// Playlist is a playlist as a list shows it.
type Playlist struct {
	ID          uuid.UUID
	Name        string
	Own, Shared bool
	OwnerName   string
	Songs       int
	Duration    time.Duration
	Covers      []Ref
	Rules       *Rules // of a playlist that fills itself
}

// maxPlaylist is the most songs of one playlist.
const maxPlaylist = 5000

// Playlists reads the reader's playlists and the shared ones; with an ID only
// that one.
func (r Reader) Playlists(ctx context.Context, only uuid.UUID, search string) ([]Playlist, error) {
	a := args{r.UserID, r.Libraries}
	where := ""
	if only != uuid.Nil {
		where = ` AND l.id = ` + a.add(only)
	}
	where += searchIn("lower(l.name)", search, &a)
	rows, err := r.DB.Query(ctx, `SELECT l.id, l.name, l.user_id = $1, l.shared, u.username, l.rules, count(t.item_id)::integer, COALESCE(sum(t.duration_ms), 0)::bigint,
 COALESCE((array_agg(DISTINCT t.library_id::text || '/' || t.cover_item_id) FILTER (WHERE t.cover_item_id <> ''))[1:4], '{}')
 FROM playlists l JOIN users u ON u.id = l.user_id LEFT JOIN playlist_items i ON i.playlist_id = l.id
 LEFT JOIN music_tracks t ON t.library_id = i.library_id AND t.item_id = i.item_id AND t.playable AND t.library_id = ANY($2)
 WHERE (l.user_id = $1 OR l.shared)`+where+` GROUP BY l.id, u.username ORDER BY l.user_id = $1 DESC, lower(l.name), l.id`, a...)
	if err != nil {
		return nil, fmt.Errorf("read playlists: %w", err)
	}
	defer rows.Close()
	var out []Playlist
	for rows.Next() {
		var p Playlist
		var ms int64
		var covers []string
		if err := rows.Scan(&p.ID, &p.Name, &p.Own, &p.Shared, &p.OwnerName, &p.Rules, &p.Songs, &ms, &covers); err != nil {
			return nil, fmt.Errorf("read playlist: %w", err)
		}
		p.Duration, p.Covers = time.Duration(ms)*time.Millisecond, coverRefs(covers)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read playlists: %w", err)
	}
	var looks []func(context.Context) error
	for i := range out {
		if p := &out[i]; p.Rules != nil {
			looks = append(looks, func(ctx context.Context) error {
				g, err := r.Glance(ctx, Selection{View: ViewPlaylist, Key: p.ID.String(), Rules: p.Rules})
				p.Songs, p.Duration, p.Covers = g.Songs, g.Duration, g.Covers
				return err
			})
		}
	}
	return out, Together(ctx, looks...)
}

// CountPlaylists counts the playlists the reader sees.
func (r Reader) CountPlaylists(ctx context.Context) (n int, err error) {
	err = r.DB.QueryRow(ctx, `SELECT count(*) FROM playlists WHERE user_id = $1 OR shared`, r.UserID).Scan(&n)
	return n, wrap("count playlists", err)
}

// Together runs reads of one answer side by side, a few at a time so that one
// page does not take all connections to the database.
func Together(ctx context.Context, reads ...func(context.Context) error) error {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for _, read := range reads {
		g.Go(func() error { return read(ctx) })
	}
	return g.Wait() //nolint:wrapcheck // the reads say what failed
}

// playlistRules reads the rules of a playlist the reader sees; nil: it holds
// its songs itself.
func (r Reader) playlistRules(ctx context.Context, key string) (rules *Rules, err error) {
	id, err := uuid.Parse(key)
	if err != nil {
		return nil, ErrNoPlaylist
	}
	err = r.DB.QueryRow(ctx, `SELECT rules FROM playlists WHERE id = $1 AND (user_id = $2 OR shared)`, id, r.UserID).Scan(&rules)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoPlaylist
	}
	return rules, wrap("read playlist", err)
}

// CreatePlaylist creates a playlist of the reader and returns its ID; with
// rules it fills itself.
func (r Reader) CreatePlaylist(ctx context.Context, pool *pgxpool.Pool, name string, shared bool, rules *Rules, now time.Time) (uuid.UUID, error) {
	id, err := store.NewID()
	if err != nil {
		return uuid.Nil, err //nolint:wrapcheck // says what failed
	}
	_, err = pool.Exec(ctx, `INSERT INTO playlists (id, user_id, name, shared, rules, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`, id, r.UserID, name, shared, rules, now)
	return store.UUIDOf(id), wrap("create playlist", err)
}

// ErrRules is a change that does not fit: rules for a playlist that holds its
// songs itself, or songs for one that finds them by rules.
var ErrRules = errors.New("the playlist is of the other kind")

// UpdatePlaylist renames and shares the reader's own playlist; rules replace
// those it has.
func (r Reader) UpdatePlaylist(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, name string, shared bool, rules *Rules, now time.Time) error {
	if rules != nil {
		if old, err := r.playlistRules(ctx, id.String()); err != nil || old == nil {
			return cmp.Or(err, ErrRules)
		}
	}
	return owned(pool.Exec(ctx, `UPDATE playlists SET name = $3, shared = $4, rules = COALESCE($5, rules), updated_at = $6 WHERE id = $1 AND user_id = $2`, id, r.UserID, name, shared, rules, now))
}

// DeletePlaylist deletes the reader's own playlist.
func (r Reader) DeletePlaylist(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID) error {
	return owned(pool.Exec(ctx, `DELETE FROM playlists WHERE id = $1 AND user_id = $2`, id, r.UserID))
}

func owned(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoPlaylist
	}
	return wrap("change playlist", err)
}

// ErrOrder is a new order that does not fit the playlist.
var ErrOrder = errors.New("the order does not fit the playlist")

// listed is a song of a playlist; it is not there while its file is away or
// cannot be played.
type listed struct {
	Ref
	there bool
}

// change runs f on the locked own playlist with its songs and writes what f
// returns.
func (r Reader) change(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, now time.Time, f func(old []listed) ([]Ref, error)) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { //nolint:wrapcheck // the errors of f are looked at by the caller
		var ruled bool
		err := tx.QueryRow(ctx, `UPDATE playlists SET updated_at = $3 WHERE id = $1 AND user_id = $2 RETURNING rules IS NOT NULL`, id, r.UserID, now).Scan(&ruled)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNoPlaylist
		case err != nil:
			return fmt.Errorf("change playlist: %w", err)
		case ruled:
			return ErrRules
		}
		rows, err := tx.Query(ctx, `SELECT i.library_id, i.item_id, t.playable FROM playlist_items i JOIN music_tracks t USING (library_id, item_id) WHERE i.playlist_id = $1 ORDER BY i.position`, id)
		if err != nil {
			return fmt.Errorf("read playlist: %w", err)
		}
		old, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s listed, err error) {
			err = row.Scan(&s.LibraryID, &s.ItemID, &s.there)
			return s, err //nolint:wrapcheck // wrapped below
		})
		if err != nil {
			return fmt.Errorf("read playlist: %w", err)
		}
		songs, err := f(old)
		if err != nil {
			return err
		}
		libs, items := split(songs[:min(len(songs), maxPlaylist)])
		if _, err := tx.Exec(ctx, `DELETE FROM playlist_items WHERE playlist_id = $1`, id); err != nil {
			return fmt.Errorf("write playlist: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO playlist_items (playlist_id, position, library_id, item_id)
 SELECT $1, row_number() OVER (ORDER BY w.place) - 1, t.library_id, t.item_id
 FROM unnest($2::uuid[], $3::text[]) WITH ORDINALITY AS w(library_id, item_id, place) JOIN music_tracks t USING (library_id, item_id)`, id, libs, items)
		return wrap("write playlist", err)
	})
}

// AddSongs puts songs at the end of the reader's own playlist; one that is in
// it already stays where it is.
func (r Reader) AddSongs(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, songs []Ref, now time.Time) error {
	return r.change(ctx, pool, id, now, func(old []listed) ([]Ref, error) {
		there := make(map[Ref]bool, len(old)+len(songs))
		out := make([]Ref, 0, len(old)+len(songs))
		for _, s := range old {
			there[s.Ref] = true
			out = append(out, s.Ref)
		}
		for _, s := range songs {
			if !there[s] {
				there[s] = true
				out = append(out, s)
			}
		}
		return out, nil
	})
}

// Reorder keeps the songs at the places order names, in that order. Places
// count what the reader sees; songs they cannot play now go to the end.
func (r Reader) Reorder(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, order []int, now time.Time) error {
	return r.change(ctx, pool, id, now, func(old []listed) ([]Ref, error) {
		var shown, hidden []Ref
		for _, s := range old {
			if s.there && slices.Contains(r.Libraries, s.LibraryID) {
				shown = append(shown, s.Ref)
			} else {
				hidden = append(hidden, s.Ref)
			}
		}
		seen := make([]bool, len(shown))
		out := make([]Ref, 0, len(old))
		for _, p := range order {
			if p < 0 || p >= len(shown) || seen[p] {
				return nil, ErrOrder
			}
			seen[p] = true
			out = append(out, shown[p])
		}
		return append(out, hidden...), nil
	})
}

// AddPlay stores that the user heard a song; a song the index does not hold
// is left out.
func AddPlay(ctx context.Context, pool *pgxpool.Pool, user pgtype.UUID, song Ref, now time.Time) error {
	id, err := store.NewID()
	if err != nil {
		return err //nolint:wrapcheck // says what failed
	}
	_, err = pool.Exec(ctx, `INSERT INTO music_plays (id, user_id, library_id, item_id, played_at)
 SELECT $1, $2, library_id, item_id, $5 FROM music_tracks WHERE library_id = $3 AND item_id = $4`, id, user, song.LibraryID, song.ItemID, now)
	return wrap("save play", err)
}

// ForgetPlays deletes what was heard more than a year ago and tells how much
// that was.
func ForgetPlays(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int64, error) {
	tag, err := pool.Exec(ctx, `DELETE FROM music_plays WHERE played_at < $1`, now.AddDate(-1, 0, 0))
	return tag.RowsAffected(), wrap("forget old plays", err)
}

// Playing is a song that plays now for the user who started it.
type Playing struct {
	Session  uuid.UUID
	Position int
	User     pgtype.UUID
	Song     Ref
}

// PlayingNow reads the current songs of the file sessions that play.
func PlayingNow(ctx context.Context, db Querier) ([]Playing, error) {
	rows, err := db.Query(ctx, `SELECT s.id, q.position, s.started_by, q.library_id, q.item_ref FROM playback_sessions s
 JOIN queue_items q ON q.session_id = s.id AND q.position = s.queue_current_position
 WHERE s.source = 'file' AND s.lifecycle = 'active' AND s.source_status = 'connected' AND s.started_by IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("read playing songs: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Playing, err error) { //nolint:wrapcheck // from this package's statement
		err = row.Scan(&p.Session, &p.Position, &p.User, &p.Song.LibraryID, &p.Song.ItemID)
		return p, err //nolint:wrapcheck // from this package's statement
	})
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
