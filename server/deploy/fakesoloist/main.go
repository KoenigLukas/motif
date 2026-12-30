//go:build linux

// Command fakesoloist stands in for Spotify Soloist and for the phones that use
// it, in the end-to-end tests and the integration stack (FEAT-066.11). It runs
// in the real image motif-spotify, mounted as /opt/soloist, and is in no image.
// It never contacts Spotify.
//
// Started by motif-spotify (-soloist /opt/soloist/soloist) it answers as Soloist
// does (soloistfake) and plays a tone into the receiver's PipeWire while it
// "plays".
//
// As the container's command it is the phones, and the pictures of Spotify:
//
//	soloist phone -listen :9092 -- motif-spotify -soloist /opt/soloist/soloist
//
// runs the command after `--` as its child, ends with it, and serves the control
// in phone.go. The control has no authentication: test networks only.
package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "phone" {
		code, err := phone(os.Args[2:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "fakesoloist: %v\n", err)
		}
		os.Exit(code)
	}
	p := &player{}
	code := soloistfake.Run(os.Args[1:], soloistfake.Config{
		Recording: filepath.Join(filepath.Dir(os.Args[0]), "soloist.json"),
		Built:     time.Now(),
		Control:   func(f *soloistfake.Fake) http.Handler { return newDevice(f, p) },
		Changed:   func(s soloistfake.State) { p.play(s.Playing()) },
	})
	p.close()
	syscall.Exit(code)
}
