//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

const (
	accessCookie  = "__Host-motif_access"
	refreshCookie = "__Host-motif_refresh"
)

// ptyOutput collects what a process writes to its pseudo-terminal.
type ptyOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *ptyOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *ptyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// runOnTerminal runs a command with a pseudo-terminal as its standard input
// and output (what `docker compose exec` needs for a terminal in the
// container), answers each prompt in turn with its line, and returns the
// complete output and the exit status. A prompt that does not appear fails the
// test.
func runOnTerminal(t *testing.T, cmd *exec.Cmd, prompts []string, answers []string) (string, int) {
	t.Helper()
	master, err := pty.Start(cmd)
	if errors.Is(err, pty.ErrUnsupported) {
		t.Skipf("needs a Unix pseudo-terminal: %v", err)
	}
	if err != nil {
		t.Fatalf("start %v on a pseudo-terminal: %v", cmd.Args, err)
	}
	defer func() { _ = master.Close() }()
	out := &ptyOutput{}
	copied := make(chan struct{})
	go func() { // ends with EIO when the child closes the terminal
		_, _ = io.Copy(out, master)
		close(copied)
	}()
	seen := 0
	for i, prompt := range prompts {
		deadline := time.Now().Add(60 * time.Second)
		for !strings.Contains(out.String()[seen:], prompt) {
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatalf("prompt %q never appeared; output so far:\n%s", prompt, out.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
		seen = len(out.String())
		if _, err := master.WriteString(answers[i] + "\n"); err != nil {
			t.Fatalf("answer %q: %v", prompt, err)
		}
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	select {
	case err = <-waitErr:
	case <-time.After(120 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("command did not end; output:\n%s", out.String())
	}
	select {
	case <-copied:
	case <-time.After(5 * time.Second):
	}
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !asExit(err, &exit) {
			t.Fatalf("wait: %v", err)
		}
		code = exit.ExitCode()
	}
	return out.String(), code
}

// trustingClient trusts exactly the browser certificate of the secrets folder
// as a root, with normal name verification against "localhost", and dials the
// published port on the loopback address. It keeps cookies in its own jar.
func trustingClient(t *testing.T, secretsDir string, port int) *http.Client {
	t.Helper()
	cert, err := keys.ReadCertificate("browser", filepath.Join(secretsDir, keys.BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Jar:     jar,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: "localhost"},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+strconv.Itoa(port))
			},
		},
	}
}

// browser is one signed-in or signed-out user agent of the test.
type browser struct {
	t      *testing.T
	client *http.Client
	origin string // sent as Origin on every request unless overridden
	token  string // a device token, sent as Authorization: Bearer when set

	// What the browser last saw of its credentials, kept only to diagnose an
	// early access_expired (BUG-039): the client clock at the last sign-in,
	// and the client clock and the server's Date header when the server last
	// set the access cookie.
	signedInAt      time.Time
	accessSetAt     time.Time
	accessSetDate   string
	accessSetMaxAge int
}

type answer struct {
	status int
	body   map[string]any
	header http.Header
}

// code returns the error code of an error answer.
func (a answer) code() string {
	e, _ := a.body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func (a answer) str(key string) string {
	s, _ := a.body[key].(string)
	return s
}

// send performs one App API request; body may be nil. A nil origin sends the
// browser's own origin. Like the web interface (IR-AUTH-002), an answer of
// 401 access_expired outside /auth/ makes the browser refresh its session once
// and repeat the request, so a test that runs longer than the access lifetime
// keeps its sign-in (BUG-015). A refresh that fails leaves the 401 as the
// answer.
func (b *browser) send(method, path string, body any, origin *string) answer {
	b.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			b.t.Fatal(err)
		}
	}
	a := b.exchange(method, path, raw, origin)
	if a.status == http.StatusUnauthorized && a.code() == "access_expired" && !strings.HasPrefix(path, "/auth/") {
		b.logAccessExpired(method, path, a)
		if r := b.exchange("POST", "/auth/refresh", nil, nil); r.status == http.StatusNoContent {
			b.t.Logf("%s %s: the access credential expired; refreshed the session and repeated the request", method, path)
			a = b.exchange(method, path, raw, origin)
		}
	}
	return a
}

