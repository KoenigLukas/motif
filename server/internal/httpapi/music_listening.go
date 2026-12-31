package httpapi

import (
	"context"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/music"
)

func init() { implementApp("getMusicListening") }

func (e apiError) VisitGetMusicListeningResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitGetMusicListeningResponse(w http.ResponseWriter) error   { return a.ok(w) }

// GetMusicListening reads what the caller heard, and nobody else's songs
// (getMusicListening).
func (s *appServer) GetMusicListening(ctx context.Context, req appapi.GetMusicListeningRequestObject) (appapi.GetMusicListeningResponseObject, error) {
	if !req.Params.Period.Valid() {
		return apiError{code: errcode.InvalidRequest, msg: "period must be last30Days or last12Months."}, nil
	}
	zone, err := time.LoadLocation(req.Params.Zone)
	if err != nil || req.Params.Zone == "Local" {
		zone = time.UTC
	}
	v, e := withMusic(ctx, s, "getMusicListening", func(ctx context.Context, m musicCaller) (appapi.MusicListening, error) {
		l, err := m.read.Listening(ctx, string(req.Params.Period), time.Now().In(zone))
		v := appapi.MusicListening{Plays: l.Plays, DurationMs: int(l.Duration.Milliseconds()), Hours: each(l.Hours[:], msOf), Songs: each(l.Songs, songView)}
		v.Steps = each(l.Steps, func(s music.Step) appapi.MusicListeningStep {
			return appapi.MusicListeningStep{Day: openapi_types.Date{Time: s.Day}, DurationMs: msOf(s.Duration)}
		})
		grow(&v.Artists, len(l.Artists))
		for i, a := range l.Artists {
			v.Artists[i].Artist, v.Artists[i].Plays = artistView(a.What), a.Plays
		}
		grow(&v.Albums, len(l.Albums))
		for i, a := range l.Albums {
			v.Albums[i].Album, v.Albums[i].Plays = albumView(a.What), a.Plays
		}
		return v, err //nolint:wrapcheck // says what failed
	})
	if e != nil {
		return *e, nil
	}
	return jsonOK{body: v}, nil
}

func msOf(d time.Duration) int { return int(d.Milliseconds()) }

// grow makes a list of n empty entries whose type has no name.
func grow[T any](list *[]T, n int) { *list = make([]T, n) }
