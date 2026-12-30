package audio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// RequiredVersion is the only snapserver version the server works with
// (CON-AUDIO-001).
const RequiredVersion = "0.31.0"

// LobbyStream is the always-silent stream of the audio container. Every client
// that is not admitted to a session, or whose session is held, plays it.
const LobbyStream = "lobby"

const (
	// admitWindow is how long after a member began to wait for its admission
	// the reconcile looks for its media client every AdmitPoll (ADR 0175).
	admitWindow = 10 * time.Second
	// joinSpread is how long after its first member a new session waits for
	// the others before its first song starts, joinWait how long at all.
	joinSpread = 500 * time.Millisecond
	joinWait   = 3 * time.Second
)

// errLogEvery bounds how often a failing reconcile is logged at error level.
const errLogEvery = time.Minute

var errNotStarted = errors.New("audio engine not checked yet")

// ErrNotReady wraps the Ready reason with which AddSession refuses a session
// while the engine is not ready (CON-AUDIO-001).
var ErrNotReady = errors.New("audio engine not ready")

// ErrUnknownSession is AddMembers' answer for a session that is not
// registered: never added, or released since.
var ErrUnknownSession = errors.New("audio: unknown session")

// Member is one output speaker of a session: the media client ID the server
// issued at admission (ADR 0071) and the volume to apply before audio
// (NFR-AUDIO-005).
type Member struct {
	MediaClientID string
	VolumePercent int
	Muted         bool
}

type member struct {
	Member
	admitted bool
	waiting  time.Time // since when it is not admitted
	group    string    // snapserver group of the client when last seen
}

// leave marks the member as not admitted; it waits again from now on.
func (mb *member) leave(now time.Time) {
	if mb.admitted {
		mb.waiting = now
	}
	mb.admitted = false
}

type session struct {
	stream string
	// holds are the session's outstanding holds by ID (Hold, Resume): its
	// clients stay in lobby while any remains.
	holds   map[HoldID]struct{}
	members map[string]*member // by speaker ID
	// joined is closed once the members of the start are admitted, or were
	// waited for long enough (Joined); added and first are when the session
	// and its first member came, first zero before that.
	joined       chan struct{}
	added, first time.Time
}

// HoldID names one hold of a session's clients (Hold); Resume releases only
// that one. The zero HoldID is no hold.
type HoldID uint64

// Manager keeps snapserver's streams and clients in step with the server's
// playback sessions (ADR 0073 point 7): the start sweep, admission of media
// clients, hold and resume around controls, release, and recovery after a
// snapserver restart. It is safe for concurrent use.
type Manager struct {
	// FastPoll is the reconcile interval while any session is registered;
	// SlowPoll when none is and between start attempts.
	FastPoll time.Duration
	SlowPoll time.Duration
	// AdmitPoll is the interval while a member waits for its media client
	// to connect, for admitWindow at most: the wait for the next poll is
	// silence for the listener (ADR 0175).
	AdmitPoll time.Duration

	client *Client
	cfg    config.Audio
	log    *slog.Logger
	now    func() time.Time

	// op serializes every sequence of snapserver calls; mu guards the state.
	op       sync.Mutex
	mu       sync.Mutex
	readyErr error
	sessions map[string]*session
	// tests are the media client IDs of running media path tests (BeginTest).
	tests    map[string]struct{}
	lastHold HoldID
	wake     chan struct{}

	lastErrLog time.Time
	failing    bool
	// started: the start sweep succeeded once (guarded by mu). A Start run
	// again after a panic (supervise.Loop) only reconciles, so it never
	// sweeps away the live sessions' streams and clients.
	started bool
}

// NewManager builds a Manager. Start must run before sessions are added.
func NewManager(client *Client, cfg config.Audio, log *slog.Logger, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{
		FastPoll:  500 * time.Millisecond,
		SlowPoll:  5 * time.Second,
		AdmitPoll: 50 * time.Millisecond,
		client:    client,
		cfg:       cfg,
		log:       log,
		now:       now,
		readyErr:  errNotStarted,
		sessions:  map[string]*session{},
		tests:     map[string]struct{}{},
		wake:      make(chan struct{}, 1),
	}
}

// Ready returns nil once the snapserver version matched and the start sweep
// ran, and as long as each later reconcile's status answers with that version;
// otherwise the reason starts are refused (CON-AUDIO-001): before the start,
// while snapserver does not answer, and after a restart until the version
// check passes again (setReady).
func (m *Manager) Ready() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyErr
}

