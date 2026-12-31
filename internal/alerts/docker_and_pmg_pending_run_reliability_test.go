package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func seedPendingDiscreteRun(m *Manager, resourceID, resourceType, specID string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.core.ApplyDiscrete(reducer.DiscreteSignal{
		ResourceID:   resourceID,
		ResourceType: resourceType,
		Key:          specID,
		Matched:      true,
		Severity:     reducer.SeverityWarning,
		ObservedAt:   at,
	}, reducer.DiscreteRule{Confirmations: 2})
}

func hasReducerIncident(m *Manager, resourceID, specID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.core.Incident(resourceID, specID)
	return ok
}

func TestDropDisabledPendingRunsHandlesDockerServiceUpdateAndPMGDefaults(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)

	serviceRes := DockerServiceResourceID("dh-pend-2", "svc-1", "api")
	serviceRes2 := DockerServiceResourceID("dh-pend-2", "svc-2", "worker")
	containerRes := DockerContainerResourceID("dh-pend-2", "cid-1", "web")
	pmgID := "pmg-pend-1"

	seedPendingDiscreteRun(m, serviceRes, "docker-service", canonicalServiceGapSpecID(serviceRes), now)
	seedPendingDiscreteRun(m, serviceRes2, "docker-service", canonicalDiscreteStateSpecID(serviceRes2, "update-state"), now)
	seedPendingDiscreteRun(m, containerRes, "app-container", containerRes+"-image-update", now)

	pmgSpecs := []string{
		pmgID + "-queue-total",
		pmgID + "-queue-deferred",
		pmgID + "-queue-hold",
		pmgID + "-oldest-message",
		pmgID + "-node1-queue-total",
		pmgID + "-node1-queue-deferred",
		pmgID + "-node1-queue-hold",
		pmgID + "-node1-oldest-message",
		pmgID + "-quarantine-spam",
		pmgID + "-quarantine-virus",
		pmgID + "-anomaly-spamIn",
	}
	for _, specID := range pmgSpecs {
		seedPendingDiscreteRun(m, pmgID, "pmg", specID, now)
	}

	// Turn off Docker services, Docker image updates, and PMG queue/age/absolute
	// quarantine defaults while keeping PMG quarantine growth enabled.
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.DisableAllDockerServices = true
	cfg.DockerDefaults.UpdateAlertDelayHours = -1
	cfg.PMGDefaults.QueueTotalWarning = 0
	cfg.PMGDefaults.QueueTotalCritical = 0
	cfg.PMGDefaults.DeferredQueueWarn = 0
	cfg.PMGDefaults.DeferredQueueCritical = 0
	cfg.PMGDefaults.HoldQueueWarn = 0
	cfg.PMGDefaults.HoldQueueCritical = 0
	cfg.PMGDefaults.OldestMessageWarnMins = 0
	cfg.PMGDefaults.OldestMessageCritMins = 0
	cfg.PMGDefaults.QuarantineSpamWarn = 0
	cfg.PMGDefaults.QuarantineSpamCritical = 0
	cfg.PMGDefaults.QuarantineVirusWarn = 0
	cfg.PMGDefaults.QuarantineVirusCritical = 0
	cfg.PMGDefaults.QuarantineGrowthWarnPct = 50
	cfg.PMGDefaults.QuarantineGrowthWarnMin = 10
	m.UpdateConfig(cfg)

	if hasReducerIncident(m, serviceRes, canonicalServiceGapSpecID(serviceRes)) {
		t.Error("expected pending Docker service-gap run to be dropped when DisableAllDockerServices is true")
	}
	if hasReducerIncident(m, serviceRes2, canonicalDiscreteStateSpecID(serviceRes2, "update-state")) {
		t.Error("expected pending Docker service update-state run to be dropped when DisableAllDockerServices is true")
	}
	if hasReducerIncident(m, containerRes, containerRes+"-image-update") {
		t.Error("expected pending Docker image-update run to be dropped when UpdateAlertDelayHours < 0")
	}
	for _, specID := range pmgSpecs[:8] {
		if hasReducerIncident(m, pmgID, specID) {
			t.Errorf("expected pending PMG run %q to be dropped when its PMGDefaults threshold is disabled", specID)
		}
	}
	// Quarantine growth is still active, so pending quarantine runs must stay.
	if !hasReducerIncident(m, pmgID, pmgID+"-quarantine-spam") {
		t.Error("expected pending PMG quarantine-spam run to survive while quarantine growth threshold is still enabled")
	}
	if !hasReducerIncident(m, pmgID, pmgID+"-quarantine-virus") {
		t.Error("expected pending PMG quarantine-virus run to survive while quarantine growth threshold is still enabled")
	}
	if !hasReducerIncident(m, pmgID, pmgID+"-anomaly-spamIn") {
		t.Error("expected unrelated pending PMG anomaly run to survive queue/quarantine disables")
	}

	// Now disable quarantine growth as well: both quarantine pending runs must drop.
	cfg = m.GetConfig()
	cfg.PMGDefaults.QuarantineGrowthWarnPct = 0
	cfg.PMGDefaults.QuarantineGrowthWarnMin = 0
	cfg.PMGDefaults.QuarantineGrowthCritPct = 0
	cfg.PMGDefaults.QuarantineGrowthCritMin = 0
	m.UpdateConfig(cfg)

	if hasReducerIncident(m, pmgID, pmgID+"-quarantine-spam") {
		t.Error("expected pending PMG quarantine-spam run to drop once both absolute and growth thresholds are disabled")
	}
	if hasReducerIncident(m, pmgID, pmgID+"-quarantine-virus") {
		t.Error("expected pending PMG quarantine-virus run to drop once both absolute and growth thresholds are disabled")
	}
	if !hasReducerIncident(m, pmgID, pmgID+"-anomaly-spamIn") {
		t.Error("expected unrelated pending PMG anomaly run to survive quarantine growth disable")
	}
}

