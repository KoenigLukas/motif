//go:build e2e

package e2e

// Contact test of the seek (FEAT-119.1, ADR 0074 "Real program first"): the
// real motif-decoder of the motif-audio image, started by this test with a shared
// socket folder, decodes every tone file from an offset (FFmpeg -ss, ADR 0103)
// through the server's own client. The measured lengths are recorded in
// testdata/contact/decoder/offsets.json; against the committed file the test
// fails when a length differs by more than the tolerance.
//
//	task test:e2e RUN='TestDecoderStartOffsetEachFormat'
//
// To record again, create the empty file testdata/contact/decoder/record or set
// MOTIF_CONTACT_RECORD=1; delete the file before committing.
//
// Verifies: FR-AUDIO-017 (the decoder starts at the chosen offset in every format, and an offset at or past the end ends cleanly or as an error, never a hang), ADR 0103
// Expected run time: about 20 s (the image is built before).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/decoder"
)

const (
	offsetContactDir = "testdata/contact/decoder"
	pcmBytesPerMs    = 48 * 4 // 48 kHz, s16le, stereo
	// offsetToleranceMs: MP3, AAC, Vorbis and Opus cut at frame boundaries (and
	// carry encoder delay and padding), so they are not sample-exact.
	offsetToleranceMs = 120
)

type offsetResult struct {
	File       string `json:"file"`
	DurationMs int64  `json:"durationMs"`
	StartMs    int64  `json:"startMs"`
	PCMBytes   int    `json:"pcmBytes"`
	PCMMs      int64  `json:"pcmMs"`
	// End is how the stream finished: "eof" (clean, perhaps with no PCM) or the error.
	End string `json:"end"`
}

// decodeFrom opens the file at startMs and reads it to the end.
func decodeFrom(ctx context.Context, c *decoder.Client, path string, startMs int64) (decoder.Analysis, int, string) {
	f, err := os.Open(path) // #nosec G304 -- a committed fixture.
	if err != nil {
		return decoder.Analysis{}, 0, "open: " + err.Error()
	}
	defer func() { _ = f.Close() }()
	s, err := c.Open(ctx, f, startMs)
	if err != nil {
		return decoder.Analysis{}, 0, "open error: " + err.Error()
	}
	defer func() { _ = s.Close() }()
	n, err := io.Copy(io.Discard, s)
	end := "eof"
	if err != nil && !errors.Is(err, io.EOF) {
		end = "read error: " + err.Error()
	}
	return s.Analysis(), int(n), end
}

// startDecoder runs the motif-decoder of the motif-audio image with the given
// ffprobe, and returns its container, the folder it shares with this test and
// its socket there.
func startDecoder(t *testing.T, ffprobe string) (name, dir, sock string) {
	t.Helper()
	// The folder is under TMPDIR, which the toolchain mounts at the engine's own path.
	dir, err := os.MkdirTemp("", "decoder-contact-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o777); err != nil { // #nosec G302 -- the decoder's user 65532 must create the socket.
		t.Fatal(err)
	}
	name = "motif-decoder-contact-" + filepath.Base(dir)
	docker(t, "run", "-d", "--name", name, "--network", "none", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true", "-v", dir+":/run/motif-audio", audioImage,
		"motif-decoder", "-socket=/run/motif-audio/decoder.sock", "-ffmpeg=/usr/bin/ffmpeg", "-ffprobe="+ffprobe, "-max-procs=4")
	t.Cleanup(func() {
		failOnRaces(t, name, name)
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run() // #nosec G204 -- a name of this test; t.Context() has ended here.
	})
	sock = filepath.Join(dir, "decoder.sock")
	waitFor(t, 20*time.Second, "the decoder socket", func() bool { _, err := os.Stat(sock); return err == nil })
	return name, dir, sock
}

func decoderClient(sock string) *decoder.Client {
	return &decoder.Client{SocketPath: sock, FirstPCMTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second}
}

// Verifies: FR-AUDIO-017
func TestDecoderStartOffsetEachFormat(t *testing.T) {
	t.Parallel()
	_, _, sock := startDecoder(t, "/usr/bin/ffprobe")
	c := decoderClient(sock)
	var got []offsetResult
	for _, tf := range toneFiles {
		path := filepath.Join(serverDir(t), "deploy", "library-fixture", "tones", tf.file)
		// 0: the whole file; 1500: the middle; 2500: within the last second; 3000 and 5000: at and past the end.
		for _, start := range []int64{0, 1500, 2500, 3000, 5000} {
			an, n, end := decodeFrom(t.Context(), c, path, start)
			r := offsetResult{File: tf.file, StartMs: start, PCMBytes: n, PCMMs: int64(n / pcmBytesPerMs), End: end}
			if an.DurationMs != nil {
				r.DurationMs = *an.DurationMs
			}
			got = append(got, r)
			t.Logf("%s from %d ms: %d ms of PCM, duration %d ms, end %q", tf.file, start, r.PCMMs, r.DurationMs, end)
			if start <= 2500 {
				if end != "eof" {
					t.Errorf("%s from %d ms: ended with %q, want a clean end", tf.file, start, end)
				}
				if r.DurationMs == 0 {
					t.Errorf("%s: the analysis has no duration", tf.file)
					continue
				}
				want := r.DurationMs - start
				if d := r.PCMMs - want; d < -offsetToleranceMs || d > offsetToleranceMs {
					t.Errorf("%s from %d ms: %d ms of PCM, want %d ms (duration %d) within %d ms", tf.file, start, r.PCMMs, want, r.DurationMs, offsetToleranceMs)
				}
			} else if r.PCMMs > offsetToleranceMs {
				t.Errorf("%s from %d ms (at or past the end): %d ms of PCM, want none", tf.file, start, r.PCMMs)
			}
		}
	}

	raw, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	path := filepath.Join(serverDir(t), "e2e", offsetContactDir, "offsets.json")
	_, recErr := os.Stat(filepath.Join(serverDir(t), "e2e", offsetContactDir, "record"))
	if os.Getenv("MOTIF_CONTACT_RECORD") == "1" || recErr == nil {
		if err := os.WriteFile(path, raw, 0o600); err != nil { // #nosec G306 -- a committed fixture, no secret.
			t.Fatal(err)
		}
		return
	}
	committed, err := os.ReadFile(path) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatalf("offsets.json is missing (record it with the file %s/record): %v", offsetContactDir, err)
	}
	var want []offsetResult
	if err := json.Unmarshal(committed, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Fatalf("%d results, committed %d", len(got), len(want))
	}
	for i := range got {
		w, g := want[i], got[i]
		if g.File != w.File || g.StartMs != w.StartMs || g.End != w.End || g.PCMMs < w.PCMMs-offsetToleranceMs || g.PCMMs > w.PCMMs+offsetToleranceMs {
			t.Errorf("%s from %d ms: got %+v, committed %+v", g.File, g.StartMs, g, w)
		}
	}
}
