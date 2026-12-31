package alerts

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestRemovedGuestAndHostFilesystemsForgetPendingDiskRuns(t *testing.T) {
	t.Parallel()

	t.Run("unmounted_guest_filesystem_drops_pending_reducer_and_intent_runs", func(t *testing.T) {
		t.Parallel()

		m := newTestManager(t)
		var clock atomic.Int64
		t0 := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
		clock.Store(t0.UnixNano())
		m.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
		m.intentClock = func() time.Duration { return time.Duration(clock.Load() - t0.UnixNano()) }

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
		m.UpdateConfig(cfg)

		doc := NewAlertIntentPolicyDocument()
		doc.Defaults[MetricAlertIntentSignal("disk")] = AlertIntentRule{
			GraceSeconds: intPointer(60),
		}
		if err := m.LoadIntentPolicies(doc); err != nil {
			t.Fatalf("LoadIntentPolicies() error = %v", err)
		}

		guestID := "pve1:node1:101"
		vm := models.VM{
			ID:     guestID,
			VMID:   101,
			Name:   "app-vm",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Mountpoint: "/data", Total: 100, Used: 92, Free: 8, Usage: 92},
				{Mountpoint: "/var", Total: 100, Used: 92, Free: 8, Usage: 92},
			},
		}

		// Poll 1: both filesystems breach and enter pending sustained-for + intent grace.
		m.CheckGuest(vm, "pve1")

		_, _, dataKey := guestDiskIdentity(vm.Disks[0], 0)
		_, _, varKey := guestDiskIdentity(vm.Disks[1], 1)
		dataRes := fmt.Sprintf("%s-disk-%s", guestID, dataKey)
		varRes := fmt.Sprintf("%s-disk-%s", guestID, varKey)
		dataSpec := canonicalMetricSpecID(dataRes, "disk")
		dataState := canonicalMetricStateID(dataRes, "disk")
		varSpec := canonicalMetricSpecID(varRes, "disk")
		varState := canonicalMetricStateID(varRes, "disk")

		if !hasReducerIncident(m, dataRes, dataSpec) {
			t.Fatal("expected /data disk run to be pending after first high-usage poll")
		}
		if !hasReducerIncident(m, varRes, varSpec) {
			t.Fatal("expected /var disk run to be pending after first high-usage poll")
		}
		m.mu.RLock()
		_, dataIntentBefore := m.intentPending[dataState]
		m.mu.RUnlock()
		if !dataIntentBefore {
			t.Fatal("expected /data disk intent to be pending after first high-usage poll")
		}

		// Poll 2 at +20s: /data is unmounted while /var stays mounted and high.
		clock.Store(t0.Add(20 * time.Second).UnixNano())
		unmounted := vm
		unmounted.Disks = []models.Disk{vm.Disks[1]}
		m.CheckGuest(unmounted, "pve1")

		if hasReducerIncident(m, dataRes, dataSpec) {
			t.Fatal("expected unmounted guest filesystem /data pending reducer run to be forgotten")
		}
		m.mu.RLock()
		_, dataIntentPending := m.intentPending[dataState]
		m.mu.RUnlock()
		if dataIntentPending {
			t.Fatal("expected unmounted guest filesystem /data pending intent to be forgotten")
		}
		if !hasReducerIncident(m, varRes, varSpec) {
			t.Fatal("expected still-mounted /var pending reducer run to survive")
		}

		// Poll 3 at +70s: /data returns at 92%. /var has been continuously high for 70s and fires,
		// while /data must start a fresh sustained-for/grace window instead of firing immediately.
		clock.Store(t0.Add(70 * time.Second).UnixNano())
		m.CheckGuest(vm, "pve1")

		if !m.alertOpen(varState) {
			t.Fatal("expected continuously mounted /var alert to fire after 70s")
		}
		if m.alertOpen(dataState) {
			t.Fatal("expected remounted /data alert to start a fresh pending window, not fire immediately")
		}
	})

	t.Run("unmounted_host_filesystem_drops_pending_reducer_and_intent_runs", func(t *testing.T) {
		t.Parallel()

		m := newTestManager(t)
		var clock atomic.Int64
		t0 := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
		clock.Store(t0.UnixNano())
		m.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
		m.intentClock = func() time.Duration { return time.Duration(clock.Load() - t0.UnixNano()) }

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.AgentDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
		m.UpdateConfig(cfg)

		doc := NewAlertIntentPolicyDocument()
		doc.Defaults[MetricAlertIntentSignal("disk")] = AlertIntentRule{
			GraceSeconds: intPointer(60),
		}
		if err := m.LoadIntentPolicies(doc); err != nil {
			t.Fatalf("LoadIntentPolicies() error = %v", err)
		}

		host := models.Host{
			ID:       "host-fs-pend",
			Hostname: "nas-box",
			Status:   "online",
			Disks: []models.Disk{
				{Device: "/dev/sdb1", Mountpoint: "/mnt/a", Total: 100, Used: 92, Free: 8, Usage: 92},
				{Device: "/dev/sdc1", Mountpoint: "/mnt/b", Total: 100, Used: 92, Free: 8, Usage: 92},
			},
		}

		// Poll 1: both filesystems enter pending sustained-for + intent grace.
		m.CheckHost(host)

		aRes := fmt.Sprintf("%s/disk:%s", hostResourceID(host.ID), sanitizeHostComponent("/mnt/a"))
		bRes := fmt.Sprintf("%s/disk:%s", hostResourceID(host.ID), sanitizeHostComponent("/mnt/b"))
		aSpec := canonicalMetricSpecID(aRes, "disk")
		aState := canonicalMetricStateID(aRes, "disk")
		bSpec := canonicalMetricSpecID(bRes, "disk")
		bState := canonicalMetricStateID(bRes, "disk")

		if !hasReducerIncident(m, aRes, aSpec) {
			t.Fatal("expected /mnt/a pending reducer run after first poll")
		}
		if !hasReducerIncident(m, bRes, bSpec) {
			t.Fatal("expected /mnt/b pending reducer run after first poll")
		}
		m.mu.RLock()
		_, aIntentBefore := m.intentPending[aState]
		m.mu.RUnlock()
		if !aIntentBefore {
			t.Fatal("expected /mnt/a pending intent after first poll")
		}

		// Poll 2 at +20s: /mnt/a is unmounted while /mnt/b remains.
		clock.Store(t0.Add(20 * time.Second).UnixNano())
		unmounted := host
		unmounted.Disks = []models.Disk{host.Disks[1]}
		m.CheckHost(unmounted)

		if hasReducerIncident(m, aRes, aSpec) {
			t.Fatal("expected unmounted host filesystem /mnt/a pending reducer run to be forgotten")
		}
		m.mu.RLock()
		_, aIntentPending := m.intentPending[aState]
		m.mu.RUnlock()
		if aIntentPending {
			t.Fatal("expected unmounted host filesystem /mnt/a pending intent to be forgotten")
		}
		if !hasReducerIncident(m, bRes, bSpec) {
			t.Fatal("expected mounted host filesystem /mnt/b pending reducer run to survive")
		}

		// Poll 3 at +70s: /mnt/a is remounted at 92%. /mnt/b fires; /mnt/a must not fire immediately.
		clock.Store(t0.Add(70 * time.Second).UnixNano())
		m.CheckHost(host)

		if !m.alertOpen(bState) {
			t.Fatal("expected continuously mounted /mnt/b alert to fire after 70s")
		}
		if m.alertOpen(aState) {
			t.Fatal("expected remounted /mnt/a alert to start a fresh pending window, not fire immediately")
		}
	})
}

