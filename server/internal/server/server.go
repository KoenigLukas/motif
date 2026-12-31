// Package server runs the motif central server: it connects to PostgreSQL
// with retry, migrates the schema, opens the browser HTTPS listener, the
// HTTP redirect listener and the Client API listener, runs the periodic
// session cleanup, and serves until its context ends (FR-OPS-008, ADR 0005, ADR 0013, ADR 0015, ADR 0029).
package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/discovery"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/httpapi"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/logstore"
	"github.com/KoenigLukas/motif/server/internal/lyrics"
	"github.com/KoenigLukas/motif/server/internal/metrics"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/publiccert"
	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/supervise"
	"github.com/KoenigLukas/motif/server/internal/trustpage"
)

// ShutdownTimeout bounds the graceful shutdown of the listeners.
const ShutdownTimeout = 10 * time.Second

// Addresses are the bound listener addresses, reported once serving starts.
type Addresses struct {
	HTTPS     net.Addr
	HTTP      net.Addr // nil when the redirect listener is disabled
	ClientAPI net.Addr
}

// Options configures Run.
type Options struct {
	Config *config.Config
	Keys   *keys.Material
	Logger *slog.Logger
	// Migrate options; the zero value applies the embedded migrations.
	Migrate migrate.Options
	// Ready, when set, is called with the bound addresses once every
	// listener is open.
	Ready func(Addresses)
}

// services is everything Run builds before any listener or job starts. The
// database pool is owned by Run and passed on separately.
type services struct {
	metrics     *metrics.Metrics
	keyed       *auth.KeyedHash
	hasher      *auth.Hasher
	speakerLogs *speakerlogs.Store
	hub         *events.Hub
	queries     *db.Queries
	liveness    *nodes.Liveness
	offline     time.Duration
	nodeCaller  *nodes.Caller
	reconciler  *jobs.NodeReconciler
	rejoin      *jobs.Rejoiner
	runtimeID   pgtype.UUID
	sessions    *playback.Registry
	deadlines   *playback.Deadlines
	itemEnds    *playback.ItemEnds
	nextItems   *playback.Preparations
	endRetries  *playback.EndRetries
	presence    *jobs.PlaybackPresence
	lapses      *playback.Lapses
	libraryOpts library.Options
	newest      *httpapi.NewestCovers
	music       *httpapi.MusicIndex
	details     *httpapi.QueueDetails
	media       *httpapi.MediaBridge
	publicCert  *publiccert.Manager // nil without a public name (ADR 0191)
	// The Spotify experiment; nil without spotify.socket.
	spotify         *httpapi.SpotifyService
	spotifySessions *httpapi.SpotifySessions
	spotifyJob      *httpapi.SpotifyJob
}

// servingSet is the bound listeners with the HTTP servers that serve them, the
// Client API handler (shutdown closes it before the servers) and the library
// job.
type servingSet struct {
	servers    []*http.Server
	lns        []net.Listener
	listeners  boundListeners
	clientAPI  *httpapi.Mux
	libraryJob *httpapi.LibraryJob
}

// Run starts the server and blocks until ctx ends (graceful shutdown) or a
// start step fails. Every failure is returned as *StartError naming the step.
// The steps, in order: open the store and migrate, build the services, start
// the media pipeline, end the old runtime's sessions, prepare the library
// storage, bind the listeners and build the servers, start the background
// jobs, serve, announce, wait, shut down.
func Run(ctx context.Context, opts Options) error {
	log := logging.Component(opts.Logger, "server")
	cfg := opts.Config

	pool, err := openStore(ctx, opts)
	if err != nil {
		return err
	}
	defer pool.Close()

	sv, err := buildServices(pool, opts)
	if err != nil {
		return err
	}
	defer sv.speakerLogs.Close()

	stopMedia := startMedia(ctx, sv.media, logging.Component(opts.Logger, "audio"))
	defer stopMedia()
	if sv.spotifySessions != nil {
		defer sv.spotifySessions.Close() // after the jobs, before the engine
	}
	endOldRuntimeSessions(ctx, pool, sv.nodeCaller, sv.runtimeID, logging.Component(opts.Logger, "playback"))

	dataRoot, err := prepareLibraryStorage(ctx, sv, opts)
	if err != nil {
		return err
	}

	set, err := buildServers(ctx, pool, sv, opts, dataRoot)
	if err != nil {
		return err
	}

	// The session cleanup stops when Run returns (data-model.md auth_sessions).
	jobCtx, stopJobs := context.WithCancel(ctx)
	waitJobs := startJobs(jobCtx, pool, sv, set.libraryJob, opts)
	defer func() {
		stopJobs()
		waitJobs()
	}()

	serveErr := startServers(set)
	addrs := reportServing(log, set)
	stopAnnouncer := func() {}
	// Announce the Client API and the App API only now that the server is ready;
	// a failure is logged, never fatal (FR-DISC-006, FR-DISC-008, ADR 0042).
	if tcp, ok := addrs.ClientAPI.(*net.TCPAddr); ok && cfg.Discovery.Enabled {
		announcer := discovery.New(discovery.Options{InstanceName: cfg.Discovery.InstanceName, Port: tcp.Port, Origin: cfg.PublicOrigin, Logger: logging.Component(opts.Logger, "discovery")})
		if err := announcer.Start(ctx); err != nil {
			log.Warn("discovery not started", slog.String("error", err.Error()))
		}
		stopAnnouncer = announcer.Stop
	}
	if opts.Ready != nil {
		opts.Ready(addrs)
	}

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case runErr = <-serveErr:
		log.Error("listener failed, shutting down", slog.String("error", runErr.Error()))
	}
	stopJobs()      // no job begins anything during the shutdown
	stopAnnouncer() // goodbye packets first, while the listeners still answer
	return shutdown(ctx, sv.hub, set, runErr)
}

