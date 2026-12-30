//go:build unix

package decoder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/KoenigLukas/motif/server/internal/logging"
)

// inputArgs make ffprobe and ffmpeg read the passed descriptor, their fd 3
// (ExtraFiles[0]). The decoder image pins FFmpeg 7.1.5, whose fd protocol
// takes the descriptor's number via the option `-fd N` (before -i) and the
// input URL `fd:`. It reads that
// descriptor itself, so the decoder never reopens the file and needs no
// permission on library files (ADR 0073 point 2), unlike file:/dev/fd/3,
// whose open checks the inode's permissions against the decoder's user. On a
// regular file the fd protocol is seekable (lseek on its dup of the
// descriptor), so an M4A with its index at the end and -ss work. The dup
// shares the file offset with the helper's descriptor, so the helper seeks it
// back to 0 before every run (rewind).
var inputArgs = []string{"-fd", "3", "-i", "fd:"}

// Bounds of what the helper keeps of its children's output.
const (
	maxProbeOutput  = 1 << 20
	maxStderr       = 4 << 10
	maxRequestBytes = 1024
	pcmChunk        = 32 << 10 // bytes per PCM frame, a multiple of BytesPerFrame
)

// Helper is the decoder side: it serves one decode per connection with
// ffprobe and ffmpeg (ADR 0073 point 2).
type Helper struct {
	FFmpeg  string // path of ffmpeg
	FFprobe string // path of ffprobe
	// MaxProcs caps the decodes that run at once (one ffprobe or ffmpeg
	// process each); a connection beyond it is refused at once with the busy
	// trailer (the client's ErrBusy). Below 1 means 1. A decode holds its slot
	// for the item's whole playing life, and a switch (next, previous, repeat)
	// briefly holds a second one while the old stream closes, so the limit
	// must be at least the concurrent playing sessions plus one per
	// concurrent switch (motif-decoder's default is 16).
	MaxProcs int
	// RequestTimeout bounds the wait for the request after a connection
	// opens. Zero means 10 s.
	RequestTimeout time.Duration
	// Logger receives one record per refused or failed decode. Nil discards.
	Logger *slog.Logger
}

// Serve accepts connections on ln until ctx ends, then closes ln, kills the
// running processes, waits for them and returns nil. It returns an error
// only when accepting fails for another reason than the closed listener.
func (h *Helper) Serve(ctx context.Context, ln *net.UnixListener) error {
	maxProcs := max(h.MaxProcs, 1)
	slots := make(chan struct{}, maxProcs)
	connCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED) {
				h.logger().Warn("accept failed, retrying", "error", err)
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return fmt.Errorf("decoder: accept: %w", err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.handle(connCtx, conn, slots)
		}()
	}
}

func (h *Helper) logger() *slog.Logger {
	return logging.OrDiscard(h.Logger)
}

