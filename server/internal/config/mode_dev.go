//go:build dev

package config

// developmentBuild is true only in builds with the dev tag, the only builds
// that accept mode development (ADR 0021, ADR 0028).
const developmentBuild = true
