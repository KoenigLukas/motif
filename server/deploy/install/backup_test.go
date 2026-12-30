package install

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// backup runs backup.sh and returns its output and exit status.
func (m *machine) backup(args ...string) (string, int) {
	m.t.Helper()
	return m.command(exec.Command("dash", append([]string{m.clone + "/server/backup.sh"}, args...)...))
}

// backups lists the backups of a kind, oldest first.
func (m *machine) backups(kind string) []string {
	m.t.Helper()
	found, err := filepath.Glob(m.root + "/var/backups/motif/motif-*-" + kind + "*.tar")
	if err != nil {
		m.t.Fatal(err)
	}
	return found
}

// files returns the files of a backup with their content.
func (m *machine) files(path string) map[string]string {
	m.t.Helper()
	f, err := os.Open(path)
	if err != nil {
		m.t.Fatal(err)
	}
	defer f.Close()
	files := map[string]string{}
	for r := tar.NewReader(f); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			m.t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			m.t.Fatal(err)
		}
		if h.Typeflag != tar.TypeDir {
			files[h.Name] = string(data)
		}
	}
}

func (m *machine) serverImage() string {
	m.t.Helper()
	for _, line := range strings.Split(read(m.t, m.root+"/etc/motif/env"), "\n") {
		if v, ok := strings.CutPrefix(line, "MOTIF_SERVER_IMAGE="); ok {
			return strings.Trim(v, "'")
		}
	}
	m.t.Fatal("no server image in env")
	return ""
}

// commitImage is the image name install.sh gives to the clone's commit.
func (m *machine) commitImage() string {
	m.t.Helper()
	out, code := m.command(exec.Command("git", "-C", m.clone, "rev-parse", "--short=12", "HEAD"))
	if code != 0 {
		m.t.Fatal(out)
	}
	return "motif-server:installed-" + strings.TrimSpace(out)
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// Verifies: FR-OPS-011, FR-OPS-015 (an update saves the database, settings and keys before it changes
// anything; the file is for root only and the newest three are kept)
func TestUpdateSavesTheDataFirst(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	if n := len(m.backups("")); n != 0 {
		t.Errorf("%d backups after a first installation, want none", n)
	}
	before := m.serverImage()
	for range 4 {
		m.commit()
		m.installed("--yes")
	}
	kept := m.backups("update")
	if len(kept) != 3 {
		t.Fatalf("backups %v, want three", kept)
	}
	info, err := os.Stat(kept[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o600 {
		t.Errorf("mode %s, want -rw-------", info.Mode())
	}
	files := m.files(kept[0])
	m.contains(files["info"], "format=1\n", "schema=9\n", "music=no\n")
	m.contains(files["database.dump"], "dump of schema 9")
	m.contains(files["env"], "MOTIF_SERVER_IMAGE='motif-server:installed-")
	if strings.Contains(files["env"], before) {
		t.Error("the oldest backup was kept instead of the newest three")
	}
	for _, f := range []string{"browser.crt", "browser.key", "control.crt", "control.key", "hmac.key", "db-password"} {
		m.contains(files["secrets/"+f], "secret-"+f)
	}
	log := m.log("docker.log")
	if strings.LastIndex(log, "pg_dump") > strings.LastIndex(log, " up ") {
		t.Error("the dump came after the start of the new version")
	}
	if exists(t, m.root+"/etc/motif/previous") {
		t.Error("a finished update left the previous version's files")
	}
}

// Verifies: FR-OPS-011 (without a backup no update, unless the owner says so)
func TestUpdateStopsWithoutBackup(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.commit()
	m.set("dump-fails", "")
	before := m.stateFiles()
	out, code := m.install("--yes")
	if code != 1 || m.stateFiles() != before {
		t.Errorf("exit %d, or the installation changed\n%s", code, out)
	}
	m.contains(out, "The installation was not changed", "--no-backup")
	if left := m.backups(""); len(left) != 0 {
		t.Errorf("a failed backup left %v", left)
	}
	m.contains(m.installed("--yes", "--no-backup"), "no way back", "is running")
}

// Verifies: FR-OPS-015, FR-OPS-011 (a new version that does not start is taken back: files, images and
// database; its messages are kept, and the next try works)
func TestFailedUpdateGoesBack(t *testing.T) {
	t.Parallel()
	for name, stub := range map[string]string{"the services do not start": "broken", "the connection is lost": "hangup", "a command of the server is broken": "setup-admin"} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.installed("--address", "music.home.arpa")
			before, old := m.stateFiles(), m.serverImage()
			m.commit()
			answer := m.commitImage()
			if stub == "setup-admin" {
				answer = "panic"
			}
			m.set(stub, answer)
			out, code := m.install("--yes", "--address", "motif.local")
			if code != 1 {
				t.Fatalf("exit %d\n%s", code, out)
			}
			m.contains(out, "The previous version is running again")
			if after := m.stateFiles(); after != before {
				t.Errorf("the files were not taken back:\n%s\nbefore:\n%s", after, before)
			}
			log := m.log("docker.log")
			m.contains(log, "restored: schema 9", "ALTER DATABASE motif_restore RENAME TO motif")
			if !strings.HasPrefix(m.log("server-state"), old) {
				t.Errorf("running: %s, want %s", m.log("server-state"), old)
			}
			m.contains(read(t, m.root+"/var/backups/motif/last-rollback.log"), "messages of the containers")
			if len(m.backups("before-restore")) != 1 {
				t.Error("the failed version's data was not saved")
			}
			m.set("broken", "no image")
			m.set("setup-admin", answers["setup-admin"])
			m.contains(m.installed("--yes"), "is running")
			if m.serverImage() != m.commitImage() {
				t.Error("the second try did not install the new commit")
			}
		})
	}
}

