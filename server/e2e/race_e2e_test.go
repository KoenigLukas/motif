//go:build e2e

package e2e

import (
	"cmp"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// imageTag is the tag of the images under test, set by `task test:e2e`: "local", or "race" for
// the images whose programs run with the race detector (RACE=1, FEAT-139).
func imageTag() string { return cmp.Or(os.Getenv("MOTIF_E2E_IMAGE_TAG"), "local") }

// The race detector writes each report to standard error between two such lines.
const (
	raceMark = "WARNING: DATA RACE"
	raceRule = "=================="
)

// raceReports returns the race detector's reports in a program's output.
func raceReports(log string) []string {
	var found []string
	for part := range strings.SplitSeq(log, raceRule) {
		if strings.Contains(part, raceMark) {
			found = append(found, strings.TrimSpace(part))
		}
	}
	return found
}

// failOnRaces fails the test for each data race a container of the race images reported. Call it
// before the container is removed. The other images report none, so it does nothing for them.
func failOnRaces(t *testing.T, service, container string) {
	t.Helper()
	if imageTag() != "race" {
		return
	}
	out, err := exec.Command("docker", "logs", container).CombinedOutput() // #nosec G204 -- a container of this test.
	if err != nil {
		t.Errorf("read the log of %s for race reports: %v\n%s", service, err, out)
		return
	}
	for _, report := range raceReports(string(out)) {
		t.Errorf("data race in %s:\n%s", service, report)
	}
}

// failOnRaces checks every container of the stack, also the stopped ones.
func (s *stack) failOnRaces() {
	s.t.Helper()
	if imageTag() != "race" {
		return
	}
	out, err := s.compose(append(s.profileArgs(), "ps", "--all", "--format", "{{.Service}} {{.ID}}")...)
	if err != nil {
		s.t.Errorf("list the containers of %s for race reports: %v\n%s", s.project, err, out)
		return
	}
	for line := range strings.Lines(out) {
		if service, id, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			failOnRaces(s.t, service, id)
		}
	}
}
