//go:build e2e

package e2e

// Contact test of Spotify Soloist and the pipe sinks (FEAT-066.1, ADR 0082,
// ADR 0074 "Real program first"): it runs the real Soloist and the real
// PipeWire in the image motif-spotify, locked down as in production, through
// every call that works without a real API key. What they answered is committed
// in testdata/spotify/, from which FEAT-066.2 builds its fake Soloist. Against
// the committed files the test fails when a part of their "relied" section
// changes.
//
// TestSpotifyServiceContact runs the image's own program, motif-spotify, with
// the real Soloist, and speaks to it as the server does (FEAT-066.2).
//
//	task test:spotify MOTIF_SOLOIST_DIR=<folder with the binary soloist>
//
// TestSpotifyDownloadContact lets motif-spotify download the real Soloist from
// Spotify and start it (FEAT-066.3), only with MOTIF_SOLOIST_DOWNLOAD=1:
//
//	task test:spotify MOTIF_SOLOIST_DOWNLOAD=1
//
// Soloist is not in the image and must not be redistributed, and the other
// tests never download it: without MOTIF_SOLOIST_DIR they skip. The folder is
// one of the Docker host. Soloist announces itself by mDNS, so the container has a
// bridge network of its own.
//
// To record the files again, set MOTIF_CONTACT_RECORD=1 or create the empty
// file testdata/spotify/record; delete it before committing.
//
// Expected run time: about 2 min after the image is built.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

const (
	spotifyRun = "/run/motif-spotify"
	soloistBin = "/opt/soloist/soloist"
	// pipeBytes is the capacity of a FIFO: 341 ms of the stream format.
	pipeBytes = 65536
)

// spotifyBox is a running container of the image.
type spotifyBox struct {
	t    *testing.T
	name string
}

func startSpotifyBox(t *testing.T, kind string) *spotifyBox {
	t.Helper()
	return runSpotifyImage(t, kind, []string{"--tmpfs", spotifyRun + ":uid=65532,gid=65532,mode=0700"}, "sleep", "900")
}

// runSpotifyImage runs a command in the image, locked down as in production.
func runSpotifyImage(t *testing.T, kind string, options []string, command ...string) *spotifyBox {
	t.Helper()
	dir := os.Getenv("MOTIF_SOLOIST_DIR")
	if dir == "" {
		t.Skip("MOTIF_SOLOIST_DIR is not set: name the Docker host's folder that holds the Spotify Soloist binary (the test never downloads it)")
	}
	return runSpotifyBox(t, kind, append([]string{"--mount", "type=bind,src=" + dir + ",dst=/opt/soloist,readonly"}, options...), command...)
}

// runSpotifyBox is runSpotifyImage without a Soloist.
func runSpotifyBox(t *testing.T, kind string, options []string, command ...string) *spotifyBox {
	t.Helper()
	docker(t, "image", "inspect", spotifyImage)
	name := "motif-spotify-" + kind + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	docker(t, "network", "create", name)
	// Cleanups run last in, first out: the network goes after its container.
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", name).Run() })  // #nosec G204 -- a name made here.
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) // #nosec G204 -- a name made here.
	// Not docker(): the linter would follow the environment variable into it.
	args := append([]string{"run", "-d", "--init", "--name", name, "--network", name, "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true", "--cpus", "2", "--memory", "1g",
		"-w", spotifyRun}, options...)
	run := exec.Command("docker", append(append(args, spotifyImage), command...)...) // #nosec G204 G702 -- a folder the developer names.
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	return &spotifyBox{t: t, name: name}
}

// sh runs a shell script in the container and returns its output and exit code.
func (b *spotifyBox) sh(stdin, script string) (string, int) {
	b.t.Helper()
	cmd := exec.CommandContext(b.t.Context(), "docker", "exec", "-i", b.name, "bash", "-c", script) // #nosec G204 -- arguments of a test.
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		b.t.Fatalf("docker exec: %v", err)
	}
	return strings.TrimSpace(string(out)), cmd.ProcessState.ExitCode()
}

// must is sh for a script that has to succeed.
func (b *spotifyBox) must(script string) string {
	b.t.Helper()
	out, code := b.sh("", script)
	if code != 0 {
		b.t.Fatalf("%s: exit code %d\n%s", script, code, out)
	}
	return out
}

// spotifyProc is a program running in the container through docker exec. Its
// output arrives in timed pieces.
type spotifyProc struct {
	mu     sync.Mutex
	start  time.Time
	events []btEvent
	out    bytes.Buffer
	done   chan struct{}
	code   int
}

func (b *spotifyBox) start(args ...string) *spotifyProc {
	b.t.Helper()
	p := &spotifyProc{done: make(chan struct{}), start: time.Now()}
	cmd := exec.CommandContext(b.t.Context(), "docker", append([]string{"exec", b.name}, args...)...) // #nosec G204 -- arguments of a test.
	cmd.Stdout, cmd.Stderr = p, p
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	go func() {
		defer close(p.done)
		_ = cmd.Wait()
		p.code = cmd.ProcessState.ExitCode()
	}()
	return p
}

func (p *spotifyProc) Write(d []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, btEvent{time.Since(p.start), len(d)})
	return p.out.Write(d)
}

func (p *spotifyProc) bytes() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return bytes.Clone(p.out.Bytes())
}

// first is the time from the start to the first output, -1 without any.
func (p *spotifyProc) first() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.events) == 0 {
		return -1
	}
	return p.events[0].At
}

func (p *spotifyProc) wait(t *testing.T, timeout time.Duration, what string) int {
	t.Helper()
	select {
	case <-p.done:
		return p.code
	case <-time.After(timeout):
		t.Fatalf("%s still runs after %s:\n%s", what, timeout, tail(p.bytes(), 2000))
		return -1
	}
}

func (p *spotifyProc) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func tail(b []byte, n int) []byte { return b[max(0, len(b)-n):] }

