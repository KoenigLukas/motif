package httpapi

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// fakeMedia is a hand-written SessionMedia: it records every call in order
// and answers the configured errors. Its engine keeps one item per session
// whose heard position runs with now from the start position while it plays
// (as the real engine's does with the audio written), and Play returns
// increasing tokens.
type fakeMedia struct {
	mu        sync.Mutex
	calls     []string
	streams   []*fakePCM
	readyErr  error
	openErr   error
	addErr    error
	removeErr error
	volumeErr error
	// openErrs are Open's answers by file name, after openErr.
	openErrs map[string]error
	// now is the clock of the positions; nil: time.Now.
	now      func() time.Time
	token    uint64
	sessions map[uuid.UUID]*fakeFeed
	// holdDelay is how long Hold takes, whatever its context.
	holdDelay time.Duration
	// holds are the outstanding holds by session (Hold, Resume).
	holds    map[uuid.UUID]map[audio.HoldID]bool
	lastHold audio.HoldID
	// clients are the registered media client IDs by session and speaker.
	clients map[uuid.UUID]map[uuid.UUID]string
	// onCall, when set, sees each call as it is recorded (outside the lock).
	onCall func(call string)
	// testStatus answers TestStatus; nil: snapserver 0.31.0 without the client.
	testStatus func(id string) (audio.TestStatus, error)
}

func (m *fakeMedia) BeginTest(id string) { m.record("test begin %s", id) }

func (m *fakeMedia) TestStatus(_ context.Context, id string) (audio.TestStatus, error) {
	m.mu.Lock()
	f := m.testStatus
	m.mu.Unlock()
	if f == nil {
		return audio.TestStatus{Version: audio.RequiredVersion}, nil
	}
	return f(id)
}

func (m *fakeMedia) EndTest(_ context.Context, id string) error {
	m.record("test end %s", id)
	return nil
}

// fakeFeed is a session in the fake engine.
type fakeFeed struct {
	stream  *fakePCM
	token   uint64
	startMs int64
	since   time.Time
	playing bool
	keptMs  int64
	// after is the item heard behind this one (goOn).
	after *fakePCM
}

func newFakeMedia() *fakeMedia {
	return &fakeMedia{sessions: map[uuid.UUID]*fakeFeed{}, clients: map[uuid.UUID]map[uuid.UUID]string{}}
}

// register remembers members' media clients; m.mu is held.
func (m *fakeMedia) register(sessionID uuid.UUID, members map[uuid.UUID]audio.Member) {
	if m.clients[sessionID] == nil {
		m.clients[sessionID] = map[uuid.UUID]string{}
	}
	for id, mb := range members {
		m.clients[sessionID][id] = mb.MediaClientID
	}
}

func (m *fakeMedia) record(format string, args ...any) {
	call := fmt.Sprintf(format, args...)
	m.mu.Lock()
	m.calls = append(m.calls, call)
	hook := m.onCall
	m.mu.Unlock()
	if hook != nil {
		hook(call)
	}
}

// takeCalls returns the calls since the last take.
func (m *fakeMedia) takeCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.calls
	m.calls = nil
	return c
}

func (m *fakeMedia) clock() time.Time {
	if m.now == nil {
		return time.Now()
	}
	return m.now()
}

// heard is the position of a playing feed; m.mu is held.
func (m *fakeMedia) heard(s *fakeFeed) int64 {
	d := m.clock().Sub(s.since)
	return s.startMs + max(d.Milliseconds(), 0)
}

func (m *fakeMedia) Ready() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyErr
}

func (m *fakeMedia) Open(_ context.Context, f *os.File, startMs int64) (playback.PCMStream, error) {
	m.record("open %s at=%d", fileBase(f), startMs)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.openErr != nil {
		return nil, m.openErr
	}
	if err := m.openErrs[fileBase(f)]; err != nil {
		return nil, err
	}
	s := &fakePCM{}
	m.streams = append(m.streams, s)
	return s, nil
}

func fileBase(f *os.File) string {
	if f == nil {
		return "<nil>"
	}
	n := f.Name()
	return n[strings.LastIndex(n, "/")+1:]
}

// fakeMembers is members as a call records them.
func fakeMembers(members map[uuid.UUID]audio.Member) string {
	ms := make([]string, 0, len(members))
	for id, mb := range members {
		ms = append(ms, fmt.Sprintf("%s=%s/%d/%t", id, mb.MediaClientID, mb.VolumePercent, mb.Muted))
	}
	slices.Sort(ms)
	return strings.Join(ms, " ")
}

