package httpapi

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/lyrics"
	"github.com/KoenigLukas/motif/server/internal/metrics"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/web"
)

// BrowserOptions configures the browser listener's handler. internal/server
// fills it from the configuration and the key material.
type BrowserOptions struct {
	// DB is pinged by getReadiness.
	DB Pinger
	// Pool is the database of the handlers; nil in unit tests.
	Pool *pgxpool.Pool
	// Sessions finds sessions by access token. nil means the database
	// (QueriesSessionStore on Pool) when Pool is set; without both, no
	// session is ever found.
	Sessions SessionStore
	// DeviceTokens finds device tokens (ADR 0161). nil means the database
	// (QueriesDeviceTokenStore on Pool) when Pool is set; without both, no
	// device token is ever found.
	DeviceTokens DeviceTokenStore
	// Rights reads grant-based rights for the use:speaker and manage:speaker
	// rules. nil means the database (QueriesRights on Pool) when Pool is
	// set; without both, no item exists, so those rules answer 404.
	Rights RightsStore
	// Keyed hashes tokens and codes for lookup (ADR 0010).
	Keyed *auth.KeyedHash
	// Hasher hashes and verifies passwords (ADR 0010).
	Hasher *auth.Hasher
	// Origin is the public origin (config.Config.Origin) that every
	// state-changing request must send in its Origin header.
	Origin string
	// PublicName is the origin of the public name (ADR 0191), accepted beside
	// Origin; "" when there is none.
	PublicName string
	// Auth are the account and session settings (lifetimes, hashing).
	Auth config.Auth
	// Throttle is the per-username sign-in and recovery throttle
	// (NFR-AUTH-005); nil means a new one on Now.
	Throttle *auth.Throttle
	// Requests are the request limits; a zero value means its default.
	Requests config.Requests
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Events is the live-update hub (ADR 0012); nil means a new hub with
	// the default options on Now, so tests without one keep working.
	Events *events.Hub
	// Liveness is the online state of the speakers (package nodes), shared
	// with the Client API listener; nil means an empty tracker, so every
	// speaker is offline.
	Liveness *nodes.Liveness
	// SpeakerLogs reads the stored speaker logs (ADR 0044); nil means no
	// speaker has logs and getSpeakerLogs answers 404.
	SpeakerLogs *speakerlogs.Store
	// NodeCaller calls the speakers' Node API (package nodes) with the
	// control key and nodes.node_call_timeout; nil means a caller without a
	// client certificate and the default limit, which every node refuses.
	NodeCaller *nodes.Caller
	// ControlFingerprint is the "sha256:" SPKI fingerprint of the server
	// control key (keys.SPKIFingerprint), which listPendingSpeakers shows the
	// administrator for comparison with node setup (ADR 0015).
	ControlFingerprint string
	// RuntimeID is this server process's runtime ID (playback.NewRuntimeID,
	// made once at start), recorded in every session it creates; an invalid
	// value means a new one.
	RuntimeID pgtype.UUID
	// PlaybackSessions is the in-memory state of the live playback sessions; nil
	// means a new, empty registry.
	PlaybackSessions *playback.Registry
	// Playback are the playback session timings; a zero value means its
	// default.
	Playback config.Playback
	// Audio is the media endpoint every prepareNodeSession names
	// (audio.media_host, audio.media_port; IR-AUDIO-002). The zero value names
	// none, which a real node refuses.
	Audio config.Audio
	// Media is the media pipeline of file sessions (MediaBridge in the
	// server, a fake in tests; FEAT-040, ADR 0073). nil means none: every
	// file start is refused (Ready fails) and ends release nothing.
	Media SessionMedia
	// Deadlines is the session deadline job (playback.Deadlines); the
	// browser listener binds DeadlineStore and its end routine to it. nil
	// means no job.
	Deadlines *playback.Deadlines
	// DeadlineStore reads the source deadlines of this runtime's sessions
	// (jobs.SessionDeadlines). Deadlines and DeadlineStore come together:
	// NewBrowser refuses one without the other (checkDeadlines).
	DeadlineStore playback.DeadlineStore
	// ItemEnds is the item-end job (playback.ItemEnds): Media's item ends go
	// to it, and the browser listener binds its advance (endItem) to it. nil
	// means no job: item ends are dropped.
	ItemEnds *playback.ItemEnds
	// NextItems is the job that opens the next item of a playing session
	// ahead (playback.Preparations, ADR 0165); the browser listener binds
	// prepareNext to it. nil means no job: an advance opens the item itself.
	NextItems *playback.Preparations
	// EndRetries is the job that finishes a normal ending whose database
	// work failed after the session went stopping (playback.EndRetries,
	// BUG-008); the browser listener binds retryEnd to it. nil means no job:
	// such a session waits for Stop or the restart cleanup.
	EndRetries *playback.EndRetries
	// Rejoin, when set, is called with the ID of a speaker that became a
	// member of a playing session, after the commit: it prepares the node
	// (jobs.Rejoiner.Trigger, ADR 0126 point 1). It must not block. nil means
	// none.
	Rejoin func(speakerID uuid.UUID)
	// Library configures library file access (package library, ADR 0054):
	// the check timeout (library.check_timeout), the mount table and the
	// logger; a zero value means library.DefaultCheckTimeout and the
	// system mount table.
	Library library.Options
	// DataRoot is the server-owned library storage (library.data_root, ADR 0063);
	// nil means the server cannot create library folders and checks no typed
	// root against it.
	DataRoot *library.DataRoot
	// NewestCovers holds the covers of the libraries' newest albums (ADR
	// 0141); internal/server runs it. nil means Library answers never carry
	// newestCovers.
	NewestCovers *NewestCovers
	// Music is the index of the songs (ADR 0182); nil: none.
	Music *MusicIndex
	// Lyrics asks LRCLIB for words once that is switched on (ADR 0188); nil: never.
	Lyrics *lyrics.Finder
	// QueueDetails finds the titles, artists and covers a start or an append
	// had no time for (ADR 0148); internal/server runs it. nil means those
	// items keep their file name and no cover.
	QueueDetails *QueueDetails
	// Spotify is the Spotify service (ADR 0168); nil means the server runs
	// without the experiment (spotify.socket is empty).
	Spotify *SpotifyService
	// SpotifySessions starts, feeds and ends the Spotify sessions; NewBrowser
	// binds the start and end routines to it. nil without the experiment.
	SpotifySessions *SpotifySessions
	// Upload are the upload limits (library.upload_*).
	Upload UploadConfig
	// Monitor answers getMonitoring and holds the counters of this listener
	// (ADR 0183); nil means one of its own without a store.
	Monitor *Monitor
	// Bundle is the web interface bundle; nil means the embedded one.
	Bundle fs.FS
	Logger *slog.Logger
}