// handle serves one connection.
func (h *Helper) handle(ctx context.Context, conn *net.UnixConn, slots chan struct{}) {
	defer func() { _ = conn.Close() }()
	timeout := h.RequestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	// On shutdown the wait for the request ends at once, not at the timeout.
	stopRequest := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Unix(1, 0)) })
	f, req, err := receiveRequest(conn)
	if !stopRequest() || ctx.Err() != nil {
		if err == nil {
			_ = f.Close()
		}
		return
	}
	if err != nil {
		h.logger().Warn("request refused", "error", err)
		h.refuse(conn, KindUnreadable, "invalid request")
		return
	}
	defer func() { _ = f.Close() }()
	_ = conn.SetReadDeadline(time.Time{})

	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		h.logger().Warn("decode refused: at the process limit", "maxProcs", cap(slots))
		h.refuseBusy(conn)
		return
	}

	if req.Raw != nil {
		// Raw mode (ADR 0077 point 6): only the read end of a pipe or a
		// socket, never a regular file, so a library file cannot be decoded
		// past the analysis and the input profile this way.
		if !rawSource(f) {
			h.refuse(conn, KindUnreadable, "not a pipe")
			return
		}
	} else if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		h.refuse(conn, KindUnreadable, "not a regular file")
		return
	}

	// The client sends nothing after the request: a read that returns means
	// it closed the connection (or broke the protocol), so the decode stops
	// and its process is killed (exec.CommandContext sends SIGKILL).
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	// On shutdown, a write blocked on a client that does not read fails too.
	stopWrites := context.AfterFunc(ctx, func() { _ = conn.SetWriteDeadline(time.Unix(1, 0)) })
	defer stopWrites()

	if req.Raw != nil {
		h.decodeRaw(ctx, conn, f, *req.Raw)
		return
	}
	// ffmpeg loads while ffprobe analyses, and waits before it touches the file.
	p := h.prepareDecode(ctx, f, req.StartMs)
	defer p.discard()
	a, ok := h.probe(ctx, conn, f)
	if !ok {
		return
	}
	payload, _ := json.Marshal(a) // a plain struct always marshals
	if err := writeFrame(conn, frameAnalysis, payload); err != nil {
		return
	}
	var perr *Error
	if errors.As(CheckProfile(a), &perr) {
		// The client refuses it too; the waiting ffmpeg never reads it.
		h.refuse(conn, perr.Kind, perr.Reason)
		return
	}
	h.decode(ctx, conn, f, p)
}

// refuse sends a failed trailer.
func (h *Helper) refuse(conn *net.UnixConn, kind FailureKind, reason string) {
	payload, _ := json.Marshal(trailer{ExitOK: false, Kind: kind, Reason: reason})
	_ = writeFrame(conn, frameTrailer, payload)
}

// refuseBusy sends the busy trailer: the limit, not the file, refused it.
func (h *Helper) refuseBusy(conn *net.UnixConn) {
	payload, _ := json.Marshal(trailer{Busy: true, Reason: "decoder busy"})
	_ = writeFrame(conn, frameTrailer, payload)
}

// probe runs ffprobe and maps its answer. It reports false when the decode
// ends here (a refusal was sent, or the client is gone).
func (h *Helper) probe(ctx context.Context, conn *net.UnixConn, f *os.File) (Analysis, bool) {
	stdout := &boundedBuffer{max: maxProbeOutput}
	stderr := &boundedBuffer{max: maxStderr}
	cmd := h.command(ctx, h.FFprobe, probeArgs(), f)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := rewind(f); err != nil {
		h.refuse(conn, KindUnreadable, "read error")
		return Analysis{}, false
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return Analysis{}, false
	}
	if err != nil {
		kind, reason := classify(stderr.Bytes(), err)
		h.logger().Info("analysis failed", "kind", kind, "reason", reason)
		h.refuse(conn, kind, reason)
		return Analysis{}, false
	}
	if stdout.truncated {
		h.refuse(conn, KindCorrupt, "analysis too large")
		return Analysis{}, false
	}
	a, err := mapProbe(stdout.Bytes())
	if err != nil {
		h.refuse(conn, KindCorrupt, "analysis not readable")
		return Analysis{}, false
	}
	return a, true
}

// preparedDecode is an ffmpeg that is loaded but waits: its first input is an
// empty metadata file on standard input (decodeArgs), and ffmpeg opens its
// inputs in order, so it opens the library file only once the helper closes
// gate. Loading FFmpeg's libraries takes longer than all else at the start of
// a file, so ffprobe and ffmpeg do it side by side; the file still reaches
// ffmpeg only after ffprobe's analysis and the input profile (ADR 0073).
type preparedDecode struct {
	cmd    *exec.Cmd
	out    io.Reader
	stderr *boundedBuffer
	gate   *os.File // closing it lets ffmpeg open the file
	cancel context.CancelFunc
	err    error // why ffmpeg did not start
	waited bool
}

