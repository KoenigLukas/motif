package playback

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeClock is a hand-moved clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeLapseStore holds members in memory and applies lapses as the database
// store does: recovering, and source_error for an ended session.
type fakeLapseStore struct {
	members []LapseMember
	ended   map[uuid.UUID]bool
	calls   int
	fail    error
	// beforeStill, when set, runs inside Lapse before the recheck, as a
	// renewal committed under the session lock first would.
	beforeStill func()
}

func (s *fakeLapseStore) Members(context.Context) ([]LapseMember, error) {
	return append([]LapseMember(nil), s.members...), nil
}

func (s *fakeLapseStore) Lapse(_ context.Context, m LapseMember, endSource bool, still func() bool) (bool, error) {
	s.calls++
	if s.fail != nil {
		return false, s.fail
	}
	if s.beforeStill != nil {
		s.beforeStill()
	}
	if !still() {
		return false, nil
	}
	for i := range s.members {
		if s.members[i].SessionID == m.SessionID && s.members[i].SpeakerID == m.SpeakerID {
			s.members[i].Status = "recovering"
		}
	}
	if endSource {
		if s.ended == nil {
			s.ended = map[uuid.UUID]bool{}
		}
		s.ended[m.SessionID] = true
	}
	return true, nil
}

func (s *fakeLapseStore) status(speaker uuid.UUID) string {
	for _, m := range s.members {
		if m.SpeakerID == speaker {
			return m.Status
		}
	}
	return ""
}

const (
	testLapseValidity = 30 * time.Second
	testLapseTick     = time.Second
)

func newTestLapses(store *fakeLapseStore, clock *fakeClock, onLapse func(uuid.UUID, uuid.UUID)) (*Lapses, *Registry) {
	reg := NewRegistry(0)
	return NewLapses(LapseOptions{
		Registry: reg, Store: store, Validity: testLapseValidity, Tick: testLapseTick, Now: clock.Now, OnLapse: onLapse,
	}), reg
}

// Verifies: NFR-AUDIO-006, FR-PLAY-011 and BUG-001 (a member whose node
// stopped renewing leaves playing within the validity plus one tick, and
// the lapse hook runs; renewals keep it playing)
func TestLapseAfterValidity(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	session, deck, grill := uuid.New(), uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{
		{SessionID: session, SpeakerID: deck, Status: "playing", Lifecycle: "active"},
		{SessionID: session, SpeakerID: grill, Status: "playing", Lifecycle: "active"},
	}}
	var hooked []uuid.UUID
	l, reg := newTestLapses(store, clock, func(s, sp uuid.UUID) {
		if s != session {
			t.Errorf("hook for session %s", s)
		}
		hooked = append(hooked, sp)
	})
	reg.SetGranted(session, deck, 2, clock.Now())
	reg.SetGranted(session, grill, 2, clock.Now())
	ctx := t.Context()

	// Grill renews every 10 s, deck stops after its first grant.
	for elapsed := time.Duration(0); elapsed < testLapseValidity+testLapseTick; elapsed += testLapseTick {
		clock.Advance(testLapseTick)
		if (elapsed+testLapseTick)%(10*time.Second) == 0 {
			reg.SetGranted(session, grill, 2, clock.Now())
		}
		if err := l.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		if store.status(deck) != "playing" {
			t.Fatalf("deck lapsed %v after its grant, before the validity plus one tick", elapsed+testLapseTick)
		}
	}
	clock.Advance(testLapseTick) // now past validity + one tick
	if err := l.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if store.status(deck) != "recovering" || store.status(grill) != "playing" {
		t.Errorf("after the validity: deck %s, grill %s", store.status(deck), store.status(grill))
	}
	if len(hooked) != 1 || hooked[0] != deck {
		t.Errorf("lapse hook calls = %v, want deck once", hooked)
	}
	if store.ended[session] {
		t.Error("a receiver's lapse ended the session")
	}
	// A recovering member is not lapsed again.
	calls := store.calls
	clock.Advance(time.Minute)
	reg.SetGranted(session, grill, 2, clock.Now())
	_ = l.Pass(ctx)
	if store.calls != calls {
		t.Errorf("a recovering member was lapsed again (%d calls)", store.calls-calls)
	}
}

