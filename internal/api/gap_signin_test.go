package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

const (
	gapSigninPassword    = "Original-Passw0rd!"
	gapSigninNewPassword = "Replacement-Passw0rd!"
)

// gapSigninServer drives the assembled HTTP server, middleware included, the
// way browsers do.
type gapSigninServer struct {
	t      *testing.T
	cfg    *config.Config
	router *Router
}

func newGapSigninServer(t *testing.T, configure func(*config.Config)) *gapSigninServer {
	t.Helper()
	// Setup and password change also publish these to the process environment.
	for _, name := range []string{"PULSE_AUTH_USER", "PULSE_AUTH_PASS", "PULSE_TRUSTED_PROXY_CIDRS", "PULSE_DOCKER", "INVOCATION_ID"} {
		t.Setenv(name, "")
	}
	resetTrustedProxyConfig()
	t.Cleanup(resetTrustedProxyConfig)
	resetFailedLogins()
	t.Cleanup(resetFailedLogins)
	resetSessionTracking()
	t.Cleanup(resetSessionTracking)

	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	if configure != nil {
		configure(cfg)
	}
	return &gapSigninServer{t: t, cfg: cfg, router: newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")}
}

func gapSigninWithPassword(t *testing.T) func(*config.Config) {
	t.Helper()
	hashed, err := internalauth.HashPassword(gapSigninPassword)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	return func(cfg *config.Config) { cfg.AuthUser, cfg.AuthPass = "admin", hashed }
}

// restart ends the server as a crash or power cut would and starts another on
// the same data directory. All that carries over is what each request had
// already saved, not what a clean shutdown would still have written.
func (s *gapSigninServer) restart() {
	s.t.Helper()
	sessions := filepath.Join(s.cfg.DataPath, "sessions.json")
	saved, err := os.ReadFile(sessions)
	if err != nil && !os.IsNotExist(err) {
		s.t.Fatal(err)
	}
	resetPersistentAuthStoresForTests()
	if err == nil {
		err = os.WriteFile(sessions, saved, 0o600)
	} else {
		err = os.RemoveAll(sessions)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	resetSessionTracking()
	s.router = newTestRouter(s.t, s.cfg, nil, nil, nil, nil, "1.0.0")
}

func (s *gapSigninServer) do(method, path, from, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = from + ":40000"
	req.Header.Set("Content-Type", "application/json")
	if edit != nil {
		edit(req)
	}
	// Each address starts with a fresh request budget: these tests are about
	// sign-in outcomes, not the per-minute limits.
	authLimiter.Reset(from)
	rec := httptest.NewRecorder()
	s.router.Handler().ServeHTTP(rec, req)
	return rec
}

type gapSigninBrowser struct {
	session *http.Cookie
	csrf    string
}

func (b gapSigninBrowser) attach(req *http.Request) {
	req.AddCookie(b.session)
	req.Header.Set("X-CSRF-Token", b.csrf)
}

func (s *gapSigninServer) login(from, user, password string, remember bool) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do(http.MethodPost, "/api/login", from,
		fmt.Sprintf(`{"username":%q,"password":%q,"rememberMe":%t}`, user, password, remember), nil)
}

func (s *gapSigninServer) signIn(from, password string, remember bool) gapSigninBrowser {
	s.t.Helper()
	rec := s.login(from, "admin", password, remember)
	if rec.Code != http.StatusOK {
		s.t.Fatalf("sign in from %s = %d, want 200 (%s)", from, rec.Code, rec.Body.String())
	}
	var browser gapSigninBrowser
	for _, cookie := range rec.Result().Cookies() {
		switch cookie.Name {
		case cookieNameSession:
			browser.session = cookie
		case CookieNameCSRF:
			browser.csrf = cookie.Value
		}
	}
	if browser.session == nil || browser.csrf == "" {
		s.t.Fatal("sign in did not give the browser its session and CSRF cookies")
	}
	return browser
}

// signedIn asks an administrator-only page, so it reports real access.
func (s *gapSigninServer) signedIn(session *http.Cookie, from string) bool {
	s.t.Helper()
	rec := s.do(http.MethodGet, "/api/security/tokens", from, "", func(req *http.Request) {
		req.Host = "localhost"
		req.AddCookie(session)
	})
	switch rec.Code {
	case http.StatusOK:
		return true
	case http.StatusUnauthorized:
		return false
	}
	s.t.Fatalf("administrator page = %d, want 200 or 401 (%s)", rec.Code, rec.Body.String())
	return false
}

// "Remember me" has to outlast the ordinary day-long session in the browser and
// on the server, also across a restart; without it the session must stay short.
func TestGapRememberMeKeepsTheLongSessionAcrossRestart(t *testing.T) {
	server := newGapSigninServer(t, gapSigninWithPassword(t))
	const day = 24 * time.Hour

	remembered := server.signIn("203.0.113.10", gapSigninPassword, true)
	ordinary := server.signIn("203.0.113.11", gapSigninPassword, false)
	server.restart()

	for _, tc := range []struct {
		name    string
		browser gapSigninBrowser
		want    time.Duration
	}{
		{"remembered", remembered, 30 * day},
		{"ordinary", ordinary, day},
	} {
		if got := time.Duration(tc.browser.session.MaxAge) * time.Second; got != tc.want {
			t.Errorf("%s cookie lasts %s, want %s", tc.name, got, tc.want)
		}
		if !server.signedIn(tc.browser.session, "203.0.113.10") {
			t.Errorf("%s browser was signed out by the restart", tc.name)
			continue
		}
		// Used just now, so the server renews it for its full length.
		left := time.Until(GetSessionStore().GetSession(tc.browser.session.Value).ExpiresAt)
		if left > tc.want || left < tc.want-time.Hour {
			t.Errorf("%s session has %s left on the server, want about %s", tc.name, left, tc.want)
		}
	}
}

// Use renews a session in memory only. Unless shutdown saves that, a restart
// signs out someone who has been using Pulse all day.
func TestGapRenewedSessionSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	const token = "gap-renewed-session"
	now := time.Now()
	saved, err := json.Marshal([]sessionPersisted{{
		Key: sessionHash(token), Username: "admin", CreatedAt: now.Add(-23 * time.Hour),
		ExpiresAt: now.Add(time.Hour), OriginalDuration: 24 * time.Hour,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), saved, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewSessionStore(dir)
	valid := store.ValidateAndExtendSession(token)
	store.Shutdown()
	if !valid {
		t.Fatal("saved session was refused before its expiry")
	}

	restarted := NewSessionStore(dir)
	defer restarted.Shutdown()
	session := restarted.GetSession(token)
	if session == nil {
		t.Fatal("session was lost in the restart")
	}
	if left := session.ExpiresAt.Sub(now); left < 23*time.Hour {
		t.Fatalf("restart undid the renewal: %s left, want about 24h", left)
	}
}

// Signing out must end the session on the server, not just drop the cookie, and
// a restart must not bring it back. The user's other browser stays signed in.
func TestGapLogoutEndsOnlyThatBrowserForGood(t *testing.T) {
	server := newGapSigninServer(t, gapSigninWithPassword(t))
	leaving := server.signIn("203.0.113.20", gapSigninPassword, false)
	staying := server.signIn("203.0.113.21", gapSigninPassword, false)

	rec := server.do(http.MethodPost, "/api/logout", "203.0.113.20", "", leaving.attach)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	check := func(when string) {
		t.Helper()
		if server.signedIn(leaving.session, "203.0.113.20") {
			t.Errorf("%s: a copy of the signed-out cookie still works", when)
		}
		if !server.signedIn(staying.session, "203.0.113.21") {
			t.Errorf("%s: signing out one browser signed out the other", when)
		}
	}
	check("after logout")
	server.restart()
	check("after restart")
}

// A password change is how a user evicts someone who got in. Everything opened
// with the old password, and any recovery session, has to stop, for good.
func TestGapPasswordChangeEndsOtherAccessForGood(t *testing.T) {
	for _, docker := range []string{"true", "false"} {
		t.Run("docker="+docker, func(t *testing.T) {
			server := newGapSigninServer(t, gapSigninWithPassword(t))
			t.Setenv("PULSE_DOCKER", docker)
			mine := server.signIn("203.0.113.30", gapSigninPassword, false)
			intruder := server.signIn("203.0.113.31", gapSigninPassword, true)
			recovery := &http.Cookie{Name: cookieNameSession, Value: "gap-recovery-" + docker}
			// Named as it is when Pulse had no local administrator at the time.
			GetSessionStore().CreateRecoverySession(recovery.Value, time.Hour, "", "127.0.0.1", "recovery")
			if !server.signedIn(intruder.session, "203.0.113.31") || !server.signedIn(recovery, "127.0.0.1") {
				t.Fatal("sessions must work before the password change")
			}

			rec := server.do(http.MethodPost, "/api/security/change-password", "203.0.113.30",
				fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, gapSigninPassword, gapSigninNewPassword), mine.attach)
			if rec.Code != http.StatusOK {
				t.Fatalf("change password = %d, want 200 (%s)", rec.Code, rec.Body.String())
			}

			check := func(when string) {
				t.Helper()
				if server.signedIn(intruder.session, "203.0.113.31") {
					t.Errorf("%s: a session opened with the old password still works", when)
				}
				if server.signedIn(recovery, "127.0.0.1") {
					t.Errorf("%s: a recovery session still works", when)
				}
			}
			check("after the change")
			if rec := server.login("203.0.113.32", "admin", gapSigninPassword, false); rec.Code != http.StatusUnauthorized {
				t.Errorf("sign in with the old password = %d, want 401", rec.Code)
			}
			server.signIn("203.0.113.30", gapSigninNewPassword, false)
			server.restart()
			check("after restart")
		})
	}
}

// A password change that could not be saved must change nothing: otherwise the
// user is told it failed, is signed out, and the old password is refused.
func TestGapUnsavedPasswordChangeKeepsTheOldPassword(t *testing.T) {
	for _, docker := range []string{"true", "false"} {
		t.Run("docker="+docker, func(t *testing.T) {
			server := newGapSigninServer(t, gapSigninWithPassword(t))
			t.Setenv("PULSE_DOCKER", docker)
			browser := server.signIn("203.0.113.40", gapSigninPassword, false)
			// A directory in the file's place fails for root as well.
			if err := os.Mkdir(filepath.Join(server.cfg.ConfigPath, ".env"), 0o700); err != nil {
				t.Fatal(err)
			}

			rec := server.do(http.MethodPost, "/api/security/change-password", "203.0.113.40",
				fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, gapSigninPassword, gapSigninNewPassword), browser.attach)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("change password = %d, want 500 (%s)", rec.Code, rec.Body.String())
			}
			if !server.signedIn(browser.session, "203.0.113.40") {
				t.Error("failed password change signed the user out")
			}
			if rec := server.login("203.0.113.41", "admin", gapSigninNewPassword, false); rec.Code != http.StatusUnauthorized {
				t.Errorf("sign in with the unsaved password = %d, want 401", rec.Code)
			}
			server.signIn("203.0.113.42", gapSigninPassword, false)
		})
	}
}

