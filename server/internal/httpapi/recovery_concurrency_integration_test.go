//go:build integration

package httpapi

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Verifies: NFR-AUTH-005 (a successful recovery clears the failure streak:
// after five failed logins pause the username, a recovery through an
// administrator's link succeeds despite the pause and the next login is
// evaluated, not refused with 429)
func TestLinkRecoveryClearsThrottle(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("admin", "admin-password", true, nil)
	admin, _ := f.signIn("admin", "admin-password", "")
	acct := f.signedUp(admin, "Anna", "old-password")
	for range auth.ThrottleFailures {
		checkAnswer(t, f.login("anna", "wrong-password", ""), 401, errcode.InvalidCredentials)
	}
	checkAnswer(t, f.login("Anna", "old-password", ""), 429, errcode.Throttled)

	_, token := f.issueLink(admin, acct.User)
	resetCodeOf(t, f.recoverWithLink(token, "new-password")) // a pause does not block the link
	checkAnswer(t, f.login("ANNA", "wrong-password", ""), 401, errcode.InvalidCredentials)
	f.signIn("anna", "new-password", "")
}
