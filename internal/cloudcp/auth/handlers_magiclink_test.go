package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/pkg/cloudauth"
)

func TestHandleMagicLinkVerifyPortalTargetCreatesPortalSession(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	token, err := svc.GeneratePortalToken("portal@example.com", "")
	if err != nil {
		t.Fatalf("GeneratePortalToken: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
	rec := httptest.NewRecorder()

	HandleMagicLinkVerify(svc, reg, filepath.Join(dir, "tenants"), "cloud.example.com", "/portal")(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/portal" {
		t.Fatalf("location=%q, want %q", got, "/portal")
	}
	cookie := rec.Result().Cookies()
	if len(cookie) == 0 || cookie[0].Name != SessionCookieName || strings.TrimSpace(cookie[0].Value) == "" {
		t.Fatalf("expected %s session cookie, got %#v", SessionCookieName, cookie)
	}

	user, err := reg.GetUserByEmail("portal@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user == nil {
		t.Fatal("expected portal user to be created")
	}
	accountIDs, err := reg.ListAccountsByUser(user.ID)
	if err != nil {
		t.Fatalf("ListAccountsByUser: %v", err)
	}
	if len(accountIDs) != 0 {
		t.Fatalf("accountIDs=%v, want no memberships for portal-only login", accountIDs)
	}
}

func TestHandleMagicLinkVerifyPortalTargetAcceptsPendingAccountInvitations(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Invited Account",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := reg.UpsertInvitation(&registry.AccountInvitation{
		AccountID: accountID,
		Email:     "portal@example.com",
		Role:      registry.MemberRoleTech,
	}); err != nil {
		t.Fatalf("UpsertInvitation: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	token, err := svc.GeneratePortalToken("portal@example.com", "")
	if err != nil {
		t.Fatalf("GeneratePortalToken: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
	rec := httptest.NewRecorder()

	HandleMagicLinkVerify(svc, reg, filepath.Join(dir, "tenants"), "cloud.example.com", "/portal")(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}

	user, err := reg.GetUserByEmail("portal@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user == nil {
		t.Fatal("expected portal user to be created")
	}
	membership, err := reg.GetMembership(accountID, user.ID)
	if err != nil {
		t.Fatalf("GetMembership: %v", err)
	}
	if membership == nil {
		t.Fatal("expected pending invitation to become membership")
	}
	if membership.Role != registry.MemberRoleTech {
		t.Fatalf("membership.Role = %q, want %q", membership.Role, registry.MemberRoleTech)
	}
	invitation, err := reg.GetInvitationByAccountAndEmail(accountID, "portal@example.com")
	if err != nil {
		t.Fatalf("GetInvitationByAccountAndEmail: %v", err)
	}
	if invitation != nil {
		t.Fatalf("expected accepted invitation to be removed, got %+v", invitation)
	}
}

func TestHandleMagicLinkVerifyTenantTargetStillRedirectsToTenantHandoff(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindIndividual,
		DisplayName: "Hosted Account",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := reg.Create(&registry.Tenant{
		ID:          "t-tenant-1",
		AccountID:   accountID,
		Email:       "tenant@example.com",
		DisplayName: "Hosted Workspace",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}

	tenantsDir := filepath.Join(dir, "tenants")
	tenantDir := filepath.Join(tenantsDir, "t-tenant-1")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant dir: %v", err)
	}
	handoffKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDir, cloudauth.HandoffKeyFile), handoffKey, 0o600); err != nil {
		t.Fatalf("WriteFile handoff key: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	token, err := svc.GenerateToken("tenant@example.com", "t-tenant-1")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
	rec := httptest.NewRecorder()

	HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal")(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://t-tenant-1.cloud.example.com/auth/cloud-handoff?token=") {
		t.Fatalf("location=%q, want tenant handoff redirect", location)
	}
	user, err := reg.GetUserByEmail("tenant@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user == nil {
		t.Fatal("expected tenant user to exist")
	}
	membership, err := reg.GetMembership(accountID, user.ID)
	if err != nil {
		t.Fatalf("GetMembership: %v", err)
	}
	if membership == nil {
		t.Fatal("expected tenant owner membership to be created")
	}

	handoffToken := strings.TrimPrefix(location, "https://t-tenant-1.cloud.example.com/auth/cloud-handoff?token=")
	handoffToken, err = url.QueryUnescape(handoffToken)
	if err != nil {
		t.Fatalf("QueryUnescape handoff token: %v", err)
	}
	claims, err := cloudauth.VerifyClaimsWithExpiry(handoffKey, handoffToken)
	if err != nil {
		t.Fatalf("VerifyClaimsWithExpiry: %v", err)
	}
	if claims.Email != "tenant@example.com" {
		t.Fatalf("claims.Email = %q, want %q", claims.Email, "tenant@example.com")
	}
	if claims.TenantID != "t-tenant-1" {
		t.Fatalf("claims.TenantID = %q, want %q", claims.TenantID, "t-tenant-1")
	}
	if claims.AccountID != accountID {
		t.Fatalf("claims.AccountID = %q, want %q", claims.AccountID, accountID)
	}
	if claims.Role != string(registry.MemberRoleOwner) {
		t.Fatalf("claims.Role = %q, want %q", claims.Role, registry.MemberRoleOwner)
	}
	if strings.TrimSpace(claims.UserID) == "" {
		t.Fatal("expected claims.UserID to be populated")
	}
}

func TestHandleMagicLinkVerifyTenantTargetRejectsMissingStableIdentity(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	if err := reg.Create(&registry.Tenant{
		ID:          "t-tenant-no-account",
		Email:       "tenant@example.com",
		DisplayName: "Hosted Workspace",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}

	tenantsDir := filepath.Join(dir, "tenants")
	tenantDir := filepath.Join(tenantsDir, "t-tenant-no-account")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant dir: %v", err)
	}
	handoffKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDir, cloudauth.HandoffKeyFile), handoffKey, 0o600); err != nil {
		t.Fatalf("WriteFile handoff key: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	token, err := svc.GenerateToken("tenant@example.com", "t-tenant-no-account")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
	rec := httptest.NewRecorder()

	HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal")(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("location=%q, want no tenant handoff redirect", rec.Header().Get("Location"))
	}
	user, err := reg.GetUserByEmail("tenant@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user != nil {
		t.Fatalf("user = %+v, want nil", user)
	}
}

func TestHandleMagicLinkVerifyTenantTargetRejectsEmailShapedRegistryUserID(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindIndividual,
		DisplayName: "Hosted Account",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := reg.Create(&registry.Tenant{
		ID:          "t-tenant-email-user",
		AccountID:   accountID,
		Email:       "tenant@example.com",
		DisplayName: "Hosted Workspace",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    "tenant@example.com",
		Email: "tenant@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	tenantsDir := filepath.Join(dir, "tenants")
	tenantDir := filepath.Join(tenantsDir, "t-tenant-email-user")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant dir: %v", err)
	}
	handoffKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDir, cloudauth.HandoffKeyFile), handoffKey, 0o600); err != nil {
		t.Fatalf("WriteFile handoff key: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	token, err := svc.GenerateToken("tenant@example.com", "t-tenant-email-user")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
	rec := httptest.NewRecorder()

	HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal")(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("location=%q, want no tenant handoff redirect", rec.Header().Get("Location"))
	}
	membership, err := reg.GetMembership(accountID, "tenant@example.com")
	if err != nil {
		t.Fatalf("GetMembership: %v", err)
	}
	if membership != nil {
		t.Fatalf("membership = %+v, want nil", membership)
	}
}

func TestHandleMagicLinkVerifyDoesNotRestoreRemovedAccountMember(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindIndividual,
		DisplayName: "Hosted Account",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	// The workspace keeps the checkout contact email of the member who bought it.
	if err := reg.Create(&registry.Tenant{
		ID:          "t-tenant-removed",
		AccountID:   accountID,
		Email:       "buyer@example.com",
		DisplayName: "Hosted Workspace",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}
	for _, user := range []*registry.User{
		{ID: "u_buyer", Email: "buyer@example.com"},
		{ID: "u_owner", Email: "owner@example.com"},
	} {
		if err := reg.CreateUser(user); err != nil {
			t.Fatalf("CreateUser(%s): %v", user.ID, err)
		}
		if err := reg.CreateMembership(&registry.AccountMembership{
			AccountID: accountID,
			UserID:    user.ID,
			Role:      registry.MemberRoleOwner,
		}); err != nil {
			t.Fatalf("CreateMembership(%s): %v", user.ID, err)
		}
	}

	tenantsDir := filepath.Join(dir, "tenants")
	tenantDir := filepath.Join(tenantsDir, "t-tenant-removed")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant dir: %v", err)
	}
	handoffKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDir, cloudauth.HandoffKeyFile), handoffKey, 0o600); err != nil {
		t.Fatalf("WriteFile handoff key: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	verify := func(t *testing.T, generate func(email, tenantID string) (string, error)) *httptest.ResponseRecorder {
		t.Helper()
		token, err := generate("buyer@example.com", "t-tenant-removed")
		if err != nil {
			t.Fatalf("generate magic link token: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
		rec := httptest.NewRecorder()
		HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal")(rec, req)
		return rec
	}

	// While the buyer is still a member, the tenant-bound link signs them in.
	if rec := verify(t, svc.GenerateToken); rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("member status=%d body=%q", rec.Code, rec.Body.String())
	}

	if err := reg.DeleteMembership(accountID, "u_buyer"); err != nil {
		t.Fatalf("DeleteMembership: %v", err)
	}

	for _, tc := range []struct {
		name     string
		generate func(email, tenantID string) (string, error)
	}{
		{name: "tenant target", generate: svc.GenerateToken},
		{name: "portal target", generate: svc.GeneratePortalToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := verify(t, tc.generate)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusForbidden, rec.Body.String())
			}
			if got := rec.Header().Get("Location"); got != "" {
				t.Fatalf("location=%q, want no redirect", got)
			}
			if cookies := rec.Result().Cookies(); len(cookies) != 0 {
				t.Fatalf("cookies=%#v, want no session", cookies)
			}
			membership, err := reg.GetMembership(accountID, "u_buyer")
			if err != nil {
				t.Fatalf("GetMembership: %v", err)
			}
			if membership != nil {
				t.Fatalf("membership = %+v, want removed member to stay removed", membership)
			}
		})
	}

	members, err := reg.ListMembersByAccount(accountID)
	if err != nil {
		t.Fatalf("ListMembersByAccount: %v", err)
	}
	if len(members) != 1 || members[0].UserID != "u_owner" {
		t.Fatalf("members = %+v, want only the remaining owner", members)
	}
}

