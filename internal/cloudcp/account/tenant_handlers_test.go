package account

import (
	"errors"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"io"
	"reflect"

	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/admin"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/lifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	cpstripe "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/stripe"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

func newTestTenantMux(t *testing.T, reg *registry.TenantRegistry, tenantsDir string) (*http.ServeMux, *cpstripe.Provisioner) {
	t.Helper()
	return newTestTenantMuxWithWorkspaceLimitPolicy(t, reg, tenantsDir, WorkspaceLimitPolicy{})
}

func newTestTenantMuxWithWorkspaceLimitPolicy(t *testing.T, reg *registry.TenantRegistry, tenantsDir string, policy WorkspaceLimitPolicy, opts ...cpstripe.ProvisionerOption) (*http.ServeMux, *cpstripe.Provisioner) {
	t.Helper()
	mux := http.NewServeMux()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv("PULSE_TRIAL_ACTIVATION_PUBLIC_KEY", base64.StdEncoding.EncodeToString(publicKey))
	provisioner := cpstripe.NewProvisioner(
		reg,
		tenantsDir,
		nil,
		nil,
		"https://cloud.example.com",
		nil,
		"",
		true,
		cpstripe.WithTrialActivationPrivateKey(base64.StdEncoding.EncodeToString(privateKey)),
	)
	for _, opt := range opts {
		if opt != nil {
			opt(provisioner)
		}
	}

	listTenants := HandleListTenants(reg)
	createTenant := HandleCreateTenantWithWorkspaceLimitPolicy(reg, provisioner, policy)
	updateTenant := HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{LocalMSPBilling: policy.ProviderHostedMSP}, provisioner)
	deleteTenant := HandleDeleteTenant(reg, provisioner)

	collection := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listTenants(w, r)
		case http.MethodPost:
			createTenant(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	tenant := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch:
			updateTenant(w, r)
		case http.MethodDelete:
			deleteTenant(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.Handle("/api/accounts/{account_id}/tenants", admin.AdminKeyMiddleware("secret-key", collection))
	mux.Handle("/api/accounts/{account_id}/tenants/{tenant_id}", admin.AdminKeyMiddleware("secret-key", tenant))
	return mux, provisioner
}

// createTestStripeAccount is a helper that creates a StripeAccount for the
// given account ID and plan version so that workspace limit enforcement can
// look up the billing record.
func createTestStripeAccount(t *testing.T, reg *registry.TenantRegistry, accountID, planVersion string) {
	t.Helper()
	if err := reg.CreateStripeAccount(&registry.StripeAccount{
		AccountID:         accountID,
		StripeCustomerID:  "cus_test_" + accountID,
		PlanVersion:       planVersion,
		SubscriptionState: "active",
	}); err != nil {
		t.Fatalf("create stripe account: %v", err)
	}
}

func TestCreateWorkspace(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")

	body := `{"display_name":"Acme Dental"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var got registry.Tenant
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.AccountID != accountID {
		t.Fatalf("account_id = %q, want %q", got.AccountID, accountID)
	}
	if got.DisplayName != "Acme Dental" {
		t.Fatalf("display_name = %q, want %q", got.DisplayName, "Acme Dental")
	}

	keyPath := filepath.Join(tenantsDir, got.ID, "secrets", "handoff.key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("handoff.key missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("handoff.key perms = %o, want %o", info.Mode().Perm(), 0o600)
	}
	b, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read handoff.key: %v", err)
	}
	if len(b) != 32 {
		t.Fatalf("handoff.key size = %d, want 32", len(b))
	}
}

func TestCreateWorkspace_SeedsStableOwnerFromAuthenticatedUserEmail(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")

	existingOwnerID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateUser(&registry.User{ID: existingOwnerID, Email: "legacy-owner@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    existingOwnerID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatal(err)
	}

	body := `{"display_name":"Acme Dental"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	req.Header.Set("X-User-Email", "operator@example.com")
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var got registry.Tenant
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	mtp := config.NewMultiTenantPersistence(filepath.Join(tenantsDir, got.ID))
	org, err := mtp.LoadOrganizationStrict(got.ID)
	if err != nil {
		t.Fatalf("LoadOrganizationStrict(%s): %v", got.ID, err)
	}
	operatorUser, err := reg.GetUserByEmail("operator@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail(operator@example.com): %v", err)
	}
	if operatorUser == nil {
		t.Fatal("expected workspace creator to be materialized as a registry user")
	}
	if org.OwnerUserID != operatorUser.ID {
		t.Fatalf("org.OwnerUserID = %q, want stable operator id %q", org.OwnerUserID, operatorUser.ID)
	}
	if org.OwnerUserID == "operator@example.com" {
		t.Fatal("org.OwnerUserID must not fall back to owner email")
	}
	if org.OwnerEmail != "operator@example.com" {
		t.Fatalf("org.OwnerEmail = %q, want operator@example.com", org.OwnerEmail)
	}
	if org.GetMemberRoleByUserID(operatorUser.ID) != models.OrgRoleOwner {
		t.Fatalf("org role for stable operator id = %q, want %q", org.GetMemberRoleByUserID(operatorUser.ID), models.OrgRoleOwner)
	}
	if org.GetMemberRoleByUserID("operator@example.com") != "" {
		t.Fatalf("strict org role for operator email = %q, want empty", org.GetMemberRoleByUserID("operator@example.com"))
	}
	if org.GetMemberRoleByUserID(existingOwnerID) != models.OrgRoleOwner {
		t.Fatalf("org role for legacy owner id = %q, want %q", org.GetMemberRoleByUserID(existingOwnerID), models.OrgRoleOwner)
	}
}

func TestListWorkspaces(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")

	t1, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "Client One")
	if err != nil {
		t.Fatal(err)
	}
	t2, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "Client Two")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accountID+"/tenants", nil)
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got []*registry.Tenant
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 tenants, got %d (%+v)", len(got), got)
	}

	ids := map[string]bool{}
	for _, tt := range got {
		if tt.AccountID != accountID {
			t.Fatalf("tenant account_id = %q, want %q", tt.AccountID, accountID)
		}
		ids[tt.ID] = true
	}
	if !ids[t1.ID] || !ids[t2.ID] {
		t.Fatalf("missing ids: got=%v want=%q,%q", ids, t1.ID, t2.ID)
	}
}

