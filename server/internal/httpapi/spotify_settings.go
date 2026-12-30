package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("getSpotifySettings", "setSpotifyKey", "deleteSpotifyKey", "setSpeakerSpotifyVisibility", "setRoomSpotifyVisibility")
}

// The Spotify Connect experiment as an administrator sets it up (FR-AUDIO-004,
// D-279, ADR 0168). The key goes to the service and nowhere else (FR-OPS-002).

// SpotifyService is the server's side of the Spotify service.
type SpotifyService struct {
	Client  *spotify.Client
	Watcher *spotify.Watcher
	job     *SpotifyJob // set by NewSpotifyJob; nil: none
}

// NewSpotifyService returns the service behind the socket. It does not connect:
// the caller runs the Watcher.
func NewSpotifyService(socket string, log *slog.Logger) *SpotifyService {
	client := spotify.ClientFor(socket)
	x := &SpotifyService{Client: client}
	x.Watcher = spotify.NewWatcher(client, log, func(v spotify.View) { x.job.report(v) })
	return x
}

const (
	// spotifyRetryAfter is the Retry-After of 503 spotify_unavailable: the time
	// the service needs to start again.
	spotifyRetryAfter = 5 * time.Second
	// spotifyReportWait bounds how long a key change waits until the service
	// reports it, which it does at once.
	spotifyReportWait = time.Second
	spotifyReportPoll = 10 * time.Millisecond
)

var errSpotifyUnavailable = apiError{code: errcode.SpotifyUnavailable, msg: "The Spotify service does not answer; try again shortly.", retryAfter: spotifyRetryAfter}

func (e apiError) VisitGetSpotifySettingsResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitSetSpotifyKeyResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e apiError) VisitDeleteSpotifyKeyResponse(w http.ResponseWriter) error   { return e.write(w) }
func (e apiError) VisitSetSpeakerSpotifyVisibilityResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e apiError) VisitSetRoomSpotifyVisibilityResponse(w http.ResponseWriter) error {
	return e.write(w)
}

func (a jsonOK) VisitGetSpotifySettingsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetSpotifyKeyResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetSpeakerSpotifyVisibilityResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetRoomSpotifyVisibilityResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a noContent) VisitDeleteSpotifyKeyResponse(w http.ResponseWriter) error { return a.write(w) }

// GetSpotifySettings answers the state of the experiment (getSpotifySettings).
func (s *appServer) GetSpotifySettings(ctx context.Context, _ appapi.GetSpotifySettingsRequestObject) (appapi.GetSpotifySettingsResponseObject, error) {
	if s.spotify == nil {
		off := appapi.SpotifySettings{Targets: []spotifyTargetAnswer{}}
		off.Receiver.State = appapi.SpotifySettingsReceiverStateNone
		return jsonOK{body: off}, nil
	}
	settings, refused := s.spotifySettings(ctx, "getSpotifySettings")
	if refused != nil {
		return *refused, nil
	}
	return jsonOK{body: settings}, nil
}

// SetSpotifyKey hands the key to the service (setSpotifyKey).
func (s *appServer) SetSpotifyKey(ctx context.Context, req appapi.SetSpotifyKeyRequestObject) (appapi.SetSpotifyKeyResponseObject, error) {
	if s.spotify == nil {
		return errNotFound, nil
	}
	if problems := spotifyKeyProblems(req.Body); len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	if err := s.spotify.Client.PutKey(ctx, spotify.Key(*req.Body.Key)); err != nil {
		return s.spotifyFailure(ctx, "setSpotifyKey", err), nil
	}
	s.awaitSpotifyKey(ctx, true)
	s.spotify.job.Kick()
	settings, refused := s.spotifySettings(ctx, "setSpotifyKey")
	if refused != nil {
		return *refused, nil
	}
	return jsonOK{body: settings}, nil
}

// DeleteSpotifyKey makes the service forget the key and every sign-in
// (deleteSpotifyKey). The visibility choices stay.
func (s *appServer) DeleteSpotifyKey(ctx context.Context, _ appapi.DeleteSpotifyKeyRequestObject) (appapi.DeleteSpotifyKeyResponseObject, error) {
	if s.spotify == nil {
		return errNotFound, nil
	}
	if err := s.spotify.Client.DeleteKey(ctx); err != nil {
		return s.spotifyFailure(ctx, "deleteSpotifyKey", err), nil
	}
	s.awaitSpotifyKey(ctx, false)
	s.spotify.job.EndSessions()
	return noContent{}, nil
}

