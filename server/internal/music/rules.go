package music

import (
	"strings"
)

// Rules say which songs a playlist that fills itself has (PlaylistRules of
// app-api.yaml, and the column playlists.rules). A song meets every rule; a
// zero value is no rule.
type Rules struct {
	Words  string   `json:"words,omitempty"`
	Genres []string `json:"genres,omitempty"`
	// ExceptGenres turns Genres into those that are left out.
	ExceptGenres bool   `json:"exceptGenres,omitempty"`
	YearFrom     int    `json:"yearFrom,omitempty"`
	YearTo       int    `json:"yearTo,omitempty"`
	Favourites   bool   `json:"favourites,omitempty"`
	AddedDays    int    `json:"addedDays,omitempty"`
	UnheardDays  int    `json:"unheardDays,omitempty"`
	Plays        int    `json:"plays,omitempty"`
	Order        string `json:"order"`
	Most         int    `json:"most"`
}

// where is the rules as conditions on the tables of Reader.from.
func (q *Rules) where(a *args) string {
	var b strings.Builder
	rule := func(set bool, before string, value any, after string) {
		if set {
			b.WriteString(` AND ` + before + a.add(value) + after)
		}
	}
	b.WriteString(searchIn("t.search", q.Words, a))
	genres := make([]string, len(q.Genres))
	for i, g := range q.Genres {
		genres[i] = strings.ToLower(g)
	}
	among := ` = ANY(`
	if q.ExceptGenres {
		among = ` <> ALL(`
	}
	rule(len(genres) > 0, `lower(t.genre)`+among, genres, `::text[])`)
	rule(q.YearFrom > 0, `t.year >= `, q.YearFrom, ``)
	rule(q.YearTo > 0, `t.year > 0 AND t.year <= `, q.YearTo, ``)
	rule(q.AddedDays > 0, `t.added_at > now() - make_interval(days => `, q.AddedDays, `)`)
	rule(q.UnheardDays > 0, `(p.last IS NULL OR p.last < now() - make_interval(days => `, q.UnheardDays, `))`)
	rule(q.Plays > 0, `p.n >= `, q.Plays, ``)
	if q.Favourites {
		b.WriteString(` AND f.user_id IS NOT NULL`)
	}
	return b.String()
}

func (q *Rules) order() string {
	switch q.Order {
	case "added":
		return `t.added_at DESC, ` + albumOrder
	case "mostPlayed":
		return `p.n DESC NULLS LAST, p.last DESC, t.item_id`
	case "longestUnheard":
		return `p.last NULLS FIRST, md5(t.item_id)`
	case "artist":
		return albumOrder
	default:
		return `md5(t.item_id || current_date::text)`
	}
}
