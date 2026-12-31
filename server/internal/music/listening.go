package music

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// The periods of MusicPeriod (app-api.yaml).
const (
	PeriodMonth = "last30Days"
	PeriodYear  = "last12Months"
)

// listeningBest is how many artists, albums and songs are named.
const listeningBest = 12

// Heard is something with the number of times it was heard.
type Heard[T any] struct {
	What  T
	Plays int
}

// Step is the time heard in a day or a month.
type Step struct {
	Day      time.Time
	Duration time.Duration
}

// Listening is what a user heard in a period.
type Listening struct {
	Plays    int
	Duration time.Duration
	Steps    []Step
	Hours    [24]time.Duration
	Artists  []Heard[Group]
	Albums   []Heard[Album]
	Songs    []Song
}

type play struct {
	Track
	song Ref
	at   time.Time
}

// Listening reads what the user heard in the period that ends now. The days
// and hours are those of now's time zone.
func (r Reader) Listening(ctx context.Context, period string, now time.Time) (Listening, error) {
	from := firstStep(period, now)
	rows, err := r.DB.Query(ctx, `SELECT t.library_id, t.item_id, t.title, t.artist_name, t.artist_id, t.album, t.album_id, t.cover_item_id, t.duration_ms * interval '1 millisecond', p.played_at
 FROM music_plays p JOIN music_tracks t ON t.library_id = p.library_id AND t.item_id = p.item_id
 WHERE p.user_id = $1 AND t.playable AND t.library_id = ANY($2) AND p.played_at >= $3 AND p.played_at <= $4 ORDER BY p.played_at DESC`, r.UserID, r.Libraries, from, now)
	if err != nil {
		return Listening{}, fmt.Errorf("read songs heard: %w", err)
	}
	plays, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p play, err error) {
		err = row.Scan(&p.song.LibraryID, &p.song.ItemID, &p.Title, &p.Artist, &p.ArtistID, &p.Album, &p.AlbumID, &p.CoverItemID, &p.Duration, &p.at)
		return p, err //nolint:wrapcheck // from this package's statement
	})
	if err != nil {
		return Listening{}, fmt.Errorf("read songs heard: %w", err)
	}
	out := listeningOf(plays, period, now)
	// The songs as every list shows them, with the plays of this period.
	best := heardMost(plays, func(p play) string { return p.song.ItemID + "|" + p.song.LibraryID.String() })
	refs, count := make([]Ref, len(best)), map[Ref]int{}
	for i, b := range best {
		refs[i] = b.What[0].song
		count[refs[i]] = b.Plays
	}
	songs, err := r.Songs(ctx, Selection{View: ViewSongs, Songs: refs}, Page{Limit: listeningBest})
	for i, s := range songs.Songs {
		songs.Songs[i].Plays = count[Ref{LibraryID: s.LibraryID, ItemID: s.ItemID}]
	}
	out.Songs = songs.Songs
	return out, err
}

func listeningOf(plays []play, period string, now time.Time) Listening {
	out := Listening{Plays: len(plays)}
	steps := map[time.Time]time.Duration{}
	for _, p := range plays {
		at := p.at.In(now.Location())
		out.Duration += p.Duration
		out.Hours[at.Hour()] += p.Duration
		steps[stepOf(period, at)] += p.Duration
	}
	for day := firstStep(period, now); !day.After(now); day = nextStep(period, day) {
		out.Steps = append(out.Steps, Step{Day: day, Duration: steps[day]})
	}
	for _, b := range heardMost(plays, func(p play) string { return p.ArtistID }) {
		albums, songs, covers := map[string]bool{}, map[Ref]bool{}, []Ref{}
		for _, p := range b.What {
			albums[p.AlbumID], songs[p.song] = true, true
			cover := Ref{LibraryID: p.song.LibraryID, ItemID: p.CoverItemID}
			if p.CoverItemID != "" && len(covers) < 4 && !slices.Contains(covers, cover) {
				covers = append(covers, cover)
			}
		}
		delete(albums, "")
		out.Artists = append(out.Artists, Heard[Group]{Plays: b.Plays, What: Group{ID: b.What[0].ArtistID, Name: b.What[0].Artist, Albums: len(albums), Songs: len(songs), Covers: covers}})
	}
	for _, b := range heardMost(plays, func(p play) string { return p.AlbumID }) {
		a := Album{ID: b.What[0].AlbumID, LibraryID: b.What[0].song.LibraryID, Title: b.What[0].Album, Artist: b.What[0].Artist, ArtistID: b.What[0].ArtistID}
		songs := map[Ref]time.Duration{}
		for _, p := range b.What {
			songs[p.song] = p.Duration
			if p.CoverItemID != "" {
				a.CoverItemID = p.CoverItemID
			}
			if p.ArtistID != a.ArtistID {
				a.Artist, a.ArtistID = "", ""
			}
		}
		a.Songs = len(songs)
		for _, d := range songs {
			a.Duration += d
		}
		out.Albums = append(out.Albums, Heard[Album]{Plays: b.Plays, What: a})
	}
	return out
}

// heardMost puts the plays together by key and takes the largest groups; of
// equals the one heard last. Plays without a key are left out.
func heardMost(plays []play, key func(play) string) []Heard[[]play] {
	by := map[string][]play{}
	for _, p := range plays {
		if k := key(p); k != "" {
			by[k] = append(by[k], p)
		}
	}
	keys := slices.SortedFunc(maps.Keys(by), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(by[b]), len(by[a])), by[b][0].at.Compare(by[a][0].at), cmp.Compare(a, b))
	})
	out := make([]Heard[[]play], 0, listeningBest)
	for _, k := range keys[:min(len(keys), listeningBest)] {
		out = append(out, Heard[[]play]{What: by[k], Plays: len(by[k])})
	}
	return out
}

// firstStep is where a period begins.
func firstStep(period string, now time.Time) time.Time {
	if period == PeriodYear {
		return stepOf(period, now).AddDate(0, -11, 0)
	}
	return stepOf(period, now).AddDate(0, 0, -29)
}

func stepOf(period string, at time.Time) time.Time {
	y, m, d := at.Date()
	if period == PeriodYear {
		d = 1
	}
	return time.Date(y, m, d, 0, 0, 0, 0, at.Location())
}

func nextStep(period string, day time.Time) time.Time {
	if period == PeriodYear {
		return day.AddDate(0, 1, 0)
	}
	return day.AddDate(0, 0, 1)
}
