package cloudcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	cpDocker "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/docker"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

func TestTenantRuntimeRollout_ReconcilesLiveContainerAlreadyOnTargetImage(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-ROLLSYNC", ContainerID: "stale-registry-id"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "live-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:target",
		ImageID:   "sha256:target",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	})
	docker.health["live-container"] = []bool{true}
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	clock := newFakeTenantRuntimeRolloutClock()

	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, clock)
	result, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:target",
	})
	if err != nil {
		t.Fatalf("Rollout() error = %v", err)
	}

	if !result.ReconciledOnly {
		t.Fatalf("ReconciledOnly = false, want true")
	}
	if len(sync.snapshots) != 0 {
		t.Fatalf("snapshot count = %d, want 0", len(sync.snapshots))
	}
	if got := reg.updatedTenant.ContainerID; got != "live-container" {
		t.Fatalf("updated tenant container id = %q, want live-container", got)
	}
	if got := reg.updatedTenant.CurrentImageDigest; got != "sha256:target" {
		t.Fatalf("updated tenant image digest = %q, want sha256:target", got)
	}
	if !reg.updatedTenant.HealthCheckOK {
		t.Fatalf("updated tenant health_check_ok = false, want true")
	}
	if len(docker.createCalls) != 0 {
		t.Fatalf("create call count = %d, want 0", len(docker.createCalls))
	}
}

func TestTenantRuntimeRollout_RollsForwardCanonically(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-ROLLFWD", ContainerID: "old-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "old-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:old",
		ImageID:   "sha256:old",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	})
	docker.queueCreate(&cpDocker.RuntimeContainerInfo{
		ID:        "new-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:new",
		ImageID:   "sha256:new",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	}, nil)
	docker.health["new-container"] = []bool{true}
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	clock := newFakeTenantRuntimeRolloutClock()

	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, clock)
	result, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:new",
		RunID:    "aliasfix",
	})
	if err != nil {
		t.Fatalf("Rollout() error = %v", err)
	}

	if result.ReconciledOnly {
		t.Fatalf("ReconciledOnly = true, want false")
	}
	if got := result.BackupContainerName; got != "pulse-t-ROLLFWD.pre-aliasfix" {
		t.Fatalf("backup container name = %q, want pulse-t-ROLLFWD.pre-aliasfix", got)
	}
	if len(sync.snapshots) != 1 {
		t.Fatalf("snapshot count = %d, want 1", len(sync.snapshots))
	}
	if len(sync.restores) != 0 {
		t.Fatalf("restore count = %d, want 0", len(sync.restores))
	}
	if got := reg.updatedTenant.ContainerID; got != "new-container" {
		t.Fatalf("updated tenant container id = %q, want new-container", got)
	}
	if got := reg.updatedTenant.CurrentImageDigest; got != "sha256:new" {
		t.Fatalf("updated tenant image digest = %q, want sha256:new", got)
	}
	if len(docker.renameCalls) != 1 {
		t.Fatalf("rename count = %d, want 1", len(docker.renameCalls))
	}
	if docker.renameCalls[0].newName != "pulse-t-ROLLFWD.pre-aliasfix" {
		t.Fatalf("rename target = %q, want pulse-t-ROLLFWD.pre-aliasfix", docker.renameCalls[0].newName)
	}
	if len(docker.createCalls) != 1 {
		t.Fatalf("create call count = %d, want 1", len(docker.createCalls))
	}
	if docker.createCalls[0].tenantID != tenant.ID {
		t.Fatalf("created tenant id = %q, want %q", docker.createCalls[0].tenantID, tenant.ID)
	}
	if docker.createCalls[0].tenantDataDir != filepath.Join(service.tenantsDir, tenant.ID) {
		t.Fatalf("created tenant data dir = %q", docker.createCalls[0].tenantDataDir)
	}
}

