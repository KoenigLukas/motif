// Package keys creates, loads and fingerprints the server's key material
// (ADR 0028): the home CA and the server certificate derived from it (ADR 0149),
// or a browser pair from elsewhere, the control key and
// certificate (ADR 0015) and the HMAC key (ADR 0010), plus the database
// password file. The server never generates missing material at start; it
// refuses to start (ADR 0028).
package keys

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// Minimum secret lengths (FR-OPS-007).
const (
	// MinHMACKeyBytes is fixed by ADR 0028.
	MinHMACKeyBytes = 32
	// MinDatabasePasswordBytes is the shortest database password accepted.
	MinDatabasePasswordBytes = 16
)

// File names `init` writes into its directory.
const (
	BrowserCertFile = "browser.crt"
	BrowserKeyFile  = "browser.key"
	ControlCertFile = "control.crt"
	ControlKeyFile  = "control.key"
	HMACKeyFile     = "hmac.key"
	// DatabasePasswordFile is the database password next to them, written by
	// InitDatabasePassword (`init --db-password` and stackinit).
	DatabasePasswordFile = "db-password"
)

// Development secrets (ADR 0021). `task dev:init` marks every secret it writes
// inside the secret itself, so the mark travels with any single file copied
// out of .dev/: both certificates carry DevelopmentOrganizationalUnit in their
// subject, and the HMAC key and the database password start with
// DevelopmentSecretPrefix. A server outside development mode refuses each
// marked secret, naming its key. Only `task dev:init` (InitOptions.Development)
// writes the marks; `motif-server init` and `task staging:init` never do.
const (
	DevelopmentOrganizationalUnit = "motif development"
	DevelopmentSecretPrefix       = "motif-dev-" // #nosec G101 -- a public marker, not a credential.
)

// DevelopmentMarkerFile is the name of the file `task dev:init` also writes
// next to development secrets. A server that finds it next to any of its
// secrets refuses to start unless it runs in development mode. It marks only
// the folder; the marks inside the secrets are the check that travels.
const DevelopmentMarkerFile = "DEVELOPMENT-ONLY"

// Material is the loaded key material. It is never logged.
type Material struct {
	// Browser is the home CA, or a pair from elsewhere, of the HTTPS browser
	// listener; NewBrowserCertificates turns it into what the listener presents.
	Browser tls.Certificate
	// Control is the server control key, presented on the Client API
	// listener and as client certificate on Node API calls (ADR 0015).
	Control tls.Certificate
	// HMACKey keys the hashes of stored random secrets (ADR 0010).
	HMACKey []byte
	// DatabasePassword is the PostgreSQL password.
	DatabasePassword string
}

// String hides the material from accidental formatting.
func (*Material) String() string { return "keys.Material{…}" }

// GoString hides the material from %#v.
func (m *Material) GoString() string { return m.String() }

// Error is a fault in the key material, naming the configuration key and the
// file at fault.
type Error struct {
	Key  string
	File string
	Msg  string
}

func (e *Error) Error() string {
	if e.File == "" {
		return fmt.Sprintf("key material: %s: %s", e.Key, e.Msg)
	}
	return fmt.Sprintf("key material: %s (%s): %s", e.Key, e.File, e.Msg)
}

