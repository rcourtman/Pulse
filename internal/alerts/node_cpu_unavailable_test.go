package alerts

import (
	"testing"
	"time"
)

// Proxmox can list a node without any CPU reading. That is not a node that
// went idle, so it must not resolve an open CPU alert.
func TestCheckNodeKeepsCPUAlertWithoutCPUReading(t *testing.T) {
	m, clock := newMetricStatusTestManager(t)
	const nodeID = "homelab-pve1"
	m.mu.Lock()
	m.config.NodeDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	m.CheckNode(nodeConnectivityTestSample(nodeID, true, 95, 20, 20, 45))
	testRequireActiveAlert(t, m, canonicalMetricStateID(nodeID, "cpu"))

	unread := nodeConnectivityTestSample(nodeID, true, 0, 20, 20, 45)
	unread.CPUUnavailable = true
	for range 3 {
		clock.advance(5 * time.Minute)
		m.CheckNode(unread)
	}
	testRequireActiveAlert(t, m, canonicalMetricStateID(nodeID, "cpu"))

	m.mu.Lock()
	m.config.NodeDefaults.CPU = nil
	m.mu.Unlock()
	m.CheckNode(unread)
	assertAlertMissing(t, m, canonicalMetricStateID(nodeID, "cpu"))
}
