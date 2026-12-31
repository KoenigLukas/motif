package music

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Letter is where the entries with a first letter begin in a list.
type Letter struct {
	Letter string
	At     int
}

// Letters reads where each letter begins in the albums, the artists or all
// songs ("songs") in the order sort of the list, which is in the order of the
// bytes (collation C): what is no letter from a to z comes before or after.
func (r Reader) Letters(ctx context.Context, list, sort string) ([]Letter, error) {
	column := map[string]string{"title": "sort_title", "artist": "sort_artist", "album": "sort_album"}[sort]
	from, group := `t.playable AND t.library_id = ANY($1)`, ``
	switch {
	case list == "artists":
		column, group = "artist_key", ` GROUP BY t.artist_id`
		from += ` AND t.artist_id <> ''`
	case list == "albums":
		if group = ` GROUP BY t.album_id, t.library_id`; sort == "title" {
			column = "sort_album"
		} else {
			column = "sort_artist"
		}
		from += ` AND t.album_id <> ''`
	case column == "":
		column = "sort_title"
	}
	key := `t.` + column
	if group != "" {
		key = `min(` + key + `)`
	}
	rows, err := r.DB.Query(ctx, `WITH k AS (SELECT left(`+key+`, 1) AS c FROM music_tracks t WHERE `+from+group+`),
 l AS (SELECT CASE WHEN c < 'a' THEN '#' WHEN c <= 'z' THEN upper(c) ELSE '…' END COLLATE "C" AS letter, count(*) AS n FROM k GROUP BY 1)
 SELECT letter, (sum(n) OVER (ORDER BY letter) - n)::integer FROM l ORDER BY letter`, r.Libraries)
	if err != nil {
		return nil, fmt.Errorf("read letters: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Letter]) //nolint:wrapcheck // from this package's statement
}
