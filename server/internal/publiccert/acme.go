package publiccert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"golang.org/x/crypto/acme"
)

// obtain gets a certificate with the DNS challenge (RFC 8555) and stores it. The
// person accepted the terms of Let's Encrypt with the choice in install.sh.
func (m *Manager) obtain(ctx context.Context) (*tls.Certificate, error) {
	key, err := accountKey(m.opts.Directory)
	if err != nil {
		return nil, err
	}
	client := &acme.Client{
		Key:          key,
		DirectoryURL: m.opts.ACMEURL,
		HTTPClient:   m.opts.HTTPClient,
		RetryBackoff: retryRequest,
	}
	if _, err := client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, authorityError(err)
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(m.opts.Host))
	if err != nil {
		return nil, authorityError(err)
	}
	for _, u := range order.AuthzURLs {
		if err := m.prove(ctx, client, u); err != nil {
			return nil, err
		}
	}
	if order, err = client.WaitOrder(ctx, order.URI); err != nil {
		return nil, authorityError(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{m.opts.Host}}, leafKey)
	if err != nil {
		return nil, err
	}
	chain, _, err := client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return nil, authorityError(err)
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, authorityError(err)
	}
	if err := leaf.VerifyHostname(m.opts.Host); err != nil {
		return nil, authorityError(err)
	}
	pair := &tls.Certificate{Certificate: chain, PrivateKey: leafKey, Leaf: leaf}
	if err := store(m.opts.Directory, chain, leafKey); err != nil {
		return pair, fmt.Errorf("the certificate could not be stored: %w", err)
	}
	return pair, nil
}

// prove shows Let's Encrypt that the name is the person's: it reads a text that
// only the holder of the token can put there.
func (m *Manager) prove(ctx context.Context, client *acme.Client, authorization string) error {
	z, err := client.GetAuthorization(ctx, authorization)
	if err != nil {
		return authorityError(err)
	}
	if z.Status == acme.StatusValid { // from an attempt that failed later
		return nil
	}
	i := slices.IndexFunc(z.Challenges, func(c *acme.Challenge) bool { return c.Type == "dns-01" })
	if i < 0 {
		return errors.New("no DNS challenge is offered by Let's Encrypt for this name")
	}
	text, err := client.DNS01ChallengeRecord(z.Challenges[i].Token)
	if err != nil {
		return err
	}
	if err := m.dns.setText(ctx, text); err != nil {
		return err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = m.dns.clearText(cctx) // a leftover does no harm: the next text replaces it
	}()
	if err := m.visible(ctx, text); err != nil {
		return err
	}
	if _, err := client.Accept(ctx, z.Challenges[i]); err != nil {
		return authorityError(err)
	}
	if _, err := client.WaitAuthorization(ctx, z.URI); err != nil {
		return authorityError(err)
	}
	return nil
}

func authorityError(err error) error { return fmt.Errorf("asking Let's Encrypt: %w", err) }

// retryRequest repeats a request a few times, but never one that came too often:
// that is for step, which waits as long as the answer says.
func retryRequest(n int, _ *http.Request, resp *http.Response) time.Duration {
	if n > 4 || resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		return -1
	}
	return time.Duration(n) * time.Second
}

// retryAfter is how long Let's Encrypt asks to wait, or 0.
func retryAfter(err error) time.Duration {
	var ae *acme.Error
	if !errors.As(err, &ae) {
		return 0
	}
	wait, _ := acme.RateLimit(ae)
	return wait
}