func TestDeleteWorkspace(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")

	tenant, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "Client")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/accounts/"+accountID+"/tenants/"+tenant.ID, nil)
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusNoContent, rec.Body.String())
	}

	t2, err := reg.Get(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if t2 == nil {
		t.Fatal("expected tenant to exist")
	}
	if t2.State != registry.TenantStateDeleted {
		t.Fatalf("state = %q, want %q", t2.State, registry.TenantStateDeleted)
	}
}

func TestTenantBelongsToAccount(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	account1, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	account2, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: account1, Kind: registry.AccountKindMSP, DisplayName: "A1"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: account2, Kind: registry.AccountKindMSP, DisplayName: "A2"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, account1, "msp_starter")
	createTestStripeAccount(t, reg, account2, "msp_starter")

	tenant, err := provisioner.ProvisionWorkspace(context.Background(), account1, "Client")
	if err != nil {
		t.Fatal(err)
	}

	body := `{"display_name":"New Name"}`
	req := httptest.NewRequest(http.MethodPatch, "/api/accounts/"+account2+"/tenants/"+tenant.ID, bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 404/403 (body=%q)", rec.Code, rec.Body.String())
	}
}

func TestCreateWorkspace_BlockedWhenNoBillingRecord(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "No Billing MSP"}); err != nil {
		t.Fatal(err)
	}
	// Deliberately NOT creating a StripeAccount.

	body := `{"display_name":"Should Fail"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

func TestCreateWorkspace_ProviderHostedMSPAllowsNoBillingRecord(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMuxWithWorkspaceLimitPolicy(
		t,
		reg,
		tenantsDir,
		WorkspaceLimitPolicy{ProviderHostedMSP: true, ProviderMSPPlanVersion: "msp_growth"},
		cpstripe.WithDefaultMSPPlanVersion("msp_growth"),
	)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Provider MSP"}); err != nil {
		t.Fatal(err)
	}
	// Deliberately NOT creating a StripeAccount: provider-hosted MSP mode uses
	// the local MSP plan as the workspace-limit source.

	body := `{"display_name":"Acme Dental"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var got registry.Tenant
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.PlanVersion != "msp_growth" {
		t.Fatalf("workspace PlanVersion = %q, want msp_growth", got.PlanVersion)
	}

	store := config.NewFileBillingStore(filepath.Join(tenantsDir, got.ID))
	bs, err := store.GetBillingState("default")
	if err != nil {
		t.Fatalf("GetBillingState: %v", err)
	}
	if bs == nil {
		t.Fatal("billing state is nil")
	}
	if bs.PlanVersion != "msp_growth" {
		t.Fatalf("billing PlanVersion = %q, want msp_growth", bs.PlanVersion)
	}
}

