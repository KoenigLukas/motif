// Package library reads the files of audio libraries safely (ADR 0054,
// FR-AUDIO-012 to FR-AUDIO-015). It has no HTTP and no database code: the
// handlers pass in the kind, root path and expected mount source of an
// audio_libraries row and get back opaque item IDs, folder listings, open
// files and an availability result.
//
// Every file system access goes through os.Root, so neither ".." nor a
// symlink can leave the library root, also when a path is swapped between a
// check and the open (FR-AUDIO-013). Every operation is bounded by the
// configured check timeout (library.check_timeout), so a hung share answers
// ErrUnavailable instead of blocking its caller (FR-AUDIO-015).
//
// Probe (probe.go) checks a file's first 64 KiB against the FR-AUDIO-011
// input profile; it reads only what it is given and is not bounded itself,
// so callers run it on a file from OpenFile inside the same timeout.
//
// Error texts are for logs only: they may name host paths and must never
// reach a client. Handlers map the sentinel errors to contract error codes.
package library

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// MaxItemIDLen is the longest item ID of the contract (ItemId). A relative path
// of more than MaxRelLen bytes has a longer ID and is left out of listings. A
// saved order keeps the IDs of a folder and an entry in one index row, which
// PostgreSQL limits to 2,704 bytes (ADR 0180).
const MaxItemIDLen = appapi.RuleItemIdMaxLength

// Sentinel errors. Wrapped errors carry a reason for the log.
var (
	// ErrNotFound: the item ID or relative path is malformed, the item does
	// not exist, or it resolves outside the library root (404 not_found).
	ErrNotFound = errors.New("library item not found")
	// ErrNotFolder: the item exists but is not a folder.
	ErrNotFolder = errors.New("library item is not a folder")
	// ErrNotFile: the item exists but is not a regular file.
	ErrNotFile = errors.New("library item is not a file")
	// ErrUnavailable: the library root cannot be read now: missing or
	// unreadable directory, missing or foreign mount, or a check that did not
	// finish within the timeout (409 library_unavailable).
	ErrUnavailable = errors.New("library unavailable")
)

var itemIDEncoding = base64.RawURLEncoding

// EncodeItemID returns the opaque item ID of a relative path: the path,
// slash-separated and relative to the library root, as unpadded base64url
// (ADR 0054). It reports false when rel is not a valid relative path (see
// ValidRel) or when the ID would exceed MaxItemIDLen characters.
func EncodeItemID(rel string) (string, bool) {
	if !ValidRel(rel) || rel == "" {
		return "", false
	}
	if itemIDEncoding.EncodedLen(len(rel)) > MaxItemIDLen {
		return "", false
	}
	return itemIDEncoding.EncodeToString([]byte(rel)), true
}

// DecodeItemID returns the relative path of an item ID. A malformed ID or a
// decoded path that is not a valid relative path (absolute, "..", "." or an
// empty segment) is ErrNotFound.
func DecodeItemID(id string) (string, error) {
	if id == "" || len(id) > MaxItemIDLen {
		return "", ErrNotFound
	}
	// The base64 decoder skips CR and LF even in strict mode; the contract
	// alphabet admits neither.
	for i := range len(id) {
		if !idChar(id[i]) {
			return "", ErrNotFound
		}
	}
	b, err := itemIDEncoding.Strict().DecodeString(id)
	if err != nil {
		return "", ErrNotFound
	}
	rel := string(b)
	if rel == "" || !ValidRel(rel) {
		return "", ErrNotFound
	}
	return rel, nil
}

// idChar reports whether c is in the ItemId alphabet [A-Za-z0-9_-].
func idChar(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// ValidRel reports whether rel is a valid path relative to a library root:
// empty (the root itself), or slash-separated segments that are neither
// empty nor hidden (a leading dot, which also covers "." and ".."), without
// a leading slash and without NUL bytes. Listings leave hidden entries out
// (the server's temporary .motif-upload-*.part files among them), so no item
// ID may reach one either: every read, write, remove and item open checks
// its path here and answers ErrNotFound (NFR-SEC-001).
func ValidRel(rel string) bool {
	if rel == "" {
		return true
	}
	if strings.ContainsRune(rel, 0) {
		return false
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "" || seg[0] == '.' {
			return false
		}
	}
	return true
}