// NewBrowser returns the handler of the browser listener: the App API under
// its base path and the web bundle with SPA fallback for every other GET. It
// panics on options that wire a job only half (checkDeadlines), a mistake of
// the caller's code that would otherwise leave the job silently unbound.
func NewBrowser(opts BrowserOptions) *Mux {
	return newBrowser(opts, appImplemented, func(s *appServer) appapi.StrictServerInterface { return s })
}

// errHalfDeadlines refuses BrowserOptions that set only one of Deadlines and
// DeadlineStore.
var errHalfDeadlines = errors.New("httpapi: BrowserOptions sets only one of Deadlines and DeadlineStore")

// checkDeadlines refuses a deadline job without its store or a store without
// the job: the job would never be bound, and no session would end at its
// source deadline (FR-AUDIO-016, FR-PLAY-011).
func (o BrowserOptions) checkDeadlines() error {
	if (o.Deadlines == nil) != (o.DeadlineStore == nil) {
		return errHalfDeadlines
	}
	return nil
}

// newBrowser builds the browser handler with the given implemented
// operations and strict server, so tests can serve fake handlers.
func newBrowser(opts BrowserOptions, implemented map[string]bool, server func(*appServer) appapi.StrictServerInterface) *Mux {
	if err := opts.checkDeadlines(); err != nil {
		panic(err)
	}
	if opts.Bundle == nil {
		opts.Bundle = web.Bundle
	}
	opts.Logger = logging.OrDiscard(opts.Logger)
	if opts.Now == nil {
		opts.Now = time.Now
	}
	lim := opts.Requests
	if lim.MaxBodyBytes <= 0 {
		lim.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if lim.UnauthenticatedPerMinute <= 0 {
		lim.UnauthenticatedPerMinute = DefaultUnauthenticatedPerMinute
	}
	if lim.AuthenticatedPerMinute <= 0 {
		lim.AuthenticatedPerMinute = DefaultAuthenticatedPerMinute
	}
	if opts.Throttle == nil {
		opts.Throttle = auth.NewThrottle(opts.Now)
	}
	if opts.Events == nil {
		opts.Events = events.New(events.Options{Now: opts.Now})
	}
	if opts.Liveness == nil {
		opts.Liveness = nodes.NewLiveness(nodes.Options{Timeout: config.OfflineTimeoutPeriods * config.DefaultHeartbeatInterval, Now: opts.Now})
	}
	if opts.NodeCaller == nil {
		opts.NodeCaller = nodes.NewCaller(nodes.CallerOptions{Timeout: config.DefaultNodeCallTimeout})
	}
	if !opts.RuntimeID.Valid {
		if id, err := playback.NewRuntimeID(); err == nil {
			opts.RuntimeID = id
		}
	}
	if opts.PlaybackSessions == nil {
		opts.PlaybackSessions = playback.NewRegistry(0)
	}
	if opts.Media == nil {
		opts.Media = noMedia{}
	}
	if opts.Playback.SourceWait <= 0 {
		opts.Playback.SourceWait = config.Duration(config.DefaultSourceWait)
	}
	if opts.Rejoin == nil {
		opts.Rejoin = func(uuid.UUID) {}
	}
	if opts.Monitor == nil {
		opts.Monitor = NewMonitor(MonitorOptions{
			Pool: opts.Pool, Events: opts.Events, Liveness: opts.Liveness, Media: opts.Media, Logger: opts.Logger, Now: opts.Now,
		})
	}
	srv := &appServer{
		monitor:     opts.Monitor,
		metrics:     opts.Monitor.o.Metrics,
		runtimeID:   opts.RuntimeID,
		sessions:    opts.PlaybackSessions,
		playbackCfg: opts.Playback,
		audio:       opts.Audio,
		media:       opts.Media,
		itemEnds:    opts.ItemEnds,
		next:        opts.NextItems,
		endRetries:  opts.EndRetries,
		rejoin:      opts.Rejoin,
		deadlines:   opts.Deadlines,
		library:     opts.Library,
		smallCovers: newSmallCovers(smallCoverCacheBytes, smallCoverSlots(), func(b []byte) ([]byte, bool) {
			return library.ShrinkCover(opts.Logger, b)
		}),
		newest:             opts.NewestCovers,
		music:              opts.Music,
		lyrics:             opts.Lyrics,
		details:            opts.QueueDetails,
		spotify:            opts.Spotify,
		spotifyCovers:      make(chan struct{}, maxSpotifyCoverReads),
		dataRoot:           opts.DataRoot,
		upload:             opts.Upload,
		nodeCaller:         opts.NodeCaller,
		speakerLogs:        opts.SpeakerLogs,
		controlFingerprint: opts.ControlFingerprint,
		liveness:           opts.Liveness,
		db:                 opts.DB,
		pool:               opts.Pool,
		keyed:              opts.Keyed,
		hasher:             hasherOf(opts.Hasher),
		throttle:           opts.Throttle,
		origin:             opts.Origin,
		publicName:         opts.PublicName,
		auth:               opts.Auth,
		events:             opts.Events,
		now:                opts.Now,
		log:                opts.Logger,
	}
	srv.advanceBudget = advanceBudgetOf(opts.Requests.WriteTimeout.Std(), opts.NodeCaller.Timeout())
	if b, ok := opts.Media.(itemBinder); ok {
		b.BindItems(srv.mediaItemEnd, srv.ready.lend)
	}
	sessions, tokens, rights := opts.Sessions, opts.DeviceTokens, opts.Rights
	if opts.Pool != nil {
		srv.queries = db.New(opts.Pool)
		if sessions == nil {
			sessions = QueriesSessionStore{Queries: srv.queries}
		}
		if tokens == nil {
			tokens = QueriesDeviceTokenStore{Queries: srv.queries}
		}
		if rights == nil {
			rights = QueriesRights{Queries: srv.queries}
		}
		if opts.Deadlines != nil && opts.DeadlineStore != nil {
			opts.Deadlines.Bind(opts.DeadlineStore, srv.endDue)
		}
		if opts.EndRetries != nil {
			opts.EndRetries.Bind(srv.retryEnd)
		}
		if opts.ItemEnds != nil {
			// An advance holds a connection while it checks files; half the
			// pool stays for everything else.
			opts.ItemEnds.Bind(srv.endItem, int(opts.Pool.Config().MaxConns)/2)
		}
		if opts.NextItems != nil {
			opts.NextItems.Bind(srv.prepareNext, srv.ready.drop)
		}
		if opts.SpotifySessions != nil {
			opts.SpotifySessions.app, srv.spotifySessions = srv, opts.SpotifySessions
		}
	}

	srv.tokenUse = &deviceTokenUse{store: tokens, now: opts.Now, log: opts.Logger}
	api := operations.App
	authn := &sessionAuthenticator{
		sessions: sessions,
		tokens:   tokens,
		tokenUse: srv.tokenUse,
		rights:   rights,
		keyed:    opts.Keyed,
		limiter:  newRateLimiter(lim.AuthenticatedPerMinute, opts.Now),
		now:      opts.Now,
		log:      opts.Logger,
	}
	m := newMux(api, implemented, errcode.Forbidden, authn, opts.Logger)
	m.metrics = srv.metrics
	m.rules = &requestRules{
		origin:    opts.Origin,
		other:     opts.PublicName,
		maxBody:   int64(lim.MaxBodyBytes),
		anonymous: newRateLimiter(lim.UnauthenticatedPerMinute, opts.Now),
	}
	m.bodyTypes = jsonBodyTypes(reflect.TypeFor[appapi.StrictServerInterface]())
	strict := appapi.NewStrictHandlerWithOptions(server(srv), []appapi.StrictMiddlewareFunc{withRequestInfo}, appapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestError,
		ResponseErrorHandlerFunc: responseError(opts.Logger, errcode.Forbidden),
	})
	appapi.HandlerWithOptions(strict, appapi.StdHTTPServerOptions{
		BaseURL:          api.BasePath,
		BaseRouter:       m,
		ErrorHandlerFunc: parameterError,
	})
	bundle := web.Handler(opts.Bundle, http.HandlerFunc(notFound))
	m.handleOther("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path, api.BasePath) {
			notFound(w, r)
			return
		}
		bundle.ServeHTTP(w, r)
	}))
	return m
}

