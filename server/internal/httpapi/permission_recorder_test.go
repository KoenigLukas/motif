package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// The permission recorder notes the App API denials that the test helper do
// sees, by operationId, for the permission meta-test (NFR-PERM-001). Requests
// that do not go through do (a hand-built request, a Client API call) are not
// recorded. Three denials are told apart:
//
//   - permUnauth: 401 (no or invalid session);
//   - permForbidden, permNotFound: 403 or 404 answered to a signed-in caller
//     who is not an administrator. The recorder finds out who the caller is
//     by asking getMe with the same cookie right after the denial, so a
//     denial of an administrator, of a caller without a session or of a
//     server without a session store never counts.
//
// 403 origin_rejected is not an authorization decision and is not counted.
// Denials of exempt operations (public and node-side, permExempt) are not
// recorded at all, so they never trigger the getMe probe.
const (
	permUnauth    = "401"
	permForbidden = "403"
	permNotFound  = "404"
)

var (
	permRecMu sync.Mutex
	// permRecDenials maps an operationId to the denials it answered.
	permRecDenials = map[string]map[string]bool{}
	// permRecPaused stops recording while a test uses a server whose
	// handlers are not the real ones.
	permRecPaused bool
)

// permRecPause stops the recorder until the end of the test.
func permRecPause(t *testing.T) {
	permRecMu.Lock()
	permRecPaused = true
	permRecMu.Unlock()
	t.Cleanup(func() {
		permRecMu.Lock()
		permRecPaused = false
		permRecMu.Unlock()
	})
}

// permRecord records resp, the answer c got to req, when it is a denial of an
// App API operation. It leaves resp.Body readable.
func permRecord(t *testing.T, c *http.Client, req *http.Request, resp *http.Response) {
	var kind string
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		kind = permUnauth
	case http.StatusForbidden:
		kind = permForbidden
	case http.StatusNotFound:
		kind = permNotFound
	default:
		return
	}
	permRecMu.Lock()
	paused := permRecPaused
	permRecMu.Unlock()
	if paused {
		return
	}
	// Paths outside the App API and unknown operations are not recorded.
	x, err := contracttest.Load(t, "app-api.yaml").Route(req)
	if err != nil {
		return
	}
	if kind == permForbidden {
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
		var e struct {
			Error struct{ Code string } `json:"error"`
		}
		if json.Unmarshal(body, &e) != nil || e.Error.Code == "origin_rejected" {
			return
		}
	}
	id := x.Operation()
	// An exempt operation needs no denial test, so its denial is not
	// recorded and does not cost a getMe probe (A4.8 review minor).
	if permExempt(permRuleKind(id)) {
		return
	}
	if kind != permUnauth && !permCallerIsStandardUser(t, c, req) {
		return
	}
	permRecMu.Lock()
	defer permRecMu.Unlock()
	if permRecDenials[id] == nil {
		permRecDenials[id] = map[string]bool{}
	}
	permRecDenials[id][kind] = true
}

// permRuleKind returns the authorization kind of App API operation id, ""
// when it has none.
func permRuleKind(id string) string {
	for _, op := range operations.App.Operations {
		if op.ID == id && op.Authorization != nil {
			return op.Authorization.Kind
		}
	}
	return ""
}

// permExempt reports whether operations of the authorization kind need no
// denial test: public and node-side operations.
func permExempt(kind string) bool {
	return slices.Contains([]string{"public", "node", "node_key", "node_key_adopted"}, kind)
}

// permCallerIsStandardUser reports whether the cookie of req belongs to a
// signed-in user who is not an administrator, by asking getMe.
func permCallerIsStandardUser(t *testing.T, c *http.Client, req *http.Request) bool {
	cookie := req.Header.Get("Cookie")
	if cookie == "" {
		return false
	}
	probe, err := http.NewRequestWithContext(req.Context(), http.MethodGet, req.URL.Scheme+"://"+req.URL.Host+"/api/v1/me", nil) //nolint:gosec // test: the URL is the test server's own
	if err != nil {
		return false
	}
	probe.Header.Set("Cookie", cookie)
	// The probe skips the contract validation: a test server may not
	// implement getMe, and its answer is then no proof of anything.
	pc := c
	if vt, ok := c.Transport.(*contracttest.CheckedTransport); ok {
		pc = &http.Client{Transport: vt.Base, CheckRedirect: c.CheckRedirect}
	}
	resp, err := pc.Do(probe) //nolint:gosec // test: the URL is the test server's own
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var me struct {
		IsAdmin *bool `json:"isAdmin"`
	}
	if json.NewDecoder(resp.Body).Decode(&me) != nil || me.IsAdmin == nil {
		t.Errorf("permission recorder: getMe answered without isAdmin")
		return false
	}
	return !*me.IsAdmin
}

