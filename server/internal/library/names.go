package library

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// MaxRelLen is the longest relative path of a library entry in bytes: the
// longest one whose item ID still fits MaxItemIDLen (ADR 0180).
const MaxRelLen = MaxItemIDLen / 4 * 3

// MaxNameLen is the longest name of an entry in bytes, as Linux takes it.
const MaxNameLen = appapi.RuleLibraryEntryNameMaxLength

// Errors of the write primitives. Wrapped errors carry a reason for the log;
// the texts never reach a client. The handlers map them to contract errors:
//
//	ErrInvalidName                      400 validation_failed (field name)
//	ErrUnsupportedContent               400 item_unsupported
//	ErrNameTaken                        409 name_taken
//	ErrReadOnly                         409 library_read_only
//	ErrNotEmpty                         400 validation_failed (field itemId)
//	ErrTooLarge                         413 body_too_large
//	ErrStorageFull                      507 storage_full
//	ErrNotFound, ErrNotFolder, ErrNotFile, ErrUnavailable as for reading.
var (
	// ErrInvalidName: the name is not one acceptable path segment, or the
	// relative path it makes is over MaxRelLen bytes.
	ErrInvalidName = errors.New("invalid library entry name")
	// ErrUnsupportedContent: the content is neither audio in the supported
	// profile nor a JPEG or PNG image.
	ErrUnsupportedContent = errors.New("unsupported content")
	// ErrNameTaken: an entry of that name exists already; nothing is replaced.
	ErrNameTaken = errors.New("library entry name taken")
	// ErrNotEmpty: the folder to remove still has entries.
	ErrNotEmpty = errors.New("library folder not empty")
	// ErrReadOnly: the file system refused the write (EROFS, EACCES, EPERM).
	ErrReadOnly = errors.New("library root not writable")
	// ErrStorageFull: no space left (ENOSPC, EDQUOT), or less free space than
	// the configured minimum.
	ErrStorageFull = errors.New("library storage full")
	// ErrTooLarge: the upload is over the maximum file size.
	ErrTooLarge = errors.New("upload too large")
)

// ShownName is a file system name as text. Linux takes any bytes, and old
// computers wrote "ü" as the one byte of ISO-8859-1, which neither JSON nor the
// database takes: bytes that are not UTF-8 are read as that (BUG-162).
func ShownName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	var sb strings.Builder
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		if r == utf8.RuneError && size == 1 && name[i] >= 0xA0 {
			r = rune(name[i])
		}
		sb.WriteRune(r)
		i += size
	}
	return sb.String()
}

// ValidateName checks one new entry name (ADR 0063 point 6): valid UTF-8, one
// path segment (no "/" or "\"), no NUL or other control character, no leading
// dot (so neither "." nor ".." and no hidden file), and at most MaxNameLen
// bytes. The error is ErrInvalidName.
func ValidateName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: empty", ErrInvalidName)
	case len(name) > MaxNameLen:
		return fmt.Errorf("%w: %d bytes, at most %d", ErrInvalidName, len(name), MaxNameLen)
	case !utf8.ValidString(name):
		return fmt.Errorf("%w: not valid UTF-8", ErrInvalidName)
	case name[0] == '.':
		return fmt.Errorf("%w: leading dot", ErrInvalidName)
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("%w: path separator", ErrInvalidName)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: control character", ErrInvalidName)
		}
	}
	return nil
}

// ChildRel returns the relative path of the entry name in the folder at
// folderRel ("" for the root) after ValidateName and the MaxRelLen check.
// A folderRel that is not a valid relative path is ErrNotFound.
func ChildRel(folderRel, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	if !ValidRel(folderRel) {
		return "", ErrNotFound
	}
	rel := path.Join(folderRel, name)
	if len(rel) > MaxRelLen {
		return "", fmt.Errorf("%w: relative path of %d bytes, at most %d", ErrInvalidName, len(rel), MaxRelLen)
	}
	return rel, nil
}

// tempPrefix and tempSuffix frame the hidden temporary files of uploads.
const (
	tempPrefix = ".motif-upload-"
	tempSuffix = ".part"
)

// isTempName reports whether name is an upload temporary file.
func isTempName(name string) bool {
	return strings.HasPrefix(name, tempPrefix) && strings.HasSuffix(name, tempSuffix)
}

// hiddenName reports whether a listing leaves the entry out: every name with
// a leading dot, which includes the upload temporary files.
func hiddenName(name string) bool { return strings.HasPrefix(name, ".") }