// openStore connects to PostgreSQL with retry and migrates the schema. A
// failed migration closes the pool before it returns.
func openStore(ctx context.Context, opts Options) (*pgxpool.Pool, error) {
	pool, err := connect(ctx, opts.Config.Database, opts.Keys.DatabasePassword, logging.Component(opts.Logger, "database"), clock.Real{})
	if err != nil {
		return nil, err
	}
	if err := runMigrations(ctx, pool, opts.Migrate, logging.Component(opts.Logger, "migrate")); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// buildServices makes the hashers, the speaker logs, the live-update hub, the
// liveness tracker, the Node API caller, the session registry, the state of the
// jobs and the media bridge (not yet running). Nothing it builds starts a
// goroutine. On an error it releases what it opened.
func buildServices(pool *pgxpool.Pool, opts Options) (*services, error) {
	cfg := opts.Config
	sv := &services{metrics: metrics.New(nil)}
	var err error

	sv.keyed, err = auth.NewKeyedHash(opts.Keys.HMACKey)
	if err != nil {
		return nil, &StartError{Step: "auth", Err: err}
	}
	sv.hasher, err = auth.NewHasher(auth.OptionsFromConfig(cfg.Auth.PasswordHash))
	if err != nil {
		return nil, &StartError{Step: "auth", Err: err}
	}

	// The speaker logs directory is created at start; an unwritable one
	// stops the start with a clear step (FR-OPS-012, ADR 0044).
	sv.speakerLogs, err = speakerlogs.Open(speakerlogs.Options{
		Directory:  cfg.SpeakerLogs.Directory,
		MaxFileMiB: cfg.SpeakerLogs.MaxFileMiB,
		KeptFiles:  cfg.SpeakerLogs.KeptFiles,
		MaxAge:     cfg.SpeakerLogs.MaxAge.Std(),
		Compress:   cfg.SpeakerLogs.Compress,
	})
	if err != nil {
		return nil, &StartError{Step: "speaker logs", Err: err}
	}

	// The live-update hub lives as long as the server (ADR 0012); its
	// event IDs start at this boot time.
	hub := events.New(events.OptionsFromConfig(cfg.Events))
	sv.hub = hub

	// The liveness tracker starts empty: every speaker is offline until its
	// first heartbeat (FR-DISC-004). It publishes online changes to the hub.
	queries := db.New(pool)
	sv.queries = queries
	offline := cfg.Nodes.OfflineTimeout.Std()
	if offline <= 0 {
		beat := cfg.Nodes.HeartbeatInterval.Std()
		if beat <= 0 {
			beat = config.DefaultHeartbeatInterval
		}
		offline = config.OfflineTimeoutPeriods * beat
	}
	sv.offline = offline
	// A member going offline also changes its playback session
	// (FR-PLAY-011, jobs.PlaybackPresence, set below before anything
	// calls the tracker).
	publishOnline := nodes.Publisher(hub, func(ctx context.Context, id uuid.UUID) (events.Audience, error) {
		return audience.Speaker(ctx, queries, pgtype.UUID{Bytes: id, Valid: true})
	}, logging.Component(opts.Logger, "liveness"))
	// A speaker coming back online is reconciled with its node in the
	// background (ADR 0075 point 6; jobs.NodeReconciler, set below).
	liveness := nodes.NewLiveness(nodes.Options{
		Timeout: offline,
		Changed: func(id uuid.UUID, online bool) {
			publishOnline(id, online)
			sv.presence.Changed(id, online)
			sv.reconciler.Changed(id, online)
		},
	})
	sv.liveness = liveness

	// The Node API caller presents the control key and pins each node's
	// identity; every call is bounded by nodes.node_call_timeout
	// (NFR-PLAY-002, ADR 0015).
	callTimeout := cfg.Nodes.NodeCallTimeout.Std()
	if callTimeout <= 0 {
		callTimeout = config.DefaultNodeCallTimeout
	}
	sv.nodeCaller = nodes.NewCaller(nodes.CallerOptions{Certificate: opts.Keys.Control, Timeout: callTimeout, Failed: func(k nodes.FailureKind) { sv.metrics.NodeCallFailed(k.String()) }})
	// The end-retry job finishes a normal ending whose database work failed
	// after the session went stopping (BUG-008); the browser listener binds
	// it to its end-session routine.
	sv.endRetries = playback.NewEndRetries()
	// A lost member rejoins its session (ADR 0078 points 2 to 7), and an added
	// one joins it the same way (ADR 0126): handed over by the reconciler, the
	// lapse job, local_session_cleared and the browser listener, and
	// retried every heartbeat interval; set below once the registry exists.
	sv.reconciler = jobs.NewNodeReconciler(jobs.ReconcileOptions{
		Pool: pool, Caller: sv.nodeCaller, Events: hub, Logger: logging.Component(opts.Logger, "liveness"),
		Rejoin: func(id uuid.UUID) { sv.rejoin.Trigger(id) }, EndRetries: sv.endRetries,
	})

	// The runtime ID marks the sessions this process creates; sessions of
	// another runtime ID were left by an earlier process (FR-PLAY-011,
	// D-067). The registry holds the session state that never outlives the
	// process.
	sv.runtimeID, err = playback.NewRuntimeID()
	if err != nil {
		_ = sv.speakerLogs.Close()
		return nil, &StartError{Step: "runtime id", Err: err}
	}
	sv.sessions = playback.NewRegistry(0)
	// The deadline job ends the sessions whose source wait, phone grace or
	// required source ran out (D-044, FR-AUDIO-016, FR-PLAY-011); the
	// browser listener binds it to its end-session routine.
	sv.deadlines = playback.NewDeadlines()
	// The item-end job acts on the engine's item ends: the advance of a file
	// that ended, the end of a session whose source failed (FR-AUDIO-017,
	// ADR 0073 point 5). The media bridge's ends go to it (BrowserOptions).
	sv.itemEnds = playback.NewItemEnds()
	sv.nextItems = playback.NewPreparations(playback.PreparationDelay)
	sv.presence = jobs.NewPlaybackPresence(jobs.PresenceOptions{
		Pool: pool, Liveness: liveness, Events: hub, Deadlines: sv.deadlines,
		Logger: logging.Component(opts.Logger, "playback"),
	})
	// The lapse job makes a playing or starting member recovering once its
	// authority ran out (ADR 0078 point 1, NFR-AUDIO-006, BUG-001).
	sv.lapses = jobs.NewPlaybackLapse(jobs.LapseOptions{
		Pool: pool, RuntimeID: sv.runtimeID, PlaybackSessions: sv.sessions, Playback: cfg.Playback,
		Events: hub, Deadlines: sv.deadlines, OnLapse: func(s, id uuid.UUID) { sv.rejoin.OnLapse(s, id) },
		Logger: logging.Component(opts.Logger, "playback"),
	})
	// No library root may be or lie under a system folder or one of the
	// server's own folders (audit 2026-12-13 F-11, ownFolders).
	sv.libraryOpts = library.Options{
		Timeout: cfg.Library.CheckTimeout.Std(),
		Logger:  logging.Component(opts.Logger, "library"),
		Refused: library.NewRefusedRoots(ownFolders(cfg)...),
		Probes:  library.NewProbeMemory(),
		Covers:  library.NewCoverMemory(),
	}
	// The covers of the libraries' newest albums (ADR 0141): the browser
	// listener asks for looks and shows the results, a job does the looks.
	sv.newest = httpapi.NewNewestCovers(httpapi.NewestCoversOptions{
		Pool: pool, Events: hub, Library: sv.libraryOpts, Logger: logging.Component(opts.Logger, "library"),
	})
	// The songs of all libraries by their tags (ADR 0182).
	sv.music = httpapi.NewMusicIndex(httpapi.MusicIndexOptions{
		Pool: pool, Events: hub, Library: sv.libraryOpts, Logger: logging.Component(opts.Logger, "library"),
	})
	// The titles and covers of long queues (ADR 0148): the browser listener
	// hands over what a start or an append left open, a job finds it.
	sv.details = httpapi.NewQueueDetails(httpapi.QueueDetailsOptions{
		Pool: pool, Events: hub, Library: sv.libraryOpts, Logger: logging.Component(opts.Logger, "library"),
	})
	// The media pipeline of file sessions (ADR 0073): the confined decoder,
	// the snapserver manager, which checks the version and sweeps what an
	// earlier runtime left, retrying in the background until it can, and
	// the engine that feeds the sessions' FIFOs. On shutdown, after the
	// listeners, the engine stops before the manager (startMedia).
	checkTimeout := cfg.Library.CheckTimeout.Std()
	if checkTimeout <= 0 {
		checkTimeout = library.DefaultCheckTimeout
	}
	sv.media = httpapi.NewMediaBridge(httpapi.MediaBridgeOptions{
		Audio: cfg.Audio, CheckTimeout: checkTimeout, Logger: logging.Component(opts.Logger, "audio"), Metrics: sv.metrics,
	})
	sv.publicCert = publicCertificate(cfg, logging.Component(opts.Logger, "public-certificate"))
	beat := cfg.Nodes.HeartbeatInterval.Std()
	if beat <= 0 {
		beat = config.DefaultHeartbeatInterval
	}
	sv.rejoin = jobs.NewRejoiner(jobs.RejoinOptions{
		Pool: pool, RuntimeID: sv.runtimeID, Caller: sv.nodeCaller, Audio: cfg.Audio, Media: sv.media, PlaybackSessions: sv.sessions,
		Liveness: liveness, Events: hub, Interval: beat, Logger: logging.Component(opts.Logger, "playback"),
	})
	if socket := cfg.Spotify.Socket; socket != "" {
		log := logging.Component(opts.Logger, "spotify")
		sv.spotify = httpapi.NewSpotifyService(socket, log)
		sv.spotifySessions = httpapi.NewSpotifySessions(httpapi.SpotifySessionsOptions{
			Folder: filepath.Dir(socket), Media: sv.media, PauseLimit: cfg.Spotify.PauseLimit.Std(), Logger: log,
			OnEnd: func(e httpapi.SpotifySessionEnd) { sv.spotifyJob.Ended(e) },
		})
		sv.spotifyJob = httpapi.NewSpotifyJob(httpapi.SpotifyJobOptions{
			Service: sv.spotify, Sessions: sv.spotifySessions, Queries: queries, Online: liveness.Online, StartWait: sv.offline, Events: hub, Logger: log,
		})
	}
	return sv, nil
}

// ownFolders are the server's own folders, which no library root may touch: the
// speaker logs, the audio pipeline's FIFOs and decoder socket and, with the
// Spotify experiment, the folder it shares with its service.
func ownFolders(cfg *config.Config) []string {
	own := []string{cfg.SpeakerLogs.Directory, cfg.Audio.FIFODir, filepath.Dir(cfg.Audio.DecoderSocket)}
	if cfg.Spotify.Socket != "" {
		own = append(own, filepath.Dir(cfg.Spotify.Socket))
	}
	return own
}

// startMedia runs the media bridge in the background on a context of its own
// and returns the stop that closes the engine, cancels the manager and waits.
func startMedia(ctx context.Context, media *httpapi.MediaBridge, log *slog.Logger) (stop func()) {
	mediaCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	wg.Go(func() {
		supervise.Loop(mediaCtx, log, "audio manager", func(ctx context.Context) { _ = media.Run(ctx) })
	})
	return func() {
		media.Close()
		cancel()
		wg.Wait()
	}
}

// prepareLibraryStorage resolves the library data root and removes stale
// upload temp files before any upload is accepted (ADR 0063 point 7).
func prepareLibraryStorage(ctx context.Context, sv *services, opts Options) (*library.DataRoot, error) {
	libraryLog := logging.Component(opts.Logger, "library")
	dataRoot, err := libraryDataRoot(opts.Config.Library, libraryLog)
	if err != nil {
		return nil, err
	}
	if libs, err := sv.queries.ListLibraries(ctx); err != nil {
		libraryLog.LogAttrs(ctx, slog.LevelWarn, "libraries not read for the temp file sweep", slog.String("error", err.Error()))
	} else {
		sweepLibraryTemp(ctx, libs, sv.libraryOpts, libraryLog)
	}
	return dataRoot, nil
}

// buildServers binds every listener and builds the browser, Client API and
// redirect servers and the library job. Nothing serves yet.
func buildServers(ctx context.Context, pool *pgxpool.Pool, sv *services, opts Options, dataRoot *library.DataRoot) (*servingSet, error) {
	cfg := opts.Config
	listeners, err := bindListeners(cfg.Listen, cfg.Monitoring.Listen)
	if err != nil {
		return nil, err
	}
	certs, err := keys.NewBrowserCertificates(cfg, opts.Keys.Browser, nil)
	if err != nil {
		listeners.close()
		return nil, &StartError{Step: "browser certificate", Err: err}
	}
	httpLog := logging.Component(opts.Logger, "http")
	if host := certs.OriginOutsideHome(cfg); host != "" {
		httpLog.Warn("public_origin is no home address, so browsers keep warning about the certificate even on devices that trust it (ADR 0149)", slog.String("host", host))
	}
	errLog := slog.NewLogLogger(httpLog.Handler(), slog.LevelWarn)
	base := func(h http.Handler, tlsCfg *tls.Config) *http.Server {
		return newHTTPServer(ctx, h, tlsCfg, cfg.Requests, errLog)
	}
	libraryJob := httpapi.NewLibraryJob(httpapi.LibraryJobOptions{
		Pool: pool, Events: sv.hub, Library: sv.libraryOpts, Interval: cfg.Library.CheckInterval.Std(),
		Logger: logging.Component(opts.Logger, "library"),
	})
	monitor := httpapi.NewMonitor(httpapi.MonitorOptions{
		Metrics: sv.metrics, Pool: pool, Events: sv.hub, Liveness: sv.liveness, Media: sv.media,
		Store: metrics.NewStore(cfg.Monitoring.StoreURL), Logs: logstore.New(cfg.Monitoring.LogsURL), DataDir: cfg.SpeakerLogs.Directory, Logger: logging.Component(opts.Logger, "monitoring"),
	})
	clientAPI := httpapi.NewClient(httpapi.ClientOptions{
		Metrics:          sv.metrics,
		Pool:             pool,
		Keyed:            sv.keyed,
		Nodes:            cfg.Nodes,
		Liveness:         sv.liveness,
		Events:           sv.hub,
		SpeakerLogs:      sv.speakerLogs,
		RuntimeID:        sv.runtimeID,
		PlaybackSessions: sv.sessions,
		Playback:         cfg.Playback,
		Deadlines:        sv.deadlines,
		Rejoin:           func(id uuid.UUID) { sv.rejoin.Trigger(id) },
		EndRetries:       sv.endRetries,
		Media:            sv.media, // the capture upload's decoder and engine (ADR 0077 point 6)
		Logger:           logging.Component(opts.Logger, "client-api"),
	})
	servers := []*http.Server{
		base(trustpage.Wrap(certs.CA(), cfg.Origin(), httpapi.NewBrowser(httpapi.BrowserOptions{
			Monitor:            monitor,
			SpeakerLogs:        sv.speakerLogs,
			ControlFingerprint: keys.SPKIFingerprint(opts.Keys.Control.Leaf),
			DB:                 poolPinger{pool},
			Pool:               pool,
			Keyed:              sv.keyed,
			Hasher:             sv.hasher,
			Origin:             cfg.Origin(),
			PublicName:         publicOrigin(sv.publicCert),
			Auth:               cfg.Auth,
			Requests:           cfg.Requests,
			Events:             sv.hub,
			Liveness:           sv.liveness,
			NodeCaller:         sv.nodeCaller,
			RuntimeID:          sv.runtimeID,
			PlaybackSessions:   sv.sessions,
			Playback:           cfg.Playback,
			Audio:              cfg.Audio,
			Media:              sv.media,
			Deadlines:          sv.deadlines,
			DeadlineStore:      jobs.SessionDeadlines{Queries: sv.queries, RuntimeID: sv.runtimeID},
			ItemEnds:           sv.itemEnds,
			NextItems:          sv.nextItems,
			EndRetries:         sv.endRetries,
			Rejoin:             func(id uuid.UUID) { sv.rejoin.Trigger(id) },
			Library:            sv.libraryOpts,
			NewestCovers:       sv.newest,
			Music:              sv.music,
			Lyrics:             lyrics.NewFinder(lyrics.LRCLIB, logging.Component(opts.Logger, "library")),
			QueueDetails:       sv.details,
			Spotify:            sv.spotify,
			SpotifySessions:    sv.spotifySessions,
			DataRoot:           dataRoot,
			Upload:             uploadConfig(cfg.Library),
			Logger:             logging.Component(opts.Logger, "app-api"),
		})), browserTLS(certs, sv.publicCert)),
		base(clientAPI, clientAPITLS(opts.Keys.Control)),
	}
	lns := []net.Listener{listeners.https, listeners.clientAPI}
	if listeners.http != nil {
		servers, lns = append(servers, base(plainHandler(certs.CA(), cfg.Origin(), sv.publicCert.Host()), nil)), append(lns, listeners.http)
	}
	if listeners.metrics != nil {
		servers, lns = append(servers, base(monitor, nil)), append(lns, listeners.metrics)
	}
	return &servingSet{
		servers:    servers,
		lns:        lns,
		listeners:  listeners,
		clientAPI:  clientAPI,
		libraryJob: libraryJob,
	}, nil
}

// startJobs starts the reconciles and the periodic jobs on jobCtx and returns
// the wait for all of them; the caller cancels jobCtx first. Reconciles begin
// now, before any listener serves a heartbeat, and end with the jobs.
func startJobs(jobCtx context.Context, pool *pgxpool.Pool, sv *services, libraryJob *httpapi.LibraryJob, opts Options) (wait func()) {
	cfg := opts.Config
	playbackLog := logging.Component(opts.Logger, "playback")
	sessionsLog := logging.Component(opts.Logger, "sessions")
	sv.reconciler.Start(jobCtx)
	sv.rejoin.Start(jobCtx)
	var wg sync.WaitGroup
	// Each job runs under supervise.Loop: a panic is logged and the job
	// restarts instead of ending the process.
	job := func(log *slog.Logger, name string, run func(context.Context)) {
		wg.Go(func() { supervise.Loop(jobCtx, log, name, run) })
	}
	job(logging.Component(opts.Logger, "library"), "library job", libraryJob.Run)
	job(logging.Component(opts.Logger, "library"), "newest covers", sv.newest.Run)
	job(logging.Component(opts.Logger, "library"), "queue details", sv.details.Run)
	job(logging.Component(opts.Logger, "library"), "music index", sv.music.Run)
	job(logging.Component(opts.Logger, "library"), "songs heard", sv.music.RunPlays)
	job(logging.Component(opts.Logger, "liveness"), "liveness sweep", func(ctx context.Context) {
		sv.liveness.Run(ctx, nodes.SweepInterval(sv.offline))
	})
	job(playbackLog, "session deadlines", func(ctx context.Context) { sv.deadlines.Run(ctx, time.Now, playbackLog) })
	job(playbackLog, "item ends", func(ctx context.Context) { sv.itemEnds.Run(ctx, time.Now, playbackLog) })
	job(playbackLog, "next items", func(ctx context.Context) { sv.nextItems.Run(ctx, playbackLog) })
	job(playbackLog, "end retries", func(ctx context.Context) { sv.endRetries.Run(ctx, playbackLog) })
	job(playbackLog, "authority lapses", sv.lapses.Run)
	job(logging.Component(opts.Logger, "nodes"), "pending expiry", func(ctx context.Context) {
		jobs.NewPendingExpiry(jobs.PendingExpiryOptions{Pool: pool, Events: sv.hub, Expiry: cfg.Nodes.PendingExpiry.Std(), Logger: logging.Component(opts.Logger, "nodes")}).Run(ctx)
	})
	job(sessionsLog, "session cleanup", func(ctx context.Context) {
		runSessionCleanup(ctx, db.New(pool), sv.hub, cfg.Auth.SessionCleanupInterval.Std(), time.Now, sessionsLog)
	})
	if sv.publicCert != nil {
		job(logging.Component(opts.Logger, "public-certificate"), "public certificate", sv.publicCert.Run)
	}
	if sv.spotify != nil {
		// Run supervises itself and keeps trying while the service is away.
		wg.Go(func() { sv.spotify.Watcher.Run(jobCtx) })
		job(logging.Component(opts.Logger, "spotify"), "spotify job", sv.spotifyJob.Run)
	}
	return func() {
		wg.Wait()
		sv.reconciler.Wait()
		sv.rejoin.Wait()
	}
}

// startServers starts one goroutine per server and returns the channel their results
// arrive on. They end when the servers are shut down; nothing waits for them.
func startServers(set *servingSet) <-chan error {
	serveErr := make(chan error, len(set.servers))
	for i, s := range set.servers {
		go func() {
			var err error
			if s.TLSConfig != nil {
				err = s.ServeTLS(set.lns[i], "", "")
			} else {
				err = s.Serve(set.lns[i])
			}
			if !errors.Is(err, http.ErrServerClosed) {
				serveErr <- &StartError{Step: "serve", Err: err}
				return
			}
			serveErr <- nil
		}()
	}
	return serveErr
}

// reportServing logs the bound addresses and returns them.
func reportServing(log *slog.Logger, set *servingSet) Addresses {
	addrs := Addresses{HTTPS: set.listeners.https.Addr(), ClientAPI: set.listeners.clientAPI.Addr()}
	if set.listeners.http != nil {
		addrs.HTTP = set.listeners.http.Addr()
	}
	attrs := []any{slog.String("https", addrs.HTTPS.String()), slog.String("client_api", addrs.ClientAPI.String())}
	if addrs.HTTP != nil {
		attrs = append(attrs, slog.String("http_redirect", addrs.HTTP.String()))
	}
	if set.listeners.metrics != nil {
		attrs = append(attrs, slog.String("metrics", set.listeners.metrics.Addr().String()))
	}
	log.Info("serving", attrs...)
	return addrs
}

// shutdown closes the hub and the Client API's uploads, then shuts the
// servers down within ShutdownTimeout. It returns runErr, or the first
// shutdown failure when runErr is nil.
func shutdown(ctx context.Context, hub *events.Hub, set *servingSet, runErr error) error {
	// Open event streams and running capture uploads would hold the
	// graceful shutdown until its timeout; closing the hub and the Client
	// API's uploads ends them first.
	hub.Close()
	set.clientAPI.Close()
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	for _, s := range set.servers {
		if err := s.Shutdown(shutdownCtx); err != nil && runErr == nil {
			runErr = &StartError{Step: "shutdown", Err: err}
		}
	}
	return runErr
}

// StartError is a failed start or run step.
type StartError struct {
	Step string
	Err  error
}

func (e *StartError) Error() string { return e.Step + ": " + e.Err.Error() }

func (e *StartError) Unwrap() error { return e.Err }

type boundListeners struct {
	https, http, clientAPI, metrics net.Listener
}

func (b *boundListeners) close() {
	for _, ln := range []net.Listener{b.https, b.http, b.clientAPI, b.metrics} {
		if ln != nil {
			_ = ln.Close()
		}
	}
}

// bindListeners binds every listener before any serves, so the server exits when
// one cannot bind instead of running half-functional (FR-OPS-008).
func bindListeners(l config.Listen, metricsAddress string) (boundListeners, error) {
	var b boundListeners
	var err error
	if b.https, err = net.Listen("tcp", l.HTTPS); err != nil {
		b.close()
		return b, &StartError{Step: "listen listen.https " + l.HTTPS, Err: err}
	}
	if b.clientAPI, err = net.Listen("tcp", l.ClientAPI); err != nil {
		b.close()
		return b, &StartError{Step: "listen listen.client_api " + l.ClientAPI, Err: err}
	}
	if l.HTTP != "" {
		if b.http, err = net.Listen("tcp", l.HTTP); err != nil {
			b.close()
			return b, &StartError{Step: "listen listen.http " + l.HTTP, Err: err}
		}
	}
	if metricsAddress != "" {
		if b.metrics, err = net.Listen("tcp", metricsAddress); err != nil {
			b.close()
			return b, &StartError{Step: "listen monitoring.listen " + metricsAddress, Err: err}
		}
	}
	return b, nil
}

// browserTLS is TLS 1.2 or later; Go negotiates 1.3 when the browser offers
// it (ADR 0005, NFR-SEC-008). The certificate is chosen at each handshake
// (ADR 0149): the public one for the public name (ADR 0191), the server's own
// for everything else.
func browserTLS(certs *keys.BrowserCertificates, public *publiccert.Manager) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if pair := public.Certificate(hello.ServerName); pair != nil {
				return pair, nil
			}
			return certs.GetCertificate(hello)
		},
	}
}

