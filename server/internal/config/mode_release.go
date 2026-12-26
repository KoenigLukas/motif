//go:build !dev

package config

// developmentBuild is false in release builds: they refuse mode development
// (ADR 0021, ADR 0028).
const developmentBuild = false