// isAPIPath reports whether path belongs to the App API's URL space, which
// the SPA fallback never answers.
func isAPIPath(path, basePath string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/") ||
		path == basePath || strings.HasPrefix(path, basePath+"/")
}

// ClientOptions configures the Client API listener's handler. internal/server
// fills it from the configuration and the key material.
type ClientOptions struct {
	// Metrics counts the requests; nil counts nothing.
	Metrics *metrics.Metrics
	// Pool is the database of the handlers; nil in unit tests.
	Pool *pgxpool.Pool
	// Speakers finds speakers by node identity. nil means the database
	// (QueriesNodeStore on Pool) when Pool is set; without both, no speaker
	// is ever found.
	Speakers NodeStore
	// Keyed hashes node credentials and pairing codes (ADR 0010).
	Keyed *auth.KeyedHash
	// Nodes are the speaker-node settings and the Client API request
	// limits; a zero limit or heartbeat interval means its default.
	Nodes config.Nodes
	// Liveness records heartbeats and tells which speakers are online
	// (package nodes); nil means a tracker on Now with Nodes.OfflineTimeout
	// that publishes nothing.
	Liveness *nodes.Liveness
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Events is the live-update hub of the browser listener (ADR 0012), on
	// which registration publishes pendingSpeaker changes; nil means a new
	// hub on Now that no stream reads.
	Events *events.Hub
	// SpeakerLogs stores uploaded speaker logs (ADR 0044); nil means
	// uploadNodeLogs answers 500 internal_error.
	SpeakerLogs *speakerlogs.Store
	// RuntimeID is this server process's runtime ID, the browser listener's
	// (BrowserOptions.RuntimeID); an invalid value means no session is
	// current, so renewPlaybackAuthority and reportSessionEvent answer
	// 409 session_not_active.
	RuntimeID pgtype.UUID
	// PlaybackSessions is the in-memory state of the live playback sessions,
	// shared with the browser listener; nil means a new, empty registry.
	PlaybackSessions *playback.Registry
	// Playback are the playback session timings; a zero value means its
	// default.
	Playback config.Playback
	// Deadlines is the session deadline job, kicked when a session event
	// sets a source deadline; nil means none.
	Deadlines *playback.Deadlines
	// Rejoin, when set, is called with a receiver's speaker ID after its
	// local_session_cleared made it recovering (jobs.Rejoiner.Trigger, ADR 0078
	// point 2); it must not block.
	Rejoin func(speakerID uuid.UUID)
	// EndRetries is the job that ends a stopping session once more, handed
	// one whose speaker cleared after it refused the stop (BUG-088); nil
	// means none.
	EndRetries *playback.EndRetries
	// Media is the media pipeline the capture upload feeds (the browser
	// listener's MediaBridge, ADR 0077 point 6); nil means
	// uploadCaptureAudio answers 500 internal_error.
	Media CaptureMedia
	// CaptureCheck is how often a running capture upload checks again that
	// it may go on; zero means one second.
	CaptureCheck time.Duration
	Logger       *slog.Logger
}

