package api

import (
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func newReloadTestMonitor(t *testing.T) *monitoring.Monitor {
	t.Helper()
	monitor, err := monitoring.New(&config.Config{DataPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(monitor.Stop)
	return monitor
}

// Adding a node or changing the polling interval replaces the monitor. Without
// these hooks the new one sends no alerts to the phone, has no alert analysed
// and treats external probes as unlicensed until Pulse restarts.
func TestReloadedMonitorKeepsPushAnalysisAndLicense(t *testing.T) {
	t.Setenv("PULSE_DEV_DISABLE_BACKGROUND_AI", "")
	router := newTestRouter(t, &config.Config{DataPath: t.TempDir()}, newReloadTestMonitor(t), nil, nil, func() error { return nil }, "test")
	router.WireAlertTriggeredAI()

	reloaded := newReloadTestMonitor(t)
	router.SetMonitor(reloaded)
	for _, hook := range []string{"alertPushCallback", "alertTriggeredAICallback", "licenseChecker"} {
		if reflect.ValueOf(reloaded).Elem().FieldByName(hook).IsNil() {
			t.Errorf("the reloaded monitor has no %s", hook)
		}
	}
}

func TestMonitorReadersDoNotRaceWithAReload(t *testing.T) {
	first, second := newReloadTestMonitor(t), newReloadTestMonitor(t)
	router := newTestRouter(t, &config.Config{DataPath: t.TempDir()}, first, nil, nil, func() error { return nil }, "test")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			router.SetMonitor(second)
			router.SetMonitor(first)
		}
	}()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		router.resolveMonitorForOrg("default")
		router.defaultUnifiedResourceProvider()
		router.tenantMonitorAndReadState(t.Context())
		router.monitorsAnything(t.Context())
	}
}
