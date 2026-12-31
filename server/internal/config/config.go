// Package config loads and validates the server configuration (ADR 0028,
// FR-OPS-007): one strict YAML file, a MOTIF_<KEY_PATH> environment override
// for every key, and validation of every value before any listener opens.
//
// Secrets are never configuration values. The file names only the paths of
// the files that hold them (keys ending in _file); package keys reads them.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// DefaultPath is the configuration file of the server image (ADR 0028).
const DefaultPath = "/etc/motif/motif-server.yaml"

// EnvPrefix starts the name of every environment override.
const EnvPrefix = "MOTIF_"

// MinConnectRetry is the shortest database retry window FR-OPS-008 allows.
const MinConnectRetry = 60 * time.Second

// The Argon2id minimum of ADR 0010 (OWASP Password Storage Cheat Sheet).
// Package auth enforces the same values.
const (
	MinPasswordHashMemoryKiB  = 19 * 1024
	MinPasswordHashIterations = 2
)

const day = 24 * time.Hour

// Mode is the operating mode. ModeDevelopment is accepted only by builds with
// the `dev` build tag (ADR 0021).
type Mode string

// The operating modes.
const (
	ModeProduction  Mode = "production"
	ModeDevelopment Mode = "development"
)

// Config is the validated server configuration. Paths of *_file keys are
// absolute, resolved against the directory of the configuration file.
type Config struct {
	// Mode is production (default) or development.
	Mode Mode `yaml:"mode"`
	// PublicOrigin is the HTTPS origin users open, for example
	// "https://motif.local". The HTTP listener redirects to it.
	PublicOrigin string   `yaml:"public_origin"`
	Listen       Listen   `yaml:"listen"`
	Keys         Keys     `yaml:"keys"`
	Database     Database `yaml:"database"`
	Log          Log      `yaml:"log"`
	Auth         Auth     `yaml:"auth"`
	Requests     Requests `yaml:"requests"`
	Events       Events   `yaml:"events"`
	Nodes        Nodes    `yaml:"nodes"`
	// Playback holds the playback session timing (A5).
	Playback Playback `yaml:"playback"`
	// Library holds the bounds of library file access (A6, ADR 0054).
	Library Library `yaml:"library"`
	// SpeakerLogs are the stored speaker logs (ADR 0044).
	SpeakerLogs SpeakerLogs `yaml:"speaker_logs"`
	// Discovery is the DNS-SD announcement (ADR 0022, ADR 0042).
	Discovery Discovery `yaml:"discovery"`
	// Audio is where nodes fetch the media stream (ADR 0069, IR-AUDIO-002).
	Audio Audio `yaml:"audio"`
	// PublicCertificate is the public name whose certificate every device
	// trusts (ADR 0191).
	PublicCertificate PublicCertificate `yaml:"public_certificate"`
	// Spotify is the optional Spotify Connect experiment (D-279, ADR 0168).
	Spotify Spotify `yaml:"spotify"`
	// Monitoring is the optional monitoring (ADR 0183).
	Monitoring Monitoring `yaml:"monitoring"`
}

// Monitoring holds where a store reads the server's numbers and where the
// server reads their course back. Both are empty by default.
type Monitoring struct {
	// Listen is the address of a plain-HTTP listener with GET /metrics only.
	// It has no sign-in: never publish its port. Empty disables it.
	Listen string `yaml:"listen"`
	// StoreURL is the base address (http or https) of a store with the
	// Prometheus query API. Empty means the monitoring page has no charts.
	StoreURL string `yaml:"store_url"`
	// LogsURL is the base address (http or https) of a VictoriaLogs store with
	// the logs of all parts (ADR 0187). Empty means there is no log page.
	LogsURL string `yaml:"logs_url"`
}

// Spotify holds how the server reaches the Spotify service (FR-AUDIO-004).
type Spotify struct {
	// Socket is the absolute path of the service's Unix socket. Empty (the
	// default) means the server runs without the experiment.
	Socket string `yaml:"socket"`
	// PauseLimit is how long a Spotify session may stay paused before it ends
	// and frees its speakers (D-279).
	PauseLimit Duration `yaml:"pause_limit"`
}

// Audio holds the media endpoint the server tells every node in prepareNodeSession.
type Audio struct {
	// MediaHost is the address nodes use to reach the media server: a DNS name
	// or an IPv4 address, 1 to 253 characters of [A-Za-z0-9.-]; an IPv6 address
	// is not a media host (D-216). Empty means the host of public_origin.
	MediaHost string `yaml:"media_host"`
	// MediaPort is the media server's stream port, 1 to 65535 (default 1704).
	MediaPort int `yaml:"media_port"`
	// ControlURL is the snapserver JSON-RPC control API (http or https URL,
	// default http://audio:1780; FEAT-040, ADR 0073).
	ControlURL string `yaml:"control_url"`
	// FIFODir is the absolute directory of the per-session pipe sources shared
	// with the audio container (default /run/motif-audio).
	FIFODir string `yaml:"fifo_dir"`
	// DecoderSocket is the absolute path of the confined decoder's socket
	// (default /run/motif-audio/decoder.sock).
	DecoderSocket string `yaml:"decoder_socket"`
	// StreamBufferMs is the snapserver stream buffer in milliseconds, 100 to
	// 10000 (default 1000). It must match the [stream] buffer of snapserver.
	StreamBufferMs int `yaml:"stream_buffer_ms"`
}

// Listen holds the listener addresses (host:port; an empty host means all
// interfaces).
type Listen struct {
	// HTTPS is the browser listener: App API and web bundle (ADR 0005).
	HTTPS string `yaml:"https"`
	// HTTP only redirects to PublicOrigin. Empty disables it.
	HTTP string `yaml:"http"`
	// ClientAPI is the speaker-node listener (ADR 0013).
	ClientAPI string `yaml:"client_api"`
}

