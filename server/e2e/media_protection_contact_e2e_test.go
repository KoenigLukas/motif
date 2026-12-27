//go:build e2e

package e2e

// Contact test of the media path's protection (FEAT-042.1, ADR 0074 "Real
// program first"): what a foreign, idle or lying Snapcast client gets from the
// real snapserver 0.31.0 with the shipped configuration (ADR 0069 points 4, 5,
// 7 and 8, ADR 0120). The media path test and the attack tests rely on what it
// records; each recorded fact is logged as "FACT ...".
//
// One snapserver of the motif-audio image serves every subtest, with a tone fed
// into one session stream. The clients are the raw client of
// snapcast_client_test.go and, once, the snapclient of the motif-receiver image
// (the audio image holds no snapclient).
//
//	task test:e2e RUN='TestMediaProtectionContact'
//
// Expected run time: about 1 min after the images are built.

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/audio"
)

// snapEngine is a running snapserver with a playing session stream.
type snapEngine struct {
	name, network string
	media         string // host:port of the stream port, for dialSnap
	ctl           *audio.Client
	stream        string // the session stream with the tone
}

// startSnapEngine runs snapserver as the audio service does, adds one session
// stream and feeds a tone into it until the test ends.
func startSnapEngine(t *testing.T) *snapEngine {
	t.Helper()
	docker(t, "image", "inspect", audioImage)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	e := &snapEngine{name: "motif-snapguard-srv-" + suffix, network: "motif-snapguard-" + suffix}
	docker(t, "network", "create", e.network)
	// Cleanups run last in, first out: the network goes after its containers.
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", e.network).Run() }) // #nosec G204 -- a name made here.
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", e.name).Run() })   // #nosec G204 -- a name made here.
	docker(t, "run", "-d", "--name", e.name, "--network", e.network, "--user", "65532:65532", "--read-only",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--tmpfs", "/run/motif-audio:uid=65532,gid=65532", "--tmpfs", "/var/lib/snapserver:uid=65532,gid=65532",
		"-p", "127.0.0.1::1780", "-p", "127.0.0.1::1704", audioImage, "snapserver", "-c", "/etc/snapserver.conf")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "60", e.name).CombinedOutput() // #nosec G204 -- a name made here.
			t.Logf("snapserver logs:\n%s", out)
		}
	})
	// Published ports are reached as in TestSnapserverGroupSetClients (TI-052).
	host := "127.0.0.1"
	if h := os.Getenv("TESTCONTAINERS_HOST_OVERRIDE"); h != "" {
		host = h
	}
	published := func(port string) string {
		p := strings.TrimSpace(strings.SplitN(docker(t, "port", e.name, port), "\n", 2)[0])
		return net.JoinHostPort(host, p[strings.LastIndex(p, ":")+1:])
	}
	e.media = published("1704/tcp")
	e.ctl = &audio.Client{BaseURL: "http://" + published("1780/tcp")}
	waitFor(t, 30*time.Second, "snapserver's control endpoint", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		_, err := e.ctl.Status(ctx)
		return err == nil
	})
	var err error
	if e.stream, err = e.ctl.AddStream(t.Context(), audio.PipeStreamURI("/run/motif-audio", "contact")); err != nil {
		t.Fatalf("AddStream: %v", err)
	}
	// snapserver reads the pipe in real time and holds ffmpeg back.
	docker(t, "exec", "-d", e.name, "ffmpeg", "-nostdin", "-loglevel", "error", "-y", "-f", "lavfi",
		"-i", "sine=frequency=523:sample_rate=48000", "-ac", "2", "-f", "s16le", "/run/motif-audio/"+e.stream)
	return e
}

// client returns a client's entry in the status, its group's stream and how
// many entries carry the ID.
func (e *snapEngine) client(t *testing.T, id string) (cl audio.SnapClient, stream string, entries int) {
	t.Helper()
	st, err := e.ctl.Status(t.Context())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, g := range st.Groups {
		for _, c := range g.Clients {
			if c.ID == id {
				cl, stream, entries = c, g.StreamID, entries+1
			}
		}
	}
	return cl, stream, entries
}

