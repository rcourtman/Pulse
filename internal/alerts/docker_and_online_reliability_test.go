package alerts

import (
	"sync"
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestDockerContainerThresholdAlertsRecordValueAndResolveOnConfigRaise(t *testing.T) {
	t.Parallel()

	t.Run("restart loop records count and resolves when threshold raised", func(t *testing.T) {
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.DockerDefaults.RestartCount = 3
		cfg.DockerDefaults.RestartWindow = 300
		m.UpdateConfig(cfg)

		hostID, containerID := "dh-restart-val", "c-restart-val"
		resourceID := DockerContainerResourceID(hostID, containerID, "flappy")
		stateID := buildCanonicalStateID(resourceID, resourceID+"-restart-loop")

		m.CheckDockerHost(restartingDockerHost(hostID, containerID, 0))
		m.CheckDockerHost(restartingDockerHost(hostID, containerID, 5))

		alert, exists := testLookupActiveAlert(t, m, stateID)
		if !exists {
			t.Fatal("expected docker-container-restart-loop alert to fire")
		}
		if alert.Value != 5 || alert.Threshold != 3 {
			t.Fatalf("restart-loop Value=%.1f Threshold=%.1f, want 5.0 and 3.0", alert.Value, alert.Threshold)
		}

		cfg = m.GetConfig()
		cfg.DockerDefaults.RestartCount = 5
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, stateID) {
			t.Fatal("expected live restart-loop alert to resolve after raising RestartCount to 5")
		}
	})

	t.Run("memory limit records percentage and active threshold and resolves on raise", func(t *testing.T) {
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.DockerDefaults.Memory = HysteresisThreshold{Trigger: 0, Clear: 0}
		cfg.DockerDefaults.MemoryWarnPct = 80
		cfg.DockerDefaults.MemoryCriticalPct = 90
		m.UpdateConfig(cfg)

		hostID, containerID := "dh-mem-val", "c-mem-val"
		resourceID := DockerContainerResourceID(hostID, containerID, "memory-hog")
		stateID := buildCanonicalStateID(resourceID, resourceID+"-memory-limit")

		m.CheckDockerHost(memoryLimitDockerHost(hostID, containerID, 85))
		alert, exists := testLookupActiveAlert(t, m, stateID)
		if !exists {
			t.Fatal("expected warning docker-container-memory-limit alert")
		}
		if alert.Level != AlertLevelWarning || alert.Value != 85 || alert.Threshold != 80 {
			t.Fatalf("warning memory-limit got level=%s value=%.1f threshold=%.1f, want warning 85.0 80.0", alert.Level, alert.Value, alert.Threshold)
		}

		m.CheckDockerHost(memoryLimitDockerHost(hostID, containerID, 92))
		alert, exists = testLookupActiveAlert(t, m, stateID)
		if !exists {
			t.Fatal("expected critical docker-container-memory-limit alert")
		}
		if alert.Level != AlertLevelCritical || alert.Value != 92 || alert.Threshold != 90 {
			t.Fatalf("critical memory-limit got level=%s value=%.1f threshold=%.1f, want critical 92.0 90.0", alert.Level, alert.Value, alert.Threshold)
		}

		cfg = m.GetConfig()
		cfg.DockerDefaults.MemoryWarnPct = 95
		cfg.DockerDefaults.MemoryCriticalPct = 98
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, stateID) {
			t.Fatal("expected live memory-limit alert to resolve after raising warn/critical thresholds")
		}
	})

	t.Run("legacy zero-value persisted docker alerts fall back to metadata on config raise", func(t *testing.T) {
		m := newTestManager(t)
		hostID := "dh-legacy-zero"

		restartRes := DockerContainerResourceID(hostID, "c-r", "flappy")
		restartKey := buildCanonicalStateID(restartRes, restartRes+"-restart-loop")
		memRes := DockerContainerResourceID(hostID, "c-m", "cache")
		memKey := buildCanonicalStateID(memRes, memRes+"-memory-limit")

		m.mu.Lock()
		m.setActiveAlertNoLock(restartKey, &Alert{
			ID:            restartKey,
			Type:          "docker-container-restart-loop",
			Level:         AlertLevelCritical,
			ResourceID:    restartRes,
			ResourceName:  "flappy",
			Value:         0,
			Threshold:     0,
			CanonicalKind: string(alertspecs.AlertSpecKindSeverityThreshold),
			Metadata: map[string]interface{}{
				"resourceType":   "app-container",
				"hostId":         hostID,
				"containerId":    "c-r",
				"containerName":  "flappy",
				"recentRestarts": 4,
			},
		})
		m.setActiveAlertNoLock(memKey, &Alert{
			ID:            memKey,
			Type:          "docker-container-memory-limit",
			Level:         AlertLevelWarning,
			ResourceID:    memRes,
			ResourceName:  "cache",
			Value:         0,
			Threshold:     0,
			CanonicalKind: string(alertspecs.AlertSpecKindSeverityThreshold),
			Metadata: map[string]interface{}{
				"resourceType":  "app-container",
				"hostId":        hostID,
				"containerId":   "c-m",
				"containerName": "cache",
				"limitPercent":  86.5,
			},
		})
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DockerDefaults.RestartCount = 5
		cfg.DockerDefaults.MemoryWarnPct = 90
		cfg.DockerDefaults.MemoryCriticalPct = 95
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, restartKey) {
			t.Fatal("expected legacy zero-value restart-loop alert to resolve via recentRestarts metadata")
		}
		if testHasActiveAlert(t, m, memKey) {
			t.Fatal("expected legacy zero-value memory-limit alert to resolve via limitPercent metadata")
		}
	})
}

