// Package appclient holds the App API client code the seed tools share
// (stackseed and loadrun): a generated client that sends one Origin, and the
// invitation-link token reader.
package appclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// New returns an App API client of base that sends origin as Origin. With
// withJar it keeps its session cookie in a jar of its own; without, it keeps
// none, so a sign-up never replaces another client's session.
func New(base, origin string, hc *http.Client, withJar bool) (*appapi.ClientWithResponses, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("the server must be an https URL such as https://localhost:28443, got %q", base)
	}
	if hc == nil {
		return nil, errors.New("no HTTP client")
	}
	c := *hc
	if withJar {
		if c.Jar, err = cookiejar.New(nil); err != nil {
			return nil, err
		}
	} else {
		c.Jar = nil
	}
	return appapi.NewClientWithResponses(u.Scheme+"://"+u.Host+"/api/v1",
		appapi.WithHTTPClient(&c),
		appapi.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Origin", origin)
			return nil
		}))
}

// LinkToken reads the token from an invitation link (fragment or query).
func LinkToken(link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("invitation link: %w", err)
	}
	for _, part := range []string{u.Fragment, u.RawQuery} {
		if v, err := url.ParseQuery(part); err == nil && v.Get("token") != "" {
			return v.Get("token"), nil
		}
	}
	return "", errors.New("the invitation link carries no token")
}
