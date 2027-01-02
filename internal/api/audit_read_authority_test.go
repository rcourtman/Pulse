package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// roleAuthorizer decides by saved roles, as Pulse Pro does.
type roleAuthorizer struct{}

func (roleAuthorizer) Authorize(ctx context.Context, action, resource string) (bool, error) {
	return internalauth.NewPolicyEvaluator(internalauth.GetManager()).Authorize(ctx, action, resource)
}

// The audit log opens to administrators and to roles that name it. Reading
// everything does not include it, and it brings no other administrator page.
func TestAuditLogAdmitsRolesThatNameIt(t *testing.T) {
	previousManager, previousAuthorizer := internalauth.GetManager(), internalauth.GetAuthorizer()
	internalauth.SetAuthorizer(roleAuthorizer{})
	t.Cleanup(func() {
		internalauth.SetAuthorizer(previousAuthorizer)
		internalauth.SetManager(previousManager)
	})
	router := newProxyAuthRouter(t)
	manager := internalauth.GetExtendedManager() // the router installs its own
	if manager == nil {
		t.Fatal("no role store")
	}
	for id, permissions := range map[string][]internalauth.Permission{
		"custom": {{Action: "read", Resource: "audit_logs"}},
		"barred": {{Action: "read", Resource: "*", Effect: internalauth.EffectDeny}},
	} {
		if err := manager.SaveRole(internalauth.Role{ID: id, Name: id, Permissions: permissions}); err != nil {
			t.Fatal(err)
		}
	}
	reads := []string{
		"/api/audit", "/api/audit/", "/api/audit/event-1/verify", "/api/audit/export", "/api/audit/summary",
		"/api/audit/actions", "/api/audit/actions/a-1/events", "/api/audit/exports",
	}
	others := []string{"/api/admin/webhooks/audit", "/api/admin/roles", "/api/admin/users", "/api/system/settings", "/api/logs/level"}

	for _, tc := range []struct {
		name  string
		roles []string
		audit bool
	}{
		{"auditor", []string{internalauth.RoleAuditor}, true},
		{"custom", []string{"custom"}, true},
		{"viewer and auditor", []string{internalauth.RoleViewer, internalauth.RoleAuditor}, true},
		{"viewer", []string{internalauth.RoleViewer}, false},
		{"operator", []string{internalauth.RoleOperator}, false},
		{"auditor barred by another role", []string{internalauth.RoleAuditor, "barred"}, false},
		{"no role", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := "user-" + strconv.FormatInt(time.Now().UnixNano(), 10)
			if err := manager.UpdateUserRoles(user, tc.roles); err != nil {
				t.Fatal(err)
			}
			session := "audit-read-" + user
			GetSessionStore().CreateSession(session, time.Hour, "agent", "127.0.0.1", user)
			signIn := map[string]func(*http.Request){
				"session": func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieNameSession, Value: session}) },
				"proxy": func(r *http.Request) {
					r.Header.Set("X-Proxy-Secret", "proxy-secret")
					r.Header.Set("X-Proxy-User", user)
					r.Header.Set("X-Proxy-Roles", "user")
				},
			}
			for method, apply := range signIn {
				get := func(path string) int {
					req := httptest.NewRequest(http.MethodGet, path, nil)
					apply(req)
					rec := httptest.NewRecorder()
					router.Handler().ServeHTTP(rec, req)
					return rec.Code
				}
				for _, path := range reads {
					// Without a Pro licence, a request that is let in stops at 402.
					want := http.StatusForbidden
					if tc.audit {
						want = http.StatusPaymentRequired
					}
					if code := get(path); code != want {
						t.Errorf("%s %s = %d, want %d", method, path, code, want)
					}
				}
				for _, path := range others {
					if code := get(path); code != http.StatusForbidden {
						t.Errorf("%s %s = %d, want 403", method, path, code)
					}
				}
				req := httptest.NewRequest(http.MethodGet, "/api/security/status", nil)
				apply(req)
				if got := requestHoldsAuditReadGrant(router.config, roleAuthorizer{}, req); got != tc.audit {
					t.Errorf("%s grant = %v, want %v", method, got, tc.audit)
				}
				inOrg := req.WithContext(context.WithValue(req.Context(), OrgContextKey, &models.Organization{ID: "org-a"}))
				if requestHoldsAuditReadGrant(router.config, roleAuthorizer{}, inOrg) {
					t.Errorf("%s: an organization must not open the instance's audit log", method)
				}
				caps := router.securityStatusSettingsCapabilitiesFromSnapshot(router.buildSecurityStatusAuthSnapshot(req))
				if want := (securityStatusSettingsCapabilities{AuditLog: tc.audit, AlertPolicyWrite: caps.AlertPolicyWrite}); caps != want {
					t.Errorf("%s capabilities = %+v, want %+v", method, caps, want)
				}
			}
		})
	}
}
