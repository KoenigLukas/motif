//go:build e2e

package e2e

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
)

// entryNames returns the names of the browse entries of the given type in
// answer order.
func entryNames(a answer, typ string) []string {
	var out []string
	raw, _ := a.body["entries"].([]any)
	for _, r := range raw {
		m, _ := r.(map[string]any)
		if m["type"] == typ {
			out = append(out, m["name"].(string)) //nolint:forcetypeassert // contract shape
		}
	}
	return out
}

// entryByName returns the entry of a browse answer with this name.
func entryByName(t *testing.T, a answer, name string) map[string]any {
	t.Helper()
	raw, _ := a.body["entries"].([]any)
	for _, r := range raw {
		if m, _ := r.(map[string]any); m["name"] == name {
			return m
		}
	}
	t.Fatalf("browse answer %v has no entry %q", a.body, name)
	return nil
}

// sendRaw sends body as the raw request body with the given Content-Type
// (uploadLibraryFile, the one non-JSON operation) and decodes the answer.
func (b *browser) sendRaw(method, path, contentType string, body []byte) answer {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), method, "https://localhost/api/v1"+path, bytes.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", b.origin)
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, header: resp.Header}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &a.body); err != nil {
			b.t.Fatalf("%s %s: answer %d is not JSON: %q", method, path, resp.StatusCode, raw)
		}
	}
	return a
}

// uploadWAV is a 44.1 kHz 16-bit stereo PCM WAV with a few silent samples.
func uploadWAV() []byte {
	le32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	le16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	samples := make([]byte, 4*64)
	fmtChunk := slices.Concat([]byte("fmt "), le32(16), le16(1), le16(2), le32(44100), le32(44100*4), le16(4), le16(16))
	data := slices.Concat([]byte("data"), le32(uint32(len(samples))), samples)                                    //nolint:gosec // small test sizes
	return slices.Concat([]byte("RIFF"), le32(uint32(4+len(fmtChunk)+len(data))), []byte("WAVE"), fmtChunk, data) //nolint:gosec // small test sizes
}

// Verifies: FR-AUDIO-018 (upload audio and a folder image into a
// server-created library through the real stack: raw octet-stream body,
// 201 with the role, listed by browse; a JSON body is refused),
// FR-AUDIO-019 (create a folder; remove a file, the folder image and the
// emptied folder; a folder with entries is refused), FR-AUDIO-021 (an image
// named cover.png is the folder image), NFR-SEC-001 (the upload exception
// to the JSON and 1 MiB rules) against the real server image and its
// library-data volume; FR-APP-016 (the listing names the title and artist
// tags of the fixture library's tagged FLAC, ADR 0096)
func TestLibraryUploadBrowseDeleteThroughTheStack(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	// The fixture library the stack mounts read-only (compose.sim.yaml).
	fx := f.admin.send("POST", "/libraries", map[string]any{"name": "Fixture", "kind": "server_folder", "rootPath": "/srv/motif-library/Album"}, nil)
	f.admin.want(fx, 201, "", "createLibrary on the fixture library")
	album := f.admin.send("GET", "/libraries/"+fx.str("id")+"/items", nil, nil)
	f.admin.want(album, 200, "", "browseLibrary of the fixture library")
	if e := entryByName(t, album, "02-second.flac"); e["title"] != "Second Light" || e["artist"] != "The Fixture Band" {
		t.Errorf("entry 02-second.flac = %v, want title Second Light and artist The Fixture Band", e)
	}
	if e := entryByName(t, album, "01-first.wav"); e["title"] != nil || e["artist"] != nil {
		t.Errorf("entry 01-first.wav = %v, want no title or artist", e)
	}
	f.admin.want(f.admin.send("DELETE", "/libraries/"+fx.str("id"), nil, nil), 204, "", "deleteLibrary of the fixture library")

	cr := f.admin.send("POST", "/libraries", map[string]any{"name": "Uploads", "kind": "server_folder"}, nil)
	f.admin.want(cr, 201, "", "createLibrary without rootPath")
	libID := cr.str("id")
	if cr.body["serverCreated"] != true || cr.body["writable"] != true || cr.body["canUpload"] != true {
		t.Fatalf("createLibrary answered %v, want a writable server-created library", cr.body)
	}
	files := "/libraries/" + libID + "/files?name="

	up := f.admin.sendRaw("POST", files+"song.wav", "application/octet-stream", uploadWAV())
	f.admin.want(up, 201, "", "uploadLibraryFile audio")
	if up.str("role") != "audio" || up.str("name") != "song.wav" {
		t.Errorf("upload answered %v, want role audio", up.body)
	}
	songID := up.str("itemId")
	f.admin.want(f.admin.sendRaw("POST", files+"song.wav", "application/octet-stream", uploadWAV()), 409, "name_taken", "uploadLibraryFile duplicate")
	f.admin.want(f.admin.sendRaw("POST", files+"other.wav", "application/json", uploadWAV()), 400, "invalid_content_type", "uploadLibraryFile with a JSON content type")

	folder := f.admin.send("POST", "/libraries/"+libID+"/folders", map[string]any{"parentFolderId": nil, "name": "Album"}, nil)
	f.admin.want(folder, 201, "", "createLibraryFolder")
	albumID := folder.str("itemId")
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 64)...)
	cover := f.admin.sendRaw("POST", "/libraries/"+libID+"/files?folderId="+albumID+"&name=cover.png", "application/octet-stream", png)
	f.admin.want(cover, 201, "", "uploadLibraryFile folder image")
	if cover.str("role") != "cover" {
		t.Errorf("cover upload answered %v, want role cover", cover.body)
	}

	root := f.admin.send("GET", "/libraries/"+libID+"/items", nil, nil)
	f.admin.want(root, 200, "", "browseLibrary after the uploads")
	if got := entryNames(root, "folder"); !slices.Equal(got, []string{"Album"}) {
		t.Errorf("root folders = %v, want [Album]", got)
	}
	if song := entryByName(t, root, "song.wav"); song["itemId"] != songID || song["supported"] != true {
		t.Errorf("root entry song.wav = %v, want the uploaded, supported file", song)
	}

	itemPath := "/libraries/" + libID + "/items/"
	f.admin.want(f.admin.send("DELETE", itemPath+songID, nil, nil), 204, "", "deleteLibraryItem file")
	f.admin.want(f.admin.send("DELETE", itemPath+albumID, nil, nil), 400, "validation_failed", "deleteLibraryItem of a folder with entries")
	f.admin.want(f.admin.send("DELETE", itemPath+cover.str("itemId"), nil, nil), 204, "", "deleteLibraryItem folder image")
	f.admin.want(f.admin.send("DELETE", itemPath+albumID, nil, nil), 204, "", "deleteLibraryItem empty folder")
	after := f.admin.send("GET", "/libraries/"+libID+"/items", nil, nil)
	f.admin.want(after, 200, "", "browseLibrary after the removals")
	if raw, _ := after.body["entries"].([]any); len(raw) != 0 {
		t.Errorf("entries after the removals = %v, want none", after.body["entries"])
	}
	f.admin.want(f.admin.send("DELETE", "/libraries/"+libID+"?deleteFiles=true", nil, nil), 204, "", "deleteLibrary with its files")
}
