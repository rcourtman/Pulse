package api

import (
	"encoding/json"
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

func newRecoveryRouter(t *testing.T) *Router {
	t.Helper()
	t.Setenv("PULSE_TRUSTED_PROXY_CIDRS", "")
	resetTrustedProxyConfig()

	dir := t.TempDir()
	hashed, err := internalauth.HashPassword("Password!1")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	cfg := &config.Config{
		AuthUser:   "admin",
		AuthPass:   hashed,
		DataPath:   dir,
		ConfigPath: dir,
	}

	return newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
}

// loopbackRecoveryRequest is a POST that looks like curl on the Pulse host, and
// equally like a same-host proxy that adds no forwarding headers.
func loopbackRecoveryRequest(action string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"`+action+`"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	return req
}

// issueRecoveryTokenToDataDir runs generate_token and reads the token the way
// an operator does, from the data directory.
func issueRecoveryTokenToDataDir(t *testing.T, router *Router) string {
	t.Helper()

	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, loopbackRecoveryRequest("generate_token"))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	path := filepath.Join(router.config.DataPath, recoveryTokenFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat recovery token file: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("recovery token file mode = %o, want 600", mode)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read recovery token file: %v", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" || strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), router.config.DataPath) {
		t.Fatal("expected the token in the data directory only")
	}
	return token
}

func establishLoopbackRecoverySession(t *testing.T, router *Router) *http.Cookie {
	t.Helper()

	req := loopbackRecoveryRequest("disable_auth")
	req.Header.Set("X-Recovery-Token", issueRecoveryTokenToDataDir(t, router))
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == cookieNameSession || cookie.Name == cookieNameSessionSecure {
			return cookie
		}
	}

	t.Fatal("expected recovery session cookie")
	return nil
}

func TestRecoverySessionAllowsDirectLoopback(t *testing.T) {
	router := newRecoveryRouter(t)

	router.mux.HandleFunc("/api/secure", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	sessionCookie := establishLoopbackRecoverySession(t, router)

	req := httptest.NewRequest(http.MethodGet, "/api/secure", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Auth-Recovery") != "true" {
		t.Fatalf("expected X-Auth-Recovery header to be set")
	}
}

func TestRecoverySessionRejectsForwardedLoopback(t *testing.T) {
	router := newRecoveryRouter(t)

	router.mux.HandleFunc("/api/secure", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	sessionCookie := establishLoopbackRecoverySession(t, router)

	req := httptest.NewRequest(http.MethodGet, "/api/secure", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
}

func TestRecoveryEndpointDisableAuthRequiresLoopbackOrToken(t *testing.T) {
	router := newRecoveryRouter(t)

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"disable_auth"}`))
	req.RemoteAddr = "203.0.113.50:12345"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestRecoveryEndpointLoopbackAloneGetsNoSession(t *testing.T) {
	router := newRecoveryRouter(t)

	// Neither issuing a token nor asking for a session without one may hand a
	// loopback caller anything it can use.
	issueRecoveryTokenToDataDir(t, router)

	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, loopbackRecoveryRequest("disable_auth"))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("expected no recovery session cookie")
	}
}

func TestRecoveryEndpointDisableAuthRejectsTokenFromDifferentIP(t *testing.T) {
	router := newRecoveryRouter(t)
	InitRecoveryTokenStore(router.config.DataPath)
	token, err := GetRecoveryTokenStore().GenerateRecoveryToken(5*time.Minute, "127.0.0.1")
	if err != nil {
		t.Fatalf("generate recovery token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"disable_auth"}`))
	req.RemoteAddr = "203.0.113.51:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Recovery-Token", token)
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestRecoveryEndpointEnableAuthClearsRecoverySession(t *testing.T) {
	router := newRecoveryRouter(t)
	router.mux.HandleFunc("/api/secure", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	sessionCookie := establishLoopbackRecoverySession(t, router)

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"enable_auth"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	followUp := httptest.NewRequest(http.MethodGet, "/api/secure", nil)
	followUp.RemoteAddr = "127.0.0.1:12345"
	followUp.Host = "localhost"
	followUp.AddCookie(sessionCookie)
	followRec := httptest.NewRecorder()

	router.ServeHTTP(followRec, followUp)
	if followRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d after clearing recovery session, got %d (%s)", http.StatusUnauthorized, followRec.Code, followRec.Body.String())
	}
}

