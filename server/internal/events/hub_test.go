package events

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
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

func newHub(t *testing.T, opts Options) (*Hub, *fakeClock) {
	t.Helper()
	clk := newFakeClock()
	opts.Now = clk.Now
	return New(opts), clk
}

func id(n byte) uuid.UUID { return uuid.UUID{15: n} }

// idN is a distinct ID per number.
func idN(n int) uuid.UUID { return uuid.NewSHA1(uuid.Nil, []byte(strconv.Itoa(n))) }

var (
	admin    = Identity{UserID: id(1), SessionID: id(101), Admin: true}
	alice    = Identity{UserID: id(2), SessionID: id(102)}
	aliceTab = Identity{UserID: id(2), SessionID: id(103)}
	bob      = Identity{UserID: id(3), SessionID: id(104)}
)

func mustSubscribe(t *testing.T, h *Hub, who Identity, last string) *Subscription {
	t.Helper()
	s, err := h.Subscribe(who, last)
	if err != nil {
		t.Fatalf("Subscribe(%v, %q) = %v", who, last, err)
	}
	t.Cleanup(s.Close)
	return s
}

func mustPublish(t *testing.T, h *Hub, ev ChangeEvent, aud Audience) uint64 {
	t.Helper()
	n, err := h.Publish(ev, aud)
	if err != nil {
		t.Fatalf("Publish(%v) = %v", ev, err)
	}
	return n
}

// drain returns the events buffered on s.
func drain(s *Subscription) []Event {
	var out []Event
	for {
		select {
		case ev := <-s.Events():
			out = append(out, ev)
		default:
			return out
		}
	}
}

func ids(evs []Event) []uint64 {
	out := make([]uint64, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.ID)
	}
	return out
}

func equalIDs(a, b []uint64) bool { return slices.Equal(a, b) }

func isDone(s *Subscription) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

// Verifies: CON-APP-002 (Scenario "No events about hidden resources": each
// event reaches only the subscribers its audience admits)
func TestAudiences(t *testing.T) {
	tests := []struct {
		name string
		aud  Audience
		want map[string]bool
	}{
		{"administrators", Administrators(), map[string]bool{"admin": true}},
		{"self or admin", SelfOrAdmin(alice.UserID), map[string]bool{"admin": true, "alice": true, "aliceTab": true}},
		{"only user", OnlyUser(alice.UserID), map[string]bool{"alice": true, "aliceTab": true}},
		{"only user (administrator)", OnlyUser(admin.UserID), map[string]bool{"admin": true}},
		{"signed in", SignedIn(), map[string]bool{"admin": true, "alice": true, "aliceTab": true, "bob": true}},
		{"any of", AnyOf(OnlyUser(bob.UserID), nil, Administrators()), map[string]bool{"admin": true, "bob": true}},
		{"any of nothing", AnyOf(), map[string]bool{}},
		// The speaker audience (FR-PERM-004): the grant holders and administrators.
		{"users or admins", UsersOrAdmins(bob.UserID, id(77)), map[string]bool{"admin": true, "bob": true}},
		{"users or admins (none)", UsersOrAdmins(), map[string]bool{"admin": true}},
		{"func", AudienceFunc(func(w Identity) bool { return w.SessionID == aliceTab.SessionID }), map[string]bool{"aliceTab": true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newHub(t, Options{})
			who := map[string]Identity{"admin": admin, "alice": alice, "aliceTab": aliceTab, "bob": bob}
			subs := map[string]*Subscription{}
			for name, w := range who {
				subs[name] = mustSubscribe(t, h, w, "")
			}
			base := mustPublish(t, h, Changed(ResourceRoom, id(49)), Administrators())
			n := mustPublish(t, h, Changed(ResourceSpeaker, id(50)), tc.aud)
			for name, s := range subs {
				var got []Event
				for _, e := range drain(s) {
					if e.ID == n {
						got = append(got, e)
					}
				}
				if tc.want[name] != (len(got) == 1) {
					t.Errorf("%s received %v, want delivery %v", name, ids(got), tc.want[name])
				}
				if len(got) == 1 && !reflect.DeepEqual(got[0].Change, Changed(ResourceSpeaker, id(50))) {
					t.Errorf("%s received %+v", name, got[0])
				}
			}
			// Replay applies the same audience.
			for name, w := range who {
				r := mustSubscribe(t, h, w, strconv.FormatUint(base, 10))
				if r.Resync() || tc.want[name] != (len(r.Replay()) == 1) {
					t.Errorf("%s replay: resync %v, %v, want delivery %v", name, r.Resync(), ids(r.Replay()), tc.want[name])
				}
			}
		})
	}
}

