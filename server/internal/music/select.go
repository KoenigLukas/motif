package music

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/library"
)

// Views of a selection (MusicView of app-api.yaml).
const (
	ViewAll            = "allSongs"
	ViewSongs          = "songs"
	ViewAlbum          = "album"
	ViewArtist         = "artist"
	ViewGenre          = "genre"
	ViewDecade         = "decade"
	ViewPlaylist       = "playlist"
	ViewFavourites     = "favourites"
	ViewRecentlyAdded  = "recentlyAdded"
	ViewRecentlyPlayed = "recentlyPlayed"
	ViewMostPlayed     = "mostPlayed"
	ViewNeverPlayed    = "neverPlayed"
	ViewForgotten      = "forgotten"
)

// mixSongs is how many songs the views have that take the best of many.
const mixSongs = 100

// ErrNoPlaylist is the answer to a playlist the caller does not see.
var ErrNoPlaylist = errors.New("no such playlist")

// Ref names a song.
type Ref struct {
	LibraryID pgtype.UUID
	ItemID    string
}

// Selection names songs by what a list shows, so what is seen is what plays.
type Selection struct {
	View, Key, Search, Sort string
	Songs                   []Ref
	// Rules are those of the playlist, once it was read; only ViewPlaylist has them.
	Rules *Rules
}

// Reader reads the index for one user: only songs of the libraries they can
// play from are ever seen.
type Reader struct {
	DB        Querier
	UserID    pgtype.UUID
	Libraries []pgtype.UUID
}

// Querier is a pool or a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Song is a track as a list shows it.
type Song struct {
	LibraryID pgtype.UUID
	Track
	Favourite bool
	Plays     int
}

// Page is a part of a list; Limit 0 means all.
type Page struct{ Limit, Offset int }

// args collects the arguments of a statement: add returns the placeholder.
type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return fmt.Sprintf("$%d", len(*a))
}

const songColumns = `t.library_id, t.item_id, t.folder, t.file_name, t.title, t.tagged, t.artist, t.artist_id, t.album, t.album_id,
 t.genre, t.year, t.track_number, t.disc_number, t.duration_ms, t.added_at, t.cover_item_id, t.size_bytes`

const albumOrder = `t.sort_artist, t.sort_album, t.album_id, t.disc_number, t.track_number, t.sort_title, t.item_id`