func TestOnlineRecoveryClearsPendingOfflineIntentGrace(t *testing.T) {
	t.Parallel()

	newGraceManager := func(t *testing.T, graceSeconds int) (*Manager, *time.Duration) {
		t.Helper()
		m := newTestManager(t)
		var tick time.Duration
		m.mu.Lock()
		m.intentClock = func() time.Duration { return tick }
		m.mu.Unlock()

		doc := NewAlertIntentPolicyDocument()
		doc.Defaults[string(AlertIntentSignalOffline)] = AlertIntentRule{GraceSeconds: &graceSeconds}
		if err := m.LoadIntentPolicies(doc); err != nil {
			t.Fatalf("LoadIntentPolicies: %v", err)
		}
		return m, &tick
	}

	assertIntentCleared := func(t *testing.T, m *Manager, alertID string) {
		t.Helper()
		m.mu.RLock()
		_, pending := m.intentPending[alertID]
		_, ticking := m.intentRuntimeTicks[alertID]
		m.mu.RUnlock()
		if pending || ticking {
			t.Fatalf("expected intentPending and intentRuntimeTicks cleared for %s (pending=%v ticking=%v)", alertID, pending, ticking)
		}
	}

	t.Run("node online clears pending offline intent grace", func(t *testing.T) {
		m, tick := newGraceManager(t, 60)
		node := models.Node{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "offline"}
		alertID := canonicalConnectivityStateID(node.ID)

		m.CheckNode(node)
		*tick = 40 * time.Second
		m.CheckNode(node)

		m.mu.RLock()
		_, pending := m.intentPending[alertID]
		m.mu.RUnlock()
		if !pending {
			t.Fatal("expected node offline intent grace to be pending")
		}

		// Node recovers before grace elapses.
		node.Status = "online"
		m.CheckNode(node)
		assertIntentCleared(t, m, alertID)

		// Later brief blip after original grace would have expired must start a fresh grace run.
		*tick = 120 * time.Second
		node.Status = "offline"
		m.CheckNode(node)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected fresh offline grace after healthy interval instead of immediate activation")
		}
	})

	t.Run("host agent online clears pending offline intent grace", func(t *testing.T) {
		m, tick := newGraceManager(t, 60)
		host := models.Host{ID: "agent-grace-1", Hostname: "agent1", DisplayName: "Agent 1"}
		alertID := canonicalConnectivityStateID(hostResourceID(host.ID))

		m.HandleHostOffline(host)
		*tick = 40 * time.Second
		m.HandleHostOffline(host)

		m.mu.RLock()
		_, pending := m.intentPending[alertID]
		m.mu.RUnlock()
		if !pending {
			t.Fatal("expected host offline intent grace to be pending")
		}

		m.HandleHostOnline(host)
		assertIntentCleared(t, m, alertID)

		*tick = 120 * time.Second
		m.HandleHostOffline(host)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected fresh host offline grace after online recovery")
		}
	})

	t.Run("docker host online clears pending offline intent grace", func(t *testing.T) {
		m, tick := newGraceManager(t, 60)
		host := models.DockerHost{ID: "docker-grace-1", Hostname: "docker1", DisplayName: "Docker 1"}
		alertID := canonicalConnectivityStateID(DockerHostResourceID(host.ID))

		m.HandleDockerHostOffline(host)
		*tick = 40 * time.Second
		m.HandleDockerHostOffline(host)

		m.mu.RLock()
		_, pending := m.intentPending[alertID]
		m.mu.RUnlock()
		if !pending {
			t.Fatal("expected docker host offline intent grace to be pending")
		}

		m.HandleDockerHostOnline(host)
		assertIntentCleared(t, m, alertID)

		*tick = 120 * time.Second
		m.HandleDockerHostOffline(host)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected fresh docker host offline grace after online recovery")
		}
	})
}