func TestTenantRuntimeRollout_RollsBackOnHealthFailure(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-ROLLBACK", ContainerID: "old-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "old-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:old",
		ImageID:   "sha256:old",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	})
	docker.queueCreate(&cpDocker.RuntimeContainerInfo{
		ID:        "new-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:new",
		ImageID:   "sha256:new",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	}, nil)
	docker.health["new-container"] = []bool{false, false, false}
	docker.health["old-container"] = []bool{true}
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	clock := newFakeTenantRuntimeRolloutClock()

	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, clock)
	_, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID:      tenant.ID,
		Image:         "pulse-runtime:new",
		RunID:         "rollback",
		HealthTimeout: 5 * time.Second,
	})
	if err == nil {
		t.Fatalf("Rollout() error = nil, want rollback failure")
	}

	if len(sync.snapshots) != 1 {
		t.Fatalf("snapshot count = %d, want 1", len(sync.snapshots))
	}
	if len(sync.restores) != 1 {
		t.Fatalf("restore count = %d, want 1", len(sync.restores))
	}
	if got := reg.updatedTenant.ContainerID; got != "old-container" {
		t.Fatalf("updated tenant container id = %q, want old-container", got)
	}
	if got := reg.updatedTenant.CurrentImageDigest; got != "sha256:old" {
		t.Fatalf("updated tenant image digest = %q, want sha256:old", got)
	}
	if len(docker.removeCalls) == 0 || docker.removeCalls[0] != "new-container" {
		t.Fatalf("remove calls = %v, want new-container removed", docker.removeCalls)
	}
	if got := docker.byName[tenantRuntimeContainerName(tenant.ID)]; got == nil || got.ID != "old-container" {
		t.Fatalf("canonical container after rollback = %#v, want old-container", got)
	}
}

func TestFilesystemTenantRuntimeSynchronizer_SnapshotAndRestore(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srcDir := t.TempDir()
	snapshotDir := filepath.Join(t.TempDir(), "snapshot")
	restoreDir := t.TempDir()

	mustWrite := func(path, contents string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir parent %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatalf("write file %s: %v", path, err)
		}
	}

	mustWrite(filepath.Join(srcDir, "billing.json"), "{\"valid\":true}\n", 0o600)
	mustWrite(filepath.Join(srcDir, "secrets", "handoff.key"), "handoff-key\n", 0o600)
	if err := os.Symlink(filepath.Join("secrets", "handoff.key"), filepath.Join(srcDir, ".cloud_handoff_key")); err != nil {
		t.Fatalf("symlink .cloud_handoff_key: %v", err)
	}

	syncer := filesystemTenantRuntimeSynchronizer{}
	if err := syncer.Snapshot(ctx, srcDir, snapshotDir); err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(snapshotDir, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("snapshot stale.txt stat err = %v, want not-exist", err)
	}
	billingPath := filepath.Join(snapshotDir, "billing.json")
	billingBytes, err := os.ReadFile(billingPath)
	if err != nil {
		t.Fatalf("read snapshot billing.json: %v", err)
	}
	if got := string(billingBytes); got != "{\"valid\":true}\n" {
		t.Fatalf("snapshot billing.json = %q, want %q", got, "{\"valid\":true}\n")
	}
	if info, err := os.Stat(billingPath); err != nil {
		t.Fatalf("stat snapshot billing.json: %v", err)
	} else if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("snapshot billing.json mode = %o, want 600", got)
	}
	if target, err := os.Readlink(filepath.Join(snapshotDir, ".cloud_handoff_key")); err != nil {
		t.Fatalf("readlink snapshot .cloud_handoff_key: %v", err)
	} else if target != filepath.Join("secrets", "handoff.key") {
		t.Fatalf("snapshot symlink target = %q, want %q", target, filepath.Join("secrets", "handoff.key"))
	}

	mustWrite(filepath.Join(restoreDir, "obsolete.txt"), "old\n", 0o644)
	if err := syncer.Restore(ctx, snapshotDir, restoreDir); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoreDir, "obsolete.txt")); !os.IsNotExist(err) {
		t.Fatalf("restore obsolete.txt stat err = %v, want not-exist", err)
	}
	restoredBytes, err := os.ReadFile(filepath.Join(restoreDir, "secrets", "handoff.key"))
	if err != nil {
		t.Fatalf("read restored handoff.key: %v", err)
	}
	if got := string(restoredBytes); got != "handoff-key\n" {
		t.Fatalf("restored handoff.key = %q, want %q", got, "handoff-key\n")
	}
}

func TestTenantRuntimeRollout_RecreatesSameImageWhenRoutingContractDrifts(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-MixedCase", ContainerID: "live-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "live-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:target",
		ImageID:   "sha256:target",
		Running:   true,
		RouteHost: "t-MixedCase.cloud.pulserelay.pro",
		PublicURL: "https://t-MixedCase.cloud.pulserelay.pro",
	})
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.queueCreate(&cpDocker.RuntimeContainerInfo{
		ID:        "new-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:target",
		ImageID:   "sha256:target",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	}, nil)
	docker.health["new-container"] = []bool{true}
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	clock := newFakeTenantRuntimeRolloutClock()

	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, clock)
	result, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:target",
		RunID:    "routingfix",
	})
	if err != nil {
		t.Fatalf("Rollout() error = %v", err)
	}

	if result.ReconciledOnly {
		t.Fatalf("ReconciledOnly = true, want false")
	}
	if len(docker.createCalls) != 1 {
		t.Fatalf("create call count = %d, want 1", len(docker.createCalls))
	}
	if got := reg.updatedTenant.ContainerID; got != "new-container" {
		t.Fatalf("updated tenant container id = %q, want new-container", got)
	}
	if got := reg.updatedTenant.CurrentImageDigest; got != "sha256:target" {
		t.Fatalf("updated tenant image digest = %q, want sha256:target", got)
	}
	if len(sync.snapshots) != 1 {
		t.Fatalf("snapshot count = %d, want 1", len(sync.snapshots))
	}
}

