package music

import (
	"context"
	"fmt"
	"slices"
)

// Gap is an album that lacks songs by the numbers of those it has.
type Gap struct {
	Album Album
	Discs []DiscGap
}

// DiscGap are the numbers without a song on one disc; Disc is 0 when the album
// has only one.
type DiscGap struct {
	Disc   int
	Tracks []int
}

// Gaps reads the albums that lack songs before the last one they have, and how
// many there are. A song at the end leaves no gap, so it is not noticed. A disc
// of which less than half is there is a choice of songs, not an album with a
// gap; and the numbers of a second disc may go on from the first. Hidden and
// missing songs count as there: other lists name them.
func (r Reader) Gaps(ctx context.Context, limit int) ([]Gap, int, error) {
	rows, err := r.DB.Query(ctx, `WITH d AS (
   SELECT album_id, disc_number, min(track_number) AS low, max(track_number) AS high, array_agg(track_number) AS there, count(DISTINCT track_number) AS songs
   FROM music_tracks WHERE album_id <> '' AND library_id = ANY($1) GROUP BY album_id, disc_number HAVING bool_or(playable)),
 s AS (
   SELECT *, high + 1 - CASE WHEN low > lag(high) OVER w THEN low ELSE 1 END AS wanted, count(*) OVER (PARTITION BY album_id) AS discs FROM d WINDOW w AS (PARTITION BY album_id ORDER BY disc_number)),
 g AS (
   SELECT *, dense_rank() OVER (ORDER BY album_id) AS place FROM s WHERE low > 0 AND songs > 2 AND high < 100 AND wanted > songs AND wanted < 2 * songs)
 SELECT album_id, CASE WHEN discs > 1 THEN disc_number ELSE 0 END, ARRAY(SELECT generate_series(high + 1 - wanted, high) EXCEPT SELECT unnest(there) ORDER BY 1)::integer[],
   (SELECT max(place) FROM g)::integer FROM g WHERE place <= $2 ORDER BY album_id, disc_number`, r.Libraries, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("read gaps: %w", err)
	}
	defer rows.Close()
	discs := map[string][]DiscGap{}
	var ids []string
	total := 0
	for rows.Next() {
		var id string
		var d DiscGap
		if err := rows.Scan(&id, &d.Disc, &d.Tracks, &total); err != nil {
			return nil, 0, fmt.Errorf("read gap: %w", err)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		discs[id] = append(discs[id], d)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, 0, err //nolint:wrapcheck // from this package's statement
	}
	albums, _, err := r.Albums(ctx, AlbumFilter{IDs: ids}, Page{})
	if err != nil {
		return nil, 0, err
	}
	out := make([]Gap, len(albums))
	for i, a := range albums {
		out[i] = Gap{Album: a, Discs: discs[a.ID]}
	}
	return out, total, nil
}
