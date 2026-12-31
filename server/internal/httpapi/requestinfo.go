package httpapi

import (
	"context"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// requestInfo is what handlers need from the HTTP request beyond the
// operation's parameters, which the generated strict interface does not pass.
type requestInfo struct {
	// userAgent is the User-Agent header, for the session's device label.
	userAgent string
	// ifNoneMatch is the If-None-Match header, for getLibraryCover.
	ifNoneMatch string
	// origin is the Origin header, for the links that an answer carries; the
	// request rules have checked it on every state-changing operation.
	origin string
}

type requestInfoKey struct{}

// withRequestInfo is the strict middleware that hands requestInfo to the
// handlers through the context.
func withRequestInfo(next appapi.StrictHandlerFunc, _ string) appapi.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		info := requestInfo{userAgent: r.UserAgent(), ifNoneMatch: r.Header.Get("If-None-Match"), origin: r.Header.Get("Origin")}
		return next(context.WithValue(ctx, requestInfoKey{}, info), w, r, request)
	}
}

func requestInfoFrom(ctx context.Context) requestInfo {
	info, _ := ctx.Value(requestInfoKey{}).(requestInfo)
	return info
}

// MaxDeviceLabelLength is the longest device label, in characters
// (data-model.md auth_sessions, AuthSession.deviceLabel maxLength).
const MaxDeviceLabelLength = appapi.RuleAuthSessionDeviceLabelMaxLength

// deviceLabel derives a session's device label from the User-Agent header
// (FR-AUTH-016, data-model.md auth_sessions): invalid UTF-8 and control
// characters are dropped, surrounding spaces trimmed and the result cut to
// MaxDeviceLabelLength characters. An empty result is no label (nil).
func deviceLabel(userAgent string) *string {
	clean := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(userAgent, ""))
	clean = strings.TrimSpace(clean)
	if r := []rune(clean); len(r) > MaxDeviceLabelLength {
		clean = strings.TrimSpace(string(r[:MaxDeviceLabelLength]))
	}
	if clean == "" {
		return nil
	}
	return &clean
}

type bodyMembersKey struct{}

// bodyHas reports whether the JSON object body of the request had a member
// of this name at the top level, whatever its value (null included).
// Generated request types cannot tell an omitted member from an explicit
// null; update handlers use this for "omitted = unchanged, null = clear".
// checkBodyMembers records the members; false without a JSON object body.
func bodyHas(ctx context.Context, member string) bool {
	m, _ := ctx.Value(bodyMembersKey{}).(map[string]struct{})
	_, ok := m[member]
	return ok
}