func TestTenantRuntimeRollout_RecreatesMissingRuntimeFromTenantData(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-MISSING01", ContainerID: "removed-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.queueCreate(&cpDocker.RuntimeContainerInfo{
		ID:        "recreated-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:stable",
		ImageID:   "sha256:stable",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	}, nil)
	docker.health["recreated-container"] = []bool{true}
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	clock := newFakeTenantRuntimeRolloutClock()

	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, clock)
	result, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:stable",
	})
	if err != nil {
		t.Fatalf("Rollout() error = %v", err)
	}

	if !result.RestoredMissing {
		t.Fatalf("RestoredMissing = false, want true")
	}
	if result.ReconciledOnly {
		t.Fatalf("ReconciledOnly = true, want false")
	}
	if len(sync.snapshots) != 1 {
		t.Fatalf("snapshot count = %d, want 1", len(sync.snapshots))
	}
	if len(docker.createCalls) != 1 {
		t.Fatalf("create call count = %d, want 1", len(docker.createCalls))
	}
	if docker.createCalls[0].tenantDataDir != filepath.Join(service.tenantsDir, tenant.ID) {
		t.Fatalf("created tenant data dir = %q", docker.createCalls[0].tenantDataDir)
	}
	if got := reg.updatedTenant.ContainerID; got != "recreated-container" {
		t.Fatalf("updated tenant container id = %q, want recreated-container", got)
	}
	if got := reg.updatedTenant.CurrentImageDigest; got != "sha256:stable" {
		t.Fatalf("updated tenant image digest = %q, want sha256:stable", got)
	}
	if !reg.updatedTenant.HealthCheckOK {
		t.Fatalf("updated tenant health_check_ok = false, want true")
	}
}

func TestTenantRuntimeRollout_MobileProofTenantUsesCanonicalRuntimeContract(t *testing.T) {
	t.Parallel()

	tenantID := "t-MobileProof01"
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenantID)

	if got := tenantRuntimeContainerName(tenantID); got != "pulse-t-MobileProof01" {
		t.Fatalf("tenant runtime container name = %q, want pulse-t-MobileProof01", got)
	}
	if routing.Host != "t-mobileproof01.cloud.pulserelay.pro" {
		t.Fatalf("proof tenant route host = %q", routing.Host)
	}
	if routing.PublicURL != "https://t-mobileproof01.cloud.pulserelay.pro" {
		t.Fatalf("proof tenant public URL = %q", routing.PublicURL)
	}
}

func TestTenantRuntimeRollout_AdmissionFailureStopsBeforeSnapshotOrContainerSwap(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-ADMIT01", ContainerID: "old-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	routing := docker.DesiredRuntimeRouting(tenant.ID)
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "old-container",
		Name:      tenantRuntimeContainerName(tenant.ID),
		ImageRef:  "pulse-runtime:old",
		ImageID:   "sha256:old",
		Running:   true,
		RouteHost: routing.Host,
		PublicURL: routing.PublicURL,
	})
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, newFakeTenantRuntimeRolloutClock())
	service.admissionCheck = func(context.Context) error {
		return errors.New("storage pressure")
	}

	_, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:new",
	})
	if err == nil || !strings.Contains(err.Error(), "storage pressure") {
		t.Fatalf("Rollout error = %v, want storage pressure", err)
	}
	if len(sync.snapshots) != 0 {
		t.Fatalf("snapshot count = %d, want 0", len(sync.snapshots))
	}
	if len(docker.stopCalls) != 0 || len(docker.renameCalls) != 0 || len(docker.createCalls) != 0 {
		t.Fatalf("docker mutated before admission failure: stops=%v renames=%v creates=%v", docker.stopCalls, docker.renameCalls, docker.createCalls)
	}
}

