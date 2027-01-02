package hosted

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

type mockAuthProvider struct {
	manager   AuthManager
	err       error
	calls     int
	lastOrgID string
	removeErr error
	removeIDs []string
}

func (m *mockAuthProvider) GetManager(orgID string) (AuthManager, error) {
	m.calls++
	m.lastOrgID = orgID
	if m.err != nil {
		return nil, m.err
	}
	return m.manager, nil
}

func (m *mockAuthProvider) RemoveTenant(orgID string) error {
	m.removeIDs = append(m.removeIDs, orgID)
	return m.removeErr
}

type mockAuthManager struct {
	updateErr error
	calls     int
	lastUser  string
	lastRoles []string
}

func (m *mockAuthManager) UpdateUserRoles(userID string, roles []string) error {
	m.calls++
	m.lastUser = userID
	m.lastRoles = append([]string(nil), roles...)
	return m.updateErr
}

func TestProvisionTenantSuccess(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}

	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newOrgID = func() string { return "org-success" }
	provisioner.newUserID = func() (string, error) { return "u_owner_success", nil }
	provisioner.now = func() time.Time { return time.Unix(1700000000, 0).UTC() }

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "owner@example.com",
		OrgName: "My Organization",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusCreated {
		t.Fatalf("expected status %q, got %q", ProvisionStatusCreated, result.Status)
	}
	if result.OrgID != "org-success" {
		t.Fatalf("expected org ID org-success, got %q", result.OrgID)
	}
	if result.UserID != "u_owner_success" {
		t.Fatalf("expected stable user ID u_owner_success, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}

	org, err := persistence.LoadOrganization("org-success")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.DisplayName != "My Organization" {
		t.Fatalf("expected org display name My Organization, got %q", org.DisplayName)
	}
	if org.OwnerUserID != "u_owner_success" {
		t.Fatalf("expected owner u_owner_success, got %q", org.OwnerUserID)
	}
	if org.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", org.OwnerEmail)
	}
	if len(org.Members) != 1 {
		t.Fatalf("expected 1 member, got %d", len(org.Members))
	}
	if org.Members[0].UserID != "u_owner_success" {
		t.Fatalf("expected member user ID u_owner_success, got %q", org.Members[0].UserID)
	}
	if org.Members[0].Email != "owner@example.com" {
		t.Fatalf("expected member email owner@example.com, got %q", org.Members[0].Email)
	}
	if org.Members[0].Role != models.OrgRoleOwner {
		t.Fatalf("expected owner role, got %q", org.Members[0].Role)
	}

	if authProvider.calls != 1 {
		t.Fatalf("expected GetManager to be called once, got %d", authProvider.calls)
	}
	if authProvider.lastOrgID != "org-success" {
		t.Fatalf("expected GetManager org ID org-success, got %q", authProvider.lastOrgID)
	}
	if authManager.calls != 1 {
		t.Fatalf("expected UpdateUserRoles to be called once, got %d", authManager.calls)
	}
	if authManager.lastUser != "u_owner_success" {
		t.Fatalf("expected UpdateUserRoles for u_owner_success, got %q", authManager.lastUser)
	}
	if len(authManager.lastRoles) != 1 || authManager.lastRoles[0] != auth.RoleAdmin {
		t.Fatalf("expected roles [%s], got %v", auth.RoleAdmin, authManager.lastRoles)
	}
}

