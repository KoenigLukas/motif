//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"
)

// coverHost is where Spotify keeps covers, and the only host motif-spotify
// fetches them from. In the container the name leads to this program.
const coverHost = "i.scdn.co"

// phone runs the service with the fake as its Soloist and serves the control:
//
//	GET  /devices                        what a Spotify app would offer
//	GET  /devices/{name}/state           one of them
//	POST /devices/{name}/connect         {"account":"A"|"B"}: choose it, paused at the account's song
//	POST /devices/{name}/play | pause | disconnect | crash
//	POST /devices/{name}/volume          {"volume":0-100}: the slider
//	POST /devices/{name}/song            {"title","artist","album","toneHz","noCover"}: the next song
//
// {name} is the speaker's or room's name, percent-encoded. A call answers with
// the state (soloistfake.State), 404 without such a device and 400 with an
// "error" for a wrong call. A receiver that is just starting is not there yet.
func phone(args []string) (int, error) {
	fl := flag.NewFlagSet("phone", flag.ExitOnError)
	listen := fl.String("listen", ":9092", "address of the control")
	data := fl.String("data", "/var/lib/motif-spotify", "data folder of motif-spotify")
	_ = fl.Parse(args)
	if fl.NArg() == 0 {
		return 2, errors.New("name the command to run after --")
	}
	authority, err := serveCovers()
	if err != nil {
		return 1, fmt.Errorf("serve the covers: %w", err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return 1, err
	}
	go serveOn(ln, devices(*data))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	cmd := exec.CommandContext(ctx, fl.Arg(0), fl.Args()[1:]...) // #nosec G204 -- the command of the Compose file.
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+authority)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	err = cmd.Run()
	if cmd.ProcessState == nil {
		return 1, err
	}
	return max(cmd.ProcessState.ExitCode(), 0), nil
}

func serveOn(ln net.Listener, h http.Handler) {
	err := (&http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}).Serve(ln)
	fmt.Fprintf(os.Stderr, "fakesoloist: %v\n", err)
}

// offered is a running receiver and where its own control is.
type offered struct {
	soloistfake.State
	at string
}

func devices(data string) http.Handler {
	client := &http.Client{Timeout: 2 * time.Second}
	list := func(ctx context.Context) []offered {
		found := []offered{}
		ports, _ := filepath.Glob(filepath.Join(data, "receivers", "*", "data", "ws.port"))
		for _, file := range ports {
			port, err := os.ReadFile(file) // #nosec G304 -- found above.
			if err != nil {
				continue
			}
			d := offered{at: "127.0.0.1:" + string(port)}
			// One that starts or ends does not answer.
			if err := getState(ctx, client, "http://"+d.at+soloistfake.ControlPath+"state", &d.State); err == nil {
				found = append(found, d)
			}
		}
		return found
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) { answer(w, http.StatusOK, list(r.Context())) })
	mux.HandleFunc("/devices/{name}/{call}", func(w http.ResponseWriter, r *http.Request) {
		for _, d := range list(r.Context()) {
			if d.Name == r.PathValue("name") {
				(&httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
					p.Out.URL = &url.URL{Scheme: "http", Host: d.at, Path: soloistfake.ControlPath + r.PathValue("call")}
				}}).ServeHTTP(w, r)
				return
			}
		}
		answer(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("Spotify shows no device %q", r.PathValue("name"))})
	})
	return mux
}

func getState(ctx context.Context, client *http.Client, address string, v *soloistfake.State) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// serveCovers serves a picture of one colour for every address of coverHost and
// returns the file with the certificate that a client has to trust.
func serveCovers() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: coverHost}, DNSNames: []string{coverHost},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return "", err
	}
	file := filepath.Join(os.TempDir(), "fake-spotify-ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return "", err
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:443", &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	if err != nil {
		return "", err
	}
	go serveOn(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(r.URL.Path))
		sum := h.Sum(nil)
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{sum[0], sum[1], sum[2], 0xff}), image.Point{}, draw.Src)
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(b.Bytes())
	}))
	return file, nil
}
