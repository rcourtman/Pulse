package monitoring

import (
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Removing a server in Settings saves the config and rebuilds the monitor,
// which restores the active alerts. A removed server is never polled again, so
// its offline alerts must not come back.
func TestRemovedServerDoesNotLeaveItsOfflineAlert(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	start := func(pbsNames, pmgNames []string) *Monitor {
		t.Helper()
		cfg := &config.Config{DataPath: dir}
		for _, name := range pbsNames {
			cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{Name: name})
		}
		for _, name := range pmgNames {
			cfg.PMGInstances = append(cfg.PMGInstances, config.PMGInstance{Name: name})
		}
		monitor, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return monitor
	}
	alerting := func(m *Monitor) []string {
		var ids []string
		for _, alert := range m.alertManager.GetActiveAlerts() {
			ids = append(ids, alert.ResourceID)
		}
		slices.Sort(ids)
		return ids
	}

	before := start([]string{"kept", "old"}, []string{"oldmail"})
	for range 3 {
		for _, name := range []string{"kept", "old"} {
			before.alertManager.CheckPBS(models.PBSInstance{ID: PBSMonitorResourceID(name), Name: name, Status: "offline"})
			before.alertManager.CheckConnection(alerts.ConnectionSnapshot{
				ID: "pbs:" + name, Name: name, Type: alerts.ConnectionTypePBS, Enabled: true, State: alerts.ConnectionStateUnreachable,
			})
		}
		before.alertManager.CheckPMG(models.PMGInstance{ID: PMGMonitorResourceID("oldmail"), Name: "oldmail", Status: "offline"})
	}
	if got, want := alerting(before), []string{"pbs-kept", "pbs-old", "pbs:kept", "pbs:old", "pmg-oldmail"}; !slices.Equal(got, want) {
		t.Fatalf("offline servers: alerts = %v, want %v", got, want)
	}
	before.Stop()

	after := start([]string{"kept"}, nil)
	defer after.Stop()
	if got, want := alerting(after), []string{"pbs-kept", "pbs:kept"}; !slices.Equal(got, want) {
		t.Fatalf("after removing old and oldmail: alerts = %v, want %v", got, want)
	}
}
