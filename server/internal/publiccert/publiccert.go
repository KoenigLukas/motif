// Package publiccert gets and renews the certificate of the server's public
// name, which every device trusts without a setup (ADR 0191): from Let's
// Encrypt, with the DNS challenge through a free name of DuckDNS. Nothing
// reaches the server from the internet for it.
package publiccert

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

// The pace of the work. Let's Encrypt allows five failed attempts per name and
// hour and five certificates per name and week.
const (
	checkEvery   = 24 * time.Hour // the address at DuckDNS and the age of the certificate
	firstRetry   = 15 * time.Minute
	longestRetry = 6 * time.Hour
	attemptLimit = 10 * time.Minute
)

// Options configure a Manager.
type Options struct {
	// Host is the name of the certificate, in lower case: the DuckDNS name or
	// the person's own domain.
	Host string
	// DuckDNSName is the name at DuckDNS without .duckdns.org. An own domain
	// refers to it with a CNAME record at _acme-challenge.<Host>.
	DuckDNSName string
	// Token returns the DuckDNS token.
	Token func() (string, error)
	// Address is the IPv4 address in the home that the DuckDNS name leads to;
	// "" leaves the one at DuckDNS as it is.
	Address string
	// Directory keeps the account, the certificate and its key.
	Directory string
	Logger    *slog.Logger

	// The rest is for tests; the zero values are the real world.

	ACMEURL    string
	DuckDNSURL string
	HTTPClient *http.Client
	LookupTXT  func(ctx context.Context, name string) ([]string, error)
	Clock      clock.Clock
}

// Manager holds the certificate of the public name and keeps it valid. A nil
// Manager stands for a server without such a name.
type Manager struct {
	opts    Options
	dns     *duckDNS
	current atomic.Pointer[tls.Certificate]

	// Of Run only.
	addressSet time.Time
	retry      time.Duration
}

// New returns a Manager with the certificate that is stored, if any. It asks
// nobody on the internet; Run does.
func New(opts Options) *Manager {
	if opts.DuckDNSURL == "" {
		opts.DuckDNSURL = duckDNSURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if opts.LookupTXT == nil {
		opts.LookupTXT = net.DefaultResolver.LookupTXT
	}
	if opts.Clock == nil {
		opts.Clock = clock.Real{}
	}
	m := &Manager{
		opts:  opts,
		dns:   &duckDNS{url: opts.DuckDNSURL, name: opts.DuckDNSName, token: opts.Token, client: opts.HTTPClient},
		retry: firstRetry,
	}
	pair, err := storedFor(opts.Directory, opts.Host)
	if err != nil {
		opts.Logger.Warn("stored public certificate not read, getting a new one", slog.String("error", err.Error()))
	}
	if pair != nil {
		m.current.Store(pair)
	}
	// What an earlier run met says nothing about now.
	_ = os.Remove(filepath.Join(opts.Directory, resultFile))
	return m
}

// Host is the public name, or "".
func (m *Manager) Host() string {
	if m == nil {
		return ""
	}
	return m.opts.Host
}

// Certificate returns the certificate for a TLS handshake that asks for
// serverName, or nil when it is not the public name or has none yet. One that
// has expired is returned too: no other certificate of the server names it.
func (m *Manager) Certificate(serverName string) *tls.Certificate {
	if m == nil || !strings.EqualFold(strings.TrimSuffix(serverName, "."), m.opts.Host) {
		return nil
	}
	return m.current.Load()
}

// Run keeps the address at DuckDNS and the certificate up to date until ctx
// ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		if m.opts.Clock.Sleep(ctx, m.step(ctx)) != nil {
			return
		}
	}
}

