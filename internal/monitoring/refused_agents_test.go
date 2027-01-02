package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A suspended organization's agents are silent because Pulse refuses them.
func TestRefusedAgentsDoNotRaiseOfflineAlerts(t *testing.T) {
	refused := true
	monitor := &Monitor{
		state:               models.NewState(),
		alertManager:        alerts.NewManagerWithDataDir(t.TempDir()),
		hostTokenBindings:   make(map[string]string),
		config:              &config.Config{},
		agentReportsRefused: func() bool { return refused },
	}
	t.Cleanup(func() { monitor.alertManager.Stop() })

	start := time.Now()
	lastSeen := start.Add(-time.Hour)
	monitor.state.UpsertHost(models.Host{ID: "host", Hostname: "pve1", Status: "online", IntervalSeconds: 10, LastSeen: lastSeen})
	monitor.state.UpsertDockerHost(models.DockerHost{ID: "docker", Hostname: "docker01", Status: "online", IntervalSeconds: 10, LastSeen: lastSeen})
	tick := func(now time.Time) int {
		for i := range 4 {
			at := now.Add(time.Duration(i) * time.Second)
			monitor.noteRefusedAgents(at)
			monitor.evaluateDockerAgents(at)
			monitor.evaluateHostAgents(at)
		}
		return len(monitor.alertManager.GetActiveAlerts())
	}

	if open := tick(start); open != 0 {
		t.Fatalf("suspended organization has %d offline alerts, want none", open)
	}
	refused = false
	if open := tick(start.Add(30 * time.Second)); open != 0 {
		t.Fatalf("organization has %d offline alerts just after its suspension ended, want none", open)
	}
	if hosts := monitor.state.GetSnapshot().Hosts; len(hosts) != 1 || hosts[0].Status != "offline" {
		t.Fatalf("silent host is not shown as offline: %+v", hosts)
	}
	// Agents that stay away after the suspension are really offline.
	if open := tick(start.Add(10 * time.Minute)); open != 2 {
		t.Fatalf("%d offline alerts for agents that did not come back, want 2", open)
	}
}
