package install

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	spotifyFile   = "compose.spotify.yaml"
	deleteSpotify = "sudo docker volume rm motif_spotify-data"
)

// spotifyIs requires that the experiment is on, or that an installation has no
// trace of it.
func (m *machine) spotifyIs(on bool) {
	m.t.Helper()
	state := m.root + "/etc/motif/"
	if got := exists(m.t, state+"compose/"+spotifyFile); got != on {
		m.t.Errorf("%s installed: %v, want %v", spotifyFile, got, on)
	}
	for _, f := range []string{"env", "release"} {
		if got := strings.Contains(strings.ToLower(read(m.t, state+f)), "spotify_image="); got != on {
			m.t.Errorf("%s names a Spotify image: %v, want %v", f, got, on)
		}
	}
	log := strings.TrimSpace(m.log("docker.log"))
	start := log[strings.LastIndex(log, " up "):]
	start = log[strings.LastIndex(log[:len(log)-len(start)], "\n")+1:]
	if got := strings.Contains(strings.SplitN(start, "\n", 2)[0], spotifyFile); got != on {
		m.t.Errorf("the last start uses %s: %v, want %v", spotifyFile, got, on)
	}
}

// Verifies: FR-AUDIO-004, FR-OPS-002 (without the option nothing of the experiment is installed; with it
// the service, its volumes and the server's setting are there, a rerun keeps it, and turning it off gives
// the project from before, byte for byte)
func TestSpotifyIsAnOption(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.spotifyIs(false)
	if strings.Contains(m.log("docker.log")+m.log("build.log"), "spotify") {
		t.Error("an installation without the option asks Docker about Spotify")
	}
	state, project := m.stateFiles(), m.project()

	m.contains(m.installed("--spotify"), "Spotify:  on", "UDP 5353 and the TCP ports")
	m.spotifyIs(true)
	if got := m.log("build.log"); got != "go tool task image:host image:audio\ngo tool task image:spotify\n" {
		t.Errorf("builds:\n%s", got)
	}
	m.installed()
	m.spotifyIs(true)
	if n := strings.Count(m.log("build.log"), "\n"); n != 2 {
		t.Errorf("%d builds after a rerun, want 2", n)
	}

	type volume struct{ Type, Source, Target string }
	type service struct {
		Image       string            `json:"image"`
		User        string            `json:"user"`
		NetworkMode string            `json:"network_mode"`
		PullPolicy  string            `json:"pull_policy"`
		Init        bool              `json:"init"`
		ReadOnly    bool              `json:"read_only"`
		CapDrop     []string          `json:"cap_drop"`
		SecurityOpt []string          `json:"security_opt"`
		Volumes     []volume          `json:"volumes"`
		Environment map[string]string `json:"environment"`
		DependsOn   map[string]any    `json:"depends_on"`
	}
	var c struct {
		Services map[string]service `json:"services"`
		Volumes  map[string]struct {
			DriverOpts map[string]string `json:"driver_opts"`
		} `json:"volumes"`
	}
	if err := json.Unmarshal(m.project(spotifyFile), &c); err != nil {
		t.Fatal(err)
	}
	run, data := volume{"volume", "spotify-run", "/run/motif-spotify"}, volume{"volume", "spotify-data", "/var/lib/motif-spotify"}
	want := service{
		Image: strings.Replace(m.commitImage(), "server", "spotify", 1), User: "65532:65532", NetworkMode: "host", PullPolicy: "never",
		Init: true, ReadOnly: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, Volumes: []volume{run, data},
	}
	if got := c.Services["spotify"]; !reflect.DeepEqual(got, want) {
		t.Errorf("service\n%+v, want\n%+v", got, want)
	}
	server := c.Services["server"]
	if server.Environment["MOTIF_SPOTIFY_SOCKET"] != "/run/motif-spotify/service.sock" || !slices.Contains(server.Volumes, run) {
		t.Errorf("the server does not reach the service: %+v", server)
	}
	for name, s := range c.Services {
		if name != "spotify" && slices.Contains(s.Volumes, data) {
			t.Errorf("%s sees the key's folder", name)
		}
		if _, ok := s.DependsOn["spotify"]; ok {
			t.Errorf("%s does not start without the experiment", name)
		}
	}
	if o := c.Volumes["spotify-run"].DriverOpts["o"]; !strings.Contains(o, "uid=65532,gid=65532,mode=0700") {
		t.Errorf("spotify-run is not private to the two services: %q", o)
	}

	m.installed("--no-spotify")
	m.spotifyIs(false)
	if after := m.stateFiles(); after != state {
		t.Errorf("turned off, the installation is\n%s\nbefore:\n%s", after, state)
	}
	if after := m.project(); !bytes.Equal(after, project) {
		t.Errorf("turned off, the project is\n%s\nbefore:\n%s", after, project)
	}
	m.refused("exclude each other", "--spotify", "--no-spotify")
}

