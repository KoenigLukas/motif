package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// Verifies: NFR-AUDIO-006: the session's Client API side needs the
// recorded server and its pinned key, never pins one itself, follows a
// changed address, and sends a credential only while paired.
func TestAuthority(t *testing.T) {
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	fp := "sha256:" + strings.Repeat("ab", 32)
	st := state.State{ServerURL: "https://server.example:8443"}
	a := &authority{id: id, state: func() state.State { return st }}
	if _, err := a.RenewAuthority(context.Background(), "c", common.SessionBinding{}); !errors.Is(err, errNotSetUp) {
		t.Errorf("unpinned: %v", err)
	}
	if err := a.ReportSessionEvent(context.Background(), "c", common.SessionBinding{}, controlclient.SessionEvent{}); !errors.Is(err, errNotSetUp) {
		t.Errorf("unpinned event: %v", err)
	}
	st.ServerFingerprint = fp
	c1, err := a.client()
	if err != nil {
		t.Fatal(err)
	}
	if c2, _ := a.client(); c2 != c1 {
		t.Error("client rebuilt for the same server")
	}
	st.ServerURL = "https://other.example:8443"
	if c3, _ := a.client(); c3 == c1 {
		t.Error("client kept after the server address changed")
	}

	cred := credential(func() state.State { return st })
	st.Credential = "secret"
	if cred() != "" {
		t.Error("credential sent while not paired")
	}
	st.Paired = true
	if cred() != "secret" {
		t.Error("credential missing while paired")
	}
}