// Some reverse proxies add their own Basic credentials to every request. Those
// are not a guess at the Pulse password, so a signed-in user behind one can
// change it, and is still held to the current password they typed.
func TestGapPasswordChangeBehindProxyWithItsOwnBasicLogin(t *testing.T) {
	server := newGapSigninServer(t, gapSigninWithPassword(t))
	browser := server.signIn("203.0.113.50", gapSigninPassword, false)
	change := func(current string) *httptest.ResponseRecorder {
		return server.do(http.MethodPost, "/api/security/change-password", "203.0.113.50",
			fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, current, gapSigninNewPassword), func(req *http.Request) {
				browser.attach(req)
				req.Header.Set("Origin", "http://"+req.Host)
				req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("proxy-user:proxy-pass")))
			})
	}

	if rec := change("not-the-password"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("change with a wrong current password = %d, want 401 (%s)", rec.Code, rec.Body.String())
	}
	if rec := change(gapSigninPassword); rec.Code != http.StatusOK {
		t.Fatalf("change with the right current password = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	server.signIn("203.0.113.51", gapSigninNewPassword, false)
}

// Guessing one password against many usernames, or claiming a new address in a
// header each time, must still lock the address the guesses really come from.
func TestGapLoginLockoutFollowsTheRealAddress(t *testing.T) {
	server := newGapSigninServer(t, gapSigninWithPassword(t))
	attempt := func(from, user, password string, claimed int) int {
		return server.do(http.MethodPost, "/api/login", from,
			fmt.Sprintf(`{"username":%q,"password":%q}`, user, password), func(req *http.Request) {
				req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", claimed))
				req.Header.Set("X-Real-IP", fmt.Sprintf("198.51.100.%d", claimed))
			}).Code
	}

	for i := 1; i <= maxFailedAttempts; i++ {
		if code := attempt("203.0.113.60", fmt.Sprintf("guess-%d", i), "wrong", i); code != http.StatusUnauthorized {
			t.Fatalf("wrong guess %d = %d, want 401", i, code)
		}
	}
	if code := attempt("203.0.113.60", "admin", gapSigninPassword, 99); code != http.StatusForbidden {
		t.Errorf("sign in from the guessing address = %d, want 403", code)
	}
	if code := attempt("203.0.113.61", "admin", gapSigninPassword, 99); code != http.StatusOK {
		t.Errorf("administrator at another address = %d, want 200: guesses elsewhere locked them out", code)
	}
}

// An administrator who is still signed in somewhere can clear a lockout. The
// endpoint has to let the account back in, not just report success.
func TestGapResetLockoutLetsTheAccountBackIn(t *testing.T) {
	server := newGapSigninServer(t, gapSigninWithPassword(t))
	browser := server.signIn("203.0.113.70", gapSigninPassword, false)
	for i := 1; i <= maxFailedAttempts; i++ {
		server.login(fmt.Sprintf("203.0.113.%d", 70+i), "admin", "wrong", false)
	}
	if rec := server.login("203.0.113.90", "admin", gapSigninPassword, false); rec.Code != http.StatusForbidden {
		t.Fatalf("sign in to a locked account = %d, want 403", rec.Code)
	}

	rec := server.do(http.MethodPost, "/api/security/reset-lockout", "203.0.113.70", `{"identifier":"admin"}`, browser.attach)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset lockout = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	server.signIn("203.0.113.90", gapSigninPassword, false)
}

// The periodic purge of old failed sign-ins must not hand a guesser a fresh set
// of attempts or lift a lockout early, but must drop entries that are finished.
func TestGapFailedLoginPurgeKeepsWhatStillCounts(t *testing.T) {
	resetFailedLogins()
	t.Cleanup(resetFailedLogins)
	for i := 0; i < maxFailedAttempts; i++ {
		if i > 0 {
			RecordFailedLogin("one-attempt-left")
		}
		RecordFailedLogin("locked")
	}
	RecordFailedLogin("finished")
	failedMu.Lock()
	failedLogins["finished"].LastAttempt = time.Now().Add(-3 * lockoutDuration)
	failedMu.Unlock()

	cleanupExpiredFailedLogins()

	if _, _, locked := GetLockoutInfo("locked"); !locked {
		t.Error("purge lifted an active lockout")
	}
	RecordFailedLogin("one-attempt-left")
	if _, _, locked := GetLockoutInfo("one-attempt-left"); !locked {
		t.Error("purge forgot recent failed attempts")
	}
	if attempts, _, _ := GetLockoutInfo("finished"); attempts != 0 {
		t.Errorf("purge kept %d long-finished attempts", attempts)
	}
}

func (s *gapSigninServer) setup(from, setupToken, user, password string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do(http.MethodPost, "/api/security/quick-setup", from,
		fmt.Sprintf(`{"username":%q,"password":%q,"apiToken":%q,"force":true}`, user, password, strings.Repeat("ab", 32)),
		func(req *http.Request) { req.Header.Set(bootstrapTokenHeader, setupToken) })
}

func (s *gapSigninServer) setupToken() string {
	s.t.Helper()
	token, created, _, err := loadOrCreateBootstrapToken(s.cfg.DataPath)
	if err != nil || created {
		s.t.Fatalf("server did not leave a setup token on disk (created=%t, err=%v)", created, err)
	}
	return token
}

// The setup token is shown in terminals and logs. Once an administrator exists
// it must be worthless, right away and after a restart. A rejected first try,
// such as a weak password, must not use it up and strand the installation.
func TestGapFirstRunSetupWorksOnceAndCannotBeReopened(t *testing.T) {
	server := newGapSigninServer(t, nil)
	token := server.setupToken()

	if rec := server.setup("203.0.113.80", token, "admin", "short"); rec.Code != http.StatusBadRequest {
		t.Fatalf("setup with a weak password = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	if rec := server.setup("203.0.113.80", token, "admin", gapSigninPassword); rec.Code != http.StatusOK {
		t.Fatalf("setup after correcting the password = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	check := func(when string) {
		t.Helper()
		if rec := server.setup("203.0.113.81", token, "intruder", gapSigninNewPassword); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: second setup with the used token = %d, want 401 (%s)", when, rec.Code, rec.Body.String())
		}
		rec := server.do(http.MethodPost, "/api/security/validate-bootstrap-token", "203.0.113.81", fmt.Sprintf(`{"token":%q}`, token), nil)
		if rec.Code == http.StatusNoContent {
			t.Errorf("%s: the used setup token is still accepted", when)
		}
		if _, err := os.Stat(filepath.Join(server.cfg.DataPath, bootstrapTokenFilename)); !os.IsNotExist(err) {
			t.Errorf("%s: the used setup token is still on disk (stat err=%v)", when, err)
		}
		server.signIn("203.0.113.82", gapSigninPassword, false)
	}
	check("after setup")
	server.restart()
	check("after restart")
}

// With only proxy sign-in configured, a request that skips the proxy has no
// credentials. Coming from this machine must not make it anonymous access.
func TestGapProxyOnlySignInRefusesLocalRequestWithoutTheSecret(t *testing.T) {
	server := newGapSigninServer(t, func(cfg *config.Config) {
		cfg.ProxyAuthSecret, cfg.ProxyAuthUserHeader = "gap-proxy-secret", "X-Proxy-User"
	})
	get := func(secret string) int {
		return server.do(http.MethodGet, "/api/security/tokens", "127.0.0.1", "", func(req *http.Request) {
			req.Host = "localhost"
			req.Header.Set("X-Proxy-User", "alice")
			if secret != "" {
				req.Header.Set("X-Proxy-Secret", secret)
			}
		}).Code
	}
	for _, secret := range []string{"", "guess"} {
		if code := get(secret); code != http.StatusUnauthorized {
			t.Errorf("local request with proxy secret %q = %d, want 401", secret, code)
		}
	}
	if code := get("gap-proxy-secret"); code != http.StatusOK {
		t.Errorf("request through the proxy = %d, want 200", code)
	}
}
