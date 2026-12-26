// Command noderelay is a tiny TCP forwarder for the lab (FEAT-031): it listens
// on one address and forwards each connection to one target, so the staging
// server running in Docker Desktop can reach a real node on the LAN.
//
// The payload is opaque: TLS passes through and the server's key pin still
// decides whether the node is trusted. The server keeps taking a node's address
// from the TCP peer, so nothing in the server changes.
//
// Lab only: never shipped in a release and never run in production. It has no
// authentication and forwards to whatever -target names.
//
//	noderelay -listen <ip:port> -target <host:port> [-dial-timeout 5s]
//
// One log line per connection: peer, result and bytes in each direction.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

type config struct {
	listen      string
	target      string
	dialTimeout time.Duration
}

func parseFlags(args []string, errOut io.Writer) (config, error) {
	var c config
	fs := flag.NewFlagSet("noderelay", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.StringVar(&c.listen, "listen", "", "address to listen on, <ip:port>")
	fs.StringVar(&c.target, "target", "", "address to forward to, <host:port>")
	fs.DurationVar(&c.dialTimeout, "dial-timeout", 5*time.Second, "timeout for dialing the target")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for name, v := range map[string]string{"listen": c.listen, "target": c.target} {
		if _, _, err := net.SplitHostPort(v); err != nil {
			return c, fmt.Errorf("-%s %q: want host:port", name, v)
		}
	}
	if c.dialTimeout <= 0 {
		return c, errors.New("-dial-timeout must be positive")
	}
	return c, nil
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "noderelay: %v\n", err)
		}
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	ln, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "noderelay: %v\n", err)
		os.Exit(1)
	}
	log.Info("relay started", "listen", ln.Addr().String(), "target", cfg.target)
	serve(ctx, ln, cfg, log)
	log.Info("relay stopped")
}

// serve accepts connections until ctx ends, then closes the listener and
// open connections and waits for their handlers.
func serve(ctx context.Context, ln net.Listener, cfg config, log *slog.Logger) {
	var (
		mu    sync.Mutex
		conns = map[net.Conn]struct{}{}
		wg    sync.WaitGroup
	)
	// finished releases the watcher when serve returns without ctx ending.
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
		case <-finished:
			return
		}
		_ = ln.Close()
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	}()
	var delay time.Duration
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			if !retryable(err) {
				log.Error("accept failed", "error", err)
				break
			}
			// A temporary failure (out of descriptors, an aborted
			// connection): wait and accept again, as net/http does.
			if delay == 0 {
				delay = 5 * time.Millisecond
			} else if delay *= 2; delay > time.Second {
				delay = time.Second
			}
			log.Warn("accept failed, retrying", "error", err, "delay", delay)
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
			}
			break
		}
		delay = 0
		mu.Lock()
		conns[c] = struct{}{}
		if ctx.Err() != nil { // the watcher may have swept already
			_ = c.Close()
		}
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				delete(conns, c)
				mu.Unlock()
			}()
			relay(ctx, c, cfg, log)
		}()
	}
	wg.Wait()
}

// retryable reports whether an Accept error is temporary: a timeout, or the
// descriptor limit or an aborted connection.
func retryable(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED)
}

// relay forwards one connection and logs one line about it.
func relay(ctx context.Context, client net.Conn, cfg config, log *slog.Logger) {
	defer client.Close()
	peer := client.RemoteAddr().String()
	d := net.Dialer{Timeout: cfg.dialTimeout}
	target, err := d.DialContext(ctx, "tcp", cfg.target)
	if err != nil {
		log.Warn("connection", "peer", peer, "result", "dial failed", "error", err)
		return
	}
	defer target.Close()

	var up, down int64
	var upErr, downErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); up, upErr = pipe(target, client) }()
	go func() { defer wg.Done(); down, downErr = pipe(client, target) }()
	wg.Wait()

	result := "ok"
	if err := errors.Join(upErr, downErr); err != nil && ctx.Err() == nil {
		result = "error: " + err.Error()
	}
	log.Info("connection", "peer", peer, "result", result, "bytes_to_target", up, "bytes_to_client", down)
}

// pipe copies src to dst, then half-closes dst's write side.
func pipe(dst, src net.Conn) (int64, error) {
	n, err := io.Copy(dst, src)
	if err != nil {
		// A failed direction ends the connection: unblock the other one.
		_ = dst.Close()
		_ = src.Close()
	}
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	return n, err
}