func TestRecoveryEndpointGenerateTokenRequiresLoopback(t *testing.T) {
	router := newRecoveryRouter(t)
	resetRecoveryStore()
	InitRecoveryTokenStore(router.config.DataPath)

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"generate_token"}`))
	req.RemoteAddr = "203.0.113.60:12345"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestRecoveryEndpointGenerateTokenRejectsRemoteToken(t *testing.T) {
	router := newRecoveryRouter(t)
	resetRecoveryStore()
	InitRecoveryTokenStore(router.config.DataPath)
	token, err := GetRecoveryTokenStore().GenerateRecoveryToken(5*time.Minute, "127.0.0.1")
	if err != nil {
		t.Fatalf("generate recovery token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"generate_token"}`))
	req.RemoteAddr = "203.0.113.61:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Recovery-Token", token)
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestRecoveryEndpointGenerateTokenLoopbackSuccess(t *testing.T) {
	router := newRecoveryRouter(t)
	resetRecoveryStore()
	InitRecoveryTokenStore(router.config.DataPath)

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"generate_token"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	var payload map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if ok, _ := payload["success"].(bool); !ok {
		t.Fatalf("expected success=true, got %#v", payload["success"])
	}
	if _, present := payload["token"]; present {
		t.Fatal("recovery token returned to the caller")
	}
	if file, _ := payload["token_file"].(string); file != recoveryTokenFileName {
		t.Fatalf("token_file = %#v, want %q", payload["token_file"], recoveryTokenFileName)
	}
}

func TestRecoveryEndpointInvalidAction(t *testing.T) {
	router := newRecoveryRouter(t)

	req := httptest.NewRequest(http.MethodPost, "/api/security/recovery", strings.NewReader(`{"action":"not-valid"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusBadRequest, rec.Code, rec.Body.String())
	}

	var payload map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if ok, _ := payload["success"].(bool); ok {
		t.Fatalf("expected success=false, got %#v", payload["success"])
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "Invalid action") {
		t.Fatalf("unexpected message: %q", msg)
	}
}

// Without a local administrator the recovery session's user is "recovery",
// which no role or configured name covers. It must still be able to repair
// sign-in, while somebody an identity provider calls "recovery" must not.
func TestRecoverySessionAdministersWithoutALocalAdministrator(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authorizer    internalauth.Authorizer
		organizations bool
	}{
		{name: "default", authorizer: &internalauth.DefaultAuthorizer{}},
		{name: "with roles", authorizer: &denyAuthorizer{}},
		{name: "with organizations", authorizer: &internalauth.DefaultAuthorizer{}, organizations: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previousAuthorizer, previousOrganizations := internalauth.GetAuthorizer(), IsMultiTenantEnabled()
			internalauth.SetAuthorizer(tc.authorizer)
			SetMultiTenantEnabled(tc.organizations)
			t.Cleanup(func() {
				internalauth.SetAuthorizer(previousAuthorizer)
				SetMultiTenantEnabled(previousOrganizations)
			})
			testRecoverySessionAdministers(t)
		})
	}
}

func testRecoverySessionAdministers(t *testing.T) {
	t.Helper()
	t.Setenv("PULSE_TRUSTED_PROXY_CIDRS", "")
	resetTrustedProxyConfig()
	dir := t.TempDir()
	// Pulse refuses to start with encrypted files but no key, so make the key first.
	config.NewConfigPersistence(dir)
	if err := os.WriteFile(filepath.Join(dir, "sso.enc"), []byte("unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	router := newTestRouter(t, &config.Config{DataPath: dir, ConfigPath: dir}, nil, nil, nil, nil, "1.0.0")

	get := func(cookie *http.Cookie, path, remoteAddr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = remoteAddr
		req.Host = "localhost"
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}
	const loopback, tokens = "127.0.0.1:12345", "/api/security/tokens"

	recovery := establishLoopbackRecoverySession(t, router)
	if rec := get(recovery, tokens, loopback); rec.Code != http.StatusOK {
		t.Fatalf("recovery session: got %d (%s)", rec.Code, rec.Body.String())
	}
	if body := get(recovery, "/api/security/status", loopback).Body.String(); !strings.Contains(body, `"authenticationWrite":true`) {
		t.Fatalf("status does not offer sign-in settings to the recovery session: %s", body)
	}
	if rec := get(recovery, tokens, "192.0.2.10:12345"); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("recovery session from another machine: got %d", rec.Code)
	}
	if rec := get(nil, tokens, loopback); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: got %d", rec.Code)
	}

	GetSessionStore().CreateSession("ordinary-session", time.Hour, "", "127.0.0.1", "recovery")
	ordinary := &http.Cookie{Name: recovery.Name, Value: "ordinary-session"}
	if rec := get(ordinary, tokens, loopback); rec.Code != http.StatusForbidden {
		t.Fatalf("ordinary user named recovery: got %d (%s)", rec.Code, rec.Body.String())
	}

	if body := get(recovery, "/api/security/status", loopback).Body.String(); !strings.Contains(body, `"billingAdmin":false`) {
		t.Fatalf("status offers a surface that refuses the recovery session: %s", body)
	}

	invalidateAdminCredentialSessions("", "admin")
	if rec := get(recovery, tokens, loopback); rec.Code != http.StatusUnauthorized {
		t.Fatalf("recovery session after new credentials: got %d", rec.Code)
	}
}
