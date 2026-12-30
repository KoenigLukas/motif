package spotifyd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/KoenigLukas/motif/server/internal/atomicfile"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// keyFile holds the owner's Spotify key, in a folder only the service can
// read. Soloist keeps a copy of its own in each data directory.
type keyFile string

// read returns the key, empty when there is none.
func (f keyFile) read() (spotify.Key, error) {
	b, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return spotify.Key(b), err
}

// write replaces the key as a whole: a crash leaves the old or the new one.
func (f keyFile) write(key spotify.Key) error {
	if err := atomicfile.WriteFile(string(f), ".key-*", []byte(key)); err != nil {
		return fmt.Errorf("store the key: %w", err)
	}
	return nil
}

func (f keyFile) remove() error {
	// A crash inside write may have left a copy.
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(string(f)), ".key-*"))
	var errs []error
	for _, p := range append(left, string(f)) {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