func TestTenantRuntimeRollout_AdmissionFailureStopsMissingRuntimeRestore(t *testing.T) {
	t.Parallel()

	tenant := &registry.Tenant{State: registry.TenantStateActive, ID: "t-ADMIT02", ContainerID: "removed-container"}
	reg := &fakeTenantRuntimeRolloutRegistry{tenant: tenant}
	docker := newFakeTenantRuntimeRolloutDocker()
	sync := &fakeTenantRuntimeRolloutSynchronizer{}
	service := newTestTenantRuntimeRolloutService(t, reg, docker, sync, newFakeTenantRuntimeRolloutClock())
	service.admissionCheck = func(context.Context) error {
		return errors.New("storage pressure")
	}

	_, err := service.Rollout(context.Background(), TenantRuntimeRolloutOptions{
		TenantID: tenant.ID,
		Image:    "pulse-runtime:stable",
	})
	if err == nil || !strings.Contains(err.Error(), "storage pressure") {
		t.Fatalf("Rollout error = %v, want storage pressure", err)
	}
	if len(docker.createCalls) != 0 {
		t.Fatalf("create call count = %d, want 0", len(docker.createCalls))
	}
	if len(sync.restores) != 0 {
		t.Fatalf("restore count = %d, want 0", len(sync.restores))
	}
}

func TestTenantRuntimeContractReconcilePlan_AllTenantsClassifiesNoopRolloutAndSkip(t *testing.T) {
	t.Parallel()

	tenantNoop := &registry.Tenant{State: registry.TenantStateActive, ID: "t-NOOP12345", ContainerID: "noop-live"}
	tenantDrift := &registry.Tenant{State: registry.TenantStateActive, ID: "t-Drift1234", ContainerID: "drift-live"}
	tenantMissing := &registry.Tenant{State: registry.TenantStateActive, ID: "t-MISSING01", ContainerID: ""}
	reg := &fakeTenantRuntimeRolloutRegistry{
		tenant:  tenantNoop,
		tenants: []*registry.Tenant{tenantNoop, tenantDrift, tenantMissing},
	}
	docker := newFakeTenantRuntimeRolloutDocker()
	routingNoop := docker.DesiredRuntimeRouting(tenantNoop.ID)
	routingDrift := docker.DesiredRuntimeRouting(tenantDrift.ID)
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "noop-live",
		Name:      tenantRuntimeContainerName(tenantNoop.ID),
		ImageRef:  "pulse-runtime:stable",
		ImageID:   "sha256:stable",
		Running:   true,
		RouteHost: routingNoop.Host,
		PublicURL: routingNoop.PublicURL,
	})
	docker.addContainer(&cpDocker.RuntimeContainerInfo{
		ID:        "drift-live",
		Name:      tenantRuntimeContainerName(tenantDrift.ID),
		ImageRef:  "pulse-runtime:stable",
		ImageID:   "sha256:stable",
		Running:   true,
		RouteHost: "t-Drift1234.cloud.pulserelay.pro",
		PublicURL: "https://t-Drift1234.cloud.pulserelay.pro",
	})

	service := newTestTenantRuntimeRolloutService(t, reg, docker, &fakeTenantRuntimeRolloutSynchronizer{}, newFakeTenantRuntimeRolloutClock())
	plan, err := service.PlanContractReconcile(context.Background(), TenantRuntimeContractReconcilePlanOptions{All: true})
	if err != nil {
		t.Fatalf("PlanContractReconcile() error = %v", err)
	}
	if len(plan.Tenants) != 3 {
		t.Fatalf("plan tenant count = %d, want 3", len(plan.Tenants))
	}

	got := make(map[string]*TenantRuntimeContractReconcilePlanItem, len(plan.Tenants))
	for _, item := range plan.Tenants {
		got[item.TenantID] = item
	}
	if got[tenantNoop.ID].Action != tenantRuntimeContractActionNoop {
		t.Fatalf("noop tenant action = %q, want %q", got[tenantNoop.ID].Action, tenantRuntimeContractActionNoop)
	}
	if got[tenantDrift.ID].Action != tenantRuntimeContractActionRollout {
		t.Fatalf("drift tenant action = %q, want %q", got[tenantDrift.ID].Action, tenantRuntimeContractActionRollout)
	}
	if got[tenantDrift.ID].DesiredRouteHost != routingDrift.Host {
		t.Fatalf("drift tenant desired route host = %q, want %q", got[tenantDrift.ID].DesiredRouteHost, routingDrift.Host)
	}
	if got[tenantMissing.ID].Action != tenantRuntimeContractActionRollout {
		t.Fatalf("missing tenant action = %q, want %q", got[tenantMissing.ID].Action, tenantRuntimeContractActionRollout)
	}
	if got[tenantMissing.ID].ImageRef != "pulse-runtime:stable" {
		t.Fatalf("missing tenant image ref = %q, want pulse-runtime:stable", got[tenantMissing.ID].ImageRef)
	}
	if got[tenantMissing.ID].DesiredRouteHost == "" {
		t.Fatalf("missing tenant desired route host is empty")
	}
}