// from is the FROM and WHERE of a selection without its search, the order of
// its view and the most songs it has (0: any number). Every value goes through
// args; the texts are constants of this file.
func (r Reader) from(sel Selection, a *args) (from, order string, most int, err error) {
	user, libs := a.add(r.UserID), a.add(r.Libraries)
	from = ` FROM music_tracks t
 LEFT JOIN music_favourites f ON f.user_id = ` + user + ` AND f.library_id = t.library_id AND f.item_id = t.item_id
 LEFT JOIN (SELECT library_id, item_id, count(*)::integer AS n, max(played_at) AS last FROM music_plays WHERE user_id = ` + user + ` GROUP BY library_id, item_id) p
   ON p.library_id = t.library_id AND p.item_id = t.item_id`
	where := ` WHERE t.playable AND t.library_id = ANY(` + libs + `)`
	order = albumOrder
	switch sel.View {
	case ViewAll, "":
		order = `t.sort_title, t.sort_artist, t.library_id, t.item_id`
	case ViewSongs:
		ids := make([]pgtype.UUID, len(sel.Songs))
		items := make([]string, len(sel.Songs))
		for i, s := range sel.Songs {
			ids[i], items[i] = s.LibraryID, s.ItemID
		}
		from += ` JOIN unnest(` + a.add(ids) + `::uuid[], ` + a.add(items) + `::text[]) WITH ORDINALITY AS w(library_id, item_id, place)
   ON w.library_id = t.library_id AND w.item_id = t.item_id`
		order = `w.place`
	case ViewAlbum:
		where += ` AND t.album_id = ` + a.add(sel.Key)
		order = `t.disc_number, t.track_number, t.folder, t.sort_title, t.item_id`
	case ViewArtist:
		k := a.add(sel.Key)
		where += ` AND (t.artist_id = ` + k + ` OR t.album_artist_id = ` + k + `)`
		order = `t.year DESC, t.sort_album, t.album_id, t.disc_number, t.track_number, t.sort_title, t.item_id`
	case ViewGenre:
		where += ` AND lower(t.genre) = lower(` + a.add(sel.Key) + `)`
	case ViewDecade:
		where += ` AND t.year / 10 * 10 = ` + a.add(sel.Key) + `::text::integer`
	case ViewPlaylist:
		if sel.Rules != nil {
			order, most = sel.Rules.order(), sel.Rules.Most
			where += sel.Rules.where(a)
			break
		}
		id, perr := uuid.Parse(sel.Key)
		if perr != nil {
			return "", "", 0, ErrNoPlaylist
		}
		from += ` JOIN playlist_items w ON w.library_id = t.library_id AND w.item_id = t.item_id JOIN playlists l ON l.id = w.playlist_id`
		where += ` AND l.id = ` + a.add(id) + ` AND (l.user_id = ` + user + ` OR l.shared)`
		order = `w.position`
	case ViewFavourites:
		where += ` AND f.user_id IS NOT NULL`
		order = `f.created_at DESC, t.item_id`
	case ViewRecentlyAdded:
		order, most = `t.added_at DESC, `+albumOrder, mixSongs
	case ViewRecentlyPlayed:
		where += ` AND p.n > 0`
		order, most = `p.last DESC, t.item_id`, mixSongs
	case ViewMostPlayed:
		where += ` AND p.n > 0`
		order, most = `p.n DESC, p.last DESC, t.item_id`, mixSongs
	case ViewNeverPlayed:
		// Another hundred every day.
		where += ` AND p.n IS NULL`
		order, most = `md5(t.item_id || current_date::text)`, mixSongs
	case ViewForgotten:
		where += ` AND p.last < now() - interval '60 days'`
		order, most = `p.n DESC, p.last, t.item_id`, mixSongs
	default:
		return "", "", 0, fmt.Errorf("unknown view %q", sel.View)
	}
	return from + where, order, most, nil
}

// songSorts are the orders a list can be put in (MusicSort of app-api.yaml).
var songSorts = map[string]string{
	"title": `s.sort_title, `, "artist": `s.sort_artist, s.sort_album, s.disc_number, s.track_number, `, "album": `s.sort_album, s.album_id, s.disc_number, s.track_number, `,
	"added": `s.added_at DESC, `, "year": `s.year DESC, s.sort_album, s.disc_number, s.track_number, `, "duration": `s.duration_ms, `, "plays": `s.n DESC, `,
}