// NewClient returns the handler of the Client API listener. The node rule
// kinds are applied by nodeAuthenticator; the operations not implemented yet
// are refused by the router.
func NewClient(opts ClientOptions) *Mux {
	return buildClient(opts, clientImplemented, func(s *clientServer) clientapi.StrictServerInterface { return s })
}

// buildClient builds the Client API handler with the given implemented
// operations and strict server, so tests can serve fake handlers.
func buildClient(opts ClientOptions, implemented map[string]bool, server func(*clientServer) clientapi.StrictServerInterface) *Mux {
	opts.Logger = logging.OrDiscard(opts.Logger)
	if opts.Now == nil {
		opts.Now = time.Now
	}
	n := opts.Nodes
	if n.HeartbeatInterval <= 0 {
		n.HeartbeatInterval = config.Duration(config.DefaultHeartbeatInterval)
	}
	if n.PairingCodeValidity <= 0 {
		n.PairingCodeValidity = config.Duration(config.DefaultPairingCodeValidity)
	}
	if n.NodeCallTimeout <= 0 {
		n.NodeCallTimeout = config.Duration(config.DefaultNodeCallTimeout)
	}
	if n.OfflineTimeout <= 0 {
		n.OfflineTimeout = config.Duration(config.OfflineTimeoutPeriods * n.HeartbeatInterval.Std())
	}
	if n.PendingExpiry <= 0 {
		n.PendingExpiry = config.Duration(config.DefaultPendingExpiry)
	}
	for _, l := range []struct {
		v   *int
		def int
	}{
		{&n.MaxBodyBytes, DefaultClientMaxBodyBytes},
		{&n.MaxLogBodyBytes, DefaultClientMaxLogBodyBytes},
		{&n.UnadoptedPerMinute, DefaultClientUnadoptedPerMinute},
		{&n.AdoptedPerMinute, DefaultClientAdoptedPerMinute},
		{&n.LogsPerMinute, DefaultClientLogsPerMinute},
		{&n.PendingMax, config.DefaultPendingMax},
	} {
		if *l.v <= 0 {
			*l.v = l.def
		}
	}
	if opts.Liveness == nil {
		opts.Liveness = nodes.NewLiveness(nodes.Options{Timeout: n.OfflineTimeout.Std(), Now: opts.Now})
	}
	if opts.Events == nil {
		opts.Events = events.New(events.Options{Now: opts.Now})
	}
	if opts.PlaybackSessions == nil {
		opts.PlaybackSessions = playback.NewRegistry(0)
	}
	srv := &clientServer{liveness: opts.Liveness, pool: opts.Pool, keyed: opts.Keyed, nodes: n, events: opts.Events, now: opts.Now, log: opts.Logger, speakerLogs: opts.SpeakerLogs,
		runtimeID: opts.RuntimeID, sessions: opts.PlaybackSessions, playbackCfg: config.Playback.WithDefaults(opts.Playback), deadlines: opts.Deadlines,
		rejoin: opts.Rejoin, endRetries: opts.EndRetries, media: opts.Media, captures: newCaptureUploads(), captureCheck: opts.CaptureCheck}
	if srv.captureCheck <= 0 {
		srv.captureCheck = defaultCaptureCheck
	}
	speakers := opts.Speakers
	if opts.Pool != nil {
		srv.queries = db.New(opts.Pool)
		if speakers == nil {
			speakers = QueriesNodeStore{Queries: srv.queries}
		}
	}
	srv.speakers = speakers
	api := operations.Client
	authn := &nodeAuthenticator{
		store:      speakers,
		keyed:      opts.Keyed,
		maxBody:    int64(n.MaxBodyBytes),
		maxLogBody: int64(n.MaxLogBodyBytes),
		unadopted:  newRateLimiter(n.UnadoptedPerMinute, opts.Now),
		refused:    newRateLimiter(n.UnadoptedPerMinute, opts.Now),
		adopted:    newRateLimiter(n.AdoptedPerMinute, opts.Now),
		logs:       newRateLimiter(n.LogsPerMinute, opts.Now),
		events:     opts.Events,
		now:        opts.Now,
		log:        opts.Logger,
	}
	m := newMux(api, implemented, errcode.Unauthenticated, authn, opts.Logger)
	m.metrics = opts.Metrics
	m.client = &clientRules{}
	m.closers = append(m.closers, srv.captures.close)
	m.bodyTypes = jsonBodyTypes(reflect.TypeFor[clientapi.StrictServerInterface]())
	strict := clientapi.NewStrictHandlerWithOptions(server(srv), []clientapi.StrictMiddlewareFunc{captureController}, clientapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  clientRequestError,
		ResponseErrorHandlerFunc: responseError(opts.Logger, errcode.Unauthenticated),
	})
	clientapi.HandlerWithOptions(strict, clientapi.StdHTTPServerOptions{
		BaseURL:          api.BasePath,
		BaseRouter:       m,
		ErrorHandlerFunc: clientParameterError,
	})
	m.handleOther("/", http.HandlerFunc(notFound))
	return m
}

