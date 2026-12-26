// Command loadrun is the load run of FEAT-047: it generates the library, seeds
// the stack, starts the sessions and measures the sending side at the D-083
// scale (`task load:run`). main.go holds the flags and the live world, run.go
// the steps, sample.go the sampling loop, analysis.go and summary.go the
// analysis and the summary.
package main

// The generated library of the load run (FEAT-047.3): eight FLAC files, one
// tone each, written on the host into a directory that compose.load.yaml
// mounts read-only as the server_folder library.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// libraryTones are the eight tones, one per session: SessionTones of the tone
// check, as whole Hz.
var libraryTones = func() []int {
	t := make([]int, len(SessionTones))
	for i, hz := range SessionTones {
		t[i] = int(hz)
	}
	return t
}()

const (
	// libraryImage is the image that decodes the files in the stack, so that
	// the files are made by the program that will read them.
	libraryImage = "motif-audio:local"
	// libraryOutDir is where the host directory is mounted in the container.
	libraryOutDir = "/out"
	// durationTolerance is how far the length of an existing file may be from
	// the wanted one before it is made again.
	durationTolerance = time.Second
)

// libraryFileName is the name of the file of one tone.
func libraryFileName(tone int) string { return "tone-" + strconv.Itoa(tone) + "hz.flac" }

// libraryFFmpegArgs are the arguments of ffmpeg for one file: a sine at tone
// mixed with low-level pink noise (so that FLAC cannot shrink it to nothing
// and a bandwidth number means something), 44.1 kHz, 16 bit, stereo. This is
// the command of the contact test (e2e/testdata/contact/load/flac.json). The
// output is a file, not a pipe: ffmpeg can only write the total sample count
// into a file it can seek in.
func libraryFFmpegArgs(tone, seconds int, out string) []string {
	d := strconv.Itoa(seconds)
	return []string{
		"-hide_banner", "-nostdin", "-y",
		"-f", "lavfi", "-i", "sine=frequency=" + strconv.Itoa(tone) + ":sample_rate=44100:duration=" + d,
		"-f", "lavfi", "-i", "anoisesrc=color=pink:amplitude=0.02:sample_rate=44100:duration=" + d,
		"-filter_complex", "[0:a][1:a]amix=inputs=2:duration=first:normalize=0,aformat=sample_fmts=s16:channel_layouts=stereo[a]",
		"-map", "[a]", "-c:a", "flac", "-f", "flac", out,
	}
}

// libraryDockerArgs are the arguments of `docker` that make one file named
// name in hostDir: no network, the directory mounted, ffmpeg as the entry point.
func libraryDockerArgs(hostDir string, tone, seconds int, name string) []string {
	args := []string{"run", "--rm", "--network", "none", "-v", hostDir + ":" + libraryOutDir, "--entrypoint", "ffmpeg", libraryImage}
	return append(args, libraryFFmpegArgs(tone, seconds, libraryOutDir+"/"+name)...)
}

// dockerRunner runs `docker` with args. It is a variable of generateLibrary so
// that tests need no Docker.
type dockerRunner func(ctx context.Context, args []string) error

func execDocker(ctx context.Context, args []string) error {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput() // #nosec G204 -- fixed program, arguments built above.
	if err != nil {
		tail := out
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		return fmt.Errorf("docker %s: %w\n%s", args[0], err, tail)
	}
	return nil
}

// generateLibrary makes the eight files of seconds each in dir (created when
// missing) and skips a file that exists with that length. It returns the
// number of files it made. run nil means the real docker.
func generateLibrary(ctx context.Context, dir string, seconds int, out io.Writer, run dockerRunner) (made int, err error) {
	if seconds < 1 {
		return 0, fmt.Errorf("library file length must be at least 1 s, got %d", seconds)
	}
	if run == nil {
		run = execDocker
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil { // #nosec G301 -- a test directory a container must read.
		return 0, err
	}
	// The container user (65532) writes into it; harmless for a test folder.
	if err := os.Chmod(abs, 0o777); err != nil { // #nosec G302 -- see above.
		return 0, err
	}
	for _, tone := range libraryTones {
		name := libraryFileName(tone)
		final := filepath.Join(abs, name)
		if got, err := flacDuration(final); err == nil && absDuration(got-time.Duration(seconds)*time.Second) <= durationTolerance {
			fmt.Fprintf(out, "library file %s exists (%s)\n", name, got.Round(time.Second))
			continue
		}
		part := "." + name + ".part"
		partPath := filepath.Join(abs, part)
		_ = os.Remove(partPath)
		fmt.Fprintf(out, "making %s (%d s)\n", name, seconds)
		if err := run(ctx, libraryDockerArgs(abs, tone, seconds, part)); err != nil {
			_ = os.Remove(partPath)
			return made, fmt.Errorf("make %s: %w", name, err)
		}
		if err := os.Rename(partPath, final); err != nil {
			return made, err
		}
		_ = os.Chmod(final, 0o644) // #nosec G302 -- readable by the server container.
		made++
	}
	return made, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

var errNotFLAC = errors.New("not a FLAC file with a STREAMINFO block")

// flacDuration reads the length from the STREAMINFO block at the start of a
// FLAC file: sample rate (20 bits) and total samples (36 bits).
func flacDuration(path string) (time.Duration, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the load library folder.
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	var b [26]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return 0, errNotFLAC
	}
	return parseFLACDuration(b[:])
}

func parseFLACDuration(b []byte) (time.Duration, error) {
	if len(b) < 26 || string(b[:4]) != "fLaC" || b[4]&0x7f != 0 { // block type 0 = STREAMINFO
		return 0, errNotFLAC
	}
	rate := uint64(b[18])<<12 | uint64(b[19])<<4 | uint64(b[20])>>4
	total := uint64(b[21]&0x0f)<<32 | uint64(binary.BigEndian.Uint32(b[22:26]))
	if rate == 0 || total == 0 {
		return 0, errNotFLAC
	}
	// total has 36 bits and rate 20: both fit an int64.
	return time.Duration(total) * time.Second / time.Duration(rate), nil //nolint:gosec // see above
}