func TestCreateWorkspace_MSPStarterLimitEnforced(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "MSP Starter"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")
	workspaceLimit, known := pkglicensing.WorkspaceLimitForPlan("msp_starter")
	if !known {
		t.Fatal("msp_starter workspace limit is not registered")
	}

	for i := 0; i < workspaceLimit; i++ {
		if _, err := provisioner.ProvisionWorkspace(context.Background(), accountID, fmt.Sprintf("Client %d", i+1)); err != nil {
			t.Fatalf("provision workspace %d: %v", i+1, err)
		}
	}

	if _, err := provisioner.ProvisionWorkspace(context.Background(), accountID, fmt.Sprintf("Client %d direct", workspaceLimit+1)); err == nil {
		t.Fatal("expected registry-backed workspace limit to block direct provisioning")
	} else if _, ok := registry.WorkspaceLimitExceeded(err); !ok {
		t.Fatalf("direct provision error = %v, want workspace limit", err)
	}

	// The handler should also return the product-level limit response as a
	// JSON payload the portal frontend can present (plain-text bodies were
	// dropped by the portal API client and shown as a generic failure).
	body := fmt.Sprintf(`{"display_name":"Client %d"}`, workspaceLimit+1)
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json (body=%q)", ct, rec.Body.String())
	}
	var limitPayload struct {
		Error   string `json:"error"`
		Message string `json:"message"`
		Current int    `json:"current"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &limitPayload); err != nil {
		t.Fatalf("unmarshal limit payload: %v (body=%q)", err, rec.Body.String())
	}
	if limitPayload.Error != "workspace_limit_reached" {
		t.Fatalf("error = %q, want workspace_limit_reached", limitPayload.Error)
	}
	if limitPayload.Message == "" {
		t.Fatal("limit payload message is empty")
	}
	if limitPayload.Current != workspaceLimit || limitPayload.Limit != workspaceLimit {
		t.Fatalf("current/limit = %d/%d, want %d/%d", limitPayload.Current, limitPayload.Limit, workspaceLimit, workspaceLimit)
	}
}

func TestCreateWorkspace_MSPStarterLimitCannotRacePastHandlerLock(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Race MSP"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_starter")
	workspaceLimit, known := pkglicensing.WorkspaceLimitForPlan("msp_starter")
	if !known {
		t.Fatal("msp_starter workspace limit is not registered")
	}

	attempts := workspaceLimit + 8
	var wg sync.WaitGroup
	statuses := make(chan int, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"display_name":"Client %d"}`, i+1)
			req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
			rec := doRequest(t, mux, req)
			statuses <- rec.Code
		}(i)
	}
	wg.Wait()
	close(statuses)

	created := 0
	blocked := 0
	for status := range statuses {
		switch status {
		case http.StatusCreated:
			created++
		case http.StatusForbidden:
			blocked++
		default:
			t.Fatalf("unexpected status %d in concurrent create race", status)
		}
	}
	if created != workspaceLimit {
		t.Fatalf("created = %d, want exactly workspace limit %d", created, workspaceLimit)
	}
	if blocked != attempts-workspaceLimit {
		t.Fatalf("blocked = %d, want %d", blocked, attempts-workspaceLimit)
	}
	tenants, err := reg.ListByAccountID(accountID)
	if err != nil {
		t.Fatalf("ListByAccountID: %v", err)
	}
	if len(tenants) != workspaceLimit {
		t.Fatalf("tenant count = %d, want %d", len(tenants), workspaceLimit)
	}
}

