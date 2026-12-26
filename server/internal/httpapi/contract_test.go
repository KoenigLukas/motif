package httpapi

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// Every request and answer of these clients is validated against the named
// contract through internal/contracttest (ADR 0019 layer 3, IR-SYS-001,
// IR-SEC-001). Security requirements are not checked there: the tests send
// missing and wrong credentials on purpose.

// tlsServer serves h over TLS on httptest and returns a client whose every
// request and response is validated against the named contract (none when
// contractName is empty).
func tlsServer(t *testing.T, h http.Handler, contractName string, tlsCfg *tls.Config) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	if tlsCfg != nil {
		srv.TLS = tlsCfg
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, newClient(t, srv, contractName)
}

// newClient returns a client of srv that trusts its certificate, presents
// certs as client certificates and validates against the named contract.
func newClient(t *testing.T, srv *httptest.Server, contractName string, certs ...tls.Certificate) *http.Client {
	t.Helper()
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.Certificates = certs
	var rt http.RoundTripper = tr
	if contractName != "" {
		rt = contracttest.Load(t, contractName).Transport(t, tr, contracttest.Both)
	}
	return &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
