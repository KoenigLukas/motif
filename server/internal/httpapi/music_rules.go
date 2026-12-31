package httpapi

import (
	"context"
	"net/http"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/music"
)

// Playlists that fill themselves by rules (ADR 0182).

func init() { implementApp("previewPlaylistRules") }

func (e apiError) VisitPreviewPlaylistRulesResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitPreviewPlaylistRulesResponse(w http.ResponseWriter) error { return a.ok(w) }

const musicPreview = 5

// valueOf is what a left out member means.
func valueOf[T any](v *T) (value T) {
	if v != nil {
		value = *v
	}
	return value
}

func rulesOf(r *appapi.PlaylistRules) *music.Rules {
	if r == nil {
		return nil
	}
	return &music.Rules{
		Words: valueOf(r.Words), Genres: valueOf(r.Genres), ExceptGenres: valueOf(r.ExceptGenres), YearFrom: valueOf(r.YearFrom), YearTo: valueOf(r.YearTo), Favourites: valueOf(r.Favourites),
		AddedDays: valueOf(r.AddedDays), UnheardDays: valueOf(r.UnheardDays), Plays: valueOf(r.Plays), Order: string(r.Order), Most: r.Most,
	}
}

func rulesView(r music.Rules) *appapi.PlaylistRules {
	v := appapi.PlaylistRules{
		Words: some(r.Words), ExceptGenres: some(r.ExceptGenres), YearFrom: some(r.YearFrom), YearTo: some(r.YearTo), Favourites: some(r.Favourites),
		AddedDays: some(r.AddedDays), UnheardDays: some(r.UnheardDays), Plays: some(r.Plays), Order: appapi.PlaylistRulesOrder(r.Order), Most: r.Most,
	}
	if len(r.Genres) > 0 {
		v.Genres = &r.Genres
	}
	return &v
}

// PreviewPlaylistRules reads what rules find now (previewPlaylistRules).
func (s *appServer) PreviewPlaylistRules(ctx context.Context, req appapi.PreviewPlaylistRulesRequestObject) (appapi.PreviewPlaylistRulesResponseObject, error) {
	v, e := withMusic(ctx, s, "previewPlaylistRules", func(ctx context.Context, m musicCaller) (appapi.MusicSongPage, error) {
		l, err := m.read.Songs(ctx, music.Selection{View: music.ViewPlaylist, Rules: rulesOf(req.Body)}, music.Page{Limit: musicPreview})
		return appapi.MusicSongPage{Items: each(l.Songs, songView), Total: l.Total, DurationMs: int(l.Duration.Milliseconds())}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}
