package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestDockerContainerMissingDiskTelemetryPreservesOpenAlertAndInterruptsPendingRun(t *testing.T) {
	t.Parallel()

	mkHost := func(rootBytes, writableBytes int64) models.DockerHost {
		return models.DockerHost{
			ID: "disk-gap-host", Hostname: "disk-gap", DisplayName: "Disk Gap", CPUs: 1,
			Containers: []models.DockerContainer{{
				ID: "cid-disk-1", Name: "web", State: "running",
				RootFilesystemBytes: rootBytes, WritableLayerBytes: writableBytes,
			}},
		}
	}

	t.Run("missing RootFilesystemBytes preserves firing alert and interrupts pending sustained run", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.Disk = HysteresisThreshold{Trigger: 80, Clear: 70}
		m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"disk": 120}}
		m.mu.Unlock()

		resourceID := DockerContainerResourceID("disk-gap-host", "cid-disk-1", "web")
		diskID := canonicalMetricStateID(resourceID, "disk")

		// Start a pending sustained-for run, then receive a report missing RootFilesystemBytes.
		m.CheckDockerHost(mkHost(1000, 900))
		assertAlertMissing(t, m, diskID)

		clock.advance(90 * time.Second)
		m.CheckDockerHost(mkHost(0, 0))
		assertAlertMissing(t, m, diskID)

		// Telemetry returns: the interrupted run must start fresh and need a full 120s.
		clock.advance(30 * time.Second)
		m.CheckDockerHost(mkHost(1000, 900))
		assertAlertMissing(t, m, diskID)

		clock.advance(119 * time.Second)
		m.CheckDockerHost(mkHost(1000, 900))
		assertAlertMissing(t, m, diskID)

		clock.advance(time.Second)
		m.CheckDockerHost(mkHost(1000, 900))
		testRequireActiveAlert(t, m, diskID)

		// Once firing, a missing-size report must NOT clear the active disk alert.
		clock.advance(30 * time.Second)
		m.CheckDockerHost(mkHost(0, 0))
		testRequireActiveAlert(t, m, diskID)

		// A real low-usage reading resolves it normally (after disk recovery delay).
		clock.advance(30 * time.Second)
		m.CheckDockerHost(mkHost(1000, 500))
		clock.advance(5 * time.Minute)
		m.CheckDockerHost(mkHost(1000, 500))
		assertAlertMissing(t, m, diskID)
	})

	t.Run("disabled disk threshold still clears alert when RootFilesystemBytes is zero", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.Disk = HysteresisThreshold{Trigger: 80, Clear: 70}
		m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"disk": 0}}
		m.mu.Unlock()

		resourceID := DockerContainerResourceID("disk-gap-host", "cid-disk-1", "web")
		diskID := canonicalMetricStateID(resourceID, "disk")

		m.CheckDockerHost(mkHost(1000, 950))
		testRequireActiveAlert(t, m, diskID)

		m.mu.Lock()
		m.config.DockerDefaults.Disk = HysteresisThreshold{Trigger: 0, Clear: 0}
		m.mu.Unlock()

		clock.advance(10 * time.Second)
		m.CheckDockerHost(mkHost(0, 0))
		assertAlertMissing(t, m, diskID)
	})
}

