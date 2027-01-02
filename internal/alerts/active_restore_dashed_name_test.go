package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A node "pve-1" of the connection "homelab" has the ID "homelab-pve-1", which
// looks like a guest ID of old versions. A restart must not rename it.
func TestRestartKeepsAlertsOfNodesAndPBSWithNumberedNames(t *testing.T) {
	for name, tc := range map[string]struct {
		resourceID string
		check      func(m *Manager, usage float64)
	}{
		"node": {"homelab-pve-1", func(m *Manager, usage float64) {
			m.CheckNode(models.Node{ID: "homelab-pve-1", Name: "pve-1", Instance: "homelab", Status: "online",
				ConnectionHealth: "healthy", CPU: usage / 100, LastSeen: time.Now()})
		}},
		"PBS": {"pbs-backup-1", func(m *Manager, usage float64) {
			m.CheckPBS(models.PBSInstance{ID: "pbs-backup-1", Name: "backup-1", Host: "https://10.0.0.5:8007", Status: "online",
				ConnectionHealth: "healthy", CPU: usage, LastSeen: time.Now()})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			start := func() *Manager {
				m := NewManagerWithDataDir(dataDir)
				t.Cleanup(m.Stop)
				cfg := m.GetConfig()
				cfg.Enabled = true
				cfg.NodeDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
				cfg.PBSDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
				m.UpdateConfig(cfg)
				m.mu.Lock()
				m.config.TimeThresholds = map[string]int{}
				m.config.MetricTimeThresholds = nil
				m.mu.Unlock()
				return m
			}
			before := start()
			tc.check(before, 95)
			opened := before.GetActiveAlerts()
			if len(opened) != 1 || opened[0].ResourceID != tc.resourceID {
				t.Fatalf("alerts before the restart: %+v", opened)
			}
			if err := before.SaveActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			before.Stop()

			after := start()
			if err := after.LoadActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			tc.check(after, 95)
			for _, alert := range after.GetActiveAlerts() {
				if alert.ID != opened[0].ID || !alert.StartTime.Equal(opened[0].StartTime) {
					t.Errorf("after the restart: alert %q started %s, want only %q started %s", alert.ID, alert.StartTime, opened[0].ID, opened[0].StartTime)
				}
			}
			tc.check(after, 10)
			if left := after.GetActiveAlerts(); len(left) != 0 {
				t.Errorf("still open after recovery: %q", left[0].ID)
			}
		})
	}
}
