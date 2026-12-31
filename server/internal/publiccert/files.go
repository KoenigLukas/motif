package publiccert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The files of the directory. All of them can be made again, so no backup holds
// them.
const (
	accountFile     = "account.key"     // the account at Let's Encrypt
	certificateFile = "certificate.pem" // private key, certificate and its chain
	resultFile      = "result"          // of the last attempt: resultOK, or why it failed
)

const resultOK = "ok"

// State is what the directory says about the public name.
type State struct {
	// Certificate is the stored one, or nil.
	Certificate *x509.Certificate
	// Checked says that the running server has finished an attempt.
	Checked bool
	// Problem is why that attempt failed, or "".
	Problem string
}

// Status reads the state of the public name host.
func Status(directory, host string) State {
	var s State
	if pair, err := storedFor(directory, host); err == nil && pair != nil {
		s.Certificate = pair.Leaf
	}
	if result, err := os.ReadFile(filepath.Join(directory, resultFile)); err == nil { // #nosec G304 -- the configured directory.
		s.Checked = true
		if s.Problem = strings.TrimSpace(string(result)); s.Problem == resultOK {
			s.Problem = ""
		}
	}
	return s
}

// storedFor reads the stored certificate; nil without an error when there is none
// for host.
func storedFor(directory, host string) (*tls.Certificate, error) {
	data, err := os.ReadFile(filepath.Join(directory, certificateFile)) // #nosec G304 -- the configured directory.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", certificateFile, err)
	}
	if pair.Leaf.VerifyHostname(host) != nil {
		return nil, nil // of an earlier name
	}
	return &pair, nil
}

// store writes the certificate with its key in one step.
func store(directory string, chain [][]byte, key *ecdsa.PrivateKey) error {
	data, err := encodeKey(key)
	if err != nil {
		return err
	}
	for _, der := range chain {
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return replace(filepath.Join(directory, certificateFile), data)
}

// accountKey reads the key of the account, or makes and stores one.
func accountKey(directory string) (crypto.Signer, error) {
	path := filepath.Join(directory, accountFile)
	data, err := os.ReadFile(path) // #nosec G304 -- the configured directory.
	if err == nil {
		if block, _ := pem.Decode(data); block != nil {
			if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
				if signer, ok := key.(crypto.Signer); ok {
					return signer, nil
				}
			}
		}
		// Unreadable: a new account does as well.
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	if data, err = encodeKey(key); err != nil {
		return nil, err
	}
	return key, replace(path, data)
}

func encodeKey(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// replace writes a file that only the server may read, so that a power cut
// leaves the old one or the new one.
func replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone after the rename
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// TokenFile returns the reader of the file with the DuckDNS token.
func TokenFile(path string) func() (string, error) {
	return func() (string, error) {
		data, err := os.ReadFile(path) // #nosec G304 -- the configured file.
		if err != nil {
			return "", fmt.Errorf("the DuckDNS token cannot be read: %w", err)
		}
		return strings.TrimSpace(string(data)), nil
	}
}
