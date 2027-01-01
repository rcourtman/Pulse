package cloudcp

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/workspaceorg"
	runtimeconfig "github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func suspensionFixture(t *testing.T) (*CPConfig, *runtimeconfig.MultiTenantPersistence) {
	t.Helper()
	settle := orgSuspensionSettle
	orgSuspensionSettle = time.Millisecond
	t.Cleanup(func() { orgSuspensionSettle = settle })
	cfg := &CPConfig{DataDir: t.TempDir()}
	reg, err := registry.NewTenantRegistry(cfg.ControlPlaneDir())
	require.NoError(t, err)
	defer reg.Close()
	for id, state := range map[string]registry.TenantState{
		"t-one": registry.TenantStateActive, "t-lost": registry.TenantStateActive, "t-gone": registry.TenantStateDeleted,
	} {
		require.NoError(t, reg.Create(&registry.Tenant{ID: id, State: state}))
	}
	dir := filepath.Join(cfg.TenantsDir(), "t-one")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	workspace := runtimeconfig.NewMultiTenantPersistence(dir)
	since := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	require.NoError(t, workspace.SaveOrganization(&models.Organization{ID: "t-one", DisplayName: "One", OwnerUserID: "u_owner",
		Members: []models.OrganizationMember{{UserID: "u_owner", Role: models.OrgRoleOwner}}}))
	require.NoError(t, workspace.SaveOrganization(&models.Organization{ID: "branch", DisplayName: "Branch", Status: models.OrgStatusSuspended, SuspendedAt: &since, SuspendReason: "requested"}))
	require.NoError(t, workspace.SaveOrganization(&models.Organization{ID: "leaving", DisplayName: "Leaving", Status: models.OrgStatusPendingDeletion}))
	return cfg, workspace
}

func TestListOrgSuspensionsCoversEveryOrganization(t *testing.T) {
	cfg, _ := suspensionFixture(t)
	damaged := filepath.Join(cfg.TenantsDir(), "t-one", "orgs", "damaged")
	require.NoError(t, os.MkdirAll(damaged, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(damaged, "org.json"), []byte("{"), 0o600))

	orgs := filepath.Dir(damaged)
	require.NoError(t, os.Symlink("branch", filepath.Join(orgs, "linked")))
	require.NoError(t, os.WriteFile(filepath.Join(orgs, "line\nbreak"), nil, 0o600))
	odd := filepath.Join(orgs, "odd")
	require.NoError(t, os.MkdirAll(odd, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(odd, "org.json"), []byte(`{"status":"active\nsuspended=0"}`), 0o600))

	list, err := ListOrgSuspensions(context.Background(), cfg)
	require.NoError(t, err)
	status := map[string]models.OrgStatus{}
	for _, org := range list.Organizations {
		require.Equal(t, "t-one", org.TenantID)
		status[org.OrgID] = org.Status
	}
	require.Equal(t, map[string]models.OrgStatus{
		"t-one": models.OrgStatusActive, "branch": models.OrgStatusSuspended, "leaving": models.OrgStatusPendingDeletion,
	}, status)
	// Neither may pass for "nothing is suspended".
	problems := strings.Join(list.Problems, "|")
	require.Len(t, list.Problems, 5, problems)
	for _, name := range []string{"t-lost", "damaged", "linked", `line\nbreak`, "odd"} {
		require.Contains(t, problems, name)
	}
	require.NotContains(t, problems, "\n")
}

