//go:build integration

package httpapi

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
)

// uploadNodeLogs and getSpeakerLogs through the real stacks over TLS, with
// every request and response validated against the contracts, against real
// PostgreSQL and real files.
//
// Verifies: FR-OPS-012 (lines in a per-speaker file), FR-OPS-013 (accepted
// only with the node's credential, attributed to the sending speaker, an
// error status for a submission not stored), FR-OPS-014 (limits stay the
// router's), FR-APP-015 (administrators read the newest lines, newest last;
// unknown or pending speaker 404; limit bounds), NFR-OPS-002 and NFR-SEC-004
// (secret-looking values are redacted before they are written),
// NFR-AUTH-003 (no credential in the answer), NFR-SEC-001 (denial cases)
func TestSpeakerLogsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	dir := filepath.Join(t.TempDir(), "speaker-logs")
	store, err := speakerlogs.Open(speakerlogs.Options{Directory: dir, MaxFileMiB: 1, KeptFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.app.speakerLogs = store

	keyed := f.keyed
	d := speakerDB{t: t, pool: f.pool, keyed: keyed}
	certs := newNodeCerts(t)
	adopted := d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	other := d.speaker(certs.other, "adopted", "Office", "other-credential")
	pending := d.speaker(certs.pending, "pending", "Pending 1", "")
	adoptedID, otherID := uuid.UUID(adopted.Bytes), uuid.UUID(other.Bytes)

	nf := &nodeFixture{}
	nf.handler = NewClient(ClientOptions{Pool: f.pool, Keyed: keyed, SpeakerLogs: store})
	nf.srv, nf.c = tlsServer(t, nf.handler, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	upload := nf.srv.URL + "/client/v1/logs"
	post := func(cert *tls.Certificate, credential, body string) *http.Response {
		c := nf.c
		if cert != nil {
			c = nf.as(t, *cert)
		}
		return do(t, c, http.MethodPost, upload, body, jsonBearer(credential))
	}

	// Denial cases: nothing is stored.
	one := `{"lines":[{"level":"info","text":"x"}]}`
	checkAnswer(t, post(nil, testCredential, one), 401, errcode.Unauthenticated)
	checkAnswer(t, post(&certs.adopted, "wrong", one), 401, errcode.Unauthenticated)
	checkAnswer(t, post(&certs.pending, testCredential, one), 401, errcode.Unauthenticated)
	checkAnswer(t, post(&certs.unknown, testCredential, one), 401, errcode.Unauthenticated)
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("denied uploads created files: %v", entries)
	}
	// A body the contract refuses stores nothing (client sends it unvalidated).
	loose := nf.as(t, certs.adopted)
	loose.Transport.(*contracttest.CheckedTransport).Check = contracttest.Answers
	for _, bad := range []string{
		`{"lines":[]}`,
		`{"lines":[{"level":"loud","text":"x"}]}`,
		`{"lines":[{"level":"info","text":""}]}`,
		`{"lines":[{"level":"info","text":"x"}],"extra":1}`,
	} {
		resp := do(t, loose, http.MethodPost, upload, bad, jsonBearer(testCredential))
		if resp.StatusCode != 400 {
			t.Errorf("%s: status %d, want 400", bad, resp.StatusCode)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("refused uploads created files: %v", entries)
	}

	// Valid uploads, with secret-looking values in them.
	before := time.Now().Add(-time.Second)
	resp := post(&certs.adopted, testCredential, `{"lines":[
		{"level":"info","loggedAt":"2001-01-01T00:00:00Z","text":"node started"},
		{"level":"warning","text":"login password=hunter2-secret ok"},
		{"level":"error","text":"Authorization: Bearer c2VjcmV0LWNyZWRlbnRpYWw refused"}]}`)
	checkAnswer(t, resp, 204, "")
	checkAnswer(t, post(&certs.adopted, testCredential, `{"lines":[{"level":"debug","text":"pairing code 7KQ2-M9XD"},{"level":"info","text":"last line"}]}`), 204, "")
	checkAnswer(t, post(&certs.other, "other-credential", `{"lines":[{"level":"info","text":"other speaker line"}]}`), 204, "")
	if _, err := os.Stat(filepath.Join(dir, adoptedID.String()+".log")); err != nil {
		t.Errorf("no file named by the speaker ID: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, adoptedID.String()+".log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter2-secret", "c2VjcmV0LWNyZWRlbnRpYWw", "7KQ2-M9XD", testCredential} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("stored file contains %q", secret)
		}
	}

	// Administrators read them.
	f.account("anna", "anna password", true, nil)
	f.account("bert", "bert password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	bert, _ := f.signIn("bert", "bert password", "")
	logsOf := func(id fmt.Stringer, query string) string { return "/speakers/" + id.String() + "/logs" + query }

	resp = f.get(logsOf(adoptedID, ""), anna)
	checkAnswer(t, resp, 200, "")
	body, _ := io.ReadAll(resp.Body)
	noSecretFields(t, body)
	var got appapi.SpeakerLogLines
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.SpeakerId != adoptedID || len(got.Lines) != 5 {
		t.Fatalf("answer = %s", body)
	}
	var texts []string
	for _, l := range got.Lines {
		texts = append(texts, l.Text)
		if l.ReceivedAt.Before(before) || l.ReceivedAt.After(time.Now().Add(time.Second)) {
			t.Errorf("receivedAt %s is not the server's receive time", l.ReceivedAt)
		}
	}
	if texts[0] != "node started" || texts[4] != "last line" || got.Lines[1].Level != "warning" || !strings.Contains(texts[1], "password="+speakerlogs.Redacted) {
		t.Errorf("lines (oldest first) = %q levels %v", texts, got.Lines)
	}
	if strings.Contains(string(body), "hunter2") || strings.Contains(string(body), "7KQ2") {
		t.Errorf("answer carries a secret: %s", body)
	}

	// limit keeps the newest lines, still newest last.
	resp = f.get(logsOf(adoptedID, "?limit=2"), anna)
	checkAnswer(t, resp, 200, "")
	var two appapi.SpeakerLogLines
	if err := json.NewDecoder(resp.Body).Decode(&two); err != nil {
		t.Fatal(err)
	}
	if len(two.Lines) != 2 || two.Lines[1].Text != "last line" {
		t.Errorf("limit=2 answer = %+v", two.Lines)
	}
	// The other speaker has only its own line; an adopted speaker without
	// uploads has an empty list.
	resp = f.get(logsOf(otherID, ""), anna)
	checkAnswer(t, resp, 200, "")
	var o appapi.SpeakerLogLines
	_ = json.NewDecoder(resp.Body).Decode(&o)
	if len(o.Lines) != 1 || o.Lines[0].Text != "other speaker line" {
		t.Errorf("other speaker's lines = %+v", o.Lines)
	}
	quiet := d.speaker(newNodeCerts(t).adopted, "adopted", "Hall", testCredential)
	resp = f.get(logsOf(uuid.UUID(quiet.Bytes), ""), anna)
	checkAnswer(t, resp, 200, "")
	var empty appapi.SpeakerLogLines
	_ = json.NewDecoder(resp.Body).Decode(&empty)
	if empty.Lines == nil || len(empty.Lines) != 0 {
		t.Errorf("a speaker without uploads = %+v, want an empty list", empty.Lines)
	}

	// Denial and error cases of getSpeakerLogs.
	checkAnswer(t, f.get(logsOf(adoptedID, ""), bert), 403, errcode.Forbidden)
	checkAnswer(t, f.get(logsOf(adoptedID, ""), device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get(logsOf(uuid.New(), ""), anna), 404, errcode.NotFound)
	checkAnswer(t, f.get(logsOf(uuid.UUID(pending.Bytes), ""), anna), 404, errcode.NotFound)
	for _, q := range []string{"?limit=0", "?limit=1001", "?limit=x"} {
		check400(t, do(t, f.loose, "GET", f.srv.URL+"/api/v1"+logsOf(adoptedID, q), "", cookie(access(anna.access))), errcode.InvalidRequest, errcode.ValidationFailed)
	}

	// The text limit counts characters, not bytes: 4096 two-byte characters
	// are stored, 4097 are refused.
	wideCert := newNodeCerts(t).adopted
	wide := d.speaker(wideCert, "adopted", "Wide", testCredential)
	wc := nf.as(t, wideCert)
	wc.Transport.(*contracttest.CheckedTransport).Check = contracttest.Answers
	line := func(n int) string { return `{"lines":[{"level":"info","text":"` + strings.Repeat("é", n) + `"}]}` }
	checkAnswer(t, do(t, wc, http.MethodPost, upload, line(4096), jsonBearer(testCredential)), 204, "")
	if r := do(t, wc, http.MethodPost, upload, line(4097), jsonBearer(testCredential)); r.StatusCode != 400 {
		t.Errorf("4097 characters: status %d, want 400", r.StatusCode)
	}
	resp = f.get(logsOf(uuid.UUID(wide.Bytes), ""), anna)
	checkAnswer(t, resp, 200, "")
	var w appapi.SpeakerLogLines
	_ = json.NewDecoder(resp.Body).Decode(&w)
	if len(w.Lines) != 1 || len([]rune(w.Lines[0].Text)) != 4096 {
		t.Errorf("wide speaker lines = %d", len(w.Lines))
	}

	// A submission that cannot be stored answers an error status and stores
	// nothing: the store's directory is replaced by a file.
	brokenDir := filepath.Join(t.TempDir(), "gone")
	broken, err := speakerlogs.Open(speakerlogs.Options{Directory: brokenDir, MaxFileMiB: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broken.Close() })
	if err := os.RemoveAll(brokenDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brokenDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bf := &nodeFixture{}
	bf.handler = NewClient(ClientOptions{Pool: f.pool, Keyed: keyed, SpeakerLogs: broken})
	bf.srv, bf.c = tlsServer(t, bf.handler, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	r := do(t, bf.as(t, certs.adopted), http.MethodPost, bf.srv.URL+"/client/v1/logs", one, jsonBearer(testCredential))
	if r.StatusCode != 500 {
		t.Fatalf("unstorable upload: status %d, want 500", r.StatusCode)
	}
	if e := decodeEnvelope(t, r); e.Error.Code != string(errcode.InternalError) {
		t.Errorf("unstorable upload: envelope %+v", e)
	}
	if st, err := os.Stat(brokenDir); err != nil || st.IsDir() {
		t.Errorf("an unstorable upload changed the blocked path: %v %v", st, err)
	}
}