func TestHandleMagicLinkVerifyInvalidOrExpiredRedirectsWithAuthExpiredQuery(t *testing.T) {
	dir := t.TempDir()
	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	handler := HandleMagicLinkVerify(svc, reg, filepath.Join(dir, "tenants"), "cloud.example.com", "/portal")

	t.Run("browser request redirects to portal with auth=expired", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token=expired-or-used-token", nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		rec := httptest.NewRecorder()

		handler(rec, req)

		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("status=%d, want %d", rec.Code, http.StatusTemporaryRedirect)
		}
		if got := rec.Header().Get("Location"); got != "/portal?auth=expired" {
			t.Fatalf("location=%q, want %q", got, "/portal?auth=expired")
		}
	})

	t.Run("json request returns 400 invalid_token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token=expired-or-used-token", nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()

		handler(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status=%d, want %d", rec.Code, http.StatusBadRequest)
		}
		if !strings.Contains(rec.Body.String(), `"invalid_token"`) {
			t.Fatalf("body=%q, want invalid_token error", rec.Body.String())
		}
	})
}

type stubWorkspaceAccessSyncer struct {
	calls []struct {
		accountID string
		userID    string
		role      registry.MemberRole
	}
	err error
}

func (s *stubWorkspaceAccessSyncer) SyncWorkspaceAccess(_ context.Context, accountID, userID string, role registry.MemberRole) error {
	s.calls = append(s.calls, struct {
		accountID string
		userID    string
		role      registry.MemberRole
	}{accountID: accountID, userID: userID, role: role})
	return s.err
}

