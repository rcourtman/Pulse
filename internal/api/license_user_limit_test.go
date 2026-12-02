package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	licensetestsupport "github.com/rcourtman/pulse-go-rewrite/pkg/licensing/testsupport"
)

func setMaxUsersLimitForTests(t *testing.T, limits map[string]int64) {
	t.Helper()

	t.Setenv("PULSE_LICENSE_DEV_MODE", "true")

	service := pkglicensing.NewService()
	licenseKey, err := licensetestsupport.GenerateLicenseForTesting("users-limit@example.com", pkglicensing.TierPro, 24*time.Hour)
	if err != nil {
		t.Fatalf("failed to generate test license: %v", err)
	}

	lic, err := service.Activate(licenseKey)
	if err != nil {
		t.Fatalf("failed to activate test license: %v", err)
	}
	lic.Claims.Limits = limits

	SetLicenseServiceProvider(&staticLicenseProvider{service: service})
	t.Cleanup(func() {
		SetLicenseServiceProvider(nil)
	})
}

func organizationWithMemberCount(count int) *models.Organization {
	members := make([]models.OrganizationMember, count)
	for i := 0; i < count; i++ {
		members[i] = models.OrganizationMember{
			UserID: fmt.Sprintf("user-%d", i+1),
			Role:   models.OrgRoleViewer,
		}
	}

	return &models.Organization{
		ID:      "test-org",
		Members: members,
	}
}

func TestMaxUsersLimitForContext_NoService(t *testing.T) {
	SetLicenseServiceProvider(nil)
	t.Cleanup(func() {
		SetLicenseServiceProvider(nil)
	})

	limit := maxUsersLimitForContext(context.Background())
	if limit != 0 {
		t.Fatalf("expected limit 0, got %d", limit)
	}
}

func TestMaxUsersLimitForContext_NoLicense(t *testing.T) {
	service := pkglicensing.NewService()
	SetLicenseServiceProvider(&staticLicenseProvider{service: service})
	t.Cleanup(func() {
		SetLicenseServiceProvider(nil)
	})

	limit := maxUsersLimitForContext(context.Background())
	if limit != 0 {
		t.Fatalf("expected limit 0, got %d", limit)
	}
}

func TestMaxUsersLimitForContext_NoLimit(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		pkglicensing.MaxMonitoredSystemsLicenseGateKey: 10,
	})

	limit := maxUsersLimitForContext(context.Background())
	if limit != 0 {
		t.Fatalf("expected limit 0, got %d", limit)
	}
}

func TestMaxUsersLimitForContext_WithLimit(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 5,
	})

	limit := maxUsersLimitForContext(context.Background())
	if limit != 5 {
		t.Fatalf("expected limit 5, got %d", limit)
	}
}

func TestCurrentUserCount_Nil(t *testing.T) {
	count := currentUserCount(nil)
	if count != 0 {
		t.Fatalf("expected count 0, got %d", count)
	}
}

func TestCurrentUserCount_WithMembers(t *testing.T) {
	org := organizationWithMemberCount(3)

	count := currentUserCount(org)
	if count != 3 {
		t.Fatalf("expected count 3, got %d", count)
	}
}

func TestEnforceUserLimitForMemberAdd_Unlimited(t *testing.T) {
	SetLicenseServiceProvider(nil)
	t.Cleanup(func() {
		SetLicenseServiceProvider(nil)
	})

	rec := httptest.NewRecorder()
	blocked := enforceUserLimitForMemberAdd(rec, context.Background(), organizationWithMemberCount(10))

	if blocked {
		t.Fatalf("expected request to be allowed")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
}

func TestEnforceUserLimitForMemberAdd_UnderLimit(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 5,
	})

	rec := httptest.NewRecorder()
	blocked := enforceUserLimitForMemberAdd(rec, context.Background(), organizationWithMemberCount(2))

	if blocked {
		t.Fatalf("expected request to be allowed")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
}

