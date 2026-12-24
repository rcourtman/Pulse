package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// After a restart Pulse knows no Docker host until its agent reports, and a dead
// agent never does. That is not a removal, so nothing may close until the host
// is removed.
func TestRestartKeepsAlertsOfADockerHostThatHasNotReported(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	started := time.Now()
	host := models.DockerHost{ID: "vm", Hostname: "vm", DisplayName: "vm", Status: "online",
		Containers: []models.DockerContainer{{ID: "aaa", Name: "web", State: "running", Health: "unhealthy", StartedAt: &started}}}
	start := func() (*Monitor, *[]alerts.Alert) {
		m := &Monitor{state: models.NewState(), alertManager: alerts.NewManagerWithDataDir(dir)}
		t.Cleanup(m.alertManager.Stop)
		resolved := &[]alerts.Alert{}
		m.alertManager.SetResolvedAlertCallback(func(r *alerts.ResolvedAlert) { *resolved = append(*resolved, *r.Alert) })
		return m, resolved
	}

	before, _ := start()
	before.state.UpsertDockerHost(host)
	before.alertManager.CheckDockerHost(host)
	for range 3 {
		before.alertManager.HandleDockerHostOffline(host)
	}
	assertAlertResources(t, "before the restart", before, "docker:vm", "docker:vm/aaa")
	before.alertManager.Stop()

	after, resolved := start()
	after.SyncAlertState()
	assertAlertResources(t, "after the restart", after, "docker:vm", "docker:vm/aaa")
	if len(*resolved) != 0 {
		t.Fatalf("the restart sent recoveries: %+v", *resolved)
	}

	// The machine can still be removed although it never reported again.
	after.state.AddRemovedHostAgent(models.RemovedHostAgent{ID: "vm", RemovedAt: time.Now()})
	after.SyncAlertState()
	assertAlertResources(t, "after the machine was removed", after)
	if len(*resolved) != 2 || (*resolved)[0].Resolution == nil {
		t.Fatalf("closes = %+v, want 2 that are not recoveries", *resolved)
	}
}