func TestClearStorageAliasAlertsForgetsPendingUsageAndConnectivityRuns(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	aliasID := "pve1:node1:shared-nfs"
	usageSpec := canonicalMetricSpecID(aliasID, "usage")
	usageState := canonicalMetricStateID(aliasID, "usage")
	connSpec := canonicalConnectivitySpecID(aliasID)
	connState := canonicalConnectivityStateID(aliasID)

	seedPendingDiscreteRun(m, aliasID, "storage", usageSpec, now)
	seedPendingDiscreteRun(m, aliasID, "storage", connSpec, now)
	m.mu.Lock()
	m.intentPending[usageState] = IntentPendingState{
		TrackingKey:    usageState,
		ResourceID:     aliasID,
		ResourceType:   "storage",
		Signal:         MetricAlertIntentSignal("usage"),
		FirstMatchedAt: now,
	}
	m.intentPending[connState] = IntentPendingState{
		TrackingKey:    connState,
		ResourceID:     aliasID,
		ResourceType:   "storage",
		Signal:         string(AlertIntentSignalOffline),
		FirstMatchedAt: now,
	}
	m.mu.Unlock()

	storage := models.Storage{
		ID:       "pve1:cluster:shared-nfs",
		AliasIDs: []string{aliasID},
		Name:     "shared-nfs",
		Node:     "cluster",
		Instance: "pve1",
		Status:   "available",
		Active:   true,
		Enabled:  true,
		Shared:   true,
		Total:    1000,
		Used:     200,
		Free:     800,
		Usage:    20,
	}
	m.CheckStorage(storage)

	if hasReducerIncident(m, aliasID, usageSpec) {
		t.Fatal("expected pending usage reducer run on storage alias ID to be forgotten")
	}
	if hasReducerIncident(m, aliasID, connSpec) {
		t.Fatal("expected pending connectivity reducer run on storage alias ID to be forgotten")
	}
	m.mu.RLock()
	_, usageIntent := m.intentPending[usageState]
	_, connIntent := m.intentPending[connState]
	m.mu.RUnlock()
	if usageIntent || connIntent {
		t.Fatalf("expected pending intent entries on storage alias ID to be forgotten (usage=%v, conn=%v)", usageIntent, connIntent)
	}
}