// Load reads and checks every secret the configuration names. It refuses
// missing files, unusable keys, secrets shorter than their minimum and
// secrets equal to another secret (FR-OPS-007).
func Load(cfg *config.Config) (*Material, error) {
	k := cfg.Keys
	if err := checkDevelopmentSecrets(cfg); err != nil {
		return nil, err
	}
	browser, err := LoadBrowser(cfg)
	if err != nil {
		return nil, err
	}
	control, err := loadPair("keys.control_cert_file", k.ControlCertFile, "keys.control_key_file", k.ControlKeyFile)
	if err != nil {
		return nil, err
	}
	hmacKey, err := readSecret("keys.hmac_key_file", k.HMACKeyFile)
	if err != nil {
		return nil, err
	}
	if len(hmacKey) < MinHMACKeyBytes {
		return nil, &Error{Key: "keys.hmac_key_file", File: k.HMACKeyFile, Msg: fmt.Sprintf("the HMAC key must be at least %d bytes, it has %d", MinHMACKeyBytes, len(hmacKey))}
	}
	password, err := readSecret("database.password_file", cfg.Database.PasswordFile)
	if err != nil {
		return nil, err
	}
	// A password file usually ends with a newline that is not part of it.
	password = bytes.TrimRight(password, "\r\n")
	if len(password) < MinDatabasePasswordBytes {
		return nil, &Error{Key: "database.password_file", File: cfg.Database.PasswordFile, Msg: fmt.Sprintf("the database password must be at least %d bytes, it has %d", MinDatabasePasswordBytes, len(password))}
	}

	if cfg.Mode != config.ModeDevelopment {
		marked := []struct {
			key, file, mark string
			dev             bool
		}{
			{"keys.browser_cert_file", k.BrowserCertFile, "certificate subject " + DevelopmentOrganizationalUnit, IsDevelopmentCertificate(browser.Leaf)},
			{"keys.control_cert_file", k.ControlCertFile, "certificate subject " + DevelopmentOrganizationalUnit, IsDevelopmentCertificate(control.Leaf)},
			{"keys.hmac_key_file", k.HMACKeyFile, "prefix " + DevelopmentSecretPrefix, IsDevelopmentSecret(hmacKey)},
			{"database.password_file", cfg.Database.PasswordFile, "prefix " + DevelopmentSecretPrefix, IsDevelopmentSecret(password)},
		}
		for _, m := range marked {
			if m.dev {
				return nil, &Error{Key: m.key, File: m.file, Msg: "this is a development secret (" + m.mark + "); the server uses development secrets only in development mode (ADR 0021)"}
			}
		}
	}

	if SPKIFingerprint(browser.Leaf) == SPKIFingerprint(control.Leaf) {
		return nil, &Error{Key: "keys.control_key_file", File: k.ControlKeyFile, Msg: "the control key equals the browser key; they must be separate keys (ADR 0015)"}
	}
	browserKey, err := x509.MarshalPKCS8PrivateKey(browser.PrivateKey)
	if err != nil {
		return nil, &Error{Key: "keys.browser_key_file", File: k.BrowserKeyFile, Msg: "unsupported private key type"}
	}
	controlKey, err := x509.MarshalPKCS8PrivateKey(control.PrivateKey)
	if err != nil {
		return nil, &Error{Key: "keys.control_key_file", File: k.ControlKeyFile, Msg: "unsupported private key type"}
	}
	secrets := []struct {
		key, file string
		value     []byte
	}{
		{"database.password_file", cfg.Database.PasswordFile, password},
		{"keys.hmac_key_file", k.HMACKeyFile, hmacKey},
		{"keys.browser_key_file", k.BrowserKeyFile, browserKey},
		{"keys.control_key_file", k.ControlKeyFile, controlKey},
	}
	for i := range secrets {
		for j := i + 1; j < len(secrets); j++ {
			if subtle.ConstantTimeCompare(secrets[i].value, secrets[j].value) == 1 {
				return nil, &Error{Key: secrets[j].key, File: secrets[j].file, Msg: "this secret equals the one of " + secrets[i].key + "; every secret must be different"}
			}
		}
	}
	return &Material{Browser: browser, Control: control, HMACKey: hmacKey, DatabasePassword: string(password)}, nil
}

// IsDevelopmentCertificate reports whether cert carries the development mark
// in its subject.
func IsDevelopmentCertificate(cert *x509.Certificate) bool {
	return cert != nil && slices.Contains(cert.Subject.OrganizationalUnit, DevelopmentOrganizationalUnit)
}

// IsDevelopmentSecret reports whether the content of a secret file carries
// the development prefix.
func IsDevelopmentSecret(content []byte) bool {
	return bytes.HasPrefix(content, []byte(DevelopmentSecretPrefix))
}

