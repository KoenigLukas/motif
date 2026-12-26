package nodeserver

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

func (h *harness) ctl(t *testing.T, method, path string, body string) (int, []byte) {
	t.Helper()
	var b []byte
	ct := ""
	if body != "" {
		b, ct = []byte(body), "application/json"
	}
	return h.do(t, h.client(h.controller.TLSCertificate()), method, path, ct, b)
}

func pairedStatus() Status {
	return Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"}
}

func wantError(t *testing.T, code int, raw []byte, status int, errCode, field string) {
	t.Helper()
	if code != status {
		t.Fatalf("status %d %s, want %d", code, raw, status)
	}
	e := decodeError(t, raw)
	if e.Error.Code != errCode {
		t.Errorf("code %q, want %q", e.Error.Code, errCode)
	}
	if e.Error.Details == nil || e.Error.Details.SpeakerIds == nil {
		t.Errorf("body %s does not name the speaker", raw)
	}
	if field != "" && (e.Error.Details == nil || e.Error.Details.Fields == nil || (*e.Error.Details.Fields)[0].Field != field) {
		t.Errorf("body %s does not name field %s", raw, field)
	}
}

// Verifies: FR-PLAY-008, IR-PLAY-002: listNodeOutputs and selectNodeOutput.
func TestOutputs(t *testing.T) {
	dir := t.TempDir()
	with := func(o *Options) { o.Settings = settings.Open(dir, nil) }
	h := startWith(t, pairedStatus(), with)
	code, raw := h.ctl(t, http.MethodGet, "/outputs", "")
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	var list nodeapi.NodeOutputs
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Outputs) != 2 || *list.SelectedOutputId != "analog" {
		t.Fatalf("list %s: %v", raw, err)
	}
	code, raw = h.ctl(t, http.MethodPut, "/outputs/selected", `{"outputId":"usb-1852-7022"}`)
	if code != 200 || !strings.Contains(string(raw), `"selectedOutputId":"usb-1852-7022"`) {
		t.Fatalf("select: %d %s", code, raw)
	}
	// The selection survives a new Server over the same state directory.
	h2 := startWith(t, pairedStatus(), with)
	_, raw = h2.ctl(t, http.MethodGet, "/status", "")
	if !strings.Contains(string(raw), `"selectedOutputId":"usb-1852-7022"`) {
		t.Errorf("status after restart: %s", raw)
	}
	// Selected but no longer listed: still reported.
	h3 := startWith(t, pairedStatus(), func(o *Options) { with(o); o.Outputs = fstest.MapFS{} })
	_, raw = h3.ctl(t, http.MethodGet, "/outputs", "")
	if !strings.Contains(string(raw), `"outputs":[]`) || !strings.Contains(string(raw), `"selectedOutputId":"usb-1852-7022"`) {
		t.Errorf("unlisted selection: %s", raw)
	}
}

// Verifies: FR-AUDIO-005, DR-AUDIO-001: idle volume is stored and survives restarts.
func TestVolume(t *testing.T) {
	dir := t.TempDir()
	with := func(o *Options) { o.Settings = settings.Open(dir, nil) }
	h := startWith(t, pairedStatus(), with)
	code, raw := h.ctl(t, http.MethodPost, "/volume", `{"volume":35}`)
	if code != 200 || !strings.Contains(string(raw), `"volume":35`) {
		t.Fatalf("%d %s", code, raw)
	}
	h2 := startWith(t, pairedStatus(), with)
	for _, p := range []string{"/volume", "/status"} {
		_, raw = h2.ctl(t, http.MethodGet, p, "")
		if !strings.Contains(string(raw), `"volume":35`) {
			t.Errorf("%s after restart: %s", p, raw)
		}
	}
	_, raw = h2.ctl(t, http.MethodPost, "/volume", `{"volume":0}`)
	if !strings.Contains(string(raw), `"volume":0`) {
		t.Errorf("zero: %s", raw)
	}
}
