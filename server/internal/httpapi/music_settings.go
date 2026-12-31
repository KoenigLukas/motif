package httpapi

import (
	"context"
	"net/http"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/music"
	"github.com/KoenigLukas/motif/server/internal/store"
)

func init() { implementApp("getMusicSettings", "setMusicSettings") }

func (e apiError) VisitGetMusicSettingsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitSetMusicSettingsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (a jsonOK) VisitGetMusicSettingsResponse(w http.ResponseWriter) error    { return a.ok(w) }
func (a noContent) VisitSetMusicSettingsResponse(w http.ResponseWriter) error { return a.write(w) }

// GetMusicSettings reads the settings for the music of the whole house
// (getMusicSettings).
func (s *appServer) GetMusicSettings(ctx context.Context, _ appapi.GetMusicSettingsRequestObject) (appapi.GetMusicSettingsResponseObject, error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	set, err := music.ReadSettings(ctx, s.pool)
	if err != nil {
		return s.storeFailure(ctx, "getMusicSettings", err), nil
	}
	return jsonOK{body: appapi.MusicSettings{OnlineLyrics: set.OnlineLyrics}}, nil
}

// SetMusicSettings changes those the request names (setMusicSettings).
func (s *appServer) SetMusicSettings(ctx context.Context, req appapi.SetMusicSettingsRequestObject) (appapi.SetMusicSettingsResponseObject, error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	if err := music.ChangeSettings(ctx, s.pool, req.Body.OnlineLyrics); err != nil {
		return s.storeFailure(ctx, "setMusicSettings", err), nil
	}
	if on := req.Body.OnlineLyrics; on != nil && !*on && s.lyrics != nil {
		s.lyrics.Forget()
	}
	return noContent{}, nil
}
