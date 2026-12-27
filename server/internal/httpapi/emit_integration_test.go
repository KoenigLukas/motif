//go:build integration

package httpapi

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// The change notifications and session ends that A1's operations hand to
// the event hub (ADR 0012, CON-APP-002), against real PostgreSQL through the
// real HTTP stack (authFixture). The hub is the server's real one
// (f.app.events): each test subscribes to it once per identity it cares
// about (an administrator, the affected user, an unrelated standard user)
// and asserts what each subscription received, or that its stream ended
// with signed_out. Publish delivers synchronously, and every handler
// publishes before it answers, so the events are buffered once the answer
// has arrived.

// watch subscribes to the server's hub as the given identity. A zero
// session gets a fresh session ID of its own.
func (f *authFixture) watch(user, session pgtype.UUID, admin bool) *events.Subscription {
	f.t.Helper()
	sid := uuid.New()
	if session.Valid {
		sid = uuid.UUID(session.Bytes)
	}
	sub, err := f.app.events.Subscribe(events.Identity{UserID: uuid.UUID(user.Bytes), SessionID: sid, Admin: admin}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(sub.Close)
	return sub
}

// sessionOf is the auth_sessions.id of a device's access token.
func (f *authFixture) sessionOf(d device) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `SELECT id FROM auth_sessions WHERE access_hmac = $1`, f.keyed.Sum(d.access)).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// watchDevice subscribes as the device's session, as its stream would.
func (f *authFixture) watchDevice(user pgtype.UUID, d device, admin bool) *events.Subscription {
	f.t.Helper()
	return f.watch(user, f.sessionOf(d), admin)
}

// change is an expected published event.
type change struct {
	typ events.Type
	res events.ResourceType
	id  uuid.UUID
}

func changed(r events.ResourceType, id pgtype.UUID) change {
	return change{events.TypeResourceChanged, r, uuid.UUID(id.Bytes)}
}

func deleted(r events.ResourceType, id pgtype.UUID) change {
	return change{events.TypeResourceDeleted, r, uuid.UUID(id.Bytes)}
}

func (c change) String() string { return fmt.Sprintf("%s %s %s", c.typ, c.res, c.id) }

// received drains the events buffered on sub.
func received(sub *events.Subscription) []change {
	var out []change
	for {
		select {
		case ev := <-sub.Events():
			c := change{typ: ev.Change.Type}
			if ev.Change.ResourceType != nil {
				c.res = *ev.Change.ResourceType
			}
			if ev.Change.ResourceId != nil {
				c.id = *ev.Change.ResourceId
			}
			out = append(out, c)
		default:
			return out
		}
	}
}

// expect checks that sub received exactly want, in order, since the last
// check.
func expect(t *testing.T, name string, sub *events.Subscription, want ...change) {
	t.Helper()
	got := received(sub)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s received %v, want %v", name, got, want)
	}
}

// expectEnded checks that the stream of sub ended because its session
// ended (signed_out), or that it is still open.
func expectEnded(t *testing.T, name string, sub *events.Subscription, ended bool) {
	t.Helper()
	want := events.ReasonOpen
	if ended {
		want = events.ReasonSignedOut
	}
	if r := sub.Reason(); r != want {
		t.Errorf("stream of %s: %v, want %v", name, r, want)
	}
}

// eventsFixture is a recovery fixture with a signed-in administrator, a
// signed-in standard user bert and an unrelated standard user carl, each
// watched by one subscription.
type eventsFixture struct {
	*authFixture
	annaID, bertID, carlID pgtype.UUID
	anna, bert, carl       device
	annaSub, bertSub       *events.Subscription
	carlSub                *events.Subscription
}

func newEventsFixture(t *testing.T) *eventsFixture {
	t.Helper()
	f := &eventsFixture{authFixture: newRecoveryFixture(t)}
	f.annaID = f.account("anna", "anna password", true, nil)
	f.bertID = f.account("bert", "bert password", false, nil)
	f.carlID = f.account("carl", "carl password", false, nil)
	f.anna, _ = f.signIn("anna", "anna password", "")
	f.bert, _ = f.signIn("bert", "bert password", "")
	f.carl, _ = f.signIn("carl", "carl password", "")
	f.annaSub = f.watchDevice(f.annaID, f.anna, true)
	f.bertSub = f.watchDevice(f.bertID, f.bert, false)
	f.carlSub = f.watchDevice(f.carlID, f.carl, false)
	return f
}

