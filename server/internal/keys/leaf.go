package keys

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// Validity of a derived server certificate (ADR 0149 point 4): one per period
// of 365 days since the CA was made, valid from leafBefore before its period
// to leafAfter after it, 820 days in all. Apple refuses more than 825 days.
const (
	leafPeriod = 365 * 24 * time.Hour
	leafBefore = 227 * 24 * time.Hour
	leafAfter  = 228 * 24 * time.Hour
)

// hostName is the form of a DNS name that goes into a certificate, in lower
// case.
var hostName = regexp.MustCompile(`^[a-z0-9_-]{1,63}(\.[a-z0-9_-]{1,63})*$`)

// BrowserCertificates gives the browser listener its certificate: the one
// derived from the home CA for the current period, or a pair from elsewhere
// as it is (ADR 0149). It is safe for concurrent use.
type BrowserCertificates struct {
	pair tls.Certificate
	now  func() time.Time

	// Set only with a home CA.
	ca    *x509.Certificate
	key   *ecdsa.PrivateKey
	names []string
	ips   []net.IP

	mu     sync.Mutex
	period int64
	leaf   *tls.Certificate // of period; nil before the first handshake
}

// NewBrowserCertificates returns the certificates for the browser pair of the
// key material. now is the clock of the periods; nil means time.Now.
func NewBrowserCertificates(cfg *config.Config, pair tls.Certificate, now func() time.Time) (*BrowserCertificates, error) {
	if now == nil {
		now = time.Now
	}
	b := &BrowserCertificates{pair: pair, now: now}
	if !IsHomeCA(pair.Leaf) {
		return b, nil
	}
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, &Error{Key: "keys.browser_key_file", File: cfg.Keys.BrowserKeyFile, Msg: "the key of the home certificate authority is not an ECDSA key"}
	}
	b.ca, b.key = pair.Leaf, key
	for _, host := range []string{originHost(cfg), cfg.Audio.MediaHost, "motif.local", "localhost", "127.0.0.1", "::1"} {
		b.addHost(host)
	}
	// A fault in the derivation stops the start, not the first handshake.
	if _, err := b.Current(); err != nil {
		return nil, err
	}
	return b, nil
}

// addHost adds a name or address that the CA permits, once.
func (b *BrowserCertificates) addHost(host string) {
	if !permits(b.ca, host) {
		return
	}
	if ip := hostIP(host); ip != nil {
		if !slices.ContainsFunc(b.ips, ip.Equal) {
			b.ips = append(b.ips, ip)
		}
		return
	}
	if name := normalName(host); !slices.Contains(b.names, name) {
		b.names = append(b.names, name)
	}
}

// CA is the home CA that devices install, or nil when the pair is from
// elsewhere.
func (b *BrowserCertificates) CA() *x509.Certificate { return b.ca }

// Current returns the certificate that the listener presents now.
func (b *BrowserCertificates) Current() (*tls.Certificate, error) {
	if b.ca == nil {
		return &b.pair, nil
	}
	start := b.ca.NotBefore.Add(backdate)
	// A clock before the creation of the CA counts as the first period.
	period := max(0, int64(b.now().Sub(start)/leafPeriod))
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.leaf == nil || b.period != period {
		leaf, err := b.derive(period, start.Add(time.Duration(period)*leafPeriod))
		if err != nil {
			return nil, fmt.Errorf("server certificate: %w", err)
		}
		b.leaf, b.period = leaf, period
	}
	return b.leaf, nil
}

// GetCertificate is the hook of tls.Config: it picks the certificate at each
// handshake, so the renewal needs neither a job nor a restart.
func (b *BrowserCertificates) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return b.Current()
}

