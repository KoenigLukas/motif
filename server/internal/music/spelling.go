package music

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NameKind is what a name names.
type NameKind string

// The names that songs share.
const (
	NameArtist NameKind = "artist"
	NameGenre  NameKind = "genre"
)

// Named is a name with how many songs have it.
type Named struct {
	Name  string
	Songs int
}

// Spelling is one artist or genre whose name is written in several ways, the
// most common first.
type Spelling struct {
	Kind  NameKind
	Names []Named
}

// Spellings reads the artists and genres that are written in several ways, the
// ones with the most songs first.
func (r Reader) Spellings(ctx context.Context) ([]Spelling, error) {
	rows, err := r.DB.Query(ctx, `SELECT 'artist', min(artist_name), count(*)::integer FROM music_tracks WHERE playable AND artist_id <> '' AND library_id = ANY($1) GROUP BY artist_id
 UNION ALL SELECT 'genre', max(genre), count(*)::integer FROM music_tracks WHERE playable AND genre <> '' AND library_id = ANY($1) GROUP BY lower(genre)`, r.Libraries)
	if err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
	defer rows.Close()
	type key struct {
		kind    NameKind
		spelled string
	}
	same := map[key][]Named{}
	for rows.Next() {
		var k key
		var n Named
		if err := rows.Scan(&k.kind, &n.Name, &n.Songs); err != nil {
			return nil, fmt.Errorf("read names: %w", err)
		}
		k.spelled = spelled(n.Name)
		same[k] = append(same[k], n)
	}
	var out []Spelling
	for k, names := range same {
		if len(names) > 1 {
			slices.SortFunc(names, func(a, b Named) int { return cmp.Or(b.Songs-a.Songs, strings.Compare(a.Name, b.Name)) })
			out = append(out, Spelling{Kind: k.kind, Names: names})
		}
	}
	slices.SortFunc(out, func(a, b Spelling) int {
		return cmp.Or(strings.Compare(string(a.Kind), string(b.Kind)), songsOf(b)-songsOf(a), strings.Compare(a.Names[0].Name, b.Names[0].Name))
	})
	return out, rows.Err() //nolint:wrapcheck // from this package's statement
}

func songsOf(s Spelling) (n int) {
	for _, name := range s.Names {
		n += name.Songs
	}
	return n
}

// spelled is the same for the ways one name is written: "The Beatles" and
// "Beatles, The", "AC/DC" and "AC DC", "Hip-Hop" and "HipHop", "R&B" and "RnB".
func spelled(name string) string {
	folded := Fold(name)
	if last, first, ok := strings.Cut(folded, ", "); ok && !strings.ContainsAny(first, " ,") {
		folded = first + " " + last
	}
	words := strings.FieldsFunc(strings.NewReplacer("&", " n ", "+", " n ").Replace(folded), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) > 1 && words[0] == "the" {
		words = words[1:]
	}
	for i, w := range words {
		if w == "and" || w == "und" {
			words[i] = "n"
		}
	}
	// A name of signs alone ("!!!") is only like itself.
	return cmp.Or(strings.Join(words, ""), folded)
}