func TestProvisionTenantIdempotentDuplicateEmail(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)

	existingOrg := &models.Organization{
		ID:          "existing-org",
		DisplayName: "Existing Org",
		CreatedAt:   time.Now().UTC(),
		OwnerUserID: "u_existing_owner",
		OwnerEmail:  "owner@example.com",
		Members: []models.OrganizationMember{
			{
				UserID:  "u_existing_owner",
				Email:   "owner@example.com",
				Role:    models.OrgRoleOwner,
				AddedAt: time.Now().UTC(),
				AddedBy: "u_existing_owner",
			},
		},
	}
	if err := persistence.SaveOrganization(existingOrg); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "owner@example.com",
		OrgName: "New Org Name",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusExisting {
		t.Fatalf("expected status %q, got %q", ProvisionStatusExisting, result.Status)
	}
	if result.OrgID != "existing-org" {
		t.Fatalf("expected org ID existing-org, got %q", result.OrgID)
	}
	if result.UserID != "u_existing_owner" {
		t.Fatalf("expected stable user ID u_existing_owner, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}
	if authProvider.calls != 0 {
		t.Fatalf("expected GetManager to not be called for idempotent path, got %d", authProvider.calls)
	}
	if authManager.calls != 0 {
		t.Fatalf("expected UpdateUserRoles to not be called for idempotent path, got %d", authManager.calls)
	}
}

func TestProvisionTenantIdempotentDuplicateEmailCaseInsensitive(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)

	existingOrg := &models.Organization{
		ID:          "existing-org",
		DisplayName: "Existing Org",
		CreatedAt:   time.Now().UTC(),
		OwnerUserID: "u_existing_owner",
		OwnerEmail:  "owner@example.com",
		Members: []models.OrganizationMember{
			{
				UserID:  "u_existing_owner",
				Email:   "owner@example.com",
				Role:    models.OrgRoleOwner,
				AddedAt: time.Now().UTC(),
				AddedBy: "u_existing_owner",
			},
		},
	}
	if err := persistence.SaveOrganization(existingOrg); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "Owner@Example.com",
		OrgName: "New Org Name",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusExisting {
		t.Fatalf("expected status %q, got %q", ProvisionStatusExisting, result.Status)
	}
	if result.OrgID != "existing-org" {
		t.Fatalf("expected org ID existing-org, got %q", result.OrgID)
	}
	if result.UserID != "u_existing_owner" {
		t.Fatalf("expected stable user ID u_existing_owner, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}
	if authProvider.calls != 0 {
		t.Fatalf("expected GetManager to not be called for idempotent path, got %d", authProvider.calls)
	}
	if authManager.calls != 0 {
		t.Fatalf("expected UpdateUserRoles to not be called for idempotent path, got %d", authManager.calls)
	}
}

func TestProvisionTenantValidationFailures(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authProvider := &mockAuthProvider{manager: &mockAuthManager{}}
	provisioner := NewProvisioner(persistence, authProvider)

	testCases := []struct {
		name          string
		request       HostedSignupRequest
		expectedField string
	}{
		{
			name: "invalid email",
			request: HostedSignupRequest{
				Email:   "invalid-email",
				OrgName: "Valid Org",
			},
			expectedField: "email",
		},
		{
			name: "email with control characters",
			request: HostedSignupRequest{
				Email:   "owner@\nexample.com",
				OrgName: "Valid Org",
			},
			expectedField: "email",
		},
		{
			name: "bad org name",
			request: HostedSignupRequest{
				Email:   "owner@example.com",
				OrgName: "../evil",
			},
			expectedField: "org_name",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := provisioner.ProvisionHostedSignup(context.Background(), tc.request)
			if err == nil {
				t.Fatal("expected validation error, got nil")
			}

			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected ValidationError, got %T (%v)", err, err)
			}
			if validationErr.Field != tc.expectedField {
				t.Fatalf("expected validation field %q, got %q", tc.expectedField, validationErr.Field)
			}
		})
	}
}

func TestProvisionTenantPartialFailureRollback(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{updateErr: errors.New("rbac update failed")}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newOrgID = func() string { return "rollback-org" }

	_, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "owner@example.com",
		OrgName: "Rollback Org",
	})
	if err == nil {
		t.Fatal("expected provisioning error, got nil")
	}

	var systemErr *SystemError
	if !errors.As(err, &systemErr) {
		t.Fatalf("expected SystemError, got %T (%v)", err, err)
	}
	if len(authProvider.removeIDs) != 1 || authProvider.removeIDs[0] != "rollback-org" {
		t.Fatalf("expected RemoveTenant rollback for rollback-org, got %v", authProvider.removeIDs)
	}

	orgDir := filepath.Join(baseDir, "orgs", "rollback-org")
	_, statErr := os.Stat(orgDir)
	if !os.IsNotExist(statErr) {
		t.Fatalf("expected org dir to be removed, stat error: %v", statErr)
	}
}

