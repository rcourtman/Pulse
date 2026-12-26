package monitoring

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Pulse restarts while a Docker host is silent. Nothing in the new process
// knows the host until it reports, and its alerts may not close meanwhile.
func TestRestartKeepsTheAlertsOfASilentDockerHost(t *testing.T) {
	host := models.DockerHost{ID: "vm", AgentID: "vm-agent", Hostname: "vm", DisplayName: "vm", Status: "online", Containers: []models.DockerContainer{
		{ID: "abc", Name: "web", State: "running", Status: "Up", Health: "unhealthy"},
	}}
	for name, test := range map[string]struct {
		change         func(*testing.T, *Monitor)
		open           int
		lastReceivedAt time.Duration
	}{
		"silent": {open: 2},
		"silent for good": {
			// Start two hours before the 30-day retention limit so the
			// 60-hour run crosses unreportedDockerHostRetention without
			// simulating 32 full days of unrelated background alert ticks.
			lastReceivedAt: -(unreportedDockerHostRetention - 2*time.Hour),
		},
		"removed": {change: func(t *testing.T, m *Monitor) { removeSilentDockerHost(t, m, "vm") }},
		"its agent removed": {change: func(_ *testing.T, m *Monitor) {
			m.removeDockerHostsForHostAgent("vm-agent-host", models.Host{ID: "vm"}, config.HostContinuityEntry{}, nil, false, time.Now())
		}},
		"reinstalled": {change: func(_ *testing.T, m *Monitor) {
			m.state.UpsertDockerHost(models.DockerHost{ID: "vm-new", Hostname: "vm", Status: "online", LastSeen: time.Now().Add(1000 * time.Hour)})
		}},
		"unknown to Pulse": {change: func(_ *testing.T, m *Monitor) { m.dockerReportOrderStore = config.NewDockerReportOrderStore("", nil) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dataDir, storeDir := t.TempDir(), t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				before := alerts.NewManagerWithDataDir(dataDir)
				alertConfig := before.GetConfig()
				alertConfig.Enabled = true
				before.UpdateConfig(alertConfig)
				for range 3 {
					before.CheckDockerHost(host)
				}
				for range 3 {
					before.HandleDockerHostOffline(host)
				}
				if open := len(before.GetActiveAlerts()); open != 2 {
					t.Fatalf("%d alerts before the restart, want the container's and the host's", open)
				}
				before.Stop()

				manager := alerts.NewManagerWithDataDir(dataDir)
				defer manager.Stop()
				manager.UpdateConfig(alertConfig)
				orders := config.NewDockerReportOrderStore(storeDir, nil)
				lastReceived := time.Now().Add(test.lastReceivedAt)
				if err := orders.Upsert(config.DockerReportOrderEntry{HostID: "vm", ObservedAt: lastReceived, LastReceivedAt: lastReceived}); err != nil {
					t.Fatal(err)
				}
				monitor := &Monitor{state: models.NewState(), alertManager: manager, dockerReportOrderStore: orders, startTime: time.Now()}
				if test.change != nil {
					test.change(t, monitor)
				}
				for hour := 1; hour <= 60; hour++ {
					time.Sleep(time.Hour)
					monitor.evaluateDockerAgents(time.Now())
					if test.lastReceivedAt < 0 && hour == 2 {
						if open := manager.GetActiveAlerts(); len(open) != 2 {
							t.Fatalf("%d alerts open before retention limit expired, want 2: %v", len(open), open)
						}
					}
				}
				if open := manager.GetActiveAlerts(); len(open) != test.open {
					t.Fatalf("%d alerts open after the silence, want %d: %v", len(open), test.open, open)
				}
			})
		})
	}
}

func removeSilentDockerHost(t *testing.T, m *Monitor, id string) {
	t.Helper()
	if _, err := m.RemoveDockerHost(id); err != nil {
		t.Fatal(err)
	}
}
