package stripe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/account"
	cpauth "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auth"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Someone invited before they have a Pulse account joins at their first
// sign-in. The client workspaces that already exist have to admit them.
func TestAcceptedInvitationReachesExistingWorkspaces(t *testing.T) {
	reg := newStripeTestRegistry(t)
	tenantsDir := t.TempDir()
	p := newTestProvisioner(t, reg, tenantsDir, nil, true)

	const accountID, email = "a-invite", "new.tech@msp.example"
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	seedWorkspaceBilling(t, reg, accountID)
	if err := reg.CreateUser(&registry.User{ID: "u_owner", Email: "owner@msp.example"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{AccountID: accountID, UserID: "u_owner", Role: registry.MemberRoleOwner}); err != nil {
		t.Fatal(err)
	}
	tenant, err := p.ProvisionWorkspace(context.Background(), accountID, "Client")
	if err != nil {
		t.Fatalf("ProvisionWorkspace: %v", err)
	}

	svc, err := cpauth.NewService(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	mux := http.NewServeMux()
	mux.Handle("POST /api/accounts/{account_id}/members", account.HandleInviteMember(reg, p))
	mux.Handle("/auth/magic-link/verify", cpauth.HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal", p))

	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/members", strings.NewReader(`{"email":"`+email+`","role":"tech"}`))
	req.Header.Set("X-User-Role", string(registry.MemberRoleOwner))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("invite status = %d, want %d (body=%q)", rec.Code, http.StatusAccepted, rec.Body.String())
	}

	signIn := func() string {
		t.Helper()
		token, err := svc.GeneratePortalToken(email, "")
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil))
		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("sign-in status = %d (body=%q)", rec.Code, rec.Body.String())
		}
		user, err := reg.GetUserByEmail(email)
		if err != nil || user == nil {
			t.Fatalf("GetUserByEmail = %v, %v", user, err)
		}
		return user.ID
	}

	// A workspace that cannot be updated leaves the invitation pending, so the
	// next sign-in tries again instead of joining a member it does not admit.
	orgFile := filepath.Join(tenantsDir, tenant.ID, "orgs", tenant.ID, "org.json")
	original, err := os.ReadFile(orgFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	userID := signIn()
	if membership, err := reg.GetMembership(accountID, userID); err != nil || membership != nil {
		t.Errorf("membership while a workspace is unreadable = %+v, err = %v", membership, err)
	}
	if err := os.WriteFile(orgFile, original, 0o600); err != nil {
		t.Fatal(err)
	}

	signIn()
	if membership, err := reg.GetMembership(accountID, userID); err != nil || membership == nil || membership.Role != registry.MemberRoleTech {
		t.Fatalf("membership after sign-in = %+v, err = %v", membership, err)
	}
	org, err := config.NewMultiTenantPersistence(filepath.Join(tenantsDir, tenant.ID)).LoadOrganizationStrict(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := org.GetMemberRoleByUserID(userID); got != models.OrgRoleEditor {
		t.Fatalf("role of the new teammate in the existing workspace = %q, want %q", got, models.OrgRoleEditor)
	}
}
