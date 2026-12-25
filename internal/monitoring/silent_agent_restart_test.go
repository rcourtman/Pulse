package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Pulse restarts while a linked agent has been silent for days and one of its
// alerts is still open. The node's own reading may not send the problem again.
func TestRestartKeepsTheAlertOfALongSilentAgent(t *testing.T) {
	t.Parallel()
	for name, silentFor := range map[string]time.Duration{"two days": 48 * time.Hour, "four days": 96 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			before := alerts.NewManagerWithDataDir(dataDir)
			alertConfig := before.GetConfig()
			alertConfig.Enabled = true
			alertConfig.TimeThresholds = map[string]int{}
			alertConfig.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
			before.UpdateConfig(alertConfig)
			lastSeen := time.Now().UTC().Add(-silentFor)
			before.CheckHost(models.Host{ID: "box", Hostname: "box", DisplayName: "box", Status: "online", LinkedNodeID: "pve-box", CPUUsage: 95, LastSeen: lastSeen})
			if err := before.SaveActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			before.Stop()
			manager := alerts.NewManagerWithDataDir(dataDir)
			t.Cleanup(manager.Stop)
			manager.UpdateConfig(alertConfig)

			continuity := config.NewHostContinuityStore(t.TempDir(), nil)
			for _, id := range []string{"box", "long-gone"} {
				if err := continuity.Upsert(config.HostContinuityEntry{HostID: id, Hostname: id, Platform: "linux", LinkedNodeID: "pve-box", LastSeen: lastSeen}); err != nil {
					t.Fatal(err)
				}
			}
			monitor := &Monitor{state: models.NewState(), alertManager: manager, hostContinuityStore: continuity, startTime: time.Now().Add(-time.Hour)}
			monitor.expectSilentHostAgents()
			for range 4 {
				manager.CheckNode(models.Node{ID: "pve-box", Name: "box", Instance: "pve", Status: "online", ConnectionHealth: "healthy", CPU: 0.95})
				monitor.evaluateHostAgents(time.Now())
			}

			cpu, offline := 0, 0
			for _, alert := range manager.GetActiveAlerts() {
				switch {
				case alert.Type == "cpu":
					cpu++
				case alert.Type == alerts.HostOfflineAlertType && alert.ResourceID == "agent:box":
					offline++
				case silentFor > hostContinuityRetention:
					t.Errorf("an agent without an open alert came back: %s", alert.ID)
				}
			}
			if cpu != 1 || offline != 1 {
				t.Fatalf("%d CPU and %d offline alerts, want one of each", cpu, offline)
			}
		})
	}
}