// permMissing returns, sorted, a line for every implemented App API operation
// that has no denial test by the rule of NFR-PERM-001: an operation that
// needs a right needs a denial of a signed-in standard user (403, or 404 where
// the rule hides the object); only an operation open to every signed-in user
// is satisfied by a 401. Public and node-side operations are exempt.
func permMissing(implemented map[string]bool, denials map[string]map[string]bool) []string {
	var missing []string
	for _, op := range operations.App.Operations {
		kind := ""
		if op.Authorization != nil {
			kind = op.Authorization.Kind
		}
		// The router evaluates an item rule before it answers an operation
		// without a handler yet, so those operations need their denials too.
		_, routed := itemRules[kind]
		if !implemented[op.ID] && !routed {
			continue
		}
		seen := denials[op.ID]
		var want string
		switch {
		case permExempt(kind):
			continue
		case kind == "manage:library":
			// Both outcomes of D-176: no Use is 404, Use without Manage 403.
			if seen[permForbidden] && seen[permNotFound] {
				continue
			}
			want = "404 without Use and 403 with Use only, for a signed-in non-administrator"
		case kind == "use:library":
			if seen[permNotFound] {
				continue
			}
			want = "404 for a signed-in non-administrator without Use"
		case kind == "authenticated" || kind == "refresh":
			if seen[permUnauth] {
				continue
			}
			want = "401"
		case kind == "custom" || kind == "self_or_admin" || strings.HasPrefix(kind, "use:") || strings.HasPrefix(kind, "manage:"):
			if seen[permForbidden] || seen[permNotFound] {
				continue
			}
			want = "403 or 404 for a signed-in non-administrator"
		default: // admin, library_browse and any other right
			if seen[permForbidden] {
				continue
			}
			want = "403 for a signed-in non-administrator"
		}
		missing = append(missing, fmt.Sprintf("%s (%s): no request without the required right was answered %s", op.ID, kind, want))
	}
	sort.Strings(missing)
	return missing
}

// Verifies: NFR-PERM-001, CON-OPS-005 (Operation without a denial test: the
// permission meta-test fails and names the operation)
func TestPermMissingNamesOperationsWithoutDenialTest(t *testing.T) {
	all := map[string]bool{}
	for id := range appImplemented {
		all[id] = true
	}
	// Nothing recorded: every non-public operation is named.
	got := permMissing(all, nil)
	for _, id := range []string{"getMe", "listUsers", "listRooms", "changeRoomMembers"} {
		if !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, id+" (") }) {
			t.Errorf("%s not named without any denial: %v", id, got)
		}
	}
	// A 401 satisfies authenticated, not an admin rule; a standard user's
	// 403 satisfies an admin rule.
	got = permMissing(all, map[string]map[string]bool{
		"getMe":     {permUnauth: true},
		"listUsers": {permUnauth: true},
	})
	if slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "getMe (") }) {
		t.Errorf("getMe named despite a 401: %v", got)
	}
	if !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "listUsers (") }) {
		t.Errorf("listUsers not named with only a 401: %v", got)
	}
	got = permMissing(all, map[string]map[string]bool{"listUsers": {permForbidden: true}})
	if slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "listUsers (") }) {
		t.Errorf("listUsers named despite a 403: %v", got)
	}

	// The recorder skips exempt operations before its getMe probe.
	if k := permRuleKind("login"); !permExempt(k) {
		t.Errorf("login kind %q not exempt", k)
	}
	if k := permRuleKind("getMe"); k != "authenticated" || permExempt(k) {
		t.Errorf("getMe kind %q, exempt %v", k, permExempt(k))
	}

	// Library rules (D-176), also for operations without a handler yet: a
	// manage:library operation needs both a 404 and a 403, use:library a 404.
	named := func(got []string, id string) bool {
		return slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, id+" (") })
	}
	got = permMissing(map[string]bool{}, map[string]map[string]bool{
		"deleteLibraryItem": {permForbidden: true},
		"getLibraryCover":   {permForbidden: true},
		"uploadLibraryFile": {permForbidden: true, permNotFound: true},
	})
	for id, want := range map[string]bool{"deleteLibraryItem": true, "getLibraryCover": true, "uploadLibraryFile": false, "createLibraryFolder": true, "setLibraryFolderOrder": true, "listUsers": false} {
		if named(got, id) != want {
			t.Errorf("%s named = %v, want %v: %v", id, !want, want, got)
		}
	}
}
