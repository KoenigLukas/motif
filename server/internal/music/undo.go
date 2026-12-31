package music

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// keepUndo is how long the last correction of a user can be taken back.
const keepUndo = time.Hour

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Remember keeps how songs are before the user changes them, in the place of
// what was kept of the change before.
func Remember(ctx context.Context, db execer, user pgtype.UUID, songs []Ref, now time.Time) error {
	if _, err := db.Exec(ctx, `DELETE FROM music_undo WHERE made_at < $1`, now.Add(-keepUndo)); err != nil {
		return fmt.Errorf("drop old undo: %w", err)
	}
	libs, items := split(songs)
	_, err := db.Exec(ctx, `INSERT INTO music_undo (user_id, made_at, songs)
 SELECT $1, $2, COALESCE(jsonb_agg(jsonb_build_object('track', to_jsonb(t), 'edit', to_jsonb(e))), '[]')
 FROM unnest($3::uuid[], $4::text[]) AS w(library_id, item_id) JOIN music_tracks t USING (library_id, item_id) LEFT JOIN music_edits e USING (library_id, item_id)
 ON CONFLICT (user_id) DO UPDATE SET made_at = excluded.made_at, songs = excluded.songs, rules = excluded.rules`, user, now, libs, items)
	return wrap("remember songs", err)
}

// Undo takes the last correction of the user back, in the libraries given. It
// returns the number of songs, 0 when there is nothing to take back.
func Undo(ctx context.Context, pool *pgxpool.Pool, user pgtype.UUID, libraries []pgtype.UUID, now time.Time) (int, error) {
	songs := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE music_tracks t SET title = o.title, tagged = o.tagged, artist = o.artist, artist_name = o.artist_name, artist_id = o.artist_id,
 album = o.album, album_artist = o.album_artist, album_artist_id = o.album_artist_id, album_id = o.album_id, genre = o.genre, year = o.year, track_number = o.track_number,
 artist_key = o.artist_key, sort_title = o.sort_title, sort_artist = o.sort_artist, sort_album = o.sort_album, search = o.search
 FROM music_undo u, jsonb_array_elements(u.songs) s, jsonb_populate_record(NULL::music_tracks, s->'track') o
 WHERE u.user_id = $1 AND u.made_at > $3 AND t.library_id = ANY($2) AND t.library_id = o.library_id AND t.item_id = o.item_id`, user, libraries, now.Add(-keepUndo))
		if err != nil {
			return fmt.Errorf("undo in the index: %w", err)
		}
		if songs = int(tag.RowsAffected()); songs == 0 {
			return nil
		}
		for _, q := range []string{
			`DELETE FROM music_edits e USING music_undo u, jsonb_array_elements(u.songs) s
 WHERE u.user_id = $1 AND e.library_id = ANY($2) AND e.library_id = (s->'track'->>'library_id')::uuid AND e.item_id = s->'track'->>'item_id'`,
			`INSERT INTO music_edits SELECT o.* FROM music_undo u, jsonb_array_elements(u.songs) s, jsonb_populate_record(NULL::music_edits, s->'edit') o JOIN music_tracks t USING (library_id, item_id)
 WHERE u.user_id = $1 AND t.library_id = ANY($2) AND s->'edit' <> 'null'`,
			`WITH u AS (DELETE FROM music_undo WHERE user_id = $1 AND $2::uuid[] IS NOT NULL RETURNING rules)
 UPDATE playlists l SET rules = p->'rules' FROM u, jsonb_array_elements(u.rules) p WHERE l.id = (p->>'id')::uuid`,
		} {
			if _, err := tx.Exec(ctx, q, user, libraries); err != nil {
				return fmt.Errorf("undo a correction: %w", err)
			}
		}
		return nil
	})
	return songs, wrap("undo", err)
}