// FIFOPath is the pipe source of a session in the shared FIFO directory.
func (m *Manager) FIFOPath(sessionID string) string {
	return filepath.Join(m.cfg.FIFODir, StreamName(sessionID))
}

// Start checks the snapserver version and sweeps what an earlier runtime left
// behind, retrying until both succeed, then reconciles until ctx ends. It
// blocks; run it in its own goroutine. It returns nil when ctx ends. Run
// again after a panic, it skips the sweep and only reconciles.
func (m *Manager) Start(ctx context.Context) error {
	if !m.isStarted() {
		if !m.startUp(ctx) {
			return nil
		}
		m.log.Info("audio engine ready", "version", RequiredVersion)
	}
	for {
		m.reconcile(ctx)
		if !m.sleep(ctx, m.interval()) {
			return nil
		}
	}
}

func (m *Manager) isStarted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.started
}

// startUp runs startup until it succeeds (true) or ctx ends (false).
func (m *Manager) startUp(ctx context.Context) bool {
	for {
		err := m.startup(ctx)
		if err == nil {
			break
		}
		m.mu.Lock()
		m.readyErr = err
		m.mu.Unlock()
		m.log.Error("audio engine not ready", "error", err.Error())
		if !m.sleep(ctx, m.SlowPoll) {
			return false
		}
	}
	return true
}

// sleep waits d, a wake-up or the end of ctx; it reports whether ctx is still live.
func (m *Manager) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-m.wake:
	}
	return ctx.Err() == nil
}

func (m *Manager) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// interval is AdmitPoll while a member waits for its admission (admitWindow
// at most), FastPoll while any session is registered, SlowPoll when idle.
// A session member that reconnects, or whose volume changed, plays on its
// group's stream until the next poll sees it: one FastPoll bounds that window
// (NFR-AUDIO-005); snapserver's notifications stay off (ADR 0069 point 4).
func (m *Manager) interval() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) == 0 {
		return m.SlowPoll
	}
	now := m.now()
	for _, s := range m.sessions {
		for _, mb := range s.members {
			if !mb.admitted && now.Sub(mb.waiting) < admitWindow {
				return min(m.AdmitPoll, m.FastPoll)
			}
		}
	}
	return m.FastPoll
}

// startup is the version check and the start sweep: no session survives a
// restart of the server (ADR 0071), so nothing of snapserver's state is kept.
func (m *Manager) startup(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	st, err := m.client.Status(ctx)
	if err != nil {
		return unreachable(err)
	}
	if err := checkVersion(st); err != nil {
		return err
	}
	for _, g := range st.Groups {
		if g.StreamID != LobbyStream {
			if err := m.client.SetGroupStream(ctx, g.ID, LobbyStream); err != nil {
				return fmt.Errorf("start sweep: %w", err)
			}
		}
	}
	for _, g := range st.Groups {
		for _, c := range g.Clients {
			if err := m.deleteClient(ctx, c.ID); err != nil {
				return fmt.Errorf("start sweep: %w", err)
			}
		}
	}
	for _, s := range st.Streams {
		if s.ID != LobbyStream {
			if err := m.client.RemoveStream(ctx, s.ID); err != nil {
				return fmt.Errorf("start sweep: %w", err)
			}
		}
	}
	entries, err := os.ReadDir(m.cfg.FIFODir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("start sweep: %w", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), StreamName("")) {
			if err := os.Remove(filepath.Join(m.cfg.FIFODir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("start sweep: %w", err)
			}
		}
	}
	m.mu.Lock()
	m.readyErr = nil
	m.started = true
	m.mu.Unlock()
	return nil
}

// unreachable is the not-ready reason of a snapserver whose control
// endpoint did not answer.
func unreachable(err error) error { return fmt.Errorf("snapserver unreachable: %w", err) }

// checkVersion is the version check of CON-AUDIO-001 on a status answer.
func checkVersion(st *ServerStatus) error {
	if v := st.Server.Snapserver.Version; v != RequiredVersion {
		return fmt.Errorf("snapserver version %q, need %s", v, RequiredVersion)
	}
	return nil
}

