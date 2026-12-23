package alerts

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Regression: checkNodeOffline previously read m.config via resolveResourceThresholds
// without holding m.mu.RLock(), racing against concurrent UpdateConfig map writes.
func TestCheckNodeOfflineConcurrentWithUpdateConfig(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	node := models.Node{
		ID:       "pve1-node1",
		Name:     "node1",
		Instance: "pve1",
		Status:   "offline",
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			m.checkNodeOffline(node)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			cfg := m.GetConfig()
			cfg.Overrides = map[string]ThresholdConfig{
				node.ID: {DisableConnectivity: i%2 == 0},
			}
			m.UpdateConfig(cfg)
		}
	}()
	wg.Wait()
}

// Regression: isStorageInventoryAlert previously fell through to switch alert.Type
// ("offline", "usage") even when Metadata["resourceType"] explicitly named a
// non-storage resource, causing SyncStorageAlertsForInstance to resolve PBS/PMG/node
// offline alerts sharing the same Instance name.
func TestSyncStorageAlertsForInstancePreservesNonStorageOfflineAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	m.mu.Lock()
	m.activeAlerts["pbs-offline-shared"] = &Alert{
		ID:         "pbs-offline-shared",
		Type:       "offline",
		ResourceID: "pbs-1",
		Instance:   "homelab",
		Metadata:   map[string]interface{}{"resourceType": "pbs"},
	}
	m.activeAlerts["pmg-offline-shared"] = &Alert{
		ID:         "pmg-offline-shared",
		Type:       "offline",
		ResourceID: "pmg-1",
		Instance:   "homelab",
		Metadata:   map[string]interface{}{"resourceType": "pmg"},
	}
	m.activeAlerts["storage-offline-gone"] = &Alert{
		ID:         "storage-offline-gone",
		Type:       "offline",
		ResourceID: "homelab-node1-gone",
		Instance:   "homelab",
		Metadata:   map[string]interface{}{"resourceType": "storage"},
	}
	m.mu.Unlock()

	m.SyncStorageAlertsForInstance("homelab", []models.Storage{
		{ID: "homelab-node1-local", Name: "local", Instance: "homelab"},
	})

	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, exists := m.activeAlerts["pbs-offline-shared"]; !exists {
		t.Fatal("expected PBS offline alert with shared instance name to be preserved")
	}
	if _, exists := m.activeAlerts["pmg-offline-shared"]; !exists {
		t.Fatal("expected PMG offline alert with shared instance name to be preserved")
	}
	if _, exists := m.activeAlerts["storage-offline-gone"]; exists {
		t.Fatal("expected removed storage offline alert to be cleared")
	}
}

