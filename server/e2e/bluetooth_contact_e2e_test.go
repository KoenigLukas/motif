//go:build e2e

package e2e

// Contact test of the decoder's raw mode (FEAT-044.1, ADR 0074 "Real program first",
// ADR 0073, ADR 0077 point 6): it records how the real FFmpeg of the motif-audio image,
// the binary the decoder container runs, converts raw s16le stereo 44.1 kHz PCM read from
// a pipe to s16le stereo 48 kHz on standard output, and the committed file
// testdata/contact/bluetooth/decoder-raw-pcm.json is what FEAT-044.3 is built from.
// Against the committed file it fails when ffmpeg behaves differently in a part the
// file's "relied" section records.
//
//	task test:e2e RUN='TestBluetoothDecoderContact'
//
// To record the file again, set MOTIF_CONTACT_RECORD=1 or create the empty file
// testdata/contact/bluetooth/record (the toolchain wrapper passes no environment
// variables into its container, so the file is the way there); delete it before
// committing. See testdata/contact/bluetooth/README.md.
//
// ffmpeg runs directly with docker exec in a container of the image, not through the
// server. The container is started first, so the latency numbers do not include
// the start of a container (they do include the start of the ffmpeg process).
//
// Verifies: FR-AUDIO-001 (the decoder side of the Bluetooth capture upload).
// Expected run time: about 2 min.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	btContactDir  = "testdata/contact/bluetooth"
	btContactFile = "decoder-raw-pcm.json"
	btToneHz      = 1000.0
	btToneDBFS    = -12.0
	btChunk       = 20 * time.Millisecond
)

// btSeg is a stretch of the input: seconds of tone, or of silence on an open pipe.
type btSeg struct {
	Seconds float64
	Stall   bool
}

type btRun struct {
	Name     string
	InRate   int
	InOpts   []string // before -i: the options whose effect on latency is recorded
	Segments []btSeg
}

type btEvent struct {
	At time.Duration
	N  int
}

type btResult struct {
	Args    []string
	InBytes int64
	Out     []byte
	First   time.Duration // first input write to first output byte, -1 for none
	Events  []btEvent     // output reads, relative to the first input write
	// StallFrom and StallTo are relative to the first input write; both zero without a stall.
	StallFrom time.Duration
	StallTo   time.Duration
	// CloseAt is when the input was closed, relative to the first input write.
	CloseAt  time.Duration
	Alive    bool // still running when the stall ended
	ExitCode int
	ExitIn   time.Duration // after the input was closed
	Stderr   string
}

// btFixture records data when recording is on and returns nil then; otherwise it
// returns the committed file.
func btFixture(t *testing.T, data []byte) []byte {
	t.Helper()
	dir := filepath.Join(serverDir(t), "e2e", btContactDir)
	path := filepath.Join(dir, btContactFile)
	_, statErr := os.Stat(filepath.Join(dir, "record"))
	if os.Getenv("MOTIF_CONTACT_RECORD") == "1" || statErr == nil {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil { // #nosec G306 -- a committed fixture, no secret.
			t.Fatal(err)
		}
		return nil
	}
	want, err := os.ReadFile(path) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatalf("fixture %s is missing (record it with MOTIF_CONTACT_RECORD=1 or the record file): %v", btContactFile, err)
	}
	return want
}

// btArgs is the argument list under test.
func btArgs(r btRun) []string {
	args := []string{"-nostdin", "-v", "error"}
	args = append(args, r.InOpts...)
	return append(args, "-f", "s16le", "-ar", strconv.Itoa(r.InRate), "-ac", "2", "-i", "pipe:0",
		"-f", "s16le", "-ar", "48000", "-ac", "2", "pipe:1")
}

// btTone returns n stereo frames of the tone starting at frame pos.
func btTone(pos, n, rate int) []byte {
	amp := math.Pow(10, btToneDBFS/20) * 32767
	buf := make([]byte, n*4)
	for i := 0; i < n; i++ {
		v := int16(math.Round(amp * math.Sin(2*math.Pi*btToneHz*float64(pos+i)/float64(rate))))
		binary.LittleEndian.PutUint16(buf[i*4:], uint16(v))   // #nosec G115 -- two's complement bytes.
		binary.LittleEndian.PutUint16(buf[i*4+2:], uint16(v)) // #nosec G115 -- two's complement bytes.
	}
	return buf
}

