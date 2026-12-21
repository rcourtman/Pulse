package monitoring

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReloadableMonitorRetiredManagerRejectsLookups(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	cfg, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	rm, err := NewReloadableMonitor(cfg, config.NewMultiTenantPersistence(cfg.DataPath), nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rm.Start(ctx)
	t.Cleanup(rm.Stop)
	retired := rm.GetMultiTenantMonitor()
	require.NoError(t, rm.Reload())
	replacement := rm.GetMultiTenantMonitor()
	require.NotSame(t, retired, replacement)
	monitor, err := retired.GetMonitor("default")
	require.Error(t, err, "stale handler must not recreate the retired default runtime")
	require.Nil(t, monitor)
	monitor, exists := retired.PeekMonitor("default")
	require.False(t, exists)
	require.Nil(t, monitor)
	require.NoError(t, replacement.globalCtx.Err(), "replacement must have its own live lifetime")
	require.Same(t, cfg, rm.GetConfig(), "retirement must not replace the canonical credential owner")
}

func TestReloadableMonitor_Lifecycle_Coverage(t *testing.T) {
	// Create minimal config
	cfg := &config.Config{
		DataPath: t.TempDir(),
	}
	persistence := config.NewMultiTenantPersistence(cfg.DataPath)

	// Create ReloadableMonitor
	rm, err := NewReloadableMonitor(cfg, persistence, nil)
	require.NoError(t, err)
	require.NotNil(t, rm)

	// Test GetConfig
	assert.Equal(t, cfg, rm.GetConfig())

	// Test Start
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rm.Start(ctx)

	// Test GetMultiTenantMonitor
	mtm := rm.GetMultiTenantMonitor()
	require.NotNil(t, mtm)

	// Test GetMonitor (default legacy shim)
	// Should initialize default monitor on demand
	m := rm.GetMonitor()
	require.NotNil(t, m)

	// Test ReadSnapshot (default)
	state := rm.ReadSnapshot("default")
	require.NotNil(t, state)

	// Test ReadSnapshot (non-existent) - should not auto-provision an unprovisioned tenant
	stateMissing := rm.ReadSnapshot("missing-org")
	assert.Nil(t, stateMissing)

	// Test ReadSnapshot with invalid OrgID (should fail persistence check)
	// Assuming "../" or similar might be rejected by GetPersistence or underlying path logic
	// If GetMonitor is robust, checking error branch might require mocking persistence failure.
	// For now, attempting path traversal char.
	// If Pulse cleans it, it might pass. Checking code: persistence joins path.
	// Let's try an error injection if possible, or skip if too complex.
	// Actually, persistence.GetPersistence returns error if newPersistence fails? No, usually succeeds unless mkdir fails.
	// We'll skip complex mocking just for this line, accepting high coverage.

	// Start reload in background
	errChan := make(chan error)
	go func() {
		errChan <- rm.Reload()
	}()

	// Wait for the reload handshake to return the replacement result.
	select {
	case err := <-errChan:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Reload timed out")
	}

	// Verify internal state after reload (ctx should be new)
	assert.NotNil(t, rm.ctx)

	// Test Stop
	rm.Stop()
}

func TestReloadPreservesLiveAgentCredentialInventory(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	runtimeConfig, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	rm, err := NewReloadableMonitor(runtimeConfig, config.NewMultiTenantPersistence(runtimeConfig.DataPath), nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rm.Start(ctx)
	t.Cleanup(rm.Stop)

	// The server and authentication handlers retain runtimeConfig across reloads.
	// Token creation and revocation replace its slice after the monitor restarts.
	for generation := 0; generation < 2; generation++ {
		require.NoError(t, rm.Reload())
		monitor := rm.GetMonitor()
		require.NotNil(t, monitor)
		now := time.Now().UTC()
		config.Mu.Lock()
		runtimeConfig.APITokens = []config.APITokenRecord{{
			ID: "reload-agent-token", CreatedAt: now, LastUsedAt: &now,
			Scopes: []string{config.ScopeAgentExec},
		}}
		config.Mu.Unlock()
		monitor.state.UpsertHost(models.Host{
			ID: "reload-agent", Hostname: "reload-host", Status: "online",
			LastSeen: now, AgentVersion: "6.4.1", TokenID: "reload-agent-token",
			TokenLastUsedAt: &now, CommandsEnabled: true,
		})
		agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.4.1", now), "agent-reload-agent")
		require.False(t, diagnosticHasAnyReason(agent.Reasons,
			AgentFleetReasonCredentialMissing, AgentFleetReasonCredentialUnlisted, AgentFleetReasonExecScopeMissing),
			"live credential is absent from diagnostics after reload: %+v", agent.Reasons)
		require.Same(t, runtimeConfig, rm.GetConfig())
		require.Same(t, runtimeConfig, monitor.GetConfig())

		// Revocation must also reach diagnostics. Recent usage still produces the
		// existing contradiction warning, rather than hiding a missing credential.
		config.Mu.Lock()
		runtimeConfig.APITokens = nil
		config.Mu.Unlock()
		agent = requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.4.1", now), "agent-reload-agent")
		requireReasonCode(t, agent, AgentFleetReasonCredentialUnlisted)
	}
}

func TestReloadKeepsTokenChangesCommittedWhileItRuns(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	persistence := config.NewConfigPersistence(dataDir)
	revoked, err := config.NewAPITokenRecord("revoked-while-reloading-0123456789abcdef", "revoked", []string{config.ScopeSettingsWrite})
	require.NoError(t, err)
	require.NoError(t, persistence.SaveAPITokens([]config.APITokenRecord{*revoked}))

	runtimeConfig, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	require.Len(t, runtimeConfig.APITokens, 1)
	rm, err := NewReloadableMonitor(runtimeConfig, config.NewMultiTenantPersistence(runtimeConfig.DataPath), nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rm.Start(ctx)
	t.Cleanup(rm.Stop)

	retired := rm.GetMultiTenantMonitor()
	release := holdReloadTenantLifetime(retired)
	defer release()
	reloaded := make(chan error, 1)
	go func() { reloaded <- rm.Reload() }()
	// The reload reads its replacement configuration, then stops the previous
	// runtime and waits for it. Once the retired manager is cancelled that read
	// is behind it; revoke and create inside the wait, the way the token
	// handlers do.
	select {
	case <-retired.globalCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("reload did not stop the previous runtime")
	}
	created, err := config.NewAPITokenRecord("created-while-reloading-0123456789abcdef", "created", []string{config.ScopeMonitoringRead})
	require.NoError(t, err)
	config.Mu.Lock()
	removed := runtimeConfig.RemoveAPIToken(revoked.ID)
	runtimeConfig.APITokens = append(runtimeConfig.APITokens, *created)
	runtimeConfig.SortAPITokens()
	saveErr := persistence.SaveAPITokens(runtimeConfig.APITokens)
	config.Mu.Unlock()
	require.NotNil(t, removed)
	require.NoError(t, saveErr)
	release()
	require.NoError(t, <-reloaded)

	config.Mu.RLock()
	defer config.Mu.RUnlock()
	require.Same(t, runtimeConfig, rm.GetConfig())
	require.Len(t, runtimeConfig.APITokens, 1, "reload published the token inventory it read before the changes")
	require.Equal(t, created.ID, runtimeConfig.APITokens[0].ID, "reload restored a token revoked while it ran")
	require.Equal(t, created.Hash, runtimeConfig.APIToken, "legacy token field no longer follows the inventory")
}

func TestReloadableMonitorAggregateInstallSnapshotCountsIncludesProvisionedTenants(t *testing.T) {
	baseDir := t.TempDir()
	cfg := &config.Config{DataPath: baseDir}
	persistence := config.NewMultiTenantPersistence(baseDir)

	for _, orgID := range []string{"default", "org-a", "org-b"} {
		_, err := persistence.GetPersistence(orgID)
		require.NoError(t, err)
	}

	rm, err := NewReloadableMonitor(cfg, persistence, nil)
	require.NoError(t, err)

	mtm := rm.GetMultiTenantMonitor()
	require.NotNil(t, mtm)
	mtm.monitors["default"] = testTelemetryMonitor(
		[]models.Node{{ID: "node-default", Name: "node-default", Instance: "pve-default"}},
		[]models.VM{{ID: "vm-default", VMID: 101, Name: "vm-default", Instance: "pve-default"}},
		[]models.Container{{ID: "ct-default", VMID: 201, Name: "ct-default", Instance: "pve-default"}},
		[]models.PBSInstance{{Name: "pbs-default", Host: "pbs-default.local"}},
		[]models.PMGInstance{{Name: "pmg-default", Host: "pmg-default.local"}},
		[]models.DockerHost{{ID: "docker-default", Hostname: "docker-default"}},
		[]models.KubernetesCluster{{ID: "k8s-default", Name: "k8s-default"}},
		1,
	)
	mtm.monitors["org-a"] = testTelemetryMonitor(
		[]models.Node{{ID: "node-a", Name: "node-a", Instance: "pve-a"}},
		[]models.VM{
			{ID: "vm-a1", VMID: 102, Name: "vm-a1", Instance: "pve-a"},
			{ID: "vm-a2", VMID: 103, Name: "vm-a2", Instance: "pve-a"},
		},
		nil,
		[]models.PBSInstance{{Name: "pbs-a", Host: "pbs-a.local"}},
		nil,
		nil,
		nil,
		2,
	)
	mtm.monitors["org-b"] = testTelemetryMonitor(
		nil,
		nil,
		[]models.Container{{ID: "ct-b1", VMID: 202, Name: "ct-b1", Instance: "pve-b"}},
		nil,
		[]models.PMGInstance{{Name: "pmg-b", Host: "pmg-b.local"}},
		[]models.DockerHost{{ID: "docker-b", Hostname: "docker-b"}},
		[]models.KubernetesCluster{{ID: "k8s-b", Name: "k8s-b"}},
		3,
	)

	counts := rm.AggregateInstallSnapshotCounts()

	assert.Equal(t, 2, counts.PVENodes)
	assert.Equal(t, 2, counts.PBSInstances)
	assert.Equal(t, 2, counts.PMGInstances)
	assert.Equal(t, 3, counts.VMs)
	assert.Equal(t, 2, counts.Containers)
	assert.Equal(t, 2, counts.DockerHosts)
	assert.Equal(t, 2, counts.KubernetesClusters)
	assert.Equal(t, 6, counts.ActiveAlerts)
}

func TestAccumulateInstallSnapshotUnifiedResourceCountsUsesCoarseV6AdoptionSignals(t *testing.T) {
	counts := InstallSnapshotCounts{}
	accumulateInstallSnapshotUnifiedResourceCounts(&counts, []unifiedresources.Resource{
		{Type: unifiedresources.ResourceTypeAgent, TrueNAS: &unifiedresources.TrueNASData{}},
		{Type: unifiedresources.ResourceTypeVM, TrueNAS: &unifiedresources.TrueNASData{}},
		{Type: unifiedresources.ResourceTypeAppContainer, TrueNAS: &unifiedresources.TrueNASData{}},
		{Type: unifiedresources.ResourceTypeAgent, VMware: &unifiedresources.VMwareData{}},
		{Type: unifiedresources.ResourceTypeVM, VMware: &unifiedresources.VMwareData{}},
		{Type: unifiedresources.ResourceTypeStorage, VMware: &unifiedresources.VMwareData{}},
		{Type: unifiedresources.ResourceTypeCeph},
		{Type: unifiedresources.ResourceTypeNetworkShare},
		{Type: unifiedresources.ResourceTypeNetworkEndpoint, Availability: &unifiedresources.AvailabilityData{Enabled: true}},
		{Type: unifiedresources.ResourceTypeNetworkEndpoint, Availability: &unifiedresources.AvailabilityData{Enabled: false}},
	})

	assert.Equal(t, 1, counts.TrueNASSystems)
	assert.Equal(t, 1, counts.TrueNASVMs)
	assert.Equal(t, 1, counts.TrueNASApps)
	assert.Equal(t, 1, counts.VMwareHosts)
	assert.Equal(t, 1, counts.VMwareVMs)
	assert.Equal(t, 1, counts.VMwareDatastores)
	assert.Equal(t, 1, counts.CephClusters)
	assert.Equal(t, 1, counts.NetworkShares)
	assert.Equal(t, 1, counts.AvailabilityTargets)
}

func TestAccumulateAlertOutcomeCountsUsesOnlyContentFreeLifecycleTotals(t *testing.T) {
	now := time.Now().UTC()
	recentAck := now.Add(-time.Hour)
	oldAck := now.Add(-40 * 24 * time.Hour)
	counts := InstallSnapshotCounts{}
	accumulateAlertOutcomeCounts(&counts, []alerts.Alert{
		{
			Level:   alerts.AlertLevelCritical,
			AckTime: &recentAck,
			OperationalRecord: &operationaltrust.OperationalRecord{
				State: operationaltrust.OperationalResolved,
			},
		},
		{Level: alerts.AlertLevelWarning, AckTime: &oldAck},
	}, now.Add(-30*24*time.Hour))

	assert.Equal(t, 2, counts.AlertsFired30d)
	assert.Equal(t, 1, counts.AlertsAcknowledged30d)
	assert.Equal(t, 1, counts.AlertsResolved30d)
	assert.Equal(t, 1, counts.AlertQuality.FiredCritical30d)
	assert.Equal(t, 1, counts.AlertQuality.FiredWarning30d)
	assert.Equal(t, 1, counts.AlertQuality.ResolvedCritical30d)
}

func TestAccumulateAlertOutcomeCountsDeduplicatesOccurrenceSnapshots(t *testing.T) {
	now := time.Now().UTC()
	startedAt := now.Add(-2 * time.Hour)
	acknowledgedAt := now.Add(-time.Hour)
	open := alerts.Alert{
		ID:             "resource::cpu",
		CanonicalState: "resource::cpu",
		StartTime:      startedAt,
	}
	acknowledged := *open.Clone()
	acknowledged.AckTime = &acknowledgedAt
	resolved := *acknowledged.Clone()
	resolved.OperationalRecord = &operationaltrust.OperationalRecord{
		State: operationaltrust.OperationalResolved,
	}

	counts := InstallSnapshotCounts{}
	accumulateAlertOutcomeCounts(
		&counts,
		[]alerts.Alert{open, acknowledged, resolved},
		now.Add(-30*24*time.Hour),
	)

	assert.Equal(t, 1, counts.AlertsFired30d)
	assert.Equal(t, 1, counts.AlertsAcknowledged30d)
	assert.Equal(t, 1, counts.AlertsResolved30d)
}

func testTelemetryMonitor(
	nodes []models.Node,
	vms []models.VM,
	containers []models.Container,
	pbsInstances []models.PBSInstance,
	pmgInstances []models.PMGInstance,
	dockerHosts []models.DockerHost,
	k8sClusters []models.KubernetesCluster,
	activeAlerts int,
) *Monitor {
	state := models.NewState()
	state.UpdateNodes(nodes)
	state.UpdateVMs(vms)
	state.UpdateContainers(containers)
	state.UpdatePBSInstances(pbsInstances)
	state.UpdatePMGInstances(pmgInstances)
	for _, host := range dockerHosts {
		state.UpsertDockerHost(host)
	}
	for _, cluster := range k8sClusters {
		state.UpsertKubernetesCluster(cluster)
	}

	alerts := make([]models.Alert, 0, activeAlerts)
	for i := 0; i < activeAlerts; i++ {
		alerts = append(alerts, models.Alert{ID: time.Now().Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)})
	}
	state.UpdateActiveAlerts(alerts)

	m := &Monitor{state: state}
	m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())
	return m
}

// These fixtures exercise only the reload handshake; no monitor or storage is started.
func TestReloadCancellation(t *testing.T) {
	for _, phase := range []string{"before-request", "blocked-request", "awaiting-result"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rm := &ReloadableMonitor{parentCtx: ctx, reloadChan: make(chan chan error)}
			if phase == "before-request" {
				cancel()
			}
			result := make(chan error, 1)
			go func() { result <- rm.Reload() }()
			var reply chan error
			if phase == "awaiting-result" {
				select {
				case reply = <-rm.reloadChan:
				case <-time.After(time.Second):
					t.Fatal("request not submitted")
				}
			}
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				// Release the old implementation's blocked caller before failing.
				if reply == nil {
					reply = <-rm.reloadChan
				}
				reply <- nil
				<-result
				t.Fatal("Reload remained blocked after cancellation")
			}
			if reply != nil {
				// Completion after caller cancellation must not strand the watcher.
				select {
				case reply <- nil:
				default:
					t.Fatal("late completion would block watcher")
				}
			}
		})
	}
}