// admit connects a raw client and admits it as the server does (ADR 0069 point
// 7): first the volume, then its group onto the session stream.
func (e *snapEngine) admit(t *testing.T, id string, percent int) *snapConn {
	t.Helper()
	c := dialSnap(t, e.media, id)
	waitFor(t, 10*time.Second, "codec header and status entry of "+id, func() bool {
		cl, _, n := e.client(t, id)
		return n == 1 && cl.Connected && c.stats().Codec != ""
	})
	if err := e.ctl.SetClientVolume(t.Context(), id, percent, false); err != nil {
		t.Fatalf("Client.SetVolume: %v", err)
	}
	e.moveTo(t, id, e.stream)
	waitFor(t, 10*time.Second, "audio for "+id, func() bool { return c.stats().Chunks > 10 })
	return c
}

// moveTo puts the group of a client onto a stream.
func (e *snapEngine) moveTo(t *testing.T, id, stream string) {
	t.Helper()
	st, err := e.ctl.Status(t.Context())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, g := range st.Groups {
		for _, c := range g.Clients {
			if c.ID == id {
				if err := e.ctl.SetGroupStream(t.Context(), g.ID, stream); err != nil {
					t.Fatalf("Group.SetStream: %v", err)
				}
				return
			}
		}
	}
	t.Fatalf("no group holds %s", id)
}

const (
	// contactWindow is how long a client is watched for audio.
	contactWindow = 3 * time.Second
	// contactSettle lets chunks and reports already under way arrive.
	contactSettle = 1500 * time.Millisecond
)

