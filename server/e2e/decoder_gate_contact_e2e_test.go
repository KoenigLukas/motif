//go:build e2e

package e2e

// Contact test of the start of a file (FEAT-236, ADR 0171 point 4, ADR 0074
// "Real program first"): the motif-decoder of the motif-audio image loads the real
// ffmpeg while ffprobe analyses. That no file reaches ffmpeg before it was
// analysed rests on ffmpeg opening its inputs in order, which only the real
// program can show. An update of FFmpeg that changes it fails here.
//
//	task test:e2e RUN='TestFFmpegOpensItsInputsInOrder'

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// heldProbe is an ffprobe that waits for the test before it runs.
const heldProbe = `#!/bin/sh
: > /run/motif-audio/probing
while [ ! -e /run/motif-audio/go ]; do sleep 0.1; done
exec /usr/bin/ffprobe "$@"
`

// The file the server hands over is one open file for all: ffprobe, ffmpeg and
// this test share its position, so a position that stays 0 means unread.
//
// Verifies: FR-AUDIO-011 (the real ffmpeg reads nothing of a file before its analysis passed)
func TestFFmpegOpensItsInputsInOrder(t *testing.T) {
	t.Parallel()
	name, dir, sock := startDecoder(t, "/run/motif-audio/held-ffprobe")
	if err := os.WriteFile(filepath.Join(dir, "held-ffprobe"), []byte(heldProbe), 0o755); err != nil { // #nosec G306 -- the decoder's user 65532 runs it.
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(serverDir(t), "deploy", "library-fixture", "tones", toneFiles[0].file)) // #nosec G304 -- a committed fixture.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	type result struct {
		n   int64
		err error
	}
	done := make(chan result, 1)
	c := decoderClient(sock)
	c.FirstPCMTimeout = time.Minute // it runs while the test holds the analysis
	go func() {
		s, err := c.Open(t.Context(), f, 0)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer func() { _ = s.Close() }()
		n, err := io.Copy(io.Discard, s)
		done <- result{n, err}
	}()

	waitFor(t, 10*time.Second, "the held ffprobe", func() bool {
		_, err := os.Stat(filepath.Join(dir, "probing"))
		return err == nil
	})
	// ffmpeg needs well under a second to load; it must then wait at its first input.
	time.Sleep(3 * time.Second)
	if ps := docker(t, "top", name, "-eo", "pid,args"); !strings.Contains(ps, "/usr/bin/ffmpeg") {
		t.Fatalf("no ffmpeg waits beside the analysis:\n%s", ps)
	}
	if pos, err := f.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
		t.Errorf("ffmpeg read the file before its analysis: position %d, %v", pos, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil { // #nosec G306 -- an empty file the decoder's user looks for.
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || r.n == 0 {
		t.Errorf("after the analysis: %d bytes of PCM, %v", r.n, r.err)
	}
}