func TestUnifiedIncidentRecoveryCountClearsOnManualClearAndConfigDisable(t *testing.T) {
	t.Parallel()

	makeResource := func(withIncident bool, at time.Time) unifiedresources.Resource {
		res := unifiedresources.Resource{
			ID:      "truenas:nas-rec:pool:tank",
			Type:    unifiedresources.ResourceTypeStorage,
			Name:    "tank",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Storage: &unifiedresources.StorageMeta{Platform: "truenas", Topology: "pool"},
		}
		if withIncident {
			res.Incidents = []unifiedresources.ResourceIncident{{
				Provider:                      "truenas",
				NativeID:                      "pool-degraded",
				Code:                          "truenas_pool_degraded",
				Severity:                      storagehealth.RiskCritical,
				Summary:                       "Pool tank is DEGRADED",
				StartedAt:                     at,
				RecoveryConfirmationsRequired: 2,
			}}
		}
		return res
	}

	cases := []struct {
		name  string
		clear func(*testing.T, *Manager, string)
	}{
		{
			name: "manual_ClearAlert_resets_recovery_counter",
			clear: func(t *testing.T, m *Manager, _ string) {
				t.Helper()
				active := m.GetActiveAlerts()
				if len(active) != 1 {
					t.Fatalf("expected 1 active alert before ClearAlert, got %d", len(active))
				}
				if !m.ClearAlert(active[0].ID) {
					t.Fatalf("ClearAlert(%q) returned false", active[0].ID)
				}
			},
		},
		{
			name: "UpdateConfig_disable_and_reenable_resets_recovery_counter",
			clear: func(t *testing.T, m *Manager, alertID string) {
				t.Helper()
				// Proxmox DisableAllStorage must NOT resolve a TrueNAS pool incident on UpdateConfig.
				cfg := m.GetConfig()
				cfg.DisableAllStorage = true
				m.UpdateConfig(cfg)
				assertAlertPresent(t, m, alertID)

				// DisableAllTrueNAS MUST resolve the TrueNAS pool incident immediately on UpdateConfig.
				cfg.DisableAllStorage = false
				cfg.DisableAllTrueNAS = true
				m.UpdateConfig(cfg)
				assertAlertMissing(t, m, alertID)

				cfg.DisableAllTrueNAS = false
				m.UpdateConfig(cfg)
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := newTestManager(t)
			cfg := unifiedEvalBaseConfig()
			configureUnifiedEvalManager(t, m, cfg)

			now := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
			failing := makeResource(true, now)
			healthy := makeResource(false, now)
			alertID := unifiedIncidentAlertID(failing, failing.Incidents[0])

			// Poll 1: activates the incident.
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{failing})
			assertAlertPresent(t, m, alertID)

			// Poll 2 (healthy): advances recovery count to 1 of 2; alert remains active.
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
			assertAlertPresent(t, m, alertID)

			// Clear alert via manual clear or config disable/re-enable.
			tc.clear(t, m, alertID)
			assertAlertMissing(t, m, alertID)

			m.mu.RLock()
			leftoverRecoveries := len(m.unifiedIncidentRecoveries)
			m.mu.RUnlock()
			if leftoverRecoveries != 0 {
				t.Fatalf("expected unifiedIncidentRecoveries to be empty after alert removal, got %d", leftoverRecoveries)
			}

			// Poll 3: incident re-occurs and activates again.
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{failing})
			assertAlertPresent(t, m, alertID)

			// Poll 4 (single healthy poll): must still stay active because 2 consecutive
			// healthy polls are required, not 1 leftover + 1 new.
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
			assertAlertPresent(t, m, alertID)

			// Poll 5 (second consecutive healthy poll): now resolves cleanly.
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
			assertAlertMissing(t, m, alertID)
		})
	}
}