// Verifies: CON-APP-002 (Last-Event-ID replay of the later events, filtered
// by audience, or resync)
func TestReplayAndResync(t *testing.T) {
	h, clk := newHub(t, Options{ReplayEvents: 5, ReplayAge: time.Minute})
	boot := h.boot
	// IDs boot..boot+7; only the newest five stay. Odd IDs are for
	// administrators only.
	for i := range 8 {
		aud := SignedIn()
		if i%2 == 1 {
			aud = Administrators()
		}
		mustPublish(t, h, Changed(ResourceRoom, id(byte(i))), aud)
	}
	oldest, newest := boot+3, boot+7
	str := func(n uint64) string { return strconv.FormatUint(n, 10) }
	tests := []struct {
		name       string
		who        Identity
		last       string
		wantResync bool
		want       []uint64
	}{
		{"no header", alice, "", false, nil},
		{"newest", alice, str(newest), false, nil},
		{"inside the window", admin, str(boot + 4), false, []uint64{boot + 5, boot + 6, boot + 7}},
		{"inside the window, filtered", alice, str(boot + 4), false, []uint64{boot + 6}},
		{"oldest in the window", admin, str(oldest), false, []uint64{boot + 4, boot + 5, boot + 6, boot + 7}},
		{"just before the window", admin, str(oldest - 1), false, []uint64{boot + 3, boot + 4, boot + 5, boot + 6, boot + 7}},
		{"just before the window, filtered", alice, str(oldest - 1), false, []uint64{boot + 4, boot + 6}},
		{"before the window", admin, str(oldest - 2), true, nil},
		{"earlier boot", admin, str(boot - 2), true, nil},
		{"cursor before the first event, window moved on", admin, str(boot - 1), true, nil},
		{"zero", admin, "0", true, nil},
		{"ahead of the newest", admin, str(newest + 1), true, nil},
		{"far ahead", admin, "18446744073709551615", true, nil},
		{"not a number", admin, "abc", true, nil},
		{"negative", admin, "-1", true, nil},
		{"signed", admin, "+" + str(newest), true, nil},
		{"spaces", admin, " " + str(newest), true, nil},
		{"overflowing", admin, "18446744073709551616", true, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := mustSubscribe(t, h, tc.who, tc.last)
			if s.Resync() != tc.wantResync {
				t.Errorf("Resync() = %v, want %v", s.Resync(), tc.wantResync)
			}
			if !equalIDs(ids(s.Replay()), tc.want) {
				t.Errorf("Replay() = %v, want %v", ids(s.Replay()), tc.want)
			}
		})
	}

	t.Run("aged out", func(t *testing.T) {
		clk.Advance(time.Minute) // exactly the replay age: still kept
		if s := mustSubscribe(t, h, admin, str(boot+6)); s.Resync() || !equalIDs(ids(s.Replay()), []uint64{boot + 7}) {
			t.Fatalf("at the replay age: resync %v, replay %v", s.Resync(), ids(s.Replay()))
		}
		clk.Advance(time.Nanosecond)
		if s := mustSubscribe(t, h, admin, str(boot+6)); !s.Resync() {
			t.Error("an event older than the replay age was replayed")
		}
		// The newest ID still means "up to date" when the window is empty.
		if s := mustSubscribe(t, h, admin, str(newest)); s.Resync() || len(s.Replay()) != 0 {
			t.Errorf("newest ID after aging: resync %v, replay %v", s.Resync(), ids(s.Replay()))
		}
	})
}

