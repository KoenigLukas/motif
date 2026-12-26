package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// nodeStatus is the one JSON line of `motif-node status`. It never holds
// the node credential.
type nodeStatus struct {
	Identity          string `json:"identity"`
	SpeakerID         string `json:"speakerId"`
	AdoptionState     string `json:"adoptionState"`
	Paired            bool   `json:"paired"`
	NeedsSetup        bool   `json:"needsSetup"`
	NeedsSetupReason  string `json:"needsSetupReason"`
	ServerURL         string `json:"serverUrl"`
	ServerFingerprint string `json:"serverFingerprint"`
}

// statusNode reads the state directory without taking its lock, so it
// works while the service runs, and creates nothing.
func statusNode(args, environ []string, stdout, stderr io.Writer) int {
	cfg, status, ok := loadConfig(flag.NewFlagSet("status", flag.ContinueOnError), args, environ, stderr)
	if !ok {
		return status
	}
	var out nodeStatus
	if _, err := os.Stat(cfg.StateDir); err == nil {
		dir, err := state.Open(cfg.StateDir)
		if err != nil {
			return fail(stderr, ExitFailure, err)
		}
		st, _, err := dir.Load()
		if err != nil {
			return fail(stderr, ExitFailure, err)
		}
		out = nodeStatus{
			SpeakerID: st.SpeakerID, AdoptionState: string(st.AdoptionState), Paired: st.Paired,
			NeedsSetup: st.NeedsSetup, NeedsSetupReason: st.NeedsSetupReason,
			ServerURL: st.ServerURL, ServerFingerprint: st.ServerFingerprint,
		}
		switch id, err := identity.Load(dir.Path()); {
		case err == nil:
			out.Identity = id.Fingerprint()
		case !errors.Is(err, os.ErrNotExist):
			return fail(stderr, ExitFailure, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(stderr, ExitFailure, err)
	}
	line, err := json.Marshal(out)
	if err != nil {
		return fail(stderr, ExitFailure, err)
	}
	_, _ = fmt.Fprintf(stdout, "%s\n", line)
	return ExitOK
}
