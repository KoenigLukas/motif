package media_test

import (
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
)

// Verifies: CON-AUDIO-001: the snapclient version the agent accepts is the
// engine version node-api.yaml SessionTransport.engineVersion allows, so a
// contract bump without a new pin (or the reverse) fails here.
func TestVersionIsContractEngineVersion(t *testing.T) {
	if !slices.Contains(nodeapi.RuleSessionTransportEngineVersionEnum, media.Version) {
		t.Fatalf("media.Version %q is not in SessionTransport.engineVersion %q",
			media.Version, nodeapi.RuleSessionTransportEngineVersionEnum)
	}
}