// Verifies: FR-PLAY-011 (a lapsed required capture node ends the session;
// lapsed receivers, even every one of them, do not: a lapse is not offline
// for D-068), FR-PLAY-012 (a starting member that never got authority
// lapses too once its session is active, never during its own start;
// output_fault, stop_unconfirmed and stopping sessions are untouched)
func TestLapseRules(t *testing.T) {
	session, other, stopping := uuid.New(), uuid.New(), uuid.New()
	capture, starting, fault, unconfirmed, receiver, stopMember := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tests := []struct {
		name      string
		member    LapseMember
		wantLapse bool
		wantEnd   bool
	}{
		{"capture node", LapseMember{SessionID: session, SpeakerID: capture, Status: "playing", Lifecycle: "active", Capture: true}, true, true},
		{"never granted starting member", LapseMember{SessionID: session, SpeakerID: starting, Status: "starting", Lifecycle: "active"}, true, false},
		{"never granted member of a starting session", LapseMember{SessionID: session, SpeakerID: starting, Status: "starting", Lifecycle: "starting"}, false, false},
		{"never granted capture node of a starting session", LapseMember{SessionID: session, SpeakerID: capture, Status: "starting", Lifecycle: "starting", Capture: true}, false, false},
		{"output_fault", LapseMember{SessionID: session, SpeakerID: fault, Status: "output_fault", Lifecycle: "active"}, false, false},
		{"stop_unconfirmed", LapseMember{SessionID: session, SpeakerID: unconfirmed, Status: "stop_unconfirmed", Lifecycle: "active"}, false, false},
		{"every receiver lapses", LapseMember{SessionID: other, SpeakerID: receiver, Status: "playing", Lifecycle: "active"}, true, false},
		{"stopping session", LapseMember{SessionID: stopping, SpeakerID: stopMember, Status: "playing", Lifecycle: "stopping"}, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clock := &fakeClock{t: time.Unix(1000, 0)}
			store := &fakeLapseStore{members: []LapseMember{tc.member}}
			l, _ := newTestLapses(store, clock, nil) // a nil hook is safe
			if err := l.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			clock.Advance(testLapseValidity + testLapseTick)
			_ = l.Pass(t.Context())
			if store.status(tc.member.SpeakerID) != tc.member.Status {
				t.Fatalf("lapsed at exactly the validity plus one tick: %s", store.status(tc.member.SpeakerID))
			}
			clock.Advance(time.Millisecond)
			if err := l.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := store.status(tc.member.SpeakerID) == "recovering"; got != tc.wantLapse {
				t.Errorf("lapsed = %v, want %v (status %s)", got, tc.wantLapse, store.status(tc.member.SpeakerID))
			}
			if store.ended[tc.member.SessionID] != tc.wantEnd {
				t.Errorf("session ended = %v, want %v", store.ended[tc.member.SessionID], tc.wantEnd)
			}
			if !tc.wantLapse && store.calls != 0 {
				t.Errorf("the store was asked to lapse an untouchable member (%d calls)", store.calls)
			}
		})
	}
}

// Verifies: NFR-AUDIO-006 (a grant that arrives while the store holds the
// session lock fences the lapse; a store failure is returned and retried)
func TestLapseRecheckAndFailure(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	session, deck := uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{{SessionID: session, SpeakerID: deck, Status: "playing", Lifecycle: "active"}}}
	l, reg := newTestLapses(store, clock, nil)
	reg.SetGranted(session, deck, 2, clock.Now())
	clock.Advance(time.Minute)

	store.fail = errors.New("database down")
	if err := l.Pass(t.Context()); !errors.Is(err, store.fail) {
		t.Fatalf("Pass = %v, want the store failure", err)
	}
	store.fail = nil
	// A renewal committed before the store's recheck under the lock.
	reg.SetGranted(session, deck, 2, clock.Now())
	if err := l.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if store.status(deck) != "playing" {
		t.Errorf("a renewed member lapsed: %s", store.status(deck))
	}
}