// derive makes the certificate of a period. Everything in it, the key and the
// signature included, follows from the CA, the period and the names, so a
// restart presents the same bytes and people who clicked through the warning
// are not asked again.
func (b *BrowserCertificates) derive(period int64, start time.Time) (*tls.Certificate, error) {
	key, err := deriveKey(b.key, period)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		// The names are in the extension; a common name may not be as long as one.
		Subject:               pkix.Name{CommonName: strings.TrimSpace(homeCAName), Organization: []string{organization}},
		NotBefore:             start.Add(-leafBefore),
		NotAfter:              start.Add(leafPeriod + leafAfter),
		DNSNames:              b.names,
		IPAddresses:           b.ips,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if tmpl.SerialNumber, err = leafSerial(b.ca, tmpl, &key.PublicKey); err != nil {
		return nil, err
	}
	// Without a source of randomness the ECDSA signature is the deterministic
	// one of RFC 6979 (crypto/ecdsa, PrivateKey.Sign).
	der, err := x509.CreateCertificate(nil, tmpl, b.ca, &key.PublicKey, b.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der, b.ca.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

// deriveKey derives the P-256 key of a period from the CA's private key with
// HKDF. A candidate outside the curve's order, about one in 2^32, is skipped.
func deriveKey(ca *ecdsa.PrivateKey, period int64) (*ecdsa.PrivateKey, error) {
	secret, err := ca.Bytes()
	if err != nil {
		return nil, err
	}
	for try := range 8 {
		info := "motif server certificate key v1/" + strconv.FormatInt(period, 10) + "/" + strconv.Itoa(try)
		raw, err := hkdf.Key(sha256.New, secret, nil, info, 32)
		if err != nil {
			return nil, err
		}
		if key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err == nil {
			return key, nil
		}
	}
	return nil, errors.New("no key could be derived from the certificate authority")
}

// leafSerial is a hash over all that tells two certificates of one CA apart,
// so no two of them share a serial number: 127 bits, positive.
func leafSerial(ca, tmpl *x509.Certificate, pub *ecdsa.PublicKey) (*big.Int, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	part := func(data []byte) {
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data)))) // #nosec G115 -- names and certificates are far below 4 GiB.
		h.Write(data)
	}
	part(ca.Raw)
	part(spki)
	part([]byte(tmpl.NotBefore.UTC().Format(time.RFC3339)))
	for _, name := range tmpl.DNSNames {
		part([]byte(name))
	}
	for _, ip := range tmpl.IPAddresses {
		part(ip)
	}
	sum := h.Sum(nil)[:16]
	sum[0] = sum[0]&0x7f | 0x40 // positive, never zero
	return new(big.Int).SetBytes(sum), nil
}

// OriginOutsideHome returns the host of public_origin when the home CA may not
// vouch for it, so its browser warning stays; else "".
func (b *BrowserCertificates) OriginOutsideHome(cfg *config.Config) string {
	if host := originHost(cfg); b.ca != nil && !permits(b.ca, host) {
		return host
	}
	return ""
}

func originHost(cfg *config.Config) string {
	u, err := url.Parse(cfg.PublicOrigin)
	if err != nil {
		return "" // config.Load refuses such an origin
	}
	return u.Hostname()
}

// permits reports whether the name constraints of ca allow host, a DNS name or
// an address.
func permits(ca *x509.Certificate, host string) bool {
	if ip := hostIP(host); ip != nil {
		return slices.ContainsFunc(ca.PermittedIPRanges, func(n *net.IPNet) bool { return n.Contains(ip) })
	}
	name := normalName(host)
	return len(name) <= 253 && hostName.MatchString(name) &&
		slices.ContainsFunc(ca.PermittedDNSDomains, func(d string) bool { return name == d || strings.HasSuffix(name, "."+d) })
}

// hostIP parses an address, without the zone that a link-local one may have.
func hostIP(host string) net.IP {
	host, _, _ = strings.Cut(host, "%")
	ip := net.ParseIP(host)
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

func normalName(host string) string { return strings.TrimSuffix(strings.ToLower(host), ".") }

// Presents reports whether leaf is what a server with the browser certificate
// cert presents: cert itself, or a certificate that the home CA cert signed.
// It is the pin of clients that know only the certificate file (health check,
// announcer, test tools) and reads no clock, because a wrong one must not make
// a running server look dead (D-078).
func Presents(cert, leaf *x509.Certificate) bool {
	if cert == nil || leaf == nil {
		return false
	}
	return bytes.Equal(cert.Raw, leaf.Raw) || (IsHomeCA(cert) && leaf.CheckSignatureFrom(cert) == nil)
}

// LoadBrowser reads the browser pair that the configuration names.
func LoadBrowser(cfg *config.Config) (tls.Certificate, error) {
	return loadPair("keys.browser_cert_file", cfg.Keys.BrowserCertFile, "keys.browser_key_file", cfg.Keys.BrowserKeyFile)
}
