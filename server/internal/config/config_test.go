package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// validYAML is a complete configuration; tests change one thing at a time.
const validYAML = `
public_origin: https://motif.local
listen:
  https: ":8443"
  http: ":8080"
  client_api: ":9443"
keys:
  browser_cert_file: keys/browser.crt
  browser_key_file: keys/browser.key
  control_cert_file: keys/control.crt
  control_key_file: keys/control.key
  hmac_key_file: keys/hmac.key
database:
  host: db.example
  password_file: /run/secrets/db-password
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "motif-server.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// resolved is the path Load must produce: absolute paths are cleaned, relative
// ones are joined to the directory of the file. "/run/..." is absolute on
// Unix only, so the expectation follows the host's rule.
func resolved(dir, p string) string {
	p = filepath.FromSlash(p)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(dir, p)
}

// Verifies: FR-OPS-007 (a second YAML document is refused, not ignored)
func TestLoadRejectsSecondDocument(t *testing.T) {
	_, err := Load(writeConfig(t, validYAML+"---\nlog:\n  level: debug\n"), nil)
	if err == nil || !strings.Contains(err.Error(), "more than one YAML document") {
		t.Fatalf("Load() error = %v, want a refusal naming the second document", err)
	}
}

func TestLoadValid(t *testing.T) {
	path := writeConfig(t, validYAML)
	cfg, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if got, want := cfg.Keys.BrowserCertFile, filepath.Join(dir, "keys", "browser.crt"); got != want {
		t.Errorf("relative key path = %q, want %q (resolved against the file's directory)", got, want)
	}
	if got, want := cfg.Database.PasswordFile, resolved(dir, "/run/secrets/db-password"); got != want {
		t.Errorf("absolute key path = %q, want %q", got, want)
	}
	if cfg.Mode != ModeProduction || cfg.Database.Port != 5432 || cfg.Database.Name != "motif" ||
		cfg.Database.SSLMode != "prefer" || cfg.Log.Level != "info" || cfg.Spotify != (Spotify{PauseLimit: Duration(10 * time.Minute)}) {
		t.Errorf("defaults not applied: %+v", cfg)
	}
	// Verifies: FR-OPS-008 (retry window of at least 60 seconds by default)
	if cfg.Database.ConnectRetry.Std() != 60*time.Second {
		t.Errorf("connect_retry default = %s, want 60s", cfg.Database.ConnectRetry.Std())
	}
	if cfg.Origin() != "https://motif.local" {
		t.Errorf("Origin() = %q", cfg.Origin())
	}
}

// Verifies: FR-OPS-007 (Environment override)
func TestLoadEnvironmentOverride(t *testing.T) {
	path := writeConfig(t, validYAML)
	cfg, err := Load(path, []string{"MOTIF_DATABASE_HOST=override.example", "PATH=/bin", "MOTIF_DATABASE_PORT=6543", "MOTIF_DATABASE_CONNECT_RETRY=2m"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Host != "override.example" {
		t.Errorf("database.host = %q, want the environment value", cfg.Database.Host)
	}
	if cfg.Database.Port != 6543 || cfg.Database.ConnectRetry.Std() != 2*time.Minute {
		t.Errorf("typed overrides not applied: port %d, retry %s", cfg.Database.Port, cfg.Database.ConnectRetry.Std())
	}
}

// Verifies: FR-OPS-007 (every setting has an environment variable with a legal shell name)
func TestEveryKeyHasALegalEnvironmentVariable(t *testing.T) {
	shellName := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	values := map[string]string{
		"mode": "production", "public_origin": "https://env.example", "database.port": "1234",
		"database.sslmode": "require", "database.connect_retry": "90s", "log.level": "debug",
		"listen.https": ":1", "listen.http": ":2", "listen.client_api": ":3",
		"auth.access_lifetime": "10m", "auth.refresh_idle_lifetime": "240h",
		"auth.invitation_lifetime": "48h", "auth.recovery_link_lifetime": "2h", "auth.session_cleanup_interval": "30m",
		"auth.password_hash.memory_kib": "65536", "auth.password_hash.iterations": "3", "auth.password_hash.parallelism": "2",
		"auth.password_hash.max_concurrent": "4", "auth.password_hash.wait_timeout": "2s",
		"requests.max_body_bytes": "2048", "requests.unauthenticated_per_minute": "30", "requests.authenticated_per_minute": "300",
		"requests.read_timeout": "45s", "requests.write_timeout": "3m",
		"events.replay_events": "500", "events.replay_age": "2m", "events.max_streams_per_session": "4",
		"nodes.heartbeat_interval": "20s", "nodes.offline_timeout": "75s", "nodes.pairing_code_validity": "5m",
		"nodes.node_call_timeout": "3s", "nodes.max_body_bytes": "8192", "nodes.max_log_body_bytes": "32768",
		"nodes.unadopted_per_minute": "30", "nodes.adopted_per_minute": "300", "nodes.logs_per_minute": "10",
		"nodes.pending_max": "50", "nodes.pending_expiry": "48h",
		"playback.authority_validity": "20s", "playback.authority_renew_within": "5s",
		"playback.source_wait": "90s", "playback.reconnect_grace": "45s",
		"spotify.pause_limit": "3m",
		"monitoring.listen":   ":4", "monitoring.store_url": "http://store.example:8428", "monitoring.logs_url": "http://logs.example:9428",
		"library.check_timeout": "3s", "library.check_interval": "2m",
		"library.data_root": "/srv/motif-data", "library.upload_max_file_bytes": "5242880",
		"library.upload_min_free_bytes": "0", "library.upload_max_concurrent": "2",
		"speaker_logs.max_file_mib": "2", "speaker_logs.kept_files": "3",
		"speaker_logs.max_age": "48h", "speaker_logs.compress": "false",
		"audio.media_host": "media.example", "audio.media_port": "1705",
		"audio.control_url": "http://snap:1780", "audio.fifo_dir": "/env/fifo", "audio.decoder_socket": "/env/d.sock", "audio.stream_buffer_ms": "500",
		"discovery.enabled": "false", "discovery.instance_name": "Kitchen server",
		"public_certificate.duckdns_name": "my-motif", "public_certificate.own_domain": "music.example.org",
		"public_certificate.address": "192.168.1.20",
	}
	var environ []string
	for _, kv := range KeyList() {
		key, env := kv[0], kv[1]
		if !shellName.MatchString(env) {
			t.Errorf("key %s: environment variable %q is not a legal shell name", key, env)
		}
		v, ok := values[key]
		if !ok {
			v = "/env/" + key
		}
		environ = append(environ, env+"="+v)
	}
	path := writeConfig(t, validYAML)
	cfg, err := Load(path, environ)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicOrigin != "https://env.example" || cfg.Database.Port != 1234 || cfg.Database.SSLMode != "require" ||
		cfg.Database.ConnectRetry.Std() != 90*time.Second || cfg.Log.Level != "debug" || cfg.Listen.ClientAPI != ":3" ||
		cfg.Spotify != (Spotify{Socket: "/env/spotify.socket", PauseLimit: Duration(3 * time.Minute)}) || cfg.Database.Host != "/env/database.host" || cfg.Keys.HMACKeyFile != resolved(filepath.Dir(path), "/env/keys.hmac_key_file") {
		t.Errorf("not every override applied: %+v", cfg)
	}
	wantAuth := Auth{
		AccessLifetime: Duration(10 * time.Minute), RefreshIdleLifetime: Duration(240 * time.Hour),
		InvitationLifetime: Duration(48 * time.Hour), RecoveryLinkLifetime: Duration(2 * time.Hour), SessionCleanupInterval: Duration(30 * time.Minute),
		PasswordHash: PasswordHash{MemoryKiB: 65536, Iterations: 3, Parallelism: 2, MaxConcurrent: 4, WaitTimeout: Duration(2 * time.Second)},
	}
	if cfg.Auth != wantAuth || cfg.Requests != (Requests{MaxBodyBytes: 2048, UnauthenticatedPerMinute: 30, AuthenticatedPerMinute: 300, ReadTimeout: Duration(45 * time.Second), WriteTimeout: Duration(3 * time.Minute)}) {
		t.Errorf("auth and request overrides not applied: %+v, %+v", cfg.Auth, cfg.Requests)
	}
	if cfg.Events != (Events{ReplayEvents: 500, ReplayAge: Duration(2 * time.Minute), MaxStreamsPerSession: 4}) {
		t.Errorf("events overrides not applied: %+v", cfg.Events)
	}
	if cfg.Discovery != (Discovery{Enabled: false, InstanceName: "Kitchen server"}) {
		t.Errorf("discovery overrides not applied: %+v", cfg.Discovery)
	}
	wantNodes := Nodes{
		HeartbeatInterval: Duration(20 * time.Second), OfflineTimeout: Duration(75 * time.Second),
		PairingCodeValidity: Duration(5 * time.Minute), NodeCallTimeout: Duration(3 * time.Second),
		MaxBodyBytes: 8192, MaxLogBodyBytes: 32768, UnadoptedPerMinute: 30, AdoptedPerMinute: 300, LogsPerMinute: 10,
		PendingMax: 50, PendingExpiry: Duration(48 * time.Hour),
	}
	if cfg.Nodes != wantNodes {
		t.Errorf("nodes overrides not applied: %+v", cfg.Nodes)
	}
	wantPlayback := Playback{
		AuthorityValidity: Duration(20 * time.Second), AuthorityRenewWithin: Duration(5 * time.Second),
		SourceWait: Duration(90 * time.Second), ReconnectGrace: Duration(45 * time.Second),
	}
	if cfg.Playback != wantPlayback {
		t.Errorf("playback overrides not applied: %+v", cfg.Playback)
	}
}

// Verifies: NFR-AUDIO-006 (authority is valid for at most 35 seconds; the
// configuration refuses more), and the other playback settings are checked
// with the key named
func TestLoadInvalidPlayback(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		environ []string
		want    []string
	}{
		{name: "validity above the hard bound", yaml: "playback:\n  authority_validity: 36s\n", want: []string{"key playback.authority_validity", "between 1s and 35s"}},
		{name: "environment validity checked", environ: []string{"MOTIF_PLAYBACK_AUTHORITY_VALIDITY=1m"}, want: []string{"key playback.authority_validity"}},
		{name: "zero validity", yaml: "playback:\n  authority_validity: 0s\n", want: []string{"key playback.authority_validity"}},
		{name: "renewal as long as validity", yaml: "playback:\n  authority_validity: 8s\n  authority_renew_within: 8s\n", want: []string{"key playback.authority_renew_within", "shorter than playback.authority_validity"}},
		{name: "renewal longer than default validity", yaml: "playback:\n  authority_renew_within: 31s\n", want: []string{"key playback.authority_renew_within"}},
		{name: "renewal above the contract bound", yaml: "playback:\n  authority_validity: 35s\n  authority_renew_within: 11s\n", want: []string{"key playback.authority_renew_within", "at most 10s"}},
		{name: "negative renewal", yaml: "playback:\n  authority_renew_within: -1s\n", want: []string{"key playback.authority_renew_within"}},
		{name: "zero source wait", yaml: "playback:\n  source_wait: 0s\n", want: []string{"key playback.source_wait"}},
		{name: "source wait above an hour", yaml: "playback:\n  source_wait: 61m\n", want: []string{"key playback.source_wait"}},
		{name: "zero reconnect grace", yaml: "playback:\n  reconnect_grace: 0s\n", want: []string{"key playback.reconnect_grace"}},
		{name: "unknown key", yaml: "playback:\n  authority: 30s\n", want: []string{"key playback.authority", "unknown key"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, validYAML+tc.yaml), tc.environ)
			if err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
	for _, y := range []string{
		"playback:\n  authority_validity: 1s\n  source_wait: 1s\n  reconnect_grace: 1s\n",
		"playback:\n  authority_validity: 35s\n  authority_renew_within: 10s\n  source_wait: 1h\n  reconnect_grace: 1h\n",
	} {
		if _, err := Load(writeConfig(t, validYAML+y), nil); err != nil {
			t.Errorf("Load(%q) = %v, want success", y, err)
		}
	}
}

// Verifies: NFR-DISC-001 (When the configured timeout is shorter than three
// heartbeat periods, the system refuses the configuration), and the other
// node settings are checked with the key named
func TestLoadInvalidNodes(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		environ []string
		want    []string
	}{
		{name: "timeout below three periods", yaml: "nodes:\n  offline_timeout: 29s\n", want: []string{"key nodes.offline_timeout", "at least 3 heartbeat intervals", "NFR-DISC-001"}},
		{name: "timeout below three longer periods", yaml: "nodes:\n  heartbeat_interval: 20s\n  offline_timeout: 30s\n", want: []string{"key nodes.offline_timeout", "1m0s"}},
		{name: "negative timeout", yaml: "nodes:\n  offline_timeout: -30s\n", want: []string{"key nodes.offline_timeout"}},
		{name: "timeout above an hour", yaml: "nodes:\n  offline_timeout: 61m\n", want: []string{"key nodes.offline_timeout"}},
		{name: "environment timeout checked", environ: []string{"MOTIF_NODES_OFFLINE_TIMEOUT=10s"}, want: []string{"key nodes.offline_timeout"}},
		{name: "zero interval", yaml: "nodes:\n  heartbeat_interval: 0s\n", want: []string{"key nodes.heartbeat_interval", "between 1s and 1m0s"}},
		{name: "interval above a minute", yaml: "nodes:\n  heartbeat_interval: 61s\n", want: []string{"key nodes.heartbeat_interval"}},
		{name: "fractional interval", yaml: "nodes:\n  heartbeat_interval: 1500ms\n", want: []string{"key nodes.heartbeat_interval", "whole number of seconds"}},
		{name: "short pairing code", yaml: "nodes:\n  pairing_code_validity: 30s\n", want: []string{"key nodes.pairing_code_validity"}},
		{name: "zero call timeout", yaml: "nodes:\n  node_call_timeout: 0s\n", want: []string{"key nodes.node_call_timeout"}},
		{name: "tiny body limit", yaml: "nodes:\n  max_body_bytes: 100\n", want: []string{"key nodes.max_body_bytes"}},
		{name: "tiny log body limit", yaml: "nodes:\n  max_log_body_bytes: 100\n", want: []string{"key nodes.max_log_body_bytes"}},
		{name: "zero unadopted rate", yaml: "nodes:\n  unadopted_per_minute: 0\n", want: []string{"key nodes.unadopted_per_minute"}},
		{name: "zero adopted rate", yaml: "nodes:\n  adopted_per_minute: 0\n", want: []string{"key nodes.adopted_per_minute"}},
		{name: "zero log rate", yaml: "nodes:\n  logs_per_minute: 0\n", want: []string{"key nodes.logs_per_minute"}},
		{name: "zero pending cap", yaml: "nodes:\n  pending_max: 0\n", want: []string{"key nodes.pending_max"}},
		{name: "short pending expiry", yaml: "nodes:\n  pending_expiry: 1h\n", want: []string{"key nodes.pending_expiry"}},
		{name: "unknown key", yaml: "nodes:\n  offline_after: 30s\n", want: []string{"key nodes.offline_after", "unknown key"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, validYAML+tc.yaml), tc.environ)
			if err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
	for _, y := range []string{
		"nodes:\n  heartbeat_interval: 1s\n  offline_timeout: 3s\n  pairing_code_validity: 1m\n  node_call_timeout: 100ms\n",
		"nodes:\n  heartbeat_interval: 60s\n  offline_timeout: 1h\n  pairing_code_validity: 1h\n  node_call_timeout: 1m\n",
		"nodes:\n  offline_timeout: 30s\n  max_body_bytes: 1024\n  max_log_body_bytes: 1024\n  unadopted_per_minute: 1\n  adopted_per_minute: 1\n  logs_per_minute: 1\n  pending_max: 1\n  pending_expiry: 24h\n",
		"nodes:\n  pending_max: 1000000\n  pending_expiry: 8760h\n",
	} {
		if _, err := Load(writeConfig(t, validYAML+y), nil); err != nil {
			t.Errorf("Load(%q) = %v, want success", y, err)
		}
	}
}

// Verifies: NFR-AUTH-007 (a zero or negative lifetime refuses the start,
// naming the key), NFR-SEC-001 (the limits are configurable and checked)
func TestLoadInvalidAuthAndRequests(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{"zero access lifetime", "auth:\n  access_lifetime: 0s\n", []string{"key auth.access_lifetime", "between"}},
		{"negative access lifetime", "auth:\n  access_lifetime: -15m\n", []string{"key auth.access_lifetime"}},
		{"zero refresh lifetime", "auth:\n  refresh_idle_lifetime: 0s\n", []string{"key auth.refresh_idle_lifetime"}},
		{"negative refresh lifetime", "auth:\n  refresh_idle_lifetime: -1h\n", []string{"key auth.refresh_idle_lifetime"}},
		{"access longer than refresh", "auth:\n  access_lifetime: 2h\n  refresh_idle_lifetime: 1h\n", []string{"key auth.access_lifetime", "must not exceed auth.refresh_idle_lifetime"}},
		{"zero invitation lifetime", "auth:\n  invitation_lifetime: 0s\n", []string{"key auth.invitation_lifetime"}},
		{"negative recovery-link lifetime", "auth:\n  recovery_link_lifetime: -24h\n", []string{"key auth.recovery_link_lifetime"}},
		{"zero cleanup interval", "auth:\n  session_cleanup_interval: 0s\n", []string{"key auth.session_cleanup_interval"}},
		// D-008 fixes five sessions per account; the key is not configurable.
		{"sessions per user", "auth:\n  max_sessions_per_user: 5\n", []string{"key auth.max_sessions_per_user", "unknown key"}},
		{"memory below ADR 0010", "auth:\n  password_hash:\n    memory_kib: 19455\n", []string{"key auth.password_hash.memory_kib", "19456"}},
		{"one iteration", "auth:\n  password_hash:\n    iterations: 1\n", []string{"key auth.password_hash.iterations"}},
		{"no parallelism", "auth:\n  password_hash:\n    parallelism: 0\n", []string{"key auth.password_hash.parallelism"}},
		{"parallelism above 255", "auth:\n  password_hash:\n    parallelism: 256\n", []string{"key auth.password_hash.parallelism"}},
		{"no hashing slot", "auth:\n  password_hash:\n    max_concurrent: 0\n", []string{"key auth.password_hash.max_concurrent"}},
		{"zero wait", "auth:\n  password_hash:\n    wait_timeout: 0s\n", []string{"key auth.password_hash.wait_timeout"}},
		{"unknown hash key", "auth:\n  password_hash:\n    salt_bytes: 8\n", []string{"key auth.password_hash.salt_bytes", "unknown key"}},
		{"tiny body limit", "requests:\n  max_body_bytes: 100\n", []string{"key requests.max_body_bytes"}},
		{"zero unauthenticated rate", "requests:\n  unauthenticated_per_minute: 0\n", []string{"key requests.unauthenticated_per_minute"}},
		{"negative authenticated rate", "requests:\n  authenticated_per_minute: -600\n", []string{"key requests.authenticated_per_minute"}},
		{"zero read timeout", "requests:\n  read_timeout: 0s\n", []string{"key requests.read_timeout"}},
		{"zero write timeout", "requests:\n  write_timeout: 0s\n", []string{"key requests.write_timeout"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, validYAML+tc.yaml), nil)
			if err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
	// Environment overrides are checked the same way.
	_, err := Load(writeConfig(t, validYAML), []string{"MOTIF_AUTH_ACCESS_LIFETIME=0s"})
	if err == nil || !strings.Contains(err.Error(), "key auth.access_lifetime") {
		t.Errorf("MOTIF_AUTH_ACCESS_LIFETIME=0s: error = %v, want the key named", err)
	}
}

// Verifies: FR-OPS-007 (invalid configuration names the key at fault)
func TestLoadInvalidNamesTheKey(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		environ []string
		want    []string
	}{
		{name: "unknown key", yaml: validYAML + "  passwrd: x\n", want: []string{"key database.passwrd", "unknown key"}},
		{name: "unknown section", yaml: validYAML + "extra:\n  a: 1\n", want: []string{"key extra", "unknown key"}},
		{name: "relative Spotify socket", yaml: validYAML + "spotify:\n  socket: run/service.sock\n", want: []string{"key spotify.socket", "absolute path"}},
		{name: "Spotify pause of no length", yaml: validYAML + "spotify:\n  pause_limit: 0s\n", want: []string{"key spotify.pause_limit", "between 1s and 1h"}},
		{name: "duplicate key", yaml: validYAML + "public_origin: https://other\n", want: []string{"key public_origin", "set twice"}},
		{name: "wrong type", yaml: strings.Replace(validYAML, "host: db.example", "host: db.example\n  port: many", 1), want: []string{"key database.port", "integer"}},
		{name: "bad duration", yaml: validYAML + "  connect_retry: soon\n", want: []string{"key database.connect_retry", "duration"}},
		{name: "retry too short", yaml: validYAML + "  connect_retry: 10s\n", want: []string{"key database.connect_retry", "at least 1m0s"}},
		{name: "secret inline is unknown", yaml: validYAML + "  password: hunter2hunter2hunter2\n", want: []string{"key database.password", "unknown key"}},
		{name: "missing secret path", yaml: strings.Replace(validYAML, "  hmac_key_file: keys/hmac.key\n", "", 1), want: []string{"key keys.hmac_key_file", "required"}},
		{name: "http origin", yaml: strings.Replace(validYAML, "https://motif.local", "http://motif.local", 1), want: []string{"key public_origin", "https"}},
		{name: "origin with path", yaml: strings.Replace(validYAML, "https://motif.local", "https://motif.local/app", 1), want: []string{"key public_origin"}},
		{name: "same address twice", yaml: strings.Replace(validYAML, `client_api: ":9443"`, `client_api: ":8443"`, 1), want: []string{"key listen.client_api", "listen.https"}},
		{name: "bad address", yaml: strings.Replace(validYAML, `https: ":8443"`, `https: "8443"`, 1), want: []string{"key listen.https", "host:port"}},
		{name: "bad sslmode", yaml: validYAML + "  sslmode: maybe\n", want: []string{"key database.sslmode"}},
		{name: "bad mode", yaml: validYAML + "mode: testing\n", want: []string{"key mode"}},
		{name: "bad log level", yaml: validYAML + "log:\n  level: loud\n", want: []string{"key log.level"}},
		{name: "section not a mapping", yaml: validYAML + "log: loud\n", want: []string{"key log", "mapping"}},
		{name: "invalid YAML", yaml: "listen: [\n", want: []string{"invalid YAML"}},
		{name: "unknown environment variable", yaml: validYAML, environ: []string{"MOTIF_DATABSE_HOST=x"}, want: []string{"MOTIF_DATABSE_HOST", "names no configuration key"}},
		{name: "bad environment value", yaml: validYAML, environ: []string{"MOTIF_DATABASE_PORT=abc"}, want: []string{"key database.port", "MOTIF_DATABASE_PORT", "integer"}},
		{name: "relative speaker log directory", yaml: validYAML, environ: []string{"MOTIF_SPEAKER_LOGS_DIRECTORY=logs"}, want: []string{"key speaker_logs.directory", "absolute"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, tc.yaml)
			_, err := Load(path, tc.environ)
			if err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("error %q does not name the file", err)
			}
		})
	}
}

// Verifies: IR-AUDIO-002, FR-OPS-007 (D-216: the media host sent to nodes is a DNS name or an IPv4 address, never IPv6)
func TestLoadMediaHostIsNotIPv6(t *testing.T) {
	for _, env := range [][]string{
		{"MOTIF_AUDIO_MEDIA_HOST=fd00::2"},
		{"MOTIF_PUBLIC_ORIGIN=https://[fd00::2]:8443"},
	} {
		_, err := Load(writeConfig(t, validYAML), env)
		if err == nil || !strings.Contains(err.Error(), "key audio.media_host") || !strings.Contains(err.Error(), "IPv6") {
			t.Errorf("%v: error = %v, want audio.media_host refused as IPv6", env, err)
		}
	}
	for _, host := range []string{"media.example", "192.168.1.20"} {
		if _, err := Load(writeConfig(t, validYAML), []string{"MOTIF_AUDIO_MEDIA_HOST=" + host}); err != nil {
			t.Errorf("media host %q: error = %v, want accepted", host, err)
		}
	}
}