func TestEvaluateDockerServiceForgetsPendingRunsOnDisableAndRecovery(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	hostID := "dh-svc-pend"
	serviceRes := DockerServiceResourceID(hostID, "svc-1", "api")
	gapSpec := canonicalServiceGapSpecID(serviceRes)
	updateSpec := canonicalDiscreteStateSpecID(serviceRes, "update-state")

	cases := []struct {
		name      string
		configure func(*Manager, *models.DockerHost)
		expectGap bool
		expectUpd bool
	}{
		{
			name: "DisableAllDockerServices forgets both service pending runs",
			configure: func(m *Manager, host *models.DockerHost) {
				m.mu.Lock()
				m.config.DisableAllDockerServices = true
				m.mu.Unlock()
				host.Services[0].DesiredTasks = 2
				host.Services[0].RunningTasks = 0
			},
		},
		{
			name: "per-service override Disabled forgets both service pending runs",
			configure: func(m *Manager, host *models.DockerHost) {
				m.mu.Lock()
				m.config.Overrides[serviceRes] = ThresholdConfig{Disabled: true}
				m.mu.Unlock()
				host.Services[0].DesiredTasks = 2
				host.Services[0].RunningTasks = 0
			},
		},
		{
			name: "zero DesiredTasks forgets both service pending runs",
			configure: func(_ *Manager, host *models.DockerHost) {
				host.Services[0].DesiredTasks = 0
				host.Services[0].RunningTasks = 0
			},
		},
		{
			name: "healthy tasks and clean update state forget both service pending runs",
			configure: func(_ *Manager, host *models.DockerHost) {
				host.Services[0].DesiredTasks = 2
				host.Services[0].RunningTasks = 2
				host.Services[0].UpdateStatus = nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			cfg := m.GetConfig()
			cfg.Enabled = true
			m.UpdateConfig(cfg)

			seedPendingDiscreteRun(m, serviceRes, "docker-service", gapSpec, now)
			seedPendingDiscreteRun(m, serviceRes, "docker-service", updateSpec, now)

			host := models.DockerHost{
				ID:          hostID,
				DisplayName: "swarm-1",
				Hostname:    "swarm-1",
				Services: []models.DockerService{{
					ID:           "svc-1",
					Name:         "api",
					DesiredTasks: 2,
					RunningTasks: 2,
				}},
			}
			tc.configure(m, &host)
			m.CheckDockerHost(host)

			if got := hasReducerIncident(m, serviceRes, gapSpec); got != tc.expectGap {
				t.Errorf("service-gap pending incident = %v, want %v", got, tc.expectGap)
			}
			if got := hasReducerIncident(m, serviceRes, updateSpec); got != tc.expectUpd {
				t.Errorf("update-state pending incident = %v, want %v", got, tc.expectUpd)
			}
		})
	}
}