// Rename gives artists or genres another name in all songs of the libraries,
// as a correction: the files stay as they are. Guests stay with a song
// ("A feat. B"). It returns the number of songs.
func Rename(ctx context.Context, pool *pgxpool.Pool, user pgtype.UUID, libraries []pgtype.UUID, kind NameKind, names []string, to string, now time.Time) (int, error) {
	ids := make([]string, len(names))
	for i, n := range names {
		if ids[i] = strings.ToLower(n); kind == NameArtist {
			ids[i] = ArtistIDOf(n)
		}
	}
	where := `lower(genre) = ANY($2) AND genre <> ''`
	if kind == NameArtist {
		where = `(artist_id = ANY($2) OR album_artist_id = ANY($2))`
	}
	changed := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT library_id, item_id, folder, title, artist, album, album_artist, genre FROM music_tracks WHERE library_id = ANY($1) AND `+where+` FOR UPDATE`, libraries, ids)
		if err != nil {
			return fmt.Errorf("read songs: %w", err)
		}
		songs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s Song, err error) {
			err = row.Scan(&s.LibraryID, &s.ItemID, &s.Folder, &s.Title, &s.Artist, &s.Album, &s.AlbumArtist, &s.Genre)
			return s, err //nolint:wrapcheck // wrapped below
		})
		if err != nil {
			return fmt.Errorf("read songs: %w", err)
		}
		if changed = len(songs); changed == 0 {
			return nil
		}
		before := make([]Ref, len(songs))
		for i, s := range songs {
			before[i] = Ref{LibraryID: s.LibraryID, ItemID: s.ItemID}
		}
		if err := Remember(ctx, tx, user, before, now); err != nil {
			return err
		}
		b := &pgx.Batch{}
		for _, s := range songs {
			var e Edit
			if kind == NameGenre {
				s.Genre, e.Genre = to, &to
			} else {
				e.Artist, e.AlbumArtist = s.renameArtist(ids, to)
			}
			s.derive(s.LibraryID.String())
			b.Queue(`INSERT INTO music_edits (library_id, item_id, artist, album_artist, genre, edited_at) VALUES ($1, $2, $3, $4, $5, $6)
 ON CONFLICT (library_id, item_id) DO UPDATE SET artist = COALESCE(excluded.artist, music_edits.artist), album_artist = COALESCE(excluded.album_artist, music_edits.album_artist),
 genre = COALESCE(excluded.genre, music_edits.genre), edited_at = excluded.edited_at`, s.LibraryID, s.ItemID, e.Artist, e.AlbumArtist, e.Genre, now)
			b.Queue(`UPDATE music_tracks SET artist = $3, artist_name = $4, artist_id = $5, album_artist = $6, album_artist_id = $7, album_id = $8, genre = $9,
 artist_key = $10, sort_artist = $11, search = $12 WHERE library_id = $1 AND item_id = $2`,
				s.LibraryID, s.ItemID, s.Artist, s.ArtistName, s.ArtistID, s.AlbumArtist, s.AlbumArtistID, s.AlbumID, s.Genre, s.ArtistKey, s.SortArtist, s.Search)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil || kind != NameGenre {
			return wrap("rename", err)
		}
		// Playlists that look for the old name look for the new one too, and for
		// the old one as long as a song elsewhere has it.
		if _, err := tx.Exec(ctx, `UPDATE music_undo SET rules = COALESCE((SELECT jsonb_agg(jsonb_build_object('id', l.id, 'rules', l.rules)) FROM playlists l
 WHERE EXISTS (SELECT FROM jsonb_array_elements_text(l.rules->'genres') g WHERE lower(g) = ANY($1))), '[]') WHERE user_id = $2`, ids, user); err != nil {
			return fmt.Errorf("remember playlists: %w", err)
		}
		_, err = tx.Exec(ctx, `UPDATE playlists l SET rules = jsonb_set(l.rules, '{genres}', to_jsonb(ARRAY(
   SELECT g FROM jsonb_array_elements_text(l.rules->'genres') g WHERE lower(g) <> lower($2) AND (lower(g) <> ALL($1) OR EXISTS (SELECT FROM music_tracks t WHERE lower(t.genre) = lower(g)))
   UNION ALL SELECT $2::text)))
 WHERE EXISTS (SELECT FROM jsonb_array_elements_text(l.rules->'genres') g WHERE lower(g) = ANY($1))`, ids, to)
		return wrap("rename in playlists", err)
	})
	return changed, wrap("rename in the index", err)
}

// renameArtist puts the name to in the place of the artists with these IDs and
// returns what it changed.
func (t *Track) renameArtist(ids []string, to string) (artist, albumArtist *string) {
	if main := MainArtist(t.Artist); main != "" && slices.Contains(ids, nameID(main)) {
		t.Artist = to + strings.TrimPrefix(strings.TrimSpace(t.Artist), main)
		artist = &t.Artist
	}
	if t.AlbumArtist != "" && slices.Contains(ids, nameID(t.AlbumArtist)) {
		t.AlbumArtist = to
		albumArtist = &to
	}
	return artist, albumArtist
}

// ArtistIDOf is the ID an artist of this name has.
func ArtistIDOf(name string) string { return nameID(MainArtist(name)) }
