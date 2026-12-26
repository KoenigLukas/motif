package nodeserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

func mediaPathJSON(port int) string {
	return fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"mediaClientId":"fedcba9876543210fedcba9876543210"}`, port)
}

// grantingAuthority grants every renewal for 30 s.
type grantingAuthority struct{ blockedAuthority }

func (grantingAuthority) RenewAuthority(_ context.Context, _ string, b common.SessionBinding) (controlclient.AuthorityGrant, error) {
	return controlclient.AuthorityGrant{Binding: b, ValidFor: 30 * time.Second, RenewWithin: 20 * time.Second}, nil
}

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// Verifies: NFR-AUDIO-002, NFR-AUDIO-003, NFR-AUDIO-006 (ADR 0120): the media
// path test runs beside a session in any state. The session keeps its state,
// binding, authority and media client, only the test's own client is ended,
// and a second test meanwhile is 409 speaker_busy.
func TestMediaPathBesideSession(t *testing.T) {
	header := mediatest.FakeScript{Lines: mediatest.StreamHeaderLines}
	for _, tc := range []struct {
		state   nodeapi.LocalSessionState
		auth    session.Authority
		scripts []mediatest.FakeScript // the session's start, if any, then the test's
	}{
		{nodeapi.Prepared, blockedAuthority{}, []mediatest.FakeScript{header}},
		{nodeapi.Playing, grantingAuthority{}, []mediatest.FakeScript{{}, header}},
		{nodeapi.Muted, grantingAuthority{}, []mediatest.FakeScript{{StartErr: errors.New("output fault")}, header}},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			t.Parallel()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			body := mediaPathJSON(ln.Addr().(*net.TCPAddr).Port)
			f := mediatest.NewFakeStarter(tc.scripts...)
			var m *session.Manager
			h := startWith(t, pairedStatus(), func(o *Options) { m = withManagerOver(t, o, f, tc.auth) })
			if code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil)); code != http.StatusOK {
				t.Fatalf("prepare: %d %s", code, raw)
			}
			waitFor(t, "the session state", func() bool { return m.Status().Local.State == tc.state })
			before := *m.Status().Local

			first := make(chan []byte, 1)
			go func() {
				defer close(first)
				_, raw := h.ctl(t, http.MethodPost, "/media-path-test", body)
				first <- raw
			}()
			waitFor(t, "the test's client", func() bool { return len(f.Starts()) == len(tc.scripts) })
			code, raw := h.ctl(t, http.MethodPost, "/media-path-test", body)
			wantError(t, code, raw, http.StatusConflict, codeSpeakerBusy, "")

			var res nodeapi.MediaPathTestResult
			if raw := <-first; json.Unmarshal(raw, &res) != nil || res.MediaPort != nodeapi.Reachable || !res.StreamReceived {
				t.Errorf("result %s, want reachable with the stream received", raw)
			}
			after := *m.Status().Local
			if after.State != before.State || after.Session != before.Session || (after.AuthorityRemainingMs == nil) != (before.AuthorityRemainingMs == nil) {
				t.Errorf("session %+v, was %+v", after, before)
			}
			starts := f.Starts()
			if len(starts) != len(tc.scripts) || f.Killed() != 1 {
				t.Errorf("%d starts and %d kills, want %d and only the test's client killed", len(starts), f.Killed(), len(tc.scripts))
			}
			if last := starts[len(starts)-1]; slices.Contains(last, "-s") || slices.Contains(last, "--mixer") {
				t.Errorf("the test's client got a sound device: %q", last)
			}
		})
	}
}