// setReady records the readiness a reconcile saw after the start (FEAT-052):
// a status call that failed (the control connection is lost) or a status of
// another snapserver version makes the engine not ready, and it stays so
// until a later status answers with the required version, which is checked
// again on every status after a reconnect, also when the restart was quicker
// than one poll. A change is logged once.
func (m *Manager) setReady(err error) {
	m.mu.Lock()
	was := m.readyErr
	m.readyErr = err
	m.mu.Unlock()
	switch {
	case err != nil && was == nil:
		m.log.Error("audio engine not ready", "error", err.Error())
	case err == nil && was != nil:
		m.log.Info("audio engine ready again", "version", RequiredVersion)
	}
}

// deleteClient forgets a client; a client snapserver no longer knows is not an error.
func (m *Manager) deleteClient(ctx context.Context, id string) error {
	err := m.client.DeleteClient(ctx, id)
	var re *RPCError
	if errors.As(err, &re) {
		m.log.Debug("snapserver delete client", "client", id, "error", err.Error())
		return nil
	}
	return err
}

// AddSession registers a session's members and adds its pipe stream. Each
// member is admitted on a later reconcile once its media client is connected:
// first its volume, then its group's stream (NFR-AUDIO-005). Adding a session
// again adds new members and updates the volume of known ones. On an error the
// session stays registered and the reconcile loop retries; RemoveSession gives up.
// It is the call of a session's start: members of a live session are added
// with AddMembers, which cannot bring back a released session.
//
// It refuses with the Ready reason when the engine is not ready. Readiness is
// read after the operation lock is taken, so a reconcile that found another
// snapserver version (setReady, which runs under that lock) cannot let a
// start that checked readiness before it slip through.
func (m *Manager) AddSession(ctx context.Context, sessionID string, members map[string]Member) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	if err := m.readyErr; err != nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %w", ErrNotReady, err)
	}
	s, ok := m.sessions[sessionID]
	if !ok {
		s = &session{stream: StreamName(sessionID), holds: map[HoldID]struct{}{}, members: map[string]*member{},
			joined: make(chan struct{}), added: m.now()}
		m.sessions[sessionID] = s
	}
	s.put(members, m.now())
	m.mu.Unlock()
	defer m.poke()
	return m.addStream(ctx, sessionID)
}

// AddMembers adds members to a registered session whose stream goes on
// (FR-PLAY-013). It makes no snapserver call and does not disturb the other
// members: the reconcile it wakes admits each new member once its media client
// is connected, volume first, to the session's stream, or to lobby while any
// hold remains (the last Resume then moves it). It works while the engine is
// not ready. A session released meanwhile is ErrUnknownSession and stays
// released. Pass only the new members: a known one with another volume is
// taken out and admitted again, and one with another media client ID replaces
// the old client, which the reconcile then moves to lobby.
func (m *Manager) AddMembers(sessionID string, members map[string]Member) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownSession, sessionID)
	}
	s.put(members, m.now())
	m.poke()
	return nil
}

// put registers members; one known under the same media client ID keeps its
// admission. m.mu is held.
func (s *session) put(members map[string]Member, now time.Time) {
	for speakerID, mb := range members {
		if cur, ok := s.members[speakerID]; ok && cur.MediaClientID == mb.MediaClientID {
			cur.Member = mb
			continue
		}
		s.members[speakerID] = &member{Member: mb, waiting: now}
	}
}

// RemoveMembers takes speakers out of a session whose stream goes on
// (FR-PLAY-013): they are forgotten first, then their clients go to lobby and
// their records are deleted, so a speaker is silent even if its node does not
// answer. The other members, the stream, the FIFO and the holds stay. An
// unknown session or speaker is not an error. When snapserver fails, the error
// is returned and the reconcile loop takes the clients off the stream later,
// since their IDs are no longer wanted.
//
// clients names the media client of each speaker to remove, by speaker ID: a
// speaker that joined again meanwhile has another one and stays, so a late
// removal never takes out the new membership.
func (m *Manager) RemoveMembers(ctx context.Context, sessionID string, clients map[string]string) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	var ids []string
	if s, ok := m.sessions[sessionID]; ok {
		for _, speakerID := range slices.Sorted(maps.Keys(clients)) {
			if mb, ok := s.members[speakerID]; ok && mb.MediaClientID == clients[speakerID] {
				ids = append(ids, mb.MediaClientID)
				delete(s.members, speakerID)
			}
		}
	}
	m.mu.Unlock()
	err := errors.Join(m.releaseClients(ctx, ids)...)
	if err != nil {
		m.poke()
	}
	return err
}

