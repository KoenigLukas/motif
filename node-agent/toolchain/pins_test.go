package toolchain_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Verifies: CON-OPS-005 (the Go toolchain container runs the Go version of go.mod, pinned by digest,
// ADR 0027, ADR 0036)
func TestToolchainImageMatchesGoMod(t *testing.T) {
	mod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^toolchain go([0-9]+\.[0-9]+\.[0-9]+)\s*$`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no toolchain go<version> line")
	}
	goVersion := string(m[1])

	data, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, "FROM ") {
			from = append(from, strings.TrimRight(l, "\r"))
		}
	}
	golang := regexp.MustCompile(`^FROM golang:` + regexp.QuoteMeta(goVersion) + `-bookworm@sha256:[0-9a-f]{64}$`)
	if len(from) != 1 || !golang.MatchString(from[0]) {
		t.Errorf("Dockerfile FROM lines %q, want exactly one matching %s: bump go.mod's toolchain line and the golang image together",
			from, golang)
	}
}
