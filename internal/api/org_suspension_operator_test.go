package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

// The operator changes a suspension from another process while the workspace
// runs, so the workspace has to answer from what is on disk.
func TestOperatorSuspensionReachesARunningWorkspace(t *testing.T) {
	const tenantID = "t-running"
	cfg := &cloudcp.CPConfig{DataDir: t.TempDir()}
	reg, err := registry.NewTenantRegistry(cfg.ControlPlaneDir())
	require.NoError(t, err)
	require.NoError(t, reg.Create(&registry.Tenant{ID: tenantID, State: registry.TenantStateActive}))
	require.NoError(t, reg.Close())

	dataDir := filepath.Join(cfg.TenantsDir(), tenantID)
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	router := notificationAuthorityRouterAt(t, dataDir)
	status := func() int {
		return notificationAuthorityRequest(t, router, http.MethodGet, "/api/state", "", "org-a-owner", "org-a").Code
	}
	ctx := context.Background()
	require.Equal(t, http.StatusOK, status())
	_, err = cloudcp.SuspendOrg(ctx, cfg, tenantID, "org-a", "unpaid")
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, status())
	changed, err := cloudcp.LiftOrgSuspension(ctx, cfg, tenantID, "org-a", false)
	require.NoError(t, err)
	require.Equal(t, models.OrgStatusActive, changed.Status)
	require.Equal(t, http.StatusOK, status())
}
