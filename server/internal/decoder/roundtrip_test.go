//go:build unix

package decoder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// The round-trip tests run the real Helper on a real Unix socket, with this
// test binary as a fake ffprobe and ffmpeg: the helper starts it with
// fakeEnv set (inherited), and TestMain then acts out the script that the
// test wrote into the file it passes. The fake opens the input the way the
// real tools do with "fd:3": reading fd 3 from its current offset, so a
// missing rewind between ffprobe and ffmpeg would show.
const fakeEnv = "MOTIF_DECODER_FAKE_TOOL"

// fakeScript is what the passed file holds.
type fakeScript struct {
	Probe        json.RawMessage `json:"probe"`
	ProbeExit    int             `json:"probeExit"`
	ProbeStderr  string          `json:"probeStderr"`
	PCM          int             `json:"pcm"`
	FFmpegExit   int             `json:"ffmpegExit"`
	FFmpegStderr string          `json:"ffmpegStderr"`
	// ProbeAwaitsFFmpeg makes the fake ffprobe answer only once the fake
	// ffmpeg waits at its gate; "too-early" tells that it read the file.
	ProbeAwaitsFFmpeg bool   `json:"probeAwaitsFFmpeg"`
	HangBeforePCM     bool   `json:"hangBeforePCM"`
	HangAfterPCM      bool   `json:"hangAfterPCM"`
	Dir               string `json:"dir"` // where the fake ffmpeg writes "pid" and "args"
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) == "1" {
		os.Exit(fakeTool(os.Args[1:]))
	}
	_ = os.Setenv(fakeEnv, "1")
	os.Exit(m.Run())
}

