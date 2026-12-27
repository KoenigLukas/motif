package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldPair gives an installation the browser certificate of a version before
// ADR 0149, as if that version had installed it.
func (m *machine) oldPair() {
	m.t.Helper()
	for _, f := range []string{"browser.crt", "browser.key"} {
		m.write(m.root+"/etc/motif/secrets/"+f, "old-"+f+"\n") // keeps owner and mode
	}
	m.installed()
	if got := m.browserPair(); got != "old-browser.crt\nold-browser.key\n" {
		m.t.Fatalf("a run that is no update changed the pair to %q", got)
	}
}

func (m *machine) browserPair() string {
	m.t.Helper()
	return read(m.t, m.root+"/etc/motif/secrets/browser.crt") + read(m.t, m.root+"/etc/motif/secrets/browser.key")
}

// secretFiles lists the folder of secrets with modes, owners and content.
func (m *machine) secretFiles() string {
	m.t.Helper()
	var b strings.Builder
	for _, line := range strings.Split(m.tree(), "\n") {
		if strings.HasPrefix(line, "/etc/motif/secrets") {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// noLeftovers requires that no other folder with secrets stayed behind.
func (m *machine) noLeftovers() {
	m.t.Helper()
	for _, name := range []string{".secrets.new", ".secrets.old", "previous"} {
		if exists(m.t, m.root+"/etc/motif/"+name) {
			m.t.Errorf("/etc/motif/%s was left behind", name)
		}
	}
}

const (
	warnsOnce   = "every device warns once more"
	authorityFP = "  12:34:56\n"
	browserFP   = "  AB:CD:EF\n"
)

// Verifies: FR-OPS-002, NFR-SEC-008 (an update replaces motif's old certificate once, after the backup;
// other secrets, owners and modes stay, and env names the new certificate, by which Compose recreates the containers)
func TestUpdateReplacesTheOldCertificateOnce(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.oldPair()
	before, env := m.secretFiles(), read(t, m.root+"/etc/motif/env")
	m.commit()
	out := m.installed("--yes")
	m.contains(out, warnsOnce, "http://192.168.1.20/trust\n", authorityFP)
	want := strings.ReplaceAll(before, "old-browser", "authority-browser")
	if got := m.secretFiles(); got != want {
		t.Errorf("secrets:\n%s\nwant:\n%s", got, want)
	}
	m.noLeftovers()
	sum := func(env string) string {
		_, rest, _ := strings.Cut(env, "MOTIF_CERTIFICATE_SUM='")
		sum, _, _ := strings.Cut(rest, "'")
		return sum
	}
	if now := sum(read(t, m.root+"/etc/motif/env")); now == sum(env) || len(now) != 64 {
		t.Errorf("the checksum of the certificate is %q, before %q", now, sum(env))
	}
	if saved := m.files(m.backups("update")[0])["secrets/browser.key"]; saved != "old-browser.key\n" {
		t.Errorf("the backup holds %q, want the old key", saved)
	}

	state := m.stateFiles()
	if out := m.installed(); m.stateFiles() != state || strings.Contains(out, warnsOnce) {
		t.Errorf("a second run changed the state or announced a new certificate:\n%s", out)
	}
	m.commit()
	if out := m.installed("--yes"); m.secretFiles() != want || strings.Contains(out, warnsOnce) {
		t.Errorf("the next update replaced the certificate again:\n%s", out)
	}
}

// Verifies: FR-OPS-002 (when the new certificate cannot be made, the installation stays as it was)
func TestFailedCertificateChangesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.oldPair()
	m.commit()
	before, starts := m.stateFiles(), strings.Count(m.log("docker.log"), " up ")
	m.set("init-fails", "")
	out, code := m.install("--yes")
	if code != 1 || !strings.Contains(out, "The installation was not changed") || m.stateFiles() != before {
		t.Errorf("exit %d, or the installation changed:\n%s\n%s", code, out, m.stateFiles())
	}
	if n := strings.Count(m.log("docker.log"), " up "); n != starts {
		t.Error("the services were started again")
	}
}

// Verifies: FR-OPS-002, FR-OPS-015 (an exchange of the secrets that was cut off after any of its steps:
// the next run repairs a power cut, and a lost connection goes back at once)
func TestInterruptedExchangeOfTheSecrets(t *testing.T) {
	t.Parallel()
	for name, step := range map[string]string{
		"the old folder is moved away":     "*/secrets\\ */.secrets.old",
		"the new folder is in its place":   "*/.secrets.new\\ */secrets",
		"the settings name the new folder": "*/etc/motif/env",
	} {
		for _, signal := range []string{"KILL", "HUP"} {
			t.Run(name+"/"+signal, func(t *testing.T) {
				m := newMachine(t)
				m.installed()
				m.oldPair()
				before, secrets := m.stateFiles(), m.secretFiles()
				m.commit()
				m.write(m.bin+"/mv", `#!/bin/sh
/bin/mv "$@" || exit 1
exec 9>&- # the lock of the run must end with the run, not with this stub
case "$*" in
`+step+`) [ ! -e "$STUB/cut" ] || { rm "$STUB/cut"; kill -`+signal+` "$PPID"; } ;;
esac
`)
				m.set("cut", "")
				out, code := m.install("--yes")
				if code == 0 || exists(t, m.st+"/cut") {
					t.Fatalf("exit %d: the run was not cut off\n%s", code, out)
				}
				if signal == "HUP" {
					m.contains(out, "The previous version is running again")
					if after := m.stateFiles(); after != before {
						t.Errorf("not taken back:\n%s\nbefore:\n%s", after, before)
					}
				}
				// The way back must still lead to the old pair.
				m.set("broken", m.commitImage())
				if out, code := m.install("--yes"); code != 1 || m.stateFiles() != before {
					t.Errorf("a failed update after the cut: exit %d\n%s\nstate:\n%s\nbefore:\n%s", code, out, m.stateFiles(), before)
				}
				m.set("broken", "no image")
				m.contains(m.installed("--yes"), warnsOnce)
				if got, want := m.secretFiles(), strings.ReplaceAll(secrets, "old-browser", "authority-browser"); got != want {
					t.Errorf("secrets:\n%s\nwant:\n%s", got, want)
				}
				m.noLeftovers()
			})
		}
	}
	t.Run("a restore was cut off", func(t *testing.T) {
		m := newMachine(t)
		m.installed()
		before := m.stateFiles()
		if err := os.Rename(m.root+"/etc/motif/secrets", m.root+"/etc/motif/secrets.replaced"); err != nil {
			t.Fatal(err)
		}
		m.set("enabled", "disabled")
		m.refused("systemctl enable docker") // a refused run repairs nothing yet
		m.set("enabled", "enabled")
		m.installed()
		if after := m.stateFiles(); after != before {
			t.Errorf("not repaired:\n%s\nbefore:\n%s", after, before)
		}
	})
}

// Verifies: FR-OPS-015 (an update that fails after the certificate was replaced brings the old pair back)
func TestFailedUpdateBringsTheOldCertificateBack(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.oldPair()
	before := m.stateFiles()
	m.commit()
	m.set("broken", m.commitImage())
	out, code := m.install("--yes")
	if code != 1 || !strings.Contains(out, "The previous version is running again") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	m.contains(out, "Replacing motif's certificate")
	if after := m.stateFiles(); after != before {
		t.Errorf("the state after going back:\n%s\nbefore:\n%s", after, before)
	}
	m.contains(m.log("docker.log"), "--force-recreate")
}

// Verifies: FR-OPS-003, NFR-SEC-008 (the hand-off names the setup page and the authority's fingerprint only
// where motif's authority may vouch for the address, else the fingerprint that the browser shows)
func TestCertificateHandOff(t *testing.T) {
	t.Parallel()
	const (
		setup = "Set up each phone and computer once: http://"
		stays = "Browsers keep warning about the certificate at this address"
		other = "If the browser warns about the certificate"
		moved = "did not make this certificate for its new address"
	)
	m := newMachine(t)
	for _, c := range []struct {
		address string
		home    bool
	}{
		{"motif.local", true}, {"localhost", true}, {"music.home.arpa", true}, {"nas.lan", true}, {"a.home", true}, {"a.internal", true}, {"192.168.1.20", true},
		{"music.example.org", false}, {"pi-lounge", false}, {"notlocal", false}, {"192.168.1.example", false},
	} {
		out := m.installed("--address", c.address)
		want, not := []string{setup + c.address + "/trust\n", authorityFP}, []string{stays, browserFP, other, moved, warnsOnce}
		if !c.home {
			want, not = []string{stays, browserFP}, []string{"/trust", authorityFP, other, moved, warnsOnce}
		}
		m.contains(out, want...)
		for _, n := range not {
			if strings.Contains(out, n) {
				t.Errorf("%s: %q is in:\n%s", c.address, n, out)
			}
		}
	}

	// A certificate from elsewhere has no setup page.
	for _, f := range []string{"browser.crt", "browser.key"} {
		m.write(filepath.Join(m.root, "etc/motif/secrets", f), "own-"+f)
	}
	m.commit()
	out := m.installed("--yes", "--address", "motif.local")
	m.contains(out, other, browserFP, moved)
	if strings.Contains(out, "/trust") || m.browserPair() != "own-browser.crtown-browser.key" {
		t.Errorf("a certificate from elsewhere was replaced or offered for setup:\n%s", out)
	}
}