func TestReloadHandshakeResult(t *testing.T) {
	for _, expected := range []error{nil, errors.New("reload failed")} {
		rm := &ReloadableMonitor{parentCtx: context.Background(), reloadChan: make(chan chan error)}
		go func() { reply := <-rm.reloadChan; reply <- expected }()
		if err := rm.Reload(); err != expected {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
}

// A reload that has not begun reads everything saved so far, so the callers
// waiting behind a running reload share one successor instead of one each.
func TestReloadCallersWaitingBehindARunningReloadShareOne(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		cfg, err := config.LoadWithoutLoggingInit()
		require.NoError(t, err)
		rm, err := NewReloadableMonitor(cfg, nil, nil)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		rm.parentCtx = ctx
		defer rm.Stop()
		defer cancel()

		retired := rm.GetMultiTenantMonitor()
		release := holdReloadTenantLifetime(retired)
		defer release()

		const callers = 12
		results := make(chan error, callers+1)
		go func() { results <- rm.Reload() }()
		// Drive the watcher's request channel so the second reload cannot
		// start until all callers have joined the successor.
		firstReply := <-rm.reloadChan
		go func() { firstReply <- rm.doReload(ctx) }()
		<-retired.globalCtx.Done()
		for range callers {
			go func() { results <- rm.Reload() }()
		}
		release()
		secondReply := <-rm.reloadChan
		synctest.Wait()
		require.NoError(t, <-results)
		require.Empty(t, results, "the successor has not begun")
		secondReply <- rm.doReload(ctx)
		synctest.Wait()
		require.Len(t, results, callers, "all callers must share the same successor")
		for range callers {
			require.NoError(t, <-results)
		}
		require.Empty(t, rm.reloadChan, "no redundant reload should be queued")
	})
}