func TestDockerContainerRuntimeStatePendingConfirmationForgottenOnRecoveryAndDisable(t *testing.T) {
	t.Parallel()

	mkHost := func(state string, exitCode int, policy string, started, finished *time.Time) models.DockerHost {
		return models.DockerHost{
			ID: "state-host", Hostname: "state-host", DisplayName: "State Host", CPUs: 1,
			Containers: []models.DockerContainer{{
				ID: "cid-state-1", Name: "worker", State: state, Status: state,
				ExitCode: exitCode, RestartPolicy: policy, StartedAt: started, FinishedAt: finished,
			}},
		}
	}

	now := time.Now()
	finishedStart := now.Add(-5 * time.Minute)
	finishedEnd := now.Add(-1 * time.Minute)

	for _, tc := range []struct {
		name    string
		between func(m *Manager, resourceID string)
	}{
		{
			name: "container recovers to running",
			between: func(m *Manager, _ string) {
				m.CheckDockerHost(mkHost("running", 0, "unless-stopped", nil, nil))
			},
		},
		{
			name: "StateDisableConnectivity toggled",
			between: func(m *Manager, _ string) {
				m.mu.Lock()
				m.config.DockerDefaults.StateDisableConnectivity = true
				m.mu.Unlock()
				m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
				m.mu.Lock()
				m.config.DockerDefaults.StateDisableConnectivity = false
				m.mu.Unlock()
			},
		},
		{
			name: "DisableAllDockerContainers toggled",
			between: func(m *Manager, _ string) {
				m.mu.Lock()
				m.config.DisableAllDockerContainers = true
				m.mu.Unlock()
				m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
				m.mu.Lock()
				m.config.DisableAllDockerContainers = false
				m.mu.Unlock()
			},
		},
		{
			name: "DisableAllDockerHosts toggled",
			between: func(m *Manager, _ string) {
				m.mu.Lock()
				m.config.DisableAllDockerHosts = true
				m.mu.Unlock()
				m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
				m.mu.Lock()
				m.config.DisableAllDockerHosts = false
				m.mu.Unlock()
			},
		},
		{
			name: "per-container Disabled override toggled",
			between: func(m *Manager, _ string) {
				key := dockerContainerOverrideKey("state-host", "worker")
				m.mu.Lock()
				m.config.Overrides[key] = ThresholdConfig{Disabled: true}
				m.mu.Unlock()
				m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
				m.mu.Lock()
				delete(m.config.Overrides, key)
				m.mu.Unlock()
			},
		},
		{
			name: "finished job clears pending confirmation",
			between: func(m *Manager, _ string) {
				m.CheckDockerHost(mkHost("exited", 0, "no", &finishedStart, &finishedEnd))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			resourceID := DockerContainerResourceID("state-host", "cid-state-1", "worker")
			stateID := canonicalDiscreteStateStateID(resourceID, "runtime-state")

			// Poll 1: non-running starts a 1-of-2 confirmation run (must not fire yet).
			m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
			assertAlertMissing(t, m, stateID)

			// Intervening recovery or disable must forget the pending 1-of-2 run.
			tc.between(m, resourceID)
			assertAlertMissing(t, m, stateID)

			// First new non-running poll after recovery/re-enable must NOT fire immediately.
			m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
			assertAlertMissing(t, m, stateID)

			// Second consecutive non-running poll confirms and opens the alert.
			m.CheckDockerHost(mkHost("exited", 1, "unless-stopped", nil, nil))
			testRequireActiveAlert(t, m, stateID)
		})
	}
}

