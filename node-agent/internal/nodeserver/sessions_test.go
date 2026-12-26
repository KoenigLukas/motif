package nodeserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

const (
	sessA     = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0001"
	sessB     = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0002"
	runtimeA  = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0010"
	mediaID   = "0123456789abcdef0123456789abcdef"
	stopPathA = "/sessions/" + sessA + "/stop"
)

func binding(sess string, inc int) map[string]any {
	return map[string]any{"sessionId": sess, "runtimeId": runtimeA, "incarnation": inc}
}

// prepareJSON is a valid prepareNodeSession body for sessA at incarnation
// 3 on analog, changed by mod.
func prepareJSON(mod func(body, transport map[string]any)) string {
	tr := map[string]any{
		"engine": "snapcast", "engineVersion": "0.31.0", "host": "10.0.0.2", "port": 1704,
		"mediaClientId": mediaID, "session": binding(sessA, 3),
	}
	body := map[string]any{
		"session": binding(sessA, 3), "role": "output", "sourceKind": "file",
		"outputId": "analog", "volume": 30, "transport": tr,
	}
	if mod != nil {
		mod(body, tr)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// blockedAuthority never grants: its renewals wait for their deadline, so
// a prepared session stays prepared and its media client never starts.
type blockedAuthority struct{}

func (blockedAuthority) RenewAuthority(ctx context.Context, _ string, _ common.SessionBinding) (controlclient.AuthorityGrant, error) {
	<-ctx.Done()
	return controlclient.AuthorityGrant{}, ctx.Err()
}

func (blockedAuthority) ReportSessionEvent(context.Context, string, common.SessionBinding, controlclient.SessionEvent) error {
	return nil
}

// withManager wires a real session.Manager over the options' settings,
// with the snapclient runner on a fake program, and the media client check.
func withManager(t *testing.T, o *Options) *session.Manager {
	t.Helper()
	return withManagerOver(t, o, mediatest.NewFakeStarter(), blockedAuthority{})
}

// withManagerOver is withManager with the fake program and the authority
// given. A faulted media client is not restarted within the test.
func withManagerOver(t *testing.T, o *Options, f *mediatest.FakeStarter, auth session.Authority) *session.Manager {
	t.Helper()
	sup := media.New(media.Config{
		Asound: usbDAC, Starter: f.Start, Version: mediatest.FakeVersion("snapclient v"+media.Version+"\n", nil),
	})
	m := session.New(session.Config{
		Runner: session.NewMediaRunner(sup), Authority: auth, Volumes: o.Settings,
		Credential: func() string { return "credential" },
		Timing:     session.Timing{RestartMin: time.Minute},
	})
	t.Cleanup(m.Close)
	o.Sessions = m
	o.CheckMediaClient = sup.CheckVersion
	o.TestMediaPath = sup.TestPath
	return m
}

func mustUUID(t *testing.T, s string) common.Id {
	t.Helper()
	id, err := parseID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// fakeSessions records calls and answers with the configured errors.
type fakeSessions struct {
	mu         sync.Mutex
	prepared   []session.Request
	stops      []*int
	volumes    []*common.SessionBinding
	prepareErr error
	stopErr    error
	volErr     error
	status     session.Status
	capture    bool // CaptureSupported
	answers    []answerCall
	answerErr  error
	controls   []nodeapi.BluetoothControl
	controlErr error
}

type answerCall struct {
	sessionID, attempt common.Id
	binding            common.SessionBinding
	accept             bool
}

func (f *fakeSessions) Prepare(req session.Request) (nodeapi.LocalSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepared = append(f.prepared, req)
	if f.prepareErr != nil {
		return nodeapi.LocalSession{}, f.prepareErr
	}
	return nodeapi.LocalSession{Session: req.Session, Role: req.Role, State: nodeapi.Prepared}, nil
}

// Repeat answers like Prepare when status holds req's session.
func (f *fakeSessions) Repeat(req session.Request) (nodeapi.LocalSession, bool, error) {
	l := f.Status().Local
	if l == nil || l.Session.SessionId != req.Session.SessionId || l.Session.RuntimeId != req.Session.RuntimeId {
		return nodeapi.LocalSession{}, false, nil
	}
	ls, err := f.Prepare(req)
	return ls, true, err
}

func (f *fakeSessions) Stop(_ common.Id, idle *int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, idle)
	return f.stopErr
}

func (f *fakeSessions) SetVolume(b *common.SessionBinding, level int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes = append(f.volumes, b)
	if f.volErr != nil {
		return 0, f.volErr
	}
	return level, nil
}

func (f *fakeSessions) CaptureSupported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.capture
}

func (f *fakeSessions) AnswerPairing(sessionID common.Id, b common.SessionBinding, attempt common.Id, accept bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, answerCall{sessionID: sessionID, binding: b, attempt: attempt, accept: accept})
	return f.answerErr
}