func TestDockerContainerClearAndDisablePathsForgetAllStatefulPendingRuns(t *testing.T) {
	t.Parallel()

	t.Run("clearDockerContainerAlerts forgets all container stateful and metric pending runs", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)

		hostID := "dh-cont-clear"
		resID := DockerContainerResourceID(hostID, "cid-1", "worker")

		m.mu.Lock()
		for _, metric := range []string{"cpu", "memory", "disk"} {
			m.core.ApplyMetric(reducer.MetricSignal{
				ResourceID:   resID,
				ResourceType: "app-container",
				Key:          canonicalMetricSpecID(resID, metric),
				Metric:       metric,
				Value:        95,
				ObservedAt:   now,
			}, reducer.MetricRule{Trigger: 80, Clear: 70, DelaySeconds: 60})
		}
		m.mu.Unlock()

		statefulSpecs := []string{
			canonicalDiscreteStateSpecID(resID, "runtime-state"),
			resID + "-health",
			resID + "-restart-loop",
			resID + "-oom-kill",
			resID + "-memory-limit",
			resID + "-image-update",
		}
		for _, specID := range statefulSpecs {
			seedPendingDiscreteRun(m, resID, "app-container", specID, now)
		}

		// Trigger clearDockerContainerAlerts via per-container override Disabled.
		m.mu.Lock()
		m.config.Enabled = true
		m.config.Overrides[dockerContainerOverrideKey(hostID, "worker")] = ThresholdConfig{Disabled: true}
		m.mu.Unlock()

		m.CheckDockerHost(models.DockerHost{
			ID:          hostID,
			DisplayName: "docker-clear",
			Hostname:    "docker-clear",
			Containers: []models.DockerContainer{{
				ID:    "cid-1",
				Name:  "/worker",
				State: "running",
			}},
		})

		for _, metric := range []string{"cpu", "memory", "disk"} {
			if hasReducerIncident(m, resID, canonicalMetricSpecID(resID, metric)) {
				t.Errorf("expected metric %q pending run to be forgotten", metric)
			}
		}
		for _, specID := range statefulSpecs {
			if hasReducerIncident(m, resID, specID) {
				t.Errorf("expected stateful spec %q pending run to be forgotten", specID)
			}
		}
	})

	t.Run("individual container checks forget pending runs on recovery/disable and honor policyNow", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		var clockUnixNano atomic.Int64
		start := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
		clockUnixNano.Store(start.UnixNano())
		m.mu.Lock()
		m.now = func() time.Time { return time.Unix(0, clockUnixNano.Load()).UTC() }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.DockerDefaults.RestartCount = 3
		cfg.DockerDefaults.RestartWindow = 600
		cfg.DockerDefaults.MemoryWarnPct = 0
		cfg.DockerDefaults.MemoryCriticalPct = 0
		cfg.DockerDefaults.UpdateAlertDelayHours = -1
		m.UpdateConfig(cfg)

		hostID := "dh-cont-indiv"
		resID := DockerContainerResourceID(hostID, "cid-2", "app")

		for _, suffix := range []string{"-health", "-restart-loop", "-oom-kill", "-memory-limit", "-image-update"} {
			seedPendingDiscreteRun(m, resID, "app-container", resID+suffix, start)
		}

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "docker-indiv",
			Hostname:    "docker-indiv",
			Containers: []models.DockerContainer{{
				ID:           "cid-2",
				Name:         "/app",
				State:        "running",
				Health:       "healthy",
				MemoryLimit:  1024 * 1024 * 1024,
				MemoryUsage:  950 * 1024 * 1024,
				RestartCount: 0,
				UpdateStatus: &models.DockerContainerUpdateStatus{
					UpdateAvailable: true,
					CurrentDigest:   "sha256:a",
					LatestDigest:    "sha256:b",
				},
			}},
		}
		// Poll 1: seeds restart tracking, clears health/oom/memory-limit/image-update pending runs.
		m.CheckDockerHost(host)

		for _, suffix := range []string{"-health", "-oom-kill", "-memory-limit", "-image-update"} {
			if hasReducerIncident(m, resID, resID+suffix) {
				t.Errorf("expected %q pending run to be forgotten", suffix)
			}
		}

		// Advance injected policy clock past RestartWindow (600s) with 0 restarts:
		// sawWholeWindow becomes true deterministically via m.policyNow() and clears
		// the pending -restart-loop run without any wall-clock sleep.
		clockUnixNano.Store(start.Add(601 * time.Second).UnixNano())
		m.CheckDockerHost(host)

		if hasReducerIncident(m, resID, resID+"-restart-loop") {
			t.Error("expected -restart-loop pending run to be forgotten once RestartWindow elapsed on policyNow clock")
		}
	})
}

func TestCheckPMGShortCircuitsForgetPendingRuns(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.PMGDefaults.QueueTotalWarning = 100
	cfg.PMGDefaults.QueueTotalCritical = 200
	cfg.PMGDefaults.DeferredQueueWarn = 50
	cfg.PMGDefaults.DeferredQueueCritical = 100
	cfg.PMGDefaults.HoldQueueWarn = 20
	cfg.PMGDefaults.HoldQueueCritical = 40
	cfg.PMGDefaults.OldestMessageWarnMins = 30
	cfg.PMGDefaults.OldestMessageCritMins = 60
	m.UpdateConfig(cfg)

	pmgID := "pmg-short-1"
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	specs := []string{
		pmgID + "-oldest-message",
		pmgID + "-mx1-queue-total",
		pmgID + "-mx1-queue-deferred",
		pmgID + "-mx1-queue-hold",
		pmgID + "-mx1-oldest-message",
	}
	for _, specID := range specs {
		seedPendingDiscreteRun(m, pmgID, "pmg", specID, now)
	}

	m.CheckPMG(models.PMGInstance{
		ID:     pmgID,
		Name:   "pmg-main",
		Host:   "pmg.local",
		Status: "online",
		Nodes: []models.PMGNodeStatus{{
			Name: "mx1",
			QueueStatus: &models.PMGQueueStatus{
				Total:     1,
				Deferred:  0,
				Hold:      0,
				OldestAge: 0,
			},
		}},
	})

	for _, specID := range specs {
		if hasReducerIncident(m, pmgID, specID) {
			t.Errorf("expected PMG pending run %q to be forgotten after healthy below-threshold poll", specID)
		}
	}
}