// Regression: CheckStorageWithCapacityTrend previously left ZFS alerts stranded
// when DisableAllStorage or per-storage Disabled was set, and checkZFSPoolHealth
// never cleared zfs-device alerts for devices removed/replaced from pool.Devices.
func TestStorageZFSDisabledAndRemovedDeviceCleanup(t *testing.T) {
	t.Parallel()

	t.Run("removed ZFS device clears stale zfs-device alert while keeping active device", func(t *testing.T) {
		m := newTestManager(t)
		storage := models.Storage{
			ID:       "pve1-node1-rpool",
			Name:     "rpool",
			Node:     "node1",
			Instance: "pve1",
			Status:   "available",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "DEGRADED",
				Devices: []models.ZFSDevice{
					{Name: "sda", State: "FAULTED", ReadErrors: 4},
					{Name: "sdb", State: "DEGRADED", ReadErrors: 1},
				},
			},
		}
		m.CheckStorage(storage)

		sdaSpecRes := "pve1-node1-rpool/zfs-pool:rpool/device:sda"
		sdbSpecRes := "pve1-node1-rpool/zfs-pool:rpool/device:sdb"
		sdaAlert := buildCanonicalStateID(sdaSpecRes, sdaSpecRes+"-health")
		sdbAlert := buildCanonicalStateID(sdbSpecRes, sdbSpecRes+"-health")
		if !testHasActiveAlert(t, m, sdaAlert) || !testHasActiveAlert(t, m, sdbAlert) {
			t.Fatal("expected both sda and sdb zfs-device alerts to be active")
		}

		// Replace sda with a healthy sdc; sdb remains degraded.
		storage.ZFSPool.Devices = []models.ZFSDevice{
			{Name: "sdc", State: "ONLINE"},
			{Name: "sdb", State: "DEGRADED", ReadErrors: 1},
		}
		m.CheckStorage(storage)

		if testHasActiveAlert(t, m, sdaAlert) {
			t.Fatal("expected removed ZFS device sda alert to be cleared")
		}
		if !testHasActiveAlert(t, m, sdbAlert) {
			t.Fatal("expected still-present degraded ZFS device sdb alert to remain active")
		}
	})

	t.Run("DisableAllStorage and per-storage Disabled clear ZFS alerts on CheckStorage", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			disable func(*Manager, string)
		}{
			{
				name:    "DisableAllStorage",
				disable: func(m *Manager, _ string) { m.config.DisableAllStorage = true },
			},
			{
				name: "per-storage override Disabled",
				disable: func(m *Manager, id string) {
					if m.config.Overrides == nil {
						m.config.Overrides = map[string]ThresholdConfig{}
					}
					m.config.Overrides[id] = ThresholdConfig{Disabled: true}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := newTestManager(t)
				storage := models.Storage{
					ID:       "pve1-node1-rpool",
					Name:     "rpool",
					Node:     "node1",
					Instance: "pve1",
					Status:   "available",
					ZFSPool: &models.ZFSPool{
						Name:       "rpool",
						State:      "DEGRADED",
						ReadErrors: 3,
						Devices:    []models.ZFSDevice{{Name: "sda", State: "FAULTED", ReadErrors: 3}},
					},
				}
				m.CheckStorage(storage)
				poolSpecRes := "pve1-node1-rpool/zfs-pool:rpool"
				devSpecRes := poolSpecRes + "/device:sda"
				stateAlert := buildCanonicalStateID(poolSpecRes, poolSpecRes+"-state")
				errorsAlert := buildCanonicalStateID(poolSpecRes, poolSpecRes+"-errors")
				devAlert := buildCanonicalStateID(devSpecRes, devSpecRes+"-health")
				if !testHasActiveAlert(t, m, stateAlert) ||
					!testHasActiveAlert(t, m, errorsAlert) ||
					!testHasActiveAlert(t, m, devAlert) {
					t.Fatal("expected ZFS alerts to be active before disabling storage")
				}

				m.mu.Lock()
				tc.disable(m, storage.ID)
				m.mu.Unlock()
				m.CheckStorage(storage)

				if testHasActiveAlert(t, m, stateAlert) ||
					testHasActiveAlert(t, m, errorsAlert) ||
					testHasActiveAlert(t, m, devAlert) {
					t.Fatal("expected CheckStorage to clear ZFS alerts when storage alerting is disabled")
				}
			})
		}
	})
}