// DevelopmentMarks lists the files in dir that mark it as a development
// folder: the DevelopmentMarkerFile and each certificate, HMAC key or database
// password file that carries a development mark. A missing folder or file is
// no mark; any other fault is an error naming the file. `task staging:init`
// uses it to refuse a development folder.
func DevelopmentMarks(dir string) ([]string, error) {
	var marks []string
	marker := filepath.Join(dir, DevelopmentMarkerFile)
	switch _, err := os.Lstat(marker); {
	case err == nil:
		marks = append(marks, marker)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("cannot check %s: %w", marker, err)
	}
	for _, name := range []string{BrowserCertFile, ControlCertFile, HMACKeyFile, DatabasePasswordFile} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path) // #nosec G304 -- a file of the folder the operator named.
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("cannot check %s: %w", path, err)
		}
		dev := IsDevelopmentSecret(data)
		if name == BrowserCertFile || name == ControlCertFile {
			cert, err := parseCertificate(name, path, data)
			if err != nil {
				return nil, err
			}
			dev = IsDevelopmentCertificate(cert)
		}
		if dev {
			marks = append(marks, path)
		}
	}
	return marks, nil
}

// checkDevelopmentSecrets refuses development secrets outside development
// mode (ADR 0021): a DevelopmentMarkerFile in the directory of any secret
// file marks the whole set as development-only. A marker that cannot be
// checked (any fault other than "does not exist") also refuses the start.
func checkDevelopmentSecrets(cfg *config.Config) error {
	if cfg.Mode == config.ModeDevelopment {
		return nil
	}
	for _, f := range []struct{ key, path string }{
		{"keys.browser_cert_file", cfg.Keys.BrowserCertFile},
		{"keys.browser_key_file", cfg.Keys.BrowserKeyFile},
		{"keys.control_cert_file", cfg.Keys.ControlCertFile},
		{"keys.control_key_file", cfg.Keys.ControlKeyFile},
		{"keys.hmac_key_file", cfg.Keys.HMACKeyFile},
		{"database.password_file", cfg.Database.PasswordFile},
	} {
		marker := filepath.Join(filepath.Dir(f.path), DevelopmentMarkerFile)
		_, err := os.Lstat(marker)
		switch {
		case err == nil:
			return &Error{Key: f.key, File: f.path, Msg: "this is a development secret (" + marker + " exists); the server uses development secrets only in development mode (ADR 0021)"}
		case !errors.Is(err, fs.ErrNotExist):
			return &Error{Key: f.key, File: marker, Msg: "cannot check for the development marker: " + err.Error()}
		}
	}
	return nil
}

func readSecret(key, path string) ([]byte, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- the configuration names the secret files.
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, &Error{Key: key, File: path, Msg: "file does not exist; create it with `motif-server init`"}
	case err != nil:
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, &Error{Key: key, File: path, Msg: "cannot read file: " + err.Error()}
	}
	return data, nil
}

func loadPair(certKey, certPath, keyKey, keyPath string) (tls.Certificate, error) {
	certPEM, err := readSecret(certKey, certPath)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM, err := readSecret(keyKey, keyPath)
	if err != nil {
		return tls.Certificate{}, err
	}
	// A broken certificate is blamed on the certificate file, not the key.
	leaf, err := parseCertificate(certKey, certPath, certPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		// The parse error never contains key bytes, but keep it generic.
		msg := "the certificate and the key are not a valid PEM pair"
		if strings.Contains(err.Error(), "does not match") {
			msg = "the private key does not match the certificate of " + certKey
		}
		return tls.Certificate{}, &Error{Key: keyKey, File: keyPath, Msg: msg}
	}
	// Set Leaf explicitly: tls.X509KeyPair leaves it nil under
	// GODEBUG=x509keypairleaf=0, and the development-mark check and the
	// fingerprints depend on it.
	pair.Leaf = leaf
	return pair, nil
}

// SPKIFingerprint returns "sha256:" plus the lowercase hex SHA-256 of the
// certificate's public key (SPKI): the control key fingerprint and the node
// identity of ADR 0015.
func SPKIFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// CertFingerprint returns "sha256:" plus the lowercase hex SHA-256 of the DER
// certificate, the fingerprint a browser shows (ADR 0005, NFR-SEC-008).
func CertFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// DisplayFingerprint formats a "sha256:<hex>" fingerprint the way browsers
// show it: upper-case byte pairs separated by colons.
func DisplayFingerprint(fp string) string {
	h := strings.ToUpper(strings.TrimPrefix(fp, "sha256:"))
	pairs := make([]string, 0, len(h)/2)
	for i := 0; i+1 < len(h); i += 2 {
		pairs = append(pairs, h[i:i+2])
	}
	return strings.Join(pairs, ":")
}