func TestRaisingDockerUpdateDelayResolvesAlertAndPreservesTracking(t *testing.T) {
	t.Parallel()

	mkHost := func(checkedAt time.Time) models.DockerHost {
		return models.DockerHost{
			ID: "upd-host", AgentID: "upd-agent", Hostname: "upd-host", DisplayName: "Update Host",
			Containers: []models.DockerContainer{{
				ID: "cid-upd-1", Name: "web", Image: "nginx:1.27", State: "running",
				UpdateStatus: &models.DockerContainerUpdateStatus{
					UpdateAvailable: true, CurrentDigest: "sha256:old", LatestDigest: "sha256:new", LastChecked: checkedAt,
				},
			}},
		}
	}

	t.Run("UpdateConfig resolves premature alert and retains first-seen age", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.DockerDefaults.UpdateAlertDelayHours = 24
		m.UpdateConfig(cfg)

		host := mkHost(clock.now)
		resourceID := DockerContainerResourceID(host.ID, "cid-upd-1", "web")
		alertID := buildCanonicalStateID(resourceID, resourceID+"-image-update")
		trackingKey := dockerUpdateTrackingKey(host, host.Containers[0])

		m.CheckDockerHost(host)
		assertAlertMissing(t, m, alertID)

		clock.advance(30 * time.Hour)
		m.CheckDockerHost(mkHost(clock.now))
		opened := testRequireActiveAlert(t, m, alertID)
		firstSeen := opened.StartTime

		// Raise delay from 24h to 72h: the 30h alert must resolve immediately,
		// while preserving first-seen tracking so it fires at 72h total age.
		cfg = m.GetConfig()
		cfg.DockerDefaults.UpdateAlertDelayHours = 72
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, alertID)

		m.mu.RLock()
		trackedRes := m.dockerUpdateFirstSeen[resourceID]
		trackedIdent := m.dockerUpdateFirstSeenByIdentity[trackingKey]
		m.mu.RUnlock()
		if !trackedRes.Equal(firstSeen) || !trackedIdent.Equal(firstSeen) {
			t.Fatalf("first-seen tracking lost on delay raise: res=%v ident=%v want=%v", trackedRes, trackedIdent, firstSeen)
		}

		// Still below 72h at 71h total age.
		clock.advance(41 * time.Hour)
		m.CheckDockerHost(mkHost(clock.now))
		assertAlertMissing(t, m, alertID)

		// At 72h total age, alert opens cleanly with original first-seen start.
		clock.advance(time.Hour)
		m.CheckDockerHost(mkHost(clock.now))
		reopened := testRequireActiveAlert(t, m, alertID)
		if !reopened.StartTime.Equal(firstSeen) {
			t.Fatalf("reopened StartTime = %v, want preserved %v", reopened.StartTime, firstSeen)
		}
	})

	t.Run("poll clears active update alert when delay exceeds elapsed age", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.UpdateAlertDelayHours = 24
		m.mu.Unlock()

		host := mkHost(clock.now)
		resourceID := DockerContainerResourceID(host.ID, "cid-upd-1", "web")
		alertID := buildCanonicalStateID(resourceID, resourceID+"-image-update")

		m.CheckDockerHost(host)
		clock.advance(30 * time.Hour)
		m.CheckDockerHost(mkHost(clock.now))
		testRequireActiveAlert(t, m, alertID)

		m.mu.Lock()
		m.config.DockerDefaults.UpdateAlertDelayHours = 72
		m.mu.Unlock()

		clock.advance(time.Hour)
		m.CheckDockerHost(mkHost(clock.now))
		assertAlertMissing(t, m, alertID)
	})
}