// Regression: CheckHost disabled branches omitted clearHostDiskTemperatureAlerts
// (leaving pending contexts and absence counts behind), and clearHostDiskAlerts
// never removed smartCounterSnapshots for disabled or removed hosts.
func TestHostDisabledAndRemovedClearsDiskTempAndSMARTSnapshots(t *testing.T) {
	t.Parallel()

	seedHostState := func(m *Manager, hostID string) (tempResourceID, smartResourceID string) {
		tempResourceID = hostDiskTemperatureResourceID(hostID, "/dev/sda")
		smartResourceID = hostResourceID(hostID) + "/disk:sda"
		m.mu.Lock()
		if m.hostDiskTempPendingContexts == nil {
			m.hostDiskTempPendingContexts = make(map[string]hostDiskTempContext)
		}
		m.hostDiskTempPendingContexts[tempResourceID] = hostDiskTempContext{hostID: hostID, diskType: "sata"}
		m.hostDiskTempAbsences[tempResourceID] = 2
		m.smartCounterSnapshots[smartResourceID] = smartCounterSnapshot{UDMACRCErrors: 5, LastObserved: time.Now()}
		m.mu.Unlock()
		return tempResourceID, smartResourceID
	}

	for _, tc := range []struct {
		name   string
		action func(*Manager, models.Host)
	}{
		{
			name: "DisableAllAgents",
			action: func(m *Manager, host models.Host) {
				m.mu.Lock()
				m.config.DisableAllAgents = true
				m.mu.Unlock()
				m.CheckHost(host)
			},
		},
		{
			name: "per-host override Disabled",
			action: func(m *Manager, host models.Host) {
				m.mu.Lock()
				if m.config.Overrides == nil {
					m.config.Overrides = map[string]ThresholdConfig{}
				}
				m.config.Overrides[host.ID] = ThresholdConfig{Disabled: true}
				m.mu.Unlock()
				m.CheckHost(host)
			},
		},
		{
			name: "HandleHostRemoved",
			action: func(m *Manager, host models.Host) {
				m.HandleHostRemoved(host)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			host := models.Host{ID: "h1", Hostname: "srv1"}
			tempID, smartID := seedHostState(m, host.ID)

			tc.action(m, host)

			m.mu.RLock()
			defer m.mu.RUnlock()
			if _, ok := m.hostDiskTempPendingContexts[tempID]; ok {
				t.Fatalf("%s left hostDiskTempPendingContexts entry behind", tc.name)
			}
			if _, ok := m.hostDiskTempAbsences[tempID]; ok {
				t.Fatalf("%s left hostDiskTempAbsences entry behind", tc.name)
			}
			if _, ok := m.smartCounterSnapshots[smartID]; ok {
				t.Fatalf("%s left smartCounterSnapshots entry behind", tc.name)
			}
		})
	}
}