func TestTenantRuntimeContractReconcilePlan_ExplicitTenantIDsDedupesAndPreservesOrder(t *testing.T) {
	t.Parallel()

	tenantA := &registry.Tenant{State: registry.TenantStateActive, ID: "t-EXPLICIT1", ContainerID: "explicit-a"}
	tenantB := &registry.Tenant{State: registry.TenantStateActive, ID: "t-EXPLICIT2", ContainerID: "explicit-b"}
	reg := &fakeTenantRuntimeRolloutRegistry{
		tenant:  tenantA,
		tenants: []*registry.Tenant{tenantA, tenantB},
	}
	docker := newFakeTenantRuntimeRolloutDocker()
	for _, tenant := range []*registry.Tenant{tenantA, tenantB} {
		routing := docker.DesiredRuntimeRouting(tenant.ID)
		docker.addContainer(&cpDocker.RuntimeContainerInfo{
			ID:        tenant.ContainerID,
			Name:      tenantRuntimeContainerName(tenant.ID),
			ImageRef:  "pulse-runtime:stable",
			ImageID:   "sha256:stable",
			Running:   true,
			RouteHost: routing.Host,
			PublicURL: routing.PublicURL,
		})
	}
	service := newTestTenantRuntimeRolloutService(t, reg, docker, &fakeTenantRuntimeRolloutSynchronizer{}, newFakeTenantRuntimeRolloutClock())
	plan, err := service.PlanContractReconcile(context.Background(), TenantRuntimeContractReconcilePlanOptions{
		TenantIDs: []string{"t-EXPLICIT2", "t-EXPLICIT1", "t-EXPLICIT2", ""},
	})
	if err != nil {
		t.Fatalf("PlanContractReconcile() error = %v", err)
	}
	if len(plan.Tenants) != 2 {
		t.Fatalf("plan tenant count = %d, want 2", len(plan.Tenants))
	}
	if plan.Tenants[0].TenantID != "t-EXPLICIT2" || plan.Tenants[1].TenantID != "t-EXPLICIT1" {
		t.Fatalf("tenant order = [%s %s], want [t-EXPLICIT2 t-EXPLICIT1]", plan.Tenants[0].TenantID, plan.Tenants[1].TenantID)
	}
}

func TestTenantRuntimeImageRolloutPlan_AllActiveTenantsTargetsConfiguredImage(t *testing.T) {
	t.Parallel()

	tenantOldImage := &registry.Tenant{ID: "t-OLDIMAGE1", State: registry.TenantStateActive, ContainerID: "old-live"}
	tenantTargetImage := &registry.Tenant{ID: "t-TARGET01", State: registry.TenantStateActive, ContainerID: "target-live"}
	tenantMissing := &registry.Tenant{ID: "t-MISSING02", State: registry.TenantStateActive, ContainerID: ""}
	tenantSuspended := &registry.Tenant{ID: "t-SUSPEND1", State: registry.TenantStateSuspended, ContainerID: "suspended-live"}
	reg := &fakeTenantRuntimeRolloutRegistry{
		tenants: []*registry.Tenant{tenantOldImage, tenantTargetImage, tenantMissing, tenantSuspended},
	}
	docker := newFakeTenantRuntimeRolloutDocker()
	targetImage := "pulse-runtime:next"
	for _, tc := range []struct {
		tenant *registry.Tenant
		image  string
	}{
		{tenantOldImage, "pulse-runtime:stable"},
		{tenantTargetImage, targetImage},
		{tenantSuspended, "pulse-runtime:stable"},
	} {
		routing := docker.DesiredRuntimeRouting(tc.tenant.ID)
		docker.addContainer(&cpDocker.RuntimeContainerInfo{
			ID:        tc.tenant.ContainerID,
			Name:      tenantRuntimeContainerName(tc.tenant.ID),
			ImageRef:  tc.image,
			ImageID:   "sha256:test",
			Running:   true,
			RouteHost: routing.Host,
			PublicURL: routing.PublicURL,
		})
	}

	service := newTestTenantRuntimeRolloutService(t, reg, docker, &fakeTenantRuntimeRolloutSynchronizer{}, newFakeTenantRuntimeRolloutClock())
	plan, err := service.PlanImageRollout(context.Background(), TenantRuntimeImageRolloutPlanOptions{
		All:   true,
		Image: targetImage,
	})
	if err != nil {
		t.Fatalf("PlanImageRollout() error = %v", err)
	}
	if len(plan.Tenants) != 3 {
		t.Fatalf("plan tenant count = %d, want 3 active tenants", len(plan.Tenants))
	}
	got := make(map[string]*TenantRuntimeImageRolloutPlanItem, len(plan.Tenants))
	for _, item := range plan.Tenants {
		got[item.TenantID] = item
	}
	if got[tenantOldImage.ID].Action != tenantRuntimeContractActionRollout {
		t.Fatalf("old image action = %q, want rollout", got[tenantOldImage.ID].Action)
	}
	if got[tenantOldImage.ID].LiveImageRef != "pulse-runtime:stable" || got[tenantOldImage.ID].TargetImageRef != targetImage {
		t.Fatalf("old image refs = live %q target %q", got[tenantOldImage.ID].LiveImageRef, got[tenantOldImage.ID].TargetImageRef)
	}
	if got[tenantTargetImage.ID].Action != tenantRuntimeContractActionNoop {
		t.Fatalf("target image action = %q, want noop", got[tenantTargetImage.ID].Action)
	}
	if got[tenantMissing.ID].Action != tenantRuntimeContractActionRollout {
		t.Fatalf("missing tenant action = %q, want rollout", got[tenantMissing.ID].Action)
	}
	if _, ok := got[tenantSuspended.ID]; ok {
		t.Fatalf("suspended tenant should not be selected by --all image rollout plan")
	}
}

