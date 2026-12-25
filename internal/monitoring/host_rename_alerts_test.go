package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type hostRenameFixture struct {
	*Monitor
	token *config.APITokenRecord
}

func newHostRenameFixture(t *testing.T) *hostRenameFixture {
	t.Helper()
	m := newTestMonitor(t)
	m.hostTokenBindings = make(map[string]string)
	alertConfig := m.alertManager.GetConfig()
	alertConfig.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
	alertConfig.MetricEvaluationWindows = map[string]map[string]int{"all": {"cpu": 0}}
	m.alertManager.UpdateConfig(alertConfig)
	return &hostRenameFixture{Monitor: m, token: &config.APITokenRecord{ID: "token-rename", Name: "agent"}}
}

func (f *hostRenameFixture) report(t *testing.T, hostname string, cpu float64) models.Host {
	t.Helper()
	report := issue1667Report(hostname, time.Now().UTC())
	report.Metrics.CPUUsagePercent = cpu
	host, err := f.ApplyHostReport(report, f.token)
	if err != nil {
		t.Fatal(err)
	}
	return host
}

// age moves everything known about reports back in time.
func (f *hostRenameFixture) age(by time.Duration) {
	for _, host := range f.state.GetHosts() {
		host.LastSeen = host.LastSeen.Add(-by)
		f.state.UpsertHost(host)
	}
	f.mu.Lock()
	for id, fork := range f.hostForks {
		fork.since = fork.since.Add(-by)
		f.hostForks[id] = fork
	}
	f.mu.Unlock()
}

func (f *hostRenameFixture) alertsByType(kind string) (found []alerts.Alert) {
	for _, alert := range f.alertManager.GetActiveAlerts() {
		if alert.Type == kind {
			found = append(found, alert)
		}
	}
	return found
}

func TestRenamedMachineKeepsItsAlert(t *testing.T) {
	f := newHostRenameFixture(t)
	original := f.report(t, "alpha", 95)
	opened := f.alertsByType("cpu")
	if len(opened) != 1 {
		t.Fatalf("setup: %+v", f.alertManager.GetActiveAlerts())
	}

	// The agent restarts under the new name and reports every 30 seconds for
	// twelve minutes, while the old name's lease runs out.
	for range 24 {
		f.report(t, "beta", 95)
		f.evaluateHostAgents(time.Now())
		active := f.alertManager.GetActiveAlerts()
		if len(active) != 1 || active[0].ID != opened[0].ID || !active[0].StartTime.Equal(opened[0].StartTime) {
			t.Fatalf("alerts during the rename = %+v, want only the first one", active)
		}
		f.age(30 * time.Second)
	}
	if hosts := f.state.GetHosts(); len(hosts) != 1 || hosts[0].ID != original.ID || hosts[0].Hostname != "beta" {
		t.Fatalf("hosts = %+v, want one with the old identity and the new name", hosts)
	}
	if closed := f.alertManager.GetRecentlyResolved(); len(closed) != 0 {
		t.Fatalf("closed during the rename: %+v", closed)
	}
	if got := f.alertsByType("cpu")[0].ResourceName; got != "beta" {
		t.Fatalf("alert names %q, want beta", got)
	}
}

func TestRenamedMachineStillAlertsBeforeItsRecordsMerge(t *testing.T) {
	f := newHostRenameFixture(t)
	f.report(t, "alpha", 5)
	f.report(t, "beta", 95)
	if got := f.alertsByType("cpu"); len(got) != 0 {
		t.Fatalf("alert before the old name missed a report: %+v", got)
	}
	f.age(2 * time.Minute)
	f.report(t, "beta", 95)
	if got := f.alertsByType("cpu"); len(got) != 1 {
		t.Fatalf("problem on the renamed machine raised %d alerts, want 1", len(got))
	}
}

func TestClonedMachinesKeepTheirOwnAlerts(t *testing.T) {
	f := newHostRenameFixture(t)
	first := f.report(t, "alpha", 5)
	var second models.Host
	for range 8 {
		second = f.report(t, "beta", 95)
		f.report(t, "alpha", 5)
		f.evaluateHostAgents(time.Now())
		f.age(30 * time.Second)
	}
	if second.ID == first.ID {
		t.Fatal("two reporting machines share one record")
	}
	if got := f.alertsByType("cpu"); len(got) != 1 || got[0].ResourceName != "beta" {
		t.Fatalf("cpu alerts = %+v, want one for beta", got)
	}

	// The first one dies. That is an outage, not a rename.
	for range 30 {
		f.report(t, "beta", 95)
		f.evaluateHostAgents(time.Now())
		f.age(30 * time.Second)
	}
	if got := f.alertsByType("host-offline"); len(got) != 1 || got[0].ResourceName != "alpha" {
		t.Fatalf("offline alerts = %+v, want one for alpha", got)
	}
	if hosts := f.state.GetHosts(); len(hosts) != 2 {
		t.Fatalf("%d records, want both machines", len(hosts))
	}
}