// spotifyFixture compares the "relied" part of facts with the committed file, or
// writes the file when recording is on.
func spotifyFixture(t *testing.T, file string, facts map[string]any, secrets ...string) {
	t.Helper()
	got, err := json.MarshalIndent(facts, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	for _, s := range secrets {
		if bytes.Contains(got, []byte(s)) {
			t.Fatalf("%s would hold a key", file)
		}
	}
	dir := filepath.Join(serverDir(t), "e2e", "testdata", "spotify")
	path := filepath.Join(dir, file)
	if _, err := os.Stat(filepath.Join(dir, "record")); err == nil || os.Getenv("MOTIF_CONTACT_RECORD") == "1" {
		if err := os.WriteFile(path, got, 0o600); err != nil { // #nosec G306 -- a committed fixture, no secret.
			t.Fatal(err)
		}
		t.Logf("recorded %s:\n%s", file, got)
		return
	}
	want, err := os.ReadFile(path) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatalf("%v (record it with MOTIF_CONTACT_RECORD=1 or the record file)", err)
	}
	var wm, gm map[string]any
	if err := errors.Join(json.Unmarshal(want, &wm), json.Unmarshal(got, &gm)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wm["relied"], gm["relied"]) {
		t.Errorf("the behaviour differs from the committed %s\nrelied now:\n%s\ncommitted:\n%s", file, btJSON(gm["relied"]), btJSON(wm["relied"]))
	}
	t.Logf("observed now:\n%s", btJSON(gm["observed"]))
}

// execConn is a TCP connection inside the container, carried by docker exec.
type execConn struct {
	io.Reader
	io.WriteCloser
}

func (b *spotifyBox) dial(ctx context.Context, port string) *execConn {
	b.t.Helper()
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", b.name, "bash", "-c", // #nosec G204 -- arguments of a test.
		`exec 3<>/dev/tcp/127.0.0.1/"$0" 4<&0 || exit 1; cat <&4 >&3 & cat <&3; kill $! 2>/dev/null`, port)
	in, err := cmd.StdinPipe()
	if err != nil {
		b.t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		b.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	return &execConn{Reader: out, WriteCloser: in}
}

// wsFrame is one frame of the server: a JSON text, a close or the end.
type wsFrame struct {
	Opcode byte
	Data   []byte
}

// wsClient is the little of RFC 6455 the test needs: masked text frames out,
// unfragmented frames in.
type wsClient struct {
	t      *testing.T
	conn   *execConn
	frames chan wsFrame // closed at the end of the connection
}

func (b *spotifyBox) websocket(ctx context.Context, port string) *wsClient {
	b.t.Helper()
	c := b.dial(ctx, port)
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	if _, err := fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1:%s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		port, base64.StdEncoding.EncodeToString(key)); err != nil {
		b.t.Fatal(err)
	}
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil) //nolint:bodyclose // the body is the frame stream.
	if err != nil {
		b.t.Fatalf("websocket handshake: %v", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b.t.Fatalf("websocket handshake: %s", resp.Status)
	}
	w := &wsClient{t: b.t, conn: c, frames: make(chan wsFrame, 100)}
	go func() {
		defer close(w.frames)
		for {
			var h [2]byte
			if _, err := io.ReadFull(r, h[:]); err != nil {
				return
			}
			n := uint64(h[1] & 0x7f)
			if n >= 126 {
				ext := make([]byte, 2+6*(n-126)) // 126: 2 bytes, 127: 8 bytes
				if _, err := io.ReadFull(r, ext); err != nil {
					return
				}
				n = 0
				for _, x := range ext {
					n = n<<8 | uint64(x)
				}
			}
			if n > 1<<20 {
				return
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(r, data); err != nil {
				return
			}
			w.frames <- wsFrame{h[0] & 0x0f, data}
		}
	}()
	return w
}

func (w *wsClient) send(text string) {
	w.t.Helper()
	if len(text) > 125 {
		w.t.Fatalf("message too long for this client: %s", text)
	}
	f := []byte{0x81, 0x80 | byte(len(text)), 1, 2, 3, 4} // #nosec G115 -- at most 125.
	for i := range len(text) {
		f = append(f, text[i]^f[2+i%4])
	}
	if _, err := w.conn.Write(f); err != nil {
		w.t.Fatal(err)
	}
}

// answers collects the text frames up to the first pause of 500 ms, waiting at
// most 3 s for the first. The connection's end is reported as a string.
func (w *wsClient) answers() []any {
	w.t.Helper()
	got := []any{}
	wait := 3 * time.Second
	for {
		select {
		case f, ok := <-w.frames:
			switch {
			case !ok:
				return append(got, "connection closed")
			case f.Opcode == 8 && len(f.Data) >= 2:
				got = append(got, fmt.Sprintf("close frame %d", binary.BigEndian.Uint16(f.Data)))
			case f.Opcode == 8:
				got = append(got, "close frame without a code")
			case f.Opcode == 1:
				var v any
				if err := json.Unmarshal(f.Data, &v); err != nil {
					w.t.Fatalf("not JSON: %q", f.Data)
				}
				got = append(got, v)
			default:
				got = append(got, fmt.Sprintf("frame with opcode %d", f.Opcode))
			}
			wait = 500 * time.Millisecond
		case <-time.After(wait):
			return got
		}
	}
}

// soloist starts a receiver with its own data directory and waits for ws.port.
func (b *spotifyBox) soloist(dir, name string, extra ...string) *spotifyProc {
	b.t.Helper()
	args := append([]string{soloistBin, "--device-name", name, "--data-dir", spotifyRun + "/" + dir,
		"--cache-dir", spotifyRun + "/" + dir + "-cache", "--ws", "127.0.0.1:0"}, extra...)
	p := b.start(append([]string{"bash", "-c", `umask 077; exec "$@"`, "-"}, args...)...)
	waitFor(b.t, 15*time.Second, "ws.port of "+name, func() bool {
		if !p.running() {
			b.t.Fatalf("soloist ended with exit code %d:\n%s", p.code, p.bytes())
		}
		_, code := b.sh("", "[ -s "+dir+"/ws.port ] && [ -s "+dir+"/ws.addr ]")
		return code == 0
	})
	return p
}

// sockets lists the listening TCP and the UDP sockets of a process as
// "tcp 0100007F:8E97" (address and port in hex as /proc/net prints them).
func (b *spotifyBox) sockets(pidFile string) []string {
	b.t.Helper()
	inodes := regexp.MustCompile(`socket:\[(\d+)\]`).FindAllStringSubmatch(b.must(`ls -l /proc/$(cat `+pidFile+`)/fd`), -1)
	var got []string
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		for _, line := range strings.Split(b.must("cat /proc/net/"+proto), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 || (strings.HasPrefix(proto, "tcp") && f[3] != "0A") {
				continue
			}
			if slices.ContainsFunc(inodes, func(m []string) bool { return m[1] == f[9] }) {
				got = append(got, proto+" "+f[1])
			}
		}
	}
	return got
}