// btExec runs ffmpeg in the container, feeding the segments in real time.
func btExec(t *testing.T, container string, r btRun) btResult {
	t.Helper()
	res := btResult{Args: btArgs(r)}
	cmd := exec.CommandContext(t.Context(), "docker", append([]string{"exec", "-i", container, "ffmpeg"}, res.Args...)...) // #nosec G204 -- arguments of a test.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var out bytes.Buffer
	start := time.Now() // the first input write is at this time
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 64*1024)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				mu.Lock()
				res.Events = append(res.Events, btEvent{time.Since(start), n})
				out.Write(buf[:n])
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	pos := 0
	elapsed := time.Duration(0)
	chunkFrames := int(btChunk) * r.InRate / int(time.Second)
	for _, seg := range r.Segments {
		d := time.Duration(seg.Seconds * float64(time.Second))
		if seg.Stall {
			res.StallFrom, res.StallTo = elapsed, elapsed+d
			time.Sleep(time.Until(start.Add(elapsed + d)))
			elapsed += d
			mu.Lock()
			res.Alive = cmd.ProcessState == nil
			mu.Unlock()
			continue
		}
		for end := elapsed + d; elapsed < end; elapsed += btChunk {
			time.Sleep(time.Until(start.Add(elapsed)))
			if _, err := stdin.Write(btTone(pos, chunkFrames, r.InRate)); err != nil {
				t.Fatalf("write to ffmpeg: %v (stderr %q)", err, stderr.String())
			}
			pos += chunkFrames
			res.InBytes += int64(chunkFrames * 4)
		}
	}
	res.CloseAt = time.Since(start)
	closedAt := time.Now()
	_ = stdin.Close()

	waitErr := make(chan error, 1)
	go func() { <-readDone; waitErr <- cmd.Wait() }()
	select {
	case err := <-waitErr:
		res.ExitIn = time.Since(closedAt)
		var ee *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &ee):
			res.ExitCode = ee.ExitCode()
		default:
			res.ExitCode = -1
		}
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		res.ExitCode = -2
	}
	mu.Lock()
	defer mu.Unlock()
	res.Out = append([]byte(nil), out.Bytes()...)
	res.Stderr = strings.TrimSpace(stderr.String())
	res.First = -1
	if len(res.Events) > 0 {
		res.First = res.Events[0].At
	}
	return res
}

// btBytesBetween sums the output read in [from, to).
func btBytesBetween(ev []btEvent, from, to time.Duration) int {
	n := 0
	for _, e := range ev {
		if e.At >= from && e.At < to {
			n += e.N
		}
	}
	return n
}

// btToneKept reports whether in every whole 100 ms window of the output but the first
// and last the tone at 1 kHz is at least 10 times stronger than at 900 and 1100 Hz,
// and how many windows were checked.
func btToneKept(pcm []byte) (ok bool, windows int) {
	frames := len(pcm) / 4
	ok = true
	for w := 1; (w+2)*windowFrames <= frames; w++ {
		mono := make([]float64, windowFrames)
		for i := range mono {
			o := (w*windowFrames + i) * 4
			mono[i] = float64(int16(binary.LittleEndian.Uint16(pcm[o:]))) / 32768 // #nosec G115 -- two's complement bytes.
		}
		p := goertzel(mono, btToneHz, captureRate)
		if p < 10*goertzel(mono, 900, captureRate) || p < 10*goertzel(mono, 1100, captureRate) {
			ok = false
		}
		windows++
	}
	return ok && windows > 0, windows
}

func btPeakDBFS(pcm []byte) float64 {
	var peak int
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(pcm[i:]))) // #nosec G115 -- two's complement bytes.
		if v < 0 {
			v = -v
		}
		peak = max(peak, v)
	}
	if peak == 0 {
		return -200
	}
	return math.Round(20*math.Log10(float64(peak)/32768)*10) / 10
}

func btMs(d time.Duration) int64 { return d.Milliseconds() }

func btRound3(f float64) float64 { return math.Round(f*1000) / 1000 }