func newTestTenantRuntimeRolloutService(
	t *testing.T,
	reg tenantRuntimeRolloutRegistry,
	docker tenantRuntimeRolloutDocker,
	sync tenantRuntimeRolloutSynchronizer,
	clock *fakeTenantRuntimeRolloutClock,
) *tenantRuntimeRolloutService {
	return &tenantRuntimeRolloutService{
		registry:      reg,
		docker:        docker,
		tenantsDir:    filepath.Join(t.TempDir(), "tenants"),
		defaultImage:  "pulse-runtime:stable",
		synchronizer:  sync,
		now:           clock.Now,
		sleep:         clock.Sleep,
		healthTimeout: 5 * time.Second,
		healthPoll:    1 * time.Second,
	}
}

type fakeTenantRuntimeRolloutRegistry struct {
	tenant        *registry.Tenant
	tenants       []*registry.Tenant
	updatedTenant registry.Tenant
	updateCount   int
}

func (f *fakeTenantRuntimeRolloutRegistry) Get(tenantID string) (*registry.Tenant, error) {
	if f.tenant != nil && f.tenant.ID == tenantID {
		copy := *f.tenant
		return &copy, nil
	}
	for _, tenant := range f.tenants {
		if tenant == nil || tenant.ID != tenantID {
			continue
		}
		copy := *tenant
		return &copy, nil
	}
	return nil, nil
}

func (f *fakeTenantRuntimeRolloutRegistry) List() ([]*registry.Tenant, error) {
	if len(f.tenants) == 0 {
		if f.tenant == nil {
			return nil, nil
		}
		copy := *f.tenant
		return []*registry.Tenant{&copy}, nil
	}
	result := make([]*registry.Tenant, 0, len(f.tenants))
	for _, tenant := range f.tenants {
		if tenant == nil {
			continue
		}
		copy := *tenant
		result = append(result, &copy)
	}
	return result, nil
}

func (f *fakeTenantRuntimeRolloutRegistry) Update(t *registry.Tenant) error {
	if t == nil {
		return fmt.Errorf("tenant is nil")
	}
	f.updatedTenant = *t
	f.updateCount++
	f.tenant = &f.updatedTenant
	replaced := false
	for i, tenant := range f.tenants {
		if tenant == nil || tenant.ID != t.ID {
			continue
		}
		copy := *t
		f.tenants[i] = &copy
		replaced = true
		break
	}
	if !replaced && len(f.tenants) > 0 {
		copy := *t
		f.tenants = append(f.tenants, &copy)
	}
	return nil
}

type fakeTenantRuntimeRolloutSynchronizer struct {
	snapshots [][2]string
	restores  [][2]string
}

func (f *fakeTenantRuntimeRolloutSynchronizer) Snapshot(_ context.Context, srcDir, snapshotDir string) error {
	f.snapshots = append(f.snapshots, [2]string{srcDir, snapshotDir})
	return nil
}

func (f *fakeTenantRuntimeRolloutSynchronizer) Restore(_ context.Context, snapshotDir, dstDir string) error {
	f.restores = append(f.restores, [2]string{snapshotDir, dstDir})
	return nil
}

