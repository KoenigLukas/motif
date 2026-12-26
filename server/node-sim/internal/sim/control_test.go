package sim

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Verifies: FR-DISC-001, FR-DISC-002, IR-DISC-001 (through the control interface)
func TestControlInterface(t *testing.T) {
	f := newFakeServer(t)
	port1 := freePort(t)
	m := newTestManager(t, f, "")
	ts := httptest.NewServer(ControlHandler(m))
	t.Cleanup(ts.Close)
	c := simclient.New(ts.URL, nil)
	ctx := context.Background()

	st, err := c.Create(ctx, simclient.CreateRequest{
		Outputs: []simclient.Output{{ID: "usb", Name: "USB DAC"}}, Bluetooth: true, NodeAPIPort: port1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.SimID == "" || st.NodeAPIPort != port1 || !st.Bluetooth || len(st.Outputs) != 1 || st.SelectedOutput != "usb" {
		t.Fatalf("create: %+v", st)
	}
	second, err := c.Create(ctx, simclient.CreateRequest{})
	if err != nil || second.Identity == st.Identity || second.NodeAPIPort == 0 {
		t.Fatalf("second node: %+v, %v", second, err)
	}

	st, err = c.Wait(ctx, st.SimID, simclient.StatePairingCode, 5*time.Second)
	if err != nil || st.PairingCode == nil {
		t.Fatalf("wait pairing_code: %+v, %v", st, err)
	}
	if _, err := c.Wait(ctx, st.SimID, simclient.StateAdopted, 100*time.Millisecond); !errors.Is(err, simclient.ErrTimeout) {
		t.Fatalf("wait adopted: %v, want timeout", err)
	}
	f.set(func() { f.adoption = "adopted" })
	st, err = c.Wait(ctx, st.SimID, simclient.StateOnline, 5*time.Second)
	if err != nil || !st.CredentialPresent {
		t.Fatalf("wait online: %+v, %v", st, err)
	}
	raw := st.SentCalls
	if len(raw) < 3 || raw[0].Operation != "registerNode" || raw[0].Status != 200 || raw[0].Direction != "sent" || raw[0].Time.IsZero() {
		t.Fatalf("journal: %+v", raw)
	}
	for _, e := range raw {
		if strings.Contains(e.Error, testCred) {
			t.Fatal("credential leaked into the journal")
		}
	}

	got, err := c.Get(ctx, st.SimID)
	if err != nil || got.SimID != st.SimID {
		t.Fatalf("get: %+v, %v", got, err)
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 2 || list[0].SimID != st.SimID {
		t.Fatalf("list: %+v, %v", list, err)
	}

	got, err = c.Lifecycle(ctx, st.SimID, simclient.LifecycleRequest{Action: simclient.ActionSilent})
	if err != nil || got.Mode != "silent" {
		t.Fatalf("silent: %+v, %v", got, err)
	}
	if _, err := c.Wait(ctx, st.SimID, simclient.StateSilent, time.Second); err != nil {
		t.Fatal(err)
	}

	if err := c.Delete(ctx, st.SimID); err != nil {
		t.Fatal(err)
	}
	var se *simclient.StatusError
	if _, err := c.Get(ctx, st.SimID); !errors.As(err, &se) || se.Status != http.StatusNotFound {
		t.Fatalf("get after delete: %v", err)
	}
	if err := c.Delete(ctx, st.SimID); !errors.As(err, &se) || se.Status != http.StatusNotFound {
		t.Fatalf("second delete: %v", err)
	}
}
