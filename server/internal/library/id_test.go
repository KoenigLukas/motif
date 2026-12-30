package library

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// Verifies: ADR 0054, ADR 0180 (an ID longer than 1,280 characters is never produced)
func TestEncodeItemIDRefuses(t *testing.T) {
	for name, rel := range map[string]string{
		"root":          "",
		"961 bytes":     strings.Repeat("x", 961),
		"absolute":      "/etc/passwd",
		"parent":        "../x",
		"inner parent":  "a/../../x",
		"dot":           "./x",
		"hidden":        "a/.part",
		"empty segment": "a//b",
		"trailing":      "a/",
		"NUL":           "a\x00b",
	} {
		t.Run(name, func(t *testing.T) {
			if id, ok := EncodeItemID(rel); ok {
				t.Errorf("EncodeItemID(%q) = %q, want refusal", rel, id)
			}
		})
	}
}

// Verifies: FR-AUDIO-013 "Root escape" (traversal in a decoded ID is
// not_found before any file system access)
func TestDecodeItemIDRefuses(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for name, id := range map[string]string{
		"empty":                 "",
		"not base64url":         "a+b/",
		"padded":                "YQ==",
		"non-canonical bits":    "YR",
		"embedded newline":      "Y\nQ",
		"trailing newline":      "YQ\n",
		"carriage return":       "YQ\r",
		"too long":              strings.Repeat("A", 1281),
		"parent":                enc(".."),
		"parent segment":        enc("a/../../etc/passwd"),
		"absolute":              enc("/etc/passwd"),
		"empty segment":         enc("a//b"),
		"trailing slash":        enc("a/"),
		"dot segment":           enc("a/./b"),
		"hidden file":           enc(".motif-upload-0011223344556677.part"),
		"hidden folder":         enc("a/.hidden/b.flac"),
		"NUL":                   enc("a\x00b"),
		"encodes the empty rel": enc(""),
	} {
		t.Run(name, func(t *testing.T) {
			rel, err := DecodeItemID(id)
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("DecodeItemID(%q) = %q, %v; want ErrNotFound", id, rel, err)
			}
		})
	}
}
