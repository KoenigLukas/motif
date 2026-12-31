package install

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const monitoringFile = "compose.monitoring.yaml"

// monitoringIs requires that the charts and logs are on, or that nothing of them
// is installed.
func (m *machine) monitoringIs(on bool) {
	m.t.Helper()
	state := m.root + "/etc/motif/"
	for _, f := range []string{monitoringFile, "scrape.yml", "vector.yaml"} {
		if got := exists(m.t, state+"compose/"+f); got != on {
			m.t.Errorf("%s installed: %v, want %v", f, got, on)
		}
	}
	if got := strings.Contains(read(m.t, state+"env"), "MOTIF_MONITORING='off'\n"); got == on {
		m.t.Errorf("env says that they are off: %v", got)
	}
	starts := regexp.MustCompile(`(?m)^.* up .*$`).FindAllString(m.log("docker.log"), -1)
	if got := strings.Contains(starts[len(starts)-1], monitoringFile); got != on {
		m.t.Errorf("the last start uses %s: %v, want %v", monitoringFile, got, on)
	}
}

// monitoringImages returns the images of the clone's file.
func (m *machine) monitoringImages() []string {
	m.t.Helper()
	var images []string
	for _, found := range regexp.MustCompile(`(?m)^ *image: (\S+@sha256:\S+)$`).FindAllStringSubmatch(read(m.t, m.clone+"/server/deploy/compose/"+monitoringFile), -1) {
		images = append(images, found[1])
	}
	if len(images) != 3 {
		m.t.Fatalf("images %q, want three", images)
	}
	return images
}

// Verifies: FR-OPS-002, CON-OPS-001 (charts and logs are there without an option and their images before
// the start; turned off they stay off, their data is deleted, and they can come back)
func TestMonitoringIsOnUnlessTurnedOff(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.monitoringIs(true)
	log := m.log("docker.log")
	for _, image := range m.monitoringImages() {
		if i := strings.Index(log, "pull "+image+"\n"); i < 0 || i > strings.Index(log, " up ") {
			t.Errorf("%s is not pulled before the start", image)
		}
	}
	if data := string(m.project(monitoringFile)); !strings.Contains(data, m.root+"/etc/motif/compose/vector.yaml") || !strings.Contains(data, `"MOTIF_MONITORING_LOGS_URL": "http://logs:9428"`) {
		t.Errorf("the project does not use the installed files:\n%s", data)
	}

	if m.contains(m.installed("--no-monitoring"), "Charts and logs: off"); strings.Contains(m.log("docker.log"), "volume rm motif_db-data") {
		t.Error("the database is deleted")
	}
	m.monitoringIs(false)
	m.contains(m.log("docker.log"), "volume rm motif_logs-data\n", "volume rm motif_monitoring-data\n")
	m.commit()
	m.installed("--yes")
	m.monitoringIs(false)
	m.installed("--monitoring")
	m.monitoringIs(true)
	m.refused("exclude each other", "--monitoring", "--no-monitoring")
}

// Verifies: FR-OPS-015, CON-OPS-001 (an update with other settings starts the services again and removes
// an image that nothing needs any more; one whose download fails changes nothing)
func TestUpdateOfTheMonitoring(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	sum := func() string {
		return regexp.MustCompile(`(?m)^MOTIF_MONITORING_SUM='([0-9a-f]{64})'$`).FindString(read(t, m.root+"/etc/motif/env"))
	}
	before, old := sum(), m.monitoringImages()
	if before == "" {
		t.Fatal("env has no checksum of the settings")
	}
	compose := m.clone + "/server/deploy/compose/" + monitoringFile
	m.write(compose, strings.Replace(read(t, compose), old[1], "example/logs:v2@sha256:"+strings.Repeat("a", 64), 1))
	m.write(m.clone+"/server/deploy/monitoring/vector.yaml", "# other settings\n")
	m.commit()
	files := m.stateFiles()
	m.set("pull-fails", "")
	if out, code := m.install("--yes"); code != 1 || !strings.Contains(out, "or add --no-monitoring") || m.stateFiles() != files {
		t.Errorf("failed download: exit %d\n%s", code, out)
	}
	if err := os.Remove(filepath.Join(m.st, "pull-fails")); err != nil {
		t.Fatal(err)
	}
	m.installed("--yes")
	if after := sum(); after == "" || after == before {
		t.Errorf("checksum %q, before %q", after, before)
	}
	log := m.log("docker.log")
	for _, image := range old {
		if removed := strings.Contains(log, "image rm "+image+"\n"); removed != (image == old[1]) {
			t.Errorf("%s removed: %v", image, removed)
		}
	}
	if now := m.monitoringImages(); slices.Equal(now, old) {
		t.Error("the test changed no image")
	}
}

// Verifies: FR-OPS-015 (restoring a backup starts the charts and logs with the other services)
func TestRestoreStartsTheMonitoringToo(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	if out, code := m.backup("create"); code != 0 {
		t.Fatalf("backup: exit %d\n%s", code, out)
	}
	if out, code := m.backup("restore", "--yes", m.backups("")[0]); code != 0 {
		t.Fatalf("restore: exit %d\n%s", code, out)
	}
	m.monitoringIs(true)
}