// prepareDecode starts ffmpeg for f from startMs on, up to its gate.
func (h *Helper) prepareDecode(ctx context.Context, f *os.File, startMs int64) *preparedDecode {
	ctx, cancel := context.WithCancel(ctx)
	p := &preparedDecode{stderr: &boundedBuffer{max: maxStderr}, cancel: cancel}
	wait, gate, err := os.Pipe()
	if err != nil {
		p.err = err
		return p
	}
	defer func() { _ = wait.Close() }() // the child has its own
	p.gate = gate
	p.cmd = h.command(ctx, h.FFmpeg, decodeArgs(startMs), f)
	p.cmd.Stdin = wait
	p.cmd.Stderr = p.stderr
	if p.out, p.err = p.cmd.StdoutPipe(); p.err == nil {
		p.err = p.cmd.Start()
	}
	return p
}

// discard kills an ffmpeg whose output was not streamed to its end and
// releases the rest. The gate closes only after the kill.
func (p *preparedDecode) discard() {
	p.cancel()
	if p.err == nil && !p.waited {
		_ = p.cmd.Wait()
	}
	if p.gate != nil {
		_ = p.gate.Close()
	}
}

// decode lets the prepared ffmpeg read f and streams its output as PCM
// frames, then the trailer.
func (h *Helper) decode(ctx context.Context, conn *net.UnixConn, f *os.File, p *preparedDecode) {
	if p.err != nil {
		h.logger().Error("ffmpeg did not start", "error", p.err)
		h.refuse(conn, KindUnreadable, "decoder could not start")
		return
	}
	if err := rewind(f); err != nil { // ffprobe left the shared offset anywhere
		h.refuse(conn, KindUnreadable, "read error")
		return
	}
	_ = p.gate.Close()
	p.waited = true
	h.stream(ctx, conn, p.cmd, p.out, p.stderr)
}

// decodeRaw runs ffmpeg in the raw mode (ADR 0077 point 6): f is the read end
// of the server's pipe carrying raw PCM as in describes, and becomes ffmpeg's
// standard input. Once ffmpeg runs, the helper sends the analysis frame built
// from in (the client's acceptance), then the PCM frames and the trailer as
// for a file.
//
// This keeps ADR 0073's confinement: the helper still opens no path itself.
// The descriptor is the server's own pipe (fed from the capture upload), not
// a library path, and the helper checks that it is a pipe's read end or a
// socket (rawSource), so no library file reaches ffmpeg this way without
// ffprobe's analysis and the input profile. Neither
// check applies to a stream that is already PCM: there is nothing to probe,
// and probing a live pipe would delay the first output by seconds (the
// contact golden decoder-raw-pcm.json). ffmpeg reads it with the fixed raw
// demuxer options of rawDecodeArgs, so the stream is never interpreted as
// anything but PCM.
func (h *Helper) decodeRaw(ctx context.Context, conn *net.UnixConn, f *os.File, in rawInput) {
	stderr := &boundedBuffer{max: maxStderr}
	// The path is the operator's -ffmpeg flag and the arguments are fixed;
	// the only value from the peer is the rate, validated against rawRates.
	cmd := exec.CommandContext(ctx, h.FFmpeg, rawDecodeArgs(in.Rate)...) //nolint:gosec // G204: see above
	// An *os.File: the child gets the descriptor itself as its fd 0, no copy.
	cmd.Stdin = f
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		h.refuse(conn, KindUnreadable, "decoder could not start")
		return
	}
	if err := cmd.Start(); err != nil {
		h.logger().Error("ffmpeg did not start", "error", err)
		h.refuse(conn, KindUnreadable, "decoder could not start")
		return
	}
	a := Analysis{Format: rawFormat, Codec: "pcm_" + rawFormat, SampleRate: in.Rate, Channels: in.Channels, BitsPerSample: 16}
	payload, _ := json.Marshal(a) // a plain struct always marshals
	if err := writeFrame(conn, frameAnalysis, payload); err != nil {
		_ = cmd.Cancel()
		_ = cmd.Wait()
		return
	}
	h.stream(ctx, conn, cmd, out, stderr)
}

