package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: FR-OPS-007 (the public name is off by default, is the DuckDNS name or the own domain, and a wrong value stops
// the start with its key)
func TestPublicCertificateSettings(t *testing.T) {
	path := writeConfig(t, validYAML)
	load := func(settings ...string) (*Config, error) {
		var environ []string
		for _, s := range settings {
			environ = append(environ, "MOTIF_PUBLIC_CERTIFICATE_"+s)
		}
		environ = append(environ, "MOTIF_PUBLIC_CERTIFICATE_DUCKDNS_TOKEN_FILE=secrets/token")
		return Load(path, environ)
	}
	for settings, want := range map[string]string{
		"":                      "",
		"DUCKDNS_NAME=my-motif": "my-motif.duckdns.org",
		"DUCKDNS_NAME=my-motif OWN_DOMAIN=music.example.org ADDRESS=10.0.0.7": "music.example.org",
	} {
		cfg, err := load(strings.Fields(settings)...)
		if err != nil {
			t.Errorf("%q: %v", settings, err)
			continue
		}
		if got := cfg.PublicHost(); got != want {
			t.Errorf("%q: host %q, want %q", settings, got, want)
		}
	}
	for settings, key := range map[string]string{
		"DUCKDNS_NAME=my-motif.duckdns.org":              "duckdns_name",
		"DUCKDNS_NAME=My":                                "duckdns_name",
		"DUCKDNS_NAME=a&ip=b":                            "duckdns_name",
		"OWN_DOMAIN=music.example.org":                   "own_domain",
		"DUCKDNS_NAME=my-motif OWN_DOMAIN=music":         "own_domain",
		"DUCKDNS_NAME=my-motif OWN_DOMAIN=192.168.1.20":  "own_domain",
		"DUCKDNS_NAME=my-motif OWN_DOMAIN=*.example.org": "own_domain",
		"DUCKDNS_NAME=my-motif ADDRESS=fe80::1":          "address",
		"DUCKDNS_NAME=my-motif DIRECTORY=here":           "directory",
	} {
		if _, err := load(strings.Fields(settings)...); err == nil || !strings.Contains(err.Error(), "public_certificate."+key) {
			t.Errorf("%q: %v, want a fault of %s", settings, err, key)
		}
	}
	if _, err := Load(path, []string{"MOTIF_PUBLIC_CERTIFICATE_DUCKDNS_NAME=my-motif"}); err == nil || !strings.Contains(err.Error(), "public_certificate.duckdns_token_file") {
		t.Errorf("without a token file: %v", err)
	}
	cfg, err := load("DUCKDNS_NAME=my-motif")
	if err != nil || cfg.PublicCertificate.DuckDNSTokenFile != filepath.Join(filepath.Dir(path), "secrets/token") {
		t.Errorf("token file %v, %v", cfg, err)
	}
}