func TestEnforceUserLimitForMemberAdd_AtLimit(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 5,
	})

	rec := httptest.NewRecorder()
	blocked := enforceUserLimitForMemberAdd(rec, context.Background(), organizationWithMemberCount(5))

	if !blocked {
		t.Fatalf("expected request to be blocked")
	}
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected status %d, got %d", http.StatusPaymentRequired, rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}

	if payload["error"] != "license_required" {
		t.Fatalf("expected error license_required, got %v", payload["error"])
	}
	if payload["feature"] != maxUsersLicenseGateKey {
		t.Fatalf("expected feature %q, got %v", maxUsersLicenseGateKey, payload["feature"])
	}

	message, _ := payload["message"].(string)
	if !strings.Contains(message, "User limit reached (5/5)") {
		t.Fatalf("expected message to include limit details, got %q", message)
	}
}

func TestEnforceUserLimitForMemberAdd_OverLimit(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 5,
	})

	rec := httptest.NewRecorder()
	blocked := enforceUserLimitForMemberAdd(rec, context.Background(), organizationWithMemberCount(6))

	if !blocked {
		t.Fatalf("expected request to be blocked")
	}
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected status %d, got %d", http.StatusPaymentRequired, rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}

	if payload["error"] != "license_required" {
		t.Fatalf("expected error license_required, got %v", payload["error"])
	}
	if payload["feature"] != maxUsersLicenseGateKey {
		t.Fatalf("expected feature %q, got %v", maxUsersLicenseGateKey, payload["feature"])
	}

	message, _ := payload["message"].(string)
	if !strings.Contains(message, "User limit reached (6/5)") {
		t.Fatalf("expected message to include limit details, got %q", message)
	}
}

type seatLimitStubRBACManager struct {
	assignments map[string][]string
	readErr     error
}

func (m *seatLimitStubRBACManager) GetRoles() []auth.Role                       { return nil }
func (m *seatLimitStubRBACManager) GetRole(string) (auth.Role, bool)            { return auth.Role{}, false }
func (m *seatLimitStubRBACManager) SaveRole(auth.Role) error                    { return nil }
func (m *seatLimitStubRBACManager) DeleteRole(string) error                     { return nil }
func (m *seatLimitStubRBACManager) AssignRole(string, string) error             { return nil }
func (m *seatLimitStubRBACManager) RemoveRole(string, string) error             { return nil }
func (m *seatLimitStubRBACManager) GetUserPermissions(string) []auth.Permission { return nil }
func (m *seatLimitStubRBACManager) UpdateUserRoles(username string, roleIDs []string) error {
	if m.assignments == nil {
		m.assignments = map[string][]string{}
	}
	m.assignments[username] = append([]string(nil), roleIDs...)
	return nil
}
func (m *seatLimitStubRBACManager) GetUserAssignment(username string) (auth.UserRoleAssignment, bool) {
	roles, ok := m.assignments[username]
	if !ok {
		return auth.UserRoleAssignment{}, false
	}
	return auth.UserRoleAssignment{Username: username, RoleIDs: roles}, true
}
func (m *seatLimitStubRBACManager) GetUserAssignments() []auth.UserRoleAssignment {
	out := make([]auth.UserRoleAssignment, 0, len(m.assignments))
	for user, roles := range m.assignments {
		out = append(out, auth.UserRoleAssignment{Username: user, RoleIDs: roles})
	}
	return out
}
func (m *seatLimitStubRBACManager) GetRolesWithError() ([]auth.Role, error) { return nil, m.readErr }
func (m *seatLimitStubRBACManager) GetUserPermissionsWithError(string) ([]auth.Permission, error) {
	return nil, m.readErr
}
func (m *seatLimitStubRBACManager) GetUserAssignmentWithError(username string) (auth.UserRoleAssignment, bool, error) {
	if m.readErr != nil {
		return auth.UserRoleAssignment{}, false, m.readErr
	}
	a, ok := m.GetUserAssignment(username)
	return a, ok, nil
}
func (m *seatLimitStubRBACManager) GetUserAssignmentsWithError() ([]auth.UserRoleAssignment, error) {
	if m.readErr != nil {
		return nil, m.readErr
	}
	return m.GetUserAssignments(), nil
}

