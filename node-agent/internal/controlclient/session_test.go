package controlclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

const (
	sessID = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0001"
	rtID   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0002"
	evID   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0003"
)

func mustID(t *testing.T, s string) common.Id {
	t.Helper()
	var id common.Id
	if err := id.UnmarshalText([]byte(s)); err != nil {
		t.Fatal(err)
	}
	return id
}

func binding(t *testing.T) common.SessionBinding {
	return common.SessionBinding{SessionId: mustID(t, sessID), RuntimeId: mustID(t, rtID), Incarnation: 3}
}

func grantBody(valid, renew int) string {
	b, _ := json.Marshal(map[string]any{"sessionId": sessID, "runtimeId": rtID, "incarnation": 4, "validForMs": valid, "renewWithinMs": renew})
	return string(b)
}

// Verifies: NFR-AUDIO-006, FR-PLAY-002 (renewPlaybackAuthority sends the
// session and runtime with the bearer credential and returns the grant,
// clamped to 35 s and 10 s)
func TestRenewAuthority(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)

	ts.handle(reply(http.StatusOK, grantBody(30000, 10000)))
	g, err := c.RenewAuthority(t.Context(), credential, b)
	if err != nil {
		t.Fatal(err)
	}
	s := ts.seen()
	if s.method != http.MethodPost || s.path != "/client/v1/playback-authority" || s.auth != "Bearer "+credential || s.contentType != "application/json" {
		t.Fatalf("request %s %s auth %q type %q", s.method, s.path, s.auth, s.contentType)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.body), &body); err != nil || len(body) != 2 || body["sessionId"] != sessID || body["runtimeId"] != rtID {
		t.Fatalf("body %q: %v", s.body, err)
	}
	if g.ValidFor != 30*time.Second || g.RenewWithin != 10*time.Second || g.Binding.Incarnation != 4 ||
		g.Binding.SessionId != b.SessionId || g.Binding.RuntimeId != b.RuntimeId {
		t.Fatalf("grant %+v", g)
	}

	t.Run("clamped", func(t *testing.T) {
		ts.handle(reply(http.StatusOK, grantBody(3_600_000, 600_000)))
		g, err := c.RenewAuthority(t.Context(), credential, b)
		if err != nil || g.ValidFor != 35*time.Second || g.RenewWithin != 10*time.Second {
			t.Fatalf("grant %+v, %v", g, err)
		}
	})
	t.Run("zero grant", func(t *testing.T) {
		ts.handle(reply(http.StatusOK, grantBody(0, 0)))
		if _, err := c.RenewAuthority(t.Context(), credential, b); err == nil || IsSessionNotActive(err) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("negative incarnation", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{"sessionId": sessID, "runtimeId": rtID, "incarnation": -1, "validForMs": 1000, "renewWithinMs": 1000})
		ts.handle(reply(http.StatusOK, string(raw)))
		_, err := c.RenewAuthority(t.Context(), credential, b)
		if err == nil || IsSessionNotActive(err) || !strings.Contains(err.Error(), "negative incarnation") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("grant for another session or runtime is not accepted", func(t *testing.T) {
		const other = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0009"
		for name, body := range map[string]map[string]any{
			"session": {"sessionId": other, "runtimeId": rtID},
			"runtime": {"sessionId": sessID, "runtimeId": other},
		} {
			body["incarnation"], body["validForMs"], body["renewWithinMs"] = 4, 30000, 10000
			raw, _ := json.Marshal(body)
			ts.handle(reply(http.StatusOK, string(raw)))
			g, err := c.RenewAuthority(t.Context(), credential, b)
			if err == nil || IsSessionNotActive(err) || g != (AuthorityGrant{}) {
				t.Fatalf("%s: grant %+v, err = %v", name, g, err)
			}
		}
	})
	t.Run("409 session_not_active is authoritative", func(t *testing.T) {
		ts.handle(reply(http.StatusConflict, errBody("session_not_active")))
		_, err := c.RenewAuthority(t.Context(), credential, b)
		if !errors.Is(err, ErrSessionNotActive) || !IsSessionNotActive(err) {
			t.Fatalf("err = %v", err)
		}
		checkAPIError(t, err, 409, "session_not_active")
	})
	t.Run("409 other code is not", func(t *testing.T) {
		ts.handle(reply(http.StatusConflict, errBody("other")))
		_, err := c.RenewAuthority(t.Context(), credential, b)
		if IsSessionNotActive(err) || err == nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("non-authoritative", func(t *testing.T) {
		for _, st := range []int{500, 502, 503, 401, 403, 400, 404} {
			ts.handle(reply(st, errBody("x")))
			_, err := c.RenewAuthority(t.Context(), credential, b)
			if err == nil || IsSessionNotActive(err) {
				t.Fatalf("status %d: err = %v", st, err)
			}
			checkAPIError(t, err, st, "x")
		}
		ts.handle(reply(http.StatusUnauthorized, errBody(CodeUnauthenticated)))
		_, err := c.RenewAuthority(t.Context(), credential, b)
		if !IsUnauthorized(err) || IsSessionNotActive(err) {
			t.Fatalf("401: err = %v", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		ts.handle(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		})
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := c.RenewAuthority(ctx, credential, b)
		if err == nil || IsSessionNotActive(err) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("transport", func(t *testing.T) {
		ts.Close()
		_, err := c.RenewAuthority(t.Context(), credential, b)
		if err == nil || IsSessionNotActive(err) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no credential", func(t *testing.T) {
		if _, err := c.RenewAuthority(t.Context(), "", b); err == nil {
			t.Fatal("no error")
		}
	})
}

// pastDeadline is a context whose deadline has passed while its timer has not
// fired: what an answer read just after the deadline meets (BUG-080).
type pastDeadline struct{ context.Context }

func (pastDeadline) Deadline() (time.Time, bool) { return time.Now().Add(-time.Second), true }

// Verifies: NFR-AUDIO-006, NFR-PLAY-002 (BUG-080: an answer read after the
// call's deadline is a timeout, not a grant)
func TestAnswerAfterTheDeadlineIsATimeout(t *testing.T) {
	ts := newServer(t, reply(http.StatusOK, grantBody(30000, 10000)))
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	g, err := c.RenewAuthority(pastDeadline{t.Context()}, credential, binding(t))
	if !errors.Is(err, context.DeadlineExceeded) || g != (AuthorityGrant{}) {
		t.Fatalf("grant %+v, err = %v", g, err)
	}
}

// Verifies: IR-PLAY-003, FR-PLAY-011, NFR-PLAY-002, NFR-AUDIO-006
// (reportSessionEvent sends the contract's fields; 409 is typed; every other
// failure is non-authoritative)
func TestReportSessionEvent(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)
	ev := SessionEvent{EventID: mustID(t, evID), Type: EventOutputFault, DetectedAgo: 1500 * time.Millisecond}

	ts.handle(reply(http.StatusNoContent, ""))
	for _, typ := range []SessionEventType{EventOutputFault, EventOutputRecovered, EventLocalSessionCleared} {
		ev.Type = typ
		if err := c.ReportSessionEvent(t.Context(), credential, b, ev); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		s := ts.seen()
		if s.method != http.MethodPost || s.path != "/client/v1/session-events" || s.auth != "Bearer "+credential || s.contentType != "application/json" {
			t.Fatalf("request %s %s auth %q type %q", s.method, s.path, s.auth, s.contentType)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(s.body), &got); err != nil {
			t.Fatal(err)
		}
		sess, _ := got["session"].(map[string]any)
		if got["eventId"] != evID || got["type"] != string(typ) || got["detectedAgoMs"] != float64(1500) || len(got) != 4 ||
			sess["sessionId"] != sessID || sess["runtimeId"] != rtID || sess["incarnation"] != float64(3) || len(sess) != 3 {
			t.Fatalf("body %s", s.body)
		}
	}

	ev.Type = EventOutputFault
	t.Run("detectedAgo clamped", func(t *testing.T) {
		long := ev
		long.DetectedAgo = time.Hour
		if err := c.ReportSessionEvent(t.Context(), credential, b, long); err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		_ = json.Unmarshal([]byte(ts.seen().body), &got)
		if got["detectedAgoMs"] != float64(600000) {
			t.Fatalf("body %s", ts.seen().body)
		}
	})
	t.Run("unsupported type", func(t *testing.T) {
		bad := ev
		bad.Type = "bogus"
		if err := c.ReportSessionEvent(t.Context(), credential, b, bad); err == nil {
			t.Fatal("no error")
		}
	})
	t.Run("409 session_not_active", func(t *testing.T) {
		ts.handle(reply(http.StatusConflict, errBody("session_not_active")))
		err := c.ReportSessionEvent(t.Context(), credential, b, ev)
		if !errors.Is(err, ErrSessionNotActive) || IsStaleIncarnation(err) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("409 stale_incarnation", func(t *testing.T) {
		ts.handle(reply(http.StatusConflict, errBody("stale_incarnation")))
		err := c.ReportSessionEvent(t.Context(), credential, b, ev)
		if err == nil || IsSessionNotActive(err) || !IsStaleIncarnation(err) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("409 stale_incarnation with currentIncarnation", func(t *testing.T) {
		ts.handle(reply(http.StatusConflict,
			`{"error":{"code":"stale_incarnation","message":"m","details":{"currentIncarnation":7}}}`))
		err := c.ReportSessionEvent(t.Context(), credential, b, ev)
		if cur, ok := StaleCurrentIncarnation(err); !ok || cur != 7 || !IsStaleIncarnation(err) {
			t.Fatalf("err = %v, current %d %v", err, cur, ok)
		}
		ts.handle(reply(http.StatusConflict, errBody("stale_incarnation")))
		if _, ok := StaleCurrentIncarnation(c.ReportSessionEvent(t.Context(), credential, b, ev)); ok {
			t.Fatal("a current incarnation without details")
		}
		ts.handle(reply(http.StatusConflict,
			`{"error":{"code":"session_not_active","message":"m","details":{"currentIncarnation":7}}}`))
		if _, ok := StaleCurrentIncarnation(c.ReportSessionEvent(t.Context(), credential, b, ev)); ok {
			t.Fatal("a current incarnation from another code")
		}
	})
	t.Run("non-authoritative", func(t *testing.T) {
		for _, st := range []int{500, 503, 401, 400} {
			ts.handle(reply(st, errBody("x")))
			err := c.ReportSessionEvent(t.Context(), credential, b, ev)
			if err == nil || IsSessionNotActive(err) {
				t.Fatalf("status %d: err = %v", st, err)
			}
			checkAPIError(t, err, st, "x")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		ts.handle(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		})
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		err := c.ReportSessionEvent(ctx, credential, b, ev)
		if err == nil || IsSessionNotActive(err) {
			t.Fatalf("err = %v", err)
		}
	})
}
