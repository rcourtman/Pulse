package server

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func TestNilMonitorBuildFrontendStateDoesNotPanic(t *testing.T) {
	t.Parallel()

	var nilMonitor *monitoring.Monitor
	if state := nilMonitor.BuildFrontendState(); state.ActiveAlerts == nil || state.Metrics == nil {
		t.Fatal("expected normalized empty frontend state from nil Monitor.BuildFrontendState")
	}
	if state := nilMonitor.BuildBroadcastFrontendState(); state.ActiveAlerts == nil || state.Metrics == nil {
		t.Fatal("expected normalized empty frontend state from nil Monitor.BuildBroadcastFrontendState")
	}
}