func (f *fakeSessions) ControlPlayback(_ context.Context, _ common.Id, _ common.SessionBinding, a nodeapi.BluetoothControl) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.controls = append(f.controls, a)
	return f.controlErr
}

func (f *fakeSessions) Holds() bool { return f.Status().Local != nil }

func (f *fakeSessions) Status() session.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeSessions) calls() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prepared), len(f.stops), len(f.volumes)
}

func withFake(f *fakeSessions, versionErr error) func(*Options) {
	return func(o *Options) {
		o.Sessions = f
		o.CheckMediaClient = func(context.Context) error { return versionErr }
	}
}

func problemOf(t *testing.T, raw []byte) string {
	t.Helper()
	e := decodeError(t, raw)
	if e.Error.Details == nil || e.Error.Details.Fields == nil || len(*e.Error.Details.Fields) == 0 {
		return ""
	}
	return (*e.Error.Details.Fields)[0].Problem
}

// Verifies: IR-AUDIO-002, FR-SEC-001: prepareNodeSession validates every
// field against the schema, transport included, and prepares nothing.
func TestPrepareValidation(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), withFake(f, nil))
	cases := []struct {
		name           string
		mod            func(b, tr map[string]any)
		field, problem string
	}{
		{"session missing", func(b, _ map[string]any) { delete(b, "session") }, "/session", "required"},
		{"session bad UUID", func(b, _ map[string]any) {
			b["session"] = map[string]any{"sessionId": "x", "runtimeId": runtimeA, "incarnation": 3}
		}, "/session/sessionId", "invalid_format"},
		{"role bad", func(b, _ map[string]any) { b["role"] = "both" }, "/role", "invalid_value"},
		{"role null", func(b, _ map[string]any) { b["role"] = nil }, "/role", "invalid_type"},
		{"source kind bad", func(b, _ map[string]any) { b["sourceKind"] = "radio" }, "/sourceKind", "invalid_value"},
		{"output bad", func(b, _ map[string]any) { b["outputId"] = "bad id!" }, "/outputId", "invalid_format"},
		{"volume high", func(b, _ map[string]any) { b["volume"] = 101 }, "/volume", "out_of_range"},
		{"volume fraction", func(b, _ map[string]any) { b["volume"] = 1.5 }, "/volume", "invalid_type"},
		{"unknown member", func(b, _ map[string]any) { b["extra"] = 1 }, "/extra", "unknown_member"},
		{"transport missing", func(b, _ map[string]any) { delete(b, "transport") }, "/transport", "required"},
		{"transport not an object", func(b, _ map[string]any) { b["transport"] = []int{} }, "/transport", "invalid_type"},
		{"transport unknown member", func(_, tr map[string]any) { tr["user"] = "root" }, "/transport/user", "unknown_member"},
		{"engine", func(_, tr map[string]any) { tr["engine"] = "airplay" }, "/transport/engine", "invalid_value"},
		{"engine version", func(_, tr map[string]any) { tr["engineVersion"] = "0.30.0" }, "/transport/engineVersion", "invalid_value"},
		{"host shell", func(_, tr map[string]any) { tr["host"] = "a;rm" }, "/transport/host", "invalid_format"},
		{"host IPv6", func(_, tr map[string]any) { tr["host"] = "fd00::2" }, "/transport/host", "unsupported_host"},
		{"host option", func(_, tr map[string]any) { tr["host"] = "-h" }, "/transport/host", "unsupported_host"},
		{"host leading dot", func(_, tr map[string]any) { tr["host"] = ".example" }, "/transport/host", "unsupported_host"},
		{"port zero", func(_, tr map[string]any) { tr["port"] = 0 }, "/transport/port", "out_of_range"},
		{"port missing", func(_, tr map[string]any) { delete(tr, "port") }, "/transport/port", "required"},
		{"media client ID upper case", func(_, tr map[string]any) { tr["mediaClientId"] = strings.ToUpper(mediaID) }, "/transport/mediaClientId", "invalid_format"},
		{"media client ID option", func(_, tr map[string]any) { tr["mediaClientId"] = "--user" }, "/transport/mediaClientId", "invalid_format"},
		{"transport session missing", func(_, tr map[string]any) { delete(tr, "session") }, "/transport/session", "required"},
		{"session mismatch: other session", func(_, tr map[string]any) { tr["session"] = binding(sessB, 3) }, "/transport/session", "session_mismatch"},
		{"session mismatch: other incarnation", func(_, tr map[string]any) { tr["session"] = binding(sessA, 4) }, "/transport/session", "session_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(tc.mod))
			wantError(t, code, raw, 400, codeValidationFailed, tc.field)
			if p := problemOf(t, raw); p != tc.problem {
				t.Errorf("problem %q, want %q (%s)", p, tc.problem, raw)
			}
		})
	}
	if n, _, _ := f.calls(); n != 0 {
		t.Errorf("%d prepares reached the session", n)
	}
}