// btFacts splits what was seen into what the build relies on and what is only recorded.
func btFacts(r btRun, res btResult) (relied, observed map[string]any) {
	outFrames := len(res.Out) / 4
	inFrames := res.InBytes / 4
	ratio := 0.0
	if res.InBytes > 0 {
		ratio = float64(len(res.Out)) / float64(res.InBytes)
	}
	want := 48000.0 / float64(r.InRate)
	toneOK, windows := btToneKept(res.Out)
	gaps := zeroRuns(res.Out, captureRate/100)
	tail := btBytesBetween(res.Events, res.CloseAt, time.Hour) // what arrived after the input was closed
	expectedFrames := float64(inFrames) * 48000 / float64(r.InRate)

	relied = map[string]any{
		"args":                       res.Args,
		"producesOutput":             len(res.Out) > 0,
		"exitCode":                   res.ExitCode,
		"stderrEmpty":                res.Stderr == "",
		"outputRateWithin1PercentOf": math.Abs(ratio/want-1) < 0.01,
		"frequencyKeptAt1kHz":        toneOK,
		"zeroRunsOver10ms":           len(gaps),
		"tailFlushedAtEOF":           math.Abs(float64(outFrames)-expectedFrames) < 0.01*expectedFrames,
		"peakAboutMinus12DBFS":       math.Abs(btPeakDBFS(res.Out)-btToneDBFS) < 1.0,
	}
	observed = map[string]any{
		"inputOptions":           r.InOpts,
		"inputBytes":             res.InBytes,
		"outputBytes":            len(res.Out),
		"outputToInputRatio":     btRound3(ratio),
		"expectedRatio":          btRound3(want),
		"outputFrames":           outFrames,
		"expectedOutputFrames":   int64(expectedFrames),
		"firstOutputAfterInput":  btMs(res.First),
		"bytesAfterInputClosed":  tail,
		"exitAfterInputClosedMs": btMs(res.ExitIn),
		"toneWindowsChecked":     windows,
		"peakDBFS":               btPeakDBFS(res.Out),
		"stderr":                 res.Stderr,
	}
	if res.StallTo > 0 {
		settle := 3 * time.Second
		during := btBytesBetween(res.Events, res.StallFrom+settle, res.StallTo)
		resumed := btBytesBetween(res.Events, res.StallTo, res.StallTo+2*time.Second)
		relied["noOutputInLast7sOfStall"] = during == 0
		relied["stillRunningAtStallEnd"] = res.Alive
		relied["outputResumesWithin2sAfterStall"] = resumed > 0
		observed["stallMs"] = btMs(res.StallTo - res.StallFrom)
		observed["outputBytesFirst3sOfStall"] = btBytesBetween(res.Events, res.StallFrom, res.StallFrom+settle)
		observed["outputBytesLast7sOfStall"] = during
		observed["outputBytes2sAfterStall"] = resumed
		firstAfter := time.Duration(-1)
		for _, e := range res.Events {
			if e.At >= res.StallTo {
				firstAfter = e.At - res.StallTo
				break
			}
		}
		observed["firstOutputAfterStallEndedMs"] = btMs(firstAfter)
	}
	return relied, observed
}

func btJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// Verifies: FR-AUDIO-001
func TestBluetoothDecoderContact(t *testing.T) {
	t.Parallel()
	name := "motif-bt-contact-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	// Not dockerOut: the test's context is already cancelled when cleanups run.
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) // #nosec G204 -- a name made here.
	docker(t, "run", "-d", "--name", name, "--network", "none", "--entrypoint", "sleep", audioImage, "900")
	version := strings.SplitN(docker(t, "exec", name, "ffmpeg", "-version"), "\n", 2)[0]
	t.Logf("ffmpeg: %s", version)

	tone4 := []btSeg{{Seconds: 4}}
	stall := []btSeg{{Seconds: 4}, {Seconds: 10, Stall: true}, {Seconds: 3}}
	probe := []string{"-probesize", "32", "-analyzeduration", "0"}
	nobuf := []string{"-fflags", "nobuffer"}
	both := append(append([]string{}, nobuf...), probe...)
	runs := []btRun{
		{Name: "tone_44100_default", InRate: 44100, Segments: tone4},
		{Name: "tone_44100_probesize32_analyzeduration0", InRate: 44100, InOpts: probe, Segments: tone4},
		{Name: "tone_44100_fflags_nobuffer", InRate: 44100, InOpts: nobuf, Segments: tone4},
		{Name: "tone_44100_nobuffer_probesize32_analyzeduration0", InRate: 44100, InOpts: both, Segments: tone4},
		{Name: "stall10s_44100_default", InRate: 44100, Segments: stall},
		{Name: "stall10s_44100_nobuffer_probesize32_analyzeduration0", InRate: 44100, InOpts: both, Segments: stall},
		{Name: "tone_48000_passthrough", InRate: 48000, Segments: tone4},
	}

	relied := map[string]any{}
	observed := map[string]any{}
	first := map[string]int64{}
	for _, r := range runs {
		res := btExec(t, name, r)
		rel, obs := btFacts(r, res)
		relied[r.Name], observed[r.Name] = rel, obs
		first[r.Name] = btMs(res.First)
		t.Logf("%s: relied %v observed %v", r.Name, rel, obs)
	}
	facts := map[string]any{
		"ffmpeg":   version,
		"image":    audioImage,
		"tone":     map[string]any{"hz": btToneHz, "dbfs": btToneDBFS, "inputChunkMs": btChunk.Milliseconds(), "pacing": "real time, one write per chunk"},
		"relied":   relied,
		"observed": observed,
	}
	got, err := json.MarshalIndent(facts, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	want := btFixture(t, got)
	if want == nil {
		return
	}
	var wm, gm map[string]any
	if err := json.Unmarshal(want, &wm); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got, &gm); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wm["relied"], gm["relied"]) {
		t.Errorf("ffmpeg's raw PCM behaviour differs from the committed %s\nrelied now:\n%s\ncommitted:\n%s", btContactFile, btJSON(gm["relied"]), btJSON(wm["relied"]))
	}
	// Latency is recorded, not asserted tightly: at most twice the committed value plus 2 s.
	wobs, _ := wm["observed"].(map[string]any)
	for n, f := range first {
		o, _ := wobs[n].(map[string]any)
		old, _ := o["firstOutputAfterInput"].(float64)
		if float64(f) > 2*old+2000 {
			t.Errorf("%s: first output after %d ms, committed %.0f ms", n, f, old)
		}
	}
}