// searchIn is the condition that text holds every word of search.
func searchIn(column, search string, a *args) string {
	var b strings.Builder
	for _, w := range strings.Fields(Fold(search)) {
		b.WriteString(` AND ` + column + ` LIKE ` + a.add("%"+likeEscape.Replace(w)+"%"))
	}
	return b.String()
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// SongList is a page of songs with the number and length of all of them.
type SongList struct {
	Songs    []Song
	Total    int
	Duration time.Duration
}

// songsQuery is the statement that reads the songs of a selection in its order:
// songColumns, whether each is a favourite, its plays, and the number and length
// of all.
func (r Reader) songsQuery(ctx context.Context, sel Selection, a *args) (string, error) {
	if sel.View == ViewPlaylist && sel.Rules == nil {
		var err error
		if sel.Rules, err = r.playlistRules(ctx, sel.Key); err != nil {
			return "", err
		}
	}
	from, order, most, err := r.from(sel, a)
	if err != nil {
		return "", err
	}
	columns := `SELECT ` + songColumns + `, f.user_id IS NOT NULL AS favourite, COALESCE(p.n, 0) AS n`
	if most > 0 {
		// The view ends after its first songs, and what is searched or put in
		// another order are those.
		return `SELECT ` + strings.ReplaceAll(songColumns, "t.", "s.") + `, s.favourite, s.n, count(*) OVER (), (sum(s.duration_ms) OVER ())::bigint
 FROM (SELECT o.*, row_number() OVER () AS place FROM (` + columns + `, t.sort_title, t.sort_artist, t.sort_album, t.search` + from +
			fmt.Sprintf(` ORDER BY %s LIMIT %d) o) s WHERE true`, order, most) + searchIn("s.search", sel.Search, a) + ` ORDER BY ` + songSorts[sel.Sort] + `s.place`, nil
	}
	// Counted apart from the page, so that only the songs of the page are
	// sorted and read in full.
	from += searchIn("t.search", sel.Search, a)
	sort := strings.NewReplacer("s.n ", "COALESCE(p.n, 0) ", "s.", "t.").Replace(songSorts[sel.Sort])
	return columns + `, (SELECT count(*)` + from + `), (SELECT COALESCE(sum(t.duration_ms), 0)::bigint` + from + `)` + from + ` ORDER BY ` + sort + order, nil
}

// Place is how many songs of the selection come before the song; 0 also for
// one that is not in it.
func (r Reader) Place(ctx context.Context, sel Selection, song Ref) (place int, err error) {
	var a args
	q, err := r.songsQuery(ctx, sel, &a)
	if err != nil {
		return 0, err
	}
	err = r.DB.QueryRow(ctx, `SELECT COALESCE(min(w.place) - 1, 0) FROM (SELECT o.library_id, o.item_id, row_number() OVER () AS place FROM (`+q+`) o) w
 WHERE w.library_id = `+a.add(song.LibraryID)+` AND w.item_id = `+a.add(song.ItemID), a...).Scan(&place)
	return place, wrap("find the song", err)
}

// Songs reads the songs of a selection in its order.
func (r Reader) Songs(ctx context.Context, sel Selection, page Page) (SongList, error) {
	var a args
	q, err := r.songsQuery(ctx, sel, &a)
	if err != nil {
		return SongList{}, err
	}
	if page.Limit > 0 {
		q += ` LIMIT ` + a.add(page.Limit) + ` OFFSET ` + a.add(page.Offset)
	}
	rows, err := r.DB.Query(ctx, q, a...)
	if err != nil {
		return SongList{}, fmt.Errorf("read songs: %w", err)
	}
	defer rows.Close()
	var out SongList
	for rows.Next() {
		var s Song
		var all int64
		if err := scanSong(rows, &s, &out.Total, &all); err != nil {
			return SongList{}, err
		}
		out.Duration = time.Duration(all) * time.Millisecond
		out.Songs = append(out.Songs, s)
	}
	return out, rows.Err() //nolint:wrapcheck // from this package's statement
}

func scanSong(rows pgx.Rows, s *Song, more ...any) error {
	var ms int64
	dst := append([]any{
		&s.LibraryID, &s.ItemID, &s.Folder, &s.FileName, &s.Title, &s.Tagged, &s.Artist, &s.ArtistID, &s.Album, &s.AlbumID,
		&s.Genre, &s.Year, &s.TrackNumber, &s.DiscNumber, &ms, &s.AddedAt, &s.CoverItemID, &s.Size, &s.Favourite, &s.Plays,
	}, more...)
	if err := rows.Scan(dst...); err != nil {
		return fmt.Errorf("read song: %w", err)
	}
	s.Duration = time.Duration(ms) * time.Millisecond
	return nil
}

// Album is an album as a list shows it.
type Album struct {
	ID               string
	LibraryID        pgtype.UUID
	Title            string
	Artist, ArtistID string // empty for an album of several artists
	Year, Songs      int
	Genre            string
	Duration         time.Duration
	CoverItemID      string
	// Folder holds all songs of the album and no other album; only read with
	// AlbumFilter.Coverless.
	Folder string
}

// AlbumFilter says which albums and in what order.
type AlbumFilter struct {
	Artist, Genre, Search, Sort string
	// Coverless takes only albums without a cover; Heard those the user
	// listened to, the last heard first.
	Coverless, Heard bool
	// IDs takes only these albums.
	IDs []string
}

// Whether all are the same is asked with min and max: count(DISTINCT …) sorts
// every song.
const albumColumns = `t.album_id, t.library_id, min(t.album) AS title,
 CASE WHEN min(t.album_artist_id) = max(t.album_artist_id) AND min(t.album_artist_id) <> '' THEN min(t.album_artist)
      WHEN min(t.artist_id) = max(t.artist_id) THEN min(t.artist_name) ELSE '' END AS artist,
 CASE WHEN min(t.album_artist_id) = max(t.album_artist_id) AND min(t.album_artist_id) <> '' THEN min(t.album_artist_id)
      WHEN min(t.artist_id) = max(t.artist_id) THEN min(t.artist_id) ELSE '' END AS artist_id,
 max(t.year) AS year, count(*)::integer AS songs, max(t.genre) AS genre, sum(t.duration_ms)::bigint AS duration, max(t.cover_item_id) AS cover,
 min(t.folder) = max(t.folder) AS one_folder, min(t.folder) AS folder, min(t.sort_album) AS sort_album, min(t.sort_artist) AS sort_artist, max(t.added_at) AS added`

// Albums reads albums and how many there are.
func (r Reader) Albums(ctx context.Context, f AlbumFilter, page Page) ([]Album, int, error) {
	var a args
	libs := a.add(r.Libraries)
	where := ` WHERE t.playable AND t.album_id <> '' AND t.library_id = ANY(` + libs + `)`
	if f.Artist != "" {
		k := a.add(f.Artist)
		where += ` AND t.album_id IN (SELECT album_id FROM music_tracks WHERE artist_id = ` + k + ` OR album_artist_id = ` + k + `)`
	}
	if f.Genre != "" {
		where += ` AND lower(t.genre) = lower(` + a.add(f.Genre) + `)`
	}
	if f.IDs != nil {
		where += ` AND t.album_id = ANY(` + a.add(f.IDs) + `)`
	}
	having, folder := "", `''`
	if f.Coverless {
		having = ` HAVING max(t.cover_item_id) = ''`
		folder = `CASE WHEN g.one_folder AND NOT EXISTS (SELECT FROM music_tracks o WHERE o.library_id = g.library_id AND o.folder = g.folder AND o.gone_at IS NULL AND o.album_id <> g.album_id) THEN g.folder ELSE '' END`
	}
	extra, join := `NULL::timestamptz AS heard`, ``
	if f.Heard {
		join = ` JOIN (SELECT library_id, item_id, max(played_at) AS last FROM music_plays WHERE user_id = ` + a.add(r.UserID) +
			` GROUP BY library_id, item_id) p ON p.library_id = t.library_id AND p.item_id = t.item_id`
		extra = `max(p.last) AS heard`
	}
	order := `g.sort_artist, g.year, g.sort_album`
	switch {
	case f.Heard:
		order = `g.heard DESC`
	case f.Sort == "title":
		order = `g.sort_album`
	case f.Sort == "year":
		order = `g.year DESC, g.sort_album`
	case f.Sort == "added":
		order = `g.added DESC, g.sort_album`
	}
	q := `SELECT g.album_id, g.library_id, g.title, g.artist, g.artist_id, g.year, g.songs, g.genre, g.duration, g.cover, ` + folder + `, count(*) OVER ()
 FROM (SELECT ` + albumColumns + `, ` + extra + ` FROM music_tracks t` + join + where + ` GROUP BY t.album_id, t.library_id` + having + `) g
 WHERE true` + searchIn("(g.sort_album || ' ' || lower(g.artist) || ' ' || g.sort_artist)", f.Search, &a) + ` ORDER BY ` + order + `, g.album_id`
	if page.Limit > 0 {
		q += ` LIMIT ` + a.add(page.Limit) + ` OFFSET ` + a.add(page.Offset)
	}
	rows, err := r.DB.Query(ctx, q, a...)
	if err != nil {
		return nil, 0, fmt.Errorf("read albums: %w", err)
	}
	defer rows.Close()
	var out []Album
	total := 0
	for rows.Next() {
		var b Album
		var ms int64
		if err := rows.Scan(&b.ID, &b.LibraryID, &b.Title, &b.Artist, &b.ArtistID, &b.Year, &b.Songs, &b.Genre, &ms, &b.CoverItemID, &b.Folder, &total); err != nil {
			return nil, 0, fmt.Errorf("read album: %w", err)
		}
		b.Duration = time.Duration(ms) * time.Millisecond
		out = append(out, b)
	}
	return out, total, rows.Err() //nolint:wrapcheck // from this package's statement
}

// Group is an artist, a genre or a decade with some of its covers.
type Group struct {
	ID, Name      string
	Albums, Songs int
	Covers        []Ref
}

// Artists reads the artists by name and how many there are.
func (r Reader) Artists(ctx context.Context, search string, page Page) ([]Group, int, error) {
	var a args
	where := ` WHERE t.playable AND t.artist_id <> '' AND t.library_id = ANY(` + a.add(r.Libraries) + `)`
	find := searchIn("t.artist_key", search, &a)
	return r.groups(ctx, `SELECT a.id, min(a.name) AS name, `+groupColumns+`, min(a.place) AS place FROM (SELECT t.artist_id AS id, min(t.artist_name) AS name, min(t.artist_key) AS place, `+groupAlbums+` FROM music_tracks t`+where+find+` GROUP BY t.artist_id, t.library_id, t.album_id) a GROUP BY a.id`, `g.place, g.id`, page, a)
}

// Genres reads the genres, the most common first, whatever their case.
func (r Reader) Genres(ctx context.Context) ([]Group, error) {
	var a args
	where := ` WHERE t.playable AND t.genre <> '' AND t.library_id = ANY(` + a.add(r.Libraries) + `)`
	out, _, err := r.groups(ctx, `SELECT a.id, max(a.name) AS name, `+groupColumns+` FROM (SELECT lower(t.genre) AS id, max(t.genre) AS name, `+groupAlbums+` FROM music_tracks t`+where+` GROUP BY lower(t.genre), t.library_id, t.album_id) a GROUP BY a.id`, `g.songs DESC, g.id`, Page{}, a)
	return out, err
}

// Decades reads the decades of the songs with a year, the newest first.
func (r Reader) Decades(ctx context.Context) ([]Group, error) {
	var a args
	where := ` WHERE t.playable AND t.year > 0 AND t.library_id = ANY(` + a.add(r.Libraries) + `)`
	out, _, err := r.groups(ctx, `SELECT a.id, a.id AS name, `+groupColumns+` FROM (SELECT (t.year / 10 * 10)::text AS id, `+groupAlbums+` FROM music_tracks t`+where+` GROUP BY t.year / 10, t.library_id, t.album_id) a GROUP BY a.id`, `g.id DESC`, Page{}, a)
	return out, err
}

// The songs are first counted by album, then the albums by what groups them:
// groupColumns ends with up to four covers as library/item pairs, one of each
// album.
const (
	groupAlbums  = `t.library_id, t.album_id, count(*) AS songs, max(t.cover_item_id) AS cover`
	groupColumns = `count(*) FILTER (WHERE a.album_id <> '')::integer AS albums, sum(a.songs)::integer AS songs,
 (array_agg(DISTINCT a.library_id::text || '/' || a.cover) FILTER (WHERE a.cover <> ''))[1:4] AS covers`
)

func (r Reader) groups(ctx context.Context, grouped, order string, page Page, a args) ([]Group, int, error) {
	q := `SELECT g.id, g.name, g.albums, g.songs, COALESCE(g.covers, '{}'), count(*) OVER () FROM (` + grouped + `) g ORDER BY ` + order
	if page.Limit > 0 {
		q += ` LIMIT ` + a.add(page.Limit) + ` OFFSET ` + a.add(page.Offset)
	}
	rows, err := r.DB.Query(ctx, q, a...)
	if err != nil {
		return nil, 0, fmt.Errorf("read groups: %w", err)
	}
	defer rows.Close()
	var out []Group
	total := 0
	for rows.Next() {
		var g Group
		var covers []string
		if err := rows.Scan(&g.ID, &g.Name, &g.Albums, &g.Songs, &covers, &total); err != nil {
			return nil, 0, fmt.Errorf("read group: %w", err)
		}
		g.Covers = coverRefs(covers)
		out = append(out, g)
	}
	return out, total, rows.Err() //nolint:wrapcheck // from this package's statement
}

func coverRefs(pairs []string) []Ref {
	out := make([]Ref, 0, len(pairs))
	for _, p := range pairs {
		lib, item, _ := strings.Cut(p, "/")
		if id, err := uuid.Parse(lib); err == nil {
			out = append(out, Ref{LibraryID: pgtype.UUID{Bytes: id, Valid: true}, ItemID: item})
		}
	}
	return out
}

// Glance is what a tile shows of a selection: how many songs, how long, and up
// to four of its covers.
type Glance struct {
	Songs    int
	Duration time.Duration
	Covers   []Ref
}

// Glance looks at a selection.
func (r Reader) Glance(ctx context.Context, sel Selection) (g Glance, err error) {
	var a args
	from, order, most, err := r.from(sel, &a)
	if err != nil {
		return g, err
	}
	if sel.View == ViewGenre || sel.View == ViewDecade {
		order = `t.added_at DESC, t.item_id` // The newest covers; nobody sees the order.
	}
	limit := ""
	if most > 0 {
		limit = fmt.Sprintf(" LIMIT %d", most)
	}
	var pairs []string
	var ms int64
	err = r.DB.QueryRow(ctx, `WITH s AS (SELECT o.*, row_number() OVER () AS place FROM (SELECT t.library_id, t.cover_item_id, t.duration_ms`+from+` ORDER BY `+order+limit+`) o)
 SELECT count(*), COALESCE(sum(duration_ms), 0)::bigint, COALESCE((SELECT array_agg(c.library_id::text || '/' || c.cover_item_id ORDER BY c.place)
  FROM (SELECT library_id, cover_item_id, min(place) AS place FROM s WHERE cover_item_id <> '' GROUP BY library_id, cover_item_id ORDER BY min(place) LIMIT 4) c), '{}') FROM s`, a...).Scan(&g.Songs, &ms, &pairs)
	if err != nil {
		return g, fmt.Errorf("read selection: %w", err)
	}
	g.Duration, g.Covers = time.Duration(ms)*time.Millisecond, coverRefs(pairs)
	return g, nil
}

// Counts is the size of what the user sees of the index.
type Counts struct{ Songs, Albums, Artists, Genres int }

// Counts counts songs, albums, artists and genres.
func (r Reader) Counts(ctx context.Context) (c Counts, err error) {
	err = r.DB.QueryRow(ctx, `WITH t AS (SELECT album_id, artist_id, lower(genre) AS genre, count(*) AS n FROM music_tracks WHERE playable AND library_id = ANY($1) GROUP BY 1, 2, 3)
 SELECT COALESCE(sum(n), 0)::bigint, (SELECT count(*) FROM (SELECT DISTINCT album_id FROM t WHERE album_id <> '')), (SELECT count(*) FROM (SELECT DISTINCT artist_id FROM t WHERE artist_id <> '')),
  (SELECT count(*) FROM (SELECT DISTINCT genre FROM t WHERE genre <> '')) FROM t`, r.Libraries).Scan(&c.Songs, &c.Albums, &c.Artists, &c.Genres)
	if err != nil {
		return c, fmt.Errorf("count music: %w", err)
	}
	return c, nil
}

// Untagged reads songs without title, artist or album; Unplayable reads the
// files of the index that cannot be played.
func (r Reader) Untagged(ctx context.Context, limit int) ([]Song, int, error) {
	return r.plain(ctx, `t.playable AND NOT t.tagged`, ``, limit)
}

// Unplayable reads the audio files motif cannot play.
func (r Reader) Unplayable(ctx context.Context, limit int) ([]Song, int, error) {
	return r.plain(ctx, `NOT t.playable AND t.gone_at IS NULL AND t.copy_of IS NULL`, ``, limit)
}

// Missing reads the songs whose files are away.
func (r Reader) Missing(ctx context.Context, limit int) ([]Song, int, error) {
	return r.plain(ctx, `t.gone_at IS NOT NULL`, `t.gone_at DESC, `, limit)
}

// Copies reads the songs that are hidden behind another copy.
func (r Reader) Copies(ctx context.Context, limit int) ([]Song, int, error) {
	return r.plain(ctx, `t.copy_of IS NOT NULL AND t.gone_at IS NULL`, ``, limit)
}

func (r Reader) plain(ctx context.Context, condition, first string, limit int) ([]Song, int, error) {
	rows, err := r.DB.Query(ctx, `SELECT `+songColumns+`, false, 0, count(*) OVER () FROM music_tracks t
 WHERE t.library_id = ANY($1) AND `+condition+` ORDER BY `+first+`t.folder, t.file_name LIMIT $2`, r.Libraries, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("read songs: %w", err)
	}
	defer rows.Close()
	var out []Song
	total := 0
	for rows.Next() {
		var s Song
		if err := scanSong(rows, &s, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err() //nolint:wrapcheck // from this package's statement
}

// Duplicates reads songs that seem to be there more than once: the same title
// and artist and nearly the same length, in groups.
func (r Reader) Duplicates(ctx context.Context, groups int) ([][]Song, int, error) {
	rows, err := r.DB.Query(ctx, `WITH d AS (
   SELECT library_id, item_id, sort_title, artist_id, dense_rank() OVER (ORDER BY sort_title, artist_id) AS g
   FROM (SELECT *, count(*) OVER w AS n, max(duration_ms) OVER w - min(duration_ms) OVER w AS apart FROM music_tracks
         WHERE playable AND artist_id <> '' AND duration_ms > 0 AND library_id = ANY($1) WINDOW w AS (PARTITION BY sort_title, artist_id)) x
   WHERE n > 1 AND apart < 2000)
 SELECT `+songColumns+`, false, 0, d.g, (SELECT COALESCE(max(g), 0) FROM d) FROM d JOIN music_tracks t USING (library_id, item_id)
 WHERE d.g <= $2 ORDER BY d.g, t.folder, t.file_name`, r.Libraries, groups)
	if err != nil {
		return nil, 0, fmt.Errorf("read duplicates: %w", err)
	}
	defer rows.Close()
	var out [][]Song
	total, last := 0, 0
	for rows.Next() {
		var s Song
		var g int
		if err := scanSong(rows, &s, &g, &total); err != nil {
			return nil, 0, err
		}
		if g != last {
			out, last = append(out, nil), g
		}
		out[len(out)-1] = append(out[len(out)-1], s)
	}
	return out, total, rows.Err() //nolint:wrapcheck // from this package's statement
}

// Best reads the songs that fit what was typed best: those whose title begins
// with it, then those whose title holds it, then the others, each the most
// heard first.
func (r Reader) Best(ctx context.Context, search string, limit int) ([]Song, error) {
	a := args{r.UserID, r.Libraries, likeEscape.Replace(Fold(search)), limit}
	rows, err := r.DB.Query(ctx, `SELECT `+songColumns+`, f.user_id IS NOT NULL, COALESCE(p.n, 0) FROM music_tracks t
 LEFT JOIN music_favourites f ON f.user_id = $1 AND f.library_id = t.library_id AND f.item_id = t.item_id
 LEFT JOIN (SELECT library_id, item_id, count(*)::integer AS n FROM music_plays WHERE user_id = $1 GROUP BY library_id, item_id) p ON p.library_id = t.library_id AND p.item_id = t.item_id
 WHERE t.playable AND t.library_id = ANY($2)`+searchIn("t.search", search, &a)+`
 ORDER BY t.search LIKE $3 || '%' DESC, t.sort_title LIKE '%' || $3 || '%' DESC, f.user_id IS NOT NULL DESC, COALESCE(p.n, 0) DESC, t.sort_title, t.item_id LIMIT $4`, a...)
	if err != nil {
		return nil, fmt.Errorf("search songs: %w", err)
	}
	return collectSongs(rows)
}

func collectSongs(rows pgx.Rows) ([]Song, error) {
	defer rows.Close()
	var out []Song
	for rows.Next() {
		var s Song
		if err := scanSong(rows, &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err() //nolint:wrapcheck // from this package's statement
}

// Valid reports whether the view and the sort are known.
func (s Selection) Valid() bool {
	if _, ok := songSorts[s.Sort]; !ok && s.Sort != "" {
		return false
	}
	var a args
	_, _, _, err := Reader{}.from(s, &a)
	return err == nil || errors.Is(err, ErrNoPlaylist)
}

// QueueTags are the title and artist for a queue item; without a title of its
// own the queue shows the file name.
func (s Song) QueueTags() library.Tags { return library.Tags{Title: s.Title, Artist: s.Artist} }
