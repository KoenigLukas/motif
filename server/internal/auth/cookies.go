package auth

import (
	"net/http"
	"time"
)

// The session cookies of the App API (ADR 0011, app-api.yaml securitySchemes
// accessCookie and refreshCookie). The __Host- prefix pins them to the motif
// host: the browser accepts them only with Secure, Path=/ and no Domain.
const (
	AccessCookieName  = "__Host-motif_access"
	RefreshCookieName = "__Host-motif_refresh"
)

// SetSessionCookies sets both session cookies, each HttpOnly; Secure;
// SameSite=Strict; Path=/ (app-api.yaml header SetSessionCookies). maxAge is
// the refresh idle lifetime, the Max-Age the contract sets on the refresh
// cookie. The access cookie gets the same Max-Age, so the browser keeps
// sending an expired access token and the server can answer access_expired
// rather than unauthenticated (IR-AUTH-002); the token's own expiry is
// enforced by the server.
func SetSessionCookies(w http.ResponseWriter, accessToken, refreshToken string, maxAge time.Duration) {
	seconds := int(maxAge / time.Second)
	http.SetCookie(w, sessionCookie(AccessCookieName, accessToken, seconds))
	http.SetCookie(w, sessionCookie(RefreshCookieName, refreshToken, seconds))
}

// ClearSessionCookies clears both session cookies with Max-Age=0
// (app-api.yaml header ClearSessionCookies).
func ClearSessionCookies(w http.ResponseWriter) {
	// A negative MaxAge makes net/http write "Max-Age=0".
	http.SetCookie(w, sessionCookie(AccessCookieName, "", -1))
	http.SetCookie(w, sessionCookie(RefreshCookieName, "", -1))
}

func sessionCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}
