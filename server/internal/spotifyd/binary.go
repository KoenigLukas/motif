package spotifyd

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// Build is one build of Soloist on this machine.
type Build struct {
	// Path is the program.
	Path    string
	Version string
	// ExpiresAt is when Soloist stops working, zero when unknown.
	ExpiresAt time.Time
}

func (b Build) equal(o Build) bool {
	return b.Path == o.Path && b.Version == o.Version && b.ExpiresAt.Equal(o.ExpiresAt)
}

// Binary says which Soloist the receivers run: a Downloader, or a FixedBinary
// for tests and development.
type Binary interface {
	// Current returns the state, the build, and a channel that is closed when
	// either is no longer the current one. A build is used only in
	// spotify.SoloistReady. When the build changes, the receivers that nobody
	// uses restart with it at once, so an implementation chooses the moment.
	Current() (spotify.SoloistState, Build, <-chan struct{})
}

type fixedBinary struct {
	state spotify.SoloistState
	build Build
}

func (f fixedBinary) Current() (spotify.SoloistState, Build, <-chan struct{}) {
	return f.state, f.build, nil // never changes
}

// FixedBinary is the Soloist at a path: SoloistNone without a path, and
// SoloistError when the program there does not say which version it is.
func FixedBinary(ctx context.Context, path string) Binary {
	if path == "" {
		return fixedBinary{state: spotify.SoloistNone}
	}
	b, ok := readBuild(ctx, path)
	if !ok {
		return fixedBinary{state: spotify.SoloistError}
	}
	return fixedBinary{state: spotify.SoloistReady, build: b}
}

// buildLife is how long a build works after its build date.
const buildLife = 90 * 24 * time.Hour

// versionLine is what `soloist --version` prints (e2e/testdata/spotify): the
// version, then the build date as Unix time.
var versionLine = regexp.MustCompile(`^soloist (\d+(?:\.\d+)+) build (\d{10}) `)

// readBuild asks the program at path for its version. It passes on nothing of
// the service's environment.
func readBuild(ctx context.Context, path string) (Build, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out []byte
	var err error
	for {
		cmd := exec.CommandContext(ctx, path, "--version") // #nosec G204 G702 -- the Soloist this service was given.
		cmd.Env = baseEnv()
		cmd.WaitDelay = stopGrace
		// A process started while the file was being written holds it open for
		// a moment, until it runs its own program.
		if out, err = cmd.Output(); !errors.Is(err, syscall.ETXTBSY) || (clock.Real{}).Sleep(ctx, 50*time.Millisecond) != nil {
			break
		}
	}
	m := versionLine.FindSubmatch(out)
	if err != nil || m == nil {
		return Build{}, false
	}
	built, err := strconv.ParseInt(string(m[2]), 10, 64)
	if err != nil {
		return Build{}, false
	}
	return Build{Path: path, Version: string(m[1]), ExpiresAt: time.Unix(built, 0).Add(buildLife).UTC()}, true
}
