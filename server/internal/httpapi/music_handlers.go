package httpapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/music"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The songs of the libraries by their tags, favourites and playlists
// (ADR 0182). Everyone sees the songs of the libraries they can play from now,
// and nothing says that there are others (FR-AUDIO-013).

func init() {
	implementApp("getMusicOverview", "listMusicAlbums", "listMusicArtists", "listMusicGenres", "listMusicSongs", "getMusicLyrics", "getMusicSong", "searchMusic",
		"setMusicFavourites", "setMusicTags", "setMusicTagsEach", "undoMusicTags", "renameMusic", "forgetMissingMusic", "hideMusicCopies", "showMusicCopies", "listPlaylists", "createPlaylist", "updatePlaylist", "deletePlaylist",
		"addPlaylistSongs", "setPlaylistOrder", "getMusicTidy", "getMusicLetters", "rescanMusic")
}

func (e apiError) VisitGetMusicOverviewResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitListMusicAlbumsResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitListMusicArtistsResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitListMusicGenresResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitListMusicSongsResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitGetMusicLyricsResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitGetMusicSongResponse(w http.ResponseWriter) error       { return e.write(w) }
func (e apiError) VisitSearchMusicResponse(w http.ResponseWriter) error        { return e.write(w) }
func (e apiError) VisitSetMusicFavouritesResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitSetMusicTagsResponse(w http.ResponseWriter) error       { return e.write(w) }
func (e apiError) VisitSetMusicTagsEachResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitRenameMusicResponse(w http.ResponseWriter) error        { return e.write(w) }
func (e apiError) VisitForgetMissingMusicResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitUndoMusicTagsResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e apiError) VisitHideMusicCopiesResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitShowMusicCopiesResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitListPlaylistsResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e apiError) VisitCreatePlaylistResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitUpdatePlaylistResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitDeletePlaylistResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e apiError) VisitAddPlaylistSongsResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitSetPlaylistOrderResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitGetMusicLettersResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitGetMusicTidyResponse(w http.ResponseWriter) error       { return e.write(w) }
func (e apiError) VisitRescanMusicResponse(w http.ResponseWriter) error        { return e.write(w) }

func (a noContent) VisitSetMusicFavouritesResponse(w http.ResponseWriter) error { return a.write(w) }
func (a noContent) VisitSetMusicTagsResponse(w http.ResponseWriter) error       { return a.write(w) }
func (a noContent) VisitSetMusicTagsEachResponse(w http.ResponseWriter) error   { return a.write(w) }
func (a noContent) VisitForgetMissingMusicResponse(w http.ResponseWriter) error { return a.write(w) }
func (a noContent) VisitUndoMusicTagsResponse(w http.ResponseWriter) error      { return a.write(w) }
func (a noContent) VisitHideMusicCopiesResponse(w http.ResponseWriter) error    { return a.write(w) }
func (a noContent) VisitShowMusicCopiesResponse(w http.ResponseWriter) error    { return a.write(w) }
func (a noContent) VisitDeletePlaylistResponse(w http.ResponseWriter) error     { return a.write(w) }
func (a noContent) VisitRescanMusicResponse(w http.ResponseWriter) error        { return a.write(w) }

func (a jsonOK) VisitRenameMusicResponse(w http.ResponseWriter) error      { return a.ok(w) }
func (a jsonOK) VisitGetMusicOverviewResponse(w http.ResponseWriter) error { return a.ok(w) }
func (a jsonOK) VisitListMusicAlbumsResponse(w http.ResponseWriter) error  { return a.ok(w) }
func (a jsonOK) VisitListMusicArtistsResponse(w http.ResponseWriter) error { return a.ok(w) }
func (a jsonOK) VisitListMusicGenresResponse(w http.ResponseWriter) error  { return a.ok(w) }
func (a jsonOK) VisitListMusicSongsResponse(w http.ResponseWriter) error   { return a.ok(w) }
func (a jsonOK) VisitGetMusicLyricsResponse(w http.ResponseWriter) error   { return a.ok(w) }
func (a jsonOK) VisitGetMusicSongResponse(w http.ResponseWriter) error     { return a.ok(w) }
func (a jsonOK) VisitSearchMusicResponse(w http.ResponseWriter) error      { return a.ok(w) }
func (a jsonOK) VisitListPlaylistsResponse(w http.ResponseWriter) error    { return a.ok(w) }
func (a jsonOK) VisitUpdatePlaylistResponse(w http.ResponseWriter) error   { return a.ok(w) }
func (a jsonOK) VisitAddPlaylistSongsResponse(w http.ResponseWriter) error { return a.ok(w) }
func (a jsonOK) VisitSetPlaylistOrderResponse(w http.ResponseWriter) error { return a.ok(w) }
func (a jsonOK) VisitGetMusicLettersResponse(w http.ResponseWriter) error  { return a.ok(w) }
func (a jsonOK) VisitGetMusicTidyResponse(w http.ResponseWriter) error     { return a.ok(w) }
func (a jsonOK) VisitCreatePlaylistResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusCreated, a.body)
}

