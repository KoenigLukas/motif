package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/logstore"
	"github.com/KoenigLukas/motif/server/internal/metrics"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/version"
)

func init() { implementApp("getMonitoring") }

// databaseSizeAge is how long the size of the database is not measured again:
// PostgreSQL looks at every file for it.
const databaseSizeAge = 5 * time.Minute

// monitoringSteps are the points of each range: 60, 96 and 84.
var monitoringSteps = map[appapi.MonitoringRange]metrics.Step{
	appapi.Hour: {Range: time.Hour, Step: time.Minute},
	appapi.Day:  {Range: 24 * time.Hour, Step: 15 * time.Minute},
	appapi.Week: {Range: 7 * 24 * time.Hour, Step: 2 * time.Hour},
}

// MonitorOptions configures a Monitor. Everything but Metrics may be missing.
type MonitorOptions struct {
	Metrics  *metrics.Metrics
	Pool     *pgxpool.Pool
	Events   *events.Hub
	Liveness *nodes.Liveness
	// Media tells whether the audio engine answers.
	Media interface{ Ready() error }
	// Store has the course of the values; nil means there is none.
	Store *metrics.Store
	// Logs has the logs of all parts; nil means there are none (ADR 0187).
	Logs *logstore.Store
	// DataDir is a folder on the disk with motif's data.
	DataDir string
	Logger  *slog.Logger
	Now     func() time.Time
}

// Monitor puts the state of the server together, for getMonitoring and for the
// store that reads GET /metrics (ServeHTTP).
type Monitor struct {
	o MonitorOptions

	mu        sync.Mutex
	size      int64
	sizeAt    time.Time
	storeDown bool
	logsDown  bool
}

// NewMonitor returns a Monitor.
func NewMonitor(o MonitorOptions) *Monitor {
	o.Logger = logging.OrDiscard(o.Logger)
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Metrics == nil {
		o.Metrics = metrics.New(o.Now)
	}
	return &Monitor{o: o}
}

// monitored is one look at the server.
type monitored struct {
	process          metrics.Process
	host             metrics.Host
	streams          int
	engineReady      bool
	databaseUp       bool
	databaseTook     time.Duration
	databaseSize     int64
	poolUsed, poolOf int32
	sessions         []db.MonitoringSessionsRow
	libraries        db.MonitoringLibrariesRow
	speakers, online int
	// isOnline has every adopted speaker.
	isOnline map[uuid.UUID]bool
}

// look reads the state. Without the database its counts are 0 and databaseUp
// is false.
func (m *Monitor) look(ctx context.Context) monitored {
	out := monitored{process: metrics.ReadProcess(), host: metrics.ReadHost(m.o.DataDir), engineReady: m.o.Media != nil && m.o.Media.Ready() == nil}
	if m.o.Events != nil {
		out.streams = m.o.Events.Streams()
	}
	if m.o.Pool == nil {
		return out
	}
	stat := m.o.Pool.Stat()
	out.poolUsed, out.poolOf = stat.AcquiredConns(), stat.MaxConns()
	ctx, cancel := context.WithTimeout(ctx, ReadinessTimeout)
	defer cancel()
	began := time.Now()
	if m.o.Pool.Ping(ctx) != nil {
		return out
	}
	out.databaseTook = time.Since(began)
	q := db.New(m.o.Pool)
	var ids []pgtype.UUID
	var errs [4]error
	out.sessions, errs[0] = q.MonitoringSessions(ctx)
	out.libraries, errs[1] = q.MonitoringLibraries(ctx)
	ids, errs[2] = q.MonitoringSpeakerIDs(ctx)
	out.databaseSize, errs[3] = m.databaseSize(ctx, q)
	if err := errors.Join(errs[:]...); err != nil {
		m.o.Logger.LogAttrs(ctx, slog.LevelWarn, "monitoring counts not read", slog.String("error", err.Error()))
		return out
	}
	out.databaseUp = true
	out.speakers = len(ids)
	out.isOnline = make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		id := store.UUIDOf(id)
		out.isOnline[id] = m.o.Liveness != nil && m.o.Liveness.Online(id)
		if out.isOnline[id] {
			out.online++
		}
	}
	return out
}

func (m *Monitor) databaseSize(ctx context.Context, q *db.Queries) (int64, error) {
	now := m.o.Now()
	m.mu.Lock()
	size, at := m.size, m.sizeAt
	m.mu.Unlock()
	if !at.IsZero() && now.Sub(at) < databaseSizeAge {
		return size, nil
	}
	size, err := q.DatabaseSize(ctx)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	m.size, m.sizeAt = size, now
	m.mu.Unlock()
	return size, nil
}

func flagValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// ServeHTTP answers GET /metrics in the Prometheus text format. It has no
// sign-in, so only the listener of monitoring.listen serves it.
func (m *Monitor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s := m.look(r.Context())
	// The store reads often, so a page that is opened finds a read before its own.
	m.o.Metrics.CPUPercent(s.process)
	m.o.Metrics.HostCPUPercent(s.host)
	var t metrics.Text
	s.process.Write(&t)
	s.host.Write(&t)
	m.o.Metrics.WriteCounters(&t)
	t.Single("motif_event_streams", "gauge", "Open live-update streams.", float64(s.streams))
	t.Single("motif_audio_engine_ready", "gauge", "1 while files can be played.", flagValue(s.engineReady))
	t.Single("motif_database_up", "gauge", "1 while the database answers.", flagValue(s.databaseUp))
	t.Single("motif_database_connections_in_use", "gauge", "Database connections in use.", float64(s.poolUsed))
	t.Single("motif_database_connections_max", "gauge", "Most database connections.", float64(s.poolOf))
	if s.databaseUp { // else a gap, not a zero
		t.Single("motif_database_ping_seconds", "gauge", "Time of a database ping.", s.databaseTook.Seconds())
		t.Single("motif_database_size_bytes", "gauge", "Size of the database.", float64(s.databaseSize))
		playing := int32(0)
		t.Family("motif_playback_sessions", "gauge", "Live playback sessions.")
		for _, source := range appapi.RuleSourceKindEnum {
			n := int32(0)
			for _, x := range s.sessions {
				if x.Source == source {
					n, playing = x.Sessions, playing+x.Playing
				}
			}
			t.Sample("motif_playback_sessions", float64(n), "source", source)
		}
		t.Single("motif_playback_playing", "gauge", "Playback sessions that make sound.", float64(playing))
		t.Single("motif_speakers", "gauge", "Adopted speakers.", float64(s.speakers))
		t.Single("motif_speakers_online", "gauge", "Adopted speakers that are online.", float64(s.online))
		t.Family("motif_speaker_online", "gauge", "1 while the speaker is online.")
		for id, online := range s.isOnline {
			t.Sample("motif_speaker_online", flagValue(online), "speaker", id.String())
		}
		t.Single("motif_libraries", "gauge", "Enabled libraries.", float64(s.libraries.Total))
		t.Single("motif_libraries_unavailable", "gauge", "Enabled libraries that could not be read.", float64(s.libraries.Unavailable))
	}
	w.Header().Set("Content-Type", metrics.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(t.Bytes())
}

// state answers getMonitoring.
func (m *Monitor) state(ctx context.Context, rng appapi.MonitoringRange) appapi.Monitoring {
	s := m.look(ctx)
	out := appapi.Monitoring{At: m.o.Now().UTC(), Range: rng, Series: []appapi.MonitoringSeries{}}
	out.Server.Version = version.Version
	out.Server.StartedAt = m.o.Metrics.Started().UTC()
	out.Server.MemoryBytes = s.process.ResidentBytes
	out.Server.OpenPages = s.streams
	if v, ok := m.o.Metrics.CPUPercent(s.process); ok {
		out.Server.CpuPercent = rounded(v)
	}
	recent := m.o.Metrics.RecentRequests()
	out.Requests.Count, out.Requests.Failed = recent.Count, recent.Failed
	if recent.Count > 0 {
		out.Requests.MedianMs, out.Requests.P95Ms = milliseconds(recent.Median), milliseconds(recent.P95)
	}
	out.Database.Reachable = s.databaseUp
	out.Database.ConnectionsInUse, out.Database.ConnectionsMax = int(s.poolUsed), int(s.poolOf)
	if s.databaseUp {
		out.Database.AnswerMs, out.Database.SizeBytes = milliseconds(s.databaseTook), &s.databaseSize
	}
	out.Playback.EngineReady = s.engineReady
	out.Playback.SongsStarted, out.Playback.SongsFailed = m.o.Metrics.Songs()
	out.Playback.BySource = make([]struct {
		Sessions int                                     `json:"sessions"`
		Source   appapi.MonitoringPlaybackBySourceSource `json:"source"`
	}, len(s.sessions))
	for i, x := range s.sessions {
		out.Playback.Sessions += int(x.Sessions)
		out.Playback.Playing += int(x.Playing)
		out.Playback.BySource[i].Source = appapi.MonitoringPlaybackBySourceSource(x.Source)
		out.Playback.BySource[i].Sessions = int(x.Sessions)
	}
	out.Speakers.Total, out.Speakers.Online = s.speakers, s.online
	out.Libraries.Total, out.Libraries.Unavailable = int(s.libraries.Total), int(s.libraries.Unavailable)
	m.hostState(s.host, &out)
	if m.o.Logs != nil {
		ready := m.logsAnswer(ctx, m.o.Logs.Ready(ctx))
		out.Logs = &ready
	}
	if series, speakers := m.history(ctx, rng); series != nil {
		out.History, out.Series = true, series
		if s.databaseUp {
			course := speakerCourses(s.isOnline, speakers, len(series[0].Values))
			out.Speakers.Course = &course
		}
		now := map[string]float64{"memoryBytes": float64(s.process.ResidentBytes)}
		if s.databaseUp {
			now["playing"], now["speakersOnline"] = float64(out.Playback.Playing), float64(s.online)
		}
		endNow(series, now)
	}
	return out
}

// hostState fills in what is known of the machine.
func (m *Monitor) hostState(h metrics.Host, out *appapi.Monitoring) {
	out.Host.Cores = &h.Cores
	if v, ok := m.o.Metrics.HostCPUPercent(h); ok {
		out.Host.CpuPercent = rounded(v)
	}
	if h.MemoryTotal > 0 {
		out.Host.MemoryUsedBytes, out.Host.MemoryTotalBytes = &h.MemoryUsed, &h.MemoryTotal
	}
	if h.DiskTotal > 0 {
		out.Host.DiskUsedBytes, out.Host.DiskTotalBytes = &h.DiskUsed, &h.DiskTotal
	}
	if h.Temperature > 0 {
		out.Host.TemperatureCelsius = rounded(h.Temperature)
	}
	if !h.Started.IsZero() {
		at := h.Started.UTC()
		out.Host.StartedAt = &at
	}
}

// speakerCourses gives each adopted speaker its course of n steps, which ends
// with its state now.
func speakerCourses(isOnline map[uuid.UUID]bool, read map[string][]float64, n int) []appapi.SpeakerCourse {
	out := make([]appapi.SpeakerCourse, 0, len(isOnline))
	for id, online := range isOnline {
		c := appapi.SpeakerCourse{SpeakerId: id, Values: make([]*float32, n)}
		for i, v := range read[id.String()] {
			if i < n && !math.IsNaN(v) {
				c.Values[i] = rounded(v)
			}
		}
		c.Values[n-1] = rounded(flagValue(online))
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b appapi.SpeakerCourse) int { return bytes.Compare(a.SpeakerId[:], b.SpeakerId[:]) })
	return out
}

