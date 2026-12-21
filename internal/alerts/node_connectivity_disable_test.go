package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func nodeConnectivityTestSample(id string, online bool, cpu, mem, disk, temp float64) models.Node {
	status := "online"
	if !online {
		status = "offline"
	}
	return models.Node{
		ID:       id,
		Name:     "pve1",
		Instance: "homelab",
		Status:   status,
		CPU:      cpu / 100.0,
		Memory:   models.Memory{Total: 1000, Used: int64(mem * 10), Usage: mem},
		Disk:     models.Disk{Total: 1000, Used: int64(disk * 10), Usage: disk},
		Temperature: &models.Temperature{
			Available:  true,
			CPUPackage: temp,
		},
	}
}

// Disabling node offline/connectivity alerts — either globally or per-node —
// must only suppress node connectivity alerts. Online nodes must still evaluate
// CPU, memory, disk, and temperature thresholds, and going offline must still
// clear stale node metric alerts.
func TestCheckNodeEvaluatesMetricsWhenOfflineAlertsDisabled(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		configure func(*Manager, string)
	}{
		{
			name: "global DisableAllNodesOffline",
			configure: func(m *Manager, _ string) {
				m.config.DisableAllNodesOffline = true
			},
		},
		{
			name: "per-node DisableConnectivity override",
			configure: func(m *Manager, nodeID string) {
				m.config.Overrides[nodeID] = ThresholdConfig{DisableConnectivity: true}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			const nodeID = "homelab-pve1"
			m.mu.Lock()
			m.config.NodeDefaults = ThresholdConfig{
				CPU:         &HysteresisThreshold{Trigger: 80, Clear: 70},
				Memory:      &HysteresisThreshold{Trigger: 85, Clear: 75},
				Disk:        &HysteresisThreshold{Trigger: 80, Clear: 70},
				Temperature: &HysteresisThreshold{Trigger: 80, Clear: 75},
			}
			m.config.MetricTimeThresholds = map[string]map[string]int{
				"all": {"cpu": 0, "memory": 0, "disk": 0, "temperature": 0},
			}
			m.config.MinimumDelta = 0
			tc.configure(m, nodeID)
			m.mu.Unlock()

			// Online node exceeding all thresholds must raise all four metric alerts.
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 95, 95, 95, 90))
			for _, metric := range []string{"cpu", "memory", "disk", "temperature"} {
				testRequireActiveAlert(t, m, canonicalMetricStateID(nodeID, metric))
			}
			assertAlertMissing(t, m, canonicalConnectivityStateID(nodeID))

			// Offline node must not raise a connectivity alert, and must still clear
			// stale resource alerts so they do not linger while unreachable.
			clock.advance(30 * time.Second)
			for range 4 {
				m.CheckNode(nodeConnectivityTestSample(nodeID, false, 0, 0, 0, 0))
				clock.advance(10 * time.Second)
			}
			assertAlertMissing(t, m, canonicalConnectivityStateID(nodeID))
			for _, metric := range []string{"cpu", "memory", "disk", "temperature"} {
				assertAlertMissing(t, m, canonicalMetricStateID(nodeID, metric))
			}

			// Returning online breaching again raises them, and healthy readings
			// recover them normally.
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 95, 95, 95, 90))
			for _, metric := range []string{"cpu", "memory", "disk", "temperature"} {
				testRequireActiveAlert(t, m, canonicalMetricStateID(nodeID, metric))
			}
			clock.advance(30 * time.Second)
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 20, 20, 20, 45))
			clock.advance(5 * time.Minute)
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 20, 20, 20, 45))
			for _, metric := range []string{"cpu", "memory", "disk", "temperature"} {
				assertAlertMissing(t, m, canonicalMetricStateID(nodeID, metric))
			}
		})
	}
}

// Disabling connectivity alerts while an offline confirmation run is still
// pending (fewer than 3 confirmations) must drop that pending tracking so
// re-enabling connectivity alerts later requires a full confirmation run.
func TestCheckNodeDisableConnectivityClearsPendingOfflineConfirmations(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	const nodeID = "homelab-pve-pending"
	offline := nodeConnectivityTestSample(nodeID, false, 0, 0, 0, 0)

	// Two offline observations: pending confirmation, not yet active.
	m.CheckNode(offline)
	m.CheckNode(offline)
	assertAlertMissing(t, m, canonicalConnectivityStateID(nodeID))
	m.mu.RLock()
	if got := testCoreConfirmations(m, nodeID, canonicalConnectivitySpecID(nodeID)); got != 2 {
		m.mu.RUnlock()
		t.Fatalf("expected 2 pending offline confirmations, got %d", got)
	}
	m.mu.RUnlock()

	// Disable connectivity alerts and run CheckNode; pending confirmation must clear.
	m.mu.Lock()
	m.config.Overrides[nodeID] = ThresholdConfig{DisableConnectivity: true}
	m.mu.Unlock()
	m.CheckNode(offline)

	m.mu.RLock()
	if testCoreHasIncident(m, nodeID, canonicalConnectivitySpecID(nodeID)) {
		m.mu.RUnlock()
		t.Fatal("expected pending offline confirmation to be cleared when DisableConnectivity is true")
	}
	m.mu.RUnlock()

	// Re-enable connectivity alerts: two more offline ticks must not fire yet.
	m.mu.Lock()
	delete(m.config.Overrides, nodeID)
	m.mu.Unlock()
	m.CheckNode(offline)
	m.CheckNode(offline)
	assertAlertMissing(t, m, canonicalConnectivityStateID(nodeID))
	m.CheckNode(offline)
	testRequireActiveAlert(t, m, canonicalConnectivityStateID(nodeID))
}

// Going offline interrupts pending sustained-for metric runs so the silence
// cannot push wall time past the configured delay on the first report back.
func TestCheckNodeOfflineDropsPendingMetricSustainedRuns(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	const nodeID = "homelab-pve-sustained"
	m.mu.Lock()
	m.config.NodeDefaults = ThresholdConfig{
		CPU:         &HysteresisThreshold{Trigger: 80, Clear: 70},
		Temperature: &HysteresisThreshold{Trigger: 80, Clear: 75},
	}
	m.config.MetricTimeThresholds = map[string]map[string]int{
		"all": {"cpu": 120, "temperature": 120},
	}
	m.mu.Unlock()

	cpuID := canonicalMetricStateID(nodeID, "cpu")
	tempID := canonicalMetricStateID(nodeID, "temperature")

	// Start pending warning-level sustained-for runs while online (85°C is below
	// the 90°C critical escalation that bypasses delay for temperature).
	m.CheckNode(nodeConnectivityTestSample(nodeID, true, 85, 20, 20, 85))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, tempID)

	// Node goes offline for 10 minutes.
	clock.advance(10 * time.Minute)
	m.CheckNode(nodeConnectivityTestSample(nodeID, false, 0, 0, 0, 0))

	// First breaching sample after returning online must start fresh runs.
	clock.advance(30 * time.Second)
	m.CheckNode(nodeConnectivityTestSample(nodeID, true, 85, 20, 20, 85))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, tempID)

	clock.advance(119 * time.Second)
	m.CheckNode(nodeConnectivityTestSample(nodeID, true, 85, 20, 20, 85))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, tempID)

	clock.advance(time.Second)
	m.CheckNode(nodeConnectivityTestSample(nodeID, true, 85, 20, 20, 85))
	testRequireActiveAlert(t, m, cpuID)
	testRequireActiveAlert(t, m, tempID)
}