// A value put again keeps its newest entry, also at the same instant, and
// the memory holds at most memoryMax IDs.
func TestRecentMemory(t *testing.T) {
	clk := newFakeClock()
	var r recent[bool]
	r.put(id(1), true, clk.Now())
	r.put(id(1), false, clk.Now())
	clk.Advance(memoryAge / 2)
	r.put(id(2), true, clk.Now())
	if v, ok := r.get(id(1), clk.Now()); !ok || v {
		t.Errorf("get(1) = %v, %v, want false, true", v, ok)
	}
	clk.Advance(memoryAge/2 + time.Second)
	if _, ok := r.get(id(1), clk.Now()); ok {
		t.Error("id 1 kept beyond memoryAge")
	}
	if v, ok := r.get(id(2), clk.Now()); !ok || !v {
		t.Errorf("get(2) = %v, %v", v, ok)
	}
	for i := range memoryMax + 10 {
		r.put(idN(i), true, clk.Now())
	}
	if r.len() > memoryMax || len(r.order) > memoryMax {
		t.Errorf("holds %d IDs, %d order entries, want at most %d", r.len(), len(r.order), memoryMax)
	}
	if _, ok := r.get(idN(0), clk.Now()); ok {
		t.Error("the oldest ID was kept beyond memoryMax")
	}
	if _, ok := r.get(idN(memoryMax+9), clk.Now()); !ok {
		t.Error("the newest ID was dropped")
	}
}

// Replay and registration are atomic: events published concurrently with
// Subscribe arrive exactly once, either in Replay or on Events.
//
// Verifies: CON-APP-002
func TestReplayIsGapless(t *testing.T) {
	// The window holds every event, so no subscriber gets resync.
	h, _ := newHub(t, Options{Buffer: 10_000, ReplayEvents: 10_000})
	first := mustPublish(t, h, Changed(ResourceUser, id(1)), SignedIn())
	const n = 2000
	var wg sync.WaitGroup
	wg.Go(func() {
		for range n {
			if _, err := h.Publish(Changed(ResourceUser, id(1)), SignedIn()); err != nil {
				t.Error(err)
				return
			}
		}
	})
	var subs []*Subscription
	for range 20 {
		subs = append(subs, mustSubscribe(t, h, Identity{UserID: id(7), SessionID: uuid.New()}, strconv.FormatUint(first, 10)))
	}
	wg.Wait()
	for i, s := range subs {
		got := append(ids(s.Replay()), ids(drain(s))...)
		if s.Resync() || len(got) != n {
			t.Fatalf("subscription %d: resync %v, %d events, want %d", i, s.Resync(), len(got), n)
		}
		for j, v := range got {
			if v != first+1+uint64(j) {
				t.Fatalf("subscription %d: event %d has ID %d, want %d", i, j, v, first+1+uint64(j))
			}
		}
	}
}

// Verifies: CON-APP-002 (Scenario "Stream ends with the session")
func TestSessionEnds(t *testing.T) {
	tests := []struct {
		name  string
		end   func(h *Hub)
		ended map[string]bool
	}{
		{"one session", func(h *Hub) { h.EndSessions(alice.SessionID) }, map[string]bool{"alice": true}},
		{"several sessions", func(h *Hub) { h.EndSessions(alice.SessionID, bob.SessionID, id(200)) }, map[string]bool{"alice": true, "bob": true}},
		{"no sessions", func(h *Hub) { h.EndSessions() }, map[string]bool{}},
		{"all sessions of a user", func(h *Hub) { h.EndUserSessions(alice.UserID) }, map[string]bool{"alice": true, "aliceTab": true}},
		{"unknown user", func(h *Hub) { h.EndUserSessions(id(99)) }, map[string]bool{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newHub(t, Options{})
			subs := map[string]*Subscription{
				"admin": mustSubscribe(t, h, admin, ""), "alice": mustSubscribe(t, h, alice, ""),
				"alice2":   mustSubscribe(t, h, alice, ""),
				"aliceTab": mustSubscribe(t, h, aliceTab, ""), "bob": mustSubscribe(t, h, bob, ""),
			}
			if tc.ended["alice"] {
				tc.ended["alice2"] = true
			}
			// A signal before the stream's first read is not lost.
			tc.end(h)
			for name, s := range subs {
				want := tc.ended[name]
				if isDone(s) != want {
					t.Errorf("%s: done %v, want %v", name, isDone(s), want)
				}
				if want && s.Reason() != ReasonSignedOut {
					t.Errorf("%s: reason %v, want signed_out", name, s.Reason())
				}
				if want && h.OpenStreams(s.Identity().SessionID) != 0 {
					t.Errorf("%s: slot not freed", name)
				}
			}
			// Ended subscriptions get no further events.
			mustPublish(t, h, Changed(ResourceUser, id(1)), SignedIn())
			for name, s := range subs {
				if got := len(drain(s)); (got == 0) != tc.ended[name] {
					t.Errorf("%s: %d events after the end", name, got)
				}
			}
			for _, s := range subs {
				s.Close() // keeps the reason
			}
			if tc.ended["alice"] && subs["alice"].Reason() != ReasonSignedOut {
				t.Errorf("Close replaced the reason: %v", subs["alice"].Reason())
			}
		})
	}
}

