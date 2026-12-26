package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(t.Context(), args, Env{
		Stdout: &out, Stderr: &errOut,
		Hostname: func() (string, error) { return "motif-test", nil },
	})
	return code, out.String(), errOut.String()
}

// writeConfig writes a configuration whose key material lives in dir/keys.
func writeConfig(t *testing.T, dir, extra string) string {
	t.Helper()
	content := fmt.Sprintf(`public_origin: https://motif.local
keys:
  browser_cert_file: keys/%s
  browser_key_file: keys/%s
  control_cert_file: keys/%s
  control_key_file: keys/%s
  hmac_key_file: keys/%s
database:
  host: 127.0.0.1
  password_file: db-password
%s`, keys.BrowserCertFile, keys.BrowserKeyFile, keys.ControlCertFile, keys.ControlKeyFile, keys.HMACKeyFile, extra)
	path := filepath.Join(dir, "motif-server.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
