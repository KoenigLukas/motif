//go:build e2e

package e2e

// Contact test of the load run (FEAT-047.1, ADR 0074 "Real program first"): it
// records how the real programs answer every call the load harness will make,
// and the committed files in testdata/contact/load/ are what the parsers and
// fakes of FEAT-047.2 to .5 are built from. Against the committed files it
// fails when a program answers in a different shape.
//
//	task test:e2e RUN='TestLoadContact'
//
// To record the fixtures again, set MOTIF_CONTACT_RECORD=1 or create the empty
// file testdata/contact/load/record (the toolchain wrapper passes no
// environment variables into its container, so the file is the way there);
// delete it before committing.
//
// Verifies: NFR-SYS-003 (server side: the programs the load run measures), CON-AUDIO-001 and ADR 0069
// (unknown clients and idle connections on the media port).
// Expected run time: about 90 s for the stack and 2 min for the subtests.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	contactDir = "testdata/contact/load"
	// contactSeconds is the length of the generated file.
	contactSeconds = 60
	// nominalRate is what a 48 kHz, 16 bit, stereo capture grows by per second.
	nominalRate = captureRate * captureFrameBytes
)

// ffmpegArgs makes the load run's kind of file: a sine at 523 Hz mixed with
// low-level pink noise (so that FLAC cannot shrink it to nothing and a
// bandwidth number means something), 44.1 kHz, 16 bit, stereo. It is written
// to a file inside the container and not to a pipe, because ffmpeg can only
// put the total sample count into the STREAMINFO of a file it can seek in.
func ffmpegArgs(seconds int, out string) []string {
	return []string{
		"-hide_banner", "-nostdin", "-y",
		"-f", "lavfi", "-i", "sine=frequency=523:sample_rate=44100:duration=" + strconv.Itoa(seconds),
		"-f", "lavfi", "-i", "anoisesrc=color=pink:amplitude=0.02:sample_rate=44100:duration=" + strconv.Itoa(seconds),
		"-filter_complex", "[0:a][1:a]amix=inputs=2:duration=first:normalize=0,aformat=sample_fmts=s16:channel_layouts=stereo[a]",
		"-map", "[a]", "-c:a", "flac", out,
	}
}

// ---- fixtures: record, or compare ------------------------------------------

func contactRecording(t *testing.T) bool {
	t.Helper()
	if os.Getenv("MOTIF_CONTACT_RECORD") == "1" {
		return true
	}
	_, err := os.Stat(filepath.Join(serverDir(t), "e2e", contactDir, "record"))
	return err == nil
}

// fixture records data as the committed file name when recording, and returns
// nil then; otherwise it returns the committed file, which must exist.
func fixture(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	path := filepath.Join(serverDir(t), "e2e", contactDir, name)
	if contactRecording(t) {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil { // #nosec G306 -- a committed fixture, no secret.
			t.Fatal(err)
		}
		return nil
	}
	want, err := os.ReadFile(path) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatalf("fixture %s is missing (record it with MOTIF_CONTACT_RECORD=1 or the record file): %v", name, err)
	}
	return want
}

func prettyJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	return append(buf.Bytes(), '\n')
}

func marshalFacts(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// jsonPaths lists the key paths of a JSON document, array elements as "[]".
func jsonPaths(t *testing.T, raw []byte) []string {
	t.Helper()
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	set := map[string]bool{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				p := prefix + "." + k
				set[p] = true
				walk(p, c)
			}
		case []any:
			for _, c := range x {
				walk(prefix+"[]", c)
			}
		}
	}
	walk("", doc)
	return slices.Sorted(func(yield func(string) bool) {
		for p := range set {
			if !yield(p) {
				return
			}
		}
	})
}

// requireSamePaths fails when the answer's key paths differ from the committed ones.
func requireSamePaths(t *testing.T, what string, got, want []byte) {
	t.Helper()
	g, w := jsonPaths(t, got), jsonPaths(t, want)
	if !slices.Equal(g, w) {
		t.Errorf("%s: the key paths differ from the committed fixture\n got %v\nwant %v", what, g, w)
	}
}

