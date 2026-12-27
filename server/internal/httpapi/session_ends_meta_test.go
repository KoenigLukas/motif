package httpapi

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// sessionEndingQueries lists every sqlc query that deletes auth_sessions or
// device_tokens rows, directly or through the ON DELETE CASCADE from users, with the place
// that signals the event hub after its commit, so the deleted sessions'
// open streams send signed_out and close (CON-APP-002, FR-AUTH-005). A new
// session-deleting query fails TestSessionEndingQueriesSignalTheHub until it
// is listed here, and it is listed only once its callers signal the hub
// (appServer.endSessions, or the cleanup job's sessionEnder).
var sessionEndingQueries = map[string]string{
	"TrimUserSessions":        "startSession (login): the evicted and idle-expired IDs it returns",
	"DeleteSession":           "logout, refreshSession (reuse or idle expiry): the session's ID",
	"DeleteUserSession":       "endMySession: the ended session's ID",
	"DeleteOtherUserSessions": "endMyOtherSessions, changeMyPassword: the IDs it returns",
	"DeleteAllUserAccess":     "endUserSessions, both recoveries, deleteUser, deleteMyAccount: the IDs it returns",
	"TrimUserDeviceTokens":    "createDeviceToken: the evicted IDs it returns",
	"DeleteUserDeviceToken":   "revokeMyDeviceToken, revokeCurrentDeviceToken: the token's ID",
	"DeleteUserAccount":       "deleteUser, deleteMyAccount (deleteAccount): DeleteAllUserAccess runs first in the same transaction under the account's FOR UPDATE lock, so the cascade deletes no session or device token",
	"DeleteIdleSessions":      "server.runSessionCleanup: the IDs it returns",
}

// deletesSessions matches a statement that deletes or truncates
// auth_sessions, device_tokens or users (whose sessions and tokens cascade
// away), with an optional ONLY, schema and quotes.
var deletesSessions = regexp.MustCompile(`(?is)\bDELETE\s+FROM\s+(ONLY\s+)?("?\w+"?\.)?"?(auth_sessions|device_tokens|users)\b` +
	`|\bTRUNCATE\s+(TABLE\s+)?(ONLY\s+)?(("?\w+"?\.)?"?\w+"?\s*,\s*)*("?\w+"?\.)?"?(auth_sessions|device_tokens|users)\b`)

var queryName = regexp.MustCompile(`(?m)^--\s*name:\s*(\w+)\s+:\w+`)

// Verifies: CON-APP-002 (Stream ends with the session): every query that
// ends sessions is wired to the event hub.
func TestSessionEndingQueriesSignalTheHub(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("query files: %v, %v", files, err)
	}
	var found []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		marks := queryName.FindAllStringSubmatchIndex(src, -1)
		for i, m := range marks {
			end := len(src)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			if deletesSessions.MatchString(stripSQLComments(src[m[1]:end])) {
				found = append(found, src[m[2]:m[3]])
			}
		}
	}
	for _, name := range found {
		if _, ok := sessionEndingQueries[name]; !ok {
			t.Errorf("query %s deletes sessions but is not in sessionEndingQueries: signal the event hub with the deleted session IDs after its commit, then list it", name)
		}
	}
	for name := range sessionEndingQueries {
		if !slices.Contains(found, name) {
			t.Errorf("sessionEndingQueries lists %s, which no longer deletes sessions (or no longer exists)", name)
		}
	}
}

// Verifies: CON-APP-002 (Stream ends with the session): no Go code of the
// module deletes sessions with its own SQL, past the listed sqlc queries.
// Tests and the sqlc output (internal/store/db) are left out.
func TestNoSessionDeletingSQLInGoCode(t *testing.T) {
	root, err := os.OpenRoot(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	module := root.FS()
	scanned := 0
	err = fs.WalkDir(module, ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (path == "internal/store/db" || d.Name() == "node_modules"):
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		raw, err := fs.ReadFile(module, path)
		if err != nil {
			return err
		}
		scanned++
		if loc := deletesSessions.FindIndex(raw); loc != nil {
			t.Errorf("%s deletes sessions with its own SQL (%q): use a query in server/queries/, signal the event hub and list it in sessionEndingQueries", path, raw[loc[0]:loc[1]])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 10 {
		t.Fatalf("scanned %d Go files, want the whole module", scanned)
	}
}

// stripSQLComments drops -- line comments.
func stripSQLComments(sql string) string {
	var b strings.Builder
	for line := range strings.Lines(sql) {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i] + "\n"
		}
		b.WriteString(line)
	}
	return b.String()
}