// releaseClients moves the groups of the clients ids to lobby and deletes
// their records. A client whose group could not be moved keeps its record: a
// deleted one is no longer listed, so the reconcile could not move it later.
func (m *Manager) releaseClients(ctx context.Context, ids []string) []error {
	if len(ids) == 0 {
		return nil
	}
	st, err := m.client.Status(ctx)
	if err != nil {
		return []error{err}
	}
	var errs []error
	stuck := map[string]bool{}
	for _, g := range st.Groups {
		if g.StreamID == LobbyStream || !slices.ContainsFunc(g.Clients, func(c SnapClient) bool { return slices.Contains(ids, c.ID) }) {
			continue
		}
		if err := m.client.SetGroupStream(ctx, g.ID, LobbyStream); err != nil {
			errs = append(errs, err)
			for _, c := range g.Clients {
				stuck[c.ID] = true
			}
		}
	}
	for _, id := range ids {
		if !stuck[id] {
			errs = append(errs, m.deleteClient(ctx, id))
		}
	}
	return errs
}

// addStream adds the session's stream; one that already exists is not an error.
func (m *Manager) addStream(ctx context.Context, sessionID string) error {
	_, err := m.client.AddStream(ctx, PipeStreamURI(m.cfg.FIFODir, sessionID))
	if err == nil {
		return nil
	}
	// snapserver 0.31.0 refuses an existing name with -32603 and the data
	// `Stream with name "<name>" already exists`.
	var re *RPCError
	if errors.As(err, &re) && strings.Contains(re.Data, "already exists") {
		return nil
	}
	// Any other failure, also one with no answer (the request may have been
	// executed all the same): the stream counts as added when the status lists it.
	st, serr := m.client.Status(ctx)
	if serr == nil && slices.ContainsFunc(st.Streams, func(s Stream) bool { return s.ID == StreamName(sessionID) }) {
		return nil
	}
	return err
}

// Admitted reports whether a member's media client is admitted: its volume was
// set and its group was moved to the session (or to lobby while held).
func (m *Manager) Admitted(sessionID, speakerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[sessionID]; ok {
		if mb, ok := s.members[speakerID]; ok {
			return mb.admitted
		}
	}
	return false
}

// Joined returns the channel that is closed once a new session's members are
// admitted, so that its first song can start and everyone hears its beginning
// (ADR 0175). It is closed too when only some of them came within joinSpread of
// the first, or none within joinWait; it stays closed for the rest of the
// session. nil: no such session.
func (m *Manager) Joined(sessionID string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[sessionID]; ok {
		return s.joined
	}
	return nil
}

// join closes the joined channel of the sessions that need not wait any more.
func (m *Manager) join() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for _, s := range m.sessions {
		select {
		case <-s.joined:
			continue
		default:
		}
		in := 0
		for _, mb := range s.members {
			if mb.admitted {
				in++
			}
		}
		if in > 0 && s.first.IsZero() {
			s.first = now
		}
		if in == len(s.members) || (!s.first.IsZero() && now.Sub(s.first) >= joinSpread) || now.Sub(s.added) >= joinWait {
			close(s.joined)
		}
	}
}

// SetVolume remembers a member's volume and applies it to snapserver when the
// member is admitted; otherwise admission applies it.
func (m *Manager) SetVolume(ctx context.Context, sessionID, speakerID string, percent int, muted bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	var mb *member
	if ok {
		mb = s.members[speakerID]
	}
	if mb == nil {
		m.mu.Unlock()
		return fmt.Errorf("audio: no member %s in session %s", speakerID, sessionID)
	}
	mb.VolumePercent, mb.Muted = percent, muted
	admitted, id := mb.admitted, mb.MediaClientID
	m.mu.Unlock()
	if !admitted {
		return nil
	}
	return m.client.SetClientVolume(ctx, id, percent, muted)
}