func TestDropDisabledPendingRunsHandlesUnifiedIncidentConfirmationsAndAvailabilityIntent(t *testing.T) {
	t.Parallel()

	t.Run("unified_incident_pending_confirmations_dropped_on_platform_and_resource_disable", func(t *testing.T) {
		t.Parallel()

		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		configureUnifiedEvalManager(t, m, cfg)

		now := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
		cephRes := unifiedresources.Resource{
			ID:   "ceph:cluster-1",
			Type: unifiedresources.ResourceTypeCeph,
			Name: "cluster-1",
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:              "ceph",
				NativeID:              "fsid-1",
				Code:                  "ceph_cluster_health",
				Severity:              storagehealth.RiskWarning,
				Summary:               "Ceph HEALTH_WARN",
				StartedAt:             now,
				ConfirmationsRequired: 2,
			}},
		}
		truenasApp := unifiedresources.Resource{
			ID:      "truenas:nas-1:app:plex",
			Type:    unifiedresources.ResourceTypeAppContainer,
			Name:    "plex",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:              "truenas",
				NativeID:              "app:plex",
				Code:                  "truenas_app_crashed",
				Severity:              storagehealth.RiskCritical,
				Summary:               "TrueNAS app plex is crashed",
				StartedAt:             now,
				ConfirmationsRequired: 2,
			}},
		}
		truenasDataset := unifiedresources.Resource{
			ID:      "truenas:nas-1:dataset:tank/media",
			Type:    unifiedresources.ResourceTypeStorage,
			Name:    "tank/media",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Storage: &unifiedresources.StorageMeta{Platform: "truenas", Topology: "dataset"},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:              "truenas",
				NativeID:              "dataset:tank/media",
				Code:                  "zfs_dataset_unmounted",
				Severity:              storagehealth.RiskWarning,
				Summary:               "ZFS dataset tank/media is not mounted",
				StartedAt:             now,
				ConfirmationsRequired: 2,
			}},
		}

		resources := []unifiedresources.Resource{cephRes, truenasApp, truenasDataset}
		cephID := unifiedIncidentAlertID(cephRes, cephRes.Incidents[0])
		appID := unifiedIncidentAlertID(truenasApp, truenasApp.Incidents[0])
		dsID := unifiedIncidentAlertID(truenasDataset, truenasDataset.Incidents[0])

		// Poll 1: all three enter pending confirmation (1 of 2), none active yet.
		m.SyncUnifiedResourceIncidents(resources)
		assertAlertMissing(t, m, cephID)
		assertAlertMissing(t, m, appID)
		assertAlertMissing(t, m, dsID)

		// Disable Storage alerts globally and disable the TrueNAS dataset by override,
		// then re-enable both BEFORE Poll 2.
		cfg = m.GetConfig()
		cfg.DisableAllStorage = true
		cfg.Overrides[truenasDataset.ID] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)

		cfg = m.GetConfig()
		cfg.DisableAllStorage = false
		delete(cfg.Overrides, truenasDataset.ID)
		m.UpdateConfig(cfg)

		// Poll 2: unaffected TrueNAS app confirms (2 of 2) and fires, while Ceph and
		// TrueNAS dataset had their pre-disable pending counts dropped and stay at 1 of 2.
		m.SyncUnifiedResourceIncidents(resources)
		assertAlertPresent(t, m, appID)
		assertAlertMissing(t, m, cephID)
		assertAlertMissing(t, m, dsID)

		// DisableAllTrueNAS + re-enable before Poll 3 drops the dataset's fresh count too.
		cfg = m.GetConfig()
		cfg.DisableAllTrueNAS = true
		m.UpdateConfig(cfg)
		cfg.DisableAllTrueNAS = false
		m.UpdateConfig(cfg)

		// Poll 3: Ceph now hits 2 of 2 and fires, while the dataset is back at 1 of 2.
		m.SyncUnifiedResourceIncidents(resources)
		assertAlertPresent(t, m, cephID)
		assertAlertMissing(t, m, dsID)
	})

	t.Run("availability_intent_dropped_on_resource_disable_but_preserved_on_family_disable", func(t *testing.T) {
		t.Parallel()

		m := newTestManager(t)
		var clock atomic.Int64
		t0 := time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC)
		clock.Store(t0.UnixNano())
		m.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
		m.intentClock = func() time.Duration { return time.Duration(clock.Load() - t0.UnixNano()) }

		cfg := unifiedEvalBaseConfig()
		configureUnifiedEvalManager(t, m, cfg)

		doc := NewAlertIntentPolicyDocument()
		doc.Defaults[string(AlertIntentSignalAvailability)] = AlertIntentRule{
			GraceSeconds: intPointer(60),
		}
		if err := m.LoadIntentPolicies(doc); err != nil {
			t.Fatalf("LoadIntentPolicies() error = %v", err)
		}

		standalone := unifiedresources.Resource{
			ID:      "network-endpoint:https-api",
			Type:    unifiedresources.ResourceTypeNetworkEndpoint,
			Name:    "Public API",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceAvailability},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:  string(unifiedresources.SourceAvailability),
				NativeID:  "check-api",
				Code:      "availability_unreachable",
				Severity:  storagehealth.RiskCritical,
				Summary:   "Public API is unreachable",
				StartedAt: t0,
			}},
		}
		agent := unifiedresources.Resource{
			ID:   hostResourceID("agent-avail-1"),
			Type: unifiedresources.ResourceTypeAgent,
			Name: "edge-box",
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:  string(unifiedresources.SourceAvailability),
				NativeID:  "check-edge",
				Code:      "availability_unreachable",
				Severity:  storagehealth.RiskCritical,
				Summary:   "edge-box endpoint is unreachable",
				StartedAt: t0,
			}},
		}
		standaloneID := unifiedIncidentAlertID(standalone, standalone.Incidents[0])
		agentID := unifiedIncidentAlertID(agent, agent.Incidents[0])

		hasAvailabilityIntent := func(resourceID string) bool {
			m.mu.RLock()
			defer m.mu.RUnlock()
			for _, pending := range m.intentPending {
				if pending.Signal == string(AlertIntentSignalAvailability) && pending.ResourceID == resourceID {
					return true
				}
			}
			return false
		}

		// Poll 1: both enter pending availability intent grace.
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{standalone, agent})
		assertAlertMissing(t, m, standaloneID)
		assertAlertMissing(t, m, agentID)

		if !hasAvailabilityIntent(standalone.ID) || !hasAvailabilityIntent(agent.ID) {
			t.Fatalf("expected both availability checks in intentPending (standalone=%v, agent=%v)",
				hasAvailabilityIntent(standalone.ID), hasAvailabilityIntent(agent.ID))
		}

		// Family-wide DisableAllAgents must NOT drop availability intent.
		cfg = m.GetConfig()
		cfg.DisableAllAgents = true
		m.UpdateConfig(cfg)

		if !hasAvailabilityIntent(standalone.ID) || !hasAvailabilityIntent(agent.ID) {
			t.Fatalf("expected family switch DisableAllAgents to preserve availability intent (standalone=%v, agent=%v)",
				hasAvailabilityIntent(standalone.ID), hasAvailabilityIntent(agent.ID))
		}

		// Per-resource override Disabled MUST drop pending availability intent immediately.
		cfg = m.GetConfig()
		cfg.Overrides[standalone.ID] = ThresholdConfig{Disabled: true}
		cfg.Overrides[agent.ID] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)

		if hasAvailabilityIntent(standalone.ID) || hasAvailabilityIntent(agent.ID) {
			t.Fatalf("expected per-resource Disabled overrides to drop pending availability intent (standalone=%v, agent=%v)",
				hasAvailabilityIntent(standalone.ID), hasAvailabilityIntent(agent.ID))
		}

		// Re-enable both without grace and verify an active availability alert on an agent
		// also resolves on UpdateConfig when a bare-host override disables it.
		cfg = m.GetConfig()
		delete(cfg.Overrides, standalone.ID)
		delete(cfg.Overrides, agent.ID)
		m.UpdateConfig(cfg)
		if err := m.LoadIntentPolicies(NewAlertIntentPolicyDocument()); err != nil {
			t.Fatalf("LoadIntentPolicies(empty) error = %v", err)
		}

		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{agent})
		assertAlertPresent(t, m, agentID)

		// Bare-host override resolves the active agent availability alert via UpdateConfig.
		cfg = m.GetConfig()
		cfg.Overrides["agent-avail-1"] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, agentID)
	})
}