func TestHandleMagicLinkVerifyTenantTargetUsesActualMembershipRole(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := reg.Create(&registry.Tenant{
		ID:          "t-tenant-roles",
		AccountID:   accountID,
		Email:       "owner@example.com",
		DisplayName: "Client Workspace",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}

	tenantsDir := filepath.Join(dir, "tenants")
	tenantDir := filepath.Join(tenantsDir, "t-tenant-roles")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant dir: %v", err)
	}
	handoffKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDir, cloudauth.HandoffKeyFile), handoffKey, 0o600); err != nil {
		t.Fatalf("WriteFile handoff key: %v", err)
	}

	for _, tc := range []struct {
		id    string
		email string
		role  registry.MemberRole
	}{
		{id: "u_owner", email: "owner@example.com", role: registry.MemberRoleOwner},
		{id: "u_admin", email: "admin@example.com", role: registry.MemberRoleAdmin},
		{id: "u_tech", email: "tech@example.com", role: registry.MemberRoleTech},
		{id: "u_ro", email: "viewer@example.com", role: registry.MemberRoleReadOnly},
	} {
		if err := reg.CreateUser(&registry.User{ID: tc.id, Email: tc.email}); err != nil {
			t.Fatalf("CreateUser(%s): %v", tc.id, err)
		}
		if err := reg.CreateMembership(&registry.AccountMembership{
			AccountID: accountID,
			UserID:    tc.id,
			Role:      tc.role,
		}); err != nil {
			t.Fatalf("CreateMembership(%s): %v", tc.id, err)
		}
	}
	if err := reg.UpsertInvitation(&registry.AccountInvitation{
		AccountID: accountID,
		Email:     "invited-ro@example.com",
		Role:      registry.MemberRoleReadOnly,
	}); err != nil {
		t.Fatalf("UpsertInvitation: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	syncer := &stubWorkspaceAccessSyncer{}
	handler := HandleMagicLinkVerify(svc, reg, tenantsDir, "cloud.example.com", "/portal", syncer)

	for _, tc := range []struct {
		email    string
		wantRole registry.MemberRole
	}{
		{email: "owner@example.com", wantRole: registry.MemberRoleOwner},
		{email: "admin@example.com", wantRole: registry.MemberRoleAdmin},
		{email: "tech@example.com", wantRole: registry.MemberRoleTech},
		{email: "viewer@example.com", wantRole: registry.MemberRoleReadOnly},
		{email: "invited-ro@example.com", wantRole: registry.MemberRoleReadOnly},
	} {
		t.Run(string(tc.wantRole)+"-"+tc.email, func(t *testing.T) {
			token, err := svc.GenerateToken(tc.email, "t-tenant-roles")
			if err != nil {
				t.Fatalf("GenerateToken: %v", err)
			}
			req := httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+token, nil)
			rec := httptest.NewRecorder()
			handler(rec, req)

			if rec.Code != http.StatusTemporaryRedirect {
				t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusTemporaryRedirect, rec.Body.String())
			}
			location := rec.Header().Get("Location")
			prefix := "https://t-tenant-roles.cloud.example.com/auth/cloud-handoff?token="
			if !strings.HasPrefix(location, prefix) {
				t.Fatalf("location=%q, want prefix %q", location, prefix)
			}
			handoffToken, err := url.QueryUnescape(strings.TrimPrefix(location, prefix))
			if err != nil {
				t.Fatalf("QueryUnescape: %v", err)
			}
			claims, err := cloudauth.VerifyClaimsWithExpiry(handoffKey, handoffToken)
			if err != nil {
				t.Fatalf("VerifyClaimsWithExpiry: %v", err)
			}
			if claims.Role != string(tc.wantRole) {
				t.Fatalf("claims.Role = %q, want %q", claims.Role, tc.wantRole)
			}
		})
	}
	if len(syncer.calls) != 1 || syncer.calls[0].accountID != accountID || syncer.calls[0].role != registry.MemberRoleReadOnly {
		t.Fatalf("syncer calls = %+v, want 1 call for invited-ro read_only", syncer.calls)
	}
}