func TestOrgSuspensionIsSetAndLiftedInTheWorkspace(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	ctx := context.Background()
	path := filepath.Join(cfg.TenantsDir(), "t-one", "orgs", "t-one", "org.json")
	if os.Geteuid() == 0 {
		require.NoError(t, os.Chown(path, 1000, 1000))
		require.NoError(t, os.Chown(filepath.Dir(path), 1000, 1000))
	}
	before, err := os.Stat(path)
	require.NoError(t, err)
	// A key made here would belong to the operator, out of the workspace's reach.
	key := filepath.Join(filepath.Dir(path), ".encryption.key")
	require.NoError(t, os.RemoveAll(key))

	// Without an organization the command means the workspace's own.
	changed, err := SuspendOrg(ctx, cfg, "t-one", "", " unpaid ")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusSuspended, changed.Status)
	org, err := workspace.LoadOrganizationStrict("t-one")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusSuspended, org.Status)
	require.NotNil(t, org.SuspendedAt)
	require.Equal(t, "unpaid", org.SuspendReason)
	require.Len(t, org.Members, 1)

	after, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, before.Sys().(*syscall.Stat_t).Uid, after.Sys().(*syscall.Stat_t).Uid, "the workspace can no longer read its organization")
	require.Equal(t, before.Mode(), after.Mode())
	require.NoFileExists(t, key)

	_, err = SuspendOrg(ctx, cfg, "t-one", "", "")
	require.ErrorContains(t, err, "not active")

	for _, orgID := range []string{"", "branch"} {
		changed, err = LiftOrgSuspension(ctx, cfg, "t-one", orgID, false)
		require.NoError(t, err)
		org, err = workspace.LoadOrganizationStrict(changed.OrgID)
		require.NoError(t, err)
		require.Equal(t, models.OrgStatusActive, org.Status)
		require.Nil(t, org.SuspendedAt)
		require.Empty(t, org.SuspendReason)
	}
}

func TestOrgSuspensionRefusesWhatItCannotChange(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ tenant, org, want string }{
		{"", "", "tenant id is required"},
		{"t-none", "", "not found"},
		{"t-lost", "", "no such file"},
		{"t-one", "default", "default organization"},
		{"t-one", "none", "not found"},
		{"t-one", "../t-one", "invalid organization ID"},
	} {
		_, err := LiftOrgSuspension(ctx, cfg, tc.tenant, tc.org, false)
		require.ErrorContains(t, err, tc.want, "lift %s/%s", tc.tenant, tc.org)
		_, err = SuspendOrg(ctx, cfg, tc.tenant, tc.org, "")
		require.ErrorContains(t, err, tc.want, "suspend %s/%s", tc.tenant, tc.org)
	}
	_, err := LiftOrgSuspension(ctx, cfg, "t-one", "", false)
	require.ErrorContains(t, err, "not suspended")
	require.False(t, workspace.OrgExists("none"))
}

func TestLiftKeepsAnOrganizationWaitingToBeDeleted(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	ctx := context.Background()
	org, err := workspace.LoadOrganizationStrict("leaving")
	require.NoError(t, err)
	now := time.Now()
	org.SuspendedAt, org.DeletionRequestedAt, org.RetentionDays = &now, &now, 30
	require.NoError(t, workspace.SaveOrganization(org))

	_, err = SuspendOrg(ctx, cfg, "t-one", "leaving", "")
	require.ErrorContains(t, err, "pending_deletion")
	_, err = LiftOrgSuspension(ctx, cfg, "t-one", "leaving", false)
	require.ErrorContains(t, err, "--cancel-deletion")

	_, err = LiftOrgSuspension(ctx, cfg, "t-one", "leaving", true)
	require.NoError(t, err)
	org, err = workspace.LoadOrganizationStrict("leaving")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusActive, org.Status)
	require.Nil(t, org.SuspendedAt)
	require.Nil(t, org.DeletionRequestedAt, "the reaper would still delete it")
	require.Zero(t, org.RetentionDays)
}

