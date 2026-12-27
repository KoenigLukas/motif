package config

import (
	"fmt"
	"unicode/utf8"
)

// MaxInstanceNameBytes is the longest DNS-SD instance name: one DNS label
// holds 63 bytes (RFC 6763 section 4.1.1).
const MaxInstanceNameBytes = 63

// Discovery holds the settings of the DNS-SD announcement (ADR 0022,
// ADR 0042, ADR 0161, FR-DISC-006, FR-DISC-008).
type Discovery struct {
	// Enabled announces the Client API as _motif-client._tcp and the App API,
	// with public_origin, as _motif-app._tcp over multicast DNS while the
	// server is ready (default true). Turn it off where the
	// host network has no LAN multicast, such as a bridged Docker network.
	Enabled bool `yaml:"enabled"`
	// InstanceName is the service instance name speakers see. Empty uses
	// "motif <host name>"; at most 63 bytes, no control characters.
	InstanceName string `yaml:"instance_name"`
}

// validateDiscovery checks the discovery settings.
func validateDiscovery(d *Discovery) []Problem {
	var ps []Problem
	if len(d.InstanceName) > MaxInstanceNameBytes {
		ps = append(ps, Problem{Key: "discovery.instance_name", Msg: fmt.Sprintf("must be at most %d bytes, got %d", MaxInstanceNameBytes, len(d.InstanceName))})
	}
	if !utf8.ValidString(d.InstanceName) {
		ps = append(ps, Problem{Key: "discovery.instance_name", Msg: "must be valid UTF-8"})
	}
	for _, r := range d.InstanceName {
		if r < 0x20 || r == 0x7f {
			ps = append(ps, Problem{Key: "discovery.instance_name", Msg: "must not contain control characters"})
			break
		}
	}
	return ps
}