// Verifies: FR-PLAY-008, NFR-PLAY-001, CON-AUDIO-001: the refusals of
// prepareNodeSession, each with nothing prepared, and the session's own
// refusals mapped to their codes.
func TestPrepareRefusals(t *testing.T) {
	t.Run("before the session", func(t *testing.T) {
		f := &fakeSessions{}
		h := startWith(t, pairedStatus(), withFake(f, nil))
		// A valid capture request (node-api.yaml 1.2.0) on a node without
		// a Bluetooth controller.
		code, raw := h.ctl(t, http.MethodPost, "/sessions", captureJSON(nil))
		wantError(t, code, raw, 400, codeRoleUnsupported, "")
		code, raw = h.ctl(t, http.MethodPost, "/sessions", prepareJSON(func(b, _ map[string]any) { b["outputId"] = "hdmi0" }))
		wantError(t, code, raw, 400, codeOutputUnknown, "")
		if n, _, _ := f.calls(); n != 0 {
			t.Errorf("%d prepares reached the session", n)
		}
	})
	t.Run("selected output missing", func(t *testing.T) {
		f := &fakeSessions{}
		h := startWith(t, pairedStatus(), func(o *Options) { withFake(f, nil)(o); o.Outputs = fstest.MapFS{} })
		code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
		wantError(t, code, raw, 409, codeOutputUnavailable, "")
		if n, _, _ := f.calls(); n != 0 {
			t.Errorf("%d prepares reached the session", n)
		}
	})
	t.Run("media client version", func(t *testing.T) {
		f := &fakeSessions{}
		h := startWith(t, pairedStatus(), withFake(f, errors.New("snapclient 0.30.0 found")))
		code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
		wantError(t, code, raw, 409, codeMediaClientVersion, "")
		if n, _, _ := f.calls(); n != 0 {
			t.Errorf("%d prepares reached the session", n)
		}
	})
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{session.ErrSpeakerBusy, 409, codeSpeakerBusy},
		{session.ErrStaleIncarnation, 409, codeStaleIncarnation},
		{session.ErrClosed, 500, codeInternalError},
	} {
		t.Run(tc.code, func(t *testing.T) {
			h := startWith(t, pairedStatus(), withFake(&fakeSessions{prepareErr: tc.err}, nil))
			code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
			wantError(t, code, raw, tc.status, tc.code, "")
		})
	}
}