func TestProvisionHostedSignupSuccess(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}

	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newOrgID = func() string { return "org-hosted-signup" }
	provisioner.newUserID = func() (string, error) { return "u_hosted_signup_owner", nil }
	provisioner.now = func() time.Time { return time.Unix(1700000100, 0).UTC() }

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   " owner@example.com ",
		OrgName: "My Organization",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusCreated {
		t.Fatalf("expected status %q, got %q", ProvisionStatusCreated, result.Status)
	}
	if result.OrgID != "org-hosted-signup" {
		t.Fatalf("expected org ID org-hosted-signup, got %q", result.OrgID)
	}
	if result.UserID != "u_hosted_signup_owner" {
		t.Fatalf("expected stable user ID u_hosted_signup_owner, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}

	org, err := persistence.LoadOrganization("org-hosted-signup")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.DisplayName != "My Organization" {
		t.Fatalf("expected org display name My Organization, got %q", org.DisplayName)
	}
	if org.OwnerUserID != "u_hosted_signup_owner" {
		t.Fatalf("expected owner u_hosted_signup_owner, got %q", org.OwnerUserID)
	}
	if org.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", org.OwnerEmail)
	}
	if authProvider.calls != 1 || authProvider.lastOrgID != "org-hosted-signup" {
		t.Fatalf("expected auth manager lookup for org-hosted-signup, got calls=%d org=%q", authProvider.calls, authProvider.lastOrgID)
	}
	if authManager.calls != 1 || authManager.lastUser != "u_hosted_signup_owner" {
		t.Fatalf("expected admin role assignment for u_hosted_signup_owner, got calls=%d user=%q", authManager.calls, authManager.lastUser)
	}
}

func TestProvisionHostedSignupIdempotentDuplicateEmailCaseInsensitive(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)

	existingOrg := &models.Organization{
		ID:          "existing-org",
		DisplayName: "Existing Org",
		CreatedAt:   time.Now().UTC(),
		OwnerUserID: "u_existing_owner",
		OwnerEmail:  "owner@example.com",
		Members: []models.OrganizationMember{
			{
				UserID:  "u_existing_owner",
				Email:   "owner@example.com",
				Role:    models.OrgRoleOwner,
				AddedAt: time.Now().UTC(),
				AddedBy: "u_existing_owner",
			},
		},
	}
	if err := persistence.SaveOrganization(existingOrg); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "Owner@Example.com",
		OrgName: "Another Org",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusExisting {
		t.Fatalf("expected status %q, got %q", ProvisionStatusExisting, result.Status)
	}
	if result.OrgID != "existing-org" {
		t.Fatalf("expected org ID existing-org, got %q", result.OrgID)
	}
	if result.UserID != "u_existing_owner" {
		t.Fatalf("expected stable user ID u_existing_owner, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}
	if authProvider.calls != 0 {
		t.Fatalf("expected GetManager to not be called for idempotent hosted signup, got %d", authProvider.calls)
	}
	if authManager.calls != 0 {
		t.Fatalf("expected UpdateUserRoles to not be called for idempotent hosted signup, got %d", authManager.calls)
	}
}

type concurrentAuthProvider struct{}

func (concurrentAuthProvider) GetManager(string) (AuthManager, error) {
	return concurrentAuthProvider{}, nil
}

func (concurrentAuthProvider) UpdateUserRoles(string, []string) error { return nil }

// Each signup request builds its own provisioner over the shared storage.
func TestProvisionHostedSignupConcurrentDuplicateEmailCreatesOneOrganization(t *testing.T) {
	const requests = 8
	for range 5 {
		persistence := config.NewMultiTenantPersistence(t.TempDir())
		start := make(chan struct{})
		results := make([]*ProvisionResult, requests)
		errs := make([]error, requests)
		var wg sync.WaitGroup
		for i := range requests {
			wg.Add(1)
			go func() {
				defer wg.Done()
				provisioner := NewProvisioner(persistence, concurrentAuthProvider{})
				<-start
				results[i], errs[i] = provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
					Email:   "owner@example.com",
					OrgName: "My Org",
				})
			}()
		}
		close(start)
		wg.Wait()

		created := 0
		for i, result := range results {
			if errs[i] != nil {
				t.Fatalf("ProvisionHostedSignup returned error: %v", errs[i])
			}
			if result.Status == ProvisionStatusCreated {
				created++
			}
			if result.OrgID != results[0].OrgID {
				t.Errorf("one email was given organizations %q and %q", results[0].OrgID, result.OrgID)
			}
		}
		if created != 1 {
			t.Fatalf("created %d organizations for one email, want 1", created)
		}
	}
}