// SetSpeakerSpotifyVisibility shows or hides an adopted speaker
// (setSpeakerSpotifyVisibility).
func (s *appServer) SetSpeakerSpotifyVisibility(ctx context.Context, req appapi.SetSpeakerSpotifyVisibilityRequestObject) (appapi.SetSpeakerSpotifyVisibilityResponseObject, error) {
	stored, refused := s.setSpotifyVisibility(ctx, "setSpeakerSpotifyVisibility", appapi.TargetKindSpeaker, req.SpeakerId, req.Body)
	if refused != nil {
		return *refused, nil
	}
	return jsonOK{body: stored}, nil
}

// SetRoomSpotifyVisibility shows or hides a room (setRoomSpotifyVisibility).
func (s *appServer) SetRoomSpotifyVisibility(ctx context.Context, req appapi.SetRoomSpotifyVisibilityRequestObject) (appapi.SetRoomSpotifyVisibilityResponseObject, error) {
	stored, refused := s.setSpotifyVisibility(ctx, "setRoomSpotifyVisibility", appapi.TargetKindRoom, req.RoomId, req.Body)
	if refused != nil {
		return *refused, nil
	}
	return jsonOK{body: stored}, nil
}

// setSpotifyVisibility stores whether a speaker or room is visible. The job
// then offers it to Spotify, or ends its session and takes it away.
func (s *appServer) setSpotifyVisibility(ctx context.Context, op string, kind appapi.TargetKind, target uuid.UUID, body *appapi.SpotifyVisibility) (appapi.SpotifyVisibility, *apiError) {
	refuse := func(e apiError) (appapi.SpotifyVisibility, *apiError) { return appapi.SpotifyVisibility{}, &e }
	if s.spotify == nil {
		return refuse(errNotFound)
	}
	if body == nil {
		return refuse(fieldErrors(errcode.ValidationFailed, "The request body needs visible.", FieldProblem{Field: "/visible", Problem: ProblemRequired}))
	}
	row, err := store.NewID()
	if err != nil {
		return refuse(s.storeFailure(ctx, op, err))
	}
	id := pgtype.UUID{Bytes: target, Valid: true}
	var speaker, room pgtype.UUID
	lock := (*db.Queries).KeyShareAdoptedSpeaker
	if kind == appapi.TargetKindRoom {
		room, lock = id, (*db.Queries).KeyShareRoom
	} else {
		speaker = id
	}
	stored, refused := inTx(ctx, s, op, pgx.TxOptions{}, func(ctx context.Context, q *db.Queries) (appapi.SpotifyVisibility, error) {
		found, err := lock(q, ctx, id)
		if err != nil {
			return *body, err
		}
		if len(found) == 0 {
			return *body, txRefusal(errNotFound)
		}
		if body.Visible {
			return *body, q.ShowSpotifyTarget(ctx, db.ShowSpotifyTargetParams{ID: row, SpeakerID: speaker, RoomID: room})
		}
		return *body, q.HideSpotifyTarget(ctx, db.HideSpotifyTargetParams{SpeakerID: speaker, RoomID: room})
	})
	if refused == nil {
		s.spotify.job.Kick()
	}
	return stored, refused
}

// spotifySettings reads the settings of a server with the experiment.
func (s *appServer) spotifySettings(ctx context.Context, op string) (appapi.SpotifySettings, *apiError) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := s.queries.ListSpotifyTargets(dctx)
	if err != nil {
		e := s.storeFailure(ctx, op, err)
		return appapi.SpotifySettings{}, &e
	}
	view := s.spotify.Watcher.Latest()
	soloist := view.Snapshot.Soloist
	out := appapi.SpotifySettings{Enabled: true, KeySet: soloist.KeySet, Targets: make([]spotifyTargetAnswer, len(rows))}
	for i, t := range rows {
		out.Targets[i] = spotifyTargetAnswer{
			Name: t.Name, State: spotifyTargetState(view, t, s.liveness.Online),
			Target: appapi.Target{Kind: appapi.TargetKind(t.Kind), Id: store.UUIDOf(t.TargetID)},
		}
	}
	out.Receiver.State = appapi.SpotifySettingsReceiverStateUnavailable
	if view.Available {
		out.Receiver.State = appapi.SpotifySettingsReceiverState(soloist.State)
	}
	out.Receiver.Version = optionalText(soloist.Version)
	if at := soloist.ExpiresAt.UTC(); !at.IsZero() {
		out.Receiver.ExpiresAt = &at
	}
	return out, nil
}

