package keys

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// homeCAName starts the common name of every home CA.
	homeCAName = "motif "
	// organization is the subject organisation of motif's certificates.
	// Together with "self-signed and no CA" it identifies the browser
	// certificate of versions before ADR 0149.
	organization = "motif"
	// maxCommonName is the length limit of a common name (RFC 5280, A.1).
	maxCommonName = 64
	// newSuffix marks the files of a replacement that is under way.
	newSuffix = ".new"
)

// homeNames are the DNS names, each with everything below it, that a home CA
// may vouch for (ADR 0149 point 2).
var homeNames = []string{"local", "localhost", "home.arpa", "internal", "lan", "home"}

// homeNetworks are the addresses a home CA may vouch for: private, link-local
// and loopback. Both families are always listed: a family that a certificate
// authority does not constrain is not limited at all.
var homeNetworks = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "127.0.0.0/8",
	"fc00::/7", "fe80::/10", "::1/128",
}

func developmentUnit(development bool) []string {
	if development {
		return []string{DevelopmentOrganizationalUnit}
	}
	return nil
}

// homeCATemplate is the certificate of a home CA (ADR 0149 points 1 and 2).
// The shape was checked with macOS, iOS Safari and Chromium; change nothing of
// it without checking there again.
func homeCATemplate(opts InitOptions, unit []string) (*x509.Certificate, error) {
	tag := make([]byte, 2)
	if _, err := io.ReadFull(opts.Rand, tag); err != nil {
		return nil, fmt.Errorf("init: random name: %w", err)
	}
	host := opts.Hostname
	if limit := maxCommonName - len(homeCAName) - 1 - hex.EncodedLen(len(tag)); len(host) > limit {
		host = strings.ToValidUTF8(host[:limit], "")
	}
	if host != "" {
		host += " "
	}
	networks := make([]*net.IPNet, 0, len(homeNetworks))
	for _, cidr := range homeNetworks {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("init: %w", err)
		}
		networks = append(networks, network)
	}
	return &x509.Certificate{
		Subject:                     pkix.Name{CommonName: homeCAName + host + hex.EncodeToString(tag), Organization: []string{organization}, OrganizationalUnit: unit},
		IsCA:                        true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign,
		ExtKeyUsage:                 []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         homeNames,
		PermittedIPRanges:           networks,
	}, nil
}

// IsHomeCA reports whether cert is a home CA made by Init, from which the
// server derives its certificate. A certificate authority from elsewhere is
// not one, so it is never offered for installation.
func IsHomeCA(cert *x509.Certificate) bool {
	if cert == nil {
		return false
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	return ok && pub.Curve == elliptic.P256() &&
		cert.BasicConstraintsValid && cert.IsCA && cert.MaxPathLenZero &&
		cert.PermittedDNSDomainsCritical && slices.Contains(cert.PermittedDNSDomains, homeNames[0]) && len(cert.PermittedIPRanges) > 0 &&
		strings.HasPrefix(cert.Subject.CommonName, homeCAName) &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject)
}

// isOldBrowserCertificate reports whether cert is the self-signed browser
// certificate that Init made before ADR 0149.
func isOldBrowserCertificate(cert *x509.Certificate) bool {
	return !cert.IsCA &&
		slices.Equal(cert.Subject.Organization, []string{organization}) &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}

// replaceOldBrowserPair replaces motif's own old self-signed browser pair in
// opts.Dir by a home CA and returns the two files, or none when the pair is
// missing, incomplete, already a home CA or from elsewhere.
//
// Both new files are complete on disk, as browser.key.new and browser.crt.new,
// before the first rename; the key is renamed first. An interruption leaves
// one of two states, and the next run repairs both:
//
//   - before the first rename, the old pair is intact and the new files are
//     dropped and made again;
//   - between the renames, browser.key is the new key and browser.crt still the
//     old certificate. The server refuses to start with that pair, and
//     browser.crt.new, which matches the key, only needs its rename.
func replaceOldBrowserPair(opts InitOptions) ([]string, error) {
	certPath, keyPath := filepath.Join(opts.Dir, BrowserCertFile), filepath.Join(opts.Dir, BrowserKeyFile)
	newCert, newKey := certPath+newSuffix, keyPath+newSuffix

	cert, err := readIfExists(certPath)
	if err != nil {
		return nil, err
	}
	if cert == nil {
		return nil, nil
	}
	old, err := parseCertificate("init", certPath, cert)
	if err != nil || !isOldBrowserCertificate(old) {
		return nil, nil //nolint:nilerr // what motif cannot read is not its own; the server names the fault at start.
	}
	key, err := readIfExists(keyPath)
	if err != nil || key == nil {
		return nil, err // Init refuses half a pair.
	}
	if _, err := tls.X509KeyPair(cert, key); err != nil {
		pending, err := readIfExists(newCert)
		if err != nil {
			return nil, err
		}
		if _, err := tls.X509KeyPair(pending, key); err != nil {
			return nil, nil //nolint:nilerr // a key from elsewhere: nothing here is motif's to replace.
		}
		if err := replaceFile(newCert, certPath); err != nil {
			return nil, err
		}
		return []string{keyPath, certPath}, nil
	}

	for _, path := range []string{newKey, newCert} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("init: %w", err)
		}
	}
	// A development pair stays one, whoever runs the replacement (ADR 0021).
	tmpl, err := homeCATemplate(opts, developmentUnit(opts.Development || IsDevelopmentCertificate(old)))
	if err != nil {
		return nil, err
	}
	certPEM, keyPEM, err := selfSigned(tmpl, opts.Now(), opts.Rand)
	if err != nil {
		return nil, err
	}
	if err := writeNew(newKey, keyPEM); err != nil {
		return nil, err
	}
	if err := writeNew(newCert, certPEM); err != nil {
		return nil, err
	}
	if err := syncDir(opts.Dir); err != nil {
		return nil, err
	}
	if err := replaceFile(newKey, keyPath); err != nil {
		return nil, err
	}
	if err := replaceFile(newCert, certPath); err != nil {
		return []string{keyPath}, err
	}
	return []string{keyPath, certPath}, nil
}

// replaceFile renames from to to and makes the rename durable, so a power cut
// cannot reorder it with the next one.
func replaceFile(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return fmt.Errorf("init: %w", err)
	}
	return syncDir(filepath.Dir(to))
}

func syncDir(path string) error {
	dir, err := os.Open(path) // #nosec G304 -- the directory the operator named.
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}
	_ = dir.Sync() // Windows cannot sync a directory.
	return dir.Close()
}

// readIfExists reads path; nil without an error means it does not exist.
func readIfExists(path string) ([]byte, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- a file of the folder the operator named.
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("init: %w", err)
	}
	return data, nil
}