func TestCreateWorkspace_DeletedWorkspacesDoNotCount(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindIndividual, DisplayName: "Cloud User"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "cloud_starter") // limit = 1

	// Create 1 workspace (the limit for cloud_starter).
	tenant, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "My Workspace")
	if err != nil {
		t.Fatal(err)
	}

	// Mark it as deleted.
	tenant.State = registry.TenantStateDeleted
	if err := reg.Update(tenant); err != nil {
		t.Fatal(err)
	}

	// Should now be able to create another (deleted ones don't count).
	body := `{"display_name":"New Workspace"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
	}
}

func TestCreateWorkspace_IndividualCloudLimitedToOne(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindIndividual, DisplayName: "Cloud User"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "cloud_power") // limit = 1

	// Create the first workspace.
	if _, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "My Workspace"); err != nil {
		t.Fatal(err)
	}

	// Second should be blocked.
	body := `{"display_name":"Extra Workspace"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

func TestCreateWorkspace_MSPGrowthHigherLimit(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "MSP Growth"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "msp_growth") // limit = 25

	// Create 10 workspaces — well under the 25 limit.
	for i := 0; i < 10; i++ {
		if _, err := provisioner.ProvisionWorkspace(context.Background(), accountID, fmt.Sprintf("Client %d", i+1)); err != nil {
			t.Fatalf("provision workspace %d: %v", i+1, err)
		}
	}

	// 11th should succeed (limit is 25).
	body := `{"display_name":"Client 11"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
	}
}

func TestCreateWorkspace_LegacyCloudAliasUsesCanonicalWorkspaceLimit(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, provisioner := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindIndividual, DisplayName: "Legacy Cloud User"}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, accountID, "cloud-v1")

	if _, err := provisioner.ProvisionWorkspace(context.Background(), accountID, "Primary Workspace"); err != nil {
		t.Fatal(err)
	}

	body := `{"display_name":"Blocked Workspace"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

func TestCreateWorkspace_BlockedWhenSubscriptionCanceled(t *testing.T) {
	reg := newTestRegistry(t)
	tenantsDir := t.TempDir()
	mux, _ := newTestTenantMux(t, reg, tenantsDir)

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Canceled MSP"}); err != nil {
		t.Fatal(err)
	}
	// Create a StripeAccount with canceled subscription state.
	if err := reg.CreateStripeAccount(&registry.StripeAccount{
		AccountID:         accountID,
		StripeCustomerID:  "cus_test_canceled_" + accountID,
		PlanVersion:       "msp_starter",
		SubscriptionState: "canceled",
	}); err != nil {
		t.Fatalf("create stripe account: %v", err)
	}

	body := `{"display_name":"Should Fail"}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(body))
	rec := doRequest(t, mux, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

// A provider control plane keeps running on a lapsed licence so its portal can
// sell the renewal, but it must not add clients until the provider buys.
func TestCreateWorkspace_ProviderHostedMSPRefusesNewClientsOnALapsedLicence(t *testing.T) {
	reg := newTestRegistry(t)
	lapsed := true
	mux, _ := newTestTenantMuxWithWorkspaceLimitPolicy(
		t,
		reg,
		t.TempDir(),
		WorkspaceLimitPolicy{ProviderHostedMSP: true, ProviderMSPPlanVersion: "msp_eval", ProviderMSPLicenseLapsed: func() bool { return lapsed }},
		cpstripe.WithDefaultMSPPlanVersion("msp_eval"),
	)
	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Provider MSP"}); err != nil {
		t.Fatal(err)
	}
	create := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(`{"display_name":"Acme Dental"}`))
		return doRequest(t, mux, req)
	}

	rec := create()
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Buy a plan from Plan") {
		t.Fatalf("create on a lapsed licence = %d %q, want 403 pointing to Plan", rec.Code, rec.Body.String())
	}
	if count, _ := reg.CountActiveByAccountID(accountID); count != 0 {
		t.Fatalf("lapsed licence created %d workspaces", count)
	}

	// Once the provider buys and the licence is current again, clients can be added.
	lapsed = false
	if rec := create(); rec.Code != http.StatusCreated {
		t.Fatalf("create after renewal = %d %q, want 201", rec.Code, rec.Body.String())
	}
}

// A rollout and a portal lifecycle write must not change the same tenant at
// once. Busy/unfinished recovery keeps the existing generic failure response
// and must not mark deleting, clear the saved runtime ID or rename the tenant.
func TestWorkspaceWritesRespectRuntimeLifecycle(t *testing.T) {
	for _, method := range []string{http.MethodDelete, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			reg := newTestRegistry(t)
			if err := reg.CreateAccount(&registry.Account{ID: "a-lifecycle", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			tenant := &registry.Tenant{ID: "t-lifecycle", AccountID: "a-lifecycle", State: registry.TenantStateActive, ContainerID: "original", DisplayName: "Original"}
			if err := reg.Create(tenant); err != nil {
				t.Fatal(err)
			}
			_, lease, err := reg.AcquireRuntimeLifecycle(context.Background(), tenant.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			for _, held := range []bool{false, true} {
				if held {
					if err := lease.MarkRecovery(lifecycle.Recovery{TenantID: tenant.ID, Phase: "restore-incomplete"}); err != nil {
						t.Fatal(err)
					}
					_ = lease.Close()
				}
				req := httptest.NewRequest(method, "/", strings.NewReader(`{"display_name":"Changed"}`))
				req.SetPathValue("account_id", tenant.AccountID)
				req.SetPathValue("tenant_id", tenant.ID)
				res := httptest.NewRecorder()
				if method == http.MethodDelete {
					HandleDeleteTenant(reg, nil)(res, req)
				} else {
					HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{})(res, req)
				}
				if res.Code != http.StatusInternalServerError || res.Body.String() != "internal error\n" {
					t.Fatalf("lifecycle failure response = %d %q", res.Code, res.Body.String())
				}
				current, err := reg.Get(tenant.ID)
				if err != nil {
					t.Fatal(err)
				}
				if current.State != registry.TenantStateActive || current.ContainerID != "original" || current.DisplayName != "Original" {
					t.Fatalf("busy write changed tenant: %+v", current)
				}
			}
		})
	}
}

// The first body read is a deterministic interleaving, not a timing race. Real
// MSP billing withdrawal must remain effective while the caller supplies JSON.
type tenantEditBody struct {
	io.Reader
	beforeRead func()
	once       sync.Once
}

func (b *tenantEditBody) Read(p []byte) (int, error) {
	b.once.Do(b.beforeRead)
	return b.Reader.Read(p)
}
func (b *tenantEditBody) Close() error { return nil }

func TestWorkspacePatchPreservesWithdrawalDuringBodyRead(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		display    string
	}{
		{"rename", `{"display_name":"Renamed"}`, http.StatusOK, "Renamed"},
		{"empty", `{}`, http.StatusOK, "Original"},
		{"suspend", `{"display_name":"Renamed","state":"suspended"}`, http.StatusConflict, "Original"},
		{"resume", `{"status":"active"}`, http.StatusConflict, "Original"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newTestRegistry(t)
			if err := reg.CreateAccount(&registry.Account{ID: "a-withdraw", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			createTestStripeAccount(t, reg, "a-withdraw", "msp_starter")
			_, p := newTestTenantMux(t, reg, t.TempDir())
			tenant, err := p.ProvisionWorkspace(context.Background(), "a-withdraw", "Original")
			if err != nil {
				t.Fatal(err)
			}
			var audit bytes.Buffer
			oldLogger := log.Logger
			log.Logger = zerolog.New(&audit)
			defer func() { log.Logger = oldLogger }()
			req := httptest.NewRequest(http.MethodPatch, "/", nil)
			req.SetPathValue("account_id", tenant.AccountID)
			req.SetPathValue("tenant_id", tenant.ID)
			req.Body = &tenantEditBody{Reader: strings.NewReader(tc.body), beforeRead: func() {
				// Older source may defer its billing-file update at the runtime lease;
				// authority must already be withdrawn regardless of that deferred result.
				_ = p.HandleMSPSubscriptionDeleted(context.Background(), cpstripe.Subscription{ID: "sub_canceled", Customer: "cus_test_a-withdraw"})
				current, err := reg.Get(tenant.ID)
				if err != nil || current.State != registry.TenantStateCanceled {
					t.Fatalf("withdrawal did not run: %+v %v", current, err)
				}
			}}
			res := httptest.NewRecorder()
			HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{}, tenantBillingFunc(func(context.Context, *registry.Tenant, bool) error { return nil }))(res, req)
			if res.Code != tc.status {
				t.Fatalf("PATCH = %d %s, want %d", res.Code, res.Body.String(), tc.status)
			}
			current, err := reg.Get(tenant.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current.State != registry.TenantStateCanceled || current.DisplayName != tc.display {
				t.Fatalf("stale edit undid withdrawal or partially renamed: %+v", current)
			}
			sa, err := reg.GetStripeAccount(tenant.AccountID)
			if err != nil || sa.SubscriptionState != "canceled" {
				t.Fatalf("billing changed: %+v %v", sa, err)
			}
			entitlements, err := reg.ListHostedEntitlements()
			if err != nil || len(entitlements) != 1 || entitlements[0].RevokedAt == nil {
				t.Fatalf("refresh authority was recreated: %+v %v", entitlements, err)
			}
			if tc.status == http.StatusOK {
				var returned registry.Tenant
				if err := json.Unmarshal(res.Body.Bytes(), &returned); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(returned, *current) {
					t.Fatalf("response is stale: %+v != %+v", returned, current)
				}
				found := false
				for _, line := range strings.Split(audit.String(), "\n") {
					var event map[string]any
					if json.Unmarshal([]byte(line), &event) != nil || event["audit_event"] != "cp_tenant_update" {
						continue
					}
					if event["outcome"] == "success" {
						found = true
						if event["old_state"] != "canceled" || event["new_state"] != "canceled" || event["new_display_name"] != tc.display {
							t.Fatalf("stale audit: %s", line)
						}
					}
				}
				if !found {
					t.Fatalf("missing update success audit: %s", audit.String())
				}
			}
		})
	}
}

func TestWorkspacePatchDoesNotHoldRuntimeWhileReadingBody(t *testing.T) {
	for _, action := range []string{"delete", "move_account"} {
		t.Run(action, func(t *testing.T) {
			reg := newTestRegistry(t)
			for _, id := range []string{"a-current", "a-other"} {
				if err := reg.CreateAccount(&registry.Account{ID: id, Kind: registry.AccountKindMSP}); err != nil {
					t.Fatal(err)
				}
			}
			tenant := &registry.Tenant{ID: "t-body", AccountID: "a-current", DisplayName: "Original", State: registry.TenantStateActive, ContainerID: "original"}
			if err := reg.Create(tenant); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/", nil)
			req.SetPathValue("account_id", tenant.AccountID)
			req.SetPathValue("tenant_id", tenant.ID)
			req.Body = &tenantEditBody{Reader: strings.NewReader(`{"display_name":"Stale","state":"active"}`), beforeRead: func() {
				if action == "delete" {
					del := httptest.NewRequest(http.MethodDelete, "/", nil)
					del.SetPathValue("account_id", tenant.AccountID)
					del.SetPathValue("tenant_id", tenant.ID)
					response := httptest.NewRecorder()
					HandleDeleteTenant(reg, nil)(response, del)
					if response.Code != http.StatusNoContent {
						t.Fatalf("slow body blocked DELETE: %d %s", response.Code, response.Body.String())
					}
				} else {
					tenant.AccountID = "a-other"
					if err := reg.Update(tenant); err != nil {
						t.Fatal(err)
					}
				}
			}}
			res := httptest.NewRecorder()
			HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{}, tenantBillingFunc(func(context.Context, *registry.Tenant, bool) error { return nil }))(res, req)
			want := http.StatusConflict
			if action == "move_account" {
				want = http.StatusNotFound
			}
			if res.Code != want {
				t.Fatalf("late PATCH = %d %s, want %d", res.Code, res.Body.String(), want)
			}
			current, err := reg.Get(tenant.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current.DisplayName != "Original" {
				t.Fatalf("late rename applied: %+v", current)
			}
			if action == "delete" && (current.State != registry.TenantStateDeleted || current.ContainerID != "") {
				t.Fatalf("deleted runtime revived: %+v", current)
			}
			if action == "move_account" && current.AccountID != "a-other" {
				t.Fatalf("old account reclaimed client: %+v", current)
			}
		})
	}
}

func TestWorkspacePatchStateAndResumePolicy(t *testing.T) {
	for _, initial := range []registry.TenantState{registry.TenantStateProvisioning, registry.TenantStateActive, registry.TenantStateSuspended, registry.TenantStateCanceled, registry.TenantStateDeleting, registry.TenantStateDeleted, registry.TenantStateFailed, "unknown"} {
		for _, next := range []string{"active", "suspended"} {
			t.Run(string(initial)+"_to_"+next, func(t *testing.T) {
				reg := newTestRegistry(t)
				if err := reg.CreateAccount(&registry.Account{ID: "a-policy", Kind: registry.AccountKindMSP}); err != nil {
					t.Fatal(err)
				}
				createTestStripeAccount(t, reg, "a-policy", "msp_starter")
				tenant := &registry.Tenant{ID: "t-policy", AccountID: "a-policy", State: initial, ManualHold: initial == registry.TenantStateSuspended, DisplayName: "Original", ContainerID: "keep"}
				if err := reg.Create(tenant); err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"display_name":"Renamed","state":"`+next+`"}`))
				req.SetPathValue("account_id", tenant.AccountID)
				req.SetPathValue("tenant_id", tenant.ID)
				res := httptest.NewRecorder()
				HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{}, tenantBillingFunc(func(context.Context, *registry.Tenant, bool) error { return nil }))(res, req)
				allowed := initial == registry.TenantStateActive || initial == registry.TenantStateSuspended
				want := http.StatusConflict
				if allowed {
					want = http.StatusOK
				}
				if res.Code != want {
					t.Fatalf("state transition = %d %s, want %d", res.Code, res.Body.String(), want)
				}
				current, err := reg.Get(tenant.ID)
				if err != nil {
					t.Fatal(err)
				}
				if allowed {
					if string(current.State) != next || current.DisplayName != "Renamed" {
						t.Fatalf("valid change lost: %+v", current)
					}
				} else if current.State != initial || current.DisplayName != "Original" {
					t.Fatalf("refused patch partly applied: %+v", current)
				}
				if current.ContainerID != "keep" {
					t.Fatalf("runtime overwritten: %+v", current)
				}
				count, err := reg.CountActiveByAccountID(tenant.AccountID)
				if err != nil {
					t.Fatal(err)
				}
				if allowed && count != 1 {
					t.Fatalf("manual transition released workspace capacity: %d", count)
				}
			})
		}
	}
	for _, stored := range []string{"active", "trial", "past_due", "grace", "canceled", "suspended", "expired", "paused", "unknown"} {
		t.Run("billing_"+stored, func(t *testing.T) {
			reg := newTestRegistry(t)
			if err := reg.CreateAccount(&registry.Account{ID: "a-policy", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			if err := reg.CreateStripeAccount(&registry.StripeAccount{AccountID: "a-policy", StripeCustomerID: "cus_policy", SubscriptionState: stored}); err != nil {
				t.Fatal(err)
			}
			tenant := &registry.Tenant{ID: "t-policy", AccountID: "a-policy", State: registry.TenantStateSuspended, ManualHold: true}
			if err := reg.Create(tenant); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"status":"active"}`))
			req.SetPathValue("account_id", tenant.AccountID)
			req.SetPathValue("tenant_id", tenant.ID)
			res := httptest.NewRecorder()
			HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{}, tenantBillingFunc(func(context.Context, *registry.Tenant, bool) error { return nil }))(res, req)
			allowed := stored == "active" || stored == "trial" || stored == "past_due" || stored == "grace"
			want := http.StatusConflict
			if allowed {
				want = http.StatusOK
			}
			if res.Code != want {
				t.Fatalf("billing %q resume = %d %s, want %d", stored, res.Code, res.Body.String(), want)
			}
			current, _ := reg.Get(tenant.ID)
			if (current.State == registry.TenantStateActive) != allowed {
				t.Fatalf("billing %q state %+v", stored, current)
			}
		})
	}
}

type deletionMutationProvisioner struct {
	mutate func(*registry.Tenant) error
	calls  int
}

func (*deletionMutationProvisioner) ProvisionWorkspace(context.Context, string, string) (*registry.Tenant, error) {
	return nil, fmt.Errorf("unexpected creation")
}
func (p *deletionMutationProvisioner) DeprovisionWorkspaceContainer(_ context.Context, tenant *registry.Tenant) error {
	p.calls++
	return p.mutate(tenant)
}

func TestWorkspaceDeletePreservesLatestMetadataAndIsIdempotent(t *testing.T) {
	reg := newTestRegistry(t)
	if err := reg.CreateAccount(&registry.Account{ID: "a-delete", Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	tenant := &registry.Tenant{ID: "t-delete", AccountID: "a-delete", State: registry.TenantStateActive, DisplayName: "Original", ContainerID: "runtime"}
	if err := reg.Create(tenant); err != nil {
		t.Fatal(err)
	}
	p := &deletionMutationProvisioner{mutate: func(beingDeleted *registry.Tenant) error {
		if beingDeleted.State != registry.TenantStateDeleting {
			return fmt.Errorf("deprovision did not receive current deleting row: %+v", beingDeleted)
		}
		current, err := reg.Get(tenant.ID)
		if err != nil {
			return err
		}
		current.DisplayName = "Latest"
		current.PlanVersion = "msp_max"
		current.StripeSubscriptionID = "sub_latest"
		current.CurrentImageDigest = "image_latest"
		current.HealthCheckOK = false
		return reg.Update(current)
	}}
	var audit bytes.Buffer
	oldLogger := log.Logger
	log.Logger = zerolog.New(&audit)
	defer func() { log.Logger = oldLogger }()

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		req.SetPathValue("account_id", tenant.AccountID)
		req.SetPathValue("tenant_id", tenant.ID)
		res := httptest.NewRecorder()
		HandleDeleteTenant(reg, p)(res, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("DELETE = %d %s", res.Code, res.Body.String())
		}
		current, err := reg.Get(tenant.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State != registry.TenantStateDeleted || current.ContainerID != "" || current.DisplayName != "Latest" || current.PlanVersion != "msp_max" || current.StripeSubscriptionID != "sub_latest" || current.CurrentImageDigest != "image_latest" {
			t.Fatalf("finalization restored stale metadata: %+v", current)
		}
	}
	if p.calls != 1 {
		t.Fatalf("completed deletion deprovisioned %d times", p.calls)
	}
	var events []map[string]any
	for _, line := range strings.Split(audit.String(), "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) == nil && event["audit_event"] == "cp_tenant_delete" && event["outcome"] == "success" {
			events = append(events, event)
		}
	}
	if len(events) != 2 || events[0]["old_state"] != "active" || events[1]["old_state"] != "deleted" || events[0]["new_state"] != "deleted" || events[1]["new_state"] != "deleted" {
		t.Fatalf("missing or stale deletion audits: %+v", events)
	}

}

type tenantBillingFunc func(context.Context, *registry.Tenant, bool) error

func (f tenantBillingFunc) ResumeWorkspaceBilling(ctx context.Context, tenant *registry.Tenant, localMSPBilling bool) error {
	return f(ctx, tenant, localMSPBilling)
}

func TestWorkspaceManualResumeReconcilesRevokedBilling(t *testing.T) {
	reg := newTestRegistry(t)
	dir := t.TempDir()
	mux, p := newTestTenantMux(t, reg, dir)
	if err := reg.CreateAccount(&registry.Account{ID: "a-resume-real", Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, "a-resume-real", "msp_starter")
	tenant, err := p.ProvisionWorkspace(context.Background(), "a-resume-real", "Original")
	if err != nil {
		t.Fatal(err)
	}
	patch := func(state string) *httptest.ResponseRecorder {
		return doRequest(t, mux, httptest.NewRequest(http.MethodPatch, "/api/accounts/"+tenant.AccountID+"/tenants/"+tenant.ID, strings.NewReader(`{"state":"`+state+`"}`)))
	}
	if res := patch("suspended"); res.Code != http.StatusOK {
		t.Fatalf("suspend: %d %s", res.Code, res.Body.String())
	}
	sub := cpstripe.Subscription{ID: "sub_resume", Customer: "cus_test_a-resume-real", Status: "active", Metadata: map[string]string{"plan_version": "msp_starter"}}
	if err := p.HandleMSPSubscriptionDeleted(context.Background(), sub); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleMSPSubscriptionUpdated(context.Background(), sub); err != nil {
		t.Fatal(err)
	}
	current, err := reg.Get(tenant.ID)
	if err != nil || current.State != registry.TenantStateSuspended || !current.ManualHold {
		t.Fatalf("renewal cleared manual hold: %+v %v", current, err)
	}
	billingStore := config.NewFileBillingStore(filepath.Join(dir, tenant.ID))
	held, err := billingStore.GetBillingState("default")
	if err != nil {
		t.Fatal(err)
	}
	if held.EntitlementJWT != "" || held.EntitlementRefreshToken != "" || held.SubscriptionState != pkglicensing.SubStateSuspended {
		t.Fatal("renewal issued a paid lease while held")
	}
	rows, err := reg.ListHostedEntitlements()
	if err != nil || len(rows) != 1 || rows[0].RevokedAt == nil {
		t.Fatalf("held renewal recreated refresh authority: %v", err)
	}
	if res := patch("active"); res.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", res.Code, res.Body.String())
	}
	current, err = reg.Get(tenant.ID)
	if err != nil || current.State != registry.TenantStateActive || current.ManualHold {
		t.Fatalf("resume did not clear hold: %+v %v", current, err)
	}
	resumed, err := billingStore.GetBillingState("default")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.EntitlementJWT == "" || resumed.EntitlementRefreshToken == "" {
		t.Fatal("successful resume left the revoked/missing paid lease")
	}
	row, err := reg.GetHostedEntitlementByRefreshToken(resumed.EntitlementRefreshToken)
	if err != nil || row == nil || row.RevokedAt != nil {
		t.Fatalf("resume did not issue current refresh authority: %v", err)
	}
}

func TestWorkspaceResumeFailureKeepsHoldAndDoesNotReportSuccess(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Run(fmt.Sprint(withdraw), func(t *testing.T) {
			reg := newTestRegistry(t)
			if err := reg.CreateAccount(&registry.Account{ID: "a-resume-fail", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			createTestStripeAccount(t, reg, "a-resume-fail", "msp_starter")
			tenant := &registry.Tenant{ID: "t-resume-fail", AccountID: "a-resume-fail", State: registry.TenantStateSuspended, ManualHold: true}
			if err := reg.Create(tenant); err != nil {
				t.Fatal(err)
			}
			reconciler := tenantBillingFunc(func(context.Context, *registry.Tenant, bool) error {
				if withdraw {
					return errors.Join(reg.SetTenantState(tenant.ID, registry.TenantStateCanceled), fmt.Errorf("billing write failed"))
				}
				return fmt.Errorf("billing write failed")
			})
			req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"state":"active"}`))
			req.SetPathValue("account_id", tenant.AccountID)
			req.SetPathValue("tenant_id", tenant.ID)
			res := httptest.NewRecorder()
			HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{}, reconciler)(res, req)
			if res.Code != http.StatusServiceUnavailable {
				t.Fatalf("false resume success: %d %s", res.Code, res.Body.String())
			}
			current, _ := reg.Get(tenant.ID)
			want := registry.TenantStateSuspended
			if withdraw {
				want = registry.TenantStateCanceled
			}
			if current.State != want || (!withdraw && !current.ManualHold) {
				t.Fatalf("compensation lost hold/withdrawal: %+v", current)
			}
		})
	}
}

