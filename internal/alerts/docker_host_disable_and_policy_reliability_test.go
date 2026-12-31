package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestDisableAllDockerHostsClearsContainerServiceAndUnifiedAlerts(t *testing.T) {
	t.Parallel()

	t.Run("UpdateConfig resolves host container service and unified incidents while keeping unrelated alerts", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.DockerDefaults.UpdateAlertDelayHours = 1
		cfg.TimeThresholds = map[string]int{}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
		m.UpdateConfig(cfg)

		hostID := "dh-disable-all"
		hostResID := DockerHostResourceID(hostID)
		containerResID := DockerContainerResourceID(hostID, "cid-1", "web")
		serviceResID := DockerServiceResourceID(hostID, "svc-1", "api")

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "docker-node",
			Hostname:    "docker-node",
			Containers: []models.DockerContainer{
				{
					ID:            "cid-1",
					Name:          "/web",
					Image:         "nginx:latest",
					State:         "running",
					Health:        "unhealthy",
					CPUPercent:    92,
					RestartCount:  1,
					UpdateStatus:  &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: "sha256:old", LatestDigest: "sha256:new"},
					RestartPolicy: "unless-stopped",
				},
			},
			Services: []models.DockerService{
				{
					ID:           "svc-1",
					Name:         "api",
					DesiredTasks: 2,
					RunningTasks: 0,
				},
			},
		}

		// Poll once to seed update tracking + fire CPU, health, and Swarm service alerts.
		m.CheckDockerHost(host)
		clock.advance(2 * time.Hour)
		m.CheckDockerHost(host)

		cpuID := canonicalMetricStateID(containerResID, "cpu")
		healthID := buildCanonicalStateID(containerResID, containerResID+"-health")
		updateID := buildCanonicalStateID(containerResID, containerResID+"-image-update")
		serviceID := canonicalServiceGapStateID(serviceResID)
		nodeCPUKey := canonicalMetricStateID("pve1-node1", "cpu")

		m.mu.Lock()
		m.activeAlerts[nodeCPUKey] = &Alert{
			ID:         nodeCPUKey,
			Type:       "cpu",
			ResourceID: "pve1-node1",
			Value:      95,
			Metadata:   map[string]interface{}{"resourceType": "node"},
		}
		m.setActiveAlertNoLock(canonicalConnectivityStateID(hostResID), &Alert{
			ID:         canonicalConnectivityStateID(hostResID),
			Type:       "docker-host-offline",
			ResourceID: hostResID,
			Metadata:   map[string]interface{}{"resourceType": "docker-host"},
		})
		m.mu.Unlock()

		// Also open a unified provider incident on the Docker container.
		containerResource := unifiedresources.Resource{
			ID:      containerResID,
			Type:    unifiedresources.ResourceTypeAppContainer,
			Name:    "web",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceDocker},
			Docker: &unifiedresources.DockerData{
				HostSourceID: hostID,
				ContainerID:  "cid-1",
			},
			Incidents: []unifiedresources.ResourceIncident{
				{
					Provider: "docker",
					Code:     "container_issue",
					Summary:  "Container reported a provider issue",
					Severity: storagehealth.RiskWarning,
					NativeID: "docker-native-1",
				},
			},
		}
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{containerResource})

		var unifiedIncidentID string
		m.mu.RLock()
		for k, a := range m.activeAlerts {
			if a != nil && a.ResourceID == containerResID && a.CanonicalKind == string(alertspecs.AlertSpecKindProviderIncident) {
				unifiedIncidentID = k
			}
		}
		m.mu.RUnlock()
		if unifiedIncidentID == "" {
			t.Fatal("expected unified provider incident for Docker container to be active")
		}
		for _, id := range []string{canonicalConnectivityStateID(hostResID), cpuID, healthID, updateID, serviceID, unifiedIncidentID, nodeCPUKey} {
			testRequireActiveAlert(t, m, id)
		}

		// Enable DisableAllDockerHosts via UpdateConfig: all Docker alerts & tracking must clear immediately.
		cfg = m.GetConfig()
		cfg.DisableAllDockerHosts = true
		m.UpdateConfig(cfg)
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{containerResource})

		for _, id := range []string{canonicalConnectivityStateID(hostResID), cpuID, healthID, updateID, serviceID, unifiedIncidentID} {
			assertAlertMissing(t, m, id)
		}
		testRequireActiveAlert(t, m, nodeCPUKey)

		m.mu.RLock()
		restarts := len(m.dockerRestartTracking)
		updates := len(m.dockerUpdateFirstSeen)
		updateIdentities := len(m.dockerUpdateFirstSeenByIdentity)
		m.mu.RUnlock()
		if restarts != 0 || updates != 0 || updateIdentities != 0 {
			t.Fatalf("expected Docker tracking cleared, got restarts=%d updates=%d identities=%d", restarts, updates, updateIdentities)
		}
	})

	t.Run("CheckDockerHost clears open container and service alerts and pending runs when DisableAllDockerHosts is set directly", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		hostID := "dh-direct"
		containerResID := DockerContainerResourceID(hostID, "cid-2", "worker")
		serviceResID := DockerServiceResourceID(hostID, "svc-2", "jobs")

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "docker-direct",
			Hostname:    "docker-direct",
			Containers: []models.DockerContainer{
				{ID: "cid-2", Name: "/worker", State: "running", Health: "unhealthy", RestartCount: 2},
			},
			Services: []models.DockerService{
				{ID: "svc-2", Name: "jobs", DesiredTasks: 2, RunningTasks: 0},
			},
		}
		m.CheckDockerHost(host)
		// Add a 1-of-2 pending runtime-state confirmation on a second container.
		stoppedResID := DockerContainerResourceID(hostID, "cid-3", "cron")
		host.Containers = append(host.Containers, models.DockerContainer{
			ID: "cid-3", Name: "/cron", State: "exited", ExitCode: 1, RestartPolicy: "unless-stopped",
		})
		m.CheckDockerHost(host)

		healthID := buildCanonicalStateID(containerResID, containerResID+"-health")
		serviceID := canonicalServiceGapStateID(serviceResID)
		testRequireActiveAlert(t, m, healthID)
		testRequireActiveAlert(t, m, serviceID)

		m.mu.Lock()
		m.config.DisableAllDockerHosts = true
		m.mu.Unlock()

		m.CheckDockerHost(host)

		assertAlertMissing(t, m, healthID)
		assertAlertMissing(t, m, serviceID)
		m.mu.RLock()
		_, hasPendingState := m.core.Incident(stoppedResID, canonicalDiscreteStateSpecID(stoppedResID, "runtime-state"))
		restarts := len(m.dockerRestartTracking)
		m.mu.RUnlock()
		if hasPendingState {
			t.Fatal("expected pending container runtime-state confirmation to be dropped by CheckDockerHost under DisableAllDockerHosts")
		}
		if restarts != 0 {
			t.Fatalf("expected dockerRestartTracking cleared, got %d", restarts)
		}
	})
}