func TestHandleMagicLinkVerifyPortalTargetSyncsWorkspaceAccessAndPreservesInviteOnFailure(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := reg.UpsertInvitation(&registry.AccountInvitation{
		AccountID: accountID,
		Email:     "teammate@msp.com",
		Role:      registry.MemberRoleTech,
	}); err != nil {
		t.Fatalf("UpsertInvitation: %v", err)
	}

	svc, err := NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(svc.Close)

	syncer := &stubWorkspaceAccessSyncer{err: errors.New("workspace org.json unavailable")}
	handler := HandleMagicLinkVerify(svc, reg, filepath.Join(dir, "tenants"), "cloud.example.com", "/portal", syncer)

	// First attempt fails workspace sync: invitation must stay pending and no membership/session issued.
	tok1, err := svc.GeneratePortalToken("teammate@msp.com", "")
	if err != nil {
		t.Fatalf("GeneratePortalToken(1): %v", err)
	}
	rec1 := httptest.NewRecorder()
	handler(rec1, httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+tok1, nil))
	if rec1.Code != http.StatusInternalServerError {
		t.Fatalf("failed sync status=%d, want 500 body=%q", rec1.Code, rec1.Body.String())
	}
	if len(rec1.Result().Cookies()) != 0 {
		t.Fatalf("failed sync should not issue session cookie, got %#v", rec1.Result().Cookies())
	}
	pending, err := reg.GetInvitationByAccountAndEmail(accountID, "teammate@msp.com")
	if err != nil || pending == nil {
		t.Fatalf("pending invitation must remain after sync failure, got (%+v, %v)", pending, err)
	}
	user, err := reg.GetUserByEmail("teammate@msp.com")
	if err != nil || user == nil {
		t.Fatalf("GetUserByEmail: (%+v, %v)", user, err)
	}
	if m, err := reg.GetMembership(accountID, user.ID); err != nil || m != nil {
		t.Fatalf("membership must not be committed before sync succeeds, got (%+v, %v)", m, err)
	}

	// Second attempt after workspace sync recovers: syncs, accepts invitation, and issues session.
	syncer.err = nil
	tok2, err := svc.GeneratePortalToken("teammate@msp.com", "")
	if err != nil {
		t.Fatalf("GeneratePortalToken(2): %v", err)
	}
	rec2 := httptest.NewRecorder()
	handler(rec2, httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+tok2, nil))
	if rec2.Code != http.StatusTemporaryRedirect || rec2.Header().Get("Location") != "/portal" {
		t.Fatalf("retry status=%d location=%q, want 307 /portal", rec2.Code, rec2.Header().Get("Location"))
	}
	if m, err := reg.GetMembership(accountID, user.ID); err != nil || m == nil || m.Role != registry.MemberRoleTech {
		t.Fatalf("membership = (%+v, %v), want tech", m, err)
	}
	if inv, err := reg.GetInvitationByAccountAndEmail(accountID, "teammate@msp.com"); err != nil || inv != nil {
		t.Fatalf("accepted invitation must be cleared, got (%+v, %v)", inv, err)
	}
	if len(syncer.calls) != 2 || syncer.calls[1].userID != user.ID || syncer.calls[1].role != registry.MemberRoleTech {
		t.Fatalf("syncer calls = %+v, want 2 calls for %s/tech", syncer.calls, user.ID)
	}
}
