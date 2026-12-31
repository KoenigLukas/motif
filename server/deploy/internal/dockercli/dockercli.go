// Package dockercli runs docker commands for the stack tools (stackempty and
// stackseed).
package dockercli

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// The labels Compose puts on what it makes.
const (
	ProjectLabel = "com.docker.compose.project"
	ServiceLabel = "com.docker.compose.service"
)

// Run runs one docker command and returns its standard output; an error
// carries what it wrote to standard error.
func Run(args ...string) (string, error) {
	cmd := exec.Command("docker", args...) // #nosec G204 -- fixed program; names and IDs come from the tasks and from docker itself.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
