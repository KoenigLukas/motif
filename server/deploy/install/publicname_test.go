package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const ( // #nosec G101 -- the form of a DuckDNS token, of nobody.
	duckToken  = "01234567-89ab-cdef-0123-456789abcdef"
	otherToken = "fedcba98-7654-3210-fedc-ba9876543210"
)

// withCertificate lets the server's command find the certificate, and this
// machine the name.
func (m *machine) withCertificate(host string) {
	m.t.Helper()
	m.set("public-certificate", "certificate of "+host+": valid until 2027-03-29 11:00 UTC")
	m.set("hosts", "192.168.1.20    STREAM "+host)
}

func (m *machine) tokenFile(token string) string {
	m.t.Helper()
	path := filepath.Join(m.st, "token")
	m.write(path, token+"\n")
	return path
}

// Verifies: NFR-SEC-008, FR-OPS-002 (ADR 0191: a public name is added and kept by a later run, the home address stays,
// the token is a secret of the server and reaches no output, command line or readable file; --no-duckdns forgets all)
func TestPublicName(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.withCertificate("my-motif.duckdns.org")
	state := m.root + "/etc/motif/"
	secret := state + "secrets/duckdns-token"
	out := m.installed("--duckdns", "My-Motif.duckdns.org", "--duckdns-token-file", m.tokenFile(duckToken))
	m.contains(out, "Going on accepts its terms", "https://letsencrypt.org/repository/", "that it leads to 192.168.1.20",
		"Web address:   https://my-motif.duckdns.org\nNo device needs a setup there.",
		"Web address:   https://192.168.1.20\nEach of the two has its own sign-in.\n",
		"until it is set up: http://192.168.1.20/trust\n", "  12:34:56\n")
	if strings.Contains(out, "rebind") || strings.Contains(out, "Set up each phone") {
		t.Errorf("hints that do not fit:\n%s", out)
	}
	m.contains(read(t, state+"env"), "MOTIF_PUBLIC_ORIGIN='https://192.168.1.20'\n", "MOTIF_DUCKDNS_NAME='my-motif'\n", "MOTIF_OWN_DOMAIN=''\n")
	info, err := os.Stat(secret)
	if err != nil {
		t.Fatal(err)
	}
	if uid, gid := owner(info); info.Mode() != 0o400 || uid != 65532 || gid != 65532 || read(t, secret) != duckToken+"\n" {
		t.Errorf("token file: %s %d:%d", info.Mode(), uid, gid)
	}
	m.contains(m.log("docker.log"), "-f "+state+"compose/compose.duckdns.yaml")
	if strings.Contains(out+m.log("docker.log")+read(t, state+"env"), duckToken) {
		t.Error("the token reached the output, a command line or a file that everybody may read")
	}

	before := m.stateFiles()
	if out := m.installed(); strings.Contains(out, "accepts its terms") || !strings.Contains(out, "https://my-motif.duckdns.org") {
		t.Errorf("a later run:\n%s", out)
	}
	if after := m.stateFiles(); after != before {
		t.Errorf("the later run changed the state:\n%s\nbefore:\n%s", after, before)
	}
	m.installed("--duckdns", "my-motif", "--duckdns-token-file", m.tokenFile(otherToken))
	if after := m.stateFiles(); read(t, secret) != otherToken+"\n" || after == strings.ReplaceAll(before, duckToken, otherToken) {
		t.Error("another token does not make Compose recreate the server")
	}

	m.withCertificate("music.example.org")
	m.contains(m.installed("--own-domain", "music.example.org"), "Web address:   https://music.example.org\n")
	m.contains(read(t, state+"env"), "MOTIF_DUCKDNS_NAME='my-motif'\n", "MOTIF_OWN_DOMAIN='music.example.org'\n")

	out = m.installed("--no-duckdns")
	m.contains(m.log("docker.log"), "volume rm motif_public-certificate")
	if _, err := os.Stat(secret); err == nil || strings.Contains(out, "example.org") || !strings.Contains(out, "Set up each phone") {
		t.Errorf("after --no-duckdns the token is there: %v\n%s", err == nil, out)
	}
	m.contains(read(t, state+"env"), "MOTIF_DUCKDNS_NAME=''\n", "MOTIF_OWN_DOMAIN=''\n", "MOTIF_DUCKDNS_TOKEN_SUM=''\n")
}