// Verifies: FR-AUDIO-004, FR-OPS-015 (an update keeps the choice; one that fails brings back the choice and
// the image from before; a version without the experiment is refused until it is turned off)
func TestUpdateKeepsSpotify(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed("--spotify")
	m.commit()
	m.installed("--yes")
	m.spotifyIs(true)
	images, err := filepath.Glob(m.st + "/image-motif-spotify_installed-*")
	if err != nil || len(images) != 1 {
		t.Errorf("Spotify images after the update: %v (%v), want only the new one", images, err)
	}

	before := m.stateFiles()
	m.commit()
	m.set("broken", m.commitImage())
	if out, code := m.install("--yes", "--no-spotify"); code != 1 || m.stateFiles() != before {
		t.Errorf("failed update: exit %d, or other files\n%s", code, out)
	}
	m.spotifyIs(true)
	if !exists(t, m.st+"/spotify-data") {
		t.Error("the failed update deleted the key")
	}

	m.set("broken", "no image")
	m.git("rm", "--quiet", "server/deploy/compose/"+spotifyFile)
	m.commit()
	m.refused("has no Spotify experiment")
	m.installed("--yes", "--no-spotify")
	m.spotifyIs(false)

	// The option on an update that fails leaves nothing behind.
	m = newMachine(t)
	m.installed()
	before = m.stateFiles()
	m.commit()
	m.set("broken", m.commitImage())
	if out, code := m.install("--yes", "--spotify"); code != 1 || m.stateFiles() != before {
		t.Errorf("failed update to Spotify: exit %d, or other files\n%s", code, out)
	}
	m.spotifyIs(false)
	if exists(t, m.st+"/spotify-data") {
		t.Error("the failed update left its volume")
	}
}

// Verifies: FR-AUDIO-004, FR-OPS-005 (a published version downloads the Spotify image by digest only for an
// installation that has the experiment, keeps it without the option, and builds nothing)
func TestReleaseDownloadsTheSpotifyImage(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.release("1")
	m.set("no-buildx", "")
	m.installed()
	if strings.Contains(m.log("docker.log"), "spotify") {
		t.Error("an installation without the option asks Docker about Spotify")
	}
	at := len(m.log("docker.log"))
	m.contains(m.installed("--spotify"), "Downloading the images")
	log := m.log("docker.log")[at:]
	m.contains(log, "pull ghcr.io/x/motif-spotify@sha256:"+strings.Repeat("1", 64)+"\n")
	if strings.Contains(log, "pull ghcr.io/x/motif-server") {
		t.Error("turning Spotify on downloads the server again")
	}
	m.spotifyIs(true)
	if out := m.installed(); strings.Contains(out, "Downloading") {
		t.Errorf("the rerun downloaded:\n%s", out)
	}

	m.release("2")
	m.installed("--yes")
	m.spotifyIs(true)
	m.contains(read(t, m.root+"/etc/motif/release"), "spotify_image=sha256:"+strings.Repeat("2", 64)+"\n")
	if left, err := filepath.Glob(m.st + "/image-ghcr*"); err != nil || len(left) != 0 || m.log("build.log") != "" {
		t.Errorf("kept names %v (%v), builds %q", left, err, m.log("build.log"))
	}
	m.write(m.clone+"/server/deploy/install/release-images", strings.ReplaceAll(read(t, m.clone+"/server/deploy/install/release-images"), "spotify=", "other="))
	m.commit()
	m.refused("does not name its images by digest")
}

// Verifies: FR-AUDIO-004 (the key and the sign-ins are deleted only after a yes at a terminal)
func TestSpotifyKeyIsDeletedOnlyAfterAYes(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed("--spotify")
	const question = "Also delete the Spotify key"
	for _, c := range []struct {
		name string
		run  func() (string, int)
		asks bool
		kept bool
	}{
		{"no terminal", func() (string, int) { return m.install("--no-spotify") }, false, true},
		{"--yes", func() (string, int) { return m.terminal("y", "--no-spotify", "--yes") }, false, true},
		{"answer n", func() (string, int) { return m.terminal("n", "--no-spotify") }, true, true},
		{"answer y", func() (string, int) { return m.terminal("y", "--no-spotify") }, true, false},
		{"nothing left", func() (string, int) { return m.terminal("y", "--no-spotify") }, false, false},
	} {
		out, code := c.run()
		if code != 0 || strings.Contains(out, question) != c.asks || strings.Contains(out, deleteSpotify) != c.kept || exists(t, m.st+"/spotify-data") != c.kept {
			t.Errorf("%s: exit %d, want asked %v and kept %v\n%s", c.name, code, c.asks, c.kept, out)
		}
	}
	m.contains(m.log("docker.log"), "volume rm motif_spotify-run\n")
}