// Keys holds the paths of the key material that `motif-server init` creates.
type Keys struct {
	BrowserCertFile string `yaml:"browser_cert_file"`
	BrowserKeyFile  string `yaml:"browser_key_file"`
	ControlCertFile string `yaml:"control_cert_file"`
	ControlKeyFile  string `yaml:"control_key_file"`
	HMACKeyFile     string `yaml:"hmac_key_file"`
}

// Database holds the PostgreSQL connection settings (ADR 0008).
type Database struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Name         string `yaml:"name"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	// SSLMode is a libpq sslmode value.
	SSLMode string `yaml:"sslmode"`
	// ConnectRetry is how long the server retries the first connection
	// (FR-OPS-008), at least MinConnectRetry.
	ConnectRetry Duration `yaml:"connect_retry"`
}

// Log holds the logging settings.
type Log struct {
	// Level is debug, info, warn or error.
	Level string `yaml:"level"`
}

// Auth holds the account and session settings (ADR 0010, ADR 0011). The
// defaults are the contract's (app-api.yaml "Sessions and credentials"). The
// number of sessions per account is not configurable: D-008 and NFR-AUTH-004
// fix it at five (httpapi.MaxSessionsPerUser).
type Auth struct {
	// AccessLifetime is the access credential lifetime from issuance
	// (NFR-AUTH-007, default 15 minutes).
	AccessLifetime Duration `yaml:"access_lifetime"`
	// RefreshIdleLifetime is the refresh credential lifetime from issuance
	// or the last successful refresh (NFR-AUTH-007, default 30 days).
	RefreshIdleLifetime Duration `yaml:"refresh_idle_lifetime"`
	// InvitationLifetime is how long a signup invitation is valid
	// (FR-AUTH-014, data-model.md invitations, default 7 days).
	InvitationLifetime Duration `yaml:"invitation_lifetime"`
	// RecoveryLinkLifetime is how long an administrator-issued recovery link
	// is valid (FR-AUTH-015, data-model.md recovery_links, default 24 hours).
	RecoveryLinkLifetime Duration `yaml:"recovery_link_lifetime"`
	// SessionCleanupInterval is how often sessions past their refresh idle
	// lifetime are deleted (data-model.md auth_sessions, default 1 hour).
	SessionCleanupInterval Duration     `yaml:"session_cleanup_interval"`
	PasswordHash           PasswordHash `yaml:"password_hash"`
}

// PasswordHash holds the Argon2id settings (ADR 0010). The defaults are the
// OWASP minimum ADR 0010 sets, which is also the lowest accepted value.
type PasswordHash struct {
	// MemoryKiB is the memory cost in KiB (default 19456, 19 MiB).
	MemoryKiB int `yaml:"memory_kib"`
	// Iterations is the time cost (default 2).
	Iterations int `yaml:"iterations"`
	// Parallelism is the number of lanes (default 1).
	Parallelism int `yaml:"parallelism"`
	// MaxConcurrent bounds the hash computations running at once (ADR 0010,
	// default 2).
	MaxConcurrent int `yaml:"max_concurrent"`
	// WaitTimeout is how long a request waits for a free hashing slot before
	// it is answered as overloaded (ADR 0010, default 5s).
	WaitTimeout Duration `yaml:"wait_timeout"`
}

// Requests holds the request limits of the App API listener (NFR-SEC-001).
type Requests struct {
	// MaxBodyBytes is the largest accepted request body (default 1 MiB).
	MaxBodyBytes int `yaml:"max_body_bytes"`
	// UnauthenticatedPerMinute is the request rate per source address on
	// unauthenticated operations (default 60).
	UnauthenticatedPerMinute int `yaml:"unauthenticated_per_minute"`
	// AuthenticatedPerMinute is the request rate per signed-in session on
	// authenticated operations (default 600).
	AuthenticatedPerMinute int `yaml:"authenticated_per_minute"`
	// ReadTimeout bounds reading a whole request, headers and body, on every
	// listener (default 30s). The routes that stream (the live-update stream,
	// the library upload, the capture upload) manage their own deadlines.
	ReadTimeout Duration `yaml:"read_timeout"`
	// WriteTimeout bounds writing a response, counted from the end of the
	// request headers, on every listener (default 120s).
	WriteTimeout Duration `yaml:"write_timeout"`
}

// Events holds the settings of the live-update stream (ADR 0012,
// CON-APP-002). The 15-second keep-alive is fixed (events.KeepAlive).
type Events struct {
	// ReplayEvents is how many of the newest events are kept for
	// Last-Event-ID replay (default 1000).
	ReplayEvents int `yaml:"replay_events"`
	// ReplayAge is the age beyond which an event is no longer replayed
	// (default 5 minutes).
	ReplayAge Duration `yaml:"replay_age"`
	// MaxStreamsPerSession is the number of event streams one sign-in
	// session may hold open at once (default 10; one more answers 429
	// too_many_streams).
	MaxStreamsPerSession int `yaml:"max_streams_per_session"`
}

// Nodes holds the speaker-node settings: liveness (NFR-DISC-001), pairing
// (D-044), the limit of the server's calls to nodes (NFR-PLAY-002) and the
// request limits of the Client API listener (client-api.yaml "Request
// rules", NFR-SEC-001, FR-OPS-014).
type Nodes struct {
	// HeartbeatInterval is the heartbeat period the server tells nodes
	// (heartbeatIntervalSeconds), in whole seconds from 1s to 60s
	// (default 10s, NFR-DISC-001).
	HeartbeatInterval Duration `yaml:"heartbeat_interval"`
	// OfflineTimeout is the time after the last valid heartbeat at which a
	// speaker is reported offline. It must be at least three heartbeat
	// intervals (NFR-DISC-001); 0s or absent means exactly three.
	OfflineTimeout Duration `yaml:"offline_timeout"`
	// PairingCodeValidity is how long a pairing code stays valid
	// (default 10m, D-044).
	PairingCodeValidity Duration `yaml:"pairing_code_validity"`
	// NodeCallTimeout bounds every control call of the server to a node
	// (default 5s, NFR-PLAY-002).
	NodeCallTimeout Duration `yaml:"node_call_timeout"`
	// MaxBodyBytes is the largest Client API request body except log
	// uploads (default 16 KiB).
	MaxBodyBytes int `yaml:"max_body_bytes"`
	// MaxLogBodyBytes is the largest log upload body (default 64 KiB,
	// FR-OPS-014).
	MaxLogBodyBytes int `yaml:"max_log_body_bytes"`
	// UnadoptedPerMinute is the request rate per source address before
	// adoption, and of refused node credentials (default 60).
	UnadoptedPerMinute int `yaml:"unadopted_per_minute"`
	// AdoptedPerMinute is the request rate per adopted speaker (default 600).
	AdoptedPerMinute int `yaml:"adopted_per_minute"`
	// LogsPerMinute is the log uploads per adopted speaker and minute
	// (default 20, FR-OPS-014).
	LogsPerMinute int `yaml:"logs_per_minute"`
	// PendingMax caps the pending speakers server-wide: a registration that
	// would create one more is refused with 429 rate_limited (default 100,
	// 1 to 1,000,000; NFR-SEC-001).
	PendingMax int `yaml:"pending_max"`
	// PendingExpiry is how long a pending speaker is kept after
	// its last contact before the expiry sweep deletes it (default 168h,
	// 24h to 8760h; NFR-SEC-001).
	PendingExpiry Duration `yaml:"pending_expiry"`
}

// Defaults of the node settings: the heartbeat period of NFR-DISC-001, the
// pairing code validity of D-044 and the node call limit of NFR-PLAY-002.
const (
	DefaultHeartbeatInterval   = 10 * time.Second
	DefaultPairingCodeValidity = 10 * time.Minute
	DefaultNodeCallTimeout     = 5 * time.Second
	// DefaultPendingMax is nodes.pending_max's default.
	DefaultPendingMax = 100
	// DefaultPendingExpiry is nodes.pending_expiry's default: 7 days.
	DefaultPendingExpiry = 7 * 24 * time.Hour
	// DefaultWriteTimeout is requests.write_timeout's default.
	DefaultWriteTimeout = 120 * time.Second
)

// OfflineTimeoutPeriods is the least number of heartbeat periods the offline
// timeout spans (NFR-DISC-001, D-020).
const OfflineTimeoutPeriods = 3

// Playback holds the timing of playback sessions: the validity of the
// playback authority the server grants nodes (NFR-AUDIO-006, D-067), the
// initial source wait (D-044) and the phone reconnect grace (FR-AUDIO-016).
type Playback struct {
	// AuthorityValidity is how long one grant of playback authority stays
	// valid, from 1s to the hard bound of 35s (default 30s, NFR-AUDIO-006).
	AuthorityValidity Duration `yaml:"authority_validity"`
	// AuthorityRenewWithin is renewWithinMs: the node renews before this
	// much time has passed since the grant. It must be shorter than
	// AuthorityValidity and at most 10s (the contract bound); 0s or absent
	// means a third of the validity, at most 10s (10s by default,
	// NFR-AUDIO-006).
	AuthorityRenewWithin Duration `yaml:"authority_renew_within"`
	// SourceWait is how long a new session waits for its source to connect
	// (default 2m, D-044).
	SourceWait Duration `yaml:"source_wait"`
	// ReconnectGrace is how long a session waits for a Bluetooth phone that
	// disconnected (default 60s, FR-AUDIO-016).
	ReconnectGrace Duration `yaml:"reconnect_grace"`
}

// Defaults and bounds of the playback settings.
const (
	// MaxAuthorityValidity is the hard bound of NFR-AUDIO-006.
	MaxAuthorityValidity = 35 * time.Second
	// MaxAuthorityRenewWithin is the contract bound of renewWithinMs (10 s).
	MaxAuthorityRenewWithin    = 10 * time.Second
	DefaultAuthorityValidity   = 30 * time.Second
	DefaultSourceWait          = 2 * time.Minute
	DefaultReconnectGrace      = 60 * time.Second
	DefaultSpotifyPauseLimit   = 10 * time.Minute
	authorityRenewWithinDivide = 3
)

// WithDefaults applies the defaults of the playback timings, as Load does
// for a loaded file, and keeps the validity within the hard bound. The
// handlers and background jobs apply it to the settings they are given.
func (p Playback) WithDefaults() Playback {
	if p.AuthorityValidity <= 0 {
		p.AuthorityValidity = Duration(DefaultAuthorityValidity)
	}
	if p.AuthorityValidity.Std() > MaxAuthorityValidity {
		p.AuthorityValidity = Duration(MaxAuthorityValidity)
	}
	if p.AuthorityRenewWithin <= 0 {
		p.AuthorityRenewWithin = p.AuthorityValidity / 3
	}
	if p.SourceWait <= 0 {
		p.SourceWait = Duration(DefaultSourceWait)
	}
	if p.ReconnectGrace <= 0 {
		p.ReconnectGrace = Duration(DefaultReconnectGrace)
	}
	return p
}

// Duration is a time.Duration written as a Go duration string ("90s").
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return errors.New("must be a duration such as 60s")
	}
	return d.parse(n.Value)
}

func (d *Duration) parse(s string) error {
	v, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return fmt.Errorf("must be a duration such as 60s, got %q", s)
	}
	*d = Duration(v)
	return nil
}

// Std returns the value as a time.Duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

func defaults() Config {
	return Config{
		Mode: ModeProduction,
		Listen: Listen{
			HTTPS:     ":8443",
			HTTP:      ":8080",
			ClientAPI: ":9443",
		},
		Audio: Audio{
			MediaPort:      1704,
			ControlURL:     "http://audio:1780",
			FIFODir:        "/run/motif-audio",
			DecoderSocket:  "/run/motif-audio/decoder.sock",
			StreamBufferMs: 1000,
		},
		Database: Database{
			Port:         5432,
			Name:         "motif",
			User:         "motif",
			SSLMode:      "prefer",
			ConnectRetry: Duration(MinConnectRetry),
		},
		Log: Log{Level: "info"},
		Auth: Auth{
			AccessLifetime:         Duration(15 * time.Minute),
			RefreshIdleLifetime:    Duration(30 * day),
			InvitationLifetime:     Duration(7 * day),
			RecoveryLinkLifetime:   Duration(day),
			SessionCleanupInterval: Duration(time.Hour),
			PasswordHash: PasswordHash{
				MemoryKiB:     MinPasswordHashMemoryKiB,
				Iterations:    MinPasswordHashIterations,
				Parallelism:   1,
				MaxConcurrent: 2,
				WaitTimeout:   Duration(5 * time.Second),
			},
		},
		Requests: Requests{
			MaxBodyBytes:             1 << 20,
			UnauthenticatedPerMinute: 60,
			AuthenticatedPerMinute:   600,
			ReadTimeout:              Duration(30 * time.Second),
			WriteTimeout:             Duration(DefaultWriteTimeout),
		},
		Events: Events{
			ReplayEvents:         1000,
			ReplayAge:            Duration(5 * time.Minute),
			MaxStreamsPerSession: 10,
		},
		Discovery:         Discovery{Enabled: true},
		PublicCertificate: PublicCertificate{Directory: DefaultPublicCertificateDirectory},
		SpeakerLogs: SpeakerLogs{
			Directory:  DefaultSpeakerLogDirectory,
			MaxFileMiB: 1,
			KeptFiles:  4,
			MaxAge:     Duration(30 * 24 * time.Hour),
			Compress:   true,
		},
		Nodes: Nodes{
			HeartbeatInterval:   Duration(DefaultHeartbeatInterval),
			PairingCodeValidity: Duration(DefaultPairingCodeValidity),
			NodeCallTimeout:     Duration(DefaultNodeCallTimeout),
			MaxBodyBytes:        16 << 10,
			MaxLogBodyBytes:     64 << 10,
			UnadoptedPerMinute:  60,
			AdoptedPerMinute:    600,
			LogsPerMinute:       20,
			PendingMax:          DefaultPendingMax,
			PendingExpiry:       Duration(DefaultPendingExpiry),
		},
		Playback: Playback{
			AuthorityValidity: Duration(DefaultAuthorityValidity),
			SourceWait:        Duration(DefaultSourceWait),
			ReconnectGrace:    Duration(DefaultReconnectGrace),
		},
		Spotify: Spotify{PauseLimit: Duration(DefaultSpotifyPauseLimit)},
		Library: Library{
			CheckTimeout:  Duration(DefaultLibraryCheckTimeout),
			CheckInterval: Duration(DefaultLibraryCheckInterval),

			DataRoot:            DefaultLibraryDataRoot,
			UploadMaxFileBytes:  DefaultUploadMaxFileBytes,
			UploadMinFreeBytes:  DefaultUploadMinFreeBytes,
			UploadMaxConcurrent: DefaultUploadMaxConcurrent,
		},
	}
}

// Problem is one configuration fault. Key is the dotted key path, or empty
// when the fault concerns the file or an environment variable as a whole.
type Problem struct {
	Key string
	Msg string
}

// Error lists every fault found in one configuration file.
type Error struct {
	File     string
	Problems []Problem
}

func (e *Error) Error() string {
	var b strings.Builder
	for i, p := range e.Problems {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString("configuration ")
		b.WriteString(e.File)
		if p.Key != "" {
			b.WriteString(": key ")
			b.WriteString(p.Key)
		}
		b.WriteString(": ")
		b.WriteString(p.Msg)
	}
	return b.String()
}

// Load reads the file at path, applies the environment overrides found in
// environ (os.Environ format) and validates the result. Any fault is
// returned as *Error, naming the file and every key at fault.
func Load(path string, environ []string) (*Config, error) {
	cfg := defaults()
	fail := func(ps ...Problem) error { return &Error{File: path, Problems: ps} }

	data, err := os.ReadFile(path) // #nosec G304 -- the operator names the configuration file.
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fail(Problem{Msg: "file does not exist"})
	case err != nil:
		return nil, fail(Problem{Msg: "cannot read file: " + describe(err)})
	}
	// Unknown keys are reported by decode (with their key path); a second
	// document would be silently ignored by a plain Unmarshal, so refuse it.
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fail(Problem{Msg: "invalid YAML: " + err.Error()})
	}
	var second yaml.Node
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fail(Problem{Msg: "invalid YAML: " + err.Error()})
		}
		return nil, fail(Problem{Msg: "the file holds more than one YAML document; use exactly one"})
	}
	var problems []Problem
	if len(doc.Content) > 0 {
		problems = decode(doc.Content[0], reflect.ValueOf(&cfg).Elem(), "")
	}
	problems = append(problems, applyEnv(&cfg, environ)...)
	if len(problems) == 0 {
		problems = validate(&cfg, filepath.Dir(path))
	}
	if len(problems) > 0 {
		return nil, fail(problems...)
	}
	return &cfg, nil
}

func describe(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// decode copies node into v, which is a struct, reporting unknown and
// duplicate keys and values of the wrong type by their key path.
func decode(node *yaml.Node, v reflect.Value, prefix string) []Problem {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil // an empty file or section keeps the defaults
	}
	if node.Kind != yaml.MappingNode {
		key := prefix
		return []Problem{{Key: key, Msg: fmt.Sprintf("line %d: must be a mapping", node.Line)}}
	}
	var problems []Problem
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		k, val := node.Content[i], node.Content[i+1]
		key := join(prefix, k.Value)
		if seen[k.Value] {
			problems = append(problems, Problem{Key: key, Msg: fmt.Sprintf("line %d: key is set twice", k.Line)})
			continue
		}
		seen[k.Value] = true
		f, ok := fieldByTag(v, k.Value)
		if !ok {
			problems = append(problems, Problem{Key: key, Msg: fmt.Sprintf("line %d: unknown key", k.Line)})
			continue
		}
		if f.Kind() == reflect.Struct && f.Type() != reflect.TypeFor[Duration]() {
			problems = append(problems, decode(val, f, key)...)
			continue
		}
		if val.Kind != yaml.ScalarNode {
			problems = append(problems, Problem{Key: key, Msg: fmt.Sprintf("line %d: must be a single value", val.Line)})
			continue
		}
		if err := val.Decode(f.Addr().Interface()); err != nil {
			problems = append(problems, Problem{Key: key, Msg: fmt.Sprintf("line %d: %s", val.Line, typeMessage(f, err))})
		}
	}
	return problems
}

func typeMessage(f reflect.Value, err error) string {
	switch f.Kind() {
	case reflect.Bool:
		return "must be true or false"
	case reflect.Int:
		return "must be an integer"
	case reflect.String:
		return "must be a string"
	}
	var te *yaml.TypeError
	if errors.As(err, &te) {
		return strings.Join(te.Errors, ", ")
	}
	return err.Error()
}

func join(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func fieldByTag(v reflect.Value, tag string) (reflect.Value, bool) {
	t := v.Type()
	for i := range t.NumField() {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); name == tag {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// leaf is one configuration key with its environment variable.
type leaf struct {
	Key string
	Env string
	v   reflect.Value
}

// leaves lists every key of v in declaration order.
func leaves(v reflect.Value, prefix string) []leaf {
	var out []leaf
	t := v.Type()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		key := join(prefix, name)
		f := v.Field(i)
		if f.Kind() == reflect.Struct && f.Type() != reflect.TypeFor[Duration]() {
			out = append(out, leaves(f, key)...)
			continue
		}
		out = append(out, leaf{Key: key, Env: EnvName(key), v: f})
	}
	return out
}

// EnvName is the environment variable that overrides key: MOTIF_ plus the
// upper-case key path joined by "_" (database.host → MOTIF_DATABASE_HOST).
func EnvName(key string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// KeyList lists every configuration key with its environment variable, in
// declaration order.
func KeyList() [][2]string {
	var cfg Config
	ls := leaves(reflect.ValueOf(&cfg).Elem(), "")
	out := make([][2]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, [2]string{l.Key, l.Env})
	}
	return out
}

// applyEnv sets every key whose MOTIF_ variable is present. A MOTIF_
// variable that names no key is a fault, so a misspelt override cannot be
// ignored silently.
func applyEnv(cfg *Config, environ []string) []Problem {
	byEnv := map[string]leaf{}
	for _, l := range leaves(reflect.ValueOf(cfg).Elem(), "") {
		byEnv[l.Env] = l
	}
	var problems []Problem
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, EnvPrefix) {
			continue
		}
		l, known := byEnv[name]
		if !known {
			problems = append(problems, Problem{Msg: fmt.Sprintf("environment variable %s names no configuration key", name)})
			continue
		}
		if err := setFromString(l.v, value); err != nil {
			problems = append(problems, Problem{Key: l.Key, Msg: fmt.Sprintf("environment variable %s: %v", name, err)})
		}
	}
	return problems
}

func setFromString(v reflect.Value, s string) error {
	if d, ok := v.Addr().Interface().(*Duration); ok {
		return d.parse(s)
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Bool:
		b, err := strconv.ParseBool(strings.TrimSpace(s))
		if err != nil {
			return errors.New("must be true or false")
		}
		v.SetBool(b)
	case reflect.Int:
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return errors.New("must be an integer")
		}
		v.SetInt(int64(n))
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return nil
}

var sslModes = map[string]bool{
	"disable": true, "allow": true, "prefer": true, "require": true, "verify-ca": true, "verify-full": true,
}

var logLevels = map[string]bool{"debug": true, "info": true, "warn": true, "error": true}

// validate checks every value and resolves the *_file paths against dir.
func validate(cfg *Config, dir string) []Problem {
	var ps []Problem
	add := func(key, format string, args ...any) {
		ps = append(ps, Problem{Key: key, Msg: fmt.Sprintf(format, args...)})
	}

	switch cfg.Mode {
	case ModeProduction:
	case ModeDevelopment:
		if !developmentBuild {
			add("mode", "development is accepted only by development builds (built with the dev tag)")
		}
	default:
		add("mode", "must be production or development, got %q", cfg.Mode)
	}

	if err := checkOrigin(cfg.PublicOrigin); err != nil {
		add("public_origin", "%v", err)
	}

	if cfg.Audio.MediaHost == "" {
		if u, err := url.Parse(cfg.PublicOrigin); err == nil {
			cfg.Audio.MediaHost = u.Hostname()
		}
	}
	if cfg.PublicOrigin != "" || cfg.Audio.MediaHost != "" {
		if h := cfg.Audio.MediaHost; len(h) < nodeapi.RuleSessionTransportHostMinLength || len(h) > nodeapi.RuleSessionTransportHostMaxLength || !nodeapi.RuleSessionTransportHost.MatchString(h) {
			add("audio.media_host", "must be a DNS name or an IPv4 address, 1 to 253 characters of letters, digits, '.' and '-' (an IPv6 address is not supported, D-216), got %q", h)
		}
	}
	if cfg.Audio.MediaPort < nodeapi.RuleSessionTransportPortMinimum || cfg.Audio.MediaPort > nodeapi.RuleSessionTransportPortMaximum {
		add("audio.media_port", "must be between %d and %d, got %d", nodeapi.RuleSessionTransportPortMinimum, nodeapi.RuleSessionTransportPortMaximum, cfg.Audio.MediaPort)
	}

	if u, err := url.Parse(cfg.Audio.ControlURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		add("audio.control_url", "must be an http or https URL, got %q", cfg.Audio.ControlURL)
	}
	if !filepath.IsAbs(cfg.Audio.FIFODir) {
		add("audio.fifo_dir", "must be an absolute path, got %q", cfg.Audio.FIFODir)
	}
	if !filepath.IsAbs(cfg.Audio.DecoderSocket) {
		add("audio.decoder_socket", "must be an absolute path, got %q", cfg.Audio.DecoderSocket)
	}
	if cfg.Audio.StreamBufferMs < 100 || cfg.Audio.StreamBufferMs > 10000 {
		add("audio.stream_buffer_ms", "must be between 100 and 10000, got %d", cfg.Audio.StreamBufferMs)
	}
	if cfg.Spotify.Socket != "" && !filepath.IsAbs(cfg.Spotify.Socket) {
		add("spotify.socket", "must be empty or an absolute path, got %q", cfg.Spotify.Socket)
	}
	ps = append(ps, checkRanges([]durationRange{{"spotify.pause_limit", cfg.Spotify.PauseLimit, time.Second, time.Hour}}, nil)...)

	for _, a := range []struct{ key, value string }{{"monitoring.store_url", cfg.Monitoring.StoreURL}, {"monitoring.logs_url", cfg.Monitoring.LogsURL}} {
		if a.value == "" {
			continue
		}
		if u, err := url.Parse(a.value); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			add(a.key, "must be empty or an http or https URL, got %q", a.value)
		}
	}

	addrs := map[string]string{}
	for _, a := range []struct {
		key, value string
		optional   bool
	}{
		{"listen.https", cfg.Listen.HTTPS, false},
		{"listen.http", cfg.Listen.HTTP, true},
		{"listen.client_api", cfg.Listen.ClientAPI, false},
		{"monitoring.listen", cfg.Monitoring.Listen, true},
	} {
		if a.value == "" {
			if !a.optional {
				add(a.key, "is required")
			}
			continue
		}
		if err := checkAddress(a.value); err != nil {
			add(a.key, "%v", err)
			continue
		}
		if strings.HasSuffix(a.value, ":0") {
			continue // the system picks a free port (tests)
		}
		if other, dup := addrs[a.value]; dup {
			add(a.key, "uses the same address as %s", other)
			continue
		}
		addrs[a.value] = a.key
	}

	for _, f := range []struct {
		key string
		p   *string
	}{
		{"keys.browser_cert_file", &cfg.Keys.BrowserCertFile},
		{"keys.browser_key_file", &cfg.Keys.BrowserKeyFile},
		{"keys.control_cert_file", &cfg.Keys.ControlCertFile},
		{"keys.control_key_file", &cfg.Keys.ControlKeyFile},
		{"keys.hmac_key_file", &cfg.Keys.HMACKeyFile},
		{"database.password_file", &cfg.Database.PasswordFile},
	} {
		if strings.TrimSpace(*f.p) == "" {
			add(f.key, "is required (the path of the file holding the secret)")
			continue
		}
		if !filepath.IsAbs(*f.p) {
			*f.p = filepath.Join(dir, *f.p)
		}
		*f.p = filepath.Clean(*f.p)
	}

	if strings.TrimSpace(cfg.Database.Host) == "" {
		add("database.host", "is required")
	}
	if cfg.Database.Port < 1 || cfg.Database.Port > 65535 {
		add("database.port", "must be between 1 and 65535, got %d", cfg.Database.Port)
	}
	if cfg.Database.Name == "" {
		add("database.name", "is required")
	}
	if cfg.Database.User == "" {
		add("database.user", "is required")
	}
	if !sslModes[cfg.Database.SSLMode] {
		add("database.sslmode", "must be one of disable, allow, prefer, require, verify-ca, verify-full, got %q", cfg.Database.SSLMode)
	}
	if cfg.Database.ConnectRetry.Std() < MinConnectRetry {
		add("database.connect_retry", "must be at least %s (FR-OPS-008), got %s", MinConnectRetry, cfg.Database.ConnectRetry.Std())
	}
	if !logLevels[cfg.Log.Level] {
		add("log.level", "must be debug, info, warn or error, got %q", cfg.Log.Level)
	}
	ps = append(ps, validateAuth(&cfg.Auth)...)
	ps = append(ps, validateRequests(&cfg.Requests)...)
	ps = append(ps, validateEvents(&cfg.Events)...)
	ps = append(ps, validateNodes(&cfg.Nodes)...)
	ps = append(ps, validatePlayback(&cfg.Playback)...)
	ps = append(ps, validateLibrary(&cfg.Library)...)
	ps = append(ps, validateSpeakerLogs(&cfg.SpeakerLogs)...)
	ps = append(ps, validateDiscovery(&cfg.Discovery)...)
	ps = append(ps, validatePublicCertificate(&cfg.PublicCertificate, dir)...)
	return ps
}

// durationRange is a duration key that must lie within [lo, hi].
type durationRange struct {
	key    string
	v      Duration
	lo, hi time.Duration
}

// intRange is an integer key that must lie within [lo, hi].
type intRange struct {
	key    string
	v      int
	lo, hi int
}

func checkRanges(ds []durationRange, is []intRange) []Problem {
	var ps []Problem
	for _, d := range ds {
		if v := d.v.Std(); v < d.lo || v > d.hi {
			ps = append(ps, Problem{Key: d.key, Msg: fmt.Sprintf("must be between %s and %s, got %s", d.lo, d.hi, v)})
		}
	}
	for _, i := range is {
		if i.v < i.lo || i.v > i.hi {
			ps = append(ps, Problem{Key: i.key, Msg: fmt.Sprintf("must be between %d and %d, got %d", i.lo, i.hi, i.v)})
		}
	}
	return ps
}

// validateAuth checks the account settings. A zero or negative lifetime is
// refused (NFR-AUTH-007); the upper bounds catch unit mistakes.
func validateAuth(a *Auth) []Problem {
	ps := checkRanges([]durationRange{
		{"auth.access_lifetime", a.AccessLifetime, time.Minute, day},
		{"auth.refresh_idle_lifetime", a.RefreshIdleLifetime, time.Minute, 365 * day},
		{"auth.invitation_lifetime", a.InvitationLifetime, time.Minute, 90 * day},
		{"auth.recovery_link_lifetime", a.RecoveryLinkLifetime, time.Minute, 30 * day},
		{"auth.session_cleanup_interval", a.SessionCleanupInterval, time.Minute, day},
		{"auth.password_hash.wait_timeout", a.PasswordHash.WaitTimeout, 100 * time.Millisecond, time.Minute},
	}, []intRange{
		// The upper bounds are package auth's: 1 GiB, 100 iterations, 255 lanes.
		{"auth.password_hash.memory_kib", a.PasswordHash.MemoryKiB, MinPasswordHashMemoryKiB, 1024 * 1024},
		{"auth.password_hash.iterations", a.PasswordHash.Iterations, MinPasswordHashIterations, 100},
		{"auth.password_hash.parallelism", a.PasswordHash.Parallelism, 1, 255},
		{"auth.password_hash.max_concurrent", a.PasswordHash.MaxConcurrent, 1, 64},
	})
	if len(ps) == 0 && a.AccessLifetime > a.RefreshIdleLifetime {
		ps = append(ps, Problem{Key: "auth.access_lifetime", Msg: fmt.Sprintf("must not exceed auth.refresh_idle_lifetime (%s), got %s", a.RefreshIdleLifetime.Std(), a.AccessLifetime.Std())})
	}
	return ps
}

// validateRequests checks the request limits (NFR-SEC-001).
func validateRequests(r *Requests) []Problem {
	return checkRanges([]durationRange{
		{"requests.read_timeout", r.ReadTimeout, time.Second, time.Hour},
		{"requests.write_timeout", r.WriteTimeout, time.Second, time.Hour},
	}, []intRange{
		{"requests.max_body_bytes", r.MaxBodyBytes, 1 << 10, 1 << 30},
		{"requests.unauthenticated_per_minute", r.UnauthenticatedPerMinute, 1, 1_000_000},
		{"requests.authenticated_per_minute", r.AuthenticatedPerMinute, 1, 1_000_000},
	})
}

// validateEvents checks the live-update settings (ADR 0012). The upper
// bounds keep the replay window and the streams of one session small in
// server memory.
func validateEvents(e *Events) []Problem {
	return checkRanges([]durationRange{
		{"events.replay_age", e.ReplayAge, time.Second, time.Hour},
	}, []intRange{
		{"events.replay_events", e.ReplayEvents, 1, 100_000},
		{"events.max_streams_per_session", e.MaxStreamsPerSession, 1, 100},
	})
}

// validateNodes checks the speaker-node settings. An offline timeout of zero
// is set to three heartbeat intervals first (NFR-DISC-001); a shorter one is
// refused. The heartbeat interval is sent to nodes in whole seconds, 1 to 60
// (client-api.yaml HeartbeatInterval).
func validateNodes(n *Nodes) []Problem {
	ps := checkRanges([]durationRange{
		{"nodes.heartbeat_interval", n.HeartbeatInterval, time.Second, time.Minute},
		{"nodes.pairing_code_validity", n.PairingCodeValidity, time.Minute, time.Hour},
		{"nodes.node_call_timeout", n.NodeCallTimeout, 100 * time.Millisecond, time.Minute},
		{"nodes.pending_expiry", n.PendingExpiry, 24 * time.Hour, 365 * 24 * time.Hour},
	}, []intRange{
		{"nodes.max_body_bytes", n.MaxBodyBytes, 1 << 10, 1 << 20},
		{"nodes.max_log_body_bytes", n.MaxLogBodyBytes, 1 << 10, 16 << 20},
		{"nodes.unadopted_per_minute", n.UnadoptedPerMinute, 1, 1_000_000},
		{"nodes.adopted_per_minute", n.AdoptedPerMinute, 1, 1_000_000},
		{"nodes.logs_per_minute", n.LogsPerMinute, 1, 1_000_000},
		{"nodes.pending_max", n.PendingMax, 1, 1_000_000},
	})
	interval := n.HeartbeatInterval.Std()
	if interval%time.Second != 0 {
		ps = append(ps, Problem{Key: "nodes.heartbeat_interval", Msg: fmt.Sprintf("must be a whole number of seconds, got %s", interval)})
	}
	least := OfflineTimeoutPeriods * interval
	switch timeout := n.OfflineTimeout.Std(); {
	case timeout == 0:
		n.OfflineTimeout = Duration(least)
	case timeout < least:
		ps = append(ps, Problem{Key: "nodes.offline_timeout", Msg: fmt.Sprintf("must be at least %d heartbeat intervals (%s, NFR-DISC-001), got %s", OfflineTimeoutPeriods, least, timeout)})
	case timeout > time.Hour:
		ps = append(ps, Problem{Key: "nodes.offline_timeout", Msg: fmt.Sprintf("must be at most 1h0m0s, got %s", timeout)})
	}
	return ps
}

// validatePlayback checks the playback settings. The authority validity may
// not exceed the hard bound of NFR-AUDIO-006 (35s). A renewal lead of zero
// is set to a third of the validity first; a set one must be shorter than
// the validity, or a node could never hold authority without renewing.
func validatePlayback(p *Playback) []Problem {
	ps := checkRanges([]durationRange{
		{"playback.authority_validity", p.AuthorityValidity, time.Second, MaxAuthorityValidity},
		{"playback.source_wait", p.SourceWait, time.Second, time.Hour},
		{"playback.reconnect_grace", p.ReconnectGrace, time.Second, time.Hour},
	}, nil)
	validity := p.AuthorityValidity.Std()
	switch within := p.AuthorityRenewWithin.Std(); {
	case within == 0:
		p.AuthorityRenewWithin = Duration(min(validity/authorityRenewWithinDivide, MaxAuthorityRenewWithin))
	case within > MaxAuthorityRenewWithin:
		ps = append(ps, Problem{Key: "playback.authority_renew_within", Msg: fmt.Sprintf("must be at most %s (renewWithinMs of the Client API), got %s", MaxAuthorityRenewWithin, within)})
	case within < 0:
		ps = append(ps, Problem{Key: "playback.authority_renew_within", Msg: fmt.Sprintf("must be positive, got %s", within)})
	case within >= validity:
		ps = append(ps, Problem{Key: "playback.authority_renew_within", Msg: fmt.Sprintf("must be shorter than playback.authority_validity (%s), got %s", validity, within)})
	}
	return ps
}

// Library holds the bounds of library file access (ADR 0054, FR-AUDIO-015).
type Library struct {
	// CheckTimeout bounds every availability check, listing and open of a
	// library root, so a hung share answers library_unavailable (default
	// 5s, 100ms to 1m).
	CheckTimeout Duration `yaml:"check_timeout"`
	// CheckInterval is the period of the background availability check of
	// every library (default 60s, 10s to 24h; longer than CheckTimeout).
	CheckInterval Duration `yaml:"check_interval"`
	// DataRoot is the directory of the library-data volume: a library created
	// without a root path gets <DataRoot>/<library id> (ADR 0063; default
	// /var/lib/motif/library-data, an absolute path).
	DataRoot string `yaml:"data_root"`
	// UploadMaxFileBytes is the largest uploaded file (default 1 GiB, 1 MiB
	// to 1 TiB).
	UploadMaxFileBytes int `yaml:"upload_max_file_bytes"`
	// UploadMinFreeBytes is the free space that must remain on the library's
	// file system for an upload to start (default 1 GiB, 0 to 1 TiB).
	UploadMinFreeBytes int `yaml:"upload_min_free_bytes"`
	// UploadMaxConcurrent is the most uploads running at once (default 4, 1
	// to 64).
	UploadMaxConcurrent int `yaml:"upload_max_concurrent"`
}

// Defaults of the library settings.
const (
	DefaultLibraryCheckTimeout  = 5 * time.Second
	DefaultLibraryCheckInterval = 60 * time.Second
	// DefaultLibraryDataRoot is the data root in the server image: a volume of
	// its own (compose.yaml, ADR 0063).
	DefaultLibraryDataRoot = "/var/lib/motif/library-data"
	// DefaultUploadMaxFileBytes and DefaultUploadMinFreeBytes are 1 GiB.
	DefaultUploadMaxFileBytes  = 1 << 30
	DefaultUploadMinFreeBytes  = 1 << 30
	DefaultUploadMaxConcurrent = 4
)

// validateLibrary checks the library settings. A check interval not longer
// than the timeout would start a check before the last one gave up.
func validateLibrary(l *Library) []Problem {
	ps := checkRanges([]durationRange{
		{"library.check_timeout", l.CheckTimeout, 100 * time.Millisecond, time.Minute},
		{"library.check_interval", l.CheckInterval, 10 * time.Second, 24 * time.Hour},
	}, []intRange{
		{"library.upload_max_file_bytes", l.UploadMaxFileBytes, 1 << 20, 1 << 40},
		{"library.upload_min_free_bytes", l.UploadMinFreeBytes, 0, 1 << 40},
		{"library.upload_max_concurrent", l.UploadMaxConcurrent, 1, 64},
	})
	if l.DataRoot == "" || !filepath.IsAbs(l.DataRoot) || filepath.Clean(l.DataRoot) == string(filepath.Separator) {
		ps = append(ps, Problem{Key: "library.data_root", Msg: fmt.Sprintf("must be an absolute directory other than the file system root, got %q", l.DataRoot)})
	}
	if len(ps) == 0 && l.CheckInterval <= l.CheckTimeout {
		ps = append(ps, Problem{Key: "library.check_interval", Msg: fmt.Sprintf("must be longer than library.check_timeout (%s), got %s", l.CheckTimeout.Std(), l.CheckInterval.Std())})
	}
	return ps
}

func checkAddress(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("must be host:port, got %q", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("has an invalid port in %q", addr)
	}
	return nil
}

func checkOrigin(origin string) error {
	if origin == "" {
		return errors.New("is required, for example https://motif.local")
	}
	u, err := url.Parse(origin)
	switch {
	case err != nil:
		return fmt.Errorf("must be an origin such as https://motif.local, got %q", origin)
	case u.Scheme != "https":
		return fmt.Errorf("must use https (NFR-SEC-008), got %q", origin)
	case u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "":
		return fmt.Errorf("must be scheme, host and optional port only, got %q", origin)
	}
	return nil
}

// Origin returns the public origin without a trailing slash.
func (c *Config) Origin() string { return strings.TrimSuffix(c.PublicOrigin, "/") }

// DefaultSpeakerLogDirectory is the directory of the speaker logs in the
// server image: a volume of its own (compose.yaml, ADR 0044).
const DefaultSpeakerLogDirectory = "/var/lib/motif/speaker-logs"

// SpeakerLogs holds the settings of the stored speaker logs (ADR 0044,
// FR-OPS-012). Each speaker's file is rotated at MaxFileMiB and KeptFiles
// rotated files are kept, so a speaker uses at most
// (KeptFiles + 1) x MaxFileMiB.
type SpeakerLogs struct {
	// Directory holds one file per speaker; the server creates it at start
	// (default /var/lib/motif/speaker-logs).
	Directory string `yaml:"directory"`
	// MaxFileMiB is the size in MiB at which a speaker's file is rotated
	// (default 1, 1 to 1024).
	MaxFileMiB int `yaml:"max_file_mib"`
	// KeptFiles is the number of rotated files kept per speaker besides the
	// current one (default 4, 0 to 100).
	KeptFiles int `yaml:"kept_files"`
	// MaxAge is how long a stored line is kept (default 720h = 30 days, the
	// log retention of NFR-SEC-004; 1h to 8760h).
	MaxAge Duration `yaml:"max_age"`
	// Compress gzips rotated files (default true, FR-OPS-012).
	Compress bool `yaml:"compress"`
}

// validateSpeakerLogs checks the speaker log settings.
func validateSpeakerLogs(l *SpeakerLogs) []Problem {
	ps := checkRanges([]durationRange{
		{"speaker_logs.max_age", l.MaxAge, time.Hour, 8760 * time.Hour},
	}, []intRange{
		{"speaker_logs.max_file_mib", l.MaxFileMiB, 1, 1024},
		{"speaker_logs.kept_files", l.KeptFiles, 0, 100},
	})
	if !filepath.IsAbs(l.Directory) {
		ps = append(ps, Problem{Key: "speaker_logs.directory", Msg: fmt.Sprintf("must be an absolute path, got %q", l.Directory)})
	}
	return ps
}