// Verifies: FR-PLAY-008, NFR-AUDIO-006: a valid prepare hands the session
// the request's binding, role, level and media parameters on the requested
// output, and answers its LocalSession.
func TestPrepareSuccess(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), withFake(f, nil))
	code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(func(b, _ map[string]any) { b["outputId"] = "usb-1852-7022" }))
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	var ls nodeapi.LocalSession
	if err := json.Unmarshal(raw, &ls); err != nil || ls.State != nodeapi.Prepared || ls.Session.SessionId.String() != sessA {
		t.Fatalf("body %s: %v", raw, err)
	}
	f.mu.Lock()
	got := f.prepared[0]
	f.mu.Unlock()
	want := session.MediaParams{Host: "10.0.0.2", Port: 1704, MediaClientID: mediaID, OutputID: "usb-1852-7022"}
	if got.Media != want || got.Volume != 30 || got.Role != nodeapi.Output || got.Session.Incarnation != 3 {
		t.Errorf("request %+v", got)
	}
}

// Verifies: IR-AUDIO-002, IR-AUDIO-001, FR-SEC-001: a top-level member whose
// name differs from the schema's only in case is unknown_member, so it can
// neither replace a checked member (the decoder matches names
// case-insensitively, the last one winning) nor reach the session.
func TestInexactMembersRefused(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), withFake(f, nil))
	with := func(body, extra string) string { return strings.TrimSuffix(body, "}") + "," + extra + "}" }
	badBinding := `{"sessionId":"` + sessB + `","runtimeId":"` + runtimeA + `","incarnation":-1}`
	cases := []struct {
		name, path, body, field string
	}{
		{"prepare SESSION", "/sessions", with(prepareJSON(nil), `"SESSION":`+badBinding), "/SESSION"},
		{"prepare VOLUME", "/sessions", with(prepareJSON(nil), `"VOLUME":500`), "/VOLUME"},
		{"prepare Transport", "/sessions", with(prepareJSON(nil), `"Transport":{}`), "/Transport"},
		{"stop IdleVolume", stopPathA, `{"IdleVolume":500}`, "/IdleVolume"},
		{"volume Volume", "/volume", `{"volume":5,"Volume":500}`, "/Volume"},
		{"volume Session", "/volume", `{"volume":5,"Session":` + badBinding + `}`, "/Session"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := h.ctl(t, http.MethodPost, tc.path, tc.body)
			wantError(t, code, raw, 400, codeValidationFailed, tc.field)
			if p := problemOf(t, raw); p != "unknown_member" {
				t.Errorf("problem %q (%s)", p, raw)
			}
		})
	}
	if p, s, v := f.calls(); p+s+v != 0 {
		t.Errorf("calls reached the session: %d %d %d", p, s, v)
	}
}

// Verifies: FR-PLAY-002, FR-AUDIO-008, FR-AUDIO-009: stopNodeSession
// clears with or without idleVolume, validates it, and answers a failed
// cleanup with 500 cleanup_failed.
func TestStop(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), withFake(f, nil))
	for _, body := range []string{`{"idleVolume":20}`, ``, `{}`} {
		code, raw := h.ctl(t, http.MethodPost, stopPathA, body)
		if code != 200 || !strings.Contains(string(raw), `"result":"cleared"`) || !strings.Contains(string(raw), sessA) {
			t.Fatalf("%q: %d %s", body, code, raw)
		}
	}
	f.mu.Lock()
	if *f.stops[0] != 20 || f.stops[1] != nil || f.stops[2] != nil {
		t.Errorf("idle volumes %v", f.stops)
	}
	f.mu.Unlock()
	for body, problem := range map[string]string{`{"idleVolume":101}`: "out_of_range", `{"idleVolume":null}`: "invalid_type", `{"idleVolume":"x"}`: "invalid_type"} {
		code, raw := h.ctl(t, http.MethodPost, stopPathA, body)
		wantError(t, code, raw, 400, codeValidationFailed, "/idleVolume")
		if p := problemOf(t, raw); p != problem {
			t.Errorf("%s: problem %q", body, p)
		}
	}
	if _, n, _ := f.calls(); n != 3 {
		t.Errorf("%d stops, want 3", n)
	}
	f.stopErr = session.ErrCleanupFailed
	code, raw := h.ctl(t, http.MethodPost, stopPathA, ``)
	wantError(t, code, raw, 500, codeCleanupFailed, "")
	f.stopErr = errors.New("disk full")
	code, raw = h.ctl(t, http.MethodPost, stopPathA, ``)
	wantError(t, code, raw, 500, codeInternalError, "")
}