// fakeTool is the fake ffprobe (arguments with -show_streams) or ffmpeg.
func fakeTool(args []string) int {
	gated := slices.Contains(args, "ffmetadata")
	if slices.Contains(args, "pipe:0") && !gated {
		return fakeRawTool(args)
	}
	input := ""
	for i, a := range args {
		if a == "-i" && i+1 < len(args) && i >= 2 && args[i-2] == "-fd" && args[i-1] == "3" {
			input = args[i+1]
		}
	}
	if input != "fd:" {
		fmt.Fprintln(os.Stderr, "No such file or directory")
		return 1
	}
	file := os.NewFile(3, "fd:3")
	if gated {
		waitAtGate(file)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Permission denied")
		return 1
	}
	var s fakeScript
	if err := json.Unmarshal(data, &s); err != nil {
		fmt.Fprintln(os.Stderr, "Invalid data found when processing input")
		return 1
	}
	if len(args) > 0 && strings.Contains(strings.Join(args, " "), "-show_streams") {
		_ = os.WriteFile(filepath.Join(s.Dir, "probe-pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
		if s.ProbeAwaitsFFmpeg {
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(s.Dir, "waiting-pid")); err == nil {
					break
				}
			}
			if _, err := os.Stat(filepath.Join(s.Dir, "args")); err == nil {
				_ = os.WriteFile(filepath.Join(s.Dir, "too-early"), nil, 0o600)
			}
		}
		if s.ProbeExit != 0 {
			fmt.Fprintln(os.Stderr, s.ProbeStderr)
			return s.ProbeExit
		}
		_, _ = os.Stdout.Write(s.Probe)
		return 0
	}
	_ = os.WriteFile(filepath.Join(s.Dir, "args"), []byte(strings.Join(args, " ")), 0o600)
	_ = os.WriteFile(filepath.Join(s.Dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	if s.HangBeforePCM {
		time.Sleep(time.Hour)
	}
	_, _ = os.Stdout.Write(pcmPattern(s.PCM))
	if s.HangAfterPCM {
		time.Sleep(time.Hour)
	}
	if s.FFmpegStderr != "" {
		fmt.Fprintln(os.Stderr, s.FFmpegStderr)
	}
	return s.FFmpegExit
}

// waitAtGate is the fake ffmpeg before it may read the file: it writes
// "waiting-pid" and waits for the end of standard input, its first input.
func waitAtGate(file *os.File) {
	var s fakeScript
	// ReadAt leaves the offset alone, which the file shares with ffprobe.
	head := make([]byte, 64<<10)
	n, _ := file.ReadAt(head, 0)
	if json.Unmarshal(head[:n], &s) == nil {
		_ = os.WriteFile(filepath.Join(s.Dir, "waiting-pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func pcmPattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

const flacProbe = `{"streams":[{"codec_type":"audio","codec_name":"flac","sample_rate":"44100","channels":1,"bits_per_raw_sample":"16","duration":"2.500000"}],"format":{"format_name":"flac","duration":"2.500000"}}`

// harness is one running helper and a directory for the script files.
type harness struct {
	t    *testing.T
	dir  string
	sock string
	root *os.Root
}

func newHarness(t *testing.T, maxProcs int) *harness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return newHarnessWith(t, &Helper{FFmpeg: exe, FFprobe: exe, MaxProcs: maxProcs})
}

// newHarnessWith serves h on a fresh socket.
func newHarnessWith(t *testing.T, h *Helper) *harness {
	t.Helper()
	// A short directory: a socket path has at most 107 bytes.
	dir, err := os.MkdirTemp("", "dec")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return &harness{t: t, dir: dir, sock: sock, root: root}
}

// file writes a script into its own subdirectory and opens it through
// os.Root, as the server opens library files.
func (h *harness) file(name string, s fakeScript) (*os.File, string) {
	h.t.Helper()
	sub := filepath.Join(h.dir, name)
	if err := os.Mkdir(sub, 0o700); err != nil {
		h.t.Fatal(err)
	}
	s.Dir = sub
	if s.Probe == nil {
		s.Probe = json.RawMessage(flacProbe)
	}
	data, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(sub, "in.json"), data, 0o600); err != nil {
		h.t.Fatal(err)
	}
	f, err := h.root.Open(name + "/in.json")
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = f.Close() })
	return f, sub
}

func (h *harness) client(timeout time.Duration) *Client {
	return &Client{SocketPath: h.sock, FirstPCMTimeout: timeout}
}

// waitGone waits until the fake ffmpeg that wrote dir/pid has exited and
// been reaped.
func waitGone(t *testing.T, dir string) {
	t.Helper()
	waitPidGone(t, dir, "pid")
}

// waitPidGone is waitGone for the process that wrote dir/file.
func waitPidGone(t *testing.T, dir, file string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var pid int
	for pid == 0 {
		if b, err := os.ReadFile(filepath.Join(dir, file)); err == nil {
			pid, _ = strconv.Atoi(string(b))
		}
		if pid == 0 && time.Now().After(deadline) {
			t.Fatal("the fake ffmpeg never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still runs", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func wantError(t *testing.T, err error, kind FailureKind, reason string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *Error", err)
	}
	if e.Kind != kind || (reason != "" && !strings.Contains(e.Reason, reason)) {
		t.Fatalf("err = %v, want kind %s with reason %q", err, kind, reason)
	}
}

// Verifies: NFR-AUDIO-004 (framed 48 kHz s16le stereo, analysis), FR-AUDIO-011
// (file accepted by its analysis), FR-AUDIO-015 (the file opened through
// os.Root is the one decoded).
func TestRoundTripCleanEnd(t *testing.T) {
	h := newHarness(t, 4)
	const n = 3*pcmChunk + 1000 // several PCM frames
	f, _ := h.file("clean", fakeScript{PCM: n})
	s, err := h.client(5*time.Second).Open(t.Context(), f, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	want := Analysis{Format: "flac", Codec: "flac", SampleRate: 44100, Channels: 1, BitsPerSample: 16, DurationMs: ms(2500)}
	if got := s.Analysis(); !reflect.DeepEqual(got, want) {
		t.Errorf("Analysis = %+v, want %+v", got, want)
	}
	got, err := io.ReadAll(s)
	if err != nil {
		t.Fatalf("ReadAll: %v (want a clean io.EOF)", err)
	}
	if !bytes.Equal(got, pcmPattern(n)) {
		t.Errorf("read %d bytes, not the %d the decoder wrote", len(got), n)
	}
	if err := s.Err(); err != nil {
		t.Errorf("Err() = %v after a clean trailer", err)
	}
	if n, err := s.Read(make([]byte, 4)); n != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("Read after the end = %d, %v", n, err)
	}
}

// Verifies: FR-AUDIO-017 (FEAT-232, ADR 0181: ffmpeg exits 0 when the file
// cannot be read on, which is no clean end of the song; a damaged frame that
// ffmpeg plays over still is one)
func TestReadErrorIsNoCleanEnd(t *testing.T) {
	h := newHarness(t, 4)
	for _, tc := range []struct{ name, stderr, reason string }{
		{"disk", "[in#1/flac @ 0x55] Error during demuxing: Input/output error", "read error"},
		{"share", "[in#1/mp3 @ 0x55] Error during demuxing: Stale file handle", "share unavailable"},
		{"damaged-frame", "[aist#1:0/mp3 @ 0x55] Error submitting packet to decoder: Invalid data found when processing input", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := h.file(tc.name, fakeScript{PCM: 4000, FFmpegStderr: tc.stderr})
			s, err := h.client(5*time.Second).Open(t.Context(), f, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			got, err := io.ReadAll(s)
			if len(got) != 4000 {
				t.Errorf("read %d bytes, want all 4000 before the end", len(got))
			}
			if tc.reason == "" {
				if err != nil {
					t.Errorf("err = %v, want a clean end", err)
				}
				return
			}
			wantError(t, err, KindUnreadable, tc.reason)
		})
	}
}

// Verifies: FR-AUDIO-011 (BUG-086: no audio within the open's bound is marked
// as a timeout, which a refusal of the content never is)
func TestOpenPastItsBoundIsATimeout(t *testing.T) {
	h := newHarness(t, 4)
	slow, _ := h.file("slow", fakeScript{HangBeforePCM: true})
	corrupt, _ := h.file("corrupt", fakeScript{ProbeExit: 1, ProbeStderr: "fd:3: Invalid data found when processing input"})
	for _, tc := range []struct {
		file  *os.File
		bound time.Duration
		kind  FailureKind
		want  bool
	}{{slow, 500 * time.Millisecond, KindUnreadable, true}, {corrupt, 5 * time.Second, KindCorrupt, false}} {
		_, err := h.client(tc.bound).Open(t.Context(), tc.file, 0)
		wantError(t, err, tc.kind, "")
		if e := new(Error); !errors.As(err, &e) || e.Timeout != tc.want {
			t.Errorf("%s: Timeout = %v, want %v (%v)", tc.kind, e.Timeout, tc.want, err)
		}
	}
}

// Verifies: FR-AUDIO-011 ("Extension is not evidence": content outside the
// profile and corrupt content are refused before any audio).
func TestRoundTripRefusals(t *testing.T) {
	h := newHarness(t, 4)
	tests := []struct {
		name   string
		script fakeScript
		kind   FailureKind
		reason string
	}{
		{"multichannel", fakeScript{Probe: json.RawMessage(`{"streams":[{"codec_type":"audio","codec_name":"flac","sample_rate":"48000","channels":6}],"format":{"format_name":"flac"}}`)}, KindUnsupported, "6 channels"},
		{"video only", fakeScript{Probe: json.RawMessage(`{"streams":[{"codec_type":"video","codec_name":"h264"}],"format":{"format_name":"mov,mp4,m4a"}}`)}, KindUnsupported, "no audio stream"},
		{"ffprobe finds no media", fakeScript{ProbeExit: 1, ProbeStderr: "fd:3: Invalid data found when processing input"}, KindCorrupt, "invalid data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, dir := h.file(strings.ReplaceAll(tt.name, " ", "-"), tt.script)
			s, err := h.client(5*time.Second).Open(t.Context(), f, 0)
			if s != nil {
				_ = s.Close()
			}
			wantError(t, err, tt.kind, tt.reason)
			if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
				t.Error("ffmpeg ran for a refused file")
			}
		})
	}
}

// ffmpeg loads while ffprobe analyses, but the file reaches it only after the
// analysis passed; for a refused file the waiting ffmpeg is killed.
// Verifies: FR-AUDIO-011 (the decisive check comes first), NFR-PLAY-001.
func TestFFmpegWaitsForTheAnalysis(t *testing.T) {
	h := newHarness(t, 4)
	f, dir := h.file("accepted", fakeScript{PCM: 8, ProbeAwaitsFFmpeg: true})
	s, err := h.client(15*time.Second).Open(t.Context(), f, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(s); err != nil {
		t.Errorf("read: %v", err)
	}
	_ = s.Close()
	waitGone(t, dir)

	f, refused := h.file("refused", fakeScript{ProbeAwaitsFFmpeg: true, ProbeExit: 1, ProbeStderr: "Invalid data found when processing input"})
	_, err = h.client(15*time.Second).Open(t.Context(), f, 0)
	wantError(t, err, KindCorrupt, "invalid data")
	waitPidGone(t, refused, "waiting-pid")
	for _, file := range []string{filepath.Join(dir, "too-early"), filepath.Join(refused, "too-early"), filepath.Join(refused, "args")} {
		if _, err := os.Stat(file); err == nil {
			t.Errorf("%s: ffmpeg read the file before its analysis passed", file)
		}
	}
}

func TestRoundTripMaxProcs(t *testing.T) {
	h := newHarness(t, 1)
	f1, dir := h.file("first", fakeScript{PCM: 8, HangAfterPCM: true})
	s1, err := h.client(5*time.Second).Open(t.Context(), f1, 0)
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := h.file("second", fakeScript{PCM: 8})
	_, err = h.client(5*time.Second).Open(t.Context(), f2, 0)
	// Verifies: FR-AUDIO-017 (review D-2: a capacity refusal is ErrBusy,
	// never a file failure that would skip a good item).
	var fileErr *Error
	if !errors.Is(err, ErrBusy) || errors.As(err, &fileErr) {
		t.Fatalf("Open at the limit = %v, want ErrBusy and no *Error", err)
	}

	_ = s1.Close()
	waitGone(t, dir)
	// The slot is free again once the first connection's handler returns.
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, err := h.client(5*time.Second).Open(t.Context(), f2, 0)
		if err == nil {
			_ = s.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no decode after the slot was freed: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A request without a descriptor is refused: nothing is decoded from a
// connection that brings no open file.
func TestHelperRefusesRequestWithoutDescriptor(t *testing.T) {
	h := newHarness(t, 4)
	conn, err := net.Dial("unix", h.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := writeFrame(conn, frameRequest, []byte(`{"startMs":0}`)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	typ, payload, err := readFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	if typ != frameTrailer {
		t.Fatalf("frame type %q, want a trailer", typ)
	}
	wantError(t, trailerError(payload, true), KindUnreadable, "invalid request")
}
