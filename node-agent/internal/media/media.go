// Package media runs the node's media client, the pinned snapclient 0.31.0
// (ADR 0069, ADR 0076). It starts the program without a shell and with
// validated arguments only, watches it, kills it with SIGKILL and reports
// what it saw as typed events. Everything it relies on, the arguments, the
// device strings, the exit code and the error lines of a missing card, was
// proved by the contact test and is recorded in testdata/contact; the fake
// starter replays those transcripts (ADR 0074). Supervisor.TestPath runs the
// client silently and without playback authority, to test the path to the
// media server (ADR 0120).
package media

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/outputs"
)

const (
	// Version is the only snapclient version the agent accepts.
	Version = "0.31.0"
	// Mixer is the software mixer with the quadratic volume curve (ADR 0076
	// point 1).
	Mixer = "software:poly:2"
	// DefaultBinary is the program name looked up on PATH.
	DefaultBinary = "snapclient"
)

var (
	// The version ends at a space or the end of the line, so 0.31.0.1 and
	// 0.31.0-rc1 are not read as 0.31.0.
	versionRe = regexp.MustCompile(`(?m)^snapclient v(\d+\.\d+\.\d+)(?:\s|$)`)
	// The media client ID is node-api.yaml SessionTransport.mediaClientId:
	// 128 bits as 32 lower-case hex digits, so it cannot be read as an option.
	hostIDRe = nodeapi.RuleSessionTransportMediaClientId
	cardIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	deviceRe = regexp.MustCompile(`^(plughw|hdmi):CARD=[A-Za-z0-9_-]{1,64},DEV=[0-9]{1,2}$`)
)

// ParseVersion extracts the version from the output of `snapclient
// --version` ("snapclient v0.31.0 ...").
func ParseVersion(out string) (string, error) {
	m := versionRe.FindStringSubmatch(out)
	if m == nil {
		first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
		return "", fmt.Errorf("no snapclient version in %q", first)
	}
	return m[1], nil
}

// CheckVersion fails unless out reports exactly Version.
func CheckVersion(out string) error {
	v, err := ParseVersion(out)
	if err != nil {
		return err
	}
	if v != Version {
		return fmt.Errorf("snapclient %s found, only %s is accepted", v, Version)
	}
	return nil
}

// Spec says what to run: the media server, the client ID the server shows,
// and the node output to play on.
type Spec struct {
	Host   string // media server host name or IP
	Port   int    // media server stream port
	HostID string // media client ID; the server shows it as the client ID
	Output string // OutputId from internal/outputs

	// Deadline is when the client is killed unless Client.SetDeadline moves
	// it; zero: never.
	Deadline time.Time
}

// Device returns the ALSA device string for a card, named by card ID and
// never by number (ADR 0076 point 4): plughw for analog, USB and other
// cards, hdmi for HDMI.
func Device(c outputs.Card) (string, error) {
	if !cardIDRe.MatchString(c.ID) {
		return "", fmt.Errorf("bad ALSA card ID %q", c.ID)
	}
	plugin := "plughw"
	if c.Kind == outputs.KindHDMI {
		plugin = "hdmi"
	}
	return plugin + ":CARD=" + c.ID + ",DEV=0", nil
}

// Args returns the snapclient arguments (testdata/contact/args.json) after
// validating every part. device comes from Device.
func Args(s Spec, device string) ([]string, error) {
	args, err := serverArgs(s)
	if err != nil {
		return nil, err
	}
	if !deviceRe.MatchString(device) {
		return nil, fmt.Errorf("bad ALSA device %q", device)
	}
	return append(args,
		"-s", device,
		"--player", "alsa",
		"--mixer", Mixer,
		"--logsink", "stderr",
	), nil
}

// serverArgs returns the validated arguments that name the media server and
// the client. Its errors never hold the media client ID.
func serverArgs(s Spec) ([]string, error) {
	switch {
	case !hostIDRe.MatchString(s.HostID):
		return nil, errors.New("bad media client ID")
	case !ValidHost(s.Host):
		return nil, fmt.Errorf("bad media host %q", s.Host)
	case s.Port < nodeapi.RuleSessionTransportPortMinimum || s.Port > nodeapi.RuleSessionTransportPortMaximum:
		return nil, fmt.Errorf("bad media port %d", s.Port)
	}
	return []string{"--hostID", s.HostID, "-h", s.Host, "-p", strconv.Itoa(s.Port)}, nil
}

// ValidHost reports whether Args accepts host as the media server: a DNS
// name or an IPv4 address. An IPv6 address is refused: the contact test did
// not prove that snapclient takes one unbracketed after -h.
//
// It is node-api.yaml SessionTransport.host with its length bounds, and the
// host never starts with "-" or ".", so it cannot be read as an option.
func ValidHost(host string) bool {
	return len(host) >= nodeapi.RuleSessionTransportHostMinLength &&
		len(host) <= nodeapi.RuleSessionTransportHostMaxLength &&
		nodeapi.RuleSessionTransportHost.MatchString(host) &&
		host[0] != '-' && host[0] != '.'
}

// ErrNoOutput is returned by Start when the node does not offer the output.
var ErrNoOutput = outputs.ErrNoOutput