// Verifies: IR-AUDIO-001, FR-AUDIO-009: setNodeVolume maps the session's
// binding refusals and reports the applied level; status and volume agree.
func TestSessionVolumeAndStatus(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, pairedStatus(), withFake(f, nil))
	bind := `,"session":{"sessionId":"` + sessA + `","runtimeId":"` + runtimeA + `","incarnation":3}`
	code, raw := h.ctl(t, http.MethodPost, "/volume", `{"volume":55`+bind+`}`)
	if code != 200 || !strings.Contains(string(raw), `"volume":55`) {
		t.Fatalf("%d %s", code, raw)
	}
	f.mu.Lock()
	if b := f.volumes[0]; b == nil || b.SessionId.String() != sessA || b.Incarnation != 3 {
		t.Errorf("binding %+v", b)
	}
	f.mu.Unlock()
	for _, tc := range []struct {
		err  error
		code string
	}{
		{session.ErrSpeakerNotIdle, codeSpeakerNotIdle},
		{session.ErrSessionNotActive, codeSessionNotActive},
		{session.ErrStaleIncarnation, codeStaleIncarnation},
	} {
		f.volErr = tc.err
		code, raw = h.ctl(t, http.MethodPost, "/volume", `{"volume":5`+bind+`}`)
		wantError(t, code, raw, 409, tc.code, "")
	}

	rem := 12000
	f.mu.Lock()
	f.status = session.Status{Volume: 55, Local: &nodeapi.LocalSession{
		Session: common.SessionBinding{SessionId: mustUUID(t, sessA), RuntimeId: mustUUID(t, runtimeA), Incarnation: 3},
		Role:    nodeapi.Output, State: nodeapi.Playing, AuthorityRemainingMs: &rem,
	}}
	f.mu.Unlock()
	_, raw = h.ctl(t, http.MethodGet, "/status", "")
	var st nodeapi.NodeStatus
	if err := json.Unmarshal(raw, &st); err != nil || st.Volume != 55 || st.LocalSession == nil ||
		st.LocalSession.State != nodeapi.Playing || *st.LocalSession.AuthorityRemainingMs != 12000 {
		t.Fatalf("status %s: %v", raw, err)
	}
	_, raw = h.ctl(t, http.MethodGet, "/volume", "")
	if !strings.Contains(string(raw), `"volume":55`) {
		t.Errorf("volume %s", raw)
	}
}

// Verifies: FR-PLAY-002, FR-AUDIO-005, FR-AUDIO-009, NFR-PLAY-001: the
// session operations through the real session.Manager: prepare holds the
// session muted, a second session is busy, the volume follows the binding
// rules without touching the saved volume, and stop restores idleVolume.
func TestSessionsThroughManager(t *testing.T) {
	h := startWith(t, pairedStatus(), func(o *Options) { withManager(t, o) })
	code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
	if code != 200 || !strings.Contains(string(raw), `"state":"prepared"`) {
		t.Fatalf("prepare: %d %s", code, raw)
	}
	code, raw = h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
	if code != 200 {
		t.Fatalf("repeat: %d %s", code, raw)
	}
	other := prepareJSON(func(b, tr map[string]any) { b["session"] = binding(sessB, 1); tr["session"] = binding(sessB, 1) })
	code, raw = h.ctl(t, http.MethodPost, "/sessions", other)
	wantError(t, code, raw, 409, codeSpeakerBusy, "")
	stale := prepareJSON(func(b, tr map[string]any) { b["session"] = binding(sessA, 2); tr["session"] = binding(sessA, 2) })
	code, raw = h.ctl(t, http.MethodPost, "/sessions", stale)
	wantError(t, code, raw, 409, codeStaleIncarnation, "")

	_, raw = h.ctl(t, http.MethodGet, "/status", "")
	if !strings.Contains(string(raw), `"state":"prepared"`) || !strings.Contains(string(raw), `"volume":30`) {
		t.Fatalf("status: %s", raw)
	}
	code, raw = h.ctl(t, http.MethodPost, "/volume", `{"volume":55}`)
	wantError(t, code, raw, 409, codeSpeakerNotIdle, "")
	bind := `,"session":{"sessionId":"` + sessA + `","runtimeId":"` + runtimeA + `","incarnation":3}`
	code, raw = h.ctl(t, http.MethodPost, "/volume", `{"volume":55`+bind+`}`)
	if code != 200 || !strings.Contains(string(raw), `"volume":55`) {
		t.Fatalf("session volume: %d %s", code, raw)
	}
	_, raw = h.ctl(t, http.MethodGet, "/volume", "")
	if !strings.Contains(string(raw), `"volume":55`) {
		t.Errorf("volume in the session: %s", raw)
	}
	code, raw = h.ctl(t, http.MethodPut, "/outputs/selected", `{"outputId":"usb-1852-7022"}`)
	wantError(t, code, raw, 409, codeSpeakerNotIdle, "")

	code, raw = h.ctl(t, http.MethodPost, stopPathA, `{"idleVolume":20}`)
	if code != 200 {
		t.Fatalf("stop: %d %s", code, raw)
	}
	_, raw = h.ctl(t, http.MethodGet, "/status", "")
	if !strings.Contains(string(raw), `"localSession":null`) || !strings.Contains(string(raw), `"volume":20`) {
		t.Fatalf("status after stop: %s", raw)
	}
	code, raw = h.ctl(t, http.MethodPost, stopPathA, ``)
	if code != 200 || !strings.Contains(string(raw), `"result":"cleared"`) {
		t.Fatalf("repeated stop: %d %s", code, raw)
	}
	// Idle again: a binding is refused, a plain level is saved.
	code, raw = h.ctl(t, http.MethodPost, "/volume", `{"volume":45`+bind+`}`)
	wantError(t, code, raw, 409, codeSessionNotActive, "")
}

