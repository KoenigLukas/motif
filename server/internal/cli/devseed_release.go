//go:build !dev

package cli

// devCommands is empty in release builds: the development seed exists only
// in builds with the dev tag (ADR 0021), so a shipped binary can create no
// account except through setup-admin (FR-AUTH-001).
var devCommands = map[string]command{}