// Regression: Docker container ignored-prefix, override-disabled, stopped/unbounded
// memory-limit, and removed-container cleanup paths each previously leaked specific
// container alerts or restart-tracking state.
func TestDockerContainerCleanupCompleteness(t *testing.T) {
	t.Parallel()

	t.Run("stopped or unbounded container clears active memory-limit alert", func(t *testing.T) {
		m := newTestManager(t)
		host := models.DockerHost{
			ID:       "dh1",
			Hostname: "docker1",
			Containers: []models.DockerContainer{{
				ID:          "c1",
				Name:        "api",
				State:       "running",
				MemoryUsage: 96 * 1024 * 1024,
				MemoryLimit: 100 * 1024 * 1024,
			}},
		}
		m.CheckDockerHost(host)
		resourceID := DockerContainerResourceID(host.ID, "c1", "api")
		memAlertID := fmt.Sprintf("docker-container-memory-limit-%s", resourceID)
		if !testHasActiveAlert(t, m, memAlertID) {
			t.Fatal("expected memory-limit alert to be active")
		}

		// Container stops running -> memory-limit alert must clear.
		host.Containers[0].State = "exited"
		m.CheckDockerHost(host)
		if testHasActiveAlert(t, m, memAlertID) {
			t.Fatal("expected memory-limit alert to clear when container stops")
		}

		// Re-trigger and then remove memory limit (MemoryLimit == 0) -> must clear.
		host.Containers[0].State = "running"
		m.CheckDockerHost(host)
		if !testHasActiveAlert(t, m, memAlertID) {
			t.Fatal("expected memory-limit alert to re-activate")
		}
		host.Containers[0].MemoryLimit = 0
		m.CheckDockerHost(host)
		if testHasActiveAlert(t, m, memAlertID) {
			t.Fatal("expected memory-limit alert to clear when memory limit is removed")
		}
	})

	t.Run("override-disabled and ignored-prefix containers clear all alert families and restart tracking", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			apply func(*Manager, string)
		}{
			{
				name: "override disabled",
				apply: func(m *Manager, resourceID string) {
					if m.config.Overrides == nil {
						m.config.Overrides = map[string]ThresholdConfig{}
					}
					m.config.Overrides[resourceID] = ThresholdConfig{Disabled: true}
				},
			},
			{
				name: "ignored prefix",
				apply: func(m *Manager, _ string) {
					m.config.DockerIgnoredContainerPrefixes = []string{"tmp-"}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := newTestManager(t)
				host := models.DockerHost{
					ID:       "dh2",
					Hostname: "docker2",
					Containers: []models.DockerContainer{{
						ID:           "c2",
						Name:         "tmp-worker",
						Image:        "worker:latest",
						State:        "running",
						MemoryUsage:  96 * 1024 * 1024,
						MemoryLimit:  100 * 1024 * 1024,
						RestartCount: 1,
					}},
				}
				m.CheckDockerHost(host)
				resourceID := DockerContainerResourceID(host.ID, "c2", "tmp-worker")
				_, _, _ = seedDockerUpdateAlert(t, m, host, host.Containers[0], resourceID, time.Now().Add(-48*time.Hour))

				m.mu.Lock()
				m.activeAlerts[buildCanonicalStateID(resourceID, resourceID+"-restart-loop")] = &Alert{
					ID:         fmt.Sprintf("docker-container-restart-loop-%s", resourceID),
					Type:       "docker-container-restart-loop",
					ResourceID: resourceID,
				}
				m.activeAlerts[buildCanonicalStateID(resourceID, resourceID+"-oom-kill")] = &Alert{
					ID:         fmt.Sprintf("docker-container-oom-%s", resourceID),
					Type:       "docker-container-oom-kill",
					ResourceID: resourceID,
				}
				m.dockerRestartTracking[resourceID] = &dockerRestartRecord{count: 5, lastChecked: time.Now()}
				tc.apply(m, resourceID)
				m.mu.Unlock()

				m.CheckDockerHost(host)

				for _, alertID := range []string{
					fmt.Sprintf("docker-container-memory-limit-%s", resourceID),
					buildCanonicalStateID(resourceID, resourceID+"-restart-loop"),
					buildCanonicalStateID(resourceID, resourceID+"-oom-kill"),
					buildCanonicalStateID(resourceID, resourceID+"-image-update"),
				} {
					if testHasActiveAlert(t, m, alertID) {
						t.Fatalf("%s left alert %q active", tc.name, alertID)
					}
				}
				m.mu.RLock()
				_, trackingExists := m.dockerRestartTracking[resourceID]
				m.mu.RUnlock()
				if trackingExists {
					t.Fatalf("%s left dockerRestartTracking entry behind", tc.name)
				}
			})
		}
	})

	t.Run("removed container drops dockerRestartTracking", func(t *testing.T) {
		m := newTestManager(t)
		host := models.DockerHost{
			ID:       "dh3",
			Hostname: "docker3",
			Containers: []models.DockerContainer{{
				ID:           "c3",
				Name:         "ephemeral",
				State:        "running",
				RestartCount: 2,
			}},
		}
		m.CheckDockerHost(host)
		resourceID := DockerContainerResourceID(host.ID, "c3", "ephemeral")
		m.mu.RLock()
		_, before := m.dockerRestartTracking[resourceID]
		m.mu.RUnlock()
		if !before {
			t.Fatal("expected dockerRestartTracking entry before container removal")
		}

		host.Containers = nil
		m.CheckDockerHost(host)
		m.mu.RLock()
		_, after := m.dockerRestartTracking[resourceID]
		m.mu.RUnlock()
		if after {
			t.Fatal("expected dockerRestartTracking entry to be deleted when container is removed")
		}
	})
}
