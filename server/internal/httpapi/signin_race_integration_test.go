//go:build integration

package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// gatedHasher is the real Hasher whose next Verify of one password, once
// armed, reports that it verified and then waits for release before it
// returns. It orders a sign-in against a concurrent password change.
type gatedHasher struct {
	*auth.Hasher
	mu       sync.Mutex
	password string // armed for this password; "" when not armed
	verified chan struct{}
	release  chan struct{}
}

func (g *gatedHasher) arm(password string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.password = password
	g.verified, g.release = make(chan struct{}), make(chan struct{})
}

func (g *gatedHasher) Verify(ctx context.Context, password, encoded string) (bool, bool, error) {
	match, rehash, err := g.Hasher.Verify(ctx, password, encoded)
	g.mu.Lock()
	gated := g.password != "" && g.password == password
	verified, release := g.verified, g.release
	if gated {
		g.password = ""
	}
	g.mu.Unlock()
	if gated {
		close(verified)
		select {
		case <-release:
		case <-time.After(30 * time.Second):
		}
	}
	return match, rehash, err
}

func newGatedFixture(t *testing.T, opts auth.HasherOptions) (*authFixture, *gatedHasher) {
	t.Helper()
	f := newAuthFixture(t, opts)
	g := &gatedHasher{Hasher: f.hasher}
	f.app.hasher = g // before any request
	return f, g
}

// A sign-in that verified the old password while a password change
// committed must not start a session: startSession re-checks the hash
// under the account lock. The refused attempt counts neither as a failure
// nor as a success for the per-username throttle.
//
// Verifies: FR-AUTH-007 (the old password no longer signs in after a
// change), NFR-AUTH-005 (only evaluated credential failures count)
func TestSignInRacingPasswordChangeIsRefused(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "old password", false, nil)
	device1, _ := f.signIn("anna", "old password", "")

	g.arm("old password")
	login := make(chan *http.Response, 1)
	go func() { login <- f.login("anna", "old password", "") }()
	<-g.verified // the sign-in verified the old password and waits

	// The verification of the change itself is not gated (disarmed above).
	checkAnswer(t, f.send("POST", "/me/password", passwordChange("old password", "abcdefgh"), device1), 204, "")
	close(g.release)
	checkAnswer(t, <-login, 401, errcode.InvalidCredentials)
	if n := f.sessionCount(annaID); n != 1 {
		t.Errorf("anna's sessions = %d, want only device 1", n)
	}

	// The refused attempt did not count: five failures still pause anna.
	for range auth.ThrottleFailures - 1 {
		checkAnswer(t, f.login("anna", "wrong password", ""), 401, errcode.InvalidCredentials)
	}
	f.signIn("anna", "abcdefgh", "") // clears the streak; not paused
}

// The reverse order: a password change verified the current password, a
// sign-in with that password completes, then the change commits. The new
// session is one of the "other sessions" the change ends.
//
// Verifies: FR-AUTH-007 (Password change ends other sessions)
func TestPasswordChangeEndsASessionStartedDuringIt(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "old password", false, nil)
	device1, _ := f.signIn("anna", "old password", "")

	g.arm("old password")
	change := make(chan *http.Response, 1)
	go func() {
		change <- f.send("POST", "/me/password", passwordChange("old password", "abcdefgh"), device1)
	}()
	<-g.verified // the change verified the current password and waits

	device2, _ := f.signIn("anna", "old password", "")
	checkAnswer(t, f.get("/me", device2), 200, "")
	close(g.release)
	checkAnswer(t, <-change, 204, "")

	checkAnswer(t, f.get("/me", device2), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/refresh", refresh(device2.refresh)), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", device1), 200, "")
	if n := f.sessionCount(annaID); n != 1 {
		t.Errorf("anna's sessions = %d, want only device 1", n)
	}
}