func TestWorkspaceFailedDeleteRetainsTerminalWithdrawal(t *testing.T) {
	reg := newTestRegistry(t)
	_, billing := newTestTenantMux(t, reg, t.TempDir())
	if err := reg.CreateAccount(&registry.Account{ID: "a-delete-fail", Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	createTestStripeAccount(t, reg, "a-delete-fail", "msp_starter")
	tenant, err := billing.ProvisionWorkspace(context.Background(), "a-delete-fail", "Original")
	if err != nil {
		t.Fatal(err)
	}
	p := &deletionMutationProvisioner{mutate: func(*registry.Tenant) error {
		_ = billing.HandleMSPSubscriptionDeleted(context.Background(), cpstripe.Subscription{ID: "sub_deleted", Customer: "cus_test_a-delete-fail"})
		return fmt.Errorf("fixture teardown failed")
	}}
	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req.SetPathValue("account_id", tenant.AccountID)
	req.SetPathValue("tenant_id", tenant.ID)
	res := httptest.NewRecorder()
	HandleDeleteTenant(reg, p)(res, req)
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("failed cleanup = %d", res.Code)
	}
	current, _ := reg.Get(tenant.ID)
	if current.State != registry.TenantStateDeleting {
		t.Fatalf("withdrawal erased failed-delete marker: %+v", current)
	}
	rows, err := reg.ListHostedEntitlements()
	if err != nil || len(rows) != 1 || rows[0].RevokedAt == nil {
		t.Fatalf("failed delete retained refresh authority: %v", err)
	}
}

func TestWorkspacePatchPreservesFailureAuditReasons(t *testing.T) {
	for _, tc := range []struct {
		name, body, reason string
		status             int
	}{
		{"name", `{"display_name":" "}`, "invalid_display_name", http.StatusBadRequest},
		{"state", `{"state":"invalid"}`, "invalid_state", http.StatusBadRequest},
		{"body", `{`, "invalid_json_body", http.StatusBadRequest},
		{"missing", `{}`, "tenant_not_found", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newTestRegistry(t)
			if err := reg.CreateAccount(&registry.Account{ID: "a-audit", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			tenant := &registry.Tenant{ID: "t-audit", AccountID: "a-audit", State: registry.TenantStateActive}
			if err := reg.Create(tenant); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(tc.body))
			req.SetPathValue("account_id", tenant.AccountID)
			id := tenant.ID
			if tc.name == "missing" {
				id = "t-missing"
			}
			req.SetPathValue("tenant_id", id)
			var output bytes.Buffer
			old := log.Logger
			log.Logger = zerolog.New(&output)
			defer func() { log.Logger = old }()
			res := httptest.NewRecorder()
			HandleUpdateTenantWithPolicy(reg, TenantMutationPolicy{})(res, req)
			if res.Code != tc.status {
				t.Fatalf("status %d, want %d", res.Code, tc.status)
			}
			var event map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
				t.Fatalf("missing/invalid audit: %v", err)
			}
			if event["audit_event"] != "cp_tenant_update" || event["outcome"] != "failure" || event["reason"] != tc.reason || event["account_id"] != tenant.AccountID || event["tenant_id"] != id {
				t.Fatalf("audit lost mutation attribution: %+v", event)
			}
		})
	}
}