// Verifies: NFR-PLAY-001, NFR-AUDIO-006 (ADR 0078 point 8): no session
// survives an agent restart: getNodeStatus of the new agent reports
// localSession null, and a prepare for the original session holds it
// prepared, muted, until a grant.
func TestRestartReportsNoLocalSession(t *testing.T) {
	var store *settings.Store
	var first *session.Manager
	before := startWith(t, pairedStatus(), func(o *Options) {
		store = o.Settings
		first = withManager(t, o)
	})
	if code, raw := before.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil)); code != 200 {
		t.Fatalf("prepare: %d %s", code, raw)
	}
	first.Close() // the agent stops

	h := startWith(t, pairedStatus(), func(o *Options) { o.Settings = store; withManager(t, o) })
	_, raw := h.ctl(t, http.MethodGet, "/status", "")
	if !strings.Contains(string(raw), `"localSession":null`) {
		t.Fatalf("status after restart: %s", raw)
	}
	rejoin := prepareJSON(func(b, tr map[string]any) { b["session"] = binding(sessA, 4); tr["session"] = binding(sessA, 4) })
	code, raw := h.ctl(t, http.MethodPost, "/sessions", rejoin)
	if code != 200 || !strings.Contains(string(raw), `"state":"prepared"`) {
		t.Fatalf("prepare after restart: %d %s", code, raw)
	}
	_, raw = h.ctl(t, http.MethodGet, "/status", "")
	if !strings.Contains(string(raw), `"state":"prepared"`) || strings.Contains(string(raw), "authorityRemainingMs") {
		t.Fatalf("status after the rejoin's prepare: %s", raw)
	}
}

// Verifies: NFR-PERM-001: the session operations refuse an unpaired node
// and a foreign key.
func TestSessionOperationsDenied(t *testing.T) {
	f := &fakeSessions{}
	h := startWith(t, Status{SpeakerID: testSpeakerID, PinnedControllerFingerprint: "pinned"}, withFake(f, nil))
	code, raw := h.ctl(t, http.MethodPost, "/sessions", prepareJSON(nil))
	wantError(t, code, raw, 403, codeForbidden, "")
	code, raw = h.ctl(t, http.MethodPost, stopPathA, ``)
	wantError(t, code, raw, 403, codeForbidden, "")
	code, raw = h.do(t, h.client(mustIdentity(t).TLSCertificate()), http.MethodPost, "/sessions", "application/json", []byte(prepareJSON(nil)))
	if code != 401 {
		t.Fatalf("foreign key: %d %s", code, raw)
	}
	if p, s, v := f.calls(); p+s+v != 0 {
		t.Errorf("calls reached the session: %d %d %d", p, s, v)
	}
}