func TestProvisionHostedSignupCanonicalizesLegacyEmailOwnerPrincipal(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newUserID = func() (string, error) { return "u_migrated_owner", nil }
	provisioner.now = func() time.Time { return time.Unix(1700000200, 0).UTC() }

	legacyOrg := &models.Organization{
		ID:          "legacy-org",
		DisplayName: "Legacy Org",
		CreatedAt:   time.Now().UTC(),
		OwnerUserID: "owner@example.com",
		Members: []models.OrganizationMember{
			{
				UserID:  "owner@example.com",
				Role:    models.OrgRoleOwner,
				AddedAt: time.Now().UTC(),
				AddedBy: "owner@example.com",
			},
		},
	}
	if err := persistence.SaveOrganization(legacyOrg); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "Owner@Example.com",
		OrgName: "Another Org",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Status != ProvisionStatusExisting {
		t.Fatalf("expected status %q, got %q", ProvisionStatusExisting, result.Status)
	}
	if result.OrgID != "legacy-org" {
		t.Fatalf("expected org ID legacy-org, got %q", result.OrgID)
	}
	if result.UserID != "u_migrated_owner" {
		t.Fatalf("expected migrated owner user ID, got %q", result.UserID)
	}
	if result.OwnerEmail != "owner@example.com" {
		t.Fatalf("expected owner email owner@example.com, got %q", result.OwnerEmail)
	}

	org, err := persistence.LoadOrganization("legacy-org")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.OwnerUserID != "u_migrated_owner" {
		t.Fatalf("owner user ID = %q, want u_migrated_owner", org.OwnerUserID)
	}
	if org.OwnerEmail != "owner@example.com" {
		t.Fatalf("owner email = %q, want owner@example.com", org.OwnerEmail)
	}
	if len(org.Members) != 1 {
		t.Fatalf("expected 1 member, got %d", len(org.Members))
	}
	if org.Members[0].UserID != "u_migrated_owner" || org.Members[0].Email != "owner@example.com" || org.Members[0].Role != models.OrgRoleOwner {
		t.Fatalf("member = %+v, want migrated owner member", org.Members[0])
	}
	if org.Members[0].AddedBy != "u_migrated_owner" {
		t.Fatalf("member AddedBy = %q, want u_migrated_owner", org.Members[0].AddedBy)
	}
	if authProvider.calls != 1 || authProvider.lastOrgID != "legacy-org" {
		t.Fatalf("expected auth manager lookup for legacy-org, got calls=%d org=%q", authProvider.calls, authProvider.lastOrgID)
	}
	if authManager.calls != 1 || authManager.lastUser != "u_migrated_owner" {
		t.Fatalf("expected admin role assignment for u_migrated_owner, got calls=%d user=%q", authManager.calls, authManager.lastUser)
	}
	if len(authManager.lastRoles) != 1 || authManager.lastRoles[0] != auth.RoleAdmin {
		t.Fatalf("expected roles [%s], got %v", auth.RoleAdmin, authManager.lastRoles)
	}
}