type fakeTenantRuntimeRolloutDocker struct {
	baseDomain  string
	byID        map[string]*cpDocker.RuntimeContainerInfo
	byName      map[string]*cpDocker.RuntimeContainerInfo
	createQueue []fakeTenantRuntimeCreateResult
	createCalls []fakeTenantRuntimeCreateCall
	stopCalls   []string
	startCalls  []string
	removeCalls []string
	renameCalls []fakeTenantRuntimeRenameCall
	health      map[string][]bool
}

type fakeTenantRuntimeCreateResult struct {
	info *cpDocker.RuntimeContainerInfo
	err  error
}

type fakeTenantRuntimeCreateCall struct {
	tenantID      string
	tenantDataDir string
}

type fakeTenantRuntimeRenameCall struct {
	containerIDOrName string
	newName           string
}

func newFakeTenantRuntimeRolloutDocker() *fakeTenantRuntimeRolloutDocker {
	return &fakeTenantRuntimeRolloutDocker{
		baseDomain: "cloud.pulserelay.pro",
		byID:       make(map[string]*cpDocker.RuntimeContainerInfo),
		byName:     make(map[string]*cpDocker.RuntimeContainerInfo),
		health:     make(map[string][]bool),
	}
}

func (f *fakeTenantRuntimeRolloutDocker) addContainer(info *cpDocker.RuntimeContainerInfo) {
	copy := *info
	f.byID[copy.ID] = &copy
	f.byName[copy.Name] = &copy
}

func (f *fakeTenantRuntimeRolloutDocker) queueCreate(info *cpDocker.RuntimeContainerInfo, err error) {
	f.createQueue = append(f.createQueue, fakeTenantRuntimeCreateResult{info: info, err: err})
}

func (f *fakeTenantRuntimeRolloutDocker) CreateAndStart(_ context.Context, tenantID, tenantDataDir string) (string, error) {
	f.createCalls = append(f.createCalls, fakeTenantRuntimeCreateCall{tenantID: tenantID, tenantDataDir: tenantDataDir})
	if len(f.createQueue) == 0 {
		return "", fmt.Errorf("unexpected CreateAndStart call")
	}
	next := f.createQueue[0]
	f.createQueue = f.createQueue[1:]
	if next.info != nil {
		f.addContainer(next.info)
		return next.info.ID, next.err
	}
	return "", next.err
}

func (f *fakeTenantRuntimeRolloutDocker) DesiredRuntimeRouting(tenantID string) cpDocker.TenantRuntimeRoutingContract {
	return cpDocker.CanonicalTenantRuntimeRouting(tenantID, f.baseDomain)
}

func (f *fakeTenantRuntimeRolloutDocker) HealthCheck(_ context.Context, containerID string) (bool, error) {
	if sequence, ok := f.health[containerID]; ok {
		if len(sequence) == 0 {
			return false, nil
		}
		next := sequence[0]
		f.health[containerID] = sequence[1:]
		return next, nil
	}
	info, ok := f.byID[containerID]
	if !ok {
		return false, errdefs.ErrNotFound.WithMessage(fmt.Sprintf("missing container %s", containerID))
	}
	return info.Running, nil
}

func (f *fakeTenantRuntimeRolloutDocker) Inspect(_ context.Context, containerIDOrName string) (*cpDocker.RuntimeContainerInfo, error) {
	if info, ok := f.byID[containerIDOrName]; ok {
		copy := *info
		copy.Stopped = !copy.Running && !copy.Restarting && !copy.Paused
		return &copy, nil
	}
	if info, ok := f.byName[containerIDOrName]; ok {
		copy := *info
		copy.Stopped = !copy.Running && !copy.Restarting && !copy.Paused
		return &copy, nil
	}
	return nil, errdefs.ErrNotFound.WithMessage(fmt.Sprintf("missing container %s", containerIDOrName))
}

func (f *fakeTenantRuntimeRolloutDocker) Remove(_ context.Context, containerID string) error {
	f.removeCalls = append(f.removeCalls, containerID)
	info, ok := f.byID[containerID]
	if !ok {
		if infoByName, okByName := f.byName[containerID]; okByName {
			info = infoByName
			ok = true
		}
	}
	if !ok {
		return errdefs.ErrNotFound.WithMessage(fmt.Sprintf("missing container %s", containerID))
	}
	delete(f.byID, info.ID)
	delete(f.byName, info.Name)
	return nil
}

func (f *fakeTenantRuntimeRolloutDocker) Rename(_ context.Context, containerIDOrName, newName string) error {
	f.renameCalls = append(f.renameCalls, fakeTenantRuntimeRenameCall{containerIDOrName: containerIDOrName, newName: newName})
	info, err := f.Inspect(context.Background(), containerIDOrName)
	if err != nil {
		return err
	}
	stored := f.byID[info.ID]
	delete(f.byName, stored.Name)
	stored.Name = newName
	f.byName[newName] = stored
	return nil
}

