package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Tokens are stored with the instance, not in an organization's own config. A
// Patrol handler that checked the token a second time against that config
// answered 401 "Invalid API token" to a token the route had just accepted.
func TestPatrolFindingRoutesAcceptOrgBoundToken(t *testing.T) {
	defer SetMultiTenantEnabled(false)
	SetMultiTenantEnabled(true)
	t.Setenv("PULSE_DEV", "true")

	const raw = "org-a-patrol-token-123.12345678"
	record := newTokenRecord(t, raw, []string{config.ScopeAIExecute, config.ScopeMonitoringRead}, nil)
	record.OrgID = "org-a"
	cfg := newTestConfigWithTokens(t, record)

	mtp := config.NewMultiTenantPersistence(cfg.DataPath)
	for _, orgID := range []string{"org-a", "org-b"} {
		if err := mtp.SaveOrganization(&models.Organization{
			ID: orgID, DisplayName: strings.ToUpper(orgID), OwnerUserID: "admin",
			Members: []models.OrganizationMember{{UserID: "admin", Role: models.OrgRoleOwner, AddedAt: time.Now().UTC()}},
		}); err != nil {
			t.Fatalf("save organization %s: %v", orgID, err)
		}
	}
	router := newMultiTenantRouter(t, cfg)
	router.aiSettingsHandler.SetMultiTenantMonitor(router.mtMonitor)

	call := func(method, path, body, orgID, token string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Token", token)
		req.Header.Set("X-Pulse-Org-ID", orgID)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec.Code
	}

	for _, path := range []string{"/api/ai/patrol/suppressions", "/api/ai/patrol/dismissed", "/api/ai/patrol/history"} {
		if code := call(http.MethodGet, path, "", "org-a", raw); code != http.StatusOK {
			t.Errorf("GET %s with the organization's token: status %d, want 200", path, code)
		}
		if code := call(http.MethodGet, path, "", "org-b", raw); code != http.StatusForbidden {
			t.Errorf("GET %s in another organization: status %d, want 403", path, code)
		}
		if code := call(http.MethodGet, path, "", "org-a", "not-a-token"); code != http.StatusUnauthorized {
			t.Errorf("GET %s with an unknown token: status %d, want 401", path, code)
		}
	}
	for _, action := range []string{"acknowledge", "dismiss", "snooze", "resolve"} {
		path := "/api/ai/patrol/" + action
		if code := call(http.MethodPost, path, `{"finding_id":"none"}`, "org-a", raw); code == http.StatusUnauthorized {
			t.Errorf("POST %s refused the organization's token as invalid", path)
		}
	}
}
