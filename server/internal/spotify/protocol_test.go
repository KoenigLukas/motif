package spotify

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const testID = "0190a0c4-7c1e-7000-8000-000000000001"

// Verifies: FR-AUDIO-004
func TestSnapshotIsCheckedAndCleaned(t *testing.T) {
	receiver := func(fields string) string {
		return `{"soloist":{"keySet":true,"state":"ready"},"receivers":[{"id":"` + testID + `",` + fields + `}]}`
	}
	refused := map[string]string{
		"not JSON":            `{"soloist":`,
		"unknown state":       `{"soloist":{"state":"sleeping"},"receivers":[]}`,
		"no state":            `{"receivers":[]}`,
		"long version":        `{"soloist":{"state":"ready","version":"` + strings.Repeat("1", 101) + `"}}`,
		"unknown status":      receiver(`"status":"dancing"`),
		"volume above 100":    receiver(`"status":"idle","volume":101`),
		"volume below 0":      receiver(`"status":"idle","volume":-1`),
		"receiver not a UUID": strings.Replace(receiver(`"status":"idle"`), testID, "../kitchen", 1),
		"receiver without ID": `{"soloist":{"state":"none"},"receivers":[{"status":"idle"}]}`,
		"receiver twice": `{"soloist":{"state":"none"},"receivers":[{"id":"` + testID + `","status":"idle"},` +
			`{"id":"` + testID + `","status":"idle"}]}`,
		"cover not a UUID": receiver(`"status":"idle","track":{"title":"a","coverId":"x"}`),
	}
	for name, line := range refused {
		if _, err := parseSnapshot([]byte(line)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	many := Snapshot{Soloist: Soloist{State: SoloistReady}}
	for range MaxReceivers + 1 {
		many.Receivers = append(many.Receivers, Receiver{ID: uuid.New(), Status: StatusIdle})
	}
	line, err := json.Marshal(many)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseSnapshot(line); err == nil {
		t.Error("too many receivers: accepted")
	}

	tracks := map[string]struct {
		json string
		want *Track
	}{
		"text is cleaned": {`{"title":" A\u0007\u202eB ","artist":"` + strings.Repeat("x", 300) + `"}`,
			&Track{Title: "AB", Artist: strings.Repeat("x", 200)}},
		"no title":         {`{"title":"\u200b","artist":"x"}`, nil},
		"page is kept":     {`{"title":"a","url":"https://open.spotify.com/track/0123456789abcdefABCDEF"}`, &Track{Title: "a", URL: "https://open.spotify.com/track/0123456789abcdefABCDEF"}},
		"foreign link":     {`{"title":"a","url":"https://example.com/track/0123456789abcdefABCDEF"}`, &Track{Title: "a"}},
		"cover is carried": {`{"title":"a","coverId":"` + testID + `"}`, &Track{Title: "a", CoverID: uuid.MustParse(testID)}},
	}
	for name, tc := range tracks {
		s, err := parseSnapshot([]byte(receiver(`"status":"playing","volume":0,"track":` + tc.json)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := s.Receivers[0].Track
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// Verifies: FR-OPS-002
func TestKeyNeverPrints(t *testing.T) {
	const secret = "s3cret-key"
	var out strings.Builder
	holder := struct{ Key Key }{secret}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		fmt.Fprintf(&out, verb+verb, Key(secret), holder)
	}
	for _, h := range []slog.Handler{slog.NewJSONHandler(&out, nil), slog.NewTextHandler(&out, nil)} {
		slog.New(h).Info("x", "key", Key(secret), "holder", holder)
	}
	hex := fmt.Sprintf("%x", secret)
	if got := out.String(); strings.Contains(got, secret) || strings.Contains(got, hex) {
		t.Errorf("the key is in %s", got)
	}
}