func TestEnforceUserLimitForRBACAssignment_ProSeatCapAndExemptions(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 3,
	})

	mgr := &seatLimitStubRBACManager{
		assignments: map[string][]string{
			"alice":    {auth.RoleAdmin},
			"bob":      {auth.RoleOperator},
			"charlie":  {auth.RoleViewer},
			"unseated": {}, // SSO record without assigned roles does not consume a seat
		},
	}

	// 1. Adding a 4th newly seated user is blocked with HTTP 402.
	rec := httptest.NewRecorder()
	blocked, exceeded := enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "dave", []string{auth.RoleViewer})
	if !blocked || !exceeded {
		t.Fatalf("expected 4th seated user to be blocked for seat limit, got blocked=%v exceeded=%v", blocked, exceeded)
	}
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected HTTP 402, got %d", rec.Code)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode 402 response: %v", err)
	}
	if payload["feature"] != maxUsersLicenseGateKey {
		t.Fatalf("expected feature %q, got %v", maxUsersLicenseGateKey, payload["feature"])
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "User limit reached (3/3)") {
		t.Fatalf("expected 3/3 limit message, got %q", msg)
	}

	// 2. Assigning roles to a previously unseated (0-role) user when at 3/3 is also blocked.
	rec = httptest.NewRecorder()
	blocked, exceeded = enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "unseated", []string{auth.RoleViewer})
	if !blocked || !exceeded || rec.Code != http.StatusPaymentRequired {
		t.Fatalf("expected promoting unseated user at 3/3 to return 402, got blocked=%v exceeded=%v code=%d", blocked, exceeded, rec.Code)
	}

	// 3. Updating roles for an already-seated user at 3/3 is allowed.
	rec = httptest.NewRecorder()
	blocked, exceeded = enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "bob", []string{auth.RoleAdmin})
	if blocked || exceeded {
		t.Fatalf("expected updating existing seated user to be allowed, got blocked=%v exceeded=%v", blocked, exceeded)
	}

	// 4. Clearing roles (empty roleIds) is always allowed.
	rec = httptest.NewRecorder()
	blocked, exceeded = enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "dave", []string{})
	if blocked || exceeded {
		t.Fatalf("expected empty role assignment to be allowed, got blocked=%v exceeded=%v", blocked, exceeded)
	}

	// 5. Removing a seated user frees a seat so a new user can be seated.
	delete(mgr.assignments, "charlie")
	rec = httptest.NewRecorder()
	blocked, exceeded = enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "dave", []string{auth.RoleViewer})
	if blocked || exceeded {
		t.Fatalf("expected 3rd seated user to be allowed when 2/3 used, got blocked=%v exceeded=%v", blocked, exceeded)
	}

	// 6. Store read failure fails closed without marking limitExceeded.
	mgr.readErr = fmt.Errorf("store unavailable")
	rec = httptest.NewRecorder()
	blocked, exceeded = enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "eve", []string{auth.RoleViewer})
	if !blocked || exceeded || rec.Code == http.StatusPaymentRequired {
		t.Fatalf("expected store error to fail closed with 5xx, got blocked=%v exceeded=%v code=%d", blocked, exceeded, rec.Code)
	}
}

func TestEnforceUserLimitForRBACAssignment_UnlimitedBusinessAllowsAnyCount(t *testing.T) {
	setMaxUsersLimitForTests(t, map[string]int64{
		maxUsersLicenseGateKey: 0,
	})
	mgr := &seatLimitStubRBACManager{
		assignments: map[string][]string{
			"u1": {auth.RoleAdmin},
			"u2": {auth.RoleOperator},
			"u3": {auth.RoleViewer},
			"u4": {auth.RoleViewer},
		},
	}
	rec := httptest.NewRecorder()
	blocked, exceeded := enforceUserLimitForRBACAssignment(rec, context.Background(), mgr, "u5", []string{auth.RoleViewer})
	if blocked || exceeded {
		t.Fatalf("expected unlimited license to allow 5th seated user, got blocked=%v exceeded=%v", blocked, exceeded)
	}
}
