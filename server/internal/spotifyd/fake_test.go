package spotifyd

// The programs a receiver runs, played by this test binary: TestMain looks at
// the name it was started under. The fake Soloist is the one of
// deploy/fakesoloist/soloistfake.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"
)

func TestMain(m *testing.M) {
	root := filepath.Dir(os.Args[0])
	// syscall.Exit: with the race detector os.Exit takes a second longer.
	switch name := filepath.Base(os.Args[0]); name {
	case "soloist":
		record(root, name)
		syscall.Exit(fakeSoloist(root, os.Args[1:]))
	case "pipewire":
		record(root, name)
		syscall.Exit(fakePipeWire())
	case "wireplumber":
		record(root, name)
		syscall.Exit(fakeWirePlumber(root))
	case "service":
		syscall.Exit(serviceProcess(root))
	}
	os.Exit(m.Run())
}

// started is one line of the file "starts".
type started struct {
	Name string
	Args []string
	Env  []string
	PID  int
}

func record(root, name string) {
	b, err := json.Marshal(started{name, os.Args[1:], os.Environ(), os.Getpid()})
	if err != nil {
		panic(err)
	}
	f, err := os.OpenFile(filepath.Join(root, "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func untilTerminated() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
}

var confPipe = regexp.MustCompile(`pipe\.filename\s*=\s*"([^"]+)"`)

func fakePipeWire() int {
	conf, err := os.ReadFile(os.Args[2]) // -c <file>
	m := confPipe.FindSubmatch(conf)
	if err != nil || m == nil {
		fmt.Println("no configuration")
		return 1
	}
	if fi, err := os.Stat(string(m[1])); err != nil || fi.Mode().Type() != os.ModeNamedPipe {
		fmt.Println("no pipe")
		return 1
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pipewire-0"), nil, 0o600); err != nil {
		return 1
	}
	untilTerminated()
	return 0
}

func fakeWirePlumber(root string) int {
	if !slices.Equal(os.Args[1:], []string{"-p", "motif"}) || !exists(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pipewire-0")) {
		fmt.Println("Failed to connect to PipeWire")
		return 1
	}
	if exists(filepath.Join(root, "stubborn")) {
		signal.Ignore(syscall.SIGTERM)
		select {}
	}
	untilTerminated()
	return 0
}

// fakeOrder is a message of a test to the fake: what happens on the phone.
type fakeOrder = soloistfake.Order

func fakeSoloist(root string, args []string) int {
	built := time.Now()
	if exists(filepath.Join(root, "old-build")) {
		built = built.Add(-buildLife - time.Hour)
	}
	return soloistfake.Run(args, soloistfake.Config{
		Recording: filepath.Join(root, "soloist.json"), Built: built,
		Before: func(data string) int {
			if exists(filepath.Join(root, "expired")) {
				return 10
			}
			if exists(filepath.Join(root, "slow")) {
				time.Sleep(time.Second) // time to look at the files before ws.port is new
			}
			if exists(filepath.Join(root, "print-key")) {
				stored, _ := os.ReadFile(soloistfake.KeyFile(data))
				key, _ := base64.StdEncoding.DecodeString(string(stored))
				fmt.Printf("bad key %s\n", key)
				return 1
			}
			return -1
		},
	})
}