// publicCertificate is the manager of the public name, or nil without one.
func publicCertificate(cfg *config.Config, log *slog.Logger) *publiccert.Manager {
	host, p := cfg.PublicHost(), cfg.PublicCertificate
	if host == "" {
		return nil
	}
	return publiccert.New(publiccert.Options{
		Host:        host,
		DuckDNSName: p.DuckDNSName,
		Token:       publiccert.TokenFile(p.DuckDNSTokenFile),
		Address:     p.Address,
		Directory:   p.Directory,
		Logger:      log,
	})
}

// publicOrigin is the origin of the public name, or "".
func publicOrigin(public *publiccert.Manager) string {
	if host := public.Host(); host != "" {
		return "https://" + host
	}
	return ""
}

// clientAPITLS presents the control key and requests, but does not require
// or verify, a client certificate: nodes present self-signed keys that are
// pinned by fingerprint, and a missing or foreign certificate gets the JSON
// 401 answer instead of a handshake failure (ADR 0015). TLS 1.3 only
// (client-api.yaml).
func clientAPITLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequestClientCert,
	}
}

// plainHandler is the handler of the plain-HTTP listener: the setup page of the
// home CA (ADR 0149 point 5), and a redirect for everything else.
func plainHandler(ca *x509.Certificate, origin, publicHost string) http.Handler {
	return trustpage.Wrap(ca, origin, redirectHandler(origin, publicHost))
}

