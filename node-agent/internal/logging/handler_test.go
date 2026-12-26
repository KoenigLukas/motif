package logging

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

func newTestLogger(t *testing.T, level string) (*slog.Logger, *Sink, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	sink := NewSink()
	log, err := NewWithSink(&buf, level, "agent", sink)
	if err != nil {
		t.Fatal(err)
	}
	return log, sink, &buf
}

func onlyLine(t *testing.T, s *Sink) Line {
	t.Helper()
	ls := s.Recent(10)
	if len(ls) != 1 {
		t.Fatalf("lines %v, want one", ls)
	}
	return ls[0]
}

// Verifies: FR-OPS-013 (ADR 0075 point 5): a record becomes one line with
// the time in UTC, the contract's level and "message key=value"; standard
// output still gets the JSON record.
func TestHandlerFormatsLine(t *testing.T) {
	log, sink, buf := newTestLogger(t, "info")
	before := time.Now()
	log.Info("node api listening", "addr", "0.0.0.0:7443", "n", 3, "note", "two words", "empty", "")
	l := onlyLine(t, sink)
	want := `node api listening component=agent addr=0.0.0.0:7443 n=3 note="two words" empty=""`
	if l.Text != want {
		t.Errorf("text %q, want %q", l.Text, want)
	}
	if l.Level != common.Info {
		t.Errorf("level %q", l.Level)
	}
	if l.LoggedAt.Location() != time.UTC || l.LoggedAt.Before(before.Add(-time.Second)) {
		t.Errorf("loggedAt %v", l.LoggedAt)
	}
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil || rec["msg"] != "node api listening" || rec["component"] != "agent" {
		t.Errorf("stdout %q: %v", buf.String(), err)
	}
	if sink.Pending() != 1 {
		t.Errorf("pending %d, want 1", sink.Pending())
	}
	// The wire shape of NodeLogLine.
	raw, _ := json.Marshal(l)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if len(m) != 3 || m["level"] != "info" || m["text"] != want {
		t.Errorf("json %s", raw)
	}
	if _, err := time.Parse(time.RFC3339, m["loggedAt"].(string)); err != nil || !strings.HasSuffix(m["loggedAt"].(string), "Z") {
		t.Errorf("loggedAt %v is not RFC 3339 UTC: %v", m["loggedAt"], err)
	}
}

// Verifies: FR-OPS-013: slog levels map onto the LogLevel enum, and lines
// below the configured level go nowhere.
func TestHandlerLevels(t *testing.T) {
	sink := NewSink()
	log := slog.New(NewHandler(slog.DiscardHandler, slog.LevelDebug-4, sink))
	log.Log(t.Context(), slog.LevelDebug-4, "trace")
	log.Debug("d")
	log.Info("i")
	log.Log(t.Context(), slog.LevelInfo+2, "i2")
	log.Warn("w")
	log.Error("e")
	log.Log(t.Context(), slog.LevelError+4, "fatal")
	want := []common.LogLevel{common.Debug, common.Debug, common.Info, common.Info, common.Warning, common.Error, common.Error}
	got := sink.Recent(100)
	if len(got) != len(want) {
		t.Fatalf("lines %v", got)
	}
	for i, l := range got {
		if l.Level != want[i] {
			t.Errorf("line %d %q: level %q, want %q", i, l.Text, l.Level, want[i])
		}
	}
	for _, l := range got {
		if !l.Level.Valid() {
			t.Errorf("level %q not in the contract enum", l.Level)
		}
	}

	log, sink, buf := newTestLogger(t, "warn")
	log.Debug("d")
	log.Info("i")
	log.Warn("w")
	if n := len(sink.Recent(10)); n != 1 || sink.Pending() != 1 {
		t.Errorf("ring %d, queue %d lines, want 1 and 1", n, sink.Pending())
	}
	if strings.Count(buf.String(), "\n") != 1 {
		t.Errorf("stdout %q, want one record", buf.String())
	}
	// A record handed to Handle directly below the level is dropped too.
	h := log.Handler()
	_ = h.Handle(t.Context(), slog.NewRecord(time.Now(), slog.LevelInfo, "direct", 0))
	if sink.Pending() != 1 {
		t.Errorf("a direct Handle below the level was recorded")
	}
}

// Verifies: FEAT-053, client-api.yaml NodeLogLine.text maxLength 4096: text
// is cut at 4096 bytes, never inside a character, and stays valid UTF-8.
func TestHandlerTruncates(t *testing.T) {
	h := NewHandler(slog.DiscardHandler, slog.LevelInfo, NewSink())
	log := slog.New(h)
	log.Info(strings.Repeat("ä", 5000))
	log.Info("bad \xff byte")
	ls := h.sink.Recent(2)
	if len(ls[0].Text) != MaxTextBytes { // 2048 two-byte characters
		t.Errorf("bytes %d, want %d", len(ls[0].Text), MaxTextBytes)
	}
	if !utf8.ValidString(ls[1].Text) {
		t.Errorf("text %q is not valid UTF-8", ls[1].Text)
	}
	if c := ls[0].Cost(); c > 64<<10 {
		t.Errorf("a full line costs %d bytes", c)
	}
}

// Verifies: NFR-OPS-002: logging the node state, the pairing code, the
// credential and the node identity the way the agent does never puts the
// credential, the key or the code into a line.
func TestNoSecretsInLines(t *testing.T) {
	const planted = "cred-SECRET-4f1c9a"
	const code = "731942"
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	st := state.State{ServerURL: "https://srv:8443", SpeakerID: "s1", Credential: planted, Paired: true}
	log, sink, buf := newTestLogger(t, "debug")
	lc := log.With("component", "lifecycle")
	lc.Info("state loaded", "state", st)
	lc.Info("state ptr", "state", &st)
	lc.Info("pairing", "code", controlclient.Code{Code: code, ExpiresAt: time.Now()})
	lc.Info("new pairing code shown", "expiresAt", time.Now())
	lc.Info("credential", "credential", controlclient.Credential{Value: planted, SpeakerID: "s1"})
	lc.Info("identity", "identity", id, "key", id.Key, "fingerprint", id.Fingerprint())
	lc.Error("save state", "err", fmt.Errorf("saving %v", st))
	lc.Warn("formatted", "s", fmt.Sprintf("%+v %#v", st, controlclient.Code{Code: code}))
	lc.WithGroup("g").Info("grouped", slog.Any("st", st))

	db, err := id.Key.(*ecdsa.PrivateKey).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	d := new(big.Int).SetBytes(db)
	secrets := []string{planted, code, d.String(), hex.EncodeToString(db), "PRIVATE KEY"}
	lines := sink.Recent(100)
	if len(lines) != 9 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, l := range lines {
		for _, s := range secrets {
			if strings.Contains(l.Text, s) {
				t.Errorf("line %q contains a secret %q", l.Text, s)
			}
		}
	}
	shipped := sink.Take(1000, 64<<10)
	raw, _ := json.Marshal(shipped)
	for _, s := range secrets {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("the upload batch contains a secret %q", s)
		}
	}
	if !strings.Contains(lines[0].Text, "credentialSet=true") || !strings.Contains(lines[2].Text, "code.code=[redacted]") {
		t.Errorf("lines %q / %q do not show the redaction", lines[0].Text, lines[2].Text)
	}
	if !strings.Contains(lines[5].Text, "key=[redacted]") {
		t.Errorf("identity line %q", lines[5].Text)
	}
	_ = buf
}