// stream copies a started ffmpeg's output into PCM frames, waits for it and
// sends the trailer (unless the client is gone or the helper shuts down).
func (h *Helper) stream(ctx context.Context, conn *net.UnixConn, cmd *exec.Cmd, out io.Reader, stderr *boundedBuffer) {
	buf := make([]byte, headerSize+pcmChunk)
	for {
		n, rerr := out.Read(buf[headerSize:])
		if n > 0 {
			frame := appendFrame(buf[:0], framePCM, buf[headerSize:headerSize+n])
			if _, werr := conn.Write(frame); werr != nil {
				_ = cmd.Cancel() // the client is gone: kill now
				break
			}
		}
		if rerr != nil {
			break
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return // the client closed or the helper shuts down: nobody reads a trailer
	}
	// ffmpeg takes a read error for the end of the file and exits 0, so its
	// text decides too: a song cut short is no clean end (ADR 0181).
	_, cut := readFailure(stderr.String())
	t := trailer{ExitOK: werr == nil && !cut}
	if !t.ExitOK {
		t.Kind, t.Reason = classify(stderr.Bytes(), werr)
		h.logger().Info("decode failed", "kind", t.Kind, "reason", t.Reason)
	}
	payload, _ := json.Marshal(t)
	_ = writeFrame(conn, frameTrailer, payload)
}

// command builds a child with f as its fd 3, fixed arguments, no shell and
// no standard input unless the caller sets one; a cancelled ctx kills it with SIGKILL.
func (h *Helper) command(ctx context.Context, path string, args []string, f *os.File) *exec.Cmd {
	// The path is the operator's -ffmpeg or -ffprobe flag and the arguments
	// are fixed (probeArgs, decodeArgs); nothing comes from the peer except
	// the start position, formatted as a number.
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // G204: see above
	cmd.ExtraFiles = []*os.File{f}
	cmd.Stdin = nil
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// rewind seeks the passed descriptor to the start: the children read it
// through FFmpeg's fd protocol, which shares the helper's file offset.
func rewind(f *os.File) error {
	_, err := f.Seek(0, io.SeekStart)
	return err
}

// probeArgs are ffprobe's fixed arguments.
func probeArgs() []string {
	return append([]string{"-v", "error", "-show_streams", "-show_format", "-of", "json"}, inputArgs...)
}

// decodeArgs are ffmpeg's fixed arguments: the first audio stream, as s16le
// stereo 48 kHz on standard output (NFR-AUDIO-004), from startMs on. Input 0
// is the gate of preparedDecode, an empty metadata file that ends when the
// file may be read; input 1 is the file.
//
// There is deliberately no -xerror: decoding is tolerant, so ffmpeg conceals
// a damaged frame and plays on. A nonzero exit or a read error still ends the
// stream with a failed trailer, which the server turns into source_error
// (FR-AUDIO-017).
func decodeArgs(startMs int64) []string {
	args := []string{"-nostdin", "-v", "error", "-f", "ffmetadata", "-i", "pipe:0"}
	if startMs > 0 {
		args = append(args, "-ss", fmt.Sprintf("%d.%03d", startMs/1000, startMs%1000))
	}
	return append(append(args, inputArgs...), "-map", "1:a:0", "-vn",
		"-f", "s16le", "-ar", strconv.Itoa(SampleRate), "-ac", strconv.Itoa(Channels), "pipe:1")
}

// rawDecodeArgs are ffmpeg's fixed arguments in the raw mode: s16le stereo at
// rate on standard input, as s16le stereo 48 kHz on standard output
// (NFR-AUDIO-004). They are the ones the contact test recorded
// (testdata/contact/bluetooth/decoder-raw-pcm.json, run
// tone_44100_probesize32_analyzeduration0): -probesize 32 and
// -analyzeduration 0 are required, since the default probing delays the
// first output of a live pipe by seconds; -fflags nobuffer is deliberately
// absent, since it loses about 2 % of the frames and the tail at EOF. At EOF
// ffmpeg flushes and exits 0; a stall with the pipe open gives no output and
// no exit, and the output resumes with the input.
func rawDecodeArgs(rate int) []string {
	return []string{"-nostdin", "-v", "error", "-probesize", "32", "-analyzeduration", "0",
		"-f", rawFormat, "-ar", strconv.Itoa(rate), "-ac", strconv.Itoa(Channels), "-i", "pipe:0",
		"-f", "s16le", "-ar", strconv.Itoa(SampleRate), "-ac", strconv.Itoa(Channels), "pipe:1"}
}

// rawSource reports whether f may be a raw-mode input: a pipe (FIFO) opened
// for reading only, or a stream socket. A write end or a FIFO opened
// read-write is refused: ffmpeg would hold a writer and never see the end of
// the stream. Datagram and other socket types are refused too: the one
// caller passes an os.Pipe.
func rawSource(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	isSocket := fi.Mode()&os.ModeSocket != 0
	if !isSocket && fi.Mode()&os.ModeNamedPipe == 0 {
		return false
	}
	raw, err := f.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	_ = raw.Control(func(fd uintptr) {
		if isSocket {
			typ, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TYPE)
			ok = err == nil && typ == unix.SOCK_STREAM
			return
		}
		fl, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		ok = err == nil && fl&unix.O_ACCMODE == unix.O_RDONLY
	})
	return ok
}

// receiveRequest reads the request frame and the one descriptor sent with it.
func receiveRequest(conn *net.UnixConn) (*os.File, request, error) {
	buf := make([]byte, headerSize+maxRequestBytes)
	oob := make([]byte, syscall.CmsgSpace(4*4)) // room to notice extra descriptors
	n, oobn, flags, _, err := conn.ReadMsgUnix(buf, oob)
	if err != nil {
		return nil, request{}, fmt.Errorf("read request: %w", err)
	}
	fds, ferr := parseRights(oob[:oobn])
	closeAll := func() {
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
	}
	switch {
	case ferr != nil:
		closeAll()
		return nil, request{}, ferr
	case flags&syscall.MSG_CTRUNC != 0 || len(fds) != 1:
		closeAll()
		return nil, request{}, fmt.Errorf("want one descriptor, got %d", len(fds))
	}
	typ, payload, err := readFrame(io.MultiReader(bytes.NewReader(buf[:n]), conn))
	if err == nil && (typ != frameRequest || len(payload) > maxRequestBytes) {
		err = fmt.Errorf("%w: not a request frame", errProtocol)
	}
	var req request
	if err == nil {
		req, err = parseRequest(payload)
	}
	if err != nil {
		closeAll()
		return nil, request{}, err
	}
	syscall.CloseOnExec(fds[0])
	return os.NewFile(uintptr(fds[0]), "decode-input"), req, nil
}

// parseRights returns the descriptors of SCM_RIGHTS messages in oob.
func parseRights(oob []byte) ([]int, error) {
	if len(oob) == 0 {
		return nil, nil
	}
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, fmt.Errorf("control message: %w", err)
	}
	var fds []int
	for i := range msgs {
		got, err := syscall.ParseUnixRights(&msgs[i])
		if err != nil {
			continue // not SCM_RIGHTS
		}
		fds = append(fds, got...)
	}
	return fds, nil
}