func (a jsonOK) ok(w http.ResponseWriter) error { return writeJSON(w, http.StatusOK, a.body) }

const (
	musicPageDefault = 100
	musicGenreMixes  = 4
	musicShelf       = 12
	musicSearchBest  = 6
	musicTidyBest    = 100
)

// musicCaller is a request for music: who asks, the libraries they can play
// from now and those they manage.
type musicCaller struct {
	caller  Caller
	read    music.Reader
	libs    map[pgtype.UUID]db.AudioLibrary
	managed []pgtype.UUID
}

func (m musicCaller) manages(id pgtype.UUID) bool {
	for _, l := range m.managed {
		if l == id {
			return true
		}
	}
	return false
}

// musicFor reads the libraries of the caller. ctx is bounded by the caller of
// it.
func (s *appServer) musicFor(ctx context.Context, op string) (musicCaller, *apiError) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		e := errUnauthenticated
		return musicCaller{}, &e
	}
	m := musicCaller{caller: c, libs: map[pgtype.UUID]db.AudioLibrary{}, read: music.Reader{DB: s.pool, UserID: c.UserID, Libraries: []pgtype.UUID{}}}
	fail := func(err error) (musicCaller, *apiError) {
		e := s.storeFailure(ctx, op, err)
		return m, &e
	}
	var asked []db.AudioLibrary
	take := func(l db.AudioLibrary, manage bool) {
		if !l.Enabled || l.Availability != string(appapi.LibraryAvailabilityAvailable) {
			return
		}
		asked = append(asked, l)
		if manage {
			m.managed = append(m.managed, l.ID)
		}
		if !unpublishedForAdmin(c, l.Published) {
			m.libs[l.ID] = l
			m.read.Libraries = append(m.read.Libraries, l.ID)
		}
	}
	if c.IsAdmin {
		rows, err := s.queries.ListLibraries(ctx)
		if err != nil {
			return fail(err)
		}
		for _, l := range rows {
			take(l, true)
		}
	} else {
		use, err := s.queries.UserHasTargetUse(ctx, c.UserID)
		if err != nil {
			return fail(err)
		}
		rows, err := s.queries.VisibleLibrariesOfUser(ctx, db.VisibleLibrariesOfUserParams{UserID: c.UserID, TargetUse: use})
		if err != nil {
			return fail(err)
		}
		for _, r := range rows {
			take(r.AudioLibrary, r.CanManage)
		}
	}
	s.music.ask(asked, false)
	return m, nil
}

// withMusic is the frame of the operations: the bounded context, the caller,
// and the answers to the errors of package music.
func withMusic[R any](ctx context.Context, s *appServer, op string, f func(ctx context.Context, m musicCaller) (R, error)) (R, *apiError) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	var none R
	m, e := s.musicFor(dctx, op)
	if e != nil {
		return none, e
	}
	r, err := f(dctx, m)
	var answer txAnswer
	switch {
	case err == nil:
		return r, nil
	case errors.As(err, &answer):
		return none, &answer.answer
	case errors.Is(err, music.ErrNoPlaylist):
		e := errNotFound
		return none, &e
	case errors.Is(err, music.ErrRules):
		e := fieldErrors(errcode.ValidationFailed, "Only a playlist without rules takes songs, and only one with rules other rules.", FieldProblem{Field: "/rules", Problem: ProblemNotAllowed})
		return none, &e
	case errors.Is(err, music.ErrOrder):
		e := fieldErrors(errcode.ValidationFailed, "The order does not fit the playlist.", FieldProblem{Field: "/order", Problem: ProblemOutOfRange})
		return none, &e
	}
	failure := s.storeFailure(ctx, op, err)
	return none, &failure
}

func pageOf(limit, offset *int) music.Page {
	p := music.Page{Limit: musicPageDefault}
	if limit != nil {
		p.Limit = *limit
	}
	if offset != nil {
		p.Offset = *offset
	}
	return p
}

func textOf[T ~string](v *T) string {
	if v == nil {
		return ""
	}
	return string(*v)
}

func selectionOf(sel appapi.MusicSelection) music.Selection {
	out := music.Selection{View: string(sel.View), Key: textOf(sel.Key), Search: textOf(sel.Search), Sort: textOf(sel.Sort)}
	if sel.Songs != nil {
		out.Songs = musicRefs(*sel.Songs)
	}
	return out
}

func musicRefs(songs []appapi.MusicSongRef) []music.Ref {
	out := make([]music.Ref, len(songs))
	for i, r := range songs {
		out[i] = music.Ref{LibraryID: pgtype.UUID{Bytes: r.LibraryId, Valid: true}, ItemID: r.ItemId}
	}
	return out
}

// some is v, or nil for the zero value: what the file does not say is left out.
func some[T comparable](v T) *T {
	var none T
	if v == none {
		return nil
	}
	return &v
}