// Verifies: CON-APP-002 (a slow reader is closed, never blocking the
// publisher or losing events silently)
func TestSlowReaderOverflows(t *testing.T) {
	h, _ := newHub(t, Options{Buffer: 2, MaxStreamsPerSession: 1})
	slow := mustSubscribe(t, h, alice, "")
	fast := mustSubscribe(t, h, admin, "")
	var lastSeen uint64
	for i := range 5 {
		n := mustPublish(t, h, Changed(ResourceUser, id(byte(i))), SignedIn())
		for _, e := range drain(fast) {
			lastSeen = e.ID
		}
		if lastSeen != n {
			t.Fatalf("fast reader missed event %d", n)
		}
	}
	if !isDone(slow) || slow.Reason() != ReasonOverflow {
		t.Fatalf("slow reader: done %v, reason %v, want overflow", isDone(slow), slow.Reason())
	}
	got := drain(slow)
	if len(got) != 2 {
		t.Errorf("slow reader kept %d buffered events, want 2", len(got))
	}
	if isDone(fast) {
		t.Error("the fast reader was closed")
	}
	// The slot is free again, and the reconnect replays what was missed.
	again := mustSubscribe(t, h, alice, got[len(got)-1].IDString())
	if again.Resync() || len(again.Replay()) != 3 {
		t.Errorf("reconnect: resync %v, replay %v", again.Resync(), ids(again.Replay()))
	}
}

func TestPublishValidates(t *testing.T) {
	h, _ := newHub(t, Options{})
	s := mustSubscribe(t, h, admin, "")
	tests := []struct {
		name string
		ev   ChangeEvent
		aud  Audience
	}{
		{"resync is not published", ChangeEvent{Type: TypeResync}, SignedIn()},
		{"signed_out is not published", ChangeEvent{Type: TypeSignedOut}, SignedIn()},
		{"unknown type", ChangeEvent{Type: "renamed", ResourceType: Changed(ResourceUser, id(1)).ResourceType}, SignedIn()},
		{"resync with a resource", func() ChangeEvent { e := Changed(ResourceUser, id(1)); e.Type = TypeResync; return e }(), SignedIn()},
		{"no resource type", ChangeEvent{Type: TypeResourceChanged}, SignedIn()},
		{"unknown resource type", Changed("printer", id(1)), SignedIn()},
		{"no audience", Changed(ResourceUser, id(1)), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.Publish(tc.ev, tc.aud); !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("Publish = %v, want ErrInvalidEvent", err)
			}
		})
	}
	if got := drain(s); len(got) != 0 {
		t.Errorf("invalid events were delivered: %v", got)
	}
	n := mustPublish(t, h, Deleted(ResourceRights, id(1)), SignedIn())
	if got := drain(s); len(got) != 1 || got[0].ID != n || got[0].Change.Type != TypeResourceDeleted {
		t.Errorf("valid event after the invalid ones: %v", got)
	}
}

// Publishing, subscribing, ending and closing run concurrently without a
// race or a deadlock, and Publish never waits for a reader.
func TestConcurrentUse(t *testing.T) {
	h, clk := newHub(t, Options{Buffer: 4, ReplayEvents: 16})
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range 500 {
				_, _ = h.Publish(Changed(ResourceUser, idN(i)), SelfOrAdmin(idN(w)))
				if i%50 == 0 {
					clk.Advance(time.Second)
				}
			}
		})
	}
	for w := range 4 {
		wg.Go(func() {
			for i := range 200 {
				who := Identity{UserID: idN(w), SessionID: uuid.New(), Admin: i%2 == 0}
				s, err := h.Subscribe(who, strconv.FormatUint(h.boot+uint64(i), 10))
				if err != nil {
					t.Error(err)
					return
				}
				s.SetAdmin(i%3 == 0)
				_ = s.Identity()
				drain(s)
				if i%7 == 0 {
					h.EndSessions(who.SessionID)
				}
				if i%11 == 0 {
					h.EndUserSessions(who.UserID)
				}
				s.Close()
				_ = s.Reason()
			}
		})
	}
	wg.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) != 0 || len(h.perSession) != 0 {
		t.Errorf("leaked %d subscriptions, %d session counters", len(h.subs), len(h.perSession))
	}
}