// spotifyTargetAnswer is one item of SpotifySettings.targets.
type spotifyTargetAnswer = struct {
	Name   string                             `json:"name"`
	State  appapi.SpotifySettingsTargetsState `json:"state"`
	Target appapi.Target                      `json:"target"`
}

// spotifyTargetState decides what a visible target does (FR-AUDIO-004). A
// Spotify app may choose it only while it is `visible`.
func spotifyTargetState(view spotify.View, t db.ListSpotifyTargetsRow, online func(uuid.UUID) bool) appapi.SpotifySettingsTargetsState {
	soloist := view.Snapshot.Soloist
	anyOnline := false
	for _, id := range t.SpeakerIds {
		anyOnline = anyOnline || online(store.UUIDOf(id))
	}
	switch {
	case !view.Available || !soloist.KeySet || soloist.State != spotify.SoloistReady:
		return appapi.SpotifySettingsTargetsStateStopped
	case t.Playing:
		return appapi.SpotifySettingsTargetsStatePlaying
	case t.InUse:
		return appapi.SpotifySettingsTargetsStateBusy
	case !anyOnline:
		return appapi.SpotifySettingsTargetsStateOffline
	}
	if r, found := view.Snapshot.Receiver(store.UUIDOf(t.ID)); !found || !r.Running {
		return appapi.SpotifySettingsTargetsStateStopped // it starts, or cannot
	}
	return appapi.SpotifySettingsTargetsStateVisible
}

// spotifyKeyProblems checks the body of setSpotifyKey. Its answers never hold
// the key.
func spotifyKeyProblems(body *appapi.SpotifyKeyRequest) []FieldProblem {
	if body == nil {
		return []FieldProblem{{Field: "/key", Problem: ProblemRequired}, {Field: "/acceptTerms", Problem: ProblemRequired}}
	}
	var problems []FieldProblem
	switch {
	case body.Key == nil || *body.Key == "":
		problems = append(problems, FieldProblem{Field: "/key", Problem: ProblemRequired})
	case len(*body.Key) > appapi.RuleSpotifyKeyRequestKeyMaxLength:
		problems = append(problems, FieldProblem{Field: "/key", Problem: ProblemTooLong})
	case !appapi.RuleSpotifyKeyRequestKey.MatchString(*body.Key):
		problems = append(problems, FieldProblem{Field: "/key", Problem: ProblemInvalidFormat})
	}
	if !body.AcceptTerms {
		problems = append(problems, FieldProblem{Field: "/acceptTerms", Problem: ProblemRequired})
	}
	return problems
}

// awaitSpotifyKey waits until the watcher has seen the change of the key that
// the service has just confirmed, so the settings read next are not older.
func (s *appServer) awaitSpotifyKey(ctx context.Context, set bool) {
	ctx, cancel := context.WithTimeout(ctx, spotifyReportWait)
	defer cancel()
	for {
		v := s.spotify.Watcher.Latest()
		if !v.Available || v.Snapshot.Soloist.KeySet == set || (clock.Real{}).Sleep(ctx, spotifyReportPoll) != nil {
			return
		}
	}
}

// spotifyFailure logs a request the service did not carry out and returns its
// answer. The errors of package spotify never hold the key.
func (s *appServer) spotifyFailure(ctx context.Context, op string, err error) apiError {
	answer := apiError{code: errcode.InternalError, msg: "The Spotify service could not do it."}
	level := slog.LevelError
	if errors.Is(err, spotify.ErrUnavailable) {
		answer, level = errSpotifyUnavailable, slog.LevelWarn
	}
	if ctx.Err() != nil {
		level = slog.LevelDebug
	}
	s.log.LogAttrs(ctx, level, "spotify request failed",
		slog.String("operation", op), slog.String("code", string(answer.code)), slog.String("error", err.Error()))
	return answer
}