// Verifies: FR-AUDIO-004, FR-OPS-011 (a backup holds nothing of the service, and it can be restored on a
// machine without the experiment)
func TestBackupLeavesSpotifyOut(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed("--spotify")
	m.set("music", t.TempDir())
	file, code := m.backup("create", "--with-music")
	if file = strings.TrimSpace(file); code != 0 {
		t.Fatalf("backup: exit %d\n%s", code, file)
	}
	for name := range m.files(file) {
		if strings.Contains(name, "spotify") {
			t.Errorf("the backup holds %s", name)
		}
	}
	if strings.Contains(m.log("docker.log"), "inspect --format {{.Mountpoint}} motif_spotify") {
		t.Error("the backup looks into the service's volume")
	}
	if out, code := m.backup("restore", "--yes", file); code != 0 {
		t.Errorf("restore: exit %d\n%s", code, out)
	}
	m.spotifyIs(true)

	plain := newMachine(t)
	plain.set("music", t.TempDir())
	plain.installed()
	if out, code := plain.backup("restore", "--yes", file); code != 0 {
		t.Errorf("restore without the experiment: exit %d\n%s", code, out)
	}
	plain.spotifyIs(false)
}

// testBundle unpacks a test bundle beside the clone and makes it the place that
// install and terminal use. It returns the clone's folder.
func (m *machine) testBundle(digit string) string {
	m.t.Helper()
	clone := m.clone
	m.clone = filepath.Join(filepath.Dir(clone), "motif test "+digit)
	commit := strings.Repeat(digit, 40)
	if err := os.MkdirAll(m.clone+"/server/deploy/install/images", 0o755); err != nil { // #nosec G301 -- as unpacked.
		m.t.Fatal(err)
	}
	for _, d := range []string{"compose", "monitoring"} {
		if err := os.MkdirAll(m.clone+"/server/deploy/"+d, 0o755); err != nil { // #nosec G301 -- as unpacked.
			m.t.Fatal(err)
		}
	}
	for _, f := range []string{"install.sh", "backup.sh", "deploy/compose/compose.yaml", "deploy/compose/compose.install.yaml", "deploy/compose/" + spotifyFile, "deploy/compose/" + monitoringFile, "deploy/monitoring/scrape.yml", "deploy/monitoring/vector.yaml", "deploy/install/compose.music.yaml", "deploy/install/compose.duckdns.yaml", "deploy/install/db-owner.sql"} {
		m.write(m.clone+"/server/"+f, read(m.t, "../../"+f))
	}
	for _, name := range []string{"server", "audio", "spotify"} {
		m.write(m.clone+"/server/deploy/install/images/"+name+".tar", "motif-"+name+":bundle-"+commit[:12]+"\n")
	}
	m.write(m.clone+"/server/deploy/install/test-bundle", "version=0.3.1-spotify-test."+digit+"\ncommit="+commit+"\narch=arm64\n")
	sums := exec.Command("sh", "-c", `cd "$1" && find . -type f -exec sha256sum {} + >../sums && mv ../sums SHA256SUMS`, "sh", m.clone)
	if out, err := sums.CombinedOutput(); err != nil {
		m.t.Fatalf("%v\n%s", err, out)
	}
	return clone
}