var (
	numRe   = regexp.MustCompile(`[0-9]+(\.[0-9]+)?`)
	unitRe  = regexp.MustCompile(`N(ki?B|Mi?B|Gi?B|Ti?B|B)\b`)
	hexIDRe = regexp.MustCompile(`\b[0-9a-f]{32}\b|\b[0-9a-f]{12}\b|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|([0-9a-f]{2}:){5}[0-9a-f]{2}`)
	tsRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z `)
)

// valueShape replaces numbers by N and byte units by U: "1.5MB / 20kB" is "NU / NU".
func valueShape(v string) string {
	return unitRe.ReplaceAllString(numRe.ReplaceAllString(v, "N"), "NU")
}

// lineShape normalises a log line: Docker's timestamp is dropped, numbers and
// 32-digit IDs are replaced.
func lineShape(l string) string {
	l = tsRe.ReplaceAllString(l, "")
	return numRe.ReplaceAllString(hexIDRe.ReplaceAllString(l, "<id>"), "N")
}

func (f *playbackFixture) as(st *testing.T) func() {
	ft, stt, rt, at := f.t, f.s.t, f.receiver.t, f.admin.t
	f.t, f.s.t, f.receiver.t, f.admin.t = st, st, st, st
	return func() { f.t, f.s.t, f.receiver.t, f.admin.t = ft, stt, rt, at }
}

// ---- helpers over the real programs ----------------------------------------

type receiverClientInfo struct {
	HostID       string `json:"hostId"`
	Running      bool   `json:"running"`
	StartedAt    string `json:"startedAt"`
	CaptureBytes int64  `json:"captureBytes"`
}

// listClients is GET /clients of the receiver: the cheap way to read capture sizes.
func (r *receiverClient) listClients() ([]receiverClientInfo, []byte) {
	r.t.Helper()
	code, body := r.do("GET", "/clients")
	if code != 200 {
		r.t.Fatalf("receiver GET /clients answered %d", code)
	}
	var out []receiverClientInfo
	if err := json.Unmarshal(body, &out); err != nil {
		r.t.Fatalf("receiver GET /clients: %v\n%s", err, body)
	}
	return out, body
}

func (r *receiverClient) captureBytes(hostID string) int64 {
	r.t.Helper()
	list, _ := r.listClients()
	for _, c := range list {
		if c.HostID == hostID {
			return c.CaptureBytes
		}
	}
	return -1
}

// dockerOut runs docker and returns stdout and stderr separately.
func dockerOut(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", args...) // #nosec G204 -- arguments of a test.
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	return o.String(), e.String(), err
}

type snapStatusDoc struct {
	Result struct {
		Server struct {
			Groups []struct {
				ID       string `json:"id"`
				StreamID string `json:"stream_id"`
				Clients  []struct {
					ID        string `json:"id"`
					Connected bool   `json:"connected"`
				} `json:"clients"`
			} `json:"groups"`
			Streams []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"streams"`
		} `json:"server"`
	} `json:"result"`
}

// clientIDs returns the IDs of all clients with their connected flag and the stream of their group.
func (d snapStatusDoc) clients() map[string]struct {
	Connected bool
	Stream    string
} {
	out := map[string]struct {
		Connected bool
		Stream    string
	}{}
	for _, g := range d.Result.Server.Groups {
		for _, c := range g.Clients {
			out[c.ID] = struct {
				Connected bool
				Stream    string
			}{c.Connected, g.StreamID}
		}
	}
	return out
}