// exchange performs one App API request with the encoded JSON body raw (nil
// for none) and decodes the answer.
func (b *browser) exchange(method, path string, raw []byte, origin *string) answer {
	b.t.Helper()
	var rd io.Reader
	if raw != nil {
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(b.t.Context(), method, "https://localhost/api/v1"+path, rd)
	if err != nil {
		b.t.Fatal(err)
	}
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	o := b.origin
	if origin != nil {
		o = *origin
	}
	req.Header.Set("Origin", o)
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, header: resp.Header}
	b.noteCredentials(path, resp)
	if len(bytes.TrimSpace(got)) > 0 {
		if err := json.Unmarshal(got, &a.body); err != nil {
			b.t.Fatalf("%s %s: answer %d is not JSON: %q", method, path, resp.StatusCode, got)
		}
	}
	return a
}

// noteCredentials records when the server set the access cookie and when the
// browser signed in, for logAccessExpired.
func (b *browser) noteCredentials(path string, resp *http.Response) {
	now := time.Now()
	if resp.StatusCode/100 == 2 && (path == "/auth/login" || path == "/auth/signup") {
		b.signedInAt = now
	}
	for _, c := range resp.Cookies() {
		if c.Name == accessCookie && c.Value != "" {
			b.accessSetAt = now
			b.accessSetDate = resp.Header.Get("Date")
			b.accessSetMaxAge = c.MaxAge
		}
	}
}

// logAccessExpired logs what a 401 access_expired answer and the browser's
// own records say about the clocks and the credential's age (BUG-039: the
// cause of an access credential expiring 71 s after sign-in is unknown, so
// the next occurrence must carry the data to find it). The server's age is
// the difference of the two Date headers, at one-second resolution.
func (b *browser) logAccessExpired(method, path string, a answer) {
	b.t.Helper()
	now := time.Now()
	serverDate := a.header.Get("Date")
	age := func(from time.Time) string {
		if from.IsZero() {
			return "unknown"
		}
		return now.Sub(from).Round(time.Millisecond).String()
	}
	serverAge := "unknown"
	if set, err1 := http.ParseTime(b.accessSetDate); err1 == nil {
		if got, err2 := http.ParseTime(serverDate); err2 == nil {
			serverAge = got.Sub(set).String()
		}
	}
	skew := "unknown"
	if got, err := http.ParseTime(serverDate); err == nil {
		skew = got.Sub(now.Truncate(time.Second)).String()
	}
	signedIn := "never in this browser"
	if !b.signedInAt.IsZero() {
		signedIn = b.signedInAt.UTC().Format(time.RFC3339Nano)
	}
	b.t.Logf("BUG-039 diagnostics: %s %s answered 401 access_expired; server Date %q, client clock %s (server minus client %s); "+
		"signed in at %s (%s ago); access cookie set at client %s, server Date %q, Max-Age %d; "+
		"access credential age by the client clock %s, by the server's Date headers %s",
		method, path, serverDate, now.UTC().Format(time.RFC3339Nano), skew,
		signedIn, age(b.signedInAt), b.accessSetAt.UTC().Format(time.RFC3339Nano), b.accessSetDate, b.accessSetMaxAge,
		age(b.accessSetAt), serverAge)
}

func (b *browser) want(a answer, status int, code string, what string) answer {
	b.t.Helper()
	if a.status != status || a.code() != code {
		b.t.Fatalf("%s: answered %d %q (%v), want %d %q", what, a.status, a.code(), a.body, status, code)
	}
	return a
}

// cookies returns the session cookies the jar holds for the server.
func (b *browser) cookies() map[string]string {
	u, _ := url.Parse("https://localhost/")
	m := map[string]string{}
	for _, c := range b.client.Jar.Cookies(u) {
		m[c.Name] = c.Value
	}
	return m
}

