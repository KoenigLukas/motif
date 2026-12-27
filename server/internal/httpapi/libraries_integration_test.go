//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/moby/sys/mountinfo"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// Library operations against real PostgreSQL through the real HTTP stack,
// with every request and response validated against app-api.yaml (f.send,
// f.get); f.plain skips the validation where a case sends what the
// contract refuses. Library roots are temporary directories inside the
// test container.

type libraryJSON struct {
	ID                    string
	Name                  string
	Published             bool
	Availability          string
	Kind                  *string
	RootPath              *string
	ExpectedMountSource   *string
	Enabled               *bool
	AvailabilityCheckedAt *string
	CanUpload             bool
	ServerCreated         *bool
	Writable              *bool
	Symbol                *string
}

// readLibraries reads a listLibraries answer, returning the items decoded
// and as raw member maps (for the projection checks).
func readLibraries(t *testing.T, resp *http.Response) ([]libraryJSON, []map[string]any) {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var l struct{ Items []libraryJSON }
	var raw struct{ Items []map[string]any }
	if err := json.Unmarshal(body, &l); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	return l.Items, raw.Items
}

func decodeLibrary(t *testing.T, resp *http.Response, status int) libraryJSON {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var l libraryJSON
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		t.Fatal(err)
	}
	return l
}

func libraryNames(l []libraryJSON) []string {
	out := []string{}
	for _, x := range l {
		out = append(out, x.Name)
	}
	return out
}

func libraryBody(name, kind, root string, extra ...string) string {
	b, _ := json.Marshal(name)
	r, _ := json.Marshal(root)
	s := `{"name":` + string(b) + `,"kind":"` + kind + `","rootPath":` + string(r)
	for _, e := range extra {
		s += "," + e
	}
	return s + "}"
}