// probeOutput is the part of ffprobe's JSON the helper reads.
type probeOutput struct {
	Streams []struct {
		CodecType        string `json:"codec_type"`
		CodecName        string `json:"codec_name"`
		Profile          string `json:"profile"`
		SampleRate       string `json:"sample_rate"`
		Channels         int    `json:"channels"`
		BitsPerSample    int    `json:"bits_per_sample"`
		BitsPerRawSample string `json:"bits_per_raw_sample"`
		Duration         string `json:"duration"`
		Disposition      struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
}

// mapProbe maps ffprobe's JSON to an Analysis of the first audio stream (the
// one ffmpeg's -map 0:a:0 decodes).
func mapProbe(out []byte) (Analysis, error) {
	var p probeOutput
	if err := json.Unmarshal(out, &p); err != nil {
		return Analysis{}, err
	}
	var a Analysis
	video := false
	audio := -1
	for i, s := range p.Streams {
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic != 1 { // cover art is not video
				video = true
			}
		case "audio":
			if audio < 0 {
				audio = i
			}
		}
	}
	duration := p.Format.Duration
	if audio >= 0 {
		s := p.Streams[audio]
		a.Codec = token(s.CodecName)
		if a.Codec == "aac" && s.Profile == "LC" {
			a.Codec = "aac-lc"
		}
		a.SampleRate, _ = strconv.Atoi(s.SampleRate)
		a.Channels = s.Channels
		a.BitsPerSample, _ = strconv.Atoi(s.BitsPerRawSample)
		if a.BitsPerSample == 0 {
			a.BitsPerSample = s.BitsPerSample
		}
		if d := parseSeconds(s.Duration); d != nil {
			a.DurationMs = d
		}
	}
	if a.DurationMs == nil {
		a.DurationMs = parseSeconds(duration)
	}
	a.Format = mapFormat(p.Format.FormatName, a.Codec, video)
	return a, nil
}

