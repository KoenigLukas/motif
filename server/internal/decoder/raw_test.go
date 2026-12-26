//go:build unix

package decoder

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The raw-mode tests (FEAT-044.3, ADR 0077 point 6) run the real Helper with
// this test binary as ffmpeg. Seeing "pipe:0" in its arguments, the fake
// copies its standard input to its standard output (so a round trip is the
// identity) and acts on the script in rawFakeEnv, which the test sets.
const rawFakeEnv = "MOTIF_DECODER_FAKE_RAW"

type rawFakeScript struct {
	Dir    string `json:"dir"` // where the fake writes "pid" and "args"
	Exit   int    `json:"exit"`
	Stderr string `json:"stderr"`
}

// fakeRawTool is the fake ffmpeg of the raw mode.
func fakeRawTool(args []string) int {
	var s rawFakeScript
	if err := json.Unmarshal([]byte(os.Getenv(rawFakeEnv)), &s); err != nil {
		fmt.Fprintln(os.Stderr, "no script")
		return 1
	}
	_ = os.WriteFile(filepath.Join(s.Dir, "args"), []byte(strings.Join(args, " ")), 0o600)
	_ = os.WriteFile(filepath.Join(s.Dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	if slices.Contains(args, "-fd") {
		fmt.Fprintln(os.Stderr, "unexpected -fd in the raw mode")
		return 1
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "Input/output error")
		return 1
	}
	if s.Exit != 0 {
		fmt.Fprintln(os.Stderr, s.Stderr)
	}
	return s.Exit
}

// rawHarness is a helper whose ffprobe does not exist: the raw mode must
// never start it. dir receives the fake's pid and args.
func rawHarness(t *testing.T, maxProcs int, script rawFakeScript) (*harness, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarnessWith(t, &Helper{FFmpeg: exe, FFprobe: "/nonexistent/ffprobe", MaxProcs: maxProcs})
	dir := filepath.Join(h.dir, "raw")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script.Dir = dir
	data, _ := json.Marshal(script)
	t.Setenv(rawFakeEnv, string(data))
	return h, dir
}

func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

// The raw mode's ffmpeg arguments are the ones the contact test recorded
// (FEAT-044.1). Read from the committed golden, so a re-record keeps them in
// step.
func TestRawDecodeArgsMatchContactGolden(t *testing.T) {
	data, err := os.ReadFile("../../e2e/testdata/contact/bluetooth/decoder-raw-pcm.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Relied map[string]struct {
			Args                       []string `json:"args"`
			ExitCode                   int      `json:"exitCode"`
			FrequencyKeptAt1kHz        bool     `json:"frequencyKeptAt1kHz"`
			OutputRateWithin1PercentOf bool     `json:"outputRateWithin1PercentOf"`
			TailFlushedAtEOF           bool     `json:"tailFlushedAtEOF"`
		} `json:"relied"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	run, ok := golden.Relied["tone_44100_probesize32_analyzeduration0"]
	if !ok {
		t.Fatal("the golden has no run tone_44100_probesize32_analyzeduration0")
	}
	if !run.FrequencyKeptAt1kHz || !run.OutputRateWithin1PercentOf || !run.TailFlushedAtEOF || run.ExitCode != 0 {
		t.Fatalf("the golden no longer records the chosen arguments as good: %+v", run)
	}
	if got := rawDecodeArgs(44100); !slices.Equal(got, run.Args) {
		t.Errorf("rawDecodeArgs(44100) = %q\ngolden            %q", got, run.Args)
	}
	// 48 kHz: the recorded pass-through run plus the same probe options.
	pass := golden.Relied["tone_48000_passthrough"].Args
	probe := []string{"-probesize", "32", "-analyzeduration", "0"}
	want := slices.Concat(pass[:3], probe, pass[3:])
	if got := rawDecodeArgs(48000); !slices.Equal(got, want) {
		t.Errorf("rawDecodeArgs(48000) = %q\nwant              %q", got, want)
	}
	for _, a := range rawDecodeArgs(44100) {
		if a == "nobuffer" {
			t.Error("-fflags nobuffer loses frames (the golden); never use it")
		}
	}
}

// Verifies: FR-AUDIO-001 (the capture stream goes through the decoder and
// comes back as one stream; no ffprobe, the recorded arguments, the
// descriptor as ffmpeg's standard input).
func TestRawRoundTrip(t *testing.T) {
	h, dir := rawHarness(t, 4, rawFakeScript{})
	r, w := pipe(t)
	s, err := h.client(5*time.Second).OpenRaw(t.Context(), r, 44100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	_ = r.Close() // the helper holds its own duplicate
	want := Analysis{Format: "s16le", Codec: "pcm_s16le", SampleRate: 44100, Channels: 2, BitsPerSample: 16}
	if got := s.Analysis(); !reflect.DeepEqual(got, want) {
		t.Errorf("Analysis = %+v, want %+v", got, want)
	}
	data := pcmPattern(3*pcmChunk + 4004)
	go func() {
		_, _ = w.Write(data)
		_ = w.Close()
	}()
	got, err := io.ReadAll(s)
	if err != nil {
		t.Fatalf("ReadAll: %v (want a clean io.EOF)", err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("read %d bytes, not the %d written", len(got), len(data))
	}
	if err := s.Err(); err != nil {
		t.Errorf("Err() = %v after a clean end", err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	if string(args) != strings.Join(rawDecodeArgs(44100), " ") {
		t.Errorf("ffmpeg args %q, want %q", args, strings.Join(rawDecodeArgs(44100), " "))
	}
}

// rawExchange sends payload with f's descriptor as the request and returns
// the helper's refusal (or nil when it accepted with an analysis).
func rawExchange(t *testing.T, sock string, f *os.File, payload string) error {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	uc := conn.(*net.UnixConn)
	frame := appendFrame(nil, frameRequest, []byte(payload))
	raw, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var werr error
	if err := raw.Control(func(fd uintptr) {
		_, _, werr = uc.WriteMsgUnix(frame, syscall.UnixRights(int(fd)), nil)
	}); err != nil || werr != nil {
		t.Fatal(err, werr)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	typ, body, err := readFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	if typ == frameAnalysis {
		return nil
	}
	return trailerError(body, true)
}

// Verifies: ADR 0073 point 2 (the helper refuses anything the raw mode does
// not explicitly allow, and the file mode still takes only regular files).
func TestRawRefusals(t *testing.T) {
	h, _ := rawHarness(t, 4, rawFakeScript{})
	good := `{"startMs":0,"raw":{"format":"s16le","rate":44100,"channels":2}}`
	regular, _ := h.file("regular", fakeScript{PCM: 8})
	r, w := pipe(t)

	t.Run("regular file in raw mode", func(t *testing.T) {
		wantError(t, rawExchange(t, h.sock, regular, good), KindUnreadable, "not a pipe")
		_, err := h.client(5*time.Second).OpenRaw(t.Context(), regular, 44100)
		wantError(t, err, KindUnreadable, "not a pipe")
	})
	t.Run("pipe write end in raw mode", func(t *testing.T) {
		_, err := h.client(5*time.Second).OpenRaw(t.Context(), w, 44100)
		wantError(t, err, KindUnreadable, "not a pipe")
	})
	t.Run("pipe in file mode", func(t *testing.T) {
		_, err := h.client(5*time.Second).Open(t.Context(), r, 0)
		wantError(t, err, KindUnreadable, "not a regular file")
	})
	for _, bad := range []string{
		`{"raw":{"format":"s16le","rate":96000,"channels":2}}`,
		`{"raw":{"format":"s24le","rate":44100,"channels":2}}`,
		`{"raw":{"format":"s16le","rate":44100,"channels":1}}`,
		`{"raw":{"format":"s16le","rate":44100,"channels":2,"extra":1}}`,
		`{"startMs":5,"raw":{"format":"s16le","rate":44100,"channels":2}}`,
	} {
		t.Run("description "+bad, func(t *testing.T) {
			wantError(t, rawExchange(t, h.sock, r, bad), KindUnreadable, "invalid request")
		})
	}
	t.Run("rate refused by the client", func(t *testing.T) {
		c := &Client{SocketPath: filepath.Join(h.dir, "nothing-listens.sock")}
		_, err := c.OpenRaw(t.Context(), r, 22050)
		wantError(t, err, KindUnsupported, "22050 Hz")
	})
	t.Run("accepted", func(t *testing.T) {
		if err := rawExchange(t, h.sock, r, good); err != nil {
			t.Fatalf("a good raw request was refused: %v", err)
		}
	})
}