// cutOff installs a version and ends the run without a trap, as a power failure
// does, once env names its image.
func (m *machine) cutOff(image string, args ...string) {
	m.t.Helper()
	m.set("cut", "")
	m.write(m.bin+"/sync", "#!/bin/sh\n[ ! -e \"$STUB/cut\" ] || ! grep -q '"+image+"' \"$MOTIF_INSTALL_TEST_ROOT/etc/motif/env\" || { exec 9>&-; kill -KILL \"$PPID\"; }\n")
	if out, code := m.install(args...); code == 0 || strings.Contains(out, "Going back") {
		m.t.Fatalf("not cut off: exit %d\n%s", code, out)
	}
	if err := os.Remove(m.st + "/cut"); err != nil {
		m.t.Fatal(err)
	}
}

// Verifies: FR-OPS-015 (the next run keeps the backup from before the update as its way back, unless the
// new version runs meanwhile, or the old one still does: then it saves the data again, with the files of the
// version that runs)
func TestCutOffUpdateKeepsItsBackup(t *testing.T) {
	t.Parallel()
	const none, before, after = "the new version does not run", "the old version still runs", "the new version runs"
	for _, name := range []string{none, before, after} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.installed()
			old, state, env := m.serverImage(), m.stateFiles(), read(t, m.root+"/etc/motif/env")
			compose := m.clone + "/server/deploy/compose/compose.yaml"
			m.write(compose, read(t, compose)+"# the new version\n")
			m.commit()
			cut := m.commitImage()
			m.cutOff(cut, "--yes")
			first := m.backups("update")
			want, saved := old, len(first)
			switch name {
			case before: // the power failed after the Compose files and before env
				m.write(m.root+"/etc/motif/env", env)
				m.set("server-state", old+" healthy")
				saved++
			case after:
				m.set("server-state", cut+" healthy")
				want = cut
				saved++
			}
			m.commit()
			m.set("broken", m.commitImage())
			out, code := m.install("--yes")
			if code != 1 || m.serverImage() != want || len(m.backups("update")) != saved {
				t.Errorf("exit %d, image %s (want %s), backups %v\n%s", code, m.serverImage(), want, m.backups("update"), out)
			}
			if got := strings.Contains(out, "An earlier update did not finish"); got != (name == none) {
				t.Errorf("names the unfinished update: %v\n%s", got, out)
			}
			if name != after && m.stateFiles() != state {
				t.Errorf("other files than before the update:\n%s\nbefore:\n%s", m.stateFiles(), state)
			}
			m.contains(read(t, m.root+"/etc/motif/release"), "commit="+strings.TrimPrefix(want, "motif-server:installed-"))
		})
	}
}

// Verifies: FR-OPS-015 (when going back fails too, the backup is named and the next run uses it)
func TestGoingBackCanFail(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.commit()
	m.set("broken", m.commitImage())
	m.set("restore-fails", "")
	out, code := m.install("--yes")
	kept := m.backups("update")
	if code != 1 || len(kept) != 1 {
		t.Fatalf("exit %d, backups %v\n%s", code, kept, out)
	}
	m.contains(out, "Going back failed too", "  "+kept[0]+"\n", "The present data was not changed")
	if err := os.Remove(m.st + "/restore-fails"); err != nil {
		t.Fatal(err)
	}
	m.set("server-state", m.serverImage()+" unhealthy") // it refuses the newer database
	m.git("checkout", "--quiet", "HEAD~1")
	m.contains(m.installed("--yes"), "An earlier update did not finish", "is running")
	if exists(t, m.root+"/etc/motif/previous") {
		t.Error("the finished run left the previous version's files")
	}
}

