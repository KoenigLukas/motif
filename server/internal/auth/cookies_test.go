package auth

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// attributes splits a Set-Cookie value into name=value and its attributes.
func attributes(header string) (string, []string) {
	parts := strings.Split(header, "; ")
	attrs := parts[1:]
	slices.Sort(attrs)
	return parts[0], attrs
}

// ADR 0011, app-api.yaml SetSessionCookies: both cookies HttpOnly; Secure;
// SameSite=Strict; Path=/, the refresh cookie's Max-Age is the refresh idle
// lifetime.
func TestSetSessionCookies(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	SetSessionCookies(rec, "access-token", "refresh-token", 30*24*time.Hour)
	got := rec.Result().Header.Values("Set-Cookie")
	want := []struct {
		pair  string
		attrs []string
	}{
		{"__Host-motif_access=access-token", []string{"HttpOnly", "Max-Age=2592000", "Path=/", "SameSite=Strict", "Secure"}},
		{"__Host-motif_refresh=refresh-token", []string{"HttpOnly", "Max-Age=2592000", "Path=/", "SameSite=Strict", "Secure"}},
	}
	if len(got) != len(want) {
		t.Fatalf("Set-Cookie headers = %q, want two", got)
	}
	for i, w := range want {
		pair, attrs := attributes(got[i])
		if pair != w.pair || !slices.Equal(attrs, w.attrs) {
			t.Errorf("Set-Cookie[%d] = %q, want %s with %v", i, got[i], w.pair, w.attrs)
		}
		// __Host- cookies must not carry a Domain.
		if strings.Contains(got[i], "Domain=") {
			t.Errorf("Set-Cookie[%d] = %q has a Domain", i, got[i])
		}
	}
}

// A browser sends the cookies back under the contract's names.
func TestCookieNamesMatchContract(t *testing.T) {
	t.Parallel()
	if AccessCookieName != "__Host-motif_access" || RefreshCookieName != "__Host-motif_refresh" {
		t.Fatalf("cookie names %q, %q differ from app-api.yaml", AccessCookieName, RefreshCookieName)
	}
	rec := httptest.NewRecorder()
	token, _ := NewToken(nil)
	SetSessionCookies(rec, token, token, time.Hour)
	// What the browser sends back: name=value pairs in one Cookie header.
	req := &http.Request{Header: http.Header{}}
	for _, c := range rec.Result().Cookies() {
		req.Header.Add("Cookie", c.Name+"="+c.Value)
	}
	for _, name := range []string{AccessCookieName, RefreshCookieName} {
		if c, err := req.Cookie(name); err != nil || c.Value != token {
			t.Errorf("cookie %s round trip = %v, %v", name, c, err)
		}
	}
}
