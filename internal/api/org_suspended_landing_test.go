package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A technician works for several customers. Suspending the first one must not
// shut the technician out of the others.
func TestSuspendedOrganizationDoesNotShutMembersOutOfTheOthers(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	defer SetMultiTenantEnabled(false)
	SetMultiTenantEnabled(true)

	persistence := config.NewMultiTenantPersistence(t.TempDir())
	save := func(id string, status models.OrgStatus) {
		t.Helper()
		if err := persistence.SaveOrganization(&models.Organization{ID: id, DisplayName: id, Status: status,
			OwnerUserID: "admin", Members: []models.OrganizationMember{{UserID: "tech", Role: models.OrgRoleEditor}}}); err != nil {
			t.Fatal(err)
		}
	}
	save("acme", models.OrgStatusSuspended)
	save("birch", models.OrgStatusActive)
	checker := newOrgAccessChecker(&config.Config{}, persistence, false)

	if got := checker.LandingOrgID(context.Background(), "tech"); got != "birch" {
		t.Fatalf("landing organization = %q, want the one that is open", got)
	}

	var served string
	handler := NewTenantMiddlewareWithConfig(TenantMiddlewareConfig{Persistence: persistence, AuthChecker: checker}).
		Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { served = GetOrgID(r.Context()) }))
	for path, want := range map[string]int{
		"/": http.StatusOK, "/api/orgs": http.StatusOK, "/api/security/status": http.StatusOK, "/api/logout": http.StatusOK,
		"/api/health": http.StatusForbidden, "/api/state": http.StatusForbidden, "/api/resources": http.StatusForbidden, "/ws": http.StatusForbidden,
	} {
		served = ""
		req := withUser(httptest.NewRequest(http.MethodGet, path, nil), "tech")
		req.AddCookie(&http.Cookie{Name: CookieNameOrgID, Value: "acme"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s with a suspended selection = %d, want %d", path, rec.Code, want)
		}
		if want == http.StatusOK && served != "default" {
			t.Errorf("%s was served in %q, want it outside the suspended organization", path, served)
		}
	}

	birch, err := persistence.LoadOrganization("birch")
	if err != nil {
		t.Fatal(err)
	}
	birch.Status = models.OrgStatusPendingDeletion
	if err := persistence.SaveOrganization(birch); err != nil {
		t.Fatal(err)
	}
	if got := checker.LandingOrgID(context.Background(), "tech"); got != "acme" {
		t.Fatalf("landing organization = %q, want the first one when none is open", got)
	}
}