// connectPort is the port of the Connect endpoint: the TCP listener that is
// not on loopback.
func connectPort(t *testing.T, sockets []string) string {
	t.Helper()
	for _, s := range sockets {
		if addr, port, ok := strings.Cut(strings.TrimPrefix(s, "tcp "), ":"); ok && strings.HasPrefix(s, "tcp ") && addr == "00000000" {
			n, err := strconv.ParseUint(port, 16, 16)
			if err != nil {
				t.Fatal(err)
			}
			return strconv.FormatUint(n, 10)
		}
	}
	t.Fatalf("no Connect port on all addresses in %v", sockets)
	return ""
}

func (b *spotifyBox) getInfo(ctx context.Context, port string) (status int, body map[string]any) {
	b.t.Helper()
	c := b.dial(ctx, port)
	if _, err := fmt.Fprintf(c, "GET /zc?action=getInfo HTTP/1.1\r\nHost: 127.0.0.1:%s\r\nConnection: close\r\n\r\n", port); err != nil {
		b.t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		b.t.Fatalf("getInfo: %v", err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		b.t.Fatalf("getInfo: %v", err)
	}
	return resp.StatusCode, body
}

// spotifyVolatile are the getInfo fields that name the device, the client or its
// keys. authInfo holds the device and client IDs and a public key in base64.
var spotifyVolatile = regexp.MustCompile(`^(authInfo|clientID|deviceID|publicKey)$`)

func maskInfo(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		if s, ok := v.(string); ok && s != "" && spotifyVolatile.MatchString(k) {
			v = "<masked>"
		}
		out[k] = v
	}
	return out
}

