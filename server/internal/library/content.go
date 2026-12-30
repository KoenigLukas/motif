package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// ContentClass is what an uploaded or looked-up file is, judged by its
// content and never by its name (ADR 0064 point 4, FR-AUDIO-021).
type ContentClass string

// The content classes.
const (
	ClassAudio ContentClass = "audio" // inside the input profile (FR-AUDIO-011)
	ClassImage ContentClass = "image" // JPEG or PNG
)

// Media types of the supported images.
const (
	MediaJPEG = "image/jpeg"
	MediaPNG  = "image/png"
)

// MaxImageBytes is the largest image served as a cover or accepted as a
// folder image (ADR 0064 point 4).
const MaxImageBytes = 10 << 20

var (
	jpegMagic = []byte{0xFF, 0xD8, 0xFF}
	pngMagic  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}
)

// ImageType returns the media type of the JPEG or PNG whose first bytes are
// head, or "" for anything else. Only magic bytes decide.
func ImageType(head []byte) string {
	switch {
	case bytes.HasPrefix(head, pngMagic):
		return MediaPNG
	case bytes.HasPrefix(head, jpegMagic):
		return MediaJPEG
	}
	return ""
}

// ClassifyContent decides what the size bytes of r are: an image (JPEG or PNG
// magic bytes, at most MaxImageBytes) or audio the header probe of ADR 0054
// accepts. Anything else, a corrupt header and an unreadable file included,
// is ErrUnsupportedContent (400 item_unsupported).
func ClassifyContent(r io.ReaderAt, size int64) (ContentClass, error) {
	head := make([]byte, len(pngMagic))
	n, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("%w: cannot read the file: %w", ErrUnsupportedContent, err)
	}
	if ImageType(head[:n]) != "" {
		if size > MaxImageBytes {
			return "", fmt.Errorf("%w: image of %d bytes, at most %d", ErrUnsupportedContent, size, MaxImageBytes)
		}
		return ClassImage, nil
	}
	p := Probe(io.NewSectionReader(r, 0, size))
	if p.Verdict != ProbeSupported {
		return "", fmt.Errorf("%w: %s: %s", ErrUnsupportedContent, p.Verdict, p.Detail)
	}
	return ClassAudio, nil
}

// folderImageBases are the names, without extension, of a folder image in
// order of preference (ADR 0064 point 1).
var folderImageBases = []string{"cover", "folder", "front"}

// folderImageExts are the extensions of a folder image candidate.
var folderImageExts = []string{".jpg", ".jpeg", ".png"}

// IsFolderImageName reports whether name is a folder image candidate:
// cover, folder or front with the extension jpg, jpeg or png, compared
// case-insensitively. The content still has to be JPEG or PNG.
func IsFolderImageName(name string) bool {
	_, ok := folderImageRank(name)
	return ok
}

func folderImageRank(name string) (int, bool) {
	lower := strings.ToLower(name)
	for rank, base := range folderImageBases {
		for _, ext := range folderImageExts {
			if lower == base+ext {
				return rank, true
			}
		}
	}
	return 0, false
}

// FolderImage is the folder image of a folder.
type FolderImage struct {
	// Entry is the image file; its ItemID is the cover reference.
	Entry Entry
	// MediaType is MediaJPEG or MediaPNG, from the content.
	MediaType string
	// Size is the file size in bytes.
	Size int64
	// Unread is set, with or without an image, when a candidate preferred to
	// the answer could not be opened or read: the answer may change although
	// the folder does not, so it must not be remembered.
	Unread bool
}

// FindFolderImage looks for the image of the folder at folderRel ("" for the
// root): a file named cover, folder or front (jpg, jpeg or png, any case)
// that really is a JPEG or PNG by its magic bytes and not over MaxImageBytes.
// Of several, cover wins over folder over front, then the displayed order. A
// candidate that fails the content check or cannot be read is skipped, the
// latter setting Unread. It returns false when there is none. Errors: those of List, ErrUnavailable.
func (r *Root) FindFolderImage(ctx context.Context, folderRel string) (FolderImage, bool, error) {
	if !ValidRel(folderRel) {
		return FolderImage{}, false, ErrNotFound
	}
	type found struct {
		img FolderImage
		ok  bool
	}
	res, err := bounded(ctx, r.log, r.path, r.timeout, func() (found, error) {
		root, err := r.open()
		if err != nil {
			return found{}, err
		}
		defer root.Close()
		entries, err := r.list(root, folderRel)
		if err != nil {
			return found{}, err
		}
		img, ok := pickFolderImage(root, entries)
		return found{img, ok}, nil
	}, nil)
	return res.img, res.ok, err
}

// pickFolderImage chooses the folder image among entries (in displayed
// order), as FindFolderImage documents.
func pickFolderImage(root *os.Root, entries []Entry) (FolderImage, bool) {
	var cands []Entry
	for _, e := range entries {
		if _, ok := folderImageRank(e.Name); ok && e.Type == EntryFile {
			cands = append(cands, e)
		}
	}
	slices.SortStableFunc(cands, func(a, b Entry) int {
		ra, _ := folderImageRank(a.Name)
		rb, _ := folderImageRank(b.Name)
		return ra - rb
	})
	unread := false
	for _, e := range cands {
		img, ok, err := imageOf(root, e)
		if ok {
			img.Unread = unread
			return img, true
		}
		unread = unread || err != nil
	}
	return FolderImage{Unread: unread}, false
}

// hideFolderImage removes the folder image from a listing: it is no entry
// of the folder, is never counted and never queued (FR-AUDIO-021, ADR 0064
// point 6). Other images stay listed.
func hideFolderImage(root *os.Root, entries []Entry) []Entry {
	entries, _, _ = splitFolderImage(root, entries)
	return entries
}

// splitFolderImage is hideFolderImage that also gives the image it removed.
func splitFolderImage(root *os.Root, entries []Entry) ([]Entry, FolderImage, bool) {
	img, ok := pickFolderImage(root, entries)
	if !ok {
		return entries, img, false
	}
	return slices.DeleteFunc(entries, func(e Entry) bool { return e.Rel == img.Entry.Rel }), img, true
}

// imageOf checks the content of a candidate, opened confined. The error is
// that the candidate could not be opened or read; content that is no image is
// none.
func imageOf(root *os.Root, e Entry) (FolderImage, bool, error) {
	f, err := openRegular(root, e.Rel)
	if errors.Is(err, ErrNotFile) {
		return FolderImage{}, false, nil
	}
	if err != nil {
		return FolderImage{}, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return FolderImage{}, false, err //nolint:wrapcheck // only its presence counts
	}
	if fi.Size() > MaxImageBytes {
		return FolderImage{}, false, nil
	}
	head := make([]byte, len(pngMagic))
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return FolderImage{}, false, err //nolint:wrapcheck // only its presence counts
	}
	typ := ImageType(head[:n])
	if typ == "" {
		return FolderImage{}, false, nil
	}
	return FolderImage{Entry: e, MediaType: typ, Size: fi.Size()}, true, nil
}