func TestProvisionHostedSignupCanonicalizesBlankOwnerPrincipal(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newUserID = func() (string, error) { return "u_blank_owner_migrated", nil }
	provisioner.now = func() time.Time { return time.Unix(1700000300, 0).UTC() }

	if err := persistence.SaveOrganization(&models.Organization{
		ID:          "blank-owner-org",
		DisplayName: "Blank Owner Org",
		CreatedAt:   time.Now().UTC(),
		OwnerEmail:  "owner@example.com",
	}); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "owner@example.com",
		OrgName: "Another Org",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result.UserID != "u_blank_owner_migrated" || result.Status != ProvisionStatusExisting {
		t.Fatalf("result = %+v, want existing migrated owner", result)
	}

	org, err := persistence.LoadOrganization("blank-owner-org")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.OwnerUserID != "u_blank_owner_migrated" || org.OwnerEmail != "owner@example.com" {
		t.Fatalf("owner identity = (%q, %q), want migrated stable owner", org.OwnerUserID, org.OwnerEmail)
	}
	if len(org.Members) != 1 {
		t.Fatalf("expected appended owner member, got %d members", len(org.Members))
	}
	if org.Members[0].UserID != "u_blank_owner_migrated" || org.Members[0].Email != "owner@example.com" || org.Members[0].Role != models.OrgRoleOwner {
		t.Fatalf("member = %+v, want appended stable owner", org.Members[0])
	}
	if authManager.calls != 1 || authManager.lastUser != "u_blank_owner_migrated" {
		t.Fatalf("expected admin role assignment for migrated owner, got calls=%d user=%q", authManager.calls, authManager.lastUser)
	}
}

// strings.EqualFold takes U+017F (long s) for "s", while the organization model
// lowercases and compares. An address that differs from the owner's only by
// such a fold is another address: it must neither select the owner's
// organization nor have it taken for a legacy record in need of a new owner ID.
func TestProvisionHostedSignupLookAlikeEmailLeavesExistingOwnerAlone(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newOrgID = func() string { return "look-alike-org" }
	provisioner.newUserID = func() (string, error) { return "u_look_alike_owner", nil }

	addedAt := time.Unix(1700000400, 0).UTC()
	if err := persistence.SaveOrganization(&models.Organization{
		ID:          "existing-org",
		DisplayName: "Existing Org",
		CreatedAt:   addedAt,
		OwnerUserID: "u_existing_owner",
		OwnerEmail:  "alice.smith@example.com",
		Members: []models.OrganizationMember{
			{
				UserID:  "u_existing_owner",
				Email:   "alice.smith@example.com",
				Role:    models.OrgRoleOwner,
				AddedAt: addedAt,
				AddedBy: "u_existing_owner",
			},
		},
	}); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "alice.\u017fmith@example.com",
		OrgName: "Another Org",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result.Status != ProvisionStatusCreated || result.OrgID != "look-alike-org" || result.UserID != "u_look_alike_owner" {
		t.Fatalf("result = %+v, want a separate organization for the look-alike address", result)
	}

	org, err := persistence.LoadOrganization("existing-org")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.OwnerUserID != "u_existing_owner" || org.OwnerEmail != "alice.smith@example.com" {
		t.Fatalf("owner identity = (%q, %q), want the existing owner unchanged", org.OwnerUserID, org.OwnerEmail)
	}
	if len(org.Members) != 1 || org.Members[0].UserID != "u_existing_owner" || org.Members[0].Email != "alice.smith@example.com" {
		t.Fatalf("members = %+v, want the existing owner member unchanged", org.Members)
	}
	if authProvider.lastOrgID != "look-alike-org" || authManager.lastUser != "u_look_alike_owner" {
		t.Fatalf("expected RBAC assignment only for the new organization, got org=%q user=%q", authProvider.lastOrgID, authManager.lastUser)
	}
}