// Verifies: FR-AUDIO-004, FR-OPS-011, FR-OPS-015 (a test bundle installs its own images over a release,
// saves the data first and says how to go back; the way back survives more test versions and later backups
// and ends with the files, images and data from before)
func TestTestBundleAndBack(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.release("1")
	m.installed("--address", "music.home.arpa")
	before, image := m.stateFiles(), m.serverImage()
	m.refused("no version from before a test", "--go-back")
	clone := m.testBundle("a")
	m.refused("always saves the data first", "--spotify", "--no-backup")
	m.set("machine", "x86_64")
	m.refused("test bundle is for arm64")
	m.set("machine", "aarch64")
	m.set("no-buildx", "")
	m.set("pull-fails", "")

	out := m.installed("--spotify", "--yes")
	m.contains(out, "0.3.1-spotify-test.a, which is not a release", "are saved first in", "Loading the images", "https://music.home.arpa",
		"  sudo '"+m.clone+"/server/install.sh' --go-back\n")
	m.spotifyIs(true)
	saved := m.backups("before-test")
	if len(saved) != 1 || !strings.Contains(out, "  "+saved[0]+"\n") {
		t.Fatalf("the output does not name the backup %v:\n%s", saved, out)
	}
	if left, err := filepath.Glob(m.st + "/image-*_bundle-*"); err != nil || len(left) != 0 || m.log("build.log") != "" {
		t.Errorf("kept names %v (%v), builds %q", left, err, m.log("build.log"))
	}
	if out := m.installed(); strings.Contains(out, "Loading the images") || !strings.Contains(out, "--go-back") {
		t.Errorf("a rerun:\n%s", out)
	}
	for _, digit := range []string{"b", "c", "d", "e"} { // more than the kept backups
		m.testBundle(digit)
		m.contains(m.installed("--yes"), saved[0])
	}
	m.spotifyIs(true)

	at := len(m.log("docker.log"))
	if out, code := m.terminal("n", "--go-back"); code != 2 || !strings.Contains(out, "Nothing was changed") {
		t.Errorf("answer n: exit %d\n%s", code, out)
	}
	out = m.installed("--go-back", "--yes")
	m.contains(out, saved[0], "The previous version is running again", deleteSpotify)
	if strings.Contains(out, "failed") {
		t.Errorf("a wanted way back sounds like a failure:\n%s", out)
	}
	m.contains(m.log("docker.log")[at:], "restored: schema 9")
	m.spotifyIs(false)
	if after := m.stateFiles(); after != before {
		t.Errorf("after going back\n%s\nbefore:\n%s", after, before)
	}
	left, err := filepath.Glob(m.st + "/image-motif-*_installed-*")
	if err != nil || len(left) != 2 || !strings.HasPrefix(m.log("server-state"), image) {
		t.Errorf("images %v (%v), running %s, want %s", left, err, m.log("server-state"), image)
	}
	m.clone = clone
	if out := m.installed(); strings.Contains(out, "This updates") {
		t.Errorf("the release is not the installed version again:\n%s", out)
	}

	// A test version that does not start leaves the release as it was.
	m.testBundle("f")
	m.set("broken", "motif-server:installed-ffffffffffff")
	if out, code := m.install("--yes", "--spotify"); code != 1 || m.stateFiles() != before {
		t.Errorf("broken test version: exit %d, or other files\n%s", code, out)
	}
	m.write(m.clone+"/server/deploy/install/images/audio.tar", "cut off")
	m.refused("is damaged")
}

// Verifies: FR-OPS-011, FR-OPS-015 (a test version that a power failure cut off, and whatever is installed
// after it, never replaces the way back to the version before it)
func TestCutOffTestVersionCanGoBack(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		oldRuns bool   // the failure came before the switch, and motif was used afterwards
		next    string // the bundle that is run then
		broken  bool
		more    bool   // and once more, without the fault
		data    string // what going back restores
	}{
		"at once":                       {data: "schema 9"},
		"after a rerun":                 {next: "a", data: "schema 9"},
		"after a rerun that fails":      {next: "a", broken: true, data: "schema 9"},
		"after two reruns, one failed":  {next: "a", broken: true, more: true, data: "schema 9"},
		"after the next test":           {next: "b", data: "schema 9"},
		"after a next test that fails":  {next: "b", broken: true, data: "schema 9"},
		"after two tests, one failed":   {next: "b", broken: true, more: true, data: "schema 9"},
		"with what was changed in time": {oldRuns: true, next: "a", data: "schema 10"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.release("1")
			m.installed()
			before, old, env := m.stateFiles(), m.serverImage(), read(t, m.root+"/etc/motif/env")
			m.testBundle("a")
			test := "motif-server:installed-aaaaaaaaaaaa"
			m.cutOff(test, "--yes", "--spotify")
			m.set("schema", "10")
			m.set("server-state", test+" healthy") // Docker starts it with the machine
			if c.oldRuns {
				m.write(m.root+"/etc/motif/env", env)
				m.set("server-state", old+" healthy")
			}
			if c.next == "b" {
				m.testBundle("b")
			}
			works := ""
			if c.broken {
				works = m.log("setup-admin")
				m.set("setup-admin", "panic") // it starts, and its command does not work
			}
			if c.next != "" {
				out, code := m.install("--yes", "--spotify")
				if (code != 0) != c.broken || c.broken && m.serverImage() != test {
					t.Errorf("the next run: exit %d, image %s\n%s", code, m.serverImage(), out)
				}
			}
			if c.more {
				m.set("setup-admin", works)
				m.installed("--yes", "--spotify")
			}
			at := len(m.log("docker.log"))
			m.contains(m.installed("--go-back", "--yes"), "The previous version is running again")
			m.contains(m.log("docker.log")[at:], "restored: "+c.data+"\n")
			if after := m.stateFiles(); after != before || !strings.HasPrefix(m.log("server-state"), old) {
				t.Errorf("running %s, with\n%s\nbefore:\n%s", m.log("server-state"), after, before)
			}
		})
	}
}