// step does what is due and returns the time until the next step.
func (m *Manager) step(ctx context.Context) time.Duration {
	err := m.update(ctx)
	if ctx.Err() != nil {
		return 0
	}
	if err == nil {
		m.retry = firstRetry
		m.note(resultOK)
		return m.untilNext()
	}
	wait := max(m.retry, retryAfter(err))
	m.retry = min(2*m.retry, longestRetry)
	attrs := []any{slog.String("name", m.opts.Host), slog.String("error", err.Error()), slog.Duration("next_try", wait)}
	if leaf := m.leaf(); leaf != nil {
		attrs = append(attrs, slog.Time("valid_until", leaf.NotAfter))
	}
	m.opts.Logger.Warn("public certificate not up to date", attrs...)
	m.note(strings.ReplaceAll(err.Error(), "\n", " "))
	return wait
}

// note stores the result of an attempt for Status.
func (m *Manager) note(result string) {
	if err := replace(filepath.Join(m.opts.Directory, resultFile), []byte(result+"\n")); err != nil {
		m.opts.Logger.Warn("result not stored", slog.String("error", err.Error()))
	}
}

func (m *Manager) update(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, attemptLimit)
	defer cancel()
	if err := os.MkdirAll(m.opts.Directory, 0o700); err != nil {
		return err
	}
	if now := m.opts.Clock.Now(); m.opts.Address != "" && (m.addressSet.IsZero() || now.Sub(m.addressSet) >= checkEvery) {
		if err := m.dns.setAddress(ctx, m.opts.Address); err != nil {
			return err
		}
		m.addressSet = now
	}
	if leaf := m.leaf(); leaf != nil && m.opts.Clock.Now().Before(renewAt(leaf)) {
		return nil
	}
	pair, err := m.obtain(ctx)
	if pair != nil {
		m.current.Store(pair) // even when it could not be stored
	}
	if err != nil {
		return err
	}
	m.opts.Logger.Info("public certificate received", slog.String("name", m.opts.Host), slog.Time("valid_until", pair.Leaf.NotAfter))
	return nil
}

func (m *Manager) leaf() *x509.Certificate {
	if pair := m.current.Load(); pair != nil {
		return pair.Leaf
	}
	return nil
}

// untilNext is the time to the renewal, a day at most, so that a clock that was
// wrong at the start does no lasting harm (D-078).
func (m *Manager) untilNext() time.Duration {
	wait := checkEvery
	if leaf := m.leaf(); leaf != nil {
		wait = min(wait, renewAt(leaf).Sub(m.opts.Clock.Now()))
	}
	return max(wait, time.Minute)
}

// renewAt is when a third of the lifetime is left. Let's Encrypt shortens the
// lifetime in steps, so it is taken from the certificate.
func renewAt(leaf *x509.Certificate) time.Time {
	return leaf.NotAfter.Add(-leaf.NotAfter.Sub(leaf.NotBefore) / 3)
}

// visible waits until the text of the challenge can be read in the DNS, as
// Let's Encrypt will do.
func (m *Manager) visible(ctx context.Context, text string) error {
	name := "_acme-challenge." + m.opts.Host
	for range int(visibleLimit / visiblePoll) {
		texts, err := m.opts.LookupTXT(ctx, name)
		for _, t := range texts {
			if t == text {
				// The name servers of DuckDNS may not all have it yet.
				return m.opts.Clock.Sleep(ctx, settle)
			}
		}
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err := m.opts.Clock.Sleep(ctx, visiblePoll); err != nil {
			return err
		}
	}
	if m.opts.Host != m.opts.DuckDNSName+duckDNSDomain {
		return fmt.Errorf("the DNS record of %s is missing: it must be a CNAME to %s%s", name, m.opts.DuckDNSName, duckDNSDomain)
	}
	return errors.New("the text for Let's Encrypt did not appear in the DNS of DuckDNS")
}

// duckDNSDomain is what DuckDNS puts behind every name.
const duckDNSDomain = ".duckdns.org"

const (
	visiblePoll  = 5 * time.Second
	visibleLimit = 3 * time.Minute
	settle       = 20 * time.Second
)
