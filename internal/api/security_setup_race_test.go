package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// admissionHookContext runs hook once, when the handler looks up the caller's
// API token. Quick setup does that after it has decided that Pulse still has no
// login and before it saves one.
type admissionHookContext struct {
	context.Context
	once *sync.Once
	hook func()
}

func (c admissionHookContext) Value(key any) any {
	if key == any(internalauth.GetAPITokenContextKey()) {
		c.once.Do(c.hook)
	}
	return c.Context.Value(key)
}

func TestSecondFirstRunSetupDoesNotReplaceTheFirst(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_AUTH_USER", "")
	t.Setenv("PULSE_AUTH_PASS", "")
	InitSessionStore(dir)
	InitCSRFStore(dir)
	authLimiter.Reset("127.0.0.1")
	t.Cleanup(func() { authLimiter.Reset("127.0.0.1") })
	const setupToken = "first-run-setup-token"
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	router := &Router{
		config:             cfg,
		persistence:        config.NewConfigPersistence(dir),
		bootstrapTokenHash: internalauth.HashAPIToken(setupToken),
	}
	setup := func(ctx context.Context, user string) *httptest.ResponseRecorder {
		body := `{"username":"` + user + `","password":"Str0ng-Passw0rd!x","apiToken":"` + strings.Repeat(user, 10) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/security/quick-setup", strings.NewReader(body)).WithContext(ctx)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set(bootstrapTokenHeader, setupToken)
		rec := httptest.NewRecorder()
		handleQuickSecuritySetupFixed(router)(rec, req)
		return rec
	}

	var first *httptest.ResponseRecorder
	second := setup(admissionHookContext{
		Context: context.Background(),
		once:    new(sync.Once),
		hook:    func() { first = setup(context.Background(), "first") },
	}, "second")

	if first == nil || first.Code != http.StatusOK {
		t.Fatalf("first setup failed: %+v", first)
	}
	var result struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil || !result.Success {
		t.Fatalf("first setup did not report success: %s", first.Body.String())
	}
	if second.Code != http.StatusConflict {
		t.Errorf("second setup status = %d, want %d", second.Code, http.StatusConflict)
	}
	if cfg.AuthUser != "first" {
		t.Fatalf("login user = %q; the second setup replaced the login that the first one reported as saved", cfg.AuthUser)
	}
	if len(cfg.APITokens) != 1 || !internalauth.CompareAPIToken(strings.Repeat("first", 10), cfg.APITokens[0].Hash) {
		t.Fatal("the API token that the first setup reported as saved no longer works")
	}
}

func TestSetupTokenChecksDoNotRaceWithItsRemoval(t *testing.T) {
	router := &Router{config: &config.Config{}, bootstrapTokenHash: internalauth.HashAPIToken("first-run-setup-token")}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			router.bootstrapTokenValid("first-run-setup-token")
		}
	})
	for range 2 {
		wg.Go(func() { router.bootstrapTokenLimiter() })
	}
	t.Cleanup(func() { router.bootstrapTokenLimiter().Stop() })
	wg.Go(router.clearBootstrapToken)
	wg.Wait()
	if router.bootstrapTokenValid("first-run-setup-token") {
		t.Fatal("removed setup token is still accepted")
	}
}