// Verifies: NFR-SEC-008 (ADR 0191: a certificate that does not come does not fail the installation; the output says
// why, that the home address works, and what a router may have to do with it)
func TestPublicNameWithoutCertificateYet(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.set("public-certificate", "certificate of music.example.org: none yet\nlast attempt: DuckDNS does not answer")
	out := m.installed("--duckdns", "my-motif", "--own-domain", "Music.Example.org", "--duckdns-token-file", m.tokenFile(duckToken))
	m.contains(out, "Its certificate is not in order yet:\n  certificate of music.example.org: none yet\n  last attempt: DuckDNS does not answer\n",
		"The server tries again by itself.", "exec server /motif-server public-certificate\n",
		"DNS Rebind Protection.", "needs an A record from music.example.org to 192.168.1.20", "Web address:   https://192.168.1.20\n")
}

// Verifies: FR-OPS-001 (a public name that cannot work is refused before anything is changed)
func TestWrongPublicNameChangesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	token := m.tokenFile(duckToken)
	m.refused("need a name at DuckDNS too", "--own-domain", "music.example.org")
	m.refused("no terminal to ask on", "--duckdns", "my-motif")
	m.refused("must be the name that you chose", "--duckdns", "my.motif", "--duckdns-token-file", token)
	m.refused("must be the name that you chose", "--duckdns", "my&motif", "--duckdns-token-file", token)
	m.refused("--no-duckdns excludes", "--duckdns", "my-motif", "--no-duckdns")
	for _, name := range []string{"music", "music.local", "192.168.1.20", "other.duckdns.org", "a b.example.org"} {
		m.refused("--own-domain must be", "--duckdns", "my-motif", "--duckdns-token-file", token, "--own-domain", name)
	}
	m.refused("cannot be both", "--duckdns", "my-motif", "--duckdns-token-file", token, "--own-domain", "music.example.org", "--address", "music.example.org")
	m.refused("does not hold a DuckDNS token", "--duckdns", "my-motif", "--duckdns-token-file", m.tokenFile("secret"))
	m.refused("does not hold a DuckDNS token", "--duckdns", "my-motif", "--duckdns-token-file", m.st+"/none")
}

// Verifies: NFR-SEC-008 (ADR 0191: the token is asked for on the terminal, unseen, again after a mistake, and Enter
// keeps the present one)
func TestTokenIsAskedFor(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.withCertificate("my-motif.duckdns.org")
	ask := func(answers string) (string, int) {
		t.Helper()
		// script gives the installer a terminal.
		cmd := exec.Command("script", "--quiet", "--return", "--command", "dash '"+m.clone+"/server/install.sh' --duckdns my-motif", "/dev/null")
		cmd.Stdin = strings.NewReader(answers)
		return m.command(cmd)
	}
	secret := m.root + "/etc/motif/secrets/duckdns-token"
	if out, code := ask("wrong\n" + duckToken + "\n"); code != 0 || read(t, secret) != duckToken+"\n" || !strings.Contains(out, "That is no DuckDNS token") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code := ask("\n"); code != 0 || read(t, secret) != duckToken+"\n" || !strings.Contains(out, "Enter keeps the present one") {
		t.Errorf("Enter: exit %d\n%s", code, out)
	}
	if out, code := ask(otherToken + "\n"); code != 0 || read(t, secret) != otherToken+"\n" {
		t.Errorf("another token: exit %d\n%s", code, out)
	}
}