func TestHandleHostTelemetryExpiredPreservesAlertsWhenGloballyPaused(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	host := models.Host{
		ID:          "paused-storage-host",
		Hostname:    "storage-paused",
		DisplayName: "Storage Paused",
		Platform:    "unraid",
		RAID: []models.HostRAIDArray{{
			Device:         "/dev/md0",
			Level:          "raid1",
			State:          "degraded",
			TotalDevices:   2,
			ActiveDevices:  1,
			WorkingDevices: 1,
			FailedDevices:  1,
		}},
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			ArrayState:   "STARTED",
			Disks: []models.HostUnraidDisk{
				{Name: "disk1", Role: "data", Status: "online", Device: "/dev/sdb"},
			},
		},
	}

	m.CheckHost(host)
	if !hasAlertType(m.GetActiveAlerts(), "raid") || !hasAlertType(m.GetActiveAlerts(), "storage-topology") {
		t.Fatal("expected both RAID and Unraid alerts active before global pause")
	}

	var mu sync.Mutex
	resolvedIDs := []string{}
	m.SetResolvedCallback(func(alertID string) {
		mu.Lock()
		resolvedIDs = append(resolvedIDs, alertID)
		mu.Unlock()
	})

	// Pause alerting globally.
	cfg := m.GetConfig()
	cfg.Enabled = false
	m.UpdateConfig(cfg)

	m.HandleHostTelemetryExpired(host)
	m.HandleHostOffline(host)

	if !hasAlertType(m.GetActiveAlerts(), "raid") {
		t.Fatal("expected RAID alert to remain active when telemetry expires during global alert pause")
	}
	if !hasAlertType(m.GetActiveAlerts(), "storage-topology") {
		t.Fatal("expected Unraid alert to remain active when telemetry expires during global alert pause")
	}
	mu.Lock()
	gotResolved := append([]string(nil), resolvedIDs...)
	mu.Unlock()
	if len(gotResolved) > 0 {
		t.Fatalf("expected no resolved callbacks during global pause, got %v", gotResolved)
	}

	// Re-enabling globally and disabling agent alerts should still clear them.
	cfg = m.GetConfig()
	cfg.Enabled = true
	cfg.DisableAllAgents = true
	m.UpdateConfig(cfg)
	m.HandleHostTelemetryExpired(host)

	if hasAlertType(m.GetActiveAlerts(), "raid") || hasAlertType(m.GetActiveAlerts(), "storage-topology") {
		t.Fatal("expected RAID and Unraid alerts cleared when DisableAllAgents is true")
	}
}

