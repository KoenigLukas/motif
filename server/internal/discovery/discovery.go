// Package discovery announces the server on the local network with DNS-SD
// over multicast DNS: the Client API, so a new speaker node can find the
// server (FR-DISC-006, ADR 0022, ADR 0042), and the App API, so Home
// Assistant can (FR-DISC-008, ADR 0161).
//
// A failed announcement is never fatal: a host without multicast, or an
// interface that goes away, must still serve the web interface and the
// Client API. The announcer logs the error and the server runs on; the
// administrator can still enter the address on the node (FR-DISC-006).
package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/brutella/dnssd"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/logging"
)

// ServiceType is the DNS-SD service type of the Client API (ADR 0022).
const ServiceType = "_motif-client._tcp"

// Client API location and major version, as announced in the TXT record
// (contracts/openapi/client-api.yaml servers and info.version).
const (
	TXTPath = "/client/v1"
	TXTAPI  = "1"
)

// TXT is the TXT record of the announcement: path and API major version,
// nothing secret (no fingerprint, key or token).
func TXT() map[string]string {
	return map[string]string{"path": TXTPath, "api": TXTAPI}
}

// InstanceName returns the configured name, or "motif <host name>" when it
// is empty. A host name that cannot be read gives plain "motif".
func InstanceName(configured string, hostname func() (string, error)) string {
	if configured != "" {
		return configured
	}
	if hostname != nil {
		if h, err := hostname(); err == nil {
			if h = strings.TrimSpace(h); h != "" {
				name := "motif " + h
				if len(name) > config.MaxInstanceNameBytes {
					// Cut at a rune boundary: the label must stay valid UTF-8.
					cut := config.MaxInstanceNameBytes
					for cut > 0 && !utf8.RuneStart(name[cut]) {
						cut--
					}
					name = name[:cut]
				}
				return name
			}
		}
	}
	return "motif"
}

// Options configures an Announcer.
type Options struct {
	// InstanceName is the configured instance name; empty defaults from the
	// host name.
	InstanceName string
	// Port is the Client API port.
	Port int
	// Origin is the public origin of the App API, which is announced too
	// (FR-DISC-008); empty announces the Client API only.
	Origin string
	Logger *slog.Logger
	// Hostname reads the host name; os.Hostname when nil.
	Hostname func() (string, error)
	// Host is the name of the address record, without ".local"; empty is
	// the machine's host name.
	Host string
	// Link limits the announcement to one interface and one IPv4 address;
	// the zero value announces on every multicast interface.
	Link Link
	// ifaces limits the announcement without a Link to these interfaces;
	// tests only.
	ifaces []string
}

// Service builds the DNS-SD service of the Client API: on Options.Link with
// only its IPv4 address, else on all suitable interfaces with all of theirs.
func Service(o Options) (dnssd.Service, error) {
	return service(o, ServiceType, o.Port, TXT())
}

// service builds a DNS-SD service under the instance name, host and link of o.
func service(o Options, typ string, port int, txt map[string]string) (dnssd.Service, error) {
	h := o.Hostname
	if h == nil {
		h = os.Hostname
	}
	cfg := dnssd.Config{
		Name:   InstanceName(o.InstanceName, h),
		Type:   typ,
		Port:   port,
		Text:   txt,
		Host:   o.Host,
		Ifaces: o.ifaces,
	}
	if o.Link != (Link{}) {
		cfg.Ifaces = []string{o.Link.Interface}
		// Config.IPs is marked deprecated, but it is the only way to leave
		// out the interface's IPv6 addresses.
		cfg.IPs = []net.IP{o.Link.Addr.AsSlice()}
	}
	return dnssd.NewService(cfg)
}

// Announcer runs the mDNS responder while the server is ready.
type Announcer struct {
	opts Options

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns an Announcer; Start begins the announcement.
func New(o Options) *Announcer {
	o.Logger = logging.OrDiscard(o.Logger)
	return &Announcer{opts: o}
}

// Start announces the service in the background and returns at once. It
// returns an error only for invalid options; a responder that cannot run is
// logged by the background goroutine. Start twice is a no-op.
func (a *Announcer) Start(ctx context.Context) error {
	err := a.start(ctx)
	var noMulticast *multicastError
	if errors.As(err, &noMulticast) {
		a.opts.Logger.Warn("discovery disabled: "+noMulticast.op, slog.String("error", noMulticast.err.Error()))
		return nil
	}
	return err
}

// multicastError is a host without usable multicast.
type multicastError struct {
	op  string
	err error
}

func (e *multicastError) Error() string { return e.op + ": " + e.err.Error() }
func (e *multicastError) Unwrap() error { return e.err }

// start is Start, but returns a host without multicast as a multicastError.
func (a *Announcer) start(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done != nil {
		return nil
	}
	srv, err := Service(a.opts)
	if err != nil {
		return fmt.Errorf("discovery service: %w", err)
	}
	var app *dnssd.Service
	if a.opts.Origin != "" {
		// A fault of the App API service never stops the Client API one.
		if s, err := AppService(a.opts); err != nil {
			a.appNotAnnounced(err)
		} else {
			app = &s
		}
	}
	r, err := dnssd.NewResponder()
	if err != nil {
		// No usable multicast socket: serve without the announcement.
		return &multicastError{"cannot open multicast DNS", err}
	}
	if _, err := r.Add(srv); err != nil {
		return &multicastError{"cannot add service", err}
	}
	if app != nil {
		if _, err := r.Add(*app); err != nil {
			a.appNotAnnounced(err)
			app = nil
		}
	}
	rctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.done = make(chan struct{})
	done := a.done
	go func() {
		defer close(done)
		err := r.Respond(rctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			a.opts.Logger.Warn("discovery stopped", slog.String("error", err.Error()))
		}
	}()
	a.announcing(srv)
	if app != nil {
		a.announcing(*app)
	}
	return nil
}

func (a *Announcer) announcing(srv dnssd.Service) {
	attrs := []any{slog.String("service", srv.Type), slog.String("instance", srv.Name), slog.Int("port", srv.Port)}
	if l := a.opts.Link; l != (Link{}) {
		attrs = append(attrs, slog.String("host", srv.Host+".local"), slog.String("interface", l.Interface), slog.String("address", l.Addr.String()))
	}
	a.opts.Logger.Info("announcing", attrs...)
}

func (a *Announcer) appNotAnnounced(err error) {
	a.opts.Logger.Warn("App API not announced", slog.String("error", err.Error()))
}

// alive reports whether the responder runs: false before Start, after Stop
// and when the responder ended by itself.
func (a *Announcer) alive() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done == nil {
		return false
	}
	select {
	case <-a.done:
		return false
	default:
		return true
	}
}

// Stop withdraws the announcement: the responder sends goodbye packets
// (TTL 0) as it ends, and Stop returns once it has. Stop without Start, or
// twice, is a no-op.
func (a *Announcer) Stop() {
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	a.cancel, a.done = nil, nil
	a.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}