func TestDropDisabledPendingRunsHandlesDockerHostStateAndIgnoredPrefixes(t *testing.T) {
	t.Parallel()

	t.Run("DisableAllDockerHosts drops pending container metric state and service runs on UpdateConfig", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

		containerRes := DockerContainerResourceID("dh-pend", "cid-p1", "web")
		serviceRes := DockerServiceResourceID("dh-pend", "svc-p1", "api")

		m.mu.Lock()
		m.core.ApplyMetric(reducer.MetricSignal{ResourceID: containerRes, ResourceType: "app-container", Key: canonicalMetricSpecID(containerRes, "cpu"), Metric: "cpu", Value: 95, ObservedAt: now}, reducer.MetricRule{Trigger: 80, Clear: 70, DelaySeconds: 60})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerRes, ResourceType: "app-container", Key: canonicalDiscreteStateSpecID(containerRes, "runtime-state"), Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 2})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: serviceRes, ResourceType: "docker-service", Key: canonicalServiceGapSpecID(serviceRes), Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 2})
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DisableAllDockerHosts = true
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		for _, pair := range [][2]string{
			{containerRes, canonicalMetricSpecID(containerRes, "cpu")},
			{containerRes, canonicalDiscreteStateSpecID(containerRes, "runtime-state")},
			{serviceRes, canonicalServiceGapSpecID(serviceRes)},
		} {
			if _, ok := m.core.Incident(pair[0], pair[1]); ok {
				t.Errorf("expected pending (%s, %s) to be dropped under DisableAllDockerHosts", pair[0], pair[1])
			}
		}
	})

	t.Run("StateDisableConnectivity and per-container DisableConnectivity drop pending runtime-state runs unless host override opts in", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

		plainRes := DockerContainerResourceID("dh-state-1", "cid-plain", "worker")
		optedHostRes := DockerContainerResourceID("dh-state-2", "cid-other", "api")
		overrideOffRes := DockerContainerResourceID("dh-state-2", "cid-off", "batch")

		seedPending := func(res string) {
			m.core.ApplyDiscrete(reducer.DiscreteSignal{
				ResourceID:   res,
				ResourceType: "app-container",
				Key:          canonicalDiscreteStateSpecID(res, "runtime-state"),
				Matched:      true,
				ObservedAt:   now,
			}, reducer.DiscreteRule{Confirmations: 2})
		}

		m.mu.Lock()
		seedPending(plainRes)
		seedPending(optedHostRes)
		seedPending(overrideOffRes)
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DockerDefaults.StateDisableConnectivity = true
		cfg.Overrides[dockerContainerOverrideKey("dh-state-2", "api")] = ThresholdConfig{PoweredOffSeverity: "critical"}
		cfg.Overrides[overrideOffRes] = ThresholdConfig{DisableConnectivity: true}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		if _, ok := m.core.Incident(plainRes, canonicalDiscreteStateSpecID(plainRes, "runtime-state")); ok {
			t.Error("expected pending runtime-state on dh-state-1 to be dropped when StateDisableConnectivity is true")
		}
		if _, ok := m.core.Incident(overrideOffRes, canonicalDiscreteStateSpecID(overrideOffRes, "runtime-state")); ok {
			t.Error("expected pending runtime-state with explicit DisableConnectivity override to be dropped")
		}
		if _, ok := m.core.Incident(optedHostRes, canonicalDiscreteStateSpecID(optedHostRes, "runtime-state")); !ok {
			t.Error("expected pending runtime-state on dh-state-2 to be preserved when a host override opts into PoweredOffSeverity")
		}
	})

	t.Run("DockerIgnoredContainerPrefixes drops matching pending runs without matching synthetic name prefix", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

		byID := DockerContainerResourceID("dh-ign", "cid-ignored-1", "worker")
		byName := DockerContainerResourceID("dh-ign", "", "temp-job")
		unmatchedByName := DockerContainerResourceID("dh-ign", "", "web")

		m.mu.Lock()
		for _, res := range []string{byID, byName, unmatchedByName} {
			m.core.ApplyDiscrete(reducer.DiscreteSignal{
				ResourceID:   res,
				ResourceType: "app-container",
				Key:          canonicalDiscreteStateSpecID(res, "runtime-state"),
				Matched:      true,
				ObservedAt:   now,
			}, reducer.DiscreteRule{Confirmations: 2})
		}
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DockerIgnoredContainerPrefixes = []string{"cid-ignored", "temp-", "name:"}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		if _, ok := m.core.Incident(byID, canonicalDiscreteStateSpecID(byID, "runtime-state")); ok {
			t.Error("expected ignored container-ID pending run to be dropped")
		}
		if _, ok := m.core.Incident(byName, canonicalDiscreteStateSpecID(byName, "runtime-state")); ok {
			t.Error("expected ignored name-ref pending run to be dropped")
		}
		if _, ok := m.core.Incident(unmatchedByName, canonicalDiscreteStateSpecID(unmatchedByName, "runtime-state")); !ok {
			t.Error("expected name:web pending run not to match ignore prefix \"name:\"")
		}
	})
}

