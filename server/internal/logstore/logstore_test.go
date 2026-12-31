package logstore

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var (
	speaker = uuid.MustParse("01a2c626-04d8-7dcc-ad53-52bac1922ed3")
	noon    = time.Date(2026, 12, 30, 12, 0, 0, 5, time.UTC)
)

// fake answers every question with the answer and keeps the last one.
func fake(t *testing.T, answer string) (s *Store, asked *url.Values, path *string) {
	asked, path = new(url.Values), new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*asked, *path = r.PostForm, r.URL.Path
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL + "/"), asked, path
}

// Verifies: FR-OPS-008, NFR-SEC-004 (what a user types stays a quoted word)
func TestAQueryKeepsWhatIsTypedInQuotes(t *testing.T) {
	for _, c := range []struct {
		q    Query
		want string
	}{
		{Query{}, "*"},
		{Query{Level: "debug"}, "*"},
		{Query{Level: "warning", Source: "audio", From: noon}, `_time:>=2026-12-30T12:00:00.000000005Z {source="audio"} level:in(warning,error)`},
		{Query{Source: "server", Speaker: speaker, Before: noon}, `_time:<2026-12-30T12:00:00.000000005Z {speaker="` + speaker.String() + `"}`},
		{Query{Search: `a" or *`}, `(_msg:~"(?i)a\"" or component:~"(?i)a\"" or details:~"(?i)a\"") (_msg:~"(?i)or" or component:~"(?i)or" or details:~"(?i)or") (_msg:~"(?i)\\*" or component:~"(?i)\\*" or details:~"(?i)\\*")`},
	} {
		if got := c.q.logsQL(); got != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.q, got, c.want)
		}
	}
}

// Verifies: FR-OPS-008, NFR-OPS-002 (newest first, one page, no secrets)
func TestReadSortsCutsAndRedacts(t *testing.T) {
	line := `{"_time":"2026-12-30T12:00:0%dZ","_msg":"%s","source":"%s","speaker":"%s","level":"info"}` + "\n"
	s, asked, _ := fake(t, fmt.Sprintf(line, 1, "old", "server", "")+
		fmt.Sprintf(line, 3, "password=hunter2", "speaker", speaker)+
		fmt.Sprintf(line, 4, "no speaker", "speaker", "../x")+
		fmt.Sprintf(line, 2, "between", "database", ""))
	lines, more, err := s.Read(t.Context(), Query{}, 2)
	if err != nil || !more || len(lines) != 2 || asked.Get("limit") != "3" {
		t.Fatalf("%v lines, more %v, %v, asked %v", lines, more, err, asked)
	}
	if lines[0].Speaker != speaker || strings.Contains(lines[0].Text, "hunter2") || lines[1].Text != "between" || lines[1].Speaker != uuid.Nil {
		t.Errorf("lines %+v", lines)
	}
}

// Verifies: FR-OPS-008
func TestCountsPutHitsOnTheSteps(t *testing.T) {
	from := noon.Truncate(time.Hour)
	hit := `{"fields":{"source":"%s","speaker":"%s","level":"%s"},"timestamps":["2026-12-30T11:00:00Z","2026-12-30T12:00:00Z","2026-12-30T12:02:00Z","2026-12-30T12:03:00Z"],"values":[9,1,2,9]}`
	s, _, _ := fake(t, `{"hits":[`+fmt.Sprintf(hit, "speaker", speaker, "error")+","+fmt.Sprintf(hit, "audio", "", "error")+","+fmt.Sprintf(hit, "audio", "", "warning")+"]}")
	got, err := s.Counts(t.Context(), from, time.Minute, 3)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	want := []int{1, 0, 2}
	if got[0].Source != "audio" || !slices.Equal(got[0].Warnings, want) || !slices.Equal(got[0].Errors, want) {
		t.Errorf("part %+v", got[0])
	}
	if got[1].Speaker != speaker || !slices.Equal(got[1].Warnings, []int{0, 0, 0}) || !slices.Equal(got[1].Errors, want) {
		t.Errorf("speaker %+v", got[1])
	}
}

// Verifies: FR-OPS-008 (a removed speaker leaves no lines, and only its own go)
func TestDeleteSpeakerNamesOneSpeaker(t *testing.T) {
	s, asked, path := fake(t, "{}")
	if err := s.DeleteSpeaker(t.Context(), speaker); err != nil || *path != "/delete/run_task" || asked.Get("filter") != `{speaker="`+speaker.String()+`"}` {
		t.Errorf("%v, asked %s %v", err, *path, asked)
	}
	if New("") != nil {
		t.Error("a store without an address")
	}
	if err := (*Store)(nil).DeleteSpeaker(t.Context(), speaker); err != nil {
		t.Errorf("without a store: %v", err)
	}
}
