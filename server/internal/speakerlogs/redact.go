package speakerlogs

import (
	"regexp"
	"strings"
)

// Redacted replaces a secret in a stored line (NFR-OPS-002, NFR-SEC-004): a
// stored line carries no password, password hash, signing key, access or
// refresh credential, reset code, recovery token or pairing code, whatever
// the node sent. Nodes are told not to send them (client-api.yaml
// uploadNodeLogs); the server does not rely on that. Redact replaces the
// value of a secret-named key, bearer and basic credentials, passwords in
// URLs, password hashes and values shaped like the server's own tokens and
// codes.
const Redacted = "[redacted]"

var redactions = []struct {
	re   *regexp.Regexp
	with string
}{
	// key=value, key: value, "key":"value" for secret-named keys. The key
	// (optionally prefixed, as in access_token) must end at the word: no hit
	// on passive=1, refreshed: ok or tokens=5. The key stays, the value
	// (quoted or up to the next space, comma or brace) goes.
	{regexp.MustCompile(`(?i)(\b(?:[a-z0-9]+[-_.])*(?:password|passwd|pass|pwd|secret|token|credential|authorization|api[-_ ]?key|signing[-_ ]?key|hmac[-_ ]?key|private[-_ ]?key|cookie|reset[-_ ]?code|pairing[-_ ]?code)["']?\s*[:=]\s*(?:(?:bearer|basic)\s+)?)("[^"]*"|'[^']*'|[^\s,;}&]+)`), "${1}" + Redacted},
	// Authorization schemes followed by a credential-shaped value.
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`), "${1} " + Redacted},
	// A password in a URL: scheme://user:password@host.
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/:@]+:)[^\s/@]+@`), "${1}" + Redacted + "@"},
	// Password hashes: Argon2 and bcrypt.
	{regexp.MustCompile(`\$argon2[a-z]*\$\S+|\$2[abxy]\$\d\d\$\S+`), Redacted},
	// PEM private keys.
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`), Redacted},
}

// bounded rules match the secret between two boundary groups (a character
// that cannot be part of the secret, or the line's end) and keep the
// boundaries. ok narrows a match further. Each runs twice, so two secrets
// separated by one character are both found.
var bounded = []struct {
	re *regexp.Regexp
	ok func(secret string) bool
}{
	// A 43-character base64url token (access, refresh, link tokens); it may
	// start or end with "-" or "_".
	{regexp.MustCompile(`(^|[^A-Za-z0-9_-])([A-Za-z0-9_-]{43})($|[^A-Za-z0-9_-])`), nil},
	// Grouped Crockford codes in either case: reset codes (4 groups of 4)
	// and pairing codes (2 groups of 4). Not UUID parts or numeric ranges:
	// the boundaries exclude "-" and a letter is required.
	{regexp.MustCompile(`(?i)(^|[^0-9A-Za-z-])([0-9a-hjkmnp-tv-z]{4}(?:-[0-9a-hjkmnp-tv-z]{4}){1,3})($|[^0-9A-Za-z-])`), hasLetter},
	// The ungrouped forms (8 and 16 characters) need a letter and a digit,
	// so ordinary words stay.
	{regexp.MustCompile(`(?i)(^|[^0-9A-Za-z_-])([0-9a-hjkmnp-tv-z]{8}|[0-9a-hjkmnp-tv-z]{16})($|[^0-9A-Za-z_-])`), func(s string) bool { return hasLetter(s) && hasDigit(s) }},
}

func hasLetter(s string) bool { return strings.ContainsFunc(s, isLetter) }
func hasDigit(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r >= '0' && r <= '9' })
}
func isLetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

// Redact returns line with every secret-shaped value replaced.
func Redact(line string) string {
	for _, r := range redactions {
		line = r.re.ReplaceAllString(line, r.with)
	}
	for _, b := range bounded {
		for range 2 {
			line = b.re.ReplaceAllStringFunc(line, func(m string) string {
				sub := b.re.FindStringSubmatch(m)
				if b.ok != nil && !b.ok(sub[2]) {
					return m
				}
				return sub[1] + Redacted + sub[3]
			})
		}
	}
	return line
}
