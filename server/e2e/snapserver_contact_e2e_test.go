//go:build e2e

package e2e

// Contact test of Group.SetClients against the real snapserver 0.31.0
// (FEAT-052, ADR 0074 "Real program first", ADR 0073 point 7): the audio
// manager splits a group that holds a session member and another client
// (audio.Manager.isolate) with Group.SetClients and relies on what
// snapserver then does, as internal/audio/client.go records it: the group
// keeps only the named clients, and each client taken out gets a new group
// of its own on the group's stream. The fake snapserver of the audio tests
// does the same; this test checks that the real one does.
//
// snapserver runs in a container of the motif-audio image as the audio
// service does (user 65532, read-only, no capabilities), two snapclient
// 0.31.0 of the motif-receiver image connect to it on a network of their own,
// and the test talks to snapserver's control endpoint through audio.Client.
//
//	task test:e2e RUN='TestSnapserverGroupSetClients'
//
// Verifies: NFR-AUDIO-005 (a member is admitted only in a group of its own:
// the split leaves the other client in a group of its own).
// Expected run time: about 15 s after the images are built.

import (
	"context"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/audio"
)

func TestSnapserverGroupSetClients(t *testing.T) {
	t.Parallel()
	docker(t, "image", "inspect", audioImage)
	docker(t, "image", "inspect", receiverImage)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	network := "motif-snapsplit-" + suffix
	docker(t, "network", "create", network)
	// Cleanups run last in, first out: the network goes after its containers.
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", network).Run() }) // #nosec G204 -- a name made here.

	srv := "motif-snapsplit-srv-" + suffix
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", srv).Run() }) // #nosec G204 -- a name made here.
	docker(t, "run", "-d", "--name", srv, "--network", network, "--user", "65532:65532", "--read-only",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--tmpfs", "/run/motif-audio:uid=65532,gid=65532", "--tmpfs", "/var/lib/snapserver:uid=65532,gid=65532",
		"-p", "127.0.0.1::1780", audioImage, "snapserver", "-c", "/etc/snapserver.conf")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", srv).CombinedOutput() // #nosec G204 -- a name made here.
			t.Logf("snapserver logs:\n%s", out)
		}
	})
	// An ephemeral port of the engine: in the toolchain container it is
	// reached as testcontainers reaches its containers (TESTCONTAINERS_HOST_OVERRIDE,
	// host.docker.internal on Docker Desktop), elsewhere on 127.0.0.1.
	published := strings.TrimSpace(strings.SplitN(docker(t, "port", srv, "1780/tcp"), "\n", 2)[0])
	host := "127.0.0.1"
	if h := os.Getenv("TESTCONTAINERS_HOST_OVERRIDE"); h != "" {
		host = h
	}
	c := &audio.Client{BaseURL: "http://" + net.JoinHostPort(host, published[strings.LastIndex(published, ":")+1:])}

	status := func() *audio.ServerStatus {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		st, err := c.Status(ctx)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		return st
	}
	var up *audio.ServerStatus
	waitFor(t, 30*time.Second, "snapserver's control endpoint", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		st, err := c.Status(ctx)
		up = st
		return err == nil
	})
	if v := up.Server.Snapserver.Version; v != audio.RequiredVersion {
		t.Fatalf("snapserver version %q, want %s", v, audio.RequiredVersion)
	}

	const a, b = "0123456789abcdef0123456789abcd01", "0123456789abcdef0123456789abcd02"
	for _, id := range []string{a, b} {
		name := "motif-snapsplit-" + id[len(id)-2:] + "-" + suffix
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) // #nosec G204 -- a name made here.
		docker(t, "run", "-d", "--name", name, "--network", network, "--read-only", "--cap-drop", "ALL",
			"--security-opt", "no-new-privileges:true", "--entrypoint", "snapclient", receiverImage,
			"--hostID", id, "-h", srv, "-p", "1704", "--player", "file:filename=/dev/null", "--logsink", "stderr")
	}
	groupOf := func(st *audio.ServerStatus, id string) (audio.Group, bool) {
		for _, g := range st.Groups {
			if slices.ContainsFunc(g.Clients, func(cl audio.SnapClient) bool { return cl.ID == id && cl.Connected }) {
				return g, true
			}
		}
		return audio.Group{}, false
	}
	waitFor(t, 30*time.Second, "both snapclients connected", func() bool {
		st := status()
		_, okA := groupOf(st, a)
		_, okB := groupOf(st, b)
		return okA && okB
	})

	ctx := t.Context()
	stream, err := c.AddStream(ctx, audio.PipeStreamURI("/run/motif-audio", "contact"))
	if err != nil || stream != audio.StreamName("contact") {
		t.Fatalf("AddStream = %q, %v", stream, err)
	}

	// Join: one group holds both clients (what a foreign client joining a
	// member's group looks like to the manager).
	ga, _ := groupOf(status(), a)
	if err := c.SetGroupClients(ctx, ga.ID, []string{a, b}); err != nil {
		t.Fatalf("Group.SetClients join: %v", err)
	}
	st := status()
	joined, _ := groupOf(st, a)
	if gb, _ := groupOf(st, b); gb.ID != joined.ID || len(joined.Clients) != 2 {
		t.Fatalf("after the join: groups %+v", st.Groups)
	}
	if err := c.SetGroupStream(ctx, joined.ID, stream); err != nil {
		t.Fatalf("Group.SetStream: %v", err)
	}

	// Split: the group keeps only a; b gets a new group of its own on the
	// group's stream; no group is left empty.
	if err := c.SetGroupClients(ctx, joined.ID, []string{a}); err != nil {
		t.Fatalf("Group.SetClients split: %v", err)
	}
	st = status()
	ka, okA := groupOf(st, a)
	kb, okB := groupOf(st, b)
	switch {
	case !okA || !okB:
		t.Fatalf("after the split a client is missing or not connected: %+v", st.Groups)
	case ka.ID != joined.ID || len(ka.Clients) != 1:
		t.Errorf("after the split the group %s holds %+v, want only %s", joined.ID, ka.Clients, a)
	case kb.ID == joined.ID || len(kb.Clients) != 1:
		t.Errorf("after the split %s is in group %s with %+v, want a group of its own", b, kb.ID, kb.Clients)
	case kb.StreamID != stream:
		t.Errorf("the split-off group plays %q, want the group's stream %q", kb.StreamID, stream)
	}
	for _, g := range st.Groups {
		if len(g.Clients) == 0 {
			t.Errorf("an empty group is left: %+v", g)
		}
	}
	t.Logf("after the split: %s in %s on %s, %s in %s on %s", a, ka.ID, ka.StreamID, b, kb.ID, kb.StreamID)
}