func (f *speakerFixture) libraryCount() int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM audio_libraries`)
}

// musicDir is a temporary library root with one file.
func musicDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "track.flac"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// deviceOf returns the major and minor device numbers of the file system
// path lies on (Linux encoding, as package library decodes them), so a
// fake mount entry matches the directory (library.sameDevice).
func deviceOf(t *testing.T, path string) (major, minor int) {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	dev := uint64(st.Dev) //nolint:unconvert // Dev is not uint64 on every architecture
	ma := (dev >> 8 & 0xfff) | (dev >> 32 & 0xfffff000)
	mi := (dev & 0xff) | (dev >> 12 & 0xffffff00)
	return int(ma), int(mi) //nolint:gosec // device numbers fit an int
}

// Verifies: FR-AUDIO-012 (Explicit publication: a new library is
// unpublished; Naming: " music " and an empty trimmed name are rejected;
// Standard user cannot publish; a root must be a readable directory without
// credential-bearing values), FR-AUDIO-015 (nas_mount names its expected
// mount source and is checked against it), DR-AUDIO-002 (no credentials
// stored), NFR-PERM-001 (denials)
func TestCreateLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	room := f.rdb.room("Office")
	f.rdb.roomGrant(f.bertID, room, true)
	f.drain()
	dir := musicDir(t)

	resp := f.send("POST", "/libraries", libraryBody("  Music  ", "server_folder", dir+"/"), f.admin)
	if resp.StatusCode == 201 && !strings.HasPrefix(resp.Header.Get("Location"), "/api/v1/libraries/") {
		t.Errorf("Location = %q", resp.Header.Get("Location"))
	}
	music := decodeLibrary(t, resp, 201)
	if music.Name != "Music" || music.Published || music.Availability != "available" ||
		music.Kind == nil || *music.Kind != "server_folder" || music.RootPath == nil || *music.RootPath != dir ||
		music.Enabled == nil || !*music.Enabled || music.ExpectedMountSource != nil || music.AvailabilityCheckedAt == nil {
		t.Errorf("created = %+v", music)
	}
	if resp.StatusCode == 201 && resp.Header.Get("Location") != "/api/v1/libraries/"+music.ID {
		t.Errorf("Location = %q, id %s", resp.Header.Get("Location"), music.ID)
	}
	// An unpublished library concerns administrators only.
	expect(t, "anna", f.adminSub, change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, music.ID)})
	expect(t, "bert", f.bertSub)

	// Naming (FR-AUDIO-012): case-insensitive duplicate after trimming,
	// and an empty trimmed name.
	checkAnswer(t, f.send("POST", "/libraries", libraryBody(" music ", "server_folder", dir), f.admin), 409, errcode.NameTaken)
	checkFields(t, f.plain("POST", "/libraries", libraryBody("   ", "server_folder", dir), f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody(repeat("n", 101), "server_folder", dir), f.admin), []fieldJSON{{"/name", ProblemTooLong}})

	// nas_mount needs its expected mount source (FR-AUDIO-015).
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir), f.admin), []fieldJSON{{"/expectedMountSource", ProblemRequired}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir, `"expectedMountSource":"  "`), f.admin), []fieldJSON{{"/expectedMountSource", ProblemRequired}})

	// No credentials in a root path or mount source (DR-AUDIO-002).
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "server_folder", "//bob:secret@nas/music"), f.admin), []fieldJSON{{"/rootPath", ProblemCredentialsNotAllowed}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir, `"expectedMountSource":"//bob@nas/music"`), f.admin), []fieldJSON{{"/expectedMountSource", ProblemCredentialsNotAllowed}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir, `"expectedMountSource":"//nas/music,password=secret"`), f.admin), []fieldJSON{{"/expectedMountSource", ProblemCredentialsNotAllowed}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir, `"expectedMountSource":"//nas/music,username=bob"`), f.admin), []fieldJSON{{"/expectedMountSource", ProblemCredentialsNotAllowed}})

	// The root must be a readable directory now; the answer names no host
	// error text.
	missing := filepath.Join(dir, "missing")
	resp = f.plain("POST", "/libraries", libraryBody("Gone", "server_folder", missing), f.admin)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 400 || !strings.Contains(string(body), `"problem":"unavailable"`) || !strings.Contains(string(body), `"field":"/rootPath"`) ||
		strings.Contains(string(body), "no such file") || strings.Contains(string(body), missing) {
		t.Errorf("missing root answered %d %s", resp.StatusCode, body)
	}
	checkFields(t, f.plain("POST", "/libraries", libraryBody("File", "server_folder", filepath.Join(dir, "track.flac")), f.admin), []fieldJSON{{"/rootPath", ProblemUnavailable}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Rel", "server_folder", "music"), f.admin), []fieldJSON{{"/rootPath", ProblemInvalidFormat}})

	// No root in a system folder, also not through a symlink (audit
	// 2026-12-13 F-11); a near miss such as /etcetera is no system folder.
	etcLink := filepath.Join(t.TempDir(), "etc")
	if err := os.Symlink("/etc", etcLink); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/etc", "/proc/self", "/run/secrets", etcLink} {
		checkFields(t, f.plain("POST", "/libraries", libraryBody("System", "server_folder", p), f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	}
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Near", "server_folder", "/etcetera"), f.admin), []fieldJSON{{"/rootPath", ProblemUnavailable}})

	// nas_mount: the root must be a mount point of the expected source.
	share := musicDir(t)
	major, minor := deviceOf(t, share)
	f.app.library.Mounts = func(mp string) ([]*mountinfo.Info, error) {
		if mp == share {
			return []*mountinfo.Info{{Mountpoint: share, Source: "//nas/music", FSType: "cifs", Major: major, Minor: minor}}, nil
		}
		return nil, nil
	}
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", share, `"expectedMountSource":"//nas/other"`), f.admin), []fieldJSON{{"/rootPath", ProblemUnavailable}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Share", "nas_mount", dir, `"expectedMountSource":"//nas/music"`), f.admin), []fieldJSON{{"/rootPath", ProblemUnavailable}})
	nas := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Share", "nas_mount", share, `"expectedMountSource":"//nas/music"`, `"enabled":false`), f.admin), 201)
	if nas.ExpectedMountSource == nil || *nas.ExpectedMountSource != "//nas/music" || nas.Enabled == nil || *nas.Enabled || nas.Published {
		t.Errorf("nas library = %+v", nas)
	}
	received(f.adminSub)

	if n := f.libraryCount(); n != 2 {
		t.Errorf("libraries = %d, want 2 (refused requests stored one)", n)
	}

	// Denials: a standard user with Use and Manage on a room, and no
	// session (FR-AUDIO-012 "Standard user cannot publish").
	checkAnswer(t, f.send("POST", "/libraries", libraryBody("Mine", "server_folder", dir), f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("POST", "/libraries", libraryBody("Mine", "server_folder", dir), device{}), 401, errcode.Unauthenticated)
	if n := f.libraryCount(); n != 2 {
		t.Errorf("libraries = %d after refused creations, want 2", n)
	}
	expect(t, "anna", f.adminSub)
}

// Verifies: FR-AUDIO-012 (Explicit publication after the audience is
// acknowledged; Standard user cannot publish), FR-AUDIO-013 (Shared
// audience: a user with Use on one playback target sees published,
// enabled, available libraries without a per-library grant; Hidden root
// path: the reader projection has no root path or mount details;
// Eligibility changes: losing the last target grant refuses the next
// list), D-075, NFR-PERM-001 (denials)
func TestPublishAndListLibrariesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	room := d.room("Office")
	d.roomGrant(f.bertID, room, true) // bert: Use and Manage on a room
	speaker := d.speaker("Kitchen", "adopted", room)
	d.speakerGrant(f.caraID, speaker, false) // cara: Use on a speaker
	pending := d.speaker("Pending", "pending", pgtype.UUID{})
	d.speakerGrant(f.doraID, pending, false) // dora: a grant on no adopted speaker
	group := d.userGroup("Family", f.erinID)
	d.speakerGroupGrant(group, d.speakerGroup("Downstairs", speaker), false) // erin: through her user group
	f.drain()

	musicRoot := musicDir(t)
	music := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Music", "server_folder", musicRoot), f.admin), 201)
	books := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("audiobooks", "server_folder", musicDir(t)), f.admin), 201)
	archive := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Archive", "server_folder", musicDir(t), `"enabled":false`), f.admin), 201)
	f.drain()

	// Before publication, eligible readers see nothing.
	if items, _ := readLibraries(t, f.get("/libraries", f.bert)); len(items) != 0 {
		t.Errorf("bert sees %v before publication", libraryNames(items))
	}

	// Denials: dora holds no Use on any playback target (403), a standard
	// user with Use and Manage cannot publish, no session is 401.
	checkAnswer(t, f.get("/libraries", f.dora), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/libraries", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":true}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":true}`, device{}), 401, errcode.Unauthenticated)
	if n := f.count(`SELECT count(*) FROM audio_libraries WHERE published`); n != 0 {
		t.Errorf("published libraries = %d after refused publications", n)
	}
	expect(t, "anna", f.adminSub)

	// The audience must be acknowledged; unknown libraries are 404.
	checkFields(t, f.plain("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":false}`, f.admin), []fieldJSON{{"/audienceAcknowledged", ProblemUnknownValue}})
	checkFields(t, f.plain("POST", "/libraries/"+music.ID+"/publish", `{}`, f.admin), []fieldJSON{{"/audienceAcknowledged", ProblemRequired}})
	checkAnswer(t, f.send("POST", "/libraries/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/publish", `{"audienceAcknowledged":true}`, f.admin), 404, errcode.NotFound)

	// Publication: administrators and every eligible user learn of it.
	pub := decodeLibrary(t, f.send("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	if !pub.Published || pub.RootPath == nil || *pub.RootPath != musicRoot || pub.Name != "Music" {
		t.Errorf("published = %+v", pub)
	}
	ev := change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, music.ID)}
	expect(t, "anna", f.adminSub, ev)
	expect(t, "bert", f.bertSub, ev)
	expect(t, "cara", f.caraSub, ev)
	expect(t, "erin", f.erinSub, ev)
	// Publishing again changes nothing.
	decodeLibrary(t, f.send("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	expect(t, "anna", f.adminSub)
	expect(t, "bert", f.bertSub)

	decodeLibrary(t, f.send("POST", "/libraries/"+books.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	decodeLibrary(t, f.send("POST", "/libraries/"+archive.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	f.drain()
	// audiobooks becomes unavailable (A6.4's job sets it; SQL here).
	d.exec(`UPDATE audio_libraries SET availability = 'unavailable' WHERE name = 'audiobooks'`)

	// Administrators see every library with its administrative fields,
	// ordered by name (case-insensitive).
	all, _ := readLibraries(t, f.get("/libraries", f.admin))
	if got := libraryNames(all); !slices.Equal(got, []string{"Archive", "audiobooks", "Music"}) {
		t.Errorf("admin list = %v", got)
	}
	for _, l := range all {
		if l.RootPath == nil || l.Kind == nil || l.Enabled == nil || l.AvailabilityCheckedAt == nil {
			t.Errorf("admin item = %+v", l)
		}
	}

	// Readers see only the published, enabled, available library, with
	// id, name, published and availability only (Hidden root path).
	for _, reader := range []struct {
		name string
		dev  device
	}{{"bert", f.bert}, {"cara", f.cara}, {"erin", f.erin}} {
		resp := f.get("/libraries", reader.dev)
		items, raw := readLibraries(t, resp)
		if got := libraryNames(items); !slices.Equal(got, []string{"Music"}) {
			t.Errorf("%s list = %v", reader.name, got)
			continue
		}
		keys := []string{}
		for k := range raw[0] {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"availability", "canUpload", "id", "name", "published", "rights"}) {
			t.Errorf("%s item members = %v", reader.name, keys)
		}
		if b, _ := json.Marshal(raw); strings.Contains(string(b), musicRoot) {
			t.Errorf("%s answer names the root path: %s", reader.name, b)
		}
	}

	// Eligibility changes: bert loses his last target grant and is refused
	// on the next request; erin keeps hers through the user group.
	d.exec(`DELETE FROM room_grants WHERE room_id = $1`, room)
	checkAnswer(t, f.get("/libraries", f.bert), 403, errcode.Forbidden)
	readLibraries(t, f.get("/libraries", f.erin))
}
