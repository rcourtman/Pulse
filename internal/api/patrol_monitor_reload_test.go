package api

import (
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

// Adding a node or changing the polling interval replaces the monitor. Patrol's
// trends, forecasts, incidents and learned patterns must move to the new one,
// also when that happens while Patrol is still being set up.
func TestPatrolIntelligenceFollowsAMonitorReload(t *testing.T) {
	for name, reloadFirst := range map[string]bool{"after Patrol started": false, "while Patrol starts": true} {
		t.Run(name, func(t *testing.T) {
			newMonitor := func() *monitoring.Monitor {
				monitor, err := monitoring.New(&config.Config{DataPath: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(monitor.Stop)
				return monitor
			}
			cfg := &config.Config{DataPath: t.TempDir()}
			aiCfg := config.NewDefaultAIConfig()
			aiCfg.Enabled = true
			aiCfg.Model, aiCfg.PatrolModel = "ollama:llama3", "ollama:llama3"
			aiCfg.OllamaBaseURL = "http://127.0.0.1:9"
			if err := config.NewConfigPersistence(cfg.DataPath).SaveAIConfig(*aiCfg); err != nil {
				t.Fatal(err)
			}
			first, second := newMonitor(), newMonitor()
			router := newTestRouter(t, cfg, first, nil, nil, func() error { return nil }, "test")
			t.Cleanup(router.ShutdownAIIntelligence)

			if reloadFirst {
				// Patrol's start has read the old monitor by now.
				router.configureMonitorDependencies(second)
			}
			router.StartPatrol(t.Context())
			if !reloadFirst {
				router.configureMonitorDependencies(second)
			}
			// Handing over the same monitor again must not count alerts twice.
			router.configureMonitorDependencies(second)

			if router.aiSettingsHandler.GetIncidentStoreForOrg("default") != second.GetIncidentStore() {
				t.Error("incidents still come from the old monitor")
			}
			now := time.Now()
			for i := range 5 {
				second.GetMetricsHistory().AddGuestMetric("vm-1", "cpu", float64(10+i), now.Add(time.Duration(i-5)*time.Minute))
			}
			if _, err := router.aiSettingsHandler.GetForecastServiceForOrg("default").Forecast("vm-1", "vm-1", "cpu", time.Hour, 90); err != nil {
				t.Errorf("forecasts do not see the new monitor's metrics: %v", err)
			}
			patrol := router.aiSettingsHandler.GetAIService(t.Context()).GetPatrolService()
			if got := len(patrol.GetMetricsHistoryProvider().GetGuestMetrics("vm-1", "cpu", time.Hour)); got != 5 {
				t.Errorf("Patrol sees %d readings of the new monitor, want 5", got)
			}

			learned := func() int {
				return reflect.ValueOf(patrol.GetCorrelationDetector()).Elem().FieldByName("events").Len()
			}
			before, fired := learned(), 0
			unsubscribe := second.GetAlertManager().SubscribeAlertFiringCallback(func(*alerts.Alert) { fired++ })
			defer unsubscribe()
			second.GetAlertManager().CheckDockerHost(models.DockerHost{
				ID: "docker01", DisplayName: "docker01", Hostname: "docker01.lan",
				Containers: []models.DockerContainer{{ID: "gitea-1", Name: "gitea", State: "running", Status: "Up 10 minutes", Health: "unhealthy"}},
			})
			if got := learned() - before; fired != 1 || got != 1 {
				t.Errorf("Patrol learned from %d of %d alerts, want 1 of 1", got, fired)
			}
		})
	}
}