func TestReloadShutdownReleasesWaitingCallerBeforeRuntimeDrains(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	// A caller stuck acquiring a sync.RWMutex is not durably blocked to
	// synctest. Use a real deadline shorter than the held tenant's drain
	// timeout so a return to the old lock order fails rather than hangs.
	previous := tenantMonitorShutdownTimeout
	tenantMonitorShutdownTimeout = 30 * time.Second
	t.Cleanup(func() { tenantMonitorShutdownTimeout = previous })

	cfg, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	before := cfg.DeepCopy()
	t.Setenv("PULSE_PUBLIC_URL", "https://reload-shutdown.invalid")
	rm, err := NewReloadableMonitor(cfg, nil, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	rm.parentCtx = ctx
	defer rm.Stop()
	defer cancel()

	old := rm.GetMultiTenantMonitor()
	release := holdReloadTenantLifetime(old)
	defer release()

	first := make(chan error, 1)
	go func() { first <- rm.doReload(ctx) }()
	waitForSignal(t, old.globalCtx.Done(), 5*time.Second, "the first reload did not start draining")
	successor := make(chan error, 1)
	go func() { successor <- rm.Reload() }()

	cancel()
	select {
	case err := <-successor:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Error("the waiting caller did not return when the server shut down")
		release()
		require.ErrorIs(t, <-successor, context.Canceled)
		<-first
		return
	}
	require.Empty(t, first, "the admitted reload still owns the drain")
	release()
	err = <-first
	assert.True(t, old == rm.GetMultiTenantMonitor(), "drain must not publish a fresh manager during shutdown")
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, before.PublicURL, cfg.PublicURL, "shutdown must not publish the saved replacement configuration")
}

