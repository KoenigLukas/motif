package keys

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Certificate validity (ADR 0015, ADR 0149). The certificates start a year
// before generation, so a generating clock that runs ahead does not make them
// "not yet valid", and last long, so a wrong clock never makes them expire.
// Nodes pin the control certificate's key and devices trust the home CA, so
// regeneration means pairing or setting them up again.
const (
	backdate = 365 * 24 * time.Hour
	validity = 20 * 365 * 24 * time.Hour
)

// InitOptions configures Init.
type InitOptions struct {
	// Dir receives the files. It is created with mode 0700 when missing.
	Dir string
	// Hostname is the machine's host name, which goes into the name of the
	// home CA so people can tell two installations apart; empty leaves it out.
	Hostname string
	// Development marks the material as development secrets (ADR 0021): the
	// certificates get DevelopmentOrganizationalUnit in their subject and the
	// HMAC key starts with DevelopmentSecretPrefix. Only `task dev:init` sets it.
	Development bool
	// Now and Rand default to time.Now and crypto/rand.
	Now  func() time.Time
	Rand io.Reader
}

// InitResult names the files that Init wrote.
type InitResult struct {
	// Created did not exist before.
	Created []string
	// Replaced are the two files of an old browser pair that a home CA took
	// the place of: every device meets a new certificate.
	Replaced []string
}

// Init creates the key material that is missing in opts.Dir, each file with
// mode 0600, and returns the names of the files it wrote. When only one file
// of a certificate and key pair exists, it refuses, because a new key would not
// match the existing certificate.
//
// It overwrites nothing, with one exception (ADR 0149 point 7): the
// self-signed browser pair of an earlier version is replaced by a home CA, once
// (replaceOldBrowserPair).
func Init(opts InitOptions) (InitResult, error) {
	var res InitResult
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Rand == nil {
		opts.Rand = rand.Reader
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return res, fmt.Errorf("init: create %s: %w", opts.Dir, err)
	}
	var err error
	if res.Replaced, err = replaceOldBrowserPair(opts); err != nil {
		return res, err
	}

	unit := developmentUnit(opts.Development)
	pairs := []struct {
		cert, key string
		template  func() (*x509.Certificate, error)
	}{
		{BrowserCertFile, BrowserKeyFile, func() (*x509.Certificate, error) { return homeCATemplate(opts, unit) }},
		{ControlCertFile, ControlKeyFile, func() (*x509.Certificate, error) {
			return &x509.Certificate{
				Subject: pkix.Name{CommonName: "motif server control key", Organization: []string{"motif"}, OrganizationalUnit: unit},
				// Server certificate of the Client API, client certificate on
				// Node API calls (ADR 0015).
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
				KeyUsage:    x509.KeyUsageDigitalSignature,
			}, nil
		}},
	}
	for _, p := range pairs {
		certPath, keyPath := filepath.Join(opts.Dir, p.cert), filepath.Join(opts.Dir, p.key)
		certExists, err := pathExists(certPath)
		if err != nil {
			return res, err
		}
		keyExists, err := pathExists(keyPath)
		if err != nil {
			return res, err
		}
		switch {
		case certExists && keyExists:
			continue
		case certExists != keyExists:
			return res, &Error{Key: "init", File: keyPath, Msg: fmt.Sprintf("only one of %s and %s exists; move it away or restore the other one, a new key would not match it", certPath, keyPath)}
		}
		tmpl, err := p.template()
		if err != nil {
			return res, err
		}
		certPEM, keyPEM, err := selfSigned(tmpl, opts.Now(), opts.Rand)
		if err != nil {
			return res, err
		}
		// Key first: a crash between the two writes leaves no orphaned
		// certificate whose key is lost.
		if err := writeNew(keyPath, keyPEM); err != nil {
			return res, err
		}
		res.Created = append(res.Created, keyPath)
		if err := writeNew(certPath, certPEM); err != nil {
			return res, err
		}
		res.Created = append(res.Created, certPath)
	}

	hmacPath := filepath.Join(opts.Dir, HMACKeyFile)
	ok, err := pathExists(hmacPath)
	if err != nil {
		return res, err
	}
	if !ok {
		key := make([]byte, MinHMACKeyBytes)
		if _, err := io.ReadFull(opts.Rand, key); err != nil {
			return res, fmt.Errorf("init: random HMAC key: %w", err)
		}
		if opts.Development {
			// The prefix comes on top of the full random length.
			key = append([]byte(DevelopmentSecretPrefix), key...)
		}
		if err := writeNew(hmacPath, key); err != nil {
			return res, err
		}
		res.Created = append(res.Created, hmacPath)
	}
	return res, nil
}

// InitDatabasePassword creates the database password file in dir with mode
// 0600 when it is missing: 32 random bytes in hex, after
// DevelopmentSecretPrefix for a development secret (ADR 0021). It returns the
// file's name, or "" when the file exists; it never overwrites one.
func InitDatabasePassword(dir string, development bool) (string, error) {
	path := filepath.Join(dir, DatabasePasswordFile)
	exists, err := pathExists(path)
	if err != nil || exists {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("init: random database password: %w", err)
	}
	value := hex.EncodeToString(raw)
	if development {
		// The prefix comes on top of the full random length.
		value = DevelopmentSecretPrefix + value
	}
	if err := writeNew(path, []byte(value)); err != nil {
		return "", err
	}
	return path, nil
}

// selfSigned creates an ECDSA P-256 key and a self-signed certificate.
// ECDSA P-256 rather than Ed25519, because browsers do not accept Ed25519
// server certificates.
func selfSigned(tmpl *x509.Certificate, now time.Time, rnd io.Reader) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rnd)
	if err != nil {
		return nil, nil, fmt.Errorf("init: generate key: %w", err)
	}
	serial, err := rand.Int(rnd, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, fmt.Errorf("init: serial number: %w", err)
	}
	tmpl.SerialNumber = serial
	tmpl.NotBefore = now.Add(-backdate).UTC().Truncate(time.Second)
	tmpl.NotAfter = now.Add(validity).UTC().Truncate(time.Second)
	tmpl.BasicConstraintsValid = true
	der, err := x509.CreateCertificate(rnd, tmpl, tmpl, key.Public(), crypto.Signer(key))
	if err != nil {
		return nil, nil, fmt.Errorf("init: create certificate: %w", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("init: encode key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("init: %w", err)
	}
}

// writeNew creates path with mode 0600, on disk when it returns, and fails when
// path exists.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- path is inside the directory the operator named.
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("init: write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("init: write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("init: write %s: %w", path, err)
	}
	return nil
}

// ReadCertificate reads the first certificate of a PEM file. key names the
// configuration key in errors.
func ReadCertificate(key, path string) (*x509.Certificate, error) {
	data, err := readSecret(key, path)
	if err != nil {
		return nil, err
	}
	return parseCertificate(key, path, data)
}

// parseCertificate parses the first PEM certificate in data; faults name the
// certificate's own key.
func parseCertificate(key, path string, data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, &Error{Key: key, File: path, Msg: "no PEM certificate found"}
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, &Error{Key: key, File: path, Msg: "invalid certificate: " + err.Error()}
	}
	return cert, nil
}