// mapFormat names the container as the profile does.
func mapFormat(formatName, codec string, video bool) string {
	names := strings.Split(formatName, ",")
	has := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	switch {
	case has("mp4") || has("m4a") || has("mov"):
		if video {
			return "mp4"
		}
		return "m4a"
	case video:
		return "video"
	case has("ogg"):
		if codec == "vorbis" || codec == "opus" {
			return codec
		}
		return "ogg"
	case has("flac"), has("wav"), has("mp3"):
		return names[0]
	}
	return token(names[0])
}

// token keeps s when it is a short lower-case name, else "unknown"; an empty
// s stays empty.
func token(s string) string {
	if s == "" {
		return ""
	}
	return safeName(s)
}

// parseSeconds parses ffprobe's seconds ("3.000000", "N/A") into ms.
func parseSeconds(s string) *int64 {
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || sec <= 0 || math.IsInf(sec, 0) || math.IsNaN(sec) || sec > 1e9 {
		return nil
	}
	ms := int64(math.Round(sec * 1000))
	return &ms
}

// readFailure returns the fixed reason when text, a child's standard error,
// says that the file could not be read on: the disk or the share failed.
func readFailure(text string) (reason string, failed bool) {
	switch {
	case strings.Contains(text, "Input/output error"):
		return "read error", true
	case strings.Contains(text, "Stale file handle"), strings.Contains(text, "Transport endpoint is not connected"),
		strings.Contains(text, "Host is down"), strings.Contains(text, "Connection timed out"):
		return "share unavailable", true
	}
	return "", false
}

// classify maps a failed child to a kind and a fixed reason. FFmpeg's own
// text is never passed on: it may name paths (IR-AUDIO-003).
func classify(stderr []byte, err error) (FailureKind, string) {
	text := string(stderr)
	reason, unread := readFailure(text)
	switch {
	case strings.Contains(text, "Permission denied"):
		return KindUnreadable, "permission denied"
	case unread:
		return KindUnreadable, reason
	case strings.Contains(text, "matches no streams"), strings.Contains(text, "does not contain any stream"):
		return KindUnsupported, "no audio stream"
	case strings.Contains(text, "Invalid data found"):
		return KindCorrupt, "invalid data"
	case strings.Contains(text, "decod"), strings.Contains(text, "Invalid"), strings.Contains(text, "corrupt"):
		return KindCorrupt, "decoding failed"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return KindUnreadable, "decoder process killed"
		}
		return KindCorrupt, fmt.Sprintf("decoder exited with status %d", ee.ExitCode())
	}
	return KindUnreadable, "decoder could not run"
}

// boundedBuffer keeps the first max bytes written and drops the rest.
type boundedBuffer struct {
	bytes.Buffer
	max       int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room < len(p) {
		b.truncated = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}