// Hold moves the session's admitted clients to lobby, before a control changes
// the source (ADR 0073 point 6), and returns the hold's ID. A client that
// reconnects while any hold remains goes to lobby. Holds are owned: each
// control (and a pause, until its resume) has its own, and Resume releases
// only the one it names, so a control that ends does not move back clients
// another control or a pause still holds. The hold counts from here, also
// when a snapserver call fails (the reconcile corrects it); an unknown
// session is an error and gives no hold.
func (m *Manager) Hold(ctx context.Context, sessionID string) (HoldID, error) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return 0, fmt.Errorf("audio: no session %s", sessionID)
	}
	m.lastHold++
	id := m.lastHold
	s.holds[id] = struct{}{}
	target := s.target()
	groups, _ := s.admittedGroups()
	m.mu.Unlock()
	var errs []error
	// Moving to lobby is always safe; it takes no status call. A session
	// already held is moved again: that corrects a failed earlier move.
	for _, g := range groups {
		// A failure is corrected by the next reconcile, which knows the target.
		errs = append(errs, m.client.SetGroupStream(ctx, g, target))
	}
	if err := errors.Join(errs...); err != nil {
		m.poke()
		return id, err
	}
	return id, nil
}

// Resume releases the hold id. When no other hold of the session remains, it
// moves the session's admitted clients back to its stream: each whose group
// holds only that client, connected and at its remembered volume. Any other
// stays in lobby, and the reconcile Resume wakes admits it. Releasing a hold
// that is not held (already released, the zero HoldID, or one of a session
// released meanwhile by RemoveSession) changes nothing and is not an error.
func (m *Manager) Resume(ctx context.Context, sessionID string, id HoldID) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	if _, held := s.holds[id]; !held {
		m.mu.Unlock()
		return nil
	}
	delete(s.holds, id)
	if len(s.holds) > 0 {
		m.mu.Unlock()
		return nil
	}
	target := s.target()
	_, vols := s.admittedGroups()
	m.mu.Unlock()
	if len(vols) == 0 {
		return nil
	}
	if err := m.resume(ctx, target, vols); err != nil {
		m.poke()
		return err
	}
	return nil
}

// Held reports whether any hold of the session remains.
func (m *Manager) Held(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	return ok && len(s.holds) > 0
}

// admittedGroups are the groups of the session's admitted members and their
// volumes by media client ID; m.mu is held.
func (s *session) admittedGroups() (groups []string, vols map[string]Volume) {
	vols = map[string]Volume{}
	for _, mb := range s.sortedMembers() {
		if mb.admitted && mb.group != "" {
			groups = append(groups, mb.group)
			vols[mb.MediaClientID] = Volume{Percent: mb.VolumePercent, Muted: mb.Muted}
		}
	}
	return groups, vols
}