// Verifies: NFR-AUDIO-006 (a renewal that commits under the session lock
// before the store's recheck wins: the member stays playing and the lapse
// hook does not run; review D-3)
func TestLapseRecheckUnderLock(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	session, deck := uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{{SessionID: session, SpeakerID: deck, Status: "playing", Lifecycle: "active"}}}
	hooked := 0
	l, reg := newTestLapses(store, clock, func(uuid.UUID, uuid.UUID) { hooked++ })
	reg.SetGranted(session, deck, 2, clock.Now())
	clock.Advance(time.Minute)
	store.beforeStill = func() { reg.SetGranted(session, deck, 2, clock.Now()) }
	if err := l.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if store.calls != 1 {
		t.Fatalf("store calls = %d, want the one lapse that the recheck fenced", store.calls)
	}
	if store.status(deck) != "playing" || hooked != 0 {
		t.Errorf("after a renewal under the lock: %s, hook calls %d", store.status(deck), hooked)
	}
}

// Verifies: FR-PLAY-011 and FR-PLAY-012 (a never-granted member's clock
// starts when its session is first seen active, not during its start; a
// slow prepare never lapses it and never ends a starting session; review
// D-1)
func TestLapseClockStartsAtActivation(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	session, capture := uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{{SessionID: session, SpeakerID: capture, Status: "starting", Lifecycle: "starting", Capture: true}}}
	l, _ := newTestLapses(store, clock, nil)
	for range 3 { // a prepare slower than the validity plus one tick
		if err := l.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock.Advance(testLapseValidity)
	}
	if store.calls != 0 || store.ended[session] {
		t.Fatalf("a never-granted member of a starting session lapsed (%d calls, ended %v)", store.calls, store.ended[session])
	}
	store.members[0].Lifecycle = "active"
	if err := l.Pass(t.Context()); err != nil { // first seen active: the clock starts
		t.Fatal(err)
	}
	clock.Advance(testLapseValidity + testLapseTick)
	_ = l.Pass(t.Context())
	if store.calls != 0 {
		t.Fatal("lapsed within the validity plus one tick of activation")
	}
	clock.Advance(time.Millisecond)
	if err := l.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if store.status(capture) != "recovering" || !store.ended[session] {
		t.Errorf("after the validity from activation: %s, ended %v", store.status(capture), store.ended[session])
	}
}

// Verifies: NFR-AUDIO-006 (Run sweeps every tick until its context ends)
func TestLapseRun(t *testing.T) {
	session, deck := uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{{SessionID: session, SpeakerID: deck, Status: "playing", Lifecycle: "active"}}}
	lapsed := make(chan struct{})
	var once sync.Once
	l := NewLapses(LapseOptions{
		Registry: NewRegistry(0), Store: store, Validity: 5 * time.Millisecond, Tick: 5 * time.Millisecond,
		OnLapse: func(uuid.UUID, uuid.UUID) { once.Do(func() { close(lapsed) }) },
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.Run(ctx) }()
	select {
	case <-lapsed:
	case <-time.After(10 * time.Second):
		t.Fatal("the running job did not lapse the member")
	}
	cancel()
	<-done
}

// Verifies: FR-PLAY-013 and NFR-AUDIO-006 (a speaker taken out and added
// again between two passes has its own time to get its first grant)
func TestLapseTimesEachMembership(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	session, deck := uuid.New(), uuid.New()
	store := &fakeLapseStore{members: []LapseMember{{SessionID: session, SpeakerID: deck, JoinedAt: clock.Now(), Status: "starting", Lifecycle: "active"}}}
	l, _ := newTestLapses(store, clock, nil)
	pass := func() string {
		t.Helper()
		if err := l.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		return store.status(deck)
	}
	pass()
	clock.Advance(testLapseValidity + 2*testLapseTick)
	store.members[0].JoinedAt = clock.Now()
	if st := pass(); st != "starting" {
		t.Fatalf("the new membership is %s at once", st)
	}
	clock.Advance(testLapseValidity + testLapseTick)
	if st := pass(); st != "starting" {
		t.Errorf("the new membership is %s within its validity", st)
	}
	clock.Advance(time.Millisecond)
	if st := pass(); st != "recovering" {
		t.Errorf("the new membership is %s after its validity", st)
	}
}