// redirectHandler sends every plain-HTTP request to the same path and query
// on the configured HTTPS origin, with no body (NFR-SEC-008). The Host
// header only chooses between it and the public name (ADR 0191), so the
// redirect cannot be pointed elsewhere.
func redirectHandler(configured, publicHost string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := configured
		if host, _, _ := strings.Cut(r.Host, ":"); publicHost != "" && strings.EqualFold(host, publicHost) {
			origin = "https://" + publicHost
		}
		target := r.URL.RequestURI()
		if !strings.HasPrefix(target, "/") { // "OPTIONS *" and the like
			target = "/"
		}
		w.Header().Set("Location", origin+target)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusPermanentRedirect)
	})
}

// endOldRuntimeSessions ends the playback sessions an earlier process left
// (FR-PLAY-011, D-067) before any listener serves, so no request sees them
// live; it takes at most one node-call limit plus the database steps. Node
// failures never stop it, and a database failure is logged, never fatal:
// the sessions left keep their speakers reserved until stopped or the next
// start.
func endOldRuntimeSessions(ctx context.Context, pool *pgxpool.Pool, nc playback.NodeCaller, runtimeID pgtype.UUID, log *slog.Logger) {
	res, err := playback.EndOldRuntimeSessions(ctx, playback.CleanupOptions{Pool: pool, Nodes: nc, RuntimeID: runtimeID, Logger: log})
	if err != nil {
		log.Error("old-runtime playback sessions not all ended", slog.String("error", err.Error()))
	}
	if res.Deleted > 0 || res.Retained > 0 {
		log.Info("old-runtime playback sessions ended", slog.Int("deleted", res.Deleted), slog.Int("retained_refused", res.Retained))
	}
}

