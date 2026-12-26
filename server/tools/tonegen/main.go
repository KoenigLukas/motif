// Command tonegen writes the WAV and FLAC tone fixtures of
// deploy/library-fixture/tones (FEAT-040.3): 3 s of a sine, one frequency per
// format. The MP3, M4A, Ogg and Opus tones come from ffmpeg and are
// committed as they are; see the README there.
//
// Usage: go run ./tools/tonegen [dir]   (default: deploy/library-fixture/tones)
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/KoenigLukas/motif/server/tools/tonegen/audiogen"
)

// toneFile is one generated fixture.
type toneFile struct {
	name string
	flac bool
	spec audiogen.Spec
}

var toneFiles = []toneFile{
	{"tone-523hz.flac", true, audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: 3, Freq: 523}},
	{"tone-587hz-16bit.wav", false, audiogen.Spec{Rate: 48000, Channels: 1, Bits: 16, Seconds: 3, Freq: 587}},
	{"tone-659hz-24bit.wav", false, audiogen.Spec{Rate: 44100, Channels: 1, Bits: 24, Seconds: 3, Freq: 659}},
}

func generate(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // fixture, must be readable
		return err
	}
	for _, t := range toneFiles {
		f, err := os.Create(filepath.Join(dir, t.name))
		if err != nil {
			return err
		}
		if t.flac {
			err = audiogen.FLAC(f, t.spec)
		} else {
			err = audiogen.WAV(f, t.spec)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func main() {
	dir := filepath.Join("deploy", "library-fixture", "tones")
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := generate(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
