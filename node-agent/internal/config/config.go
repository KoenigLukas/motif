// Package config loads the node agent's configuration (ADR 0028): one strict
// YAML file and a MOTIF_<KEY_PATH> environment override for every key.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/KoenigLukas/motif/node-agent/internal/logging"
)

// DefaultPath is the configuration file of the installed agent.
const DefaultPath = "/etc/motif/motif-node.yaml"

// EnvPrefix starts the name of every override variable.
const EnvPrefix = "MOTIF_"

// Config is the agent's configuration.
type Config struct {
	Log Log `yaml:"log"`
	// StateDir holds the agent's persistent state; an absolute path.
	StateDir string  `yaml:"state_dir"`
	NodeAPI  NodeAPI `yaml:"node_api"`
	Media    Media   `yaml:"media"`
}

// Media configures the media client (ADR 0076).
type Media struct {
	// Snapclient is the snapclient program: a name looked up on PATH, or an
	// absolute path.
	Snapclient string `yaml:"snapclient"`
	// Asound is the kernel's sound tree the outputs are listed from and the
	// selected card is watched in; an absolute path.
	Asound string `yaml:"asound"`
}

// NodeAPI configures the Node API listener.
type NodeAPI struct {
	// Port is the TCP port, 1 to 65535; the lab relay's 18000 by default.
	Port int `yaml:"port"`
	// Bind is the IP address to listen on.
	Bind string `yaml:"bind"`
	// ControllerPerMinute is the request rate per source address and
	// minute of the pinned server control key (NFR-SEC-001, default 600).
	ControllerPerMinute int `yaml:"controller_per_minute"`
	// OthersPerMinute is the request rate per source address and minute of
	// any other caller (NFR-SEC-001, default 60).
	OthersPerMinute int `yaml:"others_per_minute"`
}

// Log configures logging.
type Log struct {
	// Level is debug, info, warn or error.
	Level string `yaml:"level"`
}

func defaults() Config {
	return Config{
		Log:      Log{Level: "info"},
		StateDir: "/var/lib/motif-node",
		NodeAPI:  NodeAPI{Port: 18000, Bind: "0.0.0.0", ControllerPerMinute: 600, OthersPerMinute: 60},
		Media:    Media{Snapclient: "snapclient", Asound: "/proc/asound"},
	}
}

// Problem is one fault: the key at fault (empty for the file) and why.
type Problem struct {
	Key, Msg string
}

// Error lists every fault of a configuration.
type Error struct {
	File     string
	Problems []Problem
}

func (e *Error) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		if p.Key != "" {
			parts = append(parts, p.Key+": "+p.Msg)
		} else {
			parts = append(parts, p.Msg)
		}
	}
	return fmt.Sprintf("configuration %s: %s", e.File, strings.Join(parts, "; "))
}

// EnvName is the variable that overrides key: log.level → MOTIF_LOG_LEVEL.
func EnvName(key string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// Load reads the file at filePath, applies the overrides found in environ
// (os.Environ format) and validates the result.
func Load(filePath string, environ []string) (*Config, error) {
	cfg := defaults()
	fail := func(ps ...Problem) error { return &Error{File: filePath, Problems: ps} }

	data, err := os.ReadFile(filePath) // #nosec G304 -- the operator names the configuration file.
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fail(Problem{Msg: "file does not exist"})
	case err != nil:
		return nil, fail(Problem{Msg: "cannot read file: " + err.Error()})
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fail(Problem{Msg: "invalid YAML: " + err.Error()})
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fail(Problem{Msg: "more than one YAML document"})
	}

	ps := applyEnv(&cfg, environ)
	ps = append(ps, validate(&cfg)...)
	if len(ps) > 0 {
		return nil, fail(ps...)
	}
	return &cfg, nil
}

// applyEnv applies the overrides. A MOTIF_ variable that names no key is a
// fault, so a misspelt override cannot be ignored silently.
func applyEnv(cfg *Config, environ []string) []Problem {
	keys := map[string]*string{
		EnvName("log.level"):        &cfg.Log.Level,
		EnvName("state_dir"):        &cfg.StateDir,
		EnvName("node_api.bind"):    &cfg.NodeAPI.Bind,
		EnvName("media.snapclient"): &cfg.Media.Snapclient,
		EnvName("media.asound"):     &cfg.Media.Asound,
	}
	ints := map[string]struct {
		key string
		p   *int
	}{
		EnvName("node_api.port"):                  {"node_api.port", &cfg.NodeAPI.Port},
		EnvName("node_api.controller_per_minute"): {"node_api.controller_per_minute", &cfg.NodeAPI.ControllerPerMinute},
		EnvName("node_api.others_per_minute"):     {"node_api.others_per_minute", &cfg.NodeAPI.OthersPerMinute},
	}
	var ps []Problem
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, EnvPrefix) {
			continue
		}
		if k, isInt := ints[name]; isInt {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				ps = append(ps, Problem{Key: k.key, Msg: "must be a number"})
			} else {
				*k.p = n
			}
			continue
		}
		p, known := keys[name]
		if !known {
			ps = append(ps, Problem{Msg: fmt.Sprintf("environment variable %s names no configuration key", name)})
			continue
		}
		*p = value
	}
	return ps
}

func validate(cfg *Config) []Problem {
	var ps []Problem
	if _, err := logging.ParseLevel(cfg.Log.Level); err != nil {
		ps = append(ps, Problem{Key: "log.level", Msg: err.Error()})
	}
	if cfg.NodeAPI.Port < 1 || cfg.NodeAPI.Port > 65535 {
		ps = append(ps, Problem{Key: "node_api.port", Msg: "must be between 1 and 65535"})
	}
	if cfg.NodeAPI.ControllerPerMinute < 1 {
		ps = append(ps, Problem{Key: "node_api.controller_per_minute", Msg: "must be at least 1"})
	}
	if cfg.NodeAPI.OthersPerMinute < 1 {
		ps = append(ps, Problem{Key: "node_api.others_per_minute", Msg: "must be at least 1"})
	}
	if _, err := netip.ParseAddr(cfg.NodeAPI.Bind); err != nil {
		ps = append(ps, Problem{Key: "node_api.bind", Msg: "must be an IP address"})
	}
	// The agent runs on Linux only; its paths are slash paths on every host.
	if !path.IsAbs(cfg.StateDir) {
		ps = append(ps, Problem{Key: "state_dir", Msg: "must be an absolute path"})
	}
	if s := cfg.Media.Snapclient; s == "" || strings.HasPrefix(s, "-") || (strings.Contains(s, "/") && !path.IsAbs(s)) {
		ps = append(ps, Problem{Key: "media.snapclient", Msg: "must be a program name or an absolute path"})
	}
	if !path.IsAbs(cfg.Media.Asound) {
		ps = append(ps, Problem{Key: "media.asound", Msg: "must be an absolute path"})
	}
	return ps
}