func TestUpdateConfigResolvesDockerAlertsBelowRaisedThresholds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	hostID := "dh-thresh"
	svcGapRes := DockerServiceResourceID(hostID, "svc-gap", "api")
	svcGapKey := canonicalServiceGapStateID(svcGapRes)
	svcGapAlert := &Alert{
		ID:              svcGapKey,
		CanonicalSpecID: canonicalServiceGapSpecID(svcGapRes),
		Type:            "docker-service-health",
		Level:           AlertLevelWarning,
		ResourceID:      svcGapRes,
		Value:           25,
		Threshold:       10,
		Metadata:        map[string]interface{}{"resourceType": "docker-service", "hostId": hostID},
	}

	svcUpdateRes := DockerServiceResourceID(hostID, "svc-upd", "worker")
	svcUpdateKey := canonicalDiscreteStateStateID(svcUpdateRes, "update-state")
	svcUpdateAlert := &Alert{
		ID:              svcUpdateKey,
		CanonicalSpecID: canonicalDiscreteStateSpecID(svcUpdateRes, "update-state"),
		Type:            "docker-service-health",
		Level:           AlertLevelCritical,
		ResourceID:      svcUpdateRes,
		Value:           0,
		Metadata:        map[string]interface{}{"resourceType": "docker-service", "hostId": hostID, "updateState": "rollback_failed"},
	}

	cRestartRes := DockerContainerResourceID(hostID, "c-restart", "flappy")
	cRestartKey := buildCanonicalStateID(cRestartRes, cRestartRes+"-restart-loop")
	cRestartAlert := &Alert{
		ID:            cRestartKey,
		Type:          "docker-container-restart-loop",
		Level:         AlertLevelCritical,
		ResourceID:    cRestartRes,
		ResourceName:  "flappy",
		Value:         4,
		Threshold:     3,
		CanonicalKind: string(alertspecs.AlertSpecKindSeverityThreshold),
		Metadata:      map[string]interface{}{"resourceType": "app-container", "hostId": hostID, "containerId": "c-restart", "containerName": "flappy"},
	}

	cMemRes := DockerContainerResourceID(hostID, "c-mem", "cache")
	cMemKey := buildCanonicalStateID(cMemRes, cMemRes+"-memory-limit")
	cMemAlert := &Alert{
		ID:            cMemKey,
		Type:          "docker-container-memory-limit",
		Level:         AlertLevelWarning,
		ResourceID:    cMemRes,
		ResourceName:  "cache",
		Value:         88,
		Threshold:     85,
		CanonicalKind: string(alertspecs.AlertSpecKindSeverityThreshold),
		Metadata:      map[string]interface{}{"resourceType": "app-container", "hostId": hostID, "containerId": "c-mem", "containerName": "cache"},
	}

	m.mu.Lock()
	m.setActiveAlertNoLock(svcGapKey, svcGapAlert)
	m.setActiveAlertNoLock(svcUpdateKey, svcUpdateAlert)
	m.setActiveAlertNoLock(cRestartKey, cRestartAlert)
	m.setActiveAlertNoLock(cMemKey, cMemAlert)
	m.mu.Unlock()

	// Raise thresholds above observed values (and disable memory warning while keeping critical at 95%).
	cfg := m.GetConfig()
	cfg.DockerDefaults.ServiceWarnGapPct = 50
	cfg.DockerDefaults.ServiceCritGapPct = 80
	cfg.DockerDefaults.RestartCount = 5
	cfg.DockerDefaults.MemoryWarnPct = 0
	cfg.DockerDefaults.MemoryCriticalPct = 95
	m.UpdateConfig(cfg)

	for _, resolved := range []string{svcGapKey, cRestartKey, cMemKey} {
		if testHasActiveAlert(t, m, resolved) {
			t.Errorf("expected alert %q to resolve after thresholds were raised above its value", resolved)
		}
	}
	if !testHasActiveAlert(t, m, svcUpdateKey) {
		t.Error("expected docker service update-state alert to remain active when only task-gap thresholds were raised")
	}
}

func TestDockerContainerMemoryLimitLowWarningThresholdCanRecover(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.DockerDefaults.Memory = HysteresisThreshold{Trigger: 0, Clear: 0}
	cfg.DockerDefaults.MemoryWarnPct = 4
	cfg.DockerDefaults.MemoryCriticalPct = 90
	m.UpdateConfig(cfg)

	mkHost := func(memUsage int64) models.DockerHost {
		return models.DockerHost{
			ID: "low-mem-host", Hostname: "low-mem", DisplayName: "Low Mem", CPUs: 1,
			Containers: []models.DockerContainer{{
				ID: "cid-low-mem", Name: "tiny", State: "running",
				MemoryUsage: memUsage, MemoryLimit: 1000,
			}},
		}
	}

	resourceID := DockerContainerResourceID("low-mem-host", "cid-low-mem", "tiny")
	alertID := buildCanonicalStateID(resourceID, resourceID+"-memory-limit")

	// 5% >= 4% warning triggers the alert.
	m.CheckDockerHost(mkHost(50))
	testRequireActiveAlert(t, m, alertID)

	// Dropping to 0% must recover (clamped recovery band 0.0 instead of negative -1.0).
	m.CheckDockerHost(mkHost(0))
	assertAlertMissing(t, m, alertID)
}