// appServer implements the App API operations. Its methods live in one file
// per topic, and each file registers the operations it implements with
// implementApp in its init function (implemented.go). When a method runs,
// the router has already applied the request rules and the operation's
// authorization rule; CallerFrom and RefreshTokenFrom return the admitted
// caller.
//
// Fields handlers use:
//
//   - pool: the database, for transactions (pool.Begin, then
//     queries.WithTx(tx)); nil in unit tests.
//   - queries: the sqlc queries (internal/store/db) on pool; nil without
//     pool.
//   - keyed: the keyed hash of tokens, reset codes and link tokens.
//   - hasher: Argon2id password hashing (Hash, Verify, DummyVerify).
//   - throttle: the per-username throttle of sign-in and recovery
//     (NFR-AUTH-005); every operation that checks a password or reset code
//     for a username shares it (Begin, then Fail, Succeed or Abort).
//   - origin: the public origin.
//   - auth: the account and session settings (lifetimes, hashing). The
//     session limit is the constant MaxSessionsPerUser.
//   - library: the options of library roots (library.New): check timeout,
//     mount table, logger.
//   - events: the live-update hub (ADR 0012, package events), never nil.
//     Publish change events and signal session ends after the commit.
//   - now: the clock; use it instead of time.Now, so tests control time.
//   - log: the App API logger; never log credentials (NFR-AUTH-003).
//   - nodeCaller: the Node API client (package nodes), never nil. Call nodes
//     outside database transactions.
type appServer struct {
	operations.UnimplementedApp
	monitor *Monitor
	metrics *metrics.Metrics // nil counts nothing
	// db is pinged by getReadiness.
	db       Pinger
	pool     *pgxpool.Pool
	queries  *db.Queries
	keyed    *auth.KeyedHash
	tokenUse *deviceTokenUse // last use of the device tokens
	hasher   passwordHasher  // nil without BrowserOptions.Hasher
	throttle *auth.Throttle
	origin   string
	// publicName is the origin of the public name, or "" (ADR 0191).
	publicName string
	auth       config.Auth
	events     *events.Hub
	liveness   *nodes.Liveness // Online(speakerID); never nil
	// nodeCaller calls the speakers' Node API; never nil.
	nodeCaller *nodes.Caller
	// speakerLogs reads the stored speaker logs (ADR 0044); nil without one.
	speakerLogs *speakerlogs.Store
	// controlFingerprint is the server control key's SPKI fingerprint.
	controlFingerprint string
	// runtimeID is this process's runtime ID, stored in every new session.
	runtimeID pgtype.UUID
	// sessions is the in-memory state of the live playback sessions
	// (skipped members, event dedupe, pairing); never nil.
	sessions *playback.Registry
	// playbackCfg are the playback timings (SourceWait set).
	playbackCfg config.Playback
	// audio is the media endpoint told to prepared nodes (s.coordinator()).
	audio config.Audio
	// media is the media pipeline of file sessions; never nil.
	media SessionMedia
	// itemEnds is the item-end job that the engine's item ends go to
	// (mediaItemEnd); may be nil.
	itemEnds *playback.ItemEnds
	// deadlines is the session deadline job, kicked when a failed file
	// source could not be ended at once; may be nil.
	deadlines *playback.Deadlines
	// endRetries takes the sessions whose normal ending failed after it
	// began (endFailed); may be nil.
	endRetries *playback.EndRetries
	// rejoin starts the rejoin of a speaker just added to a playing session;
	// never nil.
	rejoin func(speakerID uuid.UUID)
	// tokens is the engine token of each file session's current item.
	tokens mediaTokens
	// mediaPaths are the running media path tests (testSpeakerMediaPath).
	mediaPaths mediaPathTests
	// pauseHolds is the client hold of each paused file session.
	pauseHolds pauseHolds
	// slowEnds counts the natural ends refused for slow decodes.
	slowEnds slowEnds
	// songBreaks and fileWaits are what the item ends tried before of songs
	// that broke off and of libraries that cannot be read.
	songBreaks songBreaks
	fileWaits  fileWaits
	// next is the job that opens the next items ahead; ready is what it opened.
	next  *playback.Preparations
	ready readyItems
	// advanceBudget is how long one advance request may go on checking
	// candidates (advanceBudgetOf): requests.write_timeout less the time
	// its end and its answer may still take.
	advanceBudget time.Duration
	// betweenAdvanceTx is nil outside tests; a test sets it to change the
	// session between two transactions of one advance (FEAT-052).
	betweenAdvanceTx func()
	// afterFailedCommit is nil outside tests; a test sets it to change the
	// session between a transport commit that failed and its lookup
	// (transportStored).
	afterFailedCommit func()
	// library are the options of every library.Root the handlers make.
	library library.Options
	// smallCovers makes and keeps the small covers of getLibraryCover.
	smallCovers *smallCovers
	// newest holds the covers of the newest albums; nil: none.
	newest *NewestCovers
	// music is the index of the songs; nil: none.
	music *MusicIndex
	// lyrics asks LRCLIB for words; nil: never.
	lyrics *lyrics.Finder
	// details finds what a start or an append left open; nil: nothing.
	details *QueueDetails
	// spotify is the Spotify service; nil without the experiment.
	spotify *SpotifyService
	// spotifySessions are its sessions; nil without the experiment.
	spotifySessions *SpotifySessions
	// spotifyCovers holds a place for every cover being read from the Spotify
	// service.
	spotifyCovers chan struct{}
	// beforeCoverOpen is nil outside tests; a test sets it to replace a file
	// between two steps of openCover.
	beforeCoverOpen func()
	// listFolder and probeFollowing, when set, replace Root.ListFolderFiles
	// and Root.ProbeEntries for the files after a pressed one (tests).
	listFolder     func(ctx context.Context, root *library.Root, folder string) ([]library.Entry, error)
	probeFollowing func(ctx context.Context, root *library.Root, files []library.Entry) ([]library.FileProbe, error)
	// dataRoot is the data root of server-created libraries; nil without one.
	dataRoot *library.DataRoot
	// upload are the upload limits.
	upload UploadConfig
	// uploads counts the running uploads against upload.MaxConcurrent.
	uploads uploadSlots
	// uploadIdle is the read deadline an upload renews before every read
	// of its body; zero means defaultUploadIdle (tests shorten it).
	uploadIdle time.Duration
	// shuffle permutes n elements as rand.Shuffle does (Fisher-Yates); nil
	// means math/rand/v2's rand.Shuffle. Tests set a seeded one.
	shuffle func(n int, swap func(i, j int))
	// queueLimit is the file limit of one folder start or append; zero means
	// maxQueueItems (tests lower it).
	queueLimit int
	// coverNow is the clock of a listing's cover deadline; nil means time.Now
	// (tests).
	coverNow func() time.Time
	now      func() time.Time
	log      *slog.Logger
}

