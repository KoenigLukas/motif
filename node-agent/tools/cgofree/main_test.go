package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// build compiles a tiny program with the given cgo setting.
func build(t *testing.T, cgo string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\nimport \"os/user\"\nfunc main() { _, _ = user.Current() }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "prog")
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED="+cgo, "GOFLAGS=")
	if b, err := cmd.CombinedOutput(); err != nil {
		if cgo == "1" {
			t.Skipf("cgo build not possible here: %v\n%s", err, b)
		}
		t.Fatalf("go build: %v\n%s", err, b)
	}
	return out
}

func TestStaticBinaryPasses(t *testing.T) {
	if code := run([]string{build(t, "0")}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
}

func TestCgoBinaryFails(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cgo build check needs Linux and a C toolchain; it runs in the toolchain container (task test)")
	}
	if code := run([]string{build(t, "1")}, io.Discard, io.Discard); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}
