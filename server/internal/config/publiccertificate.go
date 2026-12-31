package config

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
)

// PublicCertificate is a name at DuckDNS, or an own domain that refers to one,
// under which the server is open with a certificate of Let's Encrypt, beside
// public_origin (ADR 0191).
type PublicCertificate struct {
	// DuckDNSName is the name without .duckdns.org. Empty means no public name.
	DuckDNSName string `yaml:"duckdns_name"`
	// DuckDNSTokenFile holds the token of the DuckDNS account.
	DuckDNSTokenFile string `yaml:"duckdns_token_file"`
	// OwnDomain is the name people open instead of the DuckDNS one. Its owner
	// makes a CNAME record from _acme-challenge.<own_domain> to the DuckDNS name.
	OwnDomain string `yaml:"own_domain"`
	// Address is the IPv4 address in the home that the server sets at DuckDNS;
	// empty leaves it as it is.
	Address string `yaml:"address"`
	// Directory keeps the certificate, its key and the account.
	Directory string `yaml:"directory"`
}

// DefaultPublicCertificateDirectory is a volume of its own in the server image.
const DefaultPublicCertificateDirectory = "/var/lib/motif/public-certificate"

// PublicHost is the public name, in lower case, or "" (ADR 0191).
func (c *Config) PublicHost() string {
	switch p := c.PublicCertificate; {
	case p.DuckDNSName == "":
		return ""
	case p.OwnDomain != "":
		return p.OwnDomain
	default:
		return p.DuckDNSName + ".duckdns.org"
	}
}

// The two forms of a public name. DuckDNS allows one label; an own domain has at
// least two, and none of a single label or an address gets a certificate.
var (
	duckDNSName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	ownDomain   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
)

// validatePublicCertificate checks the public name and resolves the path of the
// token against dir. Without a name the rest is not used.
func validatePublicCertificate(p *PublicCertificate, dir string) []Problem {
	var ps []Problem
	add := func(key, format string, args ...any) {
		ps = append(ps, Problem{Key: "public_certificate." + key, Msg: fmt.Sprintf(format, args...)})
	}
	if p.DuckDNSName == "" {
		if p.OwnDomain != "" {
			add("own_domain", "needs public_certificate.duckdns_name too")
		}
		return ps
	}
	if !duckDNSName.MatchString(p.DuckDNSName) {
		add("duckdns_name", "must be the name without .duckdns.org, in lower case, got %q", p.DuckDNSName)
	}
	if p.OwnDomain != "" && (len(p.OwnDomain) > 253 || !ownDomain.MatchString(p.OwnDomain)) {
		add("own_domain", "must be a domain name in lower case such as music.example.org, got %q", p.OwnDomain)
	}
	if a, err := netip.ParseAddr(p.Address); p.Address != "" && (err != nil || !a.Is4()) {
		add("address", "must be an IPv4 address, got %q", p.Address)
	}
	if p.DuckDNSTokenFile == "" {
		add("duckdns_token_file", "is required (the path of the file holding the token)")
	} else if !filepath.IsAbs(p.DuckDNSTokenFile) {
		p.DuckDNSTokenFile = filepath.Join(dir, p.DuckDNSTokenFile)
	}
	if !filepath.IsAbs(p.Directory) {
		add("directory", "must be an absolute path, got %q", p.Directory)
	}
	return ps
}