// Verifies: FR-OPS-015 (going back is refused when the kept files are of two versions, and one that fails
// names the command that tries it again)
func TestFailedWayBackFromATest(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	old := m.serverImage()
	m.testBundle("a")
	m.installed("--yes")

	env := m.root + "/etc/motif/before-test/env"
	kept := read(t, env)
	m.write(env, strings.Replace(kept, old, "motif-server:installed-aaaaaaaaaaaa", 1))
	m.refused("are of two versions", "--go-back", "--yes")
	m.write(env, kept)

	m.set("restore-fails", "")
	out, code := m.install("--go-back", "--yes")
	m.contains(out, m.backups("before-test")[0], "  sudo '"+m.clone+"/server/install.sh' --go-back\n")
	if code != 1 || strings.Contains(out, "run this script again") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if err := os.Remove(m.st + "/restore-fails"); err != nil {
		t.Fatal(err)
	}
	m.installed("--go-back", "--yes")
	if m.serverImage() != old {
		t.Errorf("image %s after going back, want %s", m.serverImage(), old)
	}
}

// Verifies: FR-OPS-011 (the data from before a test is kept on a file system without hard links; a test
// version that fails leaves no second copy)
func TestBackupBeforeATestWithoutHardLinks(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.write(m.bin+"/ln", "#!/bin/sh\necho 'Operation not permitted' >&2\nexit 1\n")
	m.testBundle("a")
	m.set("broken", "motif-server:installed-aaaaaaaaaaaa")
	if out, code := m.install("--yes"); code != 1 || len(m.backups("before-test")) != 0 || len(m.backups("update")) != 1 {
		t.Errorf("a test version that fails: exit %d, backups %v\n%s", code, m.backups(""), out)
	}
	m.set("broken", "no image")
	if out, code := m.install("--yes"); code != 0 || strings.Contains(out, "not permitted") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	saved := m.backups("before-test")
	if len(saved) != 1 {
		t.Fatalf("backups %v, want one from before the test", saved)
	}
	m.contains(m.files(saved[0])["database.dump"], "dump of schema 9")
	m.installed("--go-back", "--yes")
}

// Verifies: FR-AUDIO-004 (when Docker does not list its volumes, a stored key counts as stored)
func TestUnknownSpotifyKeyIsKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed("--spotify")
	m.set("volumes-fail", "")
	m.contains(m.installed("--no-spotify"), deleteSpotify)
	m.commit()
	m.set("broken", m.commitImage())
	m.refused("did not list its volumes", "--yes", "--spotify")
	if !exists(t, m.st+"/spotify-data") {
		t.Error("the key is gone")
	}
}

// Verifies: FR-AUDIO-004 (a bundle with Spotify Soloist in an image, or one that cannot be checked, is
// refused, ADR 0082)
func TestBundleRefusesSoloist(t *testing.T) {
	t.Parallel()
	archive := func(files map[string][]byte) []byte {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		for name, data := range files {
			if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	image := func(files ...string) []byte {
		layer := map[string][]byte{}
		for _, f := range files {
			layer[f] = []byte("x")
		}
		return archive(map[string][]byte{"blobs/sha256/0a": archive(layer), "manifest.json": []byte("[]")})
	}
	for name, c := range map[string]struct {
		image []byte
		want  string
	}{
		"clean":        {image("usr/local/bin/motif-spotify", "usr/bin/pipewire"), ""},
		"the program":  {image("usr/bin/pipewire", "opt/Soloist"), "holds Spotify Soloist"},
		"its folder":   {image("var/lib/soloist-2.1/bin/run"), "holds Spotify Soloist"},
		"no layer":     {archive(map[string][]byte{"manifest.json": []byte("[]")}), "no layer was found"},
		"not an image": {[]byte("text"), "cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "image.tar")
			if err := os.WriteFile(file, c.image, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("dash", "spotify-test-bundle.sh", "check", file).CombinedOutput() // #nosec G204 -- a file made here.
			if (err != nil) != (c.want != "") || !strings.Contains(string(out), c.want) {
				t.Errorf("%v, want %q:\n%s", err, c.want, out)
			}
		})
	}
}
