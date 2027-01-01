package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestOrganizationListsLeaveOutOnlyTheDamagedOne(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	defer SetMultiTenantEnabled(false)
	SetMultiTenantEnabled(true)

	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	for _, orgID := range []string{"acme", "broken"} {
		org := &models.Organization{ID: orgID, DisplayName: orgID, OwnerUserID: "alice",
			PendingInvitations: []models.OrganizationInvitation{{UserID: "bob", Role: models.OrgRoleViewer}}}
		if err := persistence.SaveOrganization(org); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(baseDir, "orgs", "broken", "org.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewOrgHandlers(persistence, nil)

	rec := httptest.NewRecorder()
	h.HandleListOrgs(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/orgs", nil), "alice"))
	var orgs []models.Organization
	if err := json.Unmarshal(rec.Body.Bytes(), &orgs); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("list = %d %s (%v)", rec.Code, rec.Body, err)
	}
	listed := map[string]bool{}
	for _, org := range orgs {
		listed[org.ID] = true
	}
	if !listed["acme"] || listed["broken"] {
		t.Fatalf("listed = %v, want acme without broken", listed)
	}

	rec = httptest.NewRecorder()
	h.HandleListMyInvitations(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/org-invitations", nil), "bob"))
	var invitations []organizationUserInvitationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &invitations); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("invitations = %d %s (%v)", rec.Code, rec.Body, err)
	}
	if len(invitations) != 1 || invitations[0].OrgID != "acme" {
		t.Fatalf("invitations = %+v, want the one for acme", invitations)
	}
}
