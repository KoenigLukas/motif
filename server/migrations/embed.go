// Package migrations embeds the versioned SQL migrations of the server's
// PostgreSQL schema (ADR 0008, ADR 0029). The files are named
// NNNN_<name>.sql with four-digit, gap-free numbers, carry goose
// `-- +goose Up` annotations only (forward-only, ADR 0020) and never change
// once merged: migrations.sum holds their SHA-256 values and
// `go tool task lint` fails on a change (tools/migrationsum).
package migrations

import "embed"

// FS holds every migration file at its root.
//
//go:embed *.sql
var FS embed.FS
