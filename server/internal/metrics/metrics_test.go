package metrics

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeClock struct{ at time.Time }

func (c *fakeClock) now() time.Time { return c.at }

func newFake() (*Metrics, *fakeClock) {
	c := &fakeClock{at: time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)}
	return New(c.now), c
}

// Verifies: FR-OPS-008, NFR-OPS-002
func TestCountersInTheTextFormat(t *testing.T) {
	m, _ := newFake()
	m.Request("app", "listRooms", 200, 4*time.Millisecond, false)
	m.Request("app", "listRooms", 200, 20*time.Second, false)
	m.Request("app", "streamEvents", 200, time.Hour, true)
	m.Request("client", "sendHeartbeat", 503, time.Millisecond, false)
	m.NodeCallFailed("timeout")
	m.SongStarted()
	m.SongsFailed(2)
	var text Text
	m.WriteCounters(&text)
	text.Family("x", "gauge", "one\ntwo")
	text.Sample("x", 1.5, "l", "a\"b\\c\n")
	out := string(text.Bytes())
	for _, want := range []string{
		"# TYPE motif_http_requests_total counter\n",
		`motif_http_requests_total{api="app",operation="listRooms",class="2xx"} 2` + "\n",
		`motif_http_requests_total{api="app",operation="streamEvents",class="2xx"} 1` + "\n",
		`motif_http_requests_total{api="client",operation="sendHeartbeat",class="5xx"} 1` + "\n",
		`motif_http_request_duration_seconds_bucket{api="app",le="0.0025"} 0` + "\n",
		`motif_http_request_duration_seconds_bucket{api="app",le="0.005"} 1` + "\n",
		`motif_http_request_duration_seconds_bucket{api="app",le="10"} 1` + "\n",
		`motif_http_request_duration_seconds_bucket{api="app",le="+Inf"} 2` + "\n",
		`motif_http_request_duration_seconds_count{api="app"} 2` + "\n",
		`motif_http_request_duration_seconds_bucket{api="client",le="0.001"} 1` + "\n",
		`motif_node_call_failures_total{kind="timeout"} 1` + "\n",
		"motif_songs_started_total 1\n", "motif_songs_failed_total 2\n",
		"# HELP x one\\ntwo\n", `x{l="a\"b\\c\n"} 1.5` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, `motif_http_operation_seconds_total{api="app",operation="streamEvents"`) {
		t.Error("a stream has a duration")
	}
}

// Verifies: FR-OPS-008
func TestRecentRequestsForgetAfterFiveMinutes(t *testing.T) {
	m, c := newFake()
	m.Request("app", "old", 500, time.Second, false)
	c.at = c.at.Add(Recent + time.Second)
	if got := m.RecentRequests(); got != (RecentRequests{}) {
		t.Errorf("after five minutes: %+v", got)
	}
	for i := range recentMax + 100 { // more than the ring holds
		m.Request("app", "x", 200, time.Duration(i%100+1)*time.Millisecond, false)
	}
	m.Request("app", "x", 503, 50*time.Millisecond, false)
	got := m.RecentRequests()
	if got.Count != recentMax || got.Failed != 1 || got.Median < 49*time.Millisecond || got.Median > 52*time.Millisecond || got.P95 < 94*time.Millisecond || got.P95 > 97*time.Millisecond {
		t.Errorf("full ring: %+v", got)
	}
}

// Verifies: FR-OPS-008
func TestCPUPercentBetweenTwoReads(t *testing.T) {
	m, c := newFake()
	if _, known := m.CPUPercent(Process{CPUSeconds: 10}); known {
		t.Error("known after one read")
	}
	c.at = c.at.Add(10 * time.Second)
	if v, known := m.CPUPercent(Process{CPUSeconds: 12.5}); !known || v != 25 {
		t.Errorf("got %v %v, want 25", v, known)
	}
	if got := cpuSeconds("7 (a ) b) S 1 2 3 4 5 6 7 8 9 10 150 50 0 0"); got != 2 {
		t.Errorf("cpuSeconds = %v, want 2", got)
	}
}

// Verifies: FR-OPS-008
func TestHistoryPutsPointsOnTheSteps(t *testing.T) {
	now := time.Unix(1_800_000_030, 0)
	answer := `{"status":"success","data":{"result":[{"metric":{"speaker":"s1"},"values":[[1799996400,"1.5"],[1799996520,"NaN"],[1800000000,"3"]]}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" || r.URL.Query().Get("start") != "1799996400" || r.URL.Query().Get("step") != "60s" {
			t.Errorf("asked %s", r.URL)
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	step := Step{Range: time.Hour, Step: time.Minute}
	got, speakers, err := NewStore(srv.URL+"/").History(t.Context(), now, step)
	if err != nil || len(got) != len(queries) {
		t.Fatalf("got %d series, %v", len(got), err)
	}
	for _, v := range [][]float64{got[0].Values, speakers["s1"]} {
		if len(v) != 61 || v[0] != 1.5 || v[60] != 3 || !math.IsNaN(v[1]) || !math.IsNaN(v[2]) {
			t.Errorf("values %v", v)
		}
	}
	answer = `{"status":"error"}`
	if _, _, err := NewStore(srv.URL).History(t.Context(), now, step); err == nil {
		t.Error("a refused query gave a course")
	}
	if NewStore("") != nil {
		t.Error("a store without an address")
	}
}