// clientServer implements the Client API operations. Its methods live in one
// file per topic, and each file registers the operations it implements with
// implement(operations.Client, clientImplemented, ids) in its init function.
// When a method runs, the router has applied the operation's rule kind and
// the Client API limits (nodeAuthenticator); NodeFrom returns the admitted
// node.
//
// Fields handlers use:
//
//   - pool, queries: the database and the sqlc queries on it; nil in unit
//     tests.
//   - keyed: the keyed hash of node credentials and pairing codes.
//   - nodes: the speaker-node settings, defaults applied (heartbeat
//     interval, offline timeout, pairing code validity, node call timeout).
//   - events: the live-update hub, never nil. Publish change events after
//     the commit.
//   - now: the clock; log: the Client API logger, never log credentials or
//     pairing codes (NFR-OPS-002).
type clientServer struct {
	operations.UnimplementedClient
	pool    *pgxpool.Pool
	queries *db.Queries
	keyed   *auth.KeyedHash
	nodes   config.Nodes
	events  *events.Hub
	// liveness is the heartbeat tracker (package nodes); never nil.
	liveness *nodes.Liveness
	// speakerLogs stores the uploaded speaker logs (ADR 0044).
	speakerLogs *speakerlogs.Store
	// runtimeID, sessions, playbackCfg (defaults applied) and deadlines
	// serve renewPlaybackAuthority and reportSessionEvent
	// (client_playback.go); sessions is never nil, deadlines may be.
	runtimeID   pgtype.UUID
	sessions    *playback.Registry
	playbackCfg config.Playback
	deadlines   *playback.Deadlines
	// rejoin triggers a receiver's rejoin after local_session_cleared; nil
	// means none (the rejoin sweep still picks the member up).
	rejoin func(speakerID uuid.UUID)
	// endRetries completes a refused stop once the speaker cleared by itself
	// (clearedAfterStop); nil: none.
	endRetries *playback.EndRetries
	// media is the pipeline the capture upload feeds; nil: none.
	media CaptureMedia
	// captures holds the running capture upload of each session, so a new
	// one replaces it (client_capture.go); never nil.
	captures *captureUploads
	// captureCheck is how often a running capture upload checks again that
	// it may go on; tests shorten it.
	captureCheck time.Duration
	// speakers is the authenticator's NodeStore; it records the identity
	// conflict of a refused credential request (FR-DISC-003). nil: none.
	speakers NodeStore
	// capLog limits the log line of a registration refused at the
	// pending-speaker cap to one a minute (registration_handlers.go).
	capLog logLimiter
	now    func() time.Time
	log    *slog.Logger
}

