package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// An agent stopped right before the clock was set back by six hours. It was
// shown as online for those six hours.
func TestAgentThatStopsBeforeTheClockIsSetBackGoesOffline(t *testing.T) {
	monitor := &Monitor{
		state: models.NewState(), alertManager: alerts.NewManager(), config: &config.Config{},
		hostTokenBindings: make(map[string]string),
	}
	t.Cleanup(func() { monitor.alertManager.Stop() })
	now := time.Now()
	monitor.state.UpsertHost(models.Host{
		ID: "host", Hostname: "host", Status: "online", IntervalSeconds: 30, LastSeen: now.Add(6 * time.Hour),
	})
	status := func() string { return monitor.state.GetHosts()[0].Status }

	monitor.evaluateAgentReports(now)
	if got := status(); got != "online" {
		t.Fatalf("status = %q right after the correction, want online", got)
	}
	monitor.evaluateAgentReports(now.Add(hostAgentHealthWindow(30) + time.Second))
	if got := status(); got != "offline" {
		t.Errorf("status = %q after the usual wait, want offline", got)
	}
}