// resume moves back to the session's stream only the groups that hold exactly
// one connected admitted member at its volume. Any other group of a member
// stays in lobby until the reconcile it wakes isolates the member and sets its
// volume (NFR-AUDIO-005).
func (m *Manager) resume(ctx context.Context, target string, vols map[string]Volume) error {
	st, err := m.client.Status(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range st.Groups {
		if g.StreamID == target || !slices.ContainsFunc(g.Clients, func(c SnapClient) bool { _, ok := vols[c.ID]; return ok }) {
			continue
		}
		c := g.Clients[0]
		if len(g.Clients) != 1 || !c.Connected || c.Config.Volume != vols[c.ID] {
			m.poke()
			continue
		}
		errs = append(errs, m.client.SetGroupStream(ctx, g.ID, target))
	}
	return errors.Join(errs...)
}

// RemoveSession releases a session (FR-PLAY-002): its clients go to lobby,
// their records are deleted, the stream is removed, then the FIFO file. The
// session is forgotten even when snapserver fails; the reconcile loop then
// removes what is left. Removing an unknown session is not an error.
func (m *Manager) RemoveSession(ctx context.Context, sessionID string) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	s := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	var ids []string
	if s != nil {
		for _, mb := range s.sortedMembers() {
			ids = append(ids, mb.MediaClientID)
		}
	}
	m.mu.Unlock()

	if s == nil {
		// Never registered (a session that ended while still starting, or a
		// second release): AddSession registers before it adds the stream, and
		// the start sweep removes what an earlier process left, so no stream
		// or client exists. Only a FIFO the feed created can be left.
		m.log.Debug("audio: release of an unregistered session", "session_id", sessionID)
		if err := os.Remove(m.FIFOPath(sessionID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	errs := m.releaseClients(ctx, ids)
	errs = append(errs, m.client.RemoveStream(ctx, StreamName(sessionID)))
	if err := os.Remove(m.FIFOPath(sessionID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (s *session) target() string {
	if len(s.holds) > 0 {
		return LobbyStream
	}
	return s.stream
}

func (s *session) sortedMembers() []*member {
	keys := slices.Sorted(maps.Keys(s.members))
	out := make([]*member, 0, len(keys))
	for _, k := range keys {
		out = append(out, s.members[k])
	}
	return out
}

// reconcile brings snapserver in step with the registered sessions once.
func (m *Manager) reconcile(ctx context.Context) {
	m.op.Lock()
	defer m.op.Unlock()
	defer m.join()
	if err := m.reconcileOnce(ctx); err != nil {
		now := m.now()
		if !m.failing || now.Sub(m.lastErrLog) >= errLogEvery {
			m.log.Error("audio engine reconcile failed", "error", err.Error())
			m.lastErrLog = now
		}
		m.failing = true
		return
	}
	if m.failing {
		m.log.Info("audio engine reconcile recovered")
		m.failing = false
	}
}

type wanted struct {
	mb     *member
	target string
}

func (m *Manager) reconcileOnce(ctx context.Context) error {
	// The test clients before and after the status: one whose test ended or
	// began meanwhile is left alone too.
	tests := map[string]bool{}
	m.addTests(tests)
	st, err := m.client.Status(ctx)
	m.addTests(tests)
	if err != nil {
		err = unreachable(err)
		m.setReady(err)
		return err
	}
	// The version is checked again on every status (CON-AUDIO-001): a
	// snapserver restarted as another release is never reconciled, and the
	// registered sessions wait until the required one answers again.
	if err := checkVersion(st); err != nil {
		m.setReady(err)
		return err
	}
	m.setReady(nil)
	have := map[string]bool{}
	for _, s := range st.Streams {
		have[s.ID] = true
	}

	want, streams := m.wanted(have)

	var errs []error
	for stream, id := range streams {
		if !have[stream] {
			m.log.Warn("audio engine stream missing, adding it again", "stream", stream)
			if err := m.addStream(ctx, id); err != nil {
				errs = append(errs, err)
			}
		}
	}

	seen := map[string]bool{}
	for _, g := range st.Groups {
		for _, c := range g.Clients {
			seen[c.ID] = true
		}
		if len(g.Clients) > 1 {
			var err error
			if g, err = m.isolate(ctx, g, want); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		for _, c := range g.Clients {
			w, ok := want[c.ID]
			switch {
			case tests[c.ID]:
				// A media path test's client: its test deletes it. Like any
				// client not admitted it hears no session.
				if g.StreamID != LobbyStream {
					errs = append(errs, m.parkGroup(ctx, &g))
				}
			case ok && c.Connected:
				errs = append(errs, m.admit(ctx, w, &g, c))
			case ok:
				// Disconnected member: park it, so a reconnect seen by a poll
				// starts silent and is admitted again, volume first.
				m.setAdmitted(w.mb, false, "")
				if g.StreamID != LobbyStream {
					errs = append(errs, m.parkGroup(ctx, &g))
				}
			case c.Connected:
				// Unknown client: it never hears a session it was not admitted to.
				if g.StreamID != LobbyStream {
					m.log.Warn("audio engine moving unknown client to lobby", "client", c.ID)
					errs = append(errs, m.parkGroup(ctx, &g))
				}
			default:
				// It leaves a session's stream before its record goes: a
				// connected client can look disconnected to one poll, and a
				// deleted one is no longer listed.
				if g.StreamID != LobbyStream {
					if err := m.parkGroup(ctx, &g); err != nil {
						errs = append(errs, err)
						continue
					}
				}
				errs = append(errs, m.deleteClient(ctx, c.ID))
			}
		}
	}
	m.unseen(want, seen)

	// Streams of sessions no longer registered, left by a failed release, and
	// their FIFOs.
	for _, s := range st.Streams {
		if _, ok := streams[s.ID]; ok || !strings.HasPrefix(s.ID, StreamName("")) {
			continue
		}
		errs = append(errs, m.client.RemoveStream(ctx, s.ID))
		if filepath.Base(s.ID) != s.ID {
			continue // never a path outside the FIFO directory
		}
		if err := os.Remove(filepath.Join(m.cfg.FIFODir, s.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// wanted returns where every registered member belongs, by media client ID,
// and the session of every registered stream; members of a stream snapserver
// lacks (it restarted) are no longer admitted. The lock is released by
// defer, so a panic here leaves it free for the restarted loop.
func (m *Manager) wanted(have map[string]bool) (map[string]wanted, map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]wanted{}
	streams := map[string]string{}
	for id, s := range m.sessions {
		streams[s.stream] = id
		for _, mb := range s.members {
			want[mb.MediaClientID] = wanted{mb: mb, target: s.target()}
		}
		if !have[s.stream] {
			// snapserver restarted: nobody is on this stream any more.
			for _, mb := range s.members {
				mb.leave(m.now())
			}
		}
	}
	return want, streams
}

// unseen marks the wanted members snapserver does not list as not admitted.
func (m *Manager) unseen(want map[string]wanted, seen map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, w := range want {
		if !seen[id] {
			w.mb.leave(m.now())
			w.mb.group = ""
		}
	}
}

// parkGroup moves a group to lobby and records it in g.
func (m *Manager) parkGroup(ctx context.Context, g *Group) error {
	if err := m.client.SetGroupStream(ctx, g.ID, LobbyStream); err != nil {
		return err
	}
	g.StreamID = LobbyStream
	return nil
}

// isolate splits a group of several clients that holds a registered member:
// the group moves to lobby, then keeps only that member (Group.SetClients);
// snapserver gives every other client a group of its own on lobby, which the
// next reconcile handles. So a member is admitted only in a group of its own,
// and no other client hears its session (NFR-AUDIO-005). A group without a
// member is returned as is.
func (m *Manager) isolate(ctx context.Context, g Group, want map[string]wanted) (Group, error) {
	keep := -1
	for i, c := range g.Clients {
		if _, ok := want[c.ID]; ok && (keep < 0 || c.Connected && !g.Clients[keep].Connected) {
			keep = i
		}
	}
	if keep < 0 {
		return g, nil
	}
	m.mu.Lock()
	for _, c := range g.Clients {
		if w, ok := want[c.ID]; ok {
			w.mb.leave(m.now())
			w.mb.group = ""
		}
	}
	m.mu.Unlock()
	if g.StreamID != LobbyStream {
		if err := m.parkGroup(ctx, &g); err != nil {
			return g, err
		}
	}
	kept := g.Clients[keep]
	m.log.Warn("audio engine splitting shared group", "group", g.ID, "client", kept.ID, "clients", len(g.Clients))
	if err := m.client.SetGroupClients(ctx, g.ID, []string{kept.ID}); err != nil {
		return g, err
	}
	g.Clients = []SnapClient{kept}
	return g, nil
}

// admit brings a connected member, alone in group g, to its target. A member
// not yet admitted, or one whose volume or mute in snapserver differs from the
// remembered one (changed by the client, or kept from before a reconnect the
// polls did not see), first has its group moved to lobby if it is elsewhere,
// then gets Client.SetVolume, and only then is moved to the session's stream
// (or stays in lobby while held), NFR-AUDIO-005. The member plays at the wrong
// volume until the poll that sees it, at most one FastPoll.
func (m *Manager) admit(ctx context.Context, w wanted, g *Group, c SnapClient) error {
	m.mu.Lock()
	admitted := w.mb.admitted
	id, vol := w.mb.MediaClientID, Volume{Percent: w.mb.VolumePercent, Muted: w.mb.Muted}
	m.mu.Unlock()
	needVolume := !admitted || c.Config.Volume != vol
	if needVolume {
		if admitted {
			m.log.Warn("audio engine correcting client volume", "client", id,
				"percent", c.Config.Volume.Percent, "muted", c.Config.Volume.Muted)
		}
		if g.StreamID != LobbyStream {
			if err := m.parkGroup(ctx, g); err != nil {
				m.setAdmitted(w.mb, false, "")
				return err
			}
		}
		if err := m.client.SetClientVolume(ctx, id, vol.Percent, vol.Muted); err != nil {
			m.setAdmitted(w.mb, false, "")
			return err
		}
	}
	if g.StreamID != w.target {
		if err := m.client.SetGroupStream(ctx, g.ID, w.target); err != nil {
			m.setAdmitted(w.mb, false, "")
			return err
		}
		g.StreamID = w.target
	}
	if !admitted {
		m.log.Info("audio engine admitted media client", "client", id, "stream", w.target)
	}
	m.setAdmitted(w.mb, true, g.ID)
	return nil
}

func (m *Manager) setAdmitted(mb *member, admitted bool, group string) {
	m.mu.Lock()
	if admitted {
		mb.admitted = true
	} else {
		mb.leave(m.now())
	}
	mb.group = group
	m.mu.Unlock()
}