// endNow puts the current values at the end of their series: the last point of
// the store is up to a step old, and a chart must not contradict the numbers
// above it.
func endNow(series []appapi.MonitoringSeries, now map[string]float64) {
	for _, x := range series {
		if v, ok := now[string(x.Name)]; ok && len(x.Values) > 0 {
			x.Values[len(x.Values)-1] = rounded(v)
		}
	}
}

// logsAnswer tells whether the log store answered, and logs a change once.
func (m *Monitor) logsAnswer(ctx context.Context, err error) bool {
	if err != nil && ctx.Err() != nil {
		return false // the client left
	}
	m.mu.Lock()
	changed := m.logsDown != (err != nil)
	m.logsDown = err != nil
	m.mu.Unlock()
	switch {
	case changed && err != nil:
		m.o.Logger.LogAttrs(ctx, slog.LevelWarn, "the log store does not answer; the page shows no logs", slog.String("error", err.Error()))
	case changed:
		m.o.Logger.LogAttrs(ctx, slog.LevelInfo, "the log store answers again")
	}
	return err == nil
}

// history reads the course of the range; nil without a store and while it does
// not answer, which is logged once.
func (m *Monitor) history(ctx context.Context, rng appapi.MonitoringRange) ([]appapi.MonitoringSeries, map[string][]float64) {
	if m.o.Store == nil {
		return nil, nil
	}
	read, speakers, err := m.o.Store.History(ctx, m.o.Now(), monitoringSteps[rng])
	if err != nil && ctx.Err() != nil {
		return nil, nil // the client left
	}
	m.mu.Lock()
	changed := m.storeDown != (err != nil)
	m.storeDown = err != nil
	m.mu.Unlock()
	if err != nil {
		if changed {
			m.o.Logger.LogAttrs(ctx, slog.LevelWarn, "the monitoring store does not answer; the page shows no charts", slog.String("error", err.Error()))
		}
		return nil, nil
	}
	if changed {
		m.o.Logger.LogAttrs(ctx, slog.LevelInfo, "the monitoring store answers again")
	}
	out := make([]appapi.MonitoringSeries, len(read))
	for i, r := range read {
		out[i] = appapi.MonitoringSeries{
			Name: appapi.MonitoringSeriesName(r.Name), From: r.From.UTC(), StepSeconds: int(r.Step.Seconds()), Values: make([]*float32, len(r.Values)),
		}
		for j, v := range r.Values {
			if !math.IsNaN(v) {
				out[i].Values[j] = rounded(v)
			}
		}
	}
	return out, speakers
}

func milliseconds(d time.Duration) *float32 { return rounded(float64(d) / float64(time.Millisecond)) }

// rounded keeps two decimals: nobody reads more, and the answer stays small.
func rounded(v float64) *float32 {
	f := float32(math.Round(v*100) / 100)
	return &f
}

func (e apiError) VisitGetMonitoringResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitGetMonitoringResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// GetMonitoring answers how the server is doing (getMonitoring).
func (s *appServer) GetMonitoring(ctx context.Context, req appapi.GetMonitoringRequestObject) (appapi.GetMonitoringResponseObject, error) {
	rng := appapi.Hour
	if req.Params.Range != nil {
		rng = *req.Params.Range
	}
	if !rng.Valid() {
		return apiError{code: errcode.InvalidRequest, msg: "range must be hour, day or week."}, nil
	}
	return jsonOK{body: s.monitor.state(ctx, rng)}, nil
}
