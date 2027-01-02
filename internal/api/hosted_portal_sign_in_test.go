package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestHostedPortalSignInURL(t *testing.T) {
	workspace := config.Config{ProTrialSignupURL: "https://msp.example.com", PublicURL: "https://t-abc.msp.example.com"}
	for name, tc := range map[string]struct {
		change func(*config.Config)
		hosted bool
		want   string
	}{
		"hosted workspace":             {nil, true, "https://msp.example.com/portal"},
		"self-hosted":                  {nil, false, ""},
		"has a local password":         {func(c *config.Config) { c.AuthUser, c.AuthPass = "admin", "hash" }, true, ""},
		"portal on an unrelated host":  {func(c *config.Config) { c.PublicURL = "https://pulse.internal" }, true, ""},
		"workspace address is unknown": {func(c *config.Config) { c.PublicURL = "" }, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := workspace
			if tc.change != nil {
				tc.change(&cfg)
			}
			if got := hostedPortalSignInURL(&cfg, tc.hosted); got != tc.want {
				t.Fatalf("hostedPortalSignInURL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFailedHandoffExplainsItselfToBrowsersOnly(t *testing.T) {
	configDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(configDir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "secrets", "handoff.key"), []byte("test-handoff-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PULSE_TENANT_ID", "t-abc")
	handler := HandleHandoffExchange(configDir)
	post := func(accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/cloud/handoff/exchange", strings.NewReader(url.Values{"token": {"expired"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}
	if rec := post("text/html,application/xhtml+xml,*/*;q=0.8"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?error=handoff_invalid" {
		t.Fatalf("browser got %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := post("application/json"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("API caller got %d", rec.Code)
	}
}

func TestSuspendedOrganizationShowsBrowsersAPage(t *testing.T) {
	persistence := config.NewMultiTenantPersistence(t.TempDir())
	if err := persistence.SaveOrganization(&models.Organization{ID: "t-abc", DisplayName: "Acme Dental", Status: models.OrgStatusSuspended}); err != nil {
		t.Fatal(err)
	}
	handler := NewTenantMiddlewareWithConfig(TenantMiddlewareConfig{
		Persistence: persistence, HostedMode: true, PortalURL: "https://msp.example.com/portal",
	}).Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept", "text/html,*/*;q=0.8")
		req.AddCookie(&http.Cookie{Name: CookieNameOrgID, Value: "t-abc"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	page := get("/alerts/overview")
	body := page.Body.String()
	if page.Code != http.StatusForbidden || !strings.Contains(body, "This client is suspended") || !strings.Contains(body, `href="https://msp.example.com/portal"`) {
		t.Fatalf("page = %d %s", page.Code, body)
	}
	if strings.Contains(body, "Acme Dental") {
		t.Fatal("the page is served before sign-in is checked, so it must not name the client")
	}
	var envelope map[string]any
	api := get("/api/state")
	if err := json.Unmarshal(api.Body.Bytes(), &envelope); err != nil || envelope["error"] != "org_suspended" {
		t.Fatalf("API answer = %d %s", api.Code, api.Body.String())
	}
}
