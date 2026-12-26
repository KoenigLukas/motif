// Command licensefile checks that LICENSE holds the unmodified Apache-2.0
// text (NFR-SEC-006, D-076, ADR 0018). Line endings are normalized first, so
// a Windows checkout with CRLF passes too.
//
// Usage: go run ./tools/licensefile [path]   (default: LICENSE)
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// apache20SHA256 is the SHA-256 of the canonical Apache-2.0 text as published
// at https://www.apache.org/licenses/LICENSE-2.0.txt, with LF line endings.
const apache20SHA256 = "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30"

func main() {
	path := "LICENSE"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	os.Exit(run(path, os.Stdout, os.Stderr))
}

func run(path string, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(path)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "licensefile: %v\n", err)
		return 2
	}
	if got := digest(data); got != apache20SHA256 {
		_, _ = fmt.Fprintf(stderr, "licensefile: %s is not the unmodified Apache-2.0 text (sha256 %s)\n", path, got)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "licensefile: %s is Apache-2.0\n", path)
	return 0
}

func digest(data []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}