// quiet checks that none of the three subscriptions received anything.
func (f *eventsFixture) quiet(t *testing.T) {
	t.Helper()
	expect(t, "anna", f.annaSub)
	expect(t, "bert", f.bertSub)
	expect(t, "carl", f.carlSub)
}

// Verifies: CON-APP-002 (change notifications after the commit, filtered
// by audience: user events to the user and administrators; none for a
// refused request) for updateMe
func TestUpdateMePublishesUserEvent(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	checkAnswer(t, f.send("PATCH", "/me", `{"avatar":"rabbit"}`, f.bert), 200, "")
	expect(t, "anna (administrator)", f.annaSub, changed(events.ResourceUser, f.bertID))
	expect(t, "bert (self)", f.bertSub, changed(events.ResourceUser, f.bertID))
	expect(t, "carl (unrelated)", f.carlSub)

	// Refused: a key outside the set, and no session.
	checkAnswer(t, f.sendLoose("PATCH", "/me", `{"avatar":"no-such-key"}`, f.bert), 400, errcode.ValidationFailed)
	checkAnswer(t, f.send("PATCH", "/me", `{"avatar":"rabbit"}`, device{}), 401, errcode.Unauthenticated)
	f.quiet(t)
}

// Verifies: CON-APP-002 (Stream ends with the session) and FR-AUTH-009
// for deleteUser (the account's streams end with signed_out and the
// administrators get a resource_deleted user event; a refused deletion
// publishes and ends nothing), NFR-PERM-001
func TestDeleteUserPublishesAndEndsStreams(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	bert2, _ := f.signIn("bert", "bert password", "")
	bert2Sub := f.watchDevice(f.bertID, bert2, false)

	checkAnswer(t, f.send("DELETE", "/users/"+f.bertID.String(), "", f.carl), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", "/users/"+unknownUserID, "", f.anna), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", "/users/"+f.annaID.String(), "", f.anna), 409, errcode.LastAdministrator)
	f.quiet(t)
	expectEnded(t, "bert", f.bertSub, false)

	checkAnswer(t, f.send("DELETE", "/users/"+f.bertID.String(), "", f.anna), 204, "")
	expect(t, "anna (administrator)", f.annaSub, deleted(events.ResourceUser, f.bertID), changed(events.ResourceUserGroup, f.defaultGroupID()))
	expect(t, "carl (unrelated)", f.carlSub)
	expectEnded(t, "bert's first session", f.bertSub, true)
	expectEnded(t, "bert's second session", bert2Sub, true)
	expectEnded(t, "anna", f.annaSub, false)
	expectEnded(t, "carl", f.carlSub, false)
}

// Verifies: CON-APP-002 (Stream ends with the session), FR-AUTH-005 for
// logout: the current session's streams end, another session's stay open,
// and a stream opened for the ended session right afterwards is ended at
// once
func TestLogoutEndsTheSessionsStreams(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	bert2, _ := f.signIn("bert", "bert password", "")
	bert2Sub := f.watchDevice(f.bertID, bert2, false)
	ended := f.sessionOf(f.bert)

	checkAnswer(t, f.post("/auth/logout", f.bert.cookies()), 204, "")
	expectEnded(t, "the signed-out session", f.bertSub, true)
	expectEnded(t, "bert's other session", bert2Sub, false)
	expectEnded(t, "carl", f.carlSub, false)
	expectEnded(t, "a stream opened after the end", f.watch(f.bertID, ended, false), true)
}

// Verifies: CON-APP-002 (Stream ends with the session), FR-AUTH-007 for
// changeMyPassword: the other sessions' streams end, the caller's own
// stays open; a wrong current password ends none
func TestChangeMyPasswordEndsOtherSessionsStreams(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	bert2, _ := f.signIn("bert", "bert password", "")
	bert2Sub := f.watchDevice(f.bertID, bert2, false)

	checkAnswer(t, f.send("POST", "/me/password", passwordChange("wrong password", "new-password"), f.bert), 403, errcode.WrongPassword)
	expectEnded(t, "bert's other session", bert2Sub, false)

	checkAnswer(t, f.send("POST", "/me/password", passwordChange("bert password", "new-password"), f.bert), 204, "")
	expectEnded(t, "bert's other session", bert2Sub, true)
	expectEnded(t, "the caller's session", f.bertSub, false)
	expectEnded(t, "carl", f.carlSub, false)
}