// postgres commits a version of motif with another major version of PostgreSQL.
func (m *machine) postgres(major string) {
	m.t.Helper()
	compose := m.clone + "/server/deploy/compose/compose.yaml"
	m.write(compose, regexp.MustCompile(`image: postgres:\d+`).ReplaceAllString(read(m.t, compose), "image: postgres:"+major))
	m.commit()
}

// databases lists the major versions with a folder in the database's volume.
func (m *machine) databases() string {
	m.t.Helper()
	entries, err := os.ReadDir(strings.TrimSpace(m.log("db-files")))
	if err != nil {
		m.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// Verifies: FR-OPS-015, FR-OPS-011 (a new major version of PostgreSQL gets the data that the stopped server
// left; the old database goes once the new version runs, and a later update moves nothing)
func TestOtherPostgresGetsTheData(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	// An installation of 0.1.0 does not name the version of its data in env.
	env := m.root + "/etc/motif/env"
	m.write(env, strings.Replace(read(t, env), "MOTIF_DATABASE_MAJOR='19'\n", "", 1))
	m.postgres("20")
	m.contains(m.installed("--yes"), "moves from PostgreSQL 19 to 20", "is running")
	if got := m.databases(); got != "20" {
		t.Errorf("databases %q, want only 20", got)
	}
	m.contains(read(t, env), "MOTIF_DATABASE_MAJOR='20'\n")
	last := -1
	for _, step := range []string{"stop id-server", "pg_dump", "stop motif-db-1", "--force-recreate", "restored: schema 9", "RENAME TO motif", "--remove-orphans"} {
		at := strings.LastIndex(m.log("docker.log"), step)
		if at <= last {
			t.Errorf("%q is missing or too early in:\n%s", step, m.log("docker.log"))
		}
		last = at
	}
	if left := m.backups("before-restore"); len(left) != 0 {
		t.Errorf("the empty database was saved as %v", left)
	}
	m.commit()
	if out := m.installed("--yes"); strings.Contains(out, "PostgreSQL") {
		t.Errorf("the next update moves the data again:\n%s", out)
	}
}

// Verifies: FR-OPS-015 (a move that fails, at the database or after it, ends with the old PostgreSQL and its
// data, and the next try works)
func TestFailedMoveKeepsTheOldPostgres(t *testing.T) {
	t.Parallel()
	for _, broken := range []string{"no database", "no server"} {
		t.Run(broken, func(t *testing.T) {
			m := newMachine(t)
			m.installed()
			before := m.stateFiles()
			m.postgres("20")
			if broken == "no server" {
				m.set("broken", m.commitImage())
			} else {
				stub := read(t, m.bin+"/docker")
				m.write(m.bin+"/docker", strings.Replace(stub, "case \"$*\" in", "case \"$*\" in\n*\" --force-recreate \"*) exit 1 ;;", 1))
				defer m.write(m.bin+"/docker", stub)
			}
			out, code := m.install("--yes")
			if code != 1 || m.stateFiles() != before || m.databases() != "19" {
				t.Errorf("exit %d, databases %q, or the files were not taken back\n%s", code, m.databases(), out)
			}
			m.contains(out, "The previous version is running again")
		})
	}
}

// Verifies: FR-OPS-015 (a move cut off by a power failure begins again from the same backup, not from the
// half-filled database)
func TestCutOffMoveBeginsAgain(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.postgres("20")
	docker := read(t, m.bin+"/docker")
	// The restore into the new database is the moment of the failure.
	m.write(m.bin+"/docker", strings.Replace(docker, "case \"$*\" in",
		"case \"$*\" in\n*\"--dbname=motif_restore \"*) kill -KILL \"$(ps -o ppid= -p \"$PPID\" | tr -d ' ')\" \"$PPID\"; exit 1 ;;", 1))
	if out, code := m.install("--yes"); code == 0 || strings.Contains(out, "Going back") {
		t.Fatalf("not cut off: exit %d\n%s", code, out)
	}
	m.write(m.bin+"/docker", docker)
	if got := m.databases(); got != "19 20" {
		t.Fatalf("databases %q after the failure, want both", got)
	}
	m.contains(m.installed("--yes"), "An earlier update did not finish", "Moving the data to PostgreSQL 20", "is running")
	if got := m.databases(); got != "20" || len(m.backups("update")) != 1 {
		t.Errorf("databases %q, backups %v; want only 20 and one backup", got, m.backups("update"))
	}
}

// Verifies: FR-OPS-015, FR-OPS-011 (an installation that was cut off before its end names no PostgreSQL: its
// folder does, so its database is neither ignored nor deleted)
func TestMoveOfAnUnfinishedInstallation(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	env := m.root + "/etc/motif/env"
	m.write(env, strings.Replace(read(t, env), "MOTIF_DATABASE_MAJOR='19'\n", "", 1))
	if err := os.Remove(m.root + "/etc/motif/release"); err != nil {
		t.Fatal(err)
	}
	m.postgres("20")
	m.refused("was never finished", "--yes")
	if err := os.Mkdir(strings.TrimSpace(m.log("db-files"))+"/20", 0o700); err != nil {
		t.Fatal(err)
	}
	m.refused("not clear which one has the data", "--yes")
}

// Verifies: FR-OPS-015, FR-OPS-011 (data that people changed between a cut-off update and the next one is
// saved, whichever PostgreSQL holds it)
func TestDataAfterACutOffMoveIsSaved(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]bool{"before the move": false, "after the move": true} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.installed()
			m.postgres("20")
			// Cut off when env names the new image, or the new version of the data too.
			sign := m.commitImage()
			if moved {
				sign = "MOTIF_DATABASE_MAJOR='20'"
			}
			m.set("cut", "")
			m.write(m.bin+"/sync", "#!/bin/sh\n[ ! -e \"$STUB/cut\" ] || ! grep -q \""+sign+"\" \"$MOTIF_INSTALL_TEST_ROOT/etc/motif/env\" || { exec 9>&-; kill -KILL \"$PPID\"; }\n")
			if out, code := m.install("--yes"); code == 0 || strings.Contains(out, "Going back") {
				t.Fatalf("not cut off: exit %d\n%s", code, out)
			}
			if err := os.Remove(m.st + "/cut"); err != nil {
				t.Fatal(err)
			}
			m.set("schema", "11") // stands for what changed
			m.installed("--yes")
			kept := m.backups("update")
			if len(kept) != 2 {
				t.Fatalf("backups %v, want a second one", kept)
			}
			m.contains(m.files(kept[1])["database.dump"], "dump of schema 11")
			if !moved && !strings.Contains(m.log("docker.log"), "restored: schema 11") {
				t.Error("the move took the data of the older backup")
			}
			if got := m.databases(); got != "20" {
				t.Errorf("databases %q, want only 20", got)
			}
		})
	}
}

