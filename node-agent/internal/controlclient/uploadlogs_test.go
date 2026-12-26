package controlclient

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
)

func replyRetry(status int, retry, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// Verifies: FR-OPS-013, FR-OPS-014, NFR-OPS-002 (uploadNodeLogs sends a
// LogBatch with the bearer credential; 413 and 429 are typed, 429 carries
// Retry-After; no error holds the credential)
func TestUploadLogs(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	at := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	lines := []LogLine{
		{LoggedAt: at, Level: common.Info, Text: "hello"},
		{LoggedAt: at.Add(time.Second), Level: common.Warning, Text: "second <line>"},
	}

	ts.handle(replyRetry(http.StatusNoContent, "", ""))
	if err := c.UploadLogs(t.Context(), credential, lines); err != nil {
		t.Fatalf("UploadLogs = %v", err)
	}
	s := ts.seen()
	if s.method != http.MethodPost || s.path != "/client/v1/logs" || s.auth != "Bearer "+credential || s.contentType != "application/json" {
		t.Fatalf("request %s %s auth %q type %q", s.method, s.path, s.auth, s.contentType)
	}
	var got struct {
		Lines []map[string]any `json:"lines"`
	}
	dec := json.NewDecoder(strings.NewReader(s.body))
	if err := dec.Decode(&got); err != nil || len(got.Lines) != 2 {
		t.Fatalf("body %q: %v", s.body, err)
	}
	if got.Lines[0]["text"] != "hello" || got.Lines[0]["level"] != "info" || got.Lines[0]["loggedAt"] != "2026-11-27T12:00:00Z" ||
		got.Lines[1]["level"] != "warning" || len(got.Lines[1]) != 3 {
		t.Fatalf("lines %v", got.Lines)
	}
	// The body is exactly what logging.Line.Cost budgets for.
	cost := 0
	for _, l := range lines {
		cost += logging.Line(l).Cost()
	}
	if want := LogBatchOverhead + cost - 1; len(s.body) != want {
		t.Errorf("body %d bytes, Cost budget gives %d", len(s.body), want)
	}

	t.Run("413", func(t *testing.T) {
		ts.handle(replyRetry(http.StatusRequestEntityTooLarge, "", errBody("body_too_large")))
		err := c.UploadLogs(t.Context(), credential, lines)
		checkAPIError(t, err, 413, "body_too_large")
		if !IsTooLarge(err) {
			t.Fatalf("IsTooLarge(%v) = false", err)
		}
		if _, ok := RetryAfterOf(err); ok {
			t.Fatal("a 413 reported as rate limited")
		}
	})
	t.Run("429", func(t *testing.T) {
		for _, tt := range []struct {
			header string
			want   time.Duration
		}{{"7", 7 * time.Second}, {"", DefaultRetryAfter}, {"Wed, 21 Oct 2026 07:28:00 GMT", DefaultRetryAfter}, {"0", DefaultRetryAfter}} {
			ts.handle(replyRetry(http.StatusTooManyRequests, tt.header, errBody("rate_limited")))
			err := c.UploadLogs(t.Context(), credential, lines)
			checkAPIError(t, err, 429, "rate_limited")
			if d, ok := RetryAfterOf(err); !ok || d != tt.want {
				t.Fatalf("Retry-After %q: RetryAfterOf = %v %v, want %v", tt.header, d, ok, tt.want)
			}
			if IsTooLarge(err) {
				t.Fatal("a 429 reported as too large")
			}
		}
	})
	t.Run("errors", func(t *testing.T) {
		for _, tt := range []struct {
			status int
			code   string
			body   string
		}{
			{401, "unauthenticated", errBody("unauthenticated")},
			{404, "not_found", errBody("not_found")},
			{400, "validation_failed", errBody("validation_failed")},
			{502, "", "<html>bad gateway</html>"},
		} {
			ts.handle(replyRetry(tt.status, "", tt.body))
			err := c.UploadLogs(t.Context(), credential, lines)
			checkAPIError(t, err, tt.status, tt.code)
			if strings.Contains(err.Error(), credential) || strings.Contains(err.Error(), "hello") {
				t.Fatalf("credential or line in %q", err)
			}
		}
	})
	t.Run("no credential, no lines", func(t *testing.T) {
		hits := ts.hits.Load()
		if err := c.UploadLogs(t.Context(), "", lines); err == nil {
			t.Fatal("an upload without a credential was accepted")
		}
		if err := c.UploadLogs(t.Context(), credential, nil); err != nil {
			t.Fatalf("empty batch: %v", err)
		}
		if ts.hits.Load() != hits {
			t.Fatal("a request was sent")
		}
	})
}