func TestCanonicalMetricSuppressionUsesPolicyNow(t *testing.T) {
	t.Parallel()

	t.Run("suppressedUntil honors policyNow clock", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		base := time.Now().Add(48 * time.Hour).UTC()
		clock.now = base

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.TimeThresholds = map[string]int{}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
		m.UpdateConfig(cfg)

		th := &HysteresisThreshold{Trigger: 80, Clear: 70}
		spec, err := buildCanonicalMetricSpec("pve1-node-clock", "node-clock", unifiedresources.ResourceType("node"), "cpu", th)
		if err != nil {
			t.Fatalf("buildCanonicalMetricSpec: %v", err)
		}
		storageKey := canonicalTrackingKeyForSpec(spec, spec.ID)

		m.mu.Lock()
		m.suppressedUntil[storageKey] = base.Add(10 * time.Minute)
		m.mu.Unlock()

		// Inside suppression window relative to policyNow: suppressed.
		m.evaluateCanonicalMetricAlert(spec, "node-clock", "node-clock", "pve1", "node", 95, th, nil)
		assertAlertMissing(t, m, storageKey)

		// Advance policyNow past suppressedUntil (still far in wall-clock future): must fire.
		clock.advance(11 * time.Minute)
		m.evaluateCanonicalMetricAlert(spec, "node-clock", "node-clock", "pve1", "node", 95, th, nil)
		testRequireActiveAlert(t, m, storageKey)
	})

	t.Run("SuppressionWindow and MinimumDelta honor policyNow clock", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		base := time.Now().Add(48 * time.Hour).UTC()
		clock.now = base

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.MinimumDelta = 10
		cfg.SuppressionWindow = 30
		cfg.TimeThresholds = map[string]int{}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
		m.UpdateConfig(cfg)

		th := &HysteresisThreshold{Trigger: 80, Clear: 70}
		spec, err := buildCanonicalMetricSpec("pve1-node-delta", "node-delta", unifiedresources.ResourceType("node"), "cpu", th)
		if err != nil {
			t.Fatalf("buildCanonicalMetricSpec: %v", err)
		}
		storageKey := canonicalTrackingKeyForSpec(spec, spec.ID)

		// Seed a recent warning occurrence at 85% with a future policyNow timestamp.
		m.mu.Lock()
		m.recentAlerts[storageKey] = &Alert{
			ID:        storageKey,
			Level:     AlertLevelWarning,
			Value:     85,
			StartTime: base,
		}
		m.mu.Unlock()

		// 10m later: within SuppressionWindow (30m) and delta (|87-85|=2 < 10) -> suppressed.
		clock.advance(10 * time.Minute)
		m.evaluateCanonicalMetricAlert(spec, "node-delta", "node-delta", "pve1", "node", 87, th, nil)
		assertAlertMissing(t, m, storageKey)

		// 31m after StartTime on policyNow (still far in wall-clock future): window elapsed -> must fire.
		clock.advance(21 * time.Minute)
		m.evaluateCanonicalMetricAlert(spec, "node-delta", "node-delta", "pve1", "node", 87, th, nil)
		testRequireActiveAlert(t, m, storageKey)
	})
}