// poolPinger adapts a pgx pool to httpapi.Pinger.
type poolPinger struct{ pool *pgxpool.Pool }

func (p poolPinger) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

func runMigrations(ctx context.Context, pool *pgxpool.Pool, opts migrate.Options, log *slog.Logger) error {
	db := store.SQLDB(pool)
	defer func() { _ = db.Close() }()
	res, err := migrate.Up(ctx, db, opts)
	if err != nil {
		return &StartError{Step: "migrate", Err: err}
	}
	if len(res.Applied) > 0 {
		log.Info("migrations applied", slog.Int64("from", res.From), slog.Int64("to", res.To), slog.Any("files", res.Applied))
	} else {
		log.Info("schema up to date", slog.Int64("version", res.To))
	}
	return nil
}

// DSN builds the connection URL. It holds the password, so it is never
// logged.
func DSN(db config.Database, password string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(db.User, password),
		Host:   net.JoinHostPort(db.Host, strconv.Itoa(db.Port)),
		Path:   "/" + db.Name,
	}
	q := url.Values{}
	q.Set("sslmode", db.SSLMode)
	q.Set("connect_timeout", "5")
	q.Set("application_name", "motif-server")
	u.RawQuery = q.Encode()
	return u.String()
}

// opener opens a checked pool; store.Open in production.
type opener func(ctx context.Context, dsn string) (*pgxpool.Pool, error)