// requestError answers a body the generated code cannot decode.
func requestError(w http.ResponseWriter, _ *http.Request, _ error) {
	WriteError(w, errcode.InvalidRequest, "The request body is not valid JSON or does not have the expected shape.")
}

// clientRequestError is requestError of the Client API, where the body limit
// is enforced while the generated decoder reads the body: a body over the
// limit answers 413 body_too_large (client-api.yaml "Request rules").
func clientRequestError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteError(w, errcode.BodyTooLarge, "The request body is too large.")
		return
	}
	requestError(w, r, err)
}

// parameterError answers a malformed path, query or header parameter.
func parameterError(w http.ResponseWriter, _ *http.Request, _ error) {
	WriteError(w, errcode.InvalidRequest, "A path, query or header parameter is malformed.")
}

// responseError answers a handler error. The cause is logged, never sent.
// ErrNotImplemented (normally stopped by the router already) gets the API's
// not-implemented code.
func responseError(log *slog.Logger, notImplemented errcode.Code) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(err, operations.ErrNotImplemented) {
			WriteError(w, notImplemented, "This operation is not available yet.")
			return
		}
		level := slog.LevelError
		if r.Context().Err() != nil {
			level = slog.LevelDebug // the client went away before it had the answer
		}
		log.LogAttrs(r.Context(), level, "handler failed", slog.String("error", err.Error()))
		WriteError(w, errcode.InternalError, "Internal server error.")
	}
}

// notFound answers a path that is no route of the API.
func notFound(w http.ResponseWriter, _ *http.Request) {
	WriteError(w, errcode.NotFound, "No such resource.")
}