func (f *fakeTenantRuntimeRolloutDocker) Start(_ context.Context, containerID string) error {
	f.startCalls = append(f.startCalls, containerID)
	info, err := f.Inspect(context.Background(), containerID)
	if err != nil {
		return err
	}
	f.byID[info.ID].Running = true
	return nil
}

func (f *fakeTenantRuntimeRolloutDocker) Stop(_ context.Context, containerID string) error {
	f.stopCalls = append(f.stopCalls, containerID)
	info, err := f.Inspect(context.Background(), containerID)
	if err != nil {
		return err
	}
	f.byID[info.ID].Running = false
	return nil
}

type fakeTenantRuntimeRolloutClock struct {
	now time.Time
}

func newFakeTenantRuntimeRolloutClock() *fakeTenantRuntimeRolloutClock {
	return &fakeTenantRuntimeRolloutClock{now: time.Unix(1_700_000_000, 0).UTC()}
}

func (c *fakeTenantRuntimeRolloutClock) Now() time.Time {
	return c.now
}

func (c *fakeTenantRuntimeRolloutClock) Sleep(duration time.Duration) {
	c.now = c.now.Add(duration)
}

func TestTenantRuntimeMatchesContractRequiresTheProviderClientMarker(t *testing.T) {
	t.Parallel()

	routing := cpDocker.TenantRuntimeRoutingContract{Host: "t-acme.msp.example.com", PublicURL: "https://t-acme.msp.example.com", ProviderHosted: true}
	live := &cpDocker.RuntimeContainerInfo{Name: "pulse-t-acme", ImageRef: "pulse:new", RouteHost: routing.Host, PublicURL: routing.PublicURL}
	if tenantRuntimeMatchesContract(live, "pulse-t-acme", "pulse:new", routing) {
		t.Fatal("a provider client without the marker must be recreated even on the right image")
	}
	live.ProviderHosted = true
	if !tenantRuntimeMatchesContract(live, "pulse-t-acme", "pulse:new", routing) {
		t.Fatal("a marked provider client on the right image matches")
	}
}

func TestTenantRuntimeMatchesContractRequiresTheCurrentNameAndReportBrand(t *testing.T) {
	t.Parallel()

	brand := cpDocker.TenantReportBrandConfig{DisplayName: "Northwind IT", LogoBase64: "bmV3", LogoFormat: "png"}
	routing := cpDocker.TenantRuntimeRoutingContract{Host: "t-acme.msp.example.com", TenantName: "Acme Dental", ReportBrand: brand}
	current := cpDocker.RuntimeContainerInfo{Name: "pulse-t-acme", ImageRef: "pulse:same", RouteHost: routing.Host, TenantName: "Acme Dental", ReportBrand: brand}
	matches := func(live cpDocker.RuntimeContainerInfo, desired cpDocker.TenantRuntimeRoutingContract) bool {
		return tenantRuntimeMatchesContract(&live, "pulse-t-acme", "pulse:same", desired)
	}
	if !matches(current, routing) {
		t.Fatal("a client with the current name and brand must be left running")
	}
	oldLogo := current
	oldLogo.ReportBrand.LogoBase64 = "b2xk"
	if matches(oldLogo, routing) {
		t.Fatal("a client with the old logo must be recreated on the same image")
	}
	removed := routing
	removed.ReportBrand = cpDocker.TenantReportBrandConfig{}
	if matches(current, removed) {
		t.Fatal("a client must be recreated when the provider removes the brand")
	}
	oldName := current
	oldName.TenantName = "Acme"
	if matches(oldName, routing) {
		t.Fatal("a renamed client must be recreated on the same image")
	}
	unknown := routing
	unknown.TenantName = ""
	if !matches(current, unknown) {
		t.Fatal("an unresolved name must not replace a running client")
	}
}

func (f *fakeTenantRuntimeRolloutRegistry) UpdateRuntimeState(t *registry.Tenant) error {
	current, err := f.Get(t.ID)
	if err != nil {
		return err
	}
	if current == nil {
		return fmt.Errorf("tenant missing")
	}
	current.ContainerID = t.ContainerID
	current.CurrentImageDigest = t.CurrentImageDigest
	current.DesiredImageDigest = t.DesiredImageDigest
	current.LastHealthCheck = t.LastHealthCheck
	current.HealthCheckOK = t.HealthCheckOK
	return f.Update(current)
}
