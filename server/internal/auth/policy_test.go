package auth

import (
	"strings"
	"testing"
)

// Verifies: FR-AUTH-010 (An invalid password is rejected in every
// password-setting flow; An eight-character password passes validation).
// Registration, recovery and change all call CheckPassword.
// nbsp is U+00A0, a space character the policy allows.
const nbsp = string(rune(0xa0))

func TestCheckPassword(t *testing.T) {
	t.Parallel()
	tests := []struct {
		password string
		want     Problem
	}{
		// The scenario outline's examples.
		{"abcdefg", ProblemTooShort},
		{"abcd efgh", ProblemContainsSpace},
		{"abcdefgh ", ProblemContainsSpace},
		{"abcdefgh", ProblemNone},
		// Boundaries and other cases.
		{"", ProblemTooShort},
		{" abcdefg", ProblemContainsSpace},
		{"abc def", ProblemTooShort}, // length is checked first
		{"äöüßéèêë", ProblemNone},    // eight characters, sixteen bytes
		{"äöüßéèê", ProblemTooShort}, // seven characters, fourteen bytes
		{"abc\tdefgh", ProblemNone},  // only U+0020 is forbidden
		{"abc" + nbsp + "defgh", ProblemNone},
		{strings.Repeat("a", MaxPasswordLength), ProblemNone},
		{strings.Repeat("a", MaxPasswordLength+1), ProblemTooLong},
		{strings.Repeat("ä", MaxPasswordLength), ProblemNone},
	}
	for _, tc := range tests {
		if got := CheckPassword(tc.password); got != tc.want {
			t.Errorf("CheckPassword(%q) = %q, want %q", tc.password, got, tc.want)
		}
	}
}

// Verifies: DR-AUTH-001 (Username rule), FR-AUTH-002
func TestCheckUsername(t *testing.T) {
	t.Parallel()
	tests := []struct {
		username string
		want     Problem
	}{
		// The scenario's examples.
		{"ab", ProblemTooShort},
		{strings.Repeat("a", 33), ProblemTooLong},
		{"anna smith", ProblemInvalidCharacters},
		{"anna.smith_1", ProblemNone},
		// Boundaries and other cases.
		{"abc", ProblemNone},
		{strings.Repeat("Z", 32), ProblemNone},
		{"A-n.n_a9", ProblemNone},
		{"", ProblemTooShort},
		{"Jürgen", ProblemInvalidCharacters},
		{"anna@home", ProblemInvalidCharacters},
		{"anna/..", ProblemInvalidCharacters},
		{"ann\x00", ProblemInvalidCharacters},
		{"a b", ProblemInvalidCharacters}, // characters before length
	}
	for _, tc := range tests {
		if got := CheckUsername(tc.username); got != tc.want {
			t.Errorf("CheckUsername(%q) = %q, want %q", tc.username, got, tc.want)
		}
	}
}