func TestOrgSuspensionKeepsFieldsItDoesNotKnow(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	path := filepath.Join(cfg.TenantsDir(), "t-one", "orgs", "branch", "org.json")
	// Older records have no ID, and Go reads field names in any case.
	require.NoError(t, os.WriteFile(path, []byte(`{"displayName":"Branch","STATUS":"suspended","SuspendedAt":"2026-12-01T09:00:00Z","fromTheFuture":{"a":1}}`), 0o600))
	_, err := LiftOrgSuspension(context.Background(), cfg, "t-one", "branch", false)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"branch","displayName":"Branch","status":"active","createdAt":"0001-01-01T00:00:00Z","fromTheFuture":{"a":1}}`, string(data))
	org, err := workspace.LoadOrganizationStrict("branch")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusActive, org.Status)
}

func TestOrgSuspensionUsesOnlyPlainFilesAndDirectories(t *testing.T) {
	cfg, _ := suspensionFixture(t)
	other := filepath.Join(cfg.TenantsDir(), "t-two", "orgs", "t-one")
	require.NoError(t, os.MkdirAll(other, 0o755))
	record := []byte(`{"id":"t-one","status":"active"}`)
	require.NoError(t, os.WriteFile(filepath.Join(other, "org.json"), record, 0o600))
	workspace := filepath.Join(cfg.TenantsDir(), "t-one")
	org := filepath.Join(workspace, "orgs", "t-one")

	untouched := func() {
		t.Helper()
		_, err := SuspendOrg(context.Background(), cfg, "t-one", "", "")
		require.Error(t, err)
		data, err := os.ReadFile(filepath.Join(other, "org.json"))
		require.NoError(t, err)
		require.Equal(t, record, data)
	}
	require.NoError(t, os.Remove(filepath.Join(org, "org.json")))
	require.NoError(t, os.Symlink(filepath.Join(other, "org.json"), filepath.Join(org, "org.json")))
	untouched()
	require.NoError(t, os.Remove(filepath.Join(org, "org.json")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(org, "org.json"), 0o600))
	untouched()
	require.NoError(t, os.RemoveAll(org))
	require.NoError(t, os.Symlink(other, org))
	untouched()
	require.NoError(t, os.RemoveAll(filepath.Join(workspace, "orgs")))
	require.NoError(t, os.Symlink(filepath.Dir(other), filepath.Join(workspace, "orgs")))
	untouched()
}

// Neither side may lose what it reported as saved, and the workspace must be able
// to read the file throughout.
func TestOrgSuspensionAndWorkspaceSavesDoNotOverwriteEachOther(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	ctx := context.Background()
	stop, done := make(chan struct{}), make(chan int)
	go func() {
		saved := 0
		defer func() { done <- saved }()
		for {
			select {
			case <-stop:
				return
			default:
			}
			org, err := workspace.LoadOrganizationStrict("t-one")
			if !assert.NoError(t, err) {
				return
			}
			org.DisplayName = strconv.Itoa(saved + 1)
			if err := workspace.SaveOrganization(org); err == nil {
				saved++
			} else if !assert.ErrorIs(t, err, runtimeconfig.ErrOrganizationChanged) {
				return
			}
		}
	}()
	for range 100 {
		_, err := SuspendOrg(ctx, cfg, "t-one", "", "")
		require.NoError(t, err)
		_, err = LiftOrgSuspension(ctx, cfg, "t-one", "", false)
		require.NoError(t, err)
	}
	_, err := SuspendOrg(ctx, cfg, "t-one", "", "")
	require.NoError(t, err)
	close(stop)
	saved := <-done
	org, err := workspace.LoadOrganizationStrict("t-one")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusSuspended, org.Status)
	require.Positive(t, saved)
	require.Equal(t, strconv.Itoa(saved), org.DisplayName)
}

// A workspace from before the shared lock can still save over a change.
func TestOrgSuspensionIsRepeatedWhenAnOlderWorkspaceOverwritesIt(t *testing.T) {
	cfg, workspace := suspensionFixture(t)
	orgSuspensionSettle = 200 * time.Millisecond
	path := filepath.Join(cfg.TenantsDir(), "t-one", "orgs", "t-one", "org.json")
	stale, err := os.ReadFile(path)
	require.NoError(t, err)
	overwritten := make(chan struct{})
	go func() {
		defer close(overwritten)
		for range 2000 {
			if data, _ := os.ReadFile(path); strings.Contains(string(data), "suspended") {
				assert.NoError(t, os.WriteFile(path, stale, 0o600))
				return
			}
			time.Sleep(time.Millisecond)
		}
		assert.Fail(t, "the suspension was never saved")
	}()
	_, err = SuspendOrg(context.Background(), cfg, "t-one", "", "")
	require.NoError(t, err)
	<-overwritten
	org, err := workspace.LoadOrganizationStrict("t-one")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusSuspended, org.Status)
}

// A lock that is never released only delays the change.
func TestOrgSuspensionDoesNotDependOnTheWorkspaceReleasingItsLock(t *testing.T) {
	cfg, _ := suspensionFixture(t)
	wait := workspaceorg.LockWait
	workspaceorg.LockWait = 50 * time.Millisecond
	t.Cleanup(func() { workspaceorg.LockWait = wait })
	held, err := os.Open(filepath.Join(cfg.TenantsDir(), "t-one", "orgs", "t-one"))
	require.NoError(t, err)
	defer held.Close()
	require.NoError(t, syscall.Flock(int(held.Fd()), syscall.LOCK_EX))
	changed, err := SuspendOrg(context.Background(), cfg, "t-one", "", "")
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusSuspended, changed.Status)
}
