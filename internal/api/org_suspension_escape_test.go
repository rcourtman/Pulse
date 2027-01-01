package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

// The tenant middleware checks the organization a request selects, not the one
// its path names, so an owner reaches these routes by selecting another. Deleting
// a suspended organization and creating it again would lift the suspension.
func TestOwnerCannotDeleteASuspendedOrganization(t *testing.T) {
	router := notificationAuthorityRouter(t)
	setStatus := func(status models.OrgStatus, suspendedAt *time.Time) {
		org, err := router.multiTenant.LoadOrganizationStrict("org-a")
		require.NoError(t, err)
		org.Status, org.SuspendedAt = status, suspendedAt
		require.NoError(t, router.multiTenant.SaveOrganization(org))
	}
	other, err := router.multiTenant.LoadOrganizationStrict("org-b")
	require.NoError(t, err)
	other.Members = append(other.Members, models.OrganizationMember{UserID: "org-a-owner", Role: models.OrgRoleViewer, AddedAt: time.Now()})
	require.NoError(t, router.multiTenant.SaveOrganization(other))

	since := time.Now()
	for _, held := range []struct {
		status models.OrgStatus
		since  *time.Time
	}{
		{models.OrgStatusSuspended, &since},
		{models.OrgStatusSuspended, nil},
		// The administrator scheduled a suspended organization for deletion.
		{models.OrgStatusPendingDeletion, &since},
	} {
		setStatus(held.status, held.since)
		rec := notificationAuthorityRequest(t, router, http.MethodDelete, "/api/orgs/org-a", "", "org-a-owner", "org-b")
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "org_suspended")
		require.True(t, router.multiTenant.OrgExists("org-a"))
	}

	setStatus(models.OrgStatusActive, nil)
	rec := notificationAuthorityRequest(t, router, http.MethodDelete, "/api/orgs/org-a", "", "org-a-owner", "org-b")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.False(t, router.multiTenant.OrgExists("org-a"))
}

func TestOnlyThePlatformAdminSoftDeletesASuspendedOrganization(t *testing.T) {
	for _, tc := range []struct {
		name string
		from models.OrgStatus
		sign func(*http.Request)
		want int
	}{
		{"owner of a suspended organization", models.OrgStatusSuspended, signSession("alice"), http.StatusForbidden},
		{"owner of an active organization", models.OrgStatusActive, signSession("alice"), http.StatusOK},
		{"platform admin password", models.OrgStatusSuspended, func(req *http.Request) { req.SetBasicAuth("admin", "Password!1") }, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := newHostedAuthzTestRouter(t)
			org, err := router.multiTenant.LoadOrganizationStrict("acme")
			require.NoError(t, err)
			org.Status = tc.from
			require.NoError(t, router.multiTenant.SaveOrganization(org))
			req := httptest.NewRequest(http.MethodPost, "/api/admin/orgs/acme/soft-delete", strings.NewReader(`{"retention_days":1}`))
			tc.sign(req)
			rec := httptest.NewRecorder()
			router.mux.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())

			org, err = router.multiTenant.LoadOrganizationStrict("acme")
			require.NoError(t, err)
			want := tc.from
			if tc.want == http.StatusOK {
				want = models.OrgStatusPendingDeletion
			}
			require.Equal(t, want, models.NormalizeOrgStatus(org.Status))
		})
	}
}

func signSession(user string) func(*http.Request) {
	return func(req *http.Request) {
		session := "suspension-" + user
		GetSessionStore().CreateSession(session, time.Hour, "agent", "127.0.0.1", user)
		req.AddCookie(&http.Cookie{Name: "pulse_session", Value: session})
	}
}