func TestEvaluateDockerContainerClearsAllOpenAlertsWhenDisabledOrMuted(t *testing.T) {
	t.Parallel()

	newHostWithFiringContainer := func(t *testing.T, hostID, containerID string) (*Manager, models.DockerHost, string) {
		t.Helper()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.DockerDefaults.Memory = HysteresisThreshold{Trigger: 0, Clear: 0}
		cfg.DockerDefaults.MemoryWarnPct = 80
		cfg.DockerDefaults.MemoryCriticalPct = 90
		cfg.DockerDefaults.RestartCount = 2
		cfg.DockerDefaults.RestartWindow = 300
		m.UpdateConfig(cfg)

		host := models.DockerHost{
			ID:          hostID,
			Hostname:    "docker.local",
			DisplayName: "Docker Host",
			Containers: []models.DockerContainer{{
				ID:           containerID,
				Name:         "web",
				State:        "running",
				Status:       "Up 10 minutes (unhealthy)",
				Health:       "unhealthy",
				MemoryUsage:  90 * 1024 * 1024,
				MemoryLimit:  100 * 1024 * 1024,
				RestartCount: 0,
			}},
		}
		m.CheckDockerHost(host)
		host.Containers[0].RestartCount = 4
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "web")
		for _, specSuffix := range []string{"-health", "-restart-loop", "-memory-limit"} {
			if !testHasActiveAlert(t, m, buildCanonicalStateID(resourceID, resourceID+specSuffix)) {
				t.Fatalf("expected %s alert active before disable/mute", specSuffix)
			}
		}
		return m, host, resourceID
	}

	t.Run("DisableAllDockerContainers clears all open container alerts on evaluation", func(t *testing.T) {
		m, host, resourceID := newHostWithFiringContainer(t, "dh-disable-eval", "c-disable-eval")

		// Mutate config directly (simulating restored or concurrent state before UpdateConfig sweep).
		m.mu.Lock()
		m.config.DisableAllDockerContainers = true
		m.mu.Unlock()

		m.CheckDockerHost(host)

		for _, specSuffix := range []string{"-health", "-restart-loop", "-memory-limit"} {
			if testHasActiveAlert(t, m, buildCanonicalStateID(resourceID, resourceID+specSuffix)) {
				t.Fatalf("expected %s alert cleared when DisableAllDockerContainers is true", specSuffix)
			}
		}
		m.mu.RLock()
		_, hasRestartTracking := m.dockerRestartTracking[resourceID]
		m.mu.RUnlock()
		if hasRestartTracking {
			t.Fatal("expected dockerRestartTracking cleared when container alerts are disabled")
		}
	})

	t.Run("DockerMutedContainerHosts clears all open container alerts with runtime-muted resolution", func(t *testing.T) {
		m, host, resourceID := newHostWithFiringContainer(t, "dh-mute-eval", "c-mute-eval")

		var mu sync.Mutex
		resolutions := map[string]AlertResolutionReason{}
		m.SetResolvedAlertCallback(func(resolved *ResolvedAlert) {
			if resolved == nil || resolved.Alert == nil || resolved.Alert.Resolution == nil {
				return
			}
			mu.Lock()
			resolutions[resolved.Alert.Type] = resolved.Alert.Resolution.Reason
			mu.Unlock()
		})

		m.mu.Lock()
		m.config.DockerMutedContainerHosts = map[string]bool{host.ID: true}
		m.mu.Unlock()

		m.CheckDockerHost(host)

		for _, specSuffix := range []string{"-health", "-restart-loop", "-memory-limit"} {
			if testHasActiveAlert(t, m, buildCanonicalStateID(resourceID, resourceID+specSuffix)) {
				t.Fatalf("expected %s alert cleared when Docker host is muted", specSuffix)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		for _, alertType := range []string{"docker-container-health", "docker-container-restart-loop", "docker-container-memory-limit"} {
			if got := resolutions[alertType]; got != AlertResolutionContainerRuntimeMuted {
				t.Fatalf("resolution for %s = %q, want %q", alertType, got, AlertResolutionContainerRuntimeMuted)
			}
		}
	})
}