// Verifies: NFR-AUDIO-005
func TestMediaProtectionContact(t *testing.T) {
	t.Parallel()
	e := startSnapEngine(t)
	const (
		unknownRaw  = "0123456789abcdef0123456789abca01"
		unknownReal = "0123456789abcdef0123456789abca02"
		listener    = "0123456789abcdef0123456789abca03"
		liar        = "0123456789abcdef0123456789abca04"
		twice       = "0123456789abcdef0123456789abca05"
		removed     = "0123456789abcdef0123456789abca06"
	)

	// Verifies: NFR-AUDIO-005
	t.Run("unknown_raw_client_on_lobby", func(t *testing.T) {
		member := e.admit(t, listener, 30)
		defer member.close()
		c := dialSnap(t, e.media, unknownRaw)
		got := c.during(contactWindow)
		playing := member.stats()
		cl, stream, _ := e.client(t, unknownRaw)
		t.Logf("FACT a: unknown ID, %s: codec %q, %d chunks, %d audio bytes, connected %t on %q, volume %+v; the admitted client has %d chunks, %d bytes, largest %d",
			contactWindow, got.Codec, got.Chunks, got.Bytes, cl.Connected, stream, cl.Config.Volume, playing.Chunks, playing.Bytes, playing.MaxChunk)
		if got.Codec != "flac" || got.Chunks != 0 || got.Closed != nil {
			t.Errorf("unknown client: codec %q, %d chunks, closed %v; want the flac header, no chunk, open", got.Codec, got.Chunks, got.Closed)
		}
		if !cl.Connected || stream != "lobby" {
			t.Errorf("unknown client: connected %t on %q, want connected on lobby", cl.Connected, stream)
		}
		if playing.Chunks == 0 || playing.Bytes == 0 {
			t.Errorf("the admitted client got no audio while the unknown one was watched: %+v", playing)
		}
	})

	// Verifies: NFR-AUDIO-002
	t.Run("unknown_snapclient_on_lobby", func(t *testing.T) {
		docker(t, "image", "inspect", receiverImage)
		name := "motif-snapguard-client-" + strings.TrimPrefix(e.network, "motif-snapguard-")
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) // #nosec G204 -- a name made here.
		logs := func() string {
			out, _ := exec.Command("docker", "logs", name).CombinedOutput() // #nosec G204 -- a name made here.
			return string(out)
		}
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("snapclient logs:\n%s", logs())
			}
		})
		started := time.Now()
		docker(t, "run", "-d", "--name", name, "--network", e.network, "--read-only", "--cap-drop", "ALL",
			"--security-opt", "no-new-privileges:true", "--entrypoint", "snapclient", receiverImage,
			"--hostID", unknownReal, "-h", e.name, "-p", "1704", "--player", "file:filename=/dev/null", "--logsink", "stderr")
		const codecLine = "Codec: flac, sampleformat: 48000:16:2"
		waitFor(t, 15*time.Second, "snapclient's codec line", func() bool { return strings.Contains(logs(), codecLine) })
		logged := time.Since(started)
		var cl audio.SnapClient
		var stream string
		waitFor(t, 10*time.Second, "snapclient in the status", func() bool {
			cl, stream, _ = e.client(t, unknownReal)
			return cl.Connected
		})
		t.Logf("FACT b: snapclient %s with an unknown host ID logged %q (seen %s after docker run) and is listed connected on %q", cl.Snapclient.Version, codecLine, logged.Round(100*time.Millisecond), stream)
		if stream != "lobby" {
			t.Errorf("the unknown snapclient is on %q, want lobby", stream)
		}
	})

	// Verifies: NFR-AUDIO-005
	t.Run("client_info_of_an_admitted_client", func(t *testing.T) {
		c := e.admit(t, liar, 30)
		defer c.close()
		report := func(volume int, muted bool) {
			t.Helper()
			if err := e.ctl.SetClientVolume(t.Context(), liar, 30, false); err != nil {
				t.Fatalf("Client.SetVolume: %v", err)
			}
			time.Sleep(contactSettle)
			c.sendClientInfo(t, volume, muted)
			got := c.during(contactSettle)
			// Counted again, past the chunks that were under way at the report.
			later := c.during(contactSettle)
			cl, stream, _ := e.client(t, liar)
			t.Logf("FACT c: stored 30/unmuted, client reports %d/muted=%t: engine stores %d/muted=%t, sends the client %d ServerSettings, keeps it on %q with %d chunks in the first %s and %d in the next",
				volume, muted, cl.Config.Volume.Percent, cl.Config.Volume.Muted, len(got.Settings), stream, got.Chunks, contactSettle, later.Chunks)
			if want := (audio.Volume{Percent: volume, Muted: muted}); cl.Config.Volume != want {
				t.Errorf("stored volume %+v, want the client's own report %+v", cl.Config.Volume, want)
			}
			// snapserver sends no audio to a client it holds as muted.
			if muted != (later.Chunks == 0) {
				t.Errorf("muted=%t: %d chunks", muted, later.Chunks)
			}
		}
		// correct is the server's correction; it returns what it sends the client.
		correct := func() []snapSettings {
			t.Helper()
			before := len(c.stats().Settings)
			if err := e.ctl.SetClientVolume(t.Context(), liar, 30, false); err != nil {
				t.Fatalf("Client.SetVolume: %v", err)
			}
			time.Sleep(contactSettle)
			return c.stats().Settings[before:]
		}
		report(100, false)
		report(30, true)
		sent := correct()
		resumed := c.during(contactSettle)
		cl, _, _ := e.client(t, liar)
		t.Logf("FACT c: Client.SetVolume after the muted report: engine stores %+v, client receives %+v and then %d chunks in %s", cl.Config.Volume, sent, resumed.Chunks, contactSettle)
		if cl.Config.Volume != (audio.Volume{Percent: 30}) || len(sent) != 1 || resumed.Chunks < 10 {
			t.Errorf("the correction: stored %+v, settings %+v, %d chunks", cl.Config.Volume, sent, resumed.Chunks)
		}
	})

	// Verifies: NFR-AUDIO-005
	t.Run("second_connection_with_the_same_id", func(t *testing.T) {
		first := e.admit(t, twice, 30)
		defer first.close()
		second := dialSnap(t, e.media, twice)
		time.Sleep(contactSettle)
		before := second.stats()
		a := first.during(contactWindow)
		b := second.stats()
		cl, stream, entries := e.client(t, twice)
		t.Logf("FACT d: first connection: %d chunks in %s, closed %v; second: codec %q, settings %+v, %d chunks in that time, closed %v; status: %d entry, connected %t on %q",
			a.Chunks, contactWindow, a.Closed, b.Codec, b.Settings, b.Chunks-before.Chunks, b.Closed, entries, cl.Connected, stream)
		if a.Chunks == 0 || a.Closed != nil || b.Chunks == before.Chunks || b.Closed != nil || entries != 1 {
			t.Errorf("two connections with one ID: %d and %d chunks, closed %v and %v, %d entries; want audio at both, open, one entry",
				a.Chunks, b.Chunks-before.Chunks, a.Closed, b.Closed, entries)
		}
		beforeFirst, beforeSecond := len(first.stats().Settings), len(second.stats().Settings)
		if err := e.ctl.SetClientVolume(t.Context(), twice, 40, false); err != nil {
			t.Fatalf("Client.SetVolume: %v", err)
		}
		time.Sleep(contactSettle)
		t.Logf("FACT d: Client.SetVolume reaches the first connection %d times and the second %d times",
			len(first.stats().Settings)-beforeFirst, len(second.stats().Settings)-beforeSecond)
		second.sendClientInfo(t, 40, true)
		time.Sleep(contactSettle)
		a = first.during(contactSettle)
		both := second.during(contactSettle)
		cl, _, _ = e.client(t, twice)
		t.Logf("FACT d: the second connection reports muted: engine stores muted=%t, the first then gets %d chunks and the second %d in %s",
			cl.Config.Volume.Muted, a.Chunks, both.Chunks, contactSettle)
		if !cl.Config.Volume.Muted || a.Chunks != 0 || both.Chunks != 0 {
			t.Errorf("after a muted report: stored muted=%t, %d and %d chunks; want muted and no audio at both", cl.Config.Volume.Muted, a.Chunks, both.Chunks)
		}
		if err := e.ctl.SetClientVolume(t.Context(), twice, 40, false); err != nil {
			t.Fatalf("Client.SetVolume: %v", err)
		}
		time.Sleep(contactSettle)
		second.close()
		a = first.during(contactSettle)
		cl, stream, entries = e.client(t, twice)
		t.Logf("FACT d: after the second connection closed: first has %d chunks in %s, closed %v; status: %d entry, connected %t on %q",
			a.Chunks, contactSettle, a.Closed, entries, cl.Connected, stream)
		// Why the reconcile parks a member that still plays (TestMediaAdmission).
		if a.Chunks == 0 || a.Closed != nil || entries != 1 || cl.Connected || stream != e.stream {
			t.Errorf("after the second connection closed: first has %d chunks, closed %v; %d entry, connected %t on %q; want audio, open, one entry shown as disconnected on %q",
				a.Chunks, a.Closed, entries, cl.Connected, stream, e.stream)
		}
	})

	// Verifies: NFR-AUDIO-005
	t.Run("removed_client_reconnects", func(t *testing.T) {
		old := e.admit(t, removed, 30)
		defer old.close()
		e.moveTo(t, removed, "lobby")
		time.Sleep(contactSettle)
		if err := e.ctl.DeleteClient(t.Context(), removed); err != nil {
			t.Fatalf("Server.DeleteClient: %v", err)
		}
		got := old.during(contactWindow)
		_, _, entries := e.client(t, removed)
		t.Logf("FACT e: after SetStream lobby and DeleteClient the open connection has %d chunks in %s, closed %v, status entries %d", got.Chunks, contactWindow, got.Closed, entries)
		if got.Chunks != 0 {
			t.Errorf("the removed client's open connection still gets %d chunks", got.Chunks)
		}
		old.close()
		// A reconnect in the same instant can overtake the old disconnect.
		time.Sleep(contactSettle)
		again := dialSnap(t, e.media, removed)
		got = again.during(contactWindow)
		cl, stream, _ := e.client(t, removed)
		t.Logf("FACT e: reconnect with the removed ID: codec %q, %d chunks, %d audio bytes, connected %t on %q, volume %+v", got.Codec, got.Chunks, got.Bytes, cl.Connected, stream, cl.Config.Volume)
		if got.Codec != "flac" || got.Chunks != 0 || !cl.Connected || stream != "lobby" {
			t.Errorf("reconnect: codec %q, %d chunks, connected %t on %q; want the header only, on lobby", got.Codec, got.Chunks, cl.Connected, stream)
		}
	})
}
