package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/logstore"
)

func logsServer(base string) *appServer {
	return &appServer{monitor: NewMonitor(MonitorOptions{Logs: logstore.New(base)}), now: time.Now}
}

// Verifies: FR-OPS-008 (a log store that fails takes only the logs away)
func TestLogsWithAndWithoutTheirStore(t *testing.T) {
	answer := `{"_time":"2026-12-30T12:00:00.000000007Z","_msg":"hello","source":"server","level":"info"}`
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) }))
	defer store.Close()
	page := func(s *appServer) appapi.LogPage {
		r, err := s.GetLogs(t.Context(), appapi.GetLogsRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		return r.(jsonOK).body.(appapi.LogPage)
	}
	s := logsServer(store.URL)
	if got := page(s); !got.Available || len(got.Items) != 1 || got.Items[0].Cursor != "2026-12-30T12:00:00.000000007Z" || got.Items[0].SpeakerId != nil {
		t.Errorf("with a store: %+v", got)
	}
	if got := s.monitor.state(t.Context(), appapi.Hour); got.Logs == nil || !*got.Logs {
		t.Errorf("the overview says logs %v", got.Logs)
	}
	answer = "no JSON"
	if got := page(s); got.Available || got.Items == nil || len(got.Items) != 0 {
		t.Errorf("with a broken store: %+v", got)
	}
	if got := page(logsServer("")); got.Available || got.Items == nil {
		t.Errorf("without a store: %+v", got)
	}
	r, err := s.GetLogCounts(t.Context(), appapi.GetLogCountsRequestObject{})
	if counts := r.(jsonOK).body.(appapi.LogCounts); err != nil || counts.Available || counts.StepSeconds != 60 {
		t.Errorf("counts of a broken store: %+v, %v", counts, err)
	}
	store.Close()
	if got := s.monitor.state(t.Context(), appapi.Hour); got.Logs == nil || *got.Logs {
		t.Errorf("the overview says logs %v while the store is off", got.Logs)
	}
}

// Verifies: FR-OPS-008, NFR-SEC-004
func TestLogFiltersTakeKnownValuesOnly(t *testing.T) {
	bad := func(change func(*appapi.GetLogsParams)) bool {
		var p appapi.GetLogsParams
		change(&p)
		_, _, ok := logQuery(p, time.Now())
		return !ok
	}
	src, level, rng, zero, cursor := appapi.LogSource("x"), appapi.LogLevel("x"), appapi.MonitoringRange("x"), 0, "x"
	for i, wrong := range []bool{
		bad(func(p *appapi.GetLogsParams) { p.Source = &src }), bad(func(p *appapi.GetLogsParams) { p.Level = &level }),
		bad(func(p *appapi.GetLogsParams) { p.Range = &rng }), bad(func(p *appapi.GetLogsParams) { p.Limit = &zero }),
		bad(func(p *appapi.GetLogsParams) { p.Before = &cursor }),
	} {
		if !wrong {
			t.Errorf("case %d is taken", i)
		}
	}
	if bad(func(*appapi.GetLogsParams) {}) {
		t.Error("no filter at all is refused")
	}
}

// Verifies: FR-OPS-008 (gaps stay gaps, and the course ends with the state now)
func TestSpeakerCoursesHaveEveryAdoptedSpeakerOnly(t *testing.T) {
	a, b, gone := uuid.MustParse("00000000-0000-7000-8000-000000000001"), uuid.MustParse("00000000-0000-7000-8000-000000000002"), uuid.New()
	got := speakerCourses(map[uuid.UUID]bool{b: true, a: false}, map[string][]float64{a.String(): {1, 0.5, 1}, gone.String(): {1, 1, 1}}, 3)
	if len(got) != 2 || got[0].SpeakerId != a || *got[0].Values[1] != 0.5 || *got[0].Values[2] != 0 {
		t.Fatalf("courses %+v", got)
	}
	if v := got[1].Values; v[0] != nil || v[1] != nil || *v[2] != 1 {
		t.Errorf("a speaker without a course: %v", v)
	}
	m := NewMonitor(MonitorOptions{DataDir: t.TempDir()})
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))
	if !strings.Contains(rec.Body.String(), "motif_host_memory_bytes ") {
		t.Errorf("no numbers of the machine: %s", rec.Body)
	}
}
