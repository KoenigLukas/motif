package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Verifies: NFR-SEC-002 (ADR 0191: the public name is the second and last origin that may change anything, and only
// where one is set up), FR-AUTH-014 (a link carries the address at which the administrator has motif open)
func TestPublicNameIsASecondOrigin(t *testing.T) {
	const public = "https://my-motif.duckdns.org"
	for _, tc := range []struct {
		publicName, origin string
		accepted           bool
		link               string
	}{
		{public, testOrigin, true, testOrigin + "/x#t"},
		{public, public, true, public + "/x#t"},
		{public, public + ":444", false, ""},
		{public, "https://evil.my-motif.duckdns.org", false, ""},
		{public, "http://my-motif.duckdns.org", false, ""},
		{public, "", false, ""},
		{"", public, false, ""},
		{"", testOrigin, true, testOrigin + "/x#t"},
	} {
		rules := &requestRules{origin: testOrigin, other: tc.publicName, maxBody: 1024, anonymous: newRateLimiter(60, time.Now)}
		srv := &appServer{origin: testOrigin, publicName: tc.publicName}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/invitations", nil)
		req.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()
		if got := rules.beforeAuth(rec, req, "session", false); got != tc.accepted {
			t.Errorf("public name %q, Origin %q: accepted %v, want %v", tc.publicName, tc.origin, got, tc.accepted)
		}
		if !tc.accepted {
			continue
		}
		answer := withRequestInfo(func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, _ any) (any, error) {
			return srv.issuedLink(ctx, "/x#", "t"), nil
		}, "")
		if link, _ := answer(t.Context(), rec, req, nil); link != tc.link {
			t.Errorf("public name %q, Origin %q: link %q, want %q", tc.publicName, tc.origin, link, tc.link)
		}
	}
}