func songView(s music.Song) appapi.MusicSong {
	return appapi.MusicSong{
		LibraryId: store.UUIDOf(s.LibraryID), ItemId: s.ItemID, Title: s.Title, Artist: s.Artist, ArtistId: s.ArtistID, Album: s.Album, AlbumId: s.AlbumID,
		Genre: some(s.Genre), Year: some(s.Year), TrackNumber: some(s.TrackNumber), DiscNumber: some(s.DiscNumber),
		DurationMs: some(int(s.Duration.Milliseconds())), CoverItemId: some(s.CoverItemID), Favourite: s.Favourite, Plays: s.Plays, AddedAt: s.AddedAt.UTC(),
	}
}

func each[A, B any](in []A, f func(A) B) []B {
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

// fileSong also says where the file is and how large.
func fileSong(s music.Song) appapi.MusicSong {
	v := songView(s)
	names := []string{}
	if s.Folder != "" {
		names = strings.Split(s.Folder, "/")
	}
	names = append(names, s.FileName)
	v.FolderNames = &names
	v.SizeBytes = some(int(s.Size))
	return v
}

func albumView(a music.Album) appapi.MusicAlbum {
	return appapi.MusicAlbum{
		Id: a.ID, LibraryId: store.UUIDOf(a.LibraryID), Title: a.Title, Artist: a.Artist, ArtistId: a.ArtistID, Year: some(a.Year), Genre: some(a.Genre),
		Songs: a.Songs, DurationMs: int(a.Duration.Milliseconds()), CoverItemId: some(a.CoverItemID),
	}
}

func coverViews(refs []music.Ref) []appapi.MusicCover {
	return each(refs, func(r music.Ref) appapi.MusicCover {
		return appapi.MusicCover{LibraryId: store.UUIDOf(r.LibraryID), ItemId: r.ItemID}
	})
}

func artistView(g music.Group) appapi.MusicArtist {
	return appapi.MusicArtist{Id: g.ID, Name: g.Name, Albums: g.Albums, Songs: g.Songs, Covers: coverViews(g.Covers)}
}

func genreView(g music.Group) appapi.MusicGenre {
	return appapi.MusicGenre{Name: g.Name, Albums: g.Albums, Songs: g.Songs, Covers: coverViews(g.Covers)}
}

func playlistView(p music.Playlist) appapi.Playlist {
	v := appapi.Playlist{Id: p.ID, Name: p.Name, Own: p.Own, Shared: p.Shared, Songs: p.Songs, DurationMs: int(p.Duration.Milliseconds()), Covers: coverViews(p.Covers)}
	if !p.Own {
		v.OwnerName = &p.OwnerName
	}
	if p.Rules != nil {
		v.Rules = rulesView(*p.Rules)
	}
	return v
}

// GetMusicOverview reads the counts, the mixes and the newest and last heard
// albums (getMusicOverview).
func (s *appServer) GetMusicOverview(ctx context.Context, _ appapi.GetMusicOverviewRequestObject) (appapi.GetMusicOverviewResponseObject, error) {
	v, e := withMusic(ctx, s, "getMusicOverview", func(ctx context.Context, m musicCaller) (v appapi.MusicOverview, err error) {
		var genres []music.Group
		if err := music.Together(ctx, func(ctx context.Context) error {
			n, err := m.read.Counts(ctx)
			v.Songs, v.Albums, v.Artists, v.Genres = n.Songs, n.Albums, n.Artists, n.Genres
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			n, err := m.read.CountPlaylists(ctx)
			v.Playlists = n
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) (err error) {
			genres, err = m.read.Genres(ctx)
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			newest, _, err := m.read.Albums(ctx, music.AlbumFilter{Sort: "added"}, music.Page{Limit: musicShelf})
			v.NewestAlbums = each(newest, albumView)
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			last, _, err := m.read.Albums(ctx, music.AlbumFilter{Heard: true}, music.Page{Limit: musicShelf})
			v.LastAlbums = each(last, albumView)
			return err //nolint:wrapcheck // says what failed
		}); err != nil {
			return v, err
		}
		mixes := []music.Selection{{View: music.ViewFavourites}, {View: music.ViewMostPlayed}, {View: music.ViewRecentlyAdded}, {View: music.ViewNeverPlayed}, {View: music.ViewForgotten}, {View: music.ViewRecentlyPlayed}}
		for _, g := range genres[:min(len(genres), musicGenreMixes)] {
			mixes = append(mixes, music.Selection{View: music.ViewGenre, Key: g.Name})
		}
		looks, glances := make([]func(context.Context) error, len(mixes)), make([]music.Glance, len(mixes))
		for i, sel := range mixes {
			looks[i] = func(ctx context.Context) (err error) {
				glances[i], err = m.read.Glance(ctx, sel)
				return err //nolint:wrapcheck // says what failed
			}
		}
		if err := music.Together(ctx, looks...); err != nil {
			return v, err
		}
		v.Mixes = []appapi.MusicMix{}
		for i, sel := range mixes {
			if g := glances[i]; g.Songs > 0 || sel.View == music.ViewFavourites {
				v.Mixes = append(v.Mixes, appapi.MusicMix{View: appapi.MusicView(sel.View), Key: some(sel.Key), Songs: g.Songs, Covers: coverViews(g.Covers)})
			}
		}
		var read int
		if v.Reading, read = s.music.progress(); v.Reading {
			v.Read = &read
		}
		return v, nil
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// ListMusicAlbums lists albums (listMusicAlbums).
func (s *appServer) ListMusicAlbums(ctx context.Context, req appapi.ListMusicAlbumsRequestObject) (appapi.ListMusicAlbumsResponseObject, error) {
	p := req.Params
	v, e := withMusic(ctx, s, "listMusicAlbums", func(ctx context.Context, m musicCaller) (appapi.MusicAlbumPage, error) {
		albums, total, err := m.read.Albums(ctx, music.AlbumFilter{Artist: textOf(p.Artist), Genre: textOf(p.Genre), Search: textOf(p.Search), Sort: textOf(p.Sort)}, pageOf(p.Limit, p.Offset))
		return appapi.MusicAlbumPage{Items: each(albums, albumView), Total: total}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// ListMusicArtists lists artists (listMusicArtists).
func (s *appServer) ListMusicArtists(ctx context.Context, req appapi.ListMusicArtistsRequestObject) (appapi.ListMusicArtistsResponseObject, error) {
	p := req.Params
	v, e := withMusic(ctx, s, "listMusicArtists", func(ctx context.Context, m musicCaller) (appapi.MusicArtistPage, error) {
		artists, total, err := m.read.Artists(ctx, textOf(p.Search), pageOf(p.Limit, p.Offset))
		return appapi.MusicArtistPage{Items: each(artists, artistView), Total: total}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// ListMusicGenres lists genres and decades (listMusicGenres).
func (s *appServer) ListMusicGenres(ctx context.Context, _ appapi.ListMusicGenresRequestObject) (appapi.ListMusicGenresResponseObject, error) {
	v, e := withMusic(ctx, s, "listMusicGenres", func(ctx context.Context, m musicCaller) (v appapi.MusicGenres, err error) {
		genres, err := m.read.Genres(ctx)
		if err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		decades, err := m.read.Decades(ctx)
		return appapi.MusicGenres{Genres: each(genres, genreView), Decades: each(decades, genreView)}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// ListMusicSongs lists the songs of a selection (listMusicSongs).
func (s *appServer) ListMusicSongs(ctx context.Context, req appapi.ListMusicSongsRequestObject) (appapi.ListMusicSongsResponseObject, error) {
	p := req.Params
	sel := music.Selection{View: textOf(p.View), Key: textOf(p.Key), Search: textOf(p.Search), Sort: textOf(p.Sort)}
	if bad := checkSelection(sel, "/key"); bad != nil {
		return *bad, nil
	}
	v, e := withMusic(ctx, s, "listMusicSongs", func(ctx context.Context, m musicCaller) (appapi.MusicSongPage, error) {
		l, err := m.read.Songs(ctx, sel, pageOf(p.Limit, p.Offset))
		return appapi.MusicSongPage{Items: each(l.Songs, songView), Total: l.Total, DurationMs: int(l.Duration.Milliseconds())}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// GetMusicSong reads one song of the index (getMusicSong).
func (s *appServer) GetMusicSong(ctx context.Context, req appapi.GetMusicSongRequestObject) (appapi.GetMusicSongResponseObject, error) {
	ref := music.Ref{LibraryID: pgtype.UUID{Bytes: req.Params.LibraryId, Valid: true}, ItemID: req.Params.ItemId}
	v, e := withMusic(ctx, s, "getMusicSong", func(ctx context.Context, m musicCaller) (v appapi.MusicSong, err error) {
		l, err := m.read.Songs(ctx, music.Selection{View: music.ViewSongs, Songs: []music.Ref{ref}}, music.Page{Limit: 1})
		if err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		if len(l.Songs) == 0 {
			return v, txAnswer{errNotFound}
		}
		return fileSong(l.Songs[0]), nil
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// checkSelection refuses a view without the key it needs, and an unknown view
// or sort; field names the key in the request.
func checkSelection(sel music.Selection, field string) *apiError {
	bad := false
	switch sel.View {
	case music.ViewAlbum, music.ViewArtist, music.ViewGenre, music.ViewPlaylist:
		bad = sel.Key == ""
	case music.ViewDecade:
		bad = len(sel.Key) != 4 || strings.Trim(sel.Key, "0123456789") != ""
	}
	var e apiError
	switch {
	case bad:
		e = fieldErrors(errcode.ValidationFailed, "This view needs a key.", FieldProblem{Field: field, Problem: ProblemInvalidFormat})
	case !sel.Valid():
		e = fieldErrors(errcode.ValidationFailed, "The selection has an unknown view or sort.", FieldProblem{Field: cmp.Or(strings.TrimSuffix(field, "/key"), "/view"), Problem: ProblemUnknownValue})
	default:
		return nil
	}
	return &e
}

// SearchMusic finds the best few songs, albums, artists and playlists
// (searchMusic), and for words nothing holds those of the closest ones.
func (s *appServer) SearchMusic(ctx context.Context, req appapi.SearchMusicRequestObject) (appapi.SearchMusicResponseObject, error) {
	v, e := withMusic(ctx, s, "searchMusic", func(ctx context.Context, m musicCaller) (appapi.MusicSearch, error) {
		v, err := m.search(ctx, req.Params.Q)
		if err != nil || len(v.Songs)+len(v.Albums)+len(v.Artists)+len(v.Playlists) > 0 {
			return v, err
		}
		meant, err := m.read.Nearest(ctx, req.Params.Q)
		if err != nil || meant == "" {
			return v, err //nolint:wrapcheck // says what failed
		}
		v, err = m.search(ctx, meant)
		v.Searched = &meant
		return v, err
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

func (m musicCaller) search(ctx context.Context, q string) (v appapi.MusicSearch, err error) {
	few := music.Page{Limit: musicSearchBest}
	err = music.Together(ctx, func(ctx context.Context) error {
		songs, err := m.read.Best(ctx, q, 2*musicSearchBest)
		v.Songs = each(songs, songView)
		return err //nolint:wrapcheck // says what failed
	}, func(ctx context.Context) error {
		albums, _, err := m.read.Albums(ctx, music.AlbumFilter{Search: q}, few)
		v.Albums = each(albums, albumView)
		return err //nolint:wrapcheck // says what failed
	}, func(ctx context.Context) error {
		artists, _, err := m.read.Artists(ctx, q, few)
		v.Artists = each(artists, artistView)
		return err //nolint:wrapcheck // says what failed
	}, func(ctx context.Context) error {
		lists, err := m.read.Playlists(ctx, uuid.Nil, q)
		v.Playlists = each(lists[:min(len(lists), musicSearchBest)], playlistView)
		return err //nolint:wrapcheck // says what failed
	})
	return v, err
}

// SetMusicFavourites marks songs as the caller's favourites or takes the mark
// away (setMusicFavourites).
func (s *appServer) SetMusicFavourites(ctx context.Context, req appapi.SetMusicFavouritesRequestObject) (appapi.SetMusicFavouritesResponseObject, error) {
	_, e := withMusic(ctx, s, "setMusicFavourites", func(ctx context.Context, m musicCaller) (struct{}, error) {
		return struct{}{}, m.read.SetFavourites(ctx, s.pool, musicRefs(req.Body.Songs), req.Body.Favourite, time.Now()) //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// SetMusicTags corrects what the lists show for songs of the libraries the
// caller manages (setMusicTags). The files are read again, since what the
// file says fills what is not corrected.
func (s *appServer) SetMusicTags(ctx context.Context, req appapi.SetMusicTagsRequestObject) (appapi.SetMusicTagsResponseObject, error) {
	if e := s.changeTags(ctx, "setMusicTags", *req.Body); e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// SetMusicTagsEach corrects several songs, each in its own way
// (setMusicTagsEach).
func (s *appServer) SetMusicTagsEach(ctx context.Context, req appapi.SetMusicTagsEachRequestObject) (appapi.SetMusicTagsEachResponseObject, error) {
	if e := s.changeTags(ctx, "setMusicTagsEach", req.Body.Changes...); e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

func (s *appServer) changeTags(ctx context.Context, op string, changes ...appapi.MusicTagChange) *apiError {
	m, e := withMusic(ctx, s, op, func(_ context.Context, m musicCaller) (musicCaller, error) { return m, nil })
	if e != nil {
		return e
	}
	byLibrary := map[pgtype.UUID]map[string]*appapi.MusicTagChange{}
	for _, c := range changes {
		for _, r := range musicRefs(c.Songs) {
			if !m.manages(r.LibraryID) {
				continue
			}
			if byLibrary[r.LibraryID] == nil {
				byLibrary[r.LibraryID] = map[string]*appapi.MusicTagChange{}
			}
			byLibrary[r.LibraryID][r.ItemID] = &c
		}
	}
	if len(byLibrary) == 0 {
		return &errNotFound
	}
	// The files are read first, so that all is stored at once or nothing.
	var corrections []music.Correction
	for lib, items := range byLibrary {
		c, err := s.readCorrections(ctx, lib, items)
		if errors.Is(err, library.ErrUnavailable) {
			return &errLibraryUnavailable
		}
		if err != nil {
			failed := s.storeFailure(ctx, op, err)
			return &failed
		}
		corrections = append(corrections, c...)
	}
	if err := music.Correct(ctx, s.pool, m.caller.UserID, corrections, time.Now()); err != nil {
		failed := s.storeFailure(ctx, op, err)
		return &failed
	}
	for lib := range byLibrary {
		s.music.publish(ctx, store.UUIDOf(lib))
	}
	return nil
}

// UndoMusicTags takes the caller's last correction back (undoMusicTags).
func (s *appServer) UndoMusicTags(ctx context.Context, _ appapi.UndoMusicTagsRequestObject) (appapi.UndoMusicTagsResponseObject, error) {
	var libs []pgtype.UUID
	songs, e := withMusic(ctx, s, "undoMusicTags", func(ctx context.Context, m musicCaller) (int, error) {
		if libs = m.managed; len(libs) == 0 {
			return 0, nil
		}
		return music.Undo(ctx, s.pool, m.caller.UserID, libs, time.Now()) //nolint:wrapcheck // says what failed
	})
	switch {
	case e != nil:
		return *e, nil
	case songs == 0:
		return errNotFound, nil
	}
	for _, lib := range libs {
		s.music.publish(ctx, store.UUIDOf(lib))
	}
	return noContent{}, nil
}

// RenameMusic gives an artist or a genre another name in all songs of the
// libraries the caller manages (renameMusic).
func (s *appServer) RenameMusic(ctx context.Context, req appapi.RenameMusicRequestObject) (appapi.RenameMusicResponseObject, error) {
	b, name := req.Body, library.TagText(req.Body.Name)
	if name == "" {
		return fieldErrors(errcode.ValidationFailed, "The name is empty.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	var libs []pgtype.UUID
	songs, e := withMusic(ctx, s, "renameMusic", func(ctx context.Context, m musicCaller) (int, error) {
		if libs = m.managed; len(libs) == 0 {
			return 0, nil
		}
		return music.Rename(ctx, s.pool, m.caller.UserID, libs, music.NameKind(b.Kind), b.Names, name, time.Now()) //nolint:wrapcheck // says what failed
	})
	switch {
	case e != nil:
		return *e, nil
	case songs == 0:
		return errNotFound, nil
	}
	for _, lib := range libs {
		s.music.publish(ctx, store.UUIDOf(lib))
	}
	key := name
	if b.Kind == appapi.MusicNameKindArtist {
		key = music.ArtistIDOf(name)
	}
	return jsonOK{body: map[string]any{"key": key, "songs": songs}}, nil
}

// ForgetMissingMusic forgets the songs whose files are away, in the libraries
// the caller manages (forgetMissingMusic).
func (s *appServer) ForgetMissingMusic(ctx context.Context, _ appapi.ForgetMissingMusicRequestObject) (appapi.ForgetMissingMusicResponseObject, error) {
	_, e := withMusic(ctx, s, "forgetMissingMusic", func(ctx context.Context, m musicCaller) (struct{}, error) {
		return struct{}{}, music.ForgetMissing(ctx, s.pool, m.managed) //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// HideMusicCopies keeps one of several copies of a song in the lists
// (hideMusicCopies).
func (s *appServer) HideMusicCopies(ctx context.Context, req appapi.HideMusicCopiesRequestObject) (appapi.HideMusicCopiesResponseObject, error) {
	_, e := withMusic(ctx, s, "hideMusicCopies", func(ctx context.Context, m musicCaller) (struct{}, error) {
		changed := map[uuid.UUID]bool{}
		for _, g := range req.Body.Groups {
			lib := pgtype.UUID{Bytes: g.LibraryId, Valid: true}
			if !m.manages(lib) {
				continue
			}
			if err := music.HideCopies(ctx, s.pool, lib, g.Keep, g.Copies); err != nil {
				return struct{}{}, err //nolint:wrapcheck // says what failed
			}
			changed[g.LibraryId] = true
		}
		// Once at the end: who reads anew in between sees half of it.
		for lib := range changed {
			s.music.publish(ctx, lib)
		}
		return struct{}{}, nil
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// ShowMusicCopies brings hidden copies back into the lists
// (showMusicCopies).
func (s *appServer) ShowMusicCopies(ctx context.Context, _ appapi.ShowMusicCopiesRequestObject) (appapi.ShowMusicCopiesResponseObject, error) {
	_, e := withMusic(ctx, s, "showMusicCopies", func(ctx context.Context, m musicCaller) (struct{}, error) {
		if err := music.ShowCopies(ctx, s.pool, m.managed); err != nil {
			return struct{}{}, err //nolint:wrapcheck // says what failed
		}
		for _, lib := range m.managed {
			s.music.publish(ctx, store.UUIDOf(lib))
		}
		return struct{}{}, nil
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// corrected is the correction e with the members of b that are there: an
// empty text or a 0 takes a correction back.
func corrected(e music.Edit, b *appapi.MusicTagChange) music.Edit {
	if b.Reset != nil && *b.Reset {
		e = music.Edit{}
	}
	text := func(dst **string, v *string) {
		if v != nil {
			*dst = some(library.TagText(*v))
		}
	}
	number := func(dst **int32, v *int) {
		if v != nil {
			*dst = some(int32(*v)) //nolint:gosec // bounded by the contract
		}
	}
	text(&e.Title, b.Title)
	text(&e.Artist, b.Artist)
	text(&e.Album, b.Album)
	text(&e.AlbumArtist, b.AlbumArtist)
	text(&e.Genre, b.Genre)
	number(&e.Year, b.Year)
	number(&e.TrackNumber, b.TrackNumber)
	return e
}

// ListPlaylists lists the caller's playlists and the shared ones
// (listPlaylists).
func (s *appServer) ListPlaylists(ctx context.Context, _ appapi.ListPlaylistsRequestObject) (appapi.ListPlaylistsResponseObject, error) {
	v, e := withMusic(ctx, s, "listPlaylists", func(ctx context.Context, m musicCaller) ([]appapi.Playlist, error) {
		l, err := m.read.Playlists(ctx, uuid.Nil, "")
		return each(l, playlistView), err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: map[string]any{"items": v}}, nil
}

// CreatePlaylist creates a playlist, with the songs of a selection when it
// names one (createPlaylist).
func (s *appServer) CreatePlaylist(ctx context.Context, req appapi.CreatePlaylistRequestObject) (appapi.CreatePlaylistResponseObject, error) {
	name, bad := playlistName(req.Body.Name)
	if bad != nil {
		return *bad, nil
	}
	v, e := withMusic(ctx, s, "createPlaylist", func(ctx context.Context, m musicCaller) (v appapi.Playlist, err error) {
		var songs []music.Ref
		if req.Body.Selection != nil {
			if songs, err = m.selected(ctx, *req.Body.Selection); err != nil {
				return v, err
			}
		}
		id, err := m.read.CreatePlaylist(ctx, s.pool, name, req.Body.Shared != nil && *req.Body.Shared, rulesOf(req.Body.Rules), time.Now())
		if err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		if len(songs) > 0 && req.Body.Rules == nil {
			if err := m.read.AddSongs(ctx, s.pool, id, songs, time.Now()); err != nil {
				return v, err //nolint:wrapcheck // says what failed
			}
		}
		return m.playlist(ctx, id)
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

func playlistName(v string) (string, *apiError) {
	v = strings.TrimSpace(v)
	if bad := validateName(v); bad != nil {
		e := fieldErrors(errcode.ValidationFailed, "A playlist needs a name of 1 to 100 characters.", bad...)
		return "", &e
	}
	return v, nil
}

// selected reads the songs a selection names.
func (m musicCaller) selected(ctx context.Context, sel appapi.MusicSelection) ([]music.Ref, error) {
	in := selectionOf(sel)
	if bad := checkSelection(in, "/selection/key"); bad != nil {
		return nil, txRefusal(*bad)
	}
	l, err := m.read.Songs(ctx, in, music.Page{Limit: maxQueueItems})
	return each(l.Songs, func(s music.Song) music.Ref { return music.Ref{LibraryID: s.LibraryID, ItemID: s.ItemID} }), err //nolint:wrapcheck // says what failed
}

func (m musicCaller) playlist(ctx context.Context, id uuid.UUID) (appapi.Playlist, error) {
	l, err := m.read.Playlists(ctx, id, "")
	if err == nil && len(l) == 0 {
		err = music.ErrNoPlaylist
	}
	if err != nil {
		return appapi.Playlist{}, err //nolint:wrapcheck // says what failed
	}
	return playlistView(l[0]), nil
}

// UpdatePlaylist renames or shares the caller's playlist (updatePlaylist).
func (s *appServer) UpdatePlaylist(ctx context.Context, req appapi.UpdatePlaylistRequestObject) (appapi.UpdatePlaylistResponseObject, error) {
	name, bad := playlistName(req.Body.Name)
	if bad != nil {
		return *bad, nil
	}
	v, e := withMusic(ctx, s, "updatePlaylist", func(ctx context.Context, m musicCaller) (appapi.Playlist, error) {
		if err := m.read.UpdatePlaylist(ctx, s.pool, req.PlaylistId, name, req.Body.Shared, rulesOf(req.Body.Rules), time.Now()); err != nil {
			return appapi.Playlist{}, err //nolint:wrapcheck // says what failed
		}
		return m.playlist(ctx, req.PlaylistId)
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// DeletePlaylist deletes the caller's playlist (deletePlaylist).
func (s *appServer) DeletePlaylist(ctx context.Context, req appapi.DeletePlaylistRequestObject) (appapi.DeletePlaylistResponseObject, error) {
	_, e := withMusic(ctx, s, "deletePlaylist", func(ctx context.Context, m musicCaller) (struct{}, error) {
		return struct{}{}, m.read.DeletePlaylist(ctx, s.pool, req.PlaylistId) //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}

// AddPlaylistSongs adds the songs of a selection to the caller's playlist
// (addPlaylistSongs).
func (s *appServer) AddPlaylistSongs(ctx context.Context, req appapi.AddPlaylistSongsRequestObject) (appapi.AddPlaylistSongsResponseObject, error) {
	v, e := withMusic(ctx, s, "addPlaylistSongs", func(ctx context.Context, m musicCaller) (appapi.Playlist, error) {
		songs, err := m.selected(ctx, req.Body.Selection)
		if err != nil {
			return appapi.Playlist{}, err
		}
		if err := m.read.AddSongs(ctx, s.pool, req.PlaylistId, songs, time.Now()); err != nil {
			return appapi.Playlist{}, err //nolint:wrapcheck // says what failed
		}
		return m.playlist(ctx, req.PlaylistId)
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// SetPlaylistOrder orders the caller's playlist and takes songs out
// (setPlaylistOrder).
func (s *appServer) SetPlaylistOrder(ctx context.Context, req appapi.SetPlaylistOrderRequestObject) (appapi.SetPlaylistOrderResponseObject, error) {
	v, e := withMusic(ctx, s, "setPlaylistOrder", func(ctx context.Context, m musicCaller) (appapi.Playlist, error) {
		if err := m.read.Reorder(ctx, s.pool, req.PlaylistId, req.Body.Order, time.Now()); err != nil {
			return appapi.Playlist{}, err //nolint:wrapcheck // says what failed
		}
		return m.playlist(ctx, req.PlaylistId)
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// GetMusicTidy reads what could be tidied in the libraries the caller manages
// (getMusicTidy).
func (s *appServer) GetMusicTidy(ctx context.Context, _ appapi.GetMusicTidyRequestObject) (appapi.GetMusicTidyResponseObject, error) {
	v, e := withMusic(ctx, s, "getMusicTidy", func(ctx context.Context, m musicCaller) (v appapi.MusicTidy, err error) {
		r := m.read
		if r.Libraries = m.managed; r.Libraries == nil {
			r.Libraries = []pgtype.UUID{}
		}
		err = music.Together(ctx, func(ctx context.Context) error {
			spellings, err := r.Spellings(ctx)
			v.SpellingsTotal = len(spellings)
			v.Spellings = each(spellings[:min(len(spellings), musicTidyBest)], func(p music.Spelling) appapi.MusicSpelling {
				view := appapi.MusicSpelling{Kind: appapi.MusicNameKind(p.Kind)}
				for _, n := range p.Names {
					view.Names = append(view.Names, struct {
						Name  string `json:"name"`
						Songs int    `json:"songs"`
					}(n))
				}
				return view
			})
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			untagged, n, err := r.Untagged(ctx, musicTidyBest)
			v.Untagged, v.UntaggedTotal = each(untagged, fileSong), n
			for i, p := range music.Propose(untagged) {
				if p != (music.Proposal{}) {
					v.Untagged[i].Proposal = &appapi.MusicProposal{Title: some(p.Title), Artist: some(p.Artist), Album: some(p.Album), Year: some(p.Year), TrackNumber: some(p.TrackNumber)}
				}
			}
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			coverless, n, err := r.Albums(ctx, music.AlbumFilter{Coverless: true}, music.Page{Limit: musicTidyBest})
			v.CoverlessTotal = n
			v.Coverless = each(coverless, func(a music.Album) appapi.MusicAlbum {
				view := albumView(a)
				if id, ok := library.EncodeItemID(a.Folder); ok && a.Folder != "" {
					view.FolderId = &id
				}
				return view
			})
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			twice, n, err := r.Duplicates(ctx, musicTidyBest)
			v.Duplicates, v.DuplicatesTotal = each(twice, func(g []music.Song) []appapi.MusicSong { return each(g, fileSong) }), n
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			broken, n, err := r.Unplayable(ctx, musicTidyBest)
			v.Unplayable, v.UnplayableTotal = each(broken, fileSong), n
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			missing, n, err := r.Missing(ctx, musicTidyBest)
			v.Missing, v.MissingTotal = each(missing, fileSong), n
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			copies, n, err := r.Copies(ctx, musicTidyBest)
			v.Copies, v.CopiesTotal = each(copies, fileSong), n
			return err //nolint:wrapcheck // says what failed
		}, func(ctx context.Context) error {
			gaps, n, err := r.Gaps(ctx, musicTidyBest)
			v.Gaps, v.GapsTotal = each(gaps, func(g music.Gap) appapi.MusicAlbumGap {
				return appapi.MusicAlbumGap{Album: albumView(g.Album), Discs: each(g.Discs, func(d music.DiscGap) appapi.MusicDiscGap {
					return appapi.MusicDiscGap{Disc: some(d.Disc), TrackNumbers: d.Tracks}
				})}
			}), n
			return err //nolint:wrapcheck // says what failed
		})
		return v, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// GetMusicLetters reads where each letter begins in a list
// (getMusicLetters).
func (s *appServer) GetMusicLetters(ctx context.Context, req appapi.GetMusicLettersRequestObject) (appapi.GetMusicLettersResponseObject, error) {
	v, e := withMusic(ctx, s, "getMusicLetters", func(ctx context.Context, m musicCaller) ([]music.Letter, error) {
		return m.read.Letters(ctx, string(req.Params.List), textOf(req.Params.Sort)) //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: map[string]any{"items": each(v, func(l music.Letter) map[string]any { return map[string]any{"letter": l.Letter, "at": l.At} })}}, nil
}

// RescanMusic asks for a look at the libraries the caller manages
// (rescanMusic).
func (s *appServer) RescanMusic(ctx context.Context, _ appapi.RescanMusicRequestObject) (appapi.RescanMusicResponseObject, error) {
	_, e := withMusic(ctx, s, "rescanMusic", func(ctx context.Context, m musicCaller) (struct{}, error) {
		libs, err := s.queries.ListLibraries(ctx)
		if err != nil {
			return struct{}{}, err //nolint:wrapcheck // logged by withMusic
		}
		var due []db.AudioLibrary
		for _, l := range libs {
			if m.manages(l.ID) {
				due = append(due, l)
			}
		}
		s.music.ask(due, true)
		return struct{}{}, nil
	})
	if e != nil {
		return *e, nil
	}
	return noContent{}, nil
}