// AddMembers records the call and answers addErr.
func (m *fakeMedia) AddMembers(sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error {
	m.record("add-members %s %s", sessionID, fakeMembers(members))
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.addErr == nil {
		m.register(sessionID, members)
	}
	return m.addErr
}

// RemoveMembers records the call and answers removeErr.
func (m *fakeMedia) RemoveMembers(_ context.Context, sessionID uuid.UUID, clients map[uuid.UUID]string) error {
	m.record("remove-members %s %v", sessionID, clients)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, client := range clients {
		if m.clients[sessionID][id] == client {
			delete(m.clients[sessionID], id)
		}
	}
	return m.removeErr
}

func (m *fakeMedia) AddSession(_ context.Context, sessionID uuid.UUID, members map[uuid.UUID]audio.Member) error {
	m.record("add %s %s", sessionID, fakeMembers(members))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.register(sessionID, members)
	return m.addErr
}

func (m *fakeMedia) Play(sessionID uuid.UUID, incarnation int64, s playback.PCMStream, startMs int64) (uint64, error) {
	m.record("play %s inc=%d at=%d stream=%t", sessionID, incarnation, startMs, s != nil)
	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.sessions[sessionID]; old != nil {
		old.giveUp()
		if old.stream != nil {
			_ = old.stream.Close()
		}
	}
	m.token++
	pcm, _ := s.(*fakePCM)
	m.sessions[sessionID] = &fakeFeed{stream: pcm, token: m.token, startMs: startMs, since: m.clock(), playing: true}
	return m.token, nil
}

// giveUp closes the item behind s, as every change of the current item does.
func (s *fakeFeed) giveUp() {
	if s.after != nil {
		_ = s.after.Close()
		s.after = nil
	}
}

func (m *fakeMedia) Following(sessionID uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	return s != nil && s.after != nil
}

func (m *fakeMedia) Unfollow(sessionID uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[sessionID]; s != nil {
		s.giveUp()
	}
}

func (m *fakeMedia) Adopt(sessionID uuid.UUID, incarnation int64) (uint64, bool) {
	m.record("adopt %s inc=%d", sessionID, incarnation)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	if s == nil || s.after == nil {
		return 0, false
	}
	m.token++
	m.sessions[sessionID] = &fakeFeed{stream: s.after, token: m.token, since: m.clock(), playing: true}
	return m.token, true
}

func (m *fakeMedia) Pause(sessionID uuid.UUID) (int64, bool) {
	m.record("pause %s", sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	if s == nil {
		return 0, false
	}
	s.giveUp()
	if s.playing {
		s.keptMs, s.playing = m.heard(s), false
		if s.stream != nil {
			_ = s.stream.Close()
		}
	}
	return s.keptMs, true
}

func (m *fakeMedia) Position(sessionID uuid.UUID) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	switch {
	case s == nil:
		return 0, false
	case s.playing:
		return m.heard(s), true
	}
	return s.keptMs, true
}

// Hold takes a hold of its own, as audio.Manager.Hold does (holds are
// owned: Resume releases only the one it names).
func (m *fakeMedia) Hold(_ context.Context, sessionID uuid.UUID) (audio.HoldID, error) {
	m.record("hold %s", sessionID)
	m.mu.Lock()
	delay := m.holdDelay
	m.lastHold++
	id := m.lastHold
	if m.holds == nil {
		m.holds = map[uuid.UUID]map[audio.HoldID]bool{}
	}
	if m.holds[sessionID] == nil {
		m.holds[sessionID] = map[audio.HoldID]bool{}
	}
	m.holds[sessionID][id] = true
	m.mu.Unlock()
	// Like a wait for the manager's other operations: not ended by ctx.
	time.Sleep(delay)
	return id, nil
}

// Resume releases the hold; the clients would go back once none remains.
func (m *fakeMedia) Resume(_ context.Context, sessionID uuid.UUID, hold audio.HoldID) error {
	m.record("resume %s", sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.holds[sessionID], hold)
	return nil
}

func (m *fakeMedia) SetVolume(_ context.Context, sessionID, speakerID uuid.UUID, percent int, muted bool) error {
	m.record("volume %s %s %d %t", sessionID, speakerID, percent, muted)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.volumeErr
}

func (m *fakeMedia) StopFeed(sessionID uuid.UUID) {
	m.record("stop %s", sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[sessionID]; s != nil {
		s.giveUp()
		if s.stream != nil {
			_ = s.stream.Close()
		}
	}
	delete(m.sessions, sessionID)
}

func (m *fakeMedia) RemoveSession(_ context.Context, sessionID uuid.UUID) error {
	m.record("remove %s", sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.holds, sessionID) // as RemoveSession forgets the session's holds
	return m.removeErr
}

// fakePCM is a decode that has ended.
type fakePCM struct{ closed atomic.Bool }

func (*fakePCM) Read([]byte) (int, error) { return 0, io.EOF }
func (*fakePCM) Err() error               { return nil }
func (p *fakePCM) Close() error {
	p.closed.Store(true)
	return nil
}

// waitFor waits until cond holds (TI-010: wait on state).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