// Verifies: FR-OPS-015 (without its backup no move, and a failed one starts the server again)
func TestMoveNeedsItsBackup(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.postgres("20")
	m.refused("gets the data from the backup", "--yes", "--no-backup")
	m.set("dump-fails", "")
	before := m.stateFiles()
	out, code := m.install("--yes")
	if code != 1 || m.stateFiles() != before {
		t.Errorf("exit %d, or the installation changed\n%s", code, out)
	}
	if log := m.log("docker.log"); strings.LastIndex(log, "start id-announcer id-server") < strings.LastIndex(log, "stop id-server") {
		t.Errorf("the server was not started again:\n%s", log)
	}
	m.postgres("18")
	m.refused("has only PostgreSQL 18", "--yes")
}

// Verifies: FR-OPS-011 (by hand: another folder, the uploaded music, the list; nothing else is printed on
// standard output than the path)
func TestBackupByHand(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	if out, code := m.backup("create"); code != 2 || !strings.Contains(out, "not installed here") {
		t.Errorf("without an installation: exit %d\n%s", code, out)
	}
	m.installed()
	music, disk := t.TempDir(), t.TempDir()
	m.set("music", music)
	for name, content := range map[string]string{"lib/Älbum/a b.flac": "tone", "lib/.motif-upload-1.part": "half"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(music, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		m.write(filepath.Join(music, name), content)
	}
	out, code := m.backup("create", "--to", disk, "--with-music")
	path := strings.TrimSpace(out)
	if code != 0 || filepath.Dir(path) != disk {
		t.Fatalf("exit %d, want a path in %s:\n%s", code, disk, out)
	}
	files := m.files(path)
	if files["library-data/lib/Älbum/a b.flac"] != "tone" || !strings.Contains(files["info"], "music=yes\n") {
		t.Errorf("the music is missing in %v", files)
	}
	if _, half := files["library-data/lib/.motif-upload-1.part"]; half {
		t.Error("an unfinished upload was saved")
	}
	for range 5 {
		if out, code := m.backup("create"); code != 0 {
			t.Fatalf("exit %d\n%s", code, out)
		}
	}
	out, _ = m.backup("list")
	if listed := strings.Split(strings.TrimSpace(out), "\n"); len(listed) != 5 || !slices.Equal(listed, m.backups("manual")) {
		t.Errorf("list prints %v, want the five backups made by hand", listed)
	}

	if err := os.Remove(filepath.Join(music, "lib/Älbum/a b.flac")); err != nil {
		t.Fatal(err)
	}
	m.write(filepath.Join(music, "newer.flac"), "new")
	if out, code := m.backup("restore", "--yes", path); code != 0 {
		t.Fatalf("restore: exit %d\n%s", code, out)
	}
	if read(t, filepath.Join(music, "lib/Älbum/a b.flac")) != "tone" || read(t, filepath.Join(music, "newer.flac")) != "new" {
		t.Error("the restore lost music")
	}
	if strings.Contains(m.log("docker.log"), "--force-recreate") {
		t.Error("the containers were recreated although the keys are the same")
	}
}

// Verifies: FR-OPS-011 (a restore on a new installation brings the keys back, and keeps the password of
// the database that is there)
func TestRestoreBringsTheKeysBack(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	disk := t.TempDir()
	out, _ := m.backup("create", "--to", disk)
	secrets := m.root + "/etc/motif/secrets/"
	for _, f := range []string{"browser.crt", "browser.key", "control.crt", "control.key", "hmac.key", "db-password"} {
		if err := os.WriteFile(secrets+f, []byte("other\n"), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	if out, code := m.backup("restore", "--yes", strings.TrimSpace(out)); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, f := range []string{"browser.crt", "browser.key", "control.crt", "control.key", "hmac.key"} {
		info, err := os.Stat(secrets + f)
		if err != nil {
			t.Fatal(err)
		}
		if uid, gid := owner(info); read(t, secrets+f) != "secret-"+f+"\n" || uid != 65532 || gid != 65532 || info.Mode() != 0o400 {
			t.Errorf("%s: %q %d:%d %s", f, read(t, secrets+f), uid, gid, info.Mode())
		}
	}
	if read(t, secrets+"db-password") != "other\n" {
		t.Error("the restore replaced the database password")
	}
	m.contains(m.log("docker.log"), "--force-recreate")
	env := read(t, m.root+"/etc/motif/env")
	m.installed()
	if read(t, m.root+"/etc/motif/env") != env {
		t.Error("the restore left another certificate checksum than install.sh writes")
	}
}

// Verifies: FR-OPS-011 (a newer, broken or foreign file, a missing answer and wrong arguments change
// nothing)
func TestRestoreRefuses(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.installed()
	m.set("schema", "10")
	out, _ := m.backup("create")
	newer := strings.TrimSpace(out)
	m.set("schema", "9")
	out, _ = m.backup("create")
	good := strings.TrimSpace(out)
	cut := filepath.Join(t.TempDir(), "cut.tar")
	m.write(cut, read(t, good)[:3000])
	for want, args := range map[string][]string{
		"newer version of motif (database 10, installed 9)": {"restore", "--yes", newer},
		"not a complete motif backup":                       {"restore", "--yes", cut},
		"There is no file":                                  {"restore", "--yes", "/no/such.tar"},
		"no terminal to ask on":                             {"restore", good},
		"name the backup file":                              {"restore"},
		"unknown option --force":                            {"restore", "--force", good},
		"--to needs a folder":                               {"create", "--to"},
		"does not exist":                                    {"create", "--to", "/no/such"},
	} {
		before := m.stateFiles()
		out, code := m.backup(args...)
		if code != 2 || !strings.Contains(out, want) || !strings.Contains(out, "Nothing was changed") {
			t.Errorf("%v: exit %d, want 2 and %q\n%s", args, code, want, out)
		}
		if m.stateFiles() != before || strings.Contains(m.log("docker.log"), "RENAME") {
			t.Errorf("%v changed the installation", args)
		}
	}
	m.set("restore-fails", "")
	if out, code := m.backup("restore", "--yes", good); code != 1 || !strings.Contains(out, "The present data was not changed") {
		t.Errorf("failed restore: exit %d\n%s", code, out)
	}
}
