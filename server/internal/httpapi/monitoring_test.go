package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/metrics"
)

func getMonitoring(t *testing.T, f *streamFixture, token, query string) (int, appapi.Monitoring) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.srv.URL+"/api/v1/admin/monitoring"+query, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.AccessCookieName, Value: token}) // #nosec G124 -- a cookie a browser sends has no attributes.
	resp, err := f.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out appapi.Monitoring
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, out
}

// Verifies: FR-OPS-008, FR-PERM-004 (the state needs no store, and only an
// administrator reads it)
func TestMonitoringWithoutAStore(t *testing.T) {
	f := newStreamFixture(t, streamOptions{})
	if code, _ := getMonitoring(t, f, aliceAccess, ""); code != http.StatusForbidden {
		t.Errorf("standard user: %d, want 403", code)
	}
	code, got := getMonitoring(t, f, adminAccess, "?range=day")
	if code != http.StatusOK || got.Range != appapi.Day || got.History || len(got.Series) != 0 {
		t.Fatalf("answer %d %+v", code, got)
	}
	// The refused request before this one is counted; the test has no database.
	if got.Server.MemoryBytes <= 0 || got.Requests.Count != 1 || got.Requests.MedianMs == nil || got.Database.Reachable {
		t.Errorf("state %+v", got)
	}
}

// Verifies: FR-OPS-008 (a store that fails takes only the charts away)
func TestMonitoringWithAStore(t *testing.T) {
	answer := `{"status":"success","data":{"result":[]}}`
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) }))
	defer store.Close()
	m := NewMonitor(MonitorOptions{Store: metrics.NewStore(store.URL)})
	got := m.state(t.Context(), appapi.Week)
	if !got.History || len(got.Series) != 9 || len(got.Series[0].Values) != 85 || got.Series[0].Values[0] != nil {
		t.Errorf("with a store: %+v", got)
	}
	if last := got.Series[0].Values[84]; last == nil || *last != *rounded(float64(got.Server.MemoryBytes)) {
		t.Errorf("the memory chart ends at %v, not at the current %d", last, got.Server.MemoryBytes)
	}
	answer = "no JSON"
	if got = m.state(t.Context(), appapi.Hour); got.History || len(got.Series) != 0 {
		t.Errorf("with a broken store: %+v", got)
	}
}

// Verifies: NFR-OPS-001 (the browser listener does not serve the numbers, and
// their own listener serves nothing else)
func TestMetricsAreOnTheirOwnListenerOnly(t *testing.T) {
	f := newStreamFixture(t, streamOptions{})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, f.srv.URL+"/metrics", http.NoBody)
	resp, err := f.raw.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(body), "motif_") {
		t.Error("the browser listener serves the numbers")
	}
	m := NewMonitor(MonitorOptions{})
	for path, want := range map[string]int{"/metrics": http.StatusOK, "/": http.StatusNotFound, "/api/v1/me": http.StatusNotFound} {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
		if want == http.StatusOK && !strings.Contains(rec.Body.String(), "motif_database_up 0\n") {
			t.Errorf("%s: %s", path, rec.Body)
		}
	}
}