func TestReloadRechecksShutdownBeforePublishingConfiguration(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		cfg, err := config.LoadWithoutLoggingInit()
		require.NoError(t, err)
		before := cfg.DeepCopy()
		t.Setenv("PULSE_PUBLIC_URL", "https://reload-shutdown.invalid")
		rm, err := NewReloadableMonitor(cfg, nil, nil)
		require.NoError(t, err)
		defer rm.Stop()
		old := rm.GetMultiTenantMonitor()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ready, resume := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		SetBeforeReloadTokenReadHookForTest(func() {
			close(ready)
			<-resume
		})
		defer SetBeforeReloadTokenReadHookForTest(nil)
		defer release()

		result := make(chan error, 1)
		go func() { result <- rm.doReload(ctx) }()
		<-ready
		require.ErrorIs(t, old.globalCtx.Err(), context.Canceled, "the previous runtime has already drained")
		cancel()
		release()
		err = <-result
		assert.True(t, old == rm.GetMultiTenantMonitor(), "shutdown must not publish a fresh manager")
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, before.PublicURL, cfg.PublicURL, "shutdown must not publish the saved replacement configuration")
	})
}

func TestReloadAbandonsDequeuedRequestCanceledBeforeAdmission(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	cfg, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	rm, err := NewReloadableMonitor(cfg, nil, nil)
	require.NoError(t, err)
	defer rm.Stop()
	ctx, cancel := context.WithCancel(t.Context())
	rm.parentCtx = ctx
	old := rm.GetMultiTenantMonitor()

	result := make(chan error, 1)
	go func() { result <- rm.Reload() }()
	reply := <-rm.reloadChan // simulate the watcher dequeuing but not yet admitting the reload
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	err = rm.doReload(ctx)
	reply <- err // the watcher can return the result even when the caller has gone
	require.ErrorIs(t, err, context.Canceled)
	require.Same(t, old, rm.GetMultiTenantMonitor())
	require.NoError(t, old.globalCtx.Err(), "shutdown must not retire a runtime via a canceled reload")
}

