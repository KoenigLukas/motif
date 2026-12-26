// Command libraryfixture writes the tiny audio library that the end-to-end and
// staging stacks mount read-only at /srv/motif-library (A6.9). The files are
// generated, not recorded: audible sine test tones (10 s WAVs, a 60 s FLAC; one
// frequency per file, at -12 dBFS with a short fade in and out) in valid WAV and
// FLAC files, so nothing is copyrighted and the result is identical on every run.
//
// Usage: go run ./tools/libraryfixture [dir]   (default: deploy/library-fixture/music)
// or `./toolchain.sh go tool task fixtures:library`.
//
// Layout (names matter to server/e2e/library_e2e_test.go):
//
//	loose.wav               a supported file directly in the root
//	Album/01-first.wav      three supported files in a known order
//	Album/02-second.flac
//	Album/03-third.wav
//	Album/notes.txt         an unsupported file (not audio)
//	Album/Extras/04-bonus.wav   a nested folder
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/KoenigLukas/motif/server/tools/tonegen/audiogen"
)

// wavSpec is the format and length of the fixture WAVs: PCM, mono, 44.1 kHz,
// 16 bit, 10 s (882 KB each; 60 s would be 5.3 MB per file, too much to commit
// four times). Freq is set per file, see toneHz.
var wavSpec = audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: 10, FadeMs: fadeMs}

// flacSpec is the fixture FLAC: 60 s, about 1.2 MB.
var flacSpec = audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: 60, FadeMs: fadeMs}

// flacTags are the Vorbis comments of the fixture FLAC (FEAT-023): the library
// shows them as the title and the artist of Album/02-second.flac.
var flacTags = []string{"TITLE=Second Light", "ARTIST=The Fixture Band"}

// fadeMs is the fade in and out of every tone, against clicks.
const fadeMs = 50

// toneHz is the frequency of each audio file, one per file, cycling in the
// order of audioFiles.
var toneHz = []float64{440, 523, 587, 659, 784}

// audioFiles are the audio files in tone order: file i has toneHz[i].
var audioFiles = []string{"loose.wav", "Album/01-first.wav", "Album/02-second.flac", "Album/03-third.wav", "Album/Extras/04-bonus.wav"}

// fixtureFiles maps the slash-separated path of each file to its content.
func fixtureFiles() (map[string][]byte, error) {
	files := map[string][]byte{
		"Album/notes.txt": []byte("Not audio: the library lists this file as unsupported.\n"),
	}
	for i, name := range audioFiles {
		var b bytes.Buffer
		var err error
		if strings.HasSuffix(name, ".flac") {
			s := flacSpec
			s.Freq = toneHz[i]
			s.Tags = flacTags
			err = audiogen.FLAC(&b, s)
		} else {
			s := wavSpec
			s.Freq = toneHz[i]
			err = audiogen.WAV(&b, s)
		}
		if err != nil {
			return nil, err
		}
		files[name] = b.Bytes()
	}
	return files, nil
}

// generate writes the fixture files below dir.
func generate(dir string) error {
	files, err := fixtureFiles()
	if err != nil {
		return err
	}
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		// World-readable: the server container runs as a non-root user.
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // fixture, must be readable
			return err
		}
		if err := os.WriteFile(path, content, 0o644); err != nil { //nolint:gosec // fixture, must be readable
			return err
		}
	}
	return nil
}

func main() {
	dir := filepath.Join("deploy", "library-fixture", "music")
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := generate(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