type disconnectingProvisioner struct {
	disconnect context.CancelFunc
	ctxErr     error
}

func (p *disconnectingProvisioner) ProvisionWorkspace(ctx context.Context, accountID, displayName string) (*registry.Tenant, error) {
	p.disconnect()
	p.ctxErr = ctx.Err()
	return &registry.Tenant{ID: "t-acme", AccountID: accountID, DisplayName: displayName, State: registry.TenantStateActive}, p.ctxErr
}

func (p *disconnectingProvisioner) DeprovisionWorkspaceContainer(context.Context, *registry.Tenant) error {
	return nil
}

func TestCreateWorkspaceFinishesAfterTheBrowserDisconnects(t *testing.T) {
	reg := newTestRegistry(t)
	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	provisioner := &disconnectingProvisioner{disconnect: disconnect}
	mux := http.NewServeMux()
	mux.Handle("/api/accounts/{account_id}/tenants", HandleCreateTenantWithWorkspaceLimitPolicy(reg, provisioner, WorkspaceLimitPolicy{ProviderHostedMSP: true, ProviderMSPPlanVersion: "msp_growth"}))

	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(`{"display_name":"Acme Dental"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if provisioner.ctxErr != nil || rec.Code != http.StatusCreated {
		t.Fatalf("provisioning context = %v, status = %d, want provisioning to finish", provisioner.ctxErr, rec.Code)
	}
}

type fullDiskProvisioner struct{}

func (fullDiskProvisioner) ProvisionWorkspace(context.Context, string, string) (*registry.Tenant, error) {
	return nil, fmt.Errorf("admission denied: %w: data path /data has 1 bytes available", registry.ErrStorageAdmission)
}

func (fullDiskProvisioner) DeprovisionWorkspaceContainer(context.Context, *registry.Tenant) error {
	return nil
}

func TestCreateWorkspaceSaysWhenTheServerIsLowOnDisk(t *testing.T) {
	reg := newTestRegistry(t)
	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Test MSP"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/accounts/{account_id}/tenants", HandleCreateTenantWithWorkspaceLimitPolicy(reg, fullDiskProvisioner{}, WorkspaceLimitPolicy{ProviderHostedMSP: true, ProviderMSPPlanVersion: "msp_growth"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants", bytes.NewBufferString(`{"display_name":"Acme Dental"}`)))
	if rec.Code != http.StatusInsufficientStorage || !strings.Contains(rec.Body.String(), "low on disk space") || strings.Contains(rec.Body.String(), "/data") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}
