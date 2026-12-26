package contracttest

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Verifies: CON-SYS-001: the request check bites. A node request that
// drifts from client-api.yaml (a wrong field type, an unknown member, a
// missing body, a missing credential or client certificate, a query value
// outside its enum, an undeclared content type, an unknown route or a path
// outside the base path) fails with the operation named; a conforming
// request passes and keeps its body, which a stream gets unread.
func TestCheckRequestRejectsDrift(t *testing.T) {
	const (
		sess   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0001"
		bearer = "Bearer AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde"
		query  = "?sessionId=" + sess + "&runtimeId=" + sess + "&format=s16le&channels=2&rate="
	)
	cases := []struct {
		name, base, path, contentType, auth, body string
		noCert                                    bool
		wantErr                                   string // "" for a conforming request
	}{
		{name: "conforming registration", path: "/registrations", contentType: "application/json", body: `{"nodeApiPort":7443}`},
		{name: "conforming heartbeat", path: "/heartbeats", contentType: "application/json", auth: bearer, body: `{}`},
		{name: "conforming capture stream", path: "/capture-audio" + query + "44100", contentType: "application/octet-stream", auth: bearer, body: "pcm"},
		{name: "wrong field type", path: "/registrations", contentType: "application/json", body: `{"nodeApiPort":"7443"}`, wantErr: "registerNode"},
		{name: "unknown member", path: "/registrations", contentType: "application/json", body: `{"nodeApiPort":7443,"x":1}`, wantErr: "registerNode"},
		{name: "missing body", path: "/registrations", contentType: "application/json", wantErr: "registerNode"},
		{name: "no client certificate", path: "/pairing-codes", noCert: true, wantErr: "requestPairingCode"},
		{name: "no credential", path: "/heartbeats", contentType: "application/json", body: `{}`, wantErr: "sendHeartbeat"},
		{name: "query value outside its enum", path: "/capture-audio" + query + "22050", contentType: "application/octet-stream", auth: bearer, wantErr: "uploadCaptureAudio"},
		{name: "undeclared content type of a stream", path: "/capture-audio" + query + "44100", contentType: "audio/L16", auth: bearer, wantErr: "uploadCaptureAudio"},
		{name: "unknown route", path: "/nowhere", wantErr: "no operation"},
		{name: "outside the base path", base: "/", path: "registrations", contentType: "application/json", body: `{"nodeApiPort":7443}`, wantErr: "outside the base path /client/v1"},
	}
	c := LoadContract(t, "client-api.yaml")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := c.BasePath
			if tc.base != "" {
				base = tc.base
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://server"+base+tc.path, strings.NewReader(tc.body))
			if tc.body == "" {
				r.Body = http.NoBody
			}
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}
			if tc.auth != "" {
				r.Header.Set("Authorization", tc.auth)
			}
			if !tc.noCert {
				r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{}}}
			}
			err := c.CheckRequest(r)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if got, _ := io.ReadAll(r.Body); string(got) != tc.body {
					t.Fatalf("body after the check %q, want %q", got, tc.body)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one naming %q", err, tc.wantErr)
			}
		})
	}
}