// Verifies: FR-AUDIO-004 (what the receiver's program answers without a real key)
func TestSpotifySoloistContact(t *testing.T) {
	t.Parallel()
	b := startSpotifyBox(t, "soloist")
	ctx := t.Context()
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	key := "dummy" + hex.EncodeToString(secret)
	relied, observed := map[string]any{}, map[string]any{}

	version, code := b.sh("", soloistBin+" --version")
	versionRE := regexp.MustCompile(`^soloist (\d+(?:\.\d+)+) build (\d{10}) \((\d{8})\) \((\w+)\) \(linux/(\w+)\)$`)
	vm := versionRE.FindStringSubmatch(version)
	if vm == nil {
		t.Fatalf("--version printed %q", version)
	}
	observed["version"] = version
	relied["version"] = map[string]any{"exitCode": code, "form": versionRE.String()}

	// The key.
	setup := func(dir, stdin, umask string) (string, int) {
		return b.sh(stdin, "umask "+umask+"; "+soloistBin+" setup-api-key --data-dir "+dir)
	}
	modes := func(dir string) string {
		return b.must(`cd ` + dir + ` && find . -not -name . -printf '%P %y %m\n' | sort | tr '\n' ';'`)
	}
	out, code := setup("a", key+"\n", "077")
	relied["setupApiKey"] = map[string]any{"exitCode": code, "output": out, "filesWithUmask077": modes("a"), "dirMode": b.must("stat -c %a a")}
	plain, _ := b.sh(key, `k=$(cat); grep -qF "$k" a/credentials/api_key && echo yes || echo no`)
	observed["keyFile"] = map[string]any{"holdsKeyInPlainText": plain, "bytes": b.must("stat -c %s a/credentials/api_key"), "keyBytes": len(key)}
	out, code = setup("b", key, "022")
	observed["setupApiKeyUmask022NoNewline"] = map[string]any{"exitCode": code, "output": out, "files": modes("b")}
	out, code = setup("empty", "", "077")
	relied["setupApiKeyEmpty"] = map[string]any{"exitCode": code, "output": out}

	stamp := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3}: `)
	days := regexp.MustCompile(`client expires in \d+ days`)
	clean := func(s string) string {
		s = days.ReplaceAllString(stamp.ReplaceAllString(s, ""), "client expires in <n> days")
		s = regexp.MustCompile(`device_id=[0-9a-f-]+`).ReplaceAllString(s, "device_id=<masked>")
		return strings.ReplaceAll(regexp.MustCompile(`127\.0\.0\.1:\d+`).ReplaceAllString(s, "127.0.0.1:<port>"), version, "<version>")
	}
	out, code = b.sh("", "timeout 20 "+soloistBin+" -n nokey -D nokey -C nokey-cache 2>&1") // one stream, or docker exec may swap the lines
	relied["startWithoutKey"] = map[string]any{"exitCode": code, "output": clean(out)}

	// Two receivers side by side. Neither audio device exists: nothing plays here.
	const nameA, nameB = "Contact A", "Contact B"
	pa := b.soloist("a", nameA, "--audio-device", "motif-a")
	pb := b.soloist("b", nameB, "--audio-device", "motif-b", "--volume-passthrough")
	relied["runtimeFiles"] = map[string]any{
		"wsAddr": b.must("cat a/ws.addr"), "wsPortIsNumber": regexp.MustCompile(`^\d+$`).MatchString(b.must("cat a/ws.port")),
		"modes": b.must("stat -c '%n %a' a/ws.addr a/ws.port a/soloist.pid | tr '\n' ';'"),
	}
	out, code = b.sh("", "timeout 20 "+soloistBin+" -n second -D a -C a2-cache 2>&1")
	observed["secondProcessOnOneDataDir"] = map[string]any{"exitCode": code, "output": clean(out)}

	portA, portB := b.must("cat a/ws.port"), b.must("cat b/ws.port")
	commands := []string{
		`{"type":"command","command":"get_auth_state"}`,
		`{"type":"command","command":"get_state"}`,
		`{"type":"command","command":"get_queue"}`,
		`{"type":"command","command":"set_volume","volume":30}`,
		`{"type":"command","command":"set_volume","volume":101}`,
		`{"type":"command","command":"play"}`,
		`{"type":"command","command":"pause"}`,
		`{"type":"command","command":"activate"}`,
		`{"type":"command","command":"deactivate"}`,
		`{"type":"command","command":"no_such_command"}`,
		`not json`,
	}
	talk := func(port string) (*wsClient, []any) {
		w := b.websocket(ctx, port)
		log := []any{map[string]any{"send": nil, "receive": w.answers()}}
		for _, c := range commands {
			w.send(c)
			log = append(log, map[string]any{"send": c, "receive": w.answers()})
		}
		return w, log
	}
	wa, logA := talk(portA)
	_, logB := talk(portB)
	relied["websocketBeforeSignIn"] = logA
	relied["websocketBeforeSignInVolumePassthrough"] = logB

	sockA, sockB := b.sockets("a/soloist.pid"), b.sockets("b/soloist.pid")
	masked := func(s []string) []string {
		var m []string
		for _, x := range s {
			if !strings.HasSuffix(x, ":14E9") { // 5353, mDNS
				x = x[:strings.LastIndex(x, ":")+1] + "<port>"
			}
			m = append(m, x)
		}
		slices.Sort(m)
		return m
	}
	status, infoA := b.getInfo(ctx, connectPort(t, sockA))
	_, infoB := b.getInfo(ctx, connectPort(t, sockB))
	relied["sockets"] = map[string]any{"a": masked(sockA), "b": masked(sockB)}
	relied["getInfoRemoteNames"] = []any{infoA["remoteName"], infoB["remoteName"]}
	relied["getInfoStatus"] = status
	observed["getInfo"] = maskInfo(infoA)
	if infoA["deviceID"] == infoB["deviceID"] || portA == portB {
		t.Errorf("the two receivers share a device ID or a port: %v, %v, %s, %s", infoA["deviceID"], infoB["deviceID"], portA, portB)
	}
	for _, p := range []string{"a", "b"} {
		if args := b.must(`tr '\0' ' ' < /proc/$(cat ` + p + `/soloist.pid)/cmdline`); strings.Contains(args, key) {
			t.Error("the key is in the process's arguments")
		}
	}

	// The end: SIGTERM with a client connected, then SIGKILL and a new start.
	asked := time.Now()
	b.must("kill -TERM $(cat a/soloist.pid)")
	code = pa.wait(t, 20*time.Second, "soloist after SIGTERM")
	took := time.Since(asked)
	left := func(dir string) string {
		return b.must("cd " + dir + "; ls | grep -E '^(ws\\.|soloist\\.pid)' | tr '\n' ' ' || true")
	}
	relied["sigterm"] = map[string]any{"exitCode": code, "within5s": took < 5*time.Second, "runtimeFilesLeft": left("a"),
		"websocketClientSees": wa.answers(), "output": clean(string(bytes.TrimSpace(pa.bytes()))), "otherReceiverRuns": pb.running()}
	observed["sigtermMs"] = btMs(took)

	b.must("kill -KILL $(cat b/soloist.pid)")
	code = pb.wait(t, 20*time.Second, "soloist after SIGKILL")
	relied["sigkill"] = map[string]any{"exitCode": code, "runtimeFilesLeft": left("b")}
	b.must("rm b/ws.addr b/ws.port b/soloist.pid") // or the wait below would take the stale files for new ones
	pc := b.soloist("b", nameB)
	b.must("kill -TERM $(cat b/soloist.pid)")
	relied["restartAfterSigkillExitCode"] = pc.wait(t, 20*time.Second, "the restarted soloist")

	for _, p := range []*spotifyProc{pa, pb, pc} {
		if bytes.Contains(p.bytes(), []byte(key)) {
			t.Error("soloist printed the key")
		}
		if !days.Match(p.bytes()) {
			t.Error("soloist printed no expiry line")
		}
	}
	observed["expiryLine"] = days.FindString(string(pa.bytes()))
	spotifyFixture(t, "soloist.json", map[string]any{"relied": relied, "observed": observed}, key)
}

// spotifyTone is a WAV file as Soloist plays: 32-bit float, 44.1 kHz, stereo.
func spotifyTone(freq float64, seconds int) string {
	const rate = 44100
	n := rate * seconds
	d := make([]byte, 0, 44+n*8)
	d = append(d, "RIFF"...)
	d = binary.LittleEndian.AppendUint32(d, uint32(36+n*8)) // #nosec G115 -- a short file.
	d = append(d, "WAVEfmt "...)
	d = binary.LittleEndian.AppendUint32(d, 16)
	for _, v := range []uint16{3, 2, rate, 0, rate * 8 & 0xffff, rate * 8 >> 16, 8, 32} {
		d = binary.LittleEndian.AppendUint16(d, v)
	}
	d = append(d, "data"...)
	d = binary.LittleEndian.AppendUint32(d, uint32(n*8)) // #nosec G115 -- a short file.
	for i := range n {
		v := math.Float32bits(float32(0.2 * math.Sin(2*math.Pi*freq*float64(i)/rate)))
		d = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(d, v), v)
	}
	return string(d)
}

// receiver is one receiver's own PipeWire with the sink "motif" and the FIFO
// out.pcm, all in a folder that is its XDG_RUNTIME_DIR (ADR 0168 point 2).
type receiver struct {
	b    *spotifyBox
	dir  string
	pipe *spotifyProc
}

func (b *spotifyBox) receiver(dir string, wireplumber bool) *receiver {
	b.t.Helper()
	r := &receiver{b: b, dir: dir}
	b.must("mkdir -m 700 " + dir + " && cd " + dir + " && mkfifo -m 600 out.pcm && sed \"s#@FIFO@#$PWD/out.pcm#\" /usr/share/motif-spotify/pipewire.conf.in > pipewire.conf")
	r.startPipeWire(wireplumber)
	return r
}

func (r *receiver) startPipeWire(wireplumber bool) {
	r.b.t.Helper()
	r.pipe = r.start("echo $$ > pipewire.pid; exec pipewire -c $PWD/pipewire.conf > pipewire.log 2>&1")
	waitFor(r.b.t, 15*time.Second, "the sink of "+r.dir, func() bool {
		_, code := r.b.sh("", r.env()+"[ -S pipewire-0 ] && pw-dump | grep -q '\"node.name\": \"motif\"'")
		return code == 0
	})
	if !wireplumber {
		return
	}
	r.start("echo $$ > wireplumber.pid; exec wireplumber -p motif > wireplumber.log 2>&1")
	waitFor(r.b.t, 15*time.Second, "WirePlumber of "+r.dir, func() bool {
		return slices.ContainsFunc(r.objects(), func(o pwObject) bool {
			return strings.HasSuffix(o.Type, ":Client") && strings.HasPrefix(fmt.Sprint(o.Info.Props["application.name"]), "WirePlumber")
		})
	})
}

func (r *receiver) env() string {
	return "cd " + spotifyRun + "/" + r.dir + "; export XDG_RUNTIME_DIR=$PWD HOME=$PWD; "
}

func (r *receiver) start(script string) *spotifyProc {
	r.b.t.Helper()
	return r.b.start("bash", "-c", r.env()+script)
}

type pwObject struct {
	Type string `json:"type"`
	Info struct {
		State string         `json:"state"`
		Props map[string]any `json:"props"`
	} `json:"info"`
}

func (r *receiver) objects() []pwObject {
	r.b.t.Helper()
	var objs []pwObject
	if err := json.Unmarshal([]byte(r.b.must(r.env()+"pw-dump")), &objs); err != nil {
		r.b.t.Fatalf("pw-dump: %v", err)
	}
	return objs
}

func (r *receiver) sinkState() string {
	r.b.t.Helper()
	for _, o := range r.objects() {
		if o.Info.Props["node.name"] == "motif" {
			return o.Info.State
		}
	}
	return ""
}

// fifoReader reads a FIFO as the server will; stop ends it.
type fifoReader struct {
	*spotifyProc
	r   *receiver
	pid string
}

func (r *receiver) read() *fifoReader {
	r.b.t.Helper()
	pid := "reader-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	f := &fifoReader{r.start("echo $$ > " + pid + "; exec cat out.pcm"), r, pid}
	waitFor(r.b.t, 10*time.Second, "reader of "+r.dir, func() bool {
		_, code := r.b.sh("", r.env()+"[ -s "+pid+" ] && [ \"$(cat /proc/$(cat "+pid+")/comm)\" = cat ]")
		return code == 0
	})
	return f
}

func (f *fifoReader) stop() []byte {
	f.r.b.t.Helper()
	f.r.b.must(f.r.env() + "kill $(cat " + f.pid + ") 2>/dev/null || true")
	f.wait(f.r.b.t, 10*time.Second, "the reader")
	return f.bytes()
}

// play plays a tone as Soloist would, with PipeWire's own player.
func (r *receiver) play(tone string) *spotifyProc {
	r.b.t.Helper()
	return r.start("exec timeout 15 pw-cat -p --target motif ../" + tone + ".wav")
}

// memory is the resident and the proportional memory of a process in KiB.
func (b *spotifyBox) memory(pidFile string) map[string]any {
	b.t.Helper()
	m := map[string]any{}
	for _, line := range strings.Split(b.must("cat /proc/$(cat "+pidFile+")/smaps_rollup"), "\n") {
		if f := strings.Fields(line); len(f) == 3 && (f[0] == "Rss:" || f[0] == "Pss:") {
			n, err := strconv.Atoi(f[1])
			if err != nil {
				b.t.Fatal(err)
			}
			m[strings.ToLower(strings.TrimSuffix(f[0], ":"))+"KiB"] = n
		}
	}
	return m
}

// wholeTone reports "ok" when pcm is one unbroken tone of about 4 s and
// nothing else.
func wholeTone(pcm []byte, freq float64) string {
	runs := toneRuns(pcm, 1)
	if len(runs) != 1 || runs[0].freq != freq || runs[0].windows < 38 || loudWindows(pcm) > runs[0].windows+2 {
		return fmt.Sprintf("want one run of %.0f Hz over about 40 windows, got %+v of %d loud windows", freq, runs, loudWindows(pcm))
	}
	return "ok"
}

func secondsOf(pcm []byte) float64 { return btRound3(float64(len(pcm)) / nominalRate) }

// Verifies: FR-AUDIO-004 (receivers that play at the same time each reach their own pipe only, whole
// and in the server's stream format)
func TestSpotifyPipeSinkContact(t *testing.T) {
	t.Parallel()
	b := startSpotifyBox(t, "sinks")
	const lowTone, highTone = 523, 659
	for name, wav := range map[string]string{"low": spotifyTone(lowTone, 4), "high": spotifyTone(highTone, 4)} {
		if out, code := b.sh(wav, "cat > "+name+".wav"); code != 0 {
			t.Fatal(out)
		}
	}
	a, c := b.receiver("a", true), b.receiver("b", true)
	relied, observed := map[string]any{}, map[string]any{}
	observed["packages"] = b.must("dpkg-query -W -f '${Package} ${Version}; ' pipewire-bin wireplumber")
	var nodes []string
	devices := 0
	for _, o := range a.objects() {
		switch {
		case strings.HasSuffix(o.Type, ":Node"):
			nodes = append(nodes, fmt.Sprint(o.Info.Props["node.name"]))
		case strings.HasSuffix(o.Type, ":Device"):
			devices++
		}
	}
	slices.Sort(nodes)
	relied["graph"] = map[string]any{"nodes": nodes, "devices": devices}
	const playerTime = 20 * time.Second

	// The memory of one idle receiver, before a sign-in and before any sound.
	if out, code := b.sh("dummy\n", "umask 077; "+soloistBin+" setup-api-key --data-dir soloist"); code != 0 {
		t.Fatal(out)
	}
	sp := b.soloist("soloist", "Contact memory", "--audio-device", "motif")
	time.Sleep(5 * time.Second)
	memory := map[string]any{}
	rss, pss := 0, 0
	for name, pid := range map[string]string{"pipewire": "a/pipewire.pid", "wireplumber": "a/wireplumber.pid", "soloist": "soloist/soloist.pid"} {
		m := b.memory(pid)
		memory[name] = m
		rss += m["rssKiB"].(int) //nolint:forcetypeassert // set above.
		pss += m["pssKiB"].(int) //nolint:forcetypeassert // set above.
	}
	memory["total"] = map[string]any{"rssKiB": rss, "pssKiB": pss}
	observed["idleReceiverMemory"] = memory
	b.must("kill $(cat soloist/soloist.pid)")
	sp.wait(t, playerTime, "soloist")

	// One tone: it arrives in its own FIFO only, and then nothing more comes.
	ra, rb := a.read(), c.read()
	time.Sleep(2 * time.Second)
	beforePlay := len(ra.bytes())
	p := a.play("low")
	code := p.wait(t, playerTime, "the player")
	time.Sleep(time.Second)
	afterPlay, idle := len(ra.bytes()), a.sinkState()
	time.Sleep(7 * time.Second)
	pcm := ra.bytes()
	relied["oneTone"] = map[string]any{
		"playerExitCode": code, "bytesBeforePlay": beforePlay, "tone": wholeTone(pcm, lowTone), "otherFIFOBytes": len(rb.bytes()),
		"wholeFrames": len(pcm)%captureFrameBytes == 0, "lengthWithin10Percent": math.Abs(secondsOf(pcm)-4) < 0.4,
		"stateAfterPlay": idle, "stateLater": a.sinkState(), "bytesWhileIdleAndSuspended": len(pcm) - afterPlay,
		"readerSeesEOFWhenSuspended": !ra.running(),
	}
	observed["oneTone"] = map[string]any{"seconds": secondsOf(pcm), "playToFirstByteMs": btMs(ra.first() - p.start.Sub(ra.start)), "peakDBFS": btPeakDBFS(pcm)}
	ra.stop()
	rb.stop()

	// Two receivers at the same time: started together, and 1 s apart. In one
	// shared PipeWire the first player stopped here (README of the recordings).
	for name, gap := range map[string]time.Duration{"startedTogether": 0, "startedOneSecondApart": time.Second} {
		ra, rb = a.read(), c.read()
		pl := a.play("low")
		time.Sleep(gap)
		ph := c.play("high")
		codes := []int{pl.wait(t, playerTime, "the first player"), ph.wait(t, playerTime, "the second player")}
		time.Sleep(500 * time.Millisecond)
		relied[name] = map[string]any{"playerExitCodes": codes, "a": wholeTone(ra.stop(), lowTone), "b": wholeTone(rb.stop(), highTone)}
		observed[name] = map[string]any{"secondsA": secondsOf(ra.bytes()), "secondsB": secondsOf(rb.bytes())}
	}

	// Nobody reads: the player is not held up, and the next reader first gets
	// the oldest sound that fitted into the FIFO.
	p = a.play("low")
	p.wait(t, playerTime, "the player without a reader")
	noReader := time.Since(p.start)
	ra = a.read()
	time.Sleep(time.Second)
	stale := len(ra.bytes())
	a.play("high").wait(t, playerTime, "the player")
	time.Sleep(500 * time.Millisecond)
	relied["noReader"] = map[string]any{
		"playerKeepsTime": noReader > 3500*time.Millisecond && noReader < 6*time.Second, "staleBytes": stale, "fifoCapacity": pipeBytes,
		"tonesTheNextReaderHears": runFreqs(toneRuns(ra.stop(), 2)),
	}

	// The reader goes while a tone plays and comes back 1.5 s later.
	ra = a.read()
	p = a.play("low")
	time.Sleep(1500 * time.Millisecond)
	ra.stop()
	time.Sleep(1500 * time.Millisecond)
	ra = a.read()
	p.wait(t, playerTime, "the player")
	time.Sleep(500 * time.Millisecond)
	back := ra.bytes()
	relied["readerComesBack"] = map[string]any{"soundReturns": len(back) > pipeBytes, "tones": slices.Compact(runFreqs(toneRuns(back, 2)))}
	observed["readerComesBackSeconds"] = secondsOf(back)

	// One receiver's PipeWire dies while both play; the other does not notice.
	rb = c.read()
	p = a.play("low")
	ph := c.play("high")
	time.Sleep(1500 * time.Millisecond)
	b.must("kill -KILL $(cat a/pipewire.pid)")
	ra.wait(t, 10*time.Second, "the reader of a dead PipeWire")
	code = p.wait(t, playerTime, "the player of a dead PipeWire")
	_, fifoGone := b.sh("", "[ -p a/out.pcm ]")
	waitFor(t, 10*time.Second, "end of WirePlumber without its PipeWire", func() bool {
		_, alive := b.sh("", "[ -d /proc/$(cat a/wireplumber.pid) ]")
		return alive != 0
	})
	observed["pipewireDiesPlayerExitCode"] = code
	ph.wait(t, playerTime, "the other player")
	time.Sleep(500 * time.Millisecond)
	other := wholeTone(rb.stop(), highTone)
	a.startPipeWire(true) // over the stale socket
	ra = a.read()
	a.play("low").wait(t, playerTime, "the player")
	time.Sleep(500 * time.Millisecond)
	relied["pipewireDies"] = map[string]any{"readerSeesEOF": true, "wirePlumberEnds": true, "fifoStays": fifoGone == 0, "otherReceiver": other, "afterRestart": wholeTone(ra.stop(), lowTone)}

	// Without WirePlumber nothing links the player to the sink.
	bare := b.receiver("bare", false)
	r := bare.read()
	bare.start("exec timeout 5 pw-cat -p --target motif ../low.wav").wait(t, playerTime, "the player")
	relied["withoutWirePlumberBytes"] = len(r.stop())

	observed["wireplumberLog"] = strings.Split(regexp.MustCompile(`(?m)^(\w) [\d:.]+ +`).ReplaceAllString(b.must("cat b/wireplumber.log"), "$1 "), "\n")
	observed["pipewireLog"] = b.must("cat b/pipewire.log")
	spotifyFixture(t, "pipe-sinks.json", map[string]any{"relied": relied, "observed": observed})
}

// Verifies: FR-AUDIO-004 (the service runs the real programs for two receivers, whose sound reaches
// their pipes, and ends without a rest)
func TestSpotifyServiceContact(t *testing.T) {
	t.Parallel()
	// The folder the server and the service share. The scratch space has the same path for the
	// Docker Engine, and the name is short for the socket (TI-045).
	shared, err := os.MkdirTemp("", "sp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shared) })
	if err := os.Chown(shared, 65532, 65532); err != nil {
		t.Fatal(err)
	}
	const data = "/var/lib/motif-spotify"
	b := runSpotifyImage(t, "service", []string{
		"--mount", "type=bind,src=" + shared + ",dst=" + spotifyRun, "--tmpfs", data + ":uid=65532,gid=65532,mode=0700",
	}, "motif-spotify", "-soloist", soloistBin, "-log-level", "debug")
	socket := filepath.Join(shared, spotify.SocketName)
	waitFor(t, 15*time.Second, "socket of the service", func() bool { _, err := os.Stat(socket); return err == nil })
	client := spotify.ClientFor(socket)
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	key := "dummy" + hex.EncodeToString(secret)
	watcher := spotify.NewWatcher(client, nil, nil)
	watching, stopWatching := context.WithCancel(t.Context())
	watched := make(chan struct{})
	go func() { defer close(watched); watcher.Run(watching) }()
	defer func() { stopWatching(); <-watched }()

	kitchen := spotify.WantedReceiver{ID: uuid.New(), Name: "Contact kitchen"}
	bath := spotify.WantedReceiver{ID: uuid.New(), Name: "-Contact bath"} // no option, though it looks like one
	if err := errors.Join(client.PutKey(t.Context(), spotify.Key(key)), watcher.SetReceivers([]spotify.WantedReceiver{kitchen, bath}, nil)); err != nil {
		t.Fatal(err)
	}
	running := func(n int) func() bool {
		return func() bool {
			snap := watcher.Latest().Snapshot
			return len(snap.Receivers) == n && !slices.ContainsFunc(snap.Receivers, func(r spotify.Receiver) bool { return !r.Running })
		}
	}
	logs := func() string { out, _ := exec.Command("docker", "logs", b.name).CombinedOutput(); return string(out) } // #nosec G204 -- a name made here.
	defer func() {
		if t.Failed() {
			t.Log(string(tail([]byte(logs()), 6000)))
		}
	}()
	waitFor(t, 30*time.Second, "two running receivers", running(2))
	snap := watcher.Latest().Snapshot
	for _, r := range snap.Receivers {
		if r.LoggedIn || r.Active || r.Status != spotify.StatusIdle || r.Track != nil {
			t.Errorf("a receiver before a sign-in: %+v", r)
		}
	}
	if s := snap.Soloist; !s.KeySet || s.State != spotify.SoloistReady || s.Version == "" || time.Until(s.ExpiresAt) <= 0 {
		t.Errorf("soloist %+v", s)
	}
	// Soloist's own words agree with the date the service makes of its version.
	if m := regexp.MustCompile(`client expires in (\d+) days`).FindStringSubmatch(logs()); m == nil {
		t.Error("soloist printed no expiry line")
	} else if days, _ := strconv.Atoi(m[1]); math.Abs(time.Until(snap.Soloist.ExpiresAt).Hours()/24-float64(days)) > 1.1 {
		t.Errorf("soloist expires in %d days, the service says %s", days, snap.Soloist.ExpiresAt)
	}
	if err := client.Command(t.Context(), bath.ID, spotify.VolumeCommand(30)); err != nil {
		t.Errorf("set_volume: %v", err)
	}
	waitFor(t, 5*time.Second, "volume", func() bool {
		r, _ := watcher.Latest().Snapshot.Receiver(bath.ID)
		return r.Volume != nil && *r.Volume == 30
	})
	if err := client.Command(t.Context(), bath.ID, spotify.Command{Name: spotify.CommandPause}); !errors.Is(err, spotify.ErrFailed) {
		t.Errorf("pause without a listener: %v", err)
	}
	if out := b.must("find " + data + " -mindepth 1 -perm /077"); out != "" {
		t.Errorf("others can read %s", out)
	}
	held, code := b.sh(key, `k=$(cat); for f in /proc/[0-9]*/{cmdline,environ}; do case "$(tr '\0' ' ' 2>/dev/null < $f)" in *"$k"*) echo $f;; esac; done`)
	if held != "" || code != 0 {
		t.Errorf("the key is in %q (exit code %d)", held, code)
	}

	// PipeWire's own player in Soloist's place: the sound comes out of the receiver's pipe, also
	// after PipeWire has crashed.
	if out, code := b.sh(spotifyTone(523, 4), "cat > "+data+"/tone.wav"); code != 0 {
		t.Fatal(out)
	}
	sound := func(when string) {
		t.Helper()
		reader := b.start("timeout", "8", "cat", spotify.PCMName(kitchen.ID))
		time.Sleep(time.Second)
		player := b.start("bash", "-c", "export XDG_RUNTIME_DIR="+spotifyRun+"/"+kitchen.ID.String()+" HOME=/tmp; exec timeout 15 pw-cat -p --target motif "+data+"/tone.wav")
		player.wait(t, 20*time.Second, "the player")
		reader.wait(t, 20*time.Second, "the reader")
		if got := wholeTone(reader.bytes(), 523); got != "ok" {
			t.Errorf("%s: %s\n%s", when, got, player.bytes())
		}
	}
	sound("first")
	// Each Soloist starts a crash reporter of its own, also named soloist, which leaves its family
	// and ends when Soloist has gone.
	const reporter = "soloist --type=crashpad-handler"
	pids := func(program string) []string {
		name, option, _ := strings.Cut(program, " ")
		if option == "" {
			option = "--device-name"
		}
		return strings.Fields(b.must("for p in $(grep -lx " + name + " /proc/[0-9]*/comm 2>/dev/null | cut -d/ -f3); do " +
			"[ " + name + " != soloist ] || tr '\\0' ' ' 2>/dev/null < /proc/$p/cmdline | grep -q -- ' " + option + "' && echo $p; done; true"))
	}
	before := pids("soloist")
	b.must("kill -KILL " + pids("pipewire")[0] + " " + pids("pipewire")[1])
	waitFor(t, 30*time.Second, "two new receivers", func() bool {
		now := pids("soloist")
		return len(now) == 2 && !slices.ContainsFunc(now, func(p string) bool { return slices.Contains(before, p) }) && running(2)()
	})
	time.Sleep(time.Second) // WirePlumber sets up its links
	sound("after a crash")

	if err := watcher.SetReceivers([]spotify.WantedReceiver{kitchen}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "one receiver", running(1))
	for _, program := range []string{"soloist", reporter, "pipewire", "wireplumber"} {
		waitFor(t, 5*time.Second, "single "+program+" for one receiver", func() bool { return len(pids(program)) == 1 })
	}
	if _, err := os.Stat(filepath.Join(shared, spotify.PCMName(bath.ID))); err == nil {
		t.Error("the removed receiver's pipe is left")
	}
	if health := docker(t, "inspect", "-f", "{{.State.Health.Status}}", b.name); strings.TrimSpace(health) != "healthy" {
		t.Errorf("health %q", health)
	}

	asked := time.Now()
	docker(t, "stop", "-t", "10", b.name)
	if took := time.Since(asked); took > 5*time.Second {
		t.Errorf("the service took %s to end", took)
	}
	if code := strings.TrimSpace(docker(t, "inspect", "-f", "{{.State.ExitCode}}", b.name)); code != "0" {
		t.Errorf("exit code %s", code)
	}
	out := logs()
	if !strings.Contains(out, `"msg":"stopped"`) || strings.Contains(out, key) {
		t.Error("no clean end in the log, or the key in it")
	}
	if _, err := os.Stat(socket); err == nil {
		t.Error("the socket is left")
	}
}

// Verifies: FR-AUDIO-004 (after the key the service fetches the real Soloist from Spotify, once, and
// runs a receiver with it)
func TestSpotifyDownloadContact(t *testing.T) {
	t.Parallel()
	if os.Getenv("MOTIF_SOLOIST_DOWNLOAD") != "1" {
		t.Skip("MOTIF_SOLOIST_DOWNLOAD is not 1: this test downloads Spotify Soloist from Spotify (about 14 MB)")
	}
	shared, err := os.MkdirTemp("", "sp") // as in TestSpotifyServiceContact
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shared) })
	if err := os.Chown(shared, 65532, 65532); err != nil {
		t.Fatal(err)
	}
	const data = "/var/lib/motif-spotify"
	// Docker mounts a tmpfs without the right to run programs, but not a volume.
	b := runSpotifyBox(t, "download", []string{
		"--mount", "type=bind,src=" + shared + ",dst=" + spotifyRun, "--tmpfs", data + ":exec,uid=65532,gid=65532,mode=0700",
	}, "motif-spotify")
	socket := filepath.Join(shared, spotify.SocketName)
	waitFor(t, 15*time.Second, "socket of the service", func() bool { _, err := os.Stat(socket); return err == nil })
	client := spotify.ClientFor(socket)
	watcher := spotify.NewWatcher(client, nil, nil)
	watching, stopWatching := context.WithCancel(t.Context())
	watched := make(chan struct{})
	go func() { defer close(watched); watcher.Run(watching) }()
	defer func() { stopWatching(); <-watched }()
	logs := func() string { out, _ := exec.Command("docker", "logs", b.name).CombinedOutput(); return string(out) } // #nosec G204 -- a name made here.

	waitFor(t, 5*time.Second, "service without a key", func() bool { return watcher.Latest().Snapshot.Soloist.State == spotify.SoloistNone })
	const key = "dummy0123456789download"
	kitchen := spotify.WantedReceiver{ID: uuid.New(), Name: "Contact download"}
	if err := errors.Join(client.PutKey(t.Context(), key), watcher.SetReceivers([]spotify.WantedReceiver{kitchen}, nil)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Minute, "receiver with the downloaded Soloist", func() bool {
		r, _ := watcher.Latest().Snapshot.Receiver(kitchen.ID)
		return r.Running || watcher.Latest().Snapshot.Soloist.State == spotify.SoloistError
	})
	s, out := watcher.Latest().Snapshot.Soloist, logs()
	if left := time.Until(s.ExpiresAt); s.State != spotify.SoloistReady || s.Version == "" || left <= 0 || left > 90*24*time.Hour {
		t.Fatalf("soloist %+v\n%s", s, out)
	}
	if strings.Count(out, `"msg":"soloist downloaded"`) != 1 || strings.Contains(out, key) || strings.Contains(out, "expires at another time") {
		t.Errorf("log\n%s", out)
	}
	if out := b.must("find " + data + " -mindepth 1 -perm /077"); out != "" {
		t.Errorf("others can read %s", out)
	}
	t.Logf("%+v\n%s", s, b.must("cat "+data+"/soloist/state.json"))
}
