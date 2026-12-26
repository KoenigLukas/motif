package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// healthcheckTimeout bounds one `healthcheck` request.
const healthcheckTimeout = 5 * time.Second

// readinessPath is getReadiness under the App API base path.
const readinessPath = "/api/v1/health/ready"

// runHealthcheck implements `motif-server healthcheck [--config <file>]`: it
// calls getReadiness on the server's own HTTPS listener and exits 0 only on
// 200. It exists because the server image has no shell and no curl, so the
// container health check (ADR 0009, FR-OPS-008) has nothing else to run. The
// server's own browser certificate, or one that its home CA signed, is the
// only one trusted (keys.Presents), so no CA store, host name or clock is
// involved.
//
// Every probe failure, including an unreadable configuration or certificate,
// exits 1 (ExitFailure): Docker reads exit 1 as "unhealthy" and reserves
// exit 2. Exit 2 (ExitUsage) is left for misuse of the flags, which a correct
// health check definition never causes.
func runHealthcheck(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server healthcheck", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	path := fs.String("config", config.DefaultPath, "configuration file")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server healthcheck [--config <file>]")
		return ExitUsage
	}
	cfg, err := config.Load(*path, env.Environ)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server healthcheck: %v\n", err)
		return ExitFailure
	}
	cert, err := keys.ReadCertificate("keys.browser_cert_file", cfg.Keys.BrowserCertFile)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server healthcheck: %v\n", err)
		return ExitFailure
	}
	if err := checkReady(ctx, cfg.Listen.HTTPS, cert); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "motif-server healthcheck: %v\n", err)
		return ExitFailure
	}
	_, _ = fmt.Fprintln(env.Stdout, "ready")
	return ExitOK
}

// checkReady requests the readiness URL of the listener at addr and accepts
// only a server that presents what pinned, the browser certificate file, stands
// for (keys.Presents).
func checkReady(ctx context.Context, addr string, pinned *x509.Certificate) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1" // the listener binds every interface; ask the local one
	}
	tr := &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			// Pinned to the certificate file instead of the system's roots.
			InsecureSkipVerify: true, // #nosec G402 -- replaced by the pin in VerifyConnection.
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || !keys.Presents(pinned, cs.PeerCertificates[0]) {
					return errors.New("the server presented a certificate other than the pinned browser certificate")
				}
				return nil
			},
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport:     tr,
		Timeout:       healthcheckTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(host, port)+readinessPath, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("getReadiness answered %d, want 200", resp.StatusCode)
	}
	return nil
}