// Retry pacing of the first database connection.
const (
	retryInitial = 500 * time.Millisecond
	retryMax     = 5 * time.Second
)

func connect(ctx context.Context, db config.Database, password string, log *slog.Logger, c clock.Clock) (*pgxpool.Pool, error) {
	return connectWith(ctx, db, password, log, c, store.Open)
}

// connectWith tries to open the database until it answers or the retry
// window of database.connect_retry has passed (FR-OPS-008).
func connectWith(ctx context.Context, db config.Database, password string, log *slog.Logger, c clock.Clock, open opener) (*pgxpool.Pool, error) {
	dsn := DSN(db, password)
	deadline := c.Now().Add(db.ConnectRetry.Std())
	wait := retryInitial
	for attempt := 1; ; attempt++ {
		pool, err := open(ctx, dsn)
		if err == nil {
			log.Info("database connected", slog.Int("attempt", attempt))
			return pool, nil
		}
		if ctx.Err() != nil {
			return nil, &StartError{Step: "connect to database", Err: ctx.Err()}
		}
		remaining := deadline.Sub(c.Now())
		if remaining <= 0 {
			return nil, &StartError{Step: "connect to database", Err: fmt.Errorf("unreachable for %s (database.connect_retry): %w", db.ConnectRetry.Std(), err)}
		}
		// The error names host, port, user and database, never the password.
		log.Warn("database not reachable yet, retrying",
			slog.Int("attempt", attempt), slog.String("error", err.Error()), slog.Duration("retry_in", min(wait, remaining)))
		if err := c.Sleep(ctx, min(wait, remaining)); err != nil {
			return nil, &StartError{Step: "connect to database", Err: err}
		}
		wait = min(wait*2, retryMax)
	}
}

// newHTTPServer is the http.Server of every listener: the header, read, write
// and idle bounds (NFR-SEC-001, BUG-002). requests.read_timeout and
// requests.write_timeout cover the whole request and the whole answer; the
// routes that stream (the event stream, the uploads) lift them for
// themselves with http.ResponseController.
func newHTTPServer(ctx context.Context, h http.Handler, tlsCfg *tls.Config, req config.Requests, errLog *log.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       req.ReadTimeout.Std(),
		WriteTimeout:      req.WriteTimeout.Std(),
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          errLog,
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
}
