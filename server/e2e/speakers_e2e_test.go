//go:build e2e

package e2e

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Server timings of the node-sim stacks (compose.sim.yaml): the shortest
// heartbeat period, the shortest offline timeout it allows (three periods)
// and a short node-call limit.
const (
	heartbeat      = time.Second
	offlineTimeout = 3 * time.Second
	nodeCallLimit  = time.Second
)

// Ports of freePort. They lie below the ranges from which Linux (32768), Docker
// Desktop's VM (55000), macOS and Windows (49152) give ports to connections of
// their own, and between the fixed ports of the stacks (21704, 28080 and up).
const (
	firstFreePort = 22000
	lastFreePort  = 27999
)

// freePort returns a TCP port that is free on the loopback address now. The
// toolchain container shares the Docker engine's network (ADR 0040), so the
// port is free for a published port too; it avoids fixed ports that another
// agent's stack on the same engine may hold. On Docker Desktop that network is
// the VM's and does not show the ports the desktop itself uses, so the kernel
// is not asked for a port of its own range (TI-050).
func freePort(t *testing.T) int {
	t.Helper()
	for range 1000 {
		port := firstFreePort + rand.IntN(lastFreePort-firstFreePort+1) //nolint:gosec // a port, not a secret
		if _, given := givenPorts.LoadOrStore(port, true); given {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue // in use
		}
		_ = ln.Close()
		return port
	}
	t.Fatalf("no free port from %d to %d", firstFreePort, lastFreePort)
	return 0
}

// givenPorts holds every port freePort tried, so two stacks of one run never publish the same one
// (seen in FEAT-139).
var givenPorts sync.Map

// await takes frames until one matches; other frames are skipped. It fails
// the test when none arrives within the time.
func (st *stream) await(within time.Duration, what, typ, resourceType, resourceID string) {
	st.t.Helper()
	deadline := time.Now().Add(within)
	for {
		f := st.next(time.Until(deadline), what)
		if gt, grt, gid := f.change(st.t); gt == typ && grt == resourceType && gid == resourceID {
			return
		}
	}
}

// items returns the "items" array of a list answer as objects.
func items(a answer) []map[string]any {
	raw, _ := a.body["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func hasID(list []map[string]any, id string) bool {
	return slices.ContainsFunc(list, func(m map[string]any) bool { return m["id"] == id })
}

// received returns the Node API calls of one operation the node received.
func received(j simclient.Journal, op string) []simclient.JournalEntry {
	var out []simclient.JournalEntry
	for _, e := range j.Received {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// waitSim waits through node-sim's wait endpoint.
func waitSim(t *testing.T, sim *simclient.Client, simID, state string) simclient.State {
	t.Helper()
	st, err := sim.Wait(t.Context(), simID, state, 30*time.Second)
	if err != nil {
		if errors.Is(err, simclient.ErrTimeout) {
			t.Fatalf("node %s never reached %s; last state: %+v", simID, state, st)
		}
		t.Fatalf("wait for %s: %v", state, err)
	}
	return st
}

func getSim(t *testing.T, sim *simclient.Client, simID string) simclient.State {
	t.Helper()
	st, err := sim.Get(t.Context(), simID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func journal(t *testing.T, sim *simclient.Client, simID string) simclient.Journal {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	j, err := sim.Journal(ctx, simID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func setFault(t *testing.T, sim *simclient.Client, simID, op string, f simclient.Fault) {
	t.Helper()
	if err := sim.SetFault(t.Context(), simID, op, f); err != nil {
		t.Fatalf("set fault %s on %s: %v", f.Kind, op, err)
	}
}