func TestUnsnoozeNeverNotifiedAlertDispatchesViaSendHeldNotifications(t *testing.T) {
	t.Parallel()

	m, clock := newMetricStatusTestManager(t)
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	clock.now = base

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	delivered := make(chan string, 4)
	m.SetAlertCallback(func(a *Alert) { delivered <- a.ID })

	unacked := &Alert{
		ID:           "snooze-never-notified",
		Type:         "offline",
		Level:        AlertLevelCritical,
		ResourceID:   "pve1-node1",
		ResourceName: "node1",
		StartTime:    base,
		LastSeen:     base,
	}
	acked := &Alert{
		ID:           "snooze-acked-never-notified",
		Type:         "offline",
		Level:        AlertLevelCritical,
		ResourceID:   "pve1-node2",
		ResourceName: "node2",
		StartTime:    base,
		LastSeen:     base,
		Acknowledged: true,
	}
	m.mu.Lock()
	m.setActiveAlertNoLock(unacked.ID, unacked)
	m.setActiveAlertNoLock(acked.ID, acked)
	m.mu.Unlock()

	if err := m.SnoozeAlert(unacked.ID, "operator", base.Add(10*time.Minute)); err != nil {
		t.Fatalf("SnoozeAlert(unacked): %v", err)
	}
	if err := m.SnoozeAlert(acked.ID, "operator", base.Add(10*time.Minute)); err != nil {
		t.Fatalf("SnoozeAlert(acked): %v", err)
	}

	// Expire snoozes via checkEscalations: unacknowledged alert must dispatch once, acknowledged stays silent.
	clock.advance(11 * time.Minute)
	m.checkEscalations()

	select {
	case gotID := <-delivered:
		if gotID != unacked.ID {
			t.Fatalf("delivered alert ID = %q, want %q", gotID, unacked.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unsnoozed alert callback")
	}
	select {
	case extraID := <-delivered:
		t.Fatalf("unexpected second alert callback for %q", extraID)
	case <-time.After(50 * time.Millisecond):
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeAlerts[unacked.ID].LastNotified == nil {
		t.Fatal("expected unacknowledged alert to be notified after snooze expiry")
	}
	if m.activeAlerts[acked.ID].NotificationHeld || m.activeAlerts[acked.ID].LastNotified != nil {
		t.Fatal("expected acknowledged alert to stay unheld and unnotified after snooze expiry")
	}
}