// Canonicalization repairs legacy owners only. An owner that already has a
// stable ID keeps it even when its email does not resolve to one principal,
// here because a member entry carries the same address under another ID.
func TestProvisionHostedSignupKeepsStableOwnerPrincipal(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	authManager := &mockAuthManager{}
	authProvider := &mockAuthProvider{manager: authManager}
	provisioner := NewProvisioner(persistence, authProvider)
	provisioner.newUserID = func() (string, error) { return "u_must_not_be_used", nil }

	addedAt := time.Unix(1700000500, 0).UTC()
	if err := persistence.SaveOrganization(&models.Organization{
		ID:          "stable-owner-org",
		DisplayName: "Stable Owner Org",
		CreatedAt:   addedAt,
		OwnerUserID: "u_stable_owner",
		OwnerEmail:  "owner@example.com",
		Members: []models.OrganizationMember{
			{UserID: "u_stable_owner", Email: "owner@example.com", Role: models.OrgRoleOwner, AddedAt: addedAt, AddedBy: "u_stable_owner"},
			{UserID: "u_other_member", Email: "owner@example.com", Role: models.OrgRoleViewer, AddedAt: addedAt, AddedBy: "u_stable_owner"},
		},
	}); err != nil {
		t.Fatalf("SaveOrganization returned error: %v", err)
	}

	result, err := provisioner.ProvisionHostedSignup(context.Background(), HostedSignupRequest{
		Email:   "owner@example.com",
		OrgName: "Another Org",
	})
	if err != nil {
		t.Fatalf("ProvisionHostedSignup returned error: %v", err)
	}
	if result.Status != ProvisionStatusExisting || result.OrgID != "stable-owner-org" || result.UserID != "u_stable_owner" {
		t.Fatalf("result = %+v, want the existing stable owner", result)
	}

	org, err := persistence.LoadOrganization("stable-owner-org")
	if err != nil {
		t.Fatalf("LoadOrganization returned error: %v", err)
	}
	if org.OwnerUserID != "u_stable_owner" || org.OwnerEmail != "owner@example.com" {
		t.Fatalf("owner identity = (%q, %q), want the stable owner unchanged", org.OwnerUserID, org.OwnerEmail)
	}
	if len(org.Members) != 2 || org.Members[0].UserID != "u_stable_owner" || org.Members[1].UserID != "u_other_member" || org.Members[1].Role != models.OrgRoleViewer {
		t.Fatalf("members = %+v, want both entries unchanged", org.Members)
	}
	if authProvider.calls != 0 || authManager.calls != 0 {
		t.Fatalf("expected no RBAC calls for a stable owner, got provider=%d manager=%d", authProvider.calls, authManager.calls)
	}
}

func TestCleanupOrgDirectorySkipsUnsafePath(t *testing.T) {
	baseDir := t.TempDir()
	p := &Provisioner{}

	unsafeDir := filepath.Join(baseDir, "not-orgs", "unsafe-org")
	if err := os.MkdirAll(unsafeDir, 0700); err != nil {
		t.Fatalf("MkdirAll returned error: %v", err)
	}

	p.cleanupOrgDirectory("unsafe-org", unsafeDir)

	if _, err := os.Stat(unsafeDir); err != nil {
		t.Fatalf("expected unsafe directory to be preserved, stat error: %v", err)
	}
}

func TestCleanupOrgDirectoryUsesOrganizationDeleter(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	orgID := "rollback-delete-org"

	if _, err := persistence.GetPersistence(orgID); err != nil {
		t.Fatalf("GetPersistence returned error: %v", err)
	}

	orgDir := filepath.Join(baseDir, "orgs", orgID)
	if _, err := os.Stat(orgDir); err != nil {
		t.Fatalf("expected org directory to exist before cleanup, stat error: %v", err)
	}

	p := &Provisioner{persistence: persistence}
	p.cleanupOrgDirectory(orgID, filepath.Join(baseDir, "wrong", "path"))

	if _, err := os.Stat(orgDir); !os.IsNotExist(err) {
		t.Fatalf("expected org directory to be removed by organization deleter, stat error: %v", err)
	}
}
