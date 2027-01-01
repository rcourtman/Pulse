package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func newHostedAuthzTestRouter(t *testing.T) *Router {
	t.Helper()
	useSAMLTestAuthStores(t)
	baseDir := t.TempDir()

	hashed, err := internalauth.HashPassword("Password!1")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	mtp := config.NewMultiTenantPersistence(baseDir)
	if err := mtp.SaveOrganization(&models.Organization{
		ID:          "acme",
		DisplayName: "Acme",
		OwnerUserID: "alice",
		Members: []models.OrganizationMember{
			{UserID: "alice", Role: models.OrgRoleOwner, AddedAt: time.Now()},
		},
	}); err != nil {
		t.Fatalf("seed org acme: %v", err)
	}
	if err := mtp.SaveOrganization(&models.Organization{
		ID:          "beta",
		DisplayName: "Beta",
		OwnerUserID: "bob",
		Members: []models.OrganizationMember{
			{UserID: "bob", Role: models.OrgRoleOwner, AddedAt: time.Now()},
		},
	}); err != nil {
		t.Fatalf("seed org beta: %v", err)
	}

	router := &Router{
		mux:         http.NewServeMux(),
		config:      &config.Config{DataPath: baseDir, AuthUser: "admin", AuthPass: hashed},
		multiTenant: mtp,
		hostedMode:  true,
	}
	router.registerHostedRoutes(nil, nil, nil)
	t.Cleanup(func() {
		if router.signupRateLimiter != nil {
			router.signupRateLimiter.Stop()
		}
	})
	return router
}

func newHostedAuthzNonOwnerRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "pulse_session", Value: "billing-authz-alice-session"})
	// Ensure basic auth isn't accidentally used (would be platform admin).
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("admin:wrong")))
	return req
}

func TestBillingStateAdminEndpoint_NonOwnerGets403(t *testing.T) {
	router := newHostedAuthzTestRouter(t)

	// Authenticate as alice (session user), but attempt to access bob's org.
	sessionToken := "billing-authz-alice-session"
	GetSessionStore().CreateSession(sessionToken, time.Hour, "agent", "127.0.0.1", "alice")

	req := newHostedAuthzNonOwnerRequest(http.MethodGet, "/api/admin/orgs/beta/billing-state", "")

	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHostedLifecycleSuspend_NonOwnerGets403(t *testing.T) {
	router := newHostedAuthzTestRouter(t)

	sessionToken := "billing-authz-alice-session"
	GetSessionStore().CreateSession(sessionToken, time.Hour, "agent", "127.0.0.1", "alice")

	req := newHostedAuthzNonOwnerRequest(http.MethodPost, "/api/admin/orgs/beta/suspend", `{"reason":"test"}`)
	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner suspend attempt, got %d: %s", rec.Code, rec.Body.String())
	}
}

// A suspension holds against the organization's owner. An owner who could lift
// one would not be suspended, and one who could start one could not undo it.
func TestHostedSuspensionBelongsToThePlatformAdmin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sign    func(t *testing.T, router *Router, req *http.Request)
		allowed bool
	}{
		{"organization owner", func(t *testing.T, _ *Router, req *http.Request) {
			GetSessionStore().CreateSession("suspension-owner", time.Hour, "agent", "127.0.0.1", "alice")
			req.AddCookie(&http.Cookie{Name: "pulse_session", Value: "suspension-owner"})
		}, false},
		{"organization token", func(t *testing.T, router *Router, req *http.Request) {
			signWithToken(t, router, req, "acme")
		}, false},
		{"instance token", func(t *testing.T, router *Router, req *http.Request) {
			signWithToken(t, router, req, "")
		}, false},
		{"platform admin session", func(t *testing.T, _ *Router, req *http.Request) {
			GetSessionStore().CreateSession("suspension-admin", time.Hour, "agent", "127.0.0.1", "admin")
			req.AddCookie(&http.Cookie{Name: "pulse_session", Value: "suspension-admin"})
		}, true},
		{"platform admin password", func(t *testing.T, _ *Router, req *http.Request) {
			req.SetBasicAuth("admin", "Password!1")
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for action, from := range map[string]models.OrgStatus{"suspend": models.OrgStatusActive, "unsuspend": models.OrgStatusSuspended} {
				router := newHostedAuthzTestRouter(t)
				org, err := router.multiTenant.LoadOrganization("acme")
				if err != nil {
					t.Fatal(err)
				}
				org.Status = from
				if err := router.multiTenant.SaveOrganization(org); err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPost, "/api/admin/orgs/acme/"+action, nil)
				tc.sign(t, router, req)
				rec := httptest.NewRecorder()
				router.mux.ServeHTTP(rec, req)

				org, err = router.multiTenant.LoadOrganization("acme")
				if err != nil {
					t.Fatal(err)
				}
				changed := models.NormalizeOrgStatus(org.Status) != from
				if tc.allowed {
					if rec.Code != http.StatusOK || !changed {
						t.Fatalf("%s = %d, changed %v: %s", action, rec.Code, changed, rec.Body.String())
					}
					continue
				}
				if rec.Code != http.StatusForbidden || changed {
					t.Fatalf("%s = %d, changed %v, want a refusal: %s", action, rec.Code, changed, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "Contact whoever runs the service") {
					t.Fatalf("refusal does not say who can help: %s", rec.Body.String())
				}
			}
		})
	}
}

func signWithToken(t *testing.T, router *Router, req *http.Request, orgID string) {
	t.Helper()
	const raw = "synthetic-suspension-token-0123456789abcdef"
	record, err := config.NewAPITokenRecord(raw, "suspension", []string{config.ScopeWildcard})
	if err != nil {
		t.Fatal(err)
	}
	record.OrgID = orgID
	router.config.APITokens = append(router.config.APITokens, *record)
	req.Header.Set("X-API-Token", raw)
}

func TestHostedAgentInstallCommand_NonOwnerGets403(t *testing.T) {
	router := newHostedAuthzTestRouter(t)

	sessionToken := "billing-authz-alice-session"
	GetSessionStore().CreateSession(sessionToken, time.Hour, "agent", "127.0.0.1", "alice")

	req := newHostedAuthzNonOwnerRequest(http.MethodPost, "/api/admin/orgs/beta/agent-install-command", `{"type":"pve"}`)
	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner agent install command attempt, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHostedOrganizationsList_SessionUserGets403(t *testing.T) {
	router := newHostedAuthzTestRouter(t)

	sessionToken := "billing-authz-alice-session"
	GetSessionStore().CreateSession(sessionToken, time.Hour, "agent", "127.0.0.1", "alice")

	req := newHostedAuthzNonOwnerRequest(http.MethodGet, "/api/hosted/organizations", "")
	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-platform session on hosted organizations, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHostedOrganizationsList_ConfiguredAdminSessionGets200(t *testing.T) {
	router := newHostedAuthzTestRouter(t)

	sessionToken := "billing-authz-admin-session"
	GetSessionStore().CreateSession(sessionToken, time.Hour, "agent", "127.0.0.1", "admin")

	req := httptest.NewRequest(http.MethodGet, "/api/hosted/organizations", nil)
	req.AddCookie(&http.Cookie{Name: "pulse_session", Value: sessionToken})
	rec := httptest.NewRecorder()
	router.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for configured admin session, got %d: %s", rec.Code, rec.Body.String())
	}
}