func TestReloadBeforeStart(t *testing.T) {
	rm := &ReloadableMonitor{reloadChan: make(chan chan error, 1)}
	if err := rm.Reload(); err == nil {
		t.Fatal("Reload before Start must return an error")
	}
	if len(rm.reloadChan) != 0 {
		t.Fatal("unstarted reload was queued")
	}
}

// Medium #6 regression: concurrent discovery settings toggles racing with
// startModeRuntime must leave m.discoveryService matching the final config
// without leaking an active discovery service or racing under -race.
func TestStartModeRuntimeSerializedWithDiscoveryToggle(t *testing.T) {
	cfg := &config.Config{
		DiscoveryEnabled: false,
		DiscoverySubnet:  "auto",
	}
	m := &Monitor{
		config: cfg,
		orgID:  "default",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		m.StopDiscoveryService()
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			m.startModeRuntime(ctx, nil, false)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			enabled := i%2 == 0
			config.Mu.Lock()
			cfg.DiscoveryEnabled = enabled
			config.Mu.Unlock()
			if enabled {
				m.StartDiscoveryService(ctx, nil, "auto")
			} else {
				m.StopDiscoveryService()
			}
		}
	}()
	wg.Wait()

	// Final deterministic state: disable discovery and verify service stops cleanly.
	config.Mu.Lock()
	cfg.DiscoveryEnabled = false
	config.Mu.Unlock()
	m.StopDiscoveryService()
	m.startModeRuntime(ctx, nil, false)
	m.mu.RLock()
	svc := m.discoveryService
	m.mu.RUnlock()
	if svc != nil {
		t.Fatal("expected nil discoveryService when DiscoveryEnabled is false")
	}
}
