package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/music"
)

// Playlists as files of other players (ADR 0182).

func init() {
	implementApp("exportPlaylist")
	implementApp("importPlaylist")
}

func (e apiError) VisitExportPlaylistResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitImportPlaylistResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitExportPlaylistResponse(w http.ResponseWriter) error { return a.ok(w) }
func (a jsonOK) VisitImportPlaylistResponse(w http.ResponseWriter) error { return a.ok(w) }

// musicMissing is how many songs that were not found an answer names.
const musicMissing = 100

// ExportPlaylist reads a playlist as an .m3u8 file (exportPlaylist).
func (s *appServer) ExportPlaylist(ctx context.Context, req appapi.ExportPlaylistRequestObject) (appapi.ExportPlaylistResponseObject, error) {
	v, e := withMusic(ctx, s, "exportPlaylist", func(ctx context.Context, m musicCaller) (v appapi.PlaylistFile, err error) {
		list, err := m.playlist(ctx, req.PlaylistId)
		if err != nil {
			return v, err
		}
		l, err := m.read.Songs(ctx, music.Selection{View: music.ViewPlaylist, Key: req.PlaylistId.String()}, music.Page{Limit: maxQueueItems})
		return appapi.PlaylistFile{Name: list.Name, Text: music.WriteM3U(l.Songs)}, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

// ImportPlaylist makes a playlist from the lines of an .m3u file
// (importPlaylist).
func (s *appServer) ImportPlaylist(ctx context.Context, req appapi.ImportPlaylistRequestObject) (appapi.ImportPlaylistResponseObject, error) {
	name, bad := playlistName(req.Body.Name)
	if bad != nil {
		return *bad, nil
	}
	v, e := withMusic(ctx, s, "importPlaylist", func(ctx context.Context, m musicCaller) (v appapi.PlaylistImport, err error) {
		songs, missing, err := m.read.ReadM3U(ctx, req.Body.Text)
		if err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		v.MissingTotal = len(missing)
		v.Missing = append([]string{}, missing[:min(len(missing), musicMissing)]...)
		if len(songs) == 0 {
			return v, nil
		}
		id, err := m.read.CreatePlaylist(ctx, s.pool, name, false, nil, time.Now())
		if err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		if err := m.read.AddSongs(ctx, s.pool, id, songs, time.Now()); err != nil {
			return v, err //nolint:wrapcheck // says what failed
		}
		list, err := m.playlist(ctx, id)
		v.Playlist = &list
		return v, err
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}
