// Command dnssdwatch prints the servers announced on the local network
// (FR-DISC-006), for the install test: one line "+ <instance> <port> <address>..."
// when one appears and one line "- <instance>" when it is withdrawn. It runs
// until it is stopped.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/brutella/dnssd"

	"github.com/KoenigLukas/motif/server/internal/discovery"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	err := dnssd.LookupType(ctx, discovery.ServiceType+".local.",
		func(e dnssd.BrowseEntry) { fmt.Println("+", e.Name, e.Port, e.IPs) },
		func(e dnssd.BrowseEntry) { fmt.Println("-", e.Name) })
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "dnssdwatch:", err)
		os.Exit(1)
	}
}
