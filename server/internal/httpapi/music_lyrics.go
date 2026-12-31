package httpapi

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/lyrics"
	"github.com/KoenigLukas/motif/server/internal/music"
)

// GetMusicLyrics reads the words of a song from its files (getMusicLyrics),
// else asks LRCLIB when that is switched on (ADR 0188). A song of a library the
// caller does not see is not found.
func (s *appServer) GetMusicLyrics(ctx context.Context, req appapi.GetMusicLyricsRequestObject) (appapi.GetMusicLyricsResponseObject, error) {
	const op = "getMusicLyrics"
	var ask *lyrics.Song
	words, e := withMusic(ctx, s, op, func(ctx context.Context, m musicCaller) (v library.Lyrics, err error) {
		l, ok := m.libs[pgtype.UUID{Bytes: req.Params.LibraryId, Valid: true}]
		rel, bad := library.DecodeItemID(req.Params.ItemId)
		if !ok || bad != nil || rel == "" {
			return v, txAnswer{errNotFound}
		}
		root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
		if err != nil {
			return v, txAnswer{errLibraryUnavailable}
		}
		words, err := root.ReadLyrics(ctx, rel)
		switch {
		case errors.Is(err, library.ErrNotFound):
			return v, txAnswer{errNotFound}
		case err != nil:
			return v, txAnswer{s.libraryReadFailure(ctx, op, err)}
		}
		if len(words.Lines) == 0 && s.lyrics != nil {
			ask, err = s.songToAsk(ctx, m, music.Ref{LibraryID: l.ID, ItemID: req.Params.ItemId})
		}
		return words, err
	})
	if e != nil {
		return *e, nil
	}
	v := appapi.MusicLyrics{}
	if ask != nil { // outside the bounded time of the database
		if words = s.lyrics.Find(ctx, *ask); len(words.Lines) > 0 {
			v.Source = some(appapi.Lrclib)
		}
	}
	v.Timed, v.Lines = words.Timed, make([]appapi.MusicLyricsLine, len(words.Lines))
	for i, line := range words.Lines {
		v.Lines[i].Text = line.Text
		if words.Timed {
			at := int(line.At.Milliseconds())
			v.Lines[i].AtMs = &at
		}
	}
	return jsonOK{body: v}, nil
}

// songToAsk is what LRCLIB is told of a song; nil: it is switched off, or the
// index does not know the song.
func (s *appServer) songToAsk(ctx context.Context, m musicCaller, ref music.Ref) (*lyrics.Song, error) {
	set, err := music.ReadSettings(ctx, s.pool)
	if err != nil || !set.OnlineLyrics {
		return nil, err //nolint:wrapcheck // says what failed
	}
	found, err := m.read.Songs(ctx, music.Selection{View: music.ViewSongs, Songs: []music.Ref{ref}}, music.Page{Limit: 1})
	if err != nil || len(found.Songs) == 0 {
		return nil, err //nolint:wrapcheck // says what failed
	}
	song := found.Songs[0]
	return &lyrics.Song{Title: song.Title, Artist: song.Artist, Length: song.Duration}, nil
}