// newBrowser returns a user agent with its own cookie jar; the base URL is
// fixed to the stack by the transport, and the cookies are kept for the host
// name localhost.
func newBrowser(t *testing.T, secretsDir string, port int, origin string) *browser {
	return &browser{t: t, client: trustingClient(t, secretsDir, port), origin: origin}
}

var resetCodeLine = regexp.MustCompile(`Reset code: (\S+)`)

// Verifies: FR-AUTH-001 (setup-admin through docker compose exec on a terminal prints the reset code once and refuses a second run),
// FR-AUTH-003, FR-AUTH-004, FR-AUTH-005, FR-AUTH-006, FR-AUTH-007, FR-AUTH-011, FR-AUTH-015, NFR-SEC-002
// (the account flows through the production-shaped stack: setup, sign-in, invitation, signup, a refused
// administrator operation, refresh rotation and reuse detection, password change, logout, both recovery
// paths and the Origin rule), NFR-AUTH-005 (Wrong current passwords count toward the pause: wrong current
// passwords pause the password change and sign-in; a recovery link is still redeemed during the pause, D-208)
func TestAccountFlows(t *testing.T) {
	t.Parallel()
	const (
		adminName, adminPass = "e2eadmin", "admin-pass-1"
		userName             = "e2e.user"
		userPass1, userPass2 = "user-pass-one", "user-pass-two"
		userPass3, userPass4 = "user-pass-three", "user-pass-four"
	)
	docker(t, "image", "inspect", releaseImage) // built by `task image:host`
	dir := secrets(t, "staging")
	httpsPort, httpPort, clientPort, audioPort := freePort(t), freePort(t), freePort(t), freePort(t)
	origin := "https://localhost:" + strconv.Itoa(httpsPort)
	s := &stack{
		t: t, project: "motif-e2e-accounts",
		files: []string{"compose.yaml"},
		env: []string{
			"MOTIF_SERVER_IMAGE=" + releaseImage, "MOTIF_SECRETS_DIR=" + dir,
			"MOTIF_PUBLIC_ORIGIN=" + origin,
			"MOTIF_HTTPS_PORT=" + strconv.Itoa(httpsPort), "MOTIF_HTTP_PORT=" + strconv.Itoa(httpPort),
			"MOTIF_CLIENT_PORT=" + strconv.Itoa(clientPort), "MOTIF_AUDIO_PORT=" + strconv.Itoa(audioPort),
		},
	}
	s.up()

	// FR-AUTH-001: setup-admin needs a terminal; it prints the reset code once.
	setup := func() (string, int) {
		return runOnTerminal(t, s.composeCmd("exec", "server", "/motif-server", "setup-admin"),
			[]string{"Administrator username: ", "Password (not shown): ", "Repeat the password: "},
			[]string{adminName, adminPass, adminPass})
	}
	out, code := setup()
	m := resetCodeLine.FindStringSubmatch(out)
	if code != 0 || m == nil || strings.Count(out, "Reset code:") != 1 {
		t.Fatalf("setup-admin exit %d, output:\n%s", code, out)
	}
	if strings.Contains(out, adminPass) {
		t.Fatal("setup-admin echoed the password") // the output is not printed: it would show the password
	}
	// A second run refuses before asking anything (no prompts are answered).
	second, secondCode := runOnTerminal(t, s.composeCmd("exec", "server", "/motif-server", "setup-admin"), nil, nil)
	if secondCode != 1 || !strings.Contains(second, "administrator account exists") || strings.Contains(second, "Reset code:") {
		t.Fatalf("second setup-admin exit %d, output:\n%s", secondCode, second)
	}

	// Sign in as the administrator (FR-AUTH-003).
	adminB := newBrowser(t, dir, httpsPort, origin)
	adminB.want(adminB.send("POST", "/auth/login", map[string]any{"username": adminName, "password": "wrong-password"}, nil),
		401, "invalid_credentials", "login with a wrong password")
	login := adminB.send("POST", "/auth/login", map[string]any{"username": strings.ToUpper(adminName), "password": adminPass}, nil)
	adminB.want(login, 200, "", "login as the administrator (name in capitals)")
	if c := adminB.cookies(); c[accessCookie] == "" || c[refreshCookie] == "" {
		t.Fatalf("login set cookies %v, want both session cookies", c)
	}
	var setCookies []string
	for _, v := range login.header.Values("Set-Cookie") {
		setCookies = append(setCookies, v)
		for _, attr := range []string{"HttpOnly", "Secure", "SameSite=Strict", "Path=/"} {
			if !strings.Contains(v, attr) {
				t.Errorf("Set-Cookie %q lacks %s", v, attr)
			}
		}
	}
	if len(setCookies) != 2 {
		t.Errorf("login sent %d Set-Cookie headers, want 2", len(setCookies))
	}
	me := adminB.send("GET", "/me", nil, nil)
	adminB.want(me, 200, "", "getMe")
	if me.str("username") != adminName || me.body["isAdmin"] != true {
		t.Errorf("getMe = %v, want administrator %s", me.body, adminName)
	}

	// FR-AUTH-011: an invitation, its link and a signup.
	inv := adminB.send("POST", "/invitations", nil, nil)
	adminB.want(inv, 201, "", "createInvitation")
	link := inv.str("link")
	signupPrefix := origin + "/signup#token="
	if !strings.HasPrefix(link, signupPrefix) {
		t.Fatalf("invitation link %q does not start with %q", link, signupPrefix)
	}
	token := strings.TrimPrefix(link, signupPrefix)
	signupBody := map[string]any{"token": token, "username": userName, "password": userPass1}
	userB := newBrowser(t, dir, httpsPort, origin)
	su := userB.send("POST", "/auth/signup", signupBody, nil)
	userB.want(su, 201, "", "signup")
	if su.str("resetCode") == "" {
		t.Error("signup returned no reset code")
	}
	user, _ := su.body["user"].(map[string]any)
	userID, _ := user["id"].(string)
	if user["isAdmin"] != false || userID == "" {
		t.Fatalf("signup created %v, want a standard user", su.body)
	}
	if c := userB.cookies(); len(c) != 0 {
		t.Errorf("signup created a session: %v", c)
	}
	signupBody["username"] = "e2e.other"
	userB.want(userB.send("POST", "/auth/signup", signupBody, nil), 400, "invitation_invalid", "signup with the used invitation")

	// A standard user: signed in, refused the administrator operation (FR-AUTH-011 scenario of rights).
	userB.want(userB.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass1}, nil), 200, "", "login as the user")
	if got := userB.send("GET", "/me", nil, nil); got.status != 200 || got.body["isAdmin"] != false {
		t.Fatalf("getMe as the user = %d %v", got.status, got.body)
	}
	userB.want(userB.send("GET", "/users", nil, nil), 403, "forbidden", "listUsers as a standard user")

	// FR-AUTH-004: refresh rotates both cookies; the old refresh credential is refused and ends the session.
	before := userB.cookies()
	if r := userB.send("POST", "/auth/refresh", nil, nil); r.status != 204 {
		t.Fatalf("refreshSession answered %d %v", r.status, r.body)
	}
	after := userB.cookies()
	if after[accessCookie] == before[accessCookie] || after[refreshCookie] == before[refreshCookie] || after[accessCookie] == "" {
		t.Errorf("refresh did not rotate both cookies: before %v, after %v", before, after)
	}
	if got := userB.send("GET", "/me", nil, nil); got.status != 200 {
		t.Errorf("getMe after refresh = %d", got.status)
	}
	replay := newBrowser(t, dir, httpsPort, origin)
	replayJar(t, replay, map[string]string{refreshCookie: before[refreshCookie]})
	replay.want(replay.send("POST", "/auth/refresh", nil, nil), 401, "unauthenticated", "refresh with a rotated refresh credential")
	if got := userB.send("GET", "/me", nil, nil); got.status != 401 {
		t.Errorf("getMe after refresh-token reuse = %d, want 401 (the session ended)", got.status)
	}

	// A refresh with the current credential R2 of the ended session is refused too.
	replay2 := newBrowser(t, dir, httpsPort, origin)
	replayJar(t, replay2, map[string]string{refreshCookie: after[refreshCookie]})
	replay2.want(replay2.send("POST", "/auth/refresh", nil, nil), 401, "unauthenticated", "refresh with R2 after the reuse ended the session")

	// FR-AUTH-007: change the password; the caller's other sessions end, this one stays.
	userB.want(userB.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass1}, nil), 200, "", "login again")
	device2 := newBrowser(t, dir, httpsPort, origin)
	device2.want(device2.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass1}, nil), 200, "", "login on a second device")
	userB.want(userB.send("POST", "/me/password", map[string]any{"currentPassword": "not-the-password", "newPassword": userPass2}, nil),
		403, "wrong_password", "changeMyPassword with a wrong current password")
	if r := userB.send("POST", "/me/password", map[string]any{"currentPassword": userPass1, "newPassword": userPass2}, nil); r.status != 204 {
		t.Fatalf("changeMyPassword answered %d %v", r.status, r.body)
	}
	if got := userB.send("GET", "/me", nil, nil); got.status != 200 {
		t.Errorf("getMe on the device that changed the password = %d, want 200", got.status)
	}
	device2.want(device2.send("GET", "/me", nil, nil), 401, "unauthenticated", "getMe on the other device after the password change")
	other := newBrowser(t, dir, httpsPort, origin)
	other.want(other.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass1}, nil), 401, "invalid_credentials", "login with the old password")
	other.want(other.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass2}, nil), 200, "", "login with the new password")

	// NFR-AUTH-005: wrong current passwords pause the username for the password change and sign-in alike;
	// the recovery link below is still redeemed during the pause (D-208) and clears the streak.
	for range 4 {
		other.want(other.send("POST", "/me/password", map[string]any{"currentPassword": "not-the-password", "newPassword": userPass3}, nil),
			403, "wrong_password", "changeMyPassword with a wrong current password")
	}
	other.want(other.send("POST", "/me/delete", map[string]any{"currentPassword": "not-the-password"}, nil),
		403, "wrong_password", "deleteMyAccount with a wrong current password")
	paused := other.send("POST", "/me/password", map[string]any{"currentPassword": userPass2, "newPassword": userPass3}, nil)
	other.want(paused, 429, "throttled", "changeMyPassword while the username is paused")
	if paused.header.Get("Retry-After") == "" {
		t.Error("the throttled changeMyPassword answer has no Retry-After")
	}
	pausedB := newBrowser(t, dir, httpsPort, origin)
	pausedB.want(pausedB.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass2}, nil),
		429, "throttled", "login while the username is paused")

	// FR-AUTH-005: logout clears both cookies and the credentials stop working.
	held := userB.cookies()
	if r := userB.send("POST", "/auth/logout", nil, nil); r.status != 204 {
		t.Fatalf("logout answered %d %v", r.status, r.body)
	}
	if c := userB.cookies(); len(c) != 0 {
		t.Errorf("logout left cookies %v", c)
	}
	userB.want(userB.send("GET", "/me", nil, nil), 401, "unauthenticated", "getMe after logout")
	stale := newBrowser(t, dir, httpsPort, origin)
	replayJar(t, stale, held)
	stale.want(stale.send("GET", "/me", nil, nil), 401, "unauthenticated", "getMe with the access credential of the ended session")
	stale.want(stale.send("POST", "/auth/refresh", nil, nil), 401, "unauthenticated", "refresh with the refresh credential of the logged-out session")

	// FR-AUTH-015: an administrator issues a recovery link; redeeming it returns a new reset code.
	rl := adminB.send("POST", "/users/"+userID+"/recovery-links", nil, nil)
	adminB.want(rl, 201, "", "issueRecoveryLink")
	recPrefix := origin + "/recover/link#token="
	rlink := rl.str("link")
	if !strings.HasPrefix(rlink, recPrefix) {
		t.Fatalf("recovery link %q does not start with %q", rlink, recPrefix)
	}
	linkBody := map[string]any{"token": strings.TrimPrefix(rlink, recPrefix), "newPassword": userPass3}
	if got := other.send("GET", "/me", nil, nil); got.status != 200 {
		t.Fatalf("getMe before recovery on the session of the new password = %d, want 200", got.status)
	}
	anon := newBrowser(t, dir, httpsPort, origin)
	rec := anon.send("POST", "/auth/recover/link", linkBody, nil)
	anon.want(rec, 200, "", "recoverWithLink")
	code1 := rec.str("resetCode")
	if code1 == "" || code1 == su.str("resetCode") {
		t.Errorf("recoverWithLink returned reset code %q (signup code %q), want a new one", code1, su.str("resetCode"))
	}
	other.want(other.send("GET", "/me", nil, nil), 401, "unauthenticated", "getMe on a session signed in before recoverWithLink")
	anon.want(anon.send("POST", "/auth/recover/reset-code", map[string]any{"username": userName, "resetCode": su.str("resetCode"), "newPassword": userPass1}, nil),
		401, "invalid_credentials", "recoverWithResetCode with the signup reset code")
	linkBody["newPassword"] = "another-pass-9"
	anon.want(anon.send("POST", "/auth/recover/link", linkBody, nil), 400, "recovery_link_invalid", "recoverWithLink with a used link")
	anon.want(anon.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass2}, nil), 401, "invalid_credentials", "login with the password before recovery")
	anon.want(anon.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass3}, nil), 200, "", "login with the recovered password")

	// FR-AUTH-006: recovery with the reset code; the code is replaced.
	if got := anon.send("GET", "/me", nil, nil); got.status != 200 {
		t.Fatalf("getMe before the reset-code recovery = %d, want 200", got.status)
	}
	rc := anon.send("POST", "/auth/recover/reset-code", map[string]any{"username": userName, "resetCode": code1, "newPassword": userPass4}, nil)
	anon.want(rc, 200, "", "recoverWithResetCode")
	anon.want(anon.send("GET", "/me", nil, nil), 401, "unauthenticated", "getMe on a session signed in before recoverWithResetCode")
	code2 := rc.str("resetCode")
	if code2 == "" || code2 == code1 {
		t.Errorf("recoverWithResetCode returned %q after %q, want a new code", code2, code1)
	}
	anon.want(anon.send("POST", "/auth/recover/reset-code", map[string]any{"username": userName, "resetCode": code1, "newPassword": userPass1}, nil),
		401, "invalid_credentials", "recoverWithResetCode with the replaced code")
	anon.want(anon.send("POST", "/auth/login", map[string]any{"username": userName, "password": userPass4}, nil), 200, "", "login after the reset-code recovery")

	// NFR-SEC-002: a state-changing request with a foreign Origin is refused.
	foreign := "https://evil.example"
	for _, refused := range []answer{
		adminB.want(adminB.send("POST", "/invitations", nil, &foreign), 403, "origin_rejected", "createInvitation with a foreign Origin"),
		adminB.want(adminB.send("POST", "/auth/login", map[string]any{"username": adminName, "password": adminPass}, &foreign), 403, "origin_rejected", "login with a foreign Origin"),
	} {
		for _, h := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials"} {
			if v := refused.header.Get(h); v != "" {
				t.Errorf("a refused foreign-Origin answer carries %s: %q", h, v)
			}
		}
	}
}

// replayJar puts cookies into a browser's jar as a client that kept them.
func replayJar(t *testing.T, b *browser, cookies map[string]string) {
	t.Helper()
	u, _ := url.Parse("https://localhost/")
	var list []*http.Cookie
	for name, value := range cookies {
		list = append(list, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	}
	b.client.Jar.SetCookies(u, list)
}