// snapRPC posts a JSON-RPC request to snapserver's HTTP control port from inside the audio
// container (1780 is never published; the image has no curl, so bash opens the socket as
// the health check does). It returns the response headers and body, and how long it took.
func (f *playbackFixture) snapRPC(method string) (header string, body []byte, took time.Duration) {
	f.t.Helper()
	req := `{"id":1,"jsonrpc":"2.0","method":"` + method + `"}`
	script := fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/1780; printf 'POST /jsonrpc HTTP/1.0\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s' >&3; cat <&3`, len(req), req)
	start := time.Now()
	out, errOut, err := dockerOut(f.t, "exec", f.s.container("audio"), "bash", "-c", script)
	took = time.Since(start)
	if err != nil {
		f.t.Fatalf("snapserver %s: %v\n%s\n%s", method, err, out, errOut)
	}
	h, b, ok := strings.Cut(out, "\r\n\r\n")
	if !ok {
		f.t.Fatalf("snapserver %s: no HTTP header in %q", method, out)
	}
	// snapserver 0.31.0 answers with the JSON and then a second, empty HTTP response on
	// the same connection; the first JSON value is the answer. The header returned is
	// the first one, the body replaced by a marker, and what followed it.
	dec := json.NewDecoder(strings.NewReader(b))
	var first json.RawMessage
	if err := dec.Decode(&first); err != nil {
		f.t.Fatalf("snapserver %s: no JSON in %q", method, b)
	}
	tail := strings.TrimSpace(b[dec.InputOffset():])
	return h + "\r\n\r\n<body>\r\n" + tail, first, took
}

func (f *playbackFixture) snapStatus() (raw []byte, doc snapStatusDoc) {
	f.t.Helper()
	_, raw, _ = f.snapRPC("Server.GetStatus")
	if err := json.Unmarshal(raw, &doc); err != nil {
		f.t.Fatalf("Server.GetStatus: %v\n%s", err, raw)
	}
	return raw, doc
}

// logLines returns the lines of a container's log (both streams, Docker's timestamps first).
func (f *playbackFixture) logLines(service string) []string {
	f.t.Helper()
	out, errOut, err := dockerOut(f.t, "logs", "--timestamps", f.s.container(service))
	if err != nil {
		f.t.Fatalf("docker logs %s: %v", service, err)
	}
	return strings.Split(strings.TrimRight(out+errOut, "\n"), "\n")
}

// lineTime parses Docker's timestamp of a log line.
func lineTime(l string) (time.Time, bool) {
	ts, _, ok := strings.Cut(l, " ")
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, err == nil
}

// linesBetween keeps the lines of the log whose timestamp is in [from, to], in
// time order (stdout and stderr arrive as two streams).
func linesBetween(lines []string, from, to time.Time) []string {
	var out []string
	for _, l := range lines {
		if t, ok := lineTime(l); ok && !t.Before(from) && !t.After(to) {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := lineTime(out[i])
		b, _ := lineTime(out[j])
		return a.Before(b)
	})
	return out
}

// removedPipe is snapserver looking for the pipe of a session that was just
// removed. When a read of it is still under way at that moment, snapserver
// opens it again for up to ten seconds; whether it is, depends on timing.
var removedPipe = regexp.MustCompile(`\[Error\] \((AsioStream\) Error reading message: Bad file descriptor|PipeStream\) failed to open fifo "[^"]*/session-[^"]*": 2)`)

// requireKnownLines fails for a warning or error line whose shape the committed
// log does not hold. Information lines are not checked: which of them appear
// (a resync, a buffer notice) depends on timing.
func requireKnownLines(t *testing.T, what string, got []string, committed []byte) {
	t.Helper()
	known := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(committed)), "\n") {
		known[lineShape(l)] = true
	}
	for _, l := range got {
		if removedPipe.MatchString(l) {
			continue
		}
		if (strings.Contains(l, "[Error]") || strings.Contains(l, "[Warning]")) && !known[lineShape(l)] {
			t.Errorf("%s: an error or warning line the committed fixture has no shape for: %q", what, l)
		}
	}
}

// ---- the test --------------------------------------------------------------

// TestLoadContact is one stack and four subtests, run in order: each uses what the one before left.
func TestLoadContact(t *testing.T) {
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Load contact speaker")
	lib := f.newLibrary("Load contact")

	var flac []byte
	var item, sid, mc string

	t.Run("flac_decoder_and_session", func(t *testing.T) {
		defer f.as(t)()
		flac = f.makeFLAC(contactSeconds)
		item = f.upload(lib, "", "load-contact-523hz.flac", flac)
		sid, mc = f.startFileOK(sp, lib, item)
		pcm := f.awaitCapture(mc, heardWithin, "sound of the generated file", func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows+2 })
		toneErr := "ok"
		if err := checkTone(pcm, 523, minToneWindows); err != nil {
			toneErr = err.Error()
		}
		sess := f.session(sid)
		facts := map[string]any{
			"ffmpegCommand":   "ffmpeg " + strings.Join(ffmpegArgs(contactSeconds, "/tmp/tone.flac"), " "),
			"seconds":         contactSeconds,
			"bytes":           len(flac),
			"bitrateKbps":     float64(len(flac)) * 8 / contactSeconds / 1000,
			"uploadAccepted":  true,
			"sessionPlays":    true,
			"toneCheck523Hz":  toneErr,
			"sessionFile":     fileOf(sess),
			"sessionMembers":  memberStatuses(sess),
			"sessionSpeakers": 1,
		}
		got := marshalFacts(t, facts)
		want := fixture(t, "flac.json", got)
		if want != nil {
			var w struct {
				Bytes int `json:"bytes"`
			}
			if err := json.Unmarshal(want, &w); err != nil {
				t.Fatal(err)
			}
			if len(flac) < w.Bytes*8/10 || len(flac) > w.Bytes*12/10 {
				t.Errorf("the generated FLAC has %d bytes, the committed run had %d (more than 20%% apart)", len(flac), w.Bytes)
			}
			requireSamePaths(t, "the session's file object", marshalFacts(t, fileOf(sess)), marshalFacts(t, mustFile(t, want)))
		}
		if toneErr != "ok" {
			t.Logf("the tone check of the generated file says: %s", toneErr)
		}
	})

	t.Run("docker_stats", func(t *testing.T) {
		defer f.as(t)()
		var ids []string
		for _, svc := range []string{"server", "db", "audio", "decoder", "receiver", "node-sim"} {
			ids = append(ids, f.s.container(svc))
		}
		start := time.Now()
		out, errOut, err := dockerOut(t, append([]string{"stats", "--no-stream", "--format", "{{json .}}"}, ids...)...)
		took := time.Since(start)
		if err != nil {
			t.Fatalf("docker stats: %v\n%s\n%s", err, out, errOut)
		}
		t.Logf("docker stats --no-stream for %d containers took %s", len(ids), took)
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != len(ids) {
			t.Fatalf("docker stats printed %d lines for %d containers:\n%s", len(lines), len(ids), out)
		}
		// Container names and IDs are the only parts that differ per run; they are
		// kept in the fixture as they came, the comparison ignores them.
		want := fixture(t, "docker-stats.jsonl", []byte(out))
		if want == nil {
			return
		}
		shapes := map[string]map[string]bool{}
		var wantKeys []string
		for _, l := range strings.Split(strings.TrimSpace(string(want)), "\n") {
			var m map[string]string
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("committed line %q: %v", l, err)
			}
			wantKeys = slices.Sorted(func(yield func(string) bool) {
				for k := range m {
					if !yield(k) {
						return
					}
				}
			})
			for k, v := range m {
				if shapes[k] == nil {
					shapes[k] = map[string]bool{}
				}
				shapes[k][valueShape(v)] = true
			}
		}
		for _, l := range lines {
			var m map[string]string
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("docker stats line %q: %v", l, err)
			}
			keys := slices.Sorted(func(yield func(string) bool) {
				for k := range m {
					if !yield(k) {
						return
					}
				}
			})
			if !slices.Equal(keys, wantKeys) {
				t.Errorf("docker stats fields %v, committed %v", keys, wantKeys)
			}
			for k, v := range m {
				switch k {
				case "Container", "Name", "ID":
					if v == "" {
						t.Errorf("docker stats field %s is empty", k)
					}
				default:
					if !shapes[k][valueShape(v)] {
						t.Errorf("docker stats %s = %q (shape %q), committed shapes %v", k, v, valueShape(v), shapes[k])
					}
				}
			}
		}
	})

	t.Run("source_stall", func(t *testing.T) {
		defer f.as(t)()
		f.stallContact(sid, mc)
	})

	t.Run("unknown_clients", func(t *testing.T) {
		defer f.as(t)()
		// A fresh session: the first one may have reached the end of its file by now.
		f.stopIfLive(sid)
		f.waitLocal(sp, "cleared node after the session", stateWithin, cleared)
		f.waitNotJoined(sp)
		f.unknownClientsContact(sp, lib, item)
	})
}

func mustFile(t *testing.T, factsJSON []byte) map[string]any {
	t.Helper()
	var d struct {
		File map[string]any `json:"sessionFile"`
	}
	if err := json.Unmarshal(factsJSON, &d); err != nil {
		t.Fatal(err)
	}
	return d.File
}

// makeFLAC generates the file inside the motif-audio image, the program that will read it.
func (f *playbackFixture) makeFLAC(seconds int) []byte {
	f.t.Helper()
	name := "motif-load-contact-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	f.t.Cleanup(func() { _, _, _ = dockerOut(f.t, "rm", "-f", "-v", name) })
	version := docker(f.t, "run", "--rm", "--network", "none", "--entrypoint", "ffmpeg", audioImage, "-version")
	f.t.Logf("ffmpeg: %s", strings.SplitN(version, "\n", 2)[0])
	args := append([]string{"run", "--name", name, "--network", "none", "--entrypoint", "ffmpeg", audioImage}, ffmpegArgs(seconds, "/tmp/tone.flac")...)
	if out, errOut, err := dockerOut(f.t, args...); err != nil {
		f.t.Fatalf("ffmpeg: %v\n%s\n%s", err, out, errOut)
	}
	dst := filepath.Join(f.t.TempDir(), "tone.flac")
	docker(f.t, "cp", name+":/tmp/tone.flac", dst)
	data, err := os.ReadFile(dst) // #nosec G304 -- a temporary file of this test.
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

type captureSample struct {
	Ms    int64 `json:"ms"` // since the stall began
	Bytes int64 `json:"bytes"`
}

// rate is bytes per second over the samples in [fromMs, toMs).
func rate(s []captureSample, fromMs, toMs int64) float64 {
	var first, last *captureSample
	for i := range s {
		if s[i].Ms >= fromMs && s[i].Ms < toMs {
			if first == nil {
				first = &s[i]
			}
			last = &s[i]
		}
	}
	if first == nil || last == first {
		return 0
	}
	return float64(last.Bytes-first.Bytes) / (float64(last.Ms-first.Ms) / 1000)
}

// stallContact freezes the decoder container (the source of the PCM) twice while
// the session plays, for 3 s and for 8 s, and records the capture's growth, the
// silence in the capture and snapclient's log around it. Only the 3 s stall is
// the one of the brief; the 8 s one shows what a stall beyond the server's
// read-ahead does.
func (f *playbackFixture) stallContact(sid, mc string) {
	t := f.t
	t.Helper()
	if p := positionMs(f.session(sid)); p < 0 || p > 20000 {
		t.Fatalf("the session of the 60 s file is at %d ms: too late for the stalls", p)
	}
	decoder := f.s.container("decoder")
	t.Cleanup(func() { _, _, _ = dockerOut(t, "unpause", decoder) })

	windowStart := time.Now()
	var samples []captureSample
	var stalls []stallRun
	sample := func() {
		samples = append(samples, captureSample{Ms: time.Since(windowStart).Milliseconds(), Bytes: f.receiver.captureBytes(mc)})
	}
	until := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
			sample()
		}
	}
	for _, d := range []time.Duration{3 * time.Second, 8 * time.Second} {
		until(5 * time.Second)
		sample()
		run := stallRun{Requested: d, At: time.Now(), BytesAt: samples[len(samples)-1].Bytes}
		docker(t, "pause", decoder)
		until(d)
		docker(t, "unpause", decoder)
		run.Resume = time.Now()
		sample()
		run.BytesResume = samples[len(samples)-1].Bytes
		until(7 * time.Second)
		run.SessionStatus = f.session(sid).status
		stalls = append(stalls, run)
	}
	end := time.Now()

	// The capture as a whole, before it is truncated: where it holds exact silence.
	pcm := f.receiver.capture(mc)
	runs := zeroRuns(pcm, captureRate/100) // at least 10 ms

	var out []map[string]any
	for _, s := range stalls {
		at := func(t time.Time) int64 { return t.Sub(windowStart).Milliseconds() }
		rBefore := rate(samples, at(s.At)-5000, at(s.At))
		rDuring := rate(samples, at(s.At), at(s.Resume))
		rAfter := rate(samples, at(s.Resume)+2000, at(s.Resume)+7000)
		var silent []map[string]int64
		var longest int64
		for _, r := range runs {
			// Frames written while the stall lasted and for the stream buffer after it.
			startMs := (int64(r.startFrame)*captureFrameBytes - s.BytesAt) * 1000 / nominalRate
			if startMs < -1500 || startMs > s.Resume.Sub(s.At).Milliseconds()+8000 {
				continue
			}
			lengthMs := int64(r.frames) * 1000 / captureRate
			silent = append(silent, map[string]int64{"startMsAfterStallBegan": startMs, "lengthMs": lengthMs})
			longest = max(longest, lengthMs)
		}
		out = append(out, map[string]any{
			"requestedMs":              s.Requested.Milliseconds(),
			"actualMs":                 s.Resume.Sub(s.At).Milliseconds(),
			"bytesPerSecondBefore":     int64(rBefore),
			"bytesPerSecondDuring":     int64(rDuring),
			"bytesPerSecondAfter":      int64(rAfter),
			"captureKeepsGrowing":      rDuring > nominalRate*8/10,
			"silentRunsMin10ms":        silent,
			"longestSilentMs":          longest,
			"silenceInCapture":         longest >= 100,
			"sessionHTTPStatus7sAfter": s.SessionStatus,
			"capturedBytesDuringStall": s.BytesResume - s.BytesAt,
		})
	}
	facts := map[string]any{
		"nominalBytesPerSecond": nominalRate,
		"stalls":                out,
	}
	got := marshalFacts(t, facts)
	t.Logf("stall: %s", got)
	if want := fixture(t, "stall-facts.json", got); want != nil {
		var wm struct {
			Stalls []map[string]any `json:"stalls"`
		}
		if err := json.Unmarshal(want, &wm); err != nil {
			t.Fatal(err)
		}
		for i, ws := range wm.Stalls {
			if i > 0 {
				break // the 8 s stall is recorded for the reader; the 3 s one is the contract
			}
			for _, k := range []string{"captureKeepsGrowing", "silenceInCapture"} {
				if i < len(out) && out[i][k] != ws[k] {
					t.Errorf("stall %d: %s = %v, committed %v", i, k, out[i][k], ws[k])
				}
			}
		}
	}
	if r := out[0]["bytesPerSecondBefore"].(int64); r < nominalRate*8/10 || r > nominalRate*12/10 { //nolint:forcetypeassert // built above
		t.Errorf("capture rate before the stall %d B/s, want about %d", r, nominalRate)
	}
	fixture(t, "stall-capture-samples.json", marshalFacts(t, struct {
		Samples []captureSample `json:"samples"`
	}{samples}))

	// snapclient's stderr as the receiver container logged it, verbatim, and what the
	// server and the decoder said in the same window.
	var events strings.Builder
	for _, s := range stalls {
		fmt.Fprintf(&events, "# decoder frozen %s, resumed %s (UTC), %d ms\n", s.At.UTC().Format(time.RFC3339Nano), s.Resume.UTC().Format(time.RFC3339Nano), s.Resume.Sub(s.At).Milliseconds())
	}
	for _, svc := range []string{"receiver", "server", "decoder", "audio"} {
		lines := quiet(linesBetween(f.logLines(svc), windowStart.Add(-time.Second), end.Add(time.Second)))
		name := "stall-" + svc + ".log"
		if svc == "receiver" {
			name = "stall-snapclient.log"
		}
		if want := fixture(t, name, []byte(events.String()+quietNote+strings.Join(lines, "\n")+"\n")); want != nil && svc == "receiver" {
			requireKnownLines(t, "snapclient during the stalls", lines, want)
			// What a stall looks like to snapclient: it reports the underrun and then has no chunks.
			for _, s := range []string{"(Stream) Exception: Not enough frames available", "(Stream) No chunks available"} {
				if countLines(lines, s) == 0 {
					t.Errorf("snapclient's log holds no %q line during the stalls", s)
				}
			}
		}
	}
}

type stallRun struct {
	SessionStatus        int // HTTP status of getPlaybackSession 7 s after the resume
	Requested            time.Duration
	At, Resume           time.Time
	BytesAt, BytesResume int64
}

type zeroRun struct{ startFrame, frames int }

// zeroRuns finds the stretches of at least min frames in which both channels are exactly zero.
func zeroRuns(pcm []byte, minFrames int) []zeroRun {
	var out []zeroRun
	start := -1
	n := len(pcm) / captureFrameBytes
	for i := 0; i <= n; i++ {
		zero := i < n && pcm[i*4] == 0 && pcm[i*4+1] == 0 && pcm[i*4+2] == 0 && pcm[i*4+3] == 0
		switch {
		case zero && start < 0:
			start = i
		case !zero && start >= 0:
			if i-start >= minFrames {
				out = append(out, zeroRun{start, i - start})
			}
			start = -1
		}
	}
	return out
}

// quietNote is written at the top of the logs that quiet filtered.
const quietNote = "# left out: snapserver's ControlServer and ControlSessionHTTP lines (one pair per JSON-RPC call: the server's reconcile polls and this test's probes) and the server's request lines of sendHeartbeat and getReadiness\n"

// quiet drops the log lines that every call and heartbeat writes, so that a fixture holds what is specific to the event.
func quiet(lines []string) []string {
	var out []string
	for _, l := range lines {
		switch {
		case strings.Contains(l, "(ControlServer)"), strings.Contains(l, "(ControlSessionHTTP)"), strings.Contains(l, "Failed to shudown socket"):
		case strings.Contains(l, `"msg":"request"`) && (strings.Contains(l, `"sendHeartbeat"`) || strings.Contains(l, `"getReadiness"`)):
		default:
			out = append(out, l)
		}
	}
	return out
}

func countLines(lines []string, substr string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, substr) {
			n++
		}
	}
	return n
}

// unknownClientsContact connects a snapclient under an ID the server never issued,
// holds idle TCP connections on the media port, and truncates a running capture.
func (f *playbackFixture) unknownClientsContact(sp simSpeaker, lib, item string) {
	t := f.t
	t.Helper()
	sid, mc := f.startFileOK(sp, lib, item)
	facts := map[string]any{}
	timings := map[string]int64{}
	phase := time.Now()

	// Truncating a running client's capture (the load run does it every 10 s): the
	// size starts again from zero and the file keeps growing.
	f.awaitCapture(mc, heardWithin, "sound before the truncation", func(pcm []byte) bool { return len(pcm) > 4*nominalRate })
	sizeBefore := f.receiver.captureBytes(mc)
	f.receiver.truncate(mc)
	time.Sleep(1500 * time.Millisecond)
	sizeAfter := f.receiver.captureBytes(mc)
	facts["truncateWhileRunning"] = map[string]bool{"sizeBeforeAboveOneSecond": sizeBefore > nominalRate, "sizeAfterBelowBefore": sizeAfter < sizeBefore, "keepsGrowing": sizeAfter > 0}

	hdr, _, took := f.snapRPC("Server.GetStatus")
	timings["getStatusThroughDockerExecMs"] = took.Milliseconds()
	baseRaw, base := f.snapStatus()
	facts["baselineClients"] = len(base.clients())
	if _, ok := base.clients()[mc]; !ok {
		t.Fatalf("the baseline status holds no media client %s of the session: %s", mc, baseRaw)
	}
	fixtureHeader := []byte(strings.ReplaceAll(hdr, "\r\n", "\n") + "\n")

	// A random 128-bit ID the server did not issue.
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		t.Fatal(err)
	}
	random := hex.EncodeToString(idBytes)
	req, _ := json.Marshal(map[string]any{"hostId": random, "host": "audio", "port": 1704})
	if c, out := f.receiver.post("/clients", req); c != 201 {
		t.Fatalf("the receiver did not start the random client: %d %s", c, out)
	}
	posted := time.Now()
	var withRandom []byte
	waitFor(t, 30*time.Second, "the random client listed as connected by Server.GetStatus", func() bool {
		raw, doc := f.snapStatus()
		c, ok := doc.clients()[random]
		if ok && c.Connected {
			withRandom = raw
			facts["randomClientListedConnected"] = true
			facts["randomClientStream"] = c.Stream
		}
		return ok && c.Connected
	})
	timings["randomClientListedAfterMs"] = time.Since(posted).Milliseconds()

	// It stays: the reconcile only parks a connected unknown client on the lobby.
	stays := true
	for range 8 {
		time.Sleep(time.Second)
		_, doc := f.snapStatus()
		if c, ok := doc.clients()[random]; !ok || !c.Connected || c.Stream != "lobby" {
			stays = false
		}
	}
	facts["randomClientStaysConnectedOnLobby8s"] = stays
	rcap := f.receiver.capture(random)
	facts["randomClientCaptureHoldsSound"] = loudWindows(rcap) > 0
	facts["randomClientCaptureBytesAbove1s"] = len(rcap) > nominalRate
	timings["randomClientCaptureBytes"] = int64(len(rcap))
	_, doc := f.snapStatus()
	sc, sok := doc.clients()[mc]
	facts["sessionClientStillOnItsStream"] = sok && sc.Connected && sc.Stream != "lobby"

	// Kill it: the client is disconnected, and the reconcile deletes the record.
	if c, _ := f.receiver.do("DELETE", "/clients/"+random); c != 204 {
		t.Fatalf("receiver DELETE /clients/%s answered %d", random, c)
	}
	killed := time.Now()
	// Whether a poll sees the disconnected record before the reconcile deletes it is a
	// matter of milliseconds; the record has the shape of a connected one with connected=false.
	facts["removedAfterKill"] = false
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if _, d := f.snapStatus(); d.clients()[random].Stream == "" {
			facts["removedAfterKill"] = true
			timings["removedAfterKillMs"] = time.Since(killed).Milliseconds()
			break
		}
	}

	// 20 idle TCP connections on the media port, held for 10 s, with no byte sent.
	idleFrom := time.Now()
	hold := exec.CommandContext(t.Context(), "docker", "exec", f.s.container("audio"), "bash", "-c", // #nosec G204 -- fixed script.
		`for i in $(seq 10 29); do eval "exec $i<>/dev/tcp/127.0.0.1/1704"; done; sleep 10`)
	if err := hold.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Process.Kill(); _ = hold.Wait() })
	time.Sleep(2 * time.Second)
	established := docker(t, "exec", f.s.container("audio"), "bash", "-c",
		`awk '$2 ~ /:06A8$/ && $4=="01"' /proc/net/tcp | wc -l`)
	n, _ := strconv.Atoi(strings.TrimSpace(established))
	facts["establishedOnPort1704MinusTheSessionClient"] = n - 1
	capStart, capAt := f.receiver.captureBytes(mc), time.Now()
	idleRaw, idleDoc := f.snapStatus()
	_, _, withIdleTook := f.snapRPC("Server.GetStatus")
	timings["getStatusWith20IdleConnectionsThroughDockerExecMs"] = withIdleTook.Milliseconds()
	facts["statusClientsEqualBaselineWithIdleConnections"] = slices.Equal(sortedKeys(idleDoc.clients()), sortedKeys(base.clients()))
	time.Sleep(5 * time.Second)
	capRate := float64(f.receiver.captureBytes(mc)-capStart) / time.Since(capAt).Seconds()
	facts["sessionCaptureRateNominalDuringIdleConnections"] = capRate > nominalRate*8/10 && capRate < nominalRate*12/10
	_ = hold.Wait()
	time.Sleep(time.Second)
	idleLines := linesBetween(f.logLines("audio"), idleFrom, time.Now())
	facts["snapserverNewConnectionLines"] = countLines(idleLines, "StreamServer::NewConnection")
	facts["snapserverEndOfFileErrorLinesAtClose"] = countLines(idleLines, "Error reading message header of length 0: End of file")
	facts["snapserverHelloLines"] = countLines(idleLines, "Hello from")
	_, finalDoc := f.snapStatus()
	facts["statusClientsEqualBaselineAfterClose"] = slices.Equal(sortedKeys(finalDoc.clients()), sortedKeys(base.clients()))

	var warns []string
	for _, l := range linesBetween(f.logLines("server"), phase, time.Now()) {
		if strings.Contains(l, "unknown client") {
			warns = append(warns, l)
		}
	}
	facts["serverLogLinesAboutUnknownClients"] = len(warns)

	doc2 := map[string]any{"facts": facts, "timings": timings,
		"note": "an unknown client is one the server did not issue: the reconcile leaves a connected one on the lobby and deletes the record of a disconnected one; timings include docker exec"}
	t.Logf("unknown clients: %s", marshalFacts(t, doc2))
	got := marshalFacts(t, doc2)
	snapLines := quiet(linesBetween(f.logLines("audio"), phase, time.Now()))
	warnBody := strings.Join(warns, "\n")
	if warnBody == "" {
		warnBody = "# no line of the server's log mentions an unknown client while the client sat on the lobby"
	}
	checks := map[string][]byte{
		"getstatus-baseline.json":      prettyJSON(t, baseRaw),
		"getstatus-random-client.json": prettyJSON(t, withRandom),
		"getstatus-idle-tcp.json":      prettyJSON(t, idleRaw),
		"getstatus-http-response.txt":  fixtureHeader,
		"snapserver.log":               []byte(quietNote + strings.Join(snapLines, "\n") + "\n"),
		"server-unknown-client.log":    []byte(warnBody + "\n"),
	}
	want := fixture(t, "unknown-clients-facts.json", got)
	if want == nil {
		for name, data := range checks {
			fixture(t, name, data)
		}
	} else {
		var w struct {
			Facts map[string]any `json:"facts"`
		}
		if err := json.Unmarshal(want, &w); err != nil {
			t.Fatal(err)
		}
		gotFacts, _ := json.Marshal(facts)
		wantFacts, _ := json.Marshal(w.Facts)
		var a, b map[string]any
		_ = json.Unmarshal(gotFacts, &a)
		_ = json.Unmarshal(wantFacts, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("the unknown-client facts changed\n got %s\nwant %s", gotFacts, wantFacts)
		}
		for _, name := range []string{"getstatus-baseline.json", "getstatus-random-client.json", "getstatus-idle-tcp.json"} {
			requireSamePaths(t, name, checks[name], fixture(t, name, nil))
		}
		requireKnownLines(t, "snapserver", snapLines, fixture(t, "snapserver.log", nil))
	}
	f.stopIfLive(sid)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	})
}

// post sends a JSON body to the receiver's control interface.
func (r *receiverClient) post(path string, body []byte) (int, []byte) {
	r.t.Helper()
	req, err := http.NewRequestWithContext(r.t.Context(), http.MethodPost, r.base+path, bytes.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		r.t.Fatalf("receiver POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}
