package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Verifies: FR-OPS-003 (ADR 0191: a command on the server host says whether the public name has its certificate, and if
// not, why; with --wait it waits for the first attempt)
func TestPublicCertificateCommand(t *testing.T) {
	dir := t.TempDir()
	if code, _, errOut := runCLI(t, "public-certificate", "--config", writeConfig(t, dir, "")); code != ExitUsage || !strings.Contains(errOut, "no public name is set up") {
		t.Errorf("without a public name: exit %d, %s", code, errOut)
	}
	store := filepath.Join(dir, "certificate")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeConfig(t, dir, "public_certificate:\n  duckdns_name: my-motif\n  duckdns_token_file: token\n  directory: "+store+"\n")
	expect := func(want string, args ...string) {
		t.Helper()
		code, out, errOut := runCLI(t, append([]string{"public-certificate", "--config", path}, args...)...)
		if code != ExitFailure || out != want {
			t.Errorf("%v: exit %d, %q, %s, want %q", args, code, out, errOut, want)
		}
	}
	expect("certificate of my-motif.duckdns.org: none yet\nlast attempt: not finished\n")
	time.AfterFunc(100*time.Millisecond, func() {
		_ = os.WriteFile(filepath.Join(store, "result"), []byte("DuckDNS does not answer\n"), 0o600)
	})
	expect("certificate of my-motif.duckdns.org: none yet\nlast attempt: DuckDNS does not answer\n", "--wait", "1m")
}
