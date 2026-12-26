package auth

import (
	"strings"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// Problem names the rule a value breaks. The values are the machine-readable
// `problem` strings of the contract's ErrorDetails.fields (common.yaml), so
// handlers put them into `validation_failed` and `password_policy` answers.
// The zero value ProblemNone means the value is valid.
type Problem string

// The problems CheckPassword and CheckUsername report.
const (
	ProblemNone              Problem = ""
	ProblemTooShort          Problem = "too_short"
	ProblemTooLong           Problem = "too_long"
	ProblemContainsSpace     Problem = "contains_space"
	ProblemInvalidCharacters Problem = "invalid_characters"
)

// Password policy (FR-AUTH-010, contract schema NewPassword): at least eight
// characters, no space U+0020. The upper bound limits hashing cost. Lengths
// count Unicode code points, as JSON Schema does.
const (
	MinPasswordLength = appapi.RuleNewPasswordMinLength
	MaxPasswordLength = appapi.RuleNewPasswordMaxLength
)

// CheckPassword checks a new password at registration, recovery and change
// (FR-AUTH-010) and returns the first rule it breaks: length first, then the
// space rule.
func CheckPassword(password string) Problem {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLength:
		return ProblemTooShort
	case n > MaxPasswordLength:
		return ProblemTooLong
	case strings.ContainsRune(password, ' '):
		return ProblemContainsSpace
	}
	return ProblemNone
}

// Username rule (DR-AUTH-001, D-042, contract schema Username):
// ^[A-Za-z0-9._-]{3,32}$.
const (
	MinUsernameLength = 3
	MaxUsernameLength = 32
)

// CheckUsername checks a username for a new account and returns the first
// rule it breaks: a character outside A-Z, a-z, 0-9, '.', '_' and '-' first,
// then the length.
func CheckUsername(username string) Problem {
	for i := 0; i < len(username); i++ {
		if !usernameByte(username[i]) {
			return ProblemInvalidCharacters
		}
	}
	switch {
	case len(username) < MinUsernameLength:
		return ProblemTooShort
	case len(username) > MaxUsernameLength:
		return ProblemTooLong
	}
	return ProblemNone
}

func usernameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
}

// UsernameKey is the form in which usernames are compared: lower case, as the
// unique index on lower(username) compares them (FR-AUTH-002, DR-AUTH-001).
// For valid usernames, which are ASCII, it equals PostgreSQL's lower().
func UsernameKey(username string) string {
	return strings.ToLower(username)
}
