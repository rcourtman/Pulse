package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func reportCluster(t *testing.T, m *Monitor, token *config.APITokenRecord) {
	t.Helper()
	_, err := m.ApplyKubernetesReport(agentsk8s.Report{
		Agent:   agentsk8s.AgentInfo{ID: "agent-c1", IntervalSeconds: 30},
		Cluster: agentsk8s.ClusterInfo{ID: "c1", Name: "prod"},
		Nodes:   []agentsk8s.Node{{UID: "u1", Name: "k3s", MachineID: "m1", Ready: true}},
	}, token)
	if err != nil {
		t.Fatal(err)
	}
}

// watch runs the monitor's agent checks every ten seconds from one time to another.
func watch(m *Monitor, from, to time.Time) {
	for now := from; !now.After(to); now = now.Add(10 * time.Second) {
		m.evaluateKubernetesAgents(now)
		m.evaluateHostAgents(now)
	}
}

func openOfflineAlerts(m *Monitor) (cluster, host int) {
	for _, alert := range m.alertManager.GetActiveAlerts() {
		switch alert.Type {
		case "offline":
			cluster++
		case alerts.HostOfflineAlertType:
			host++
		}
	}
	return cluster, host
}

func TestSilentClusterAlertsAcrossRestart(t *testing.T) {
	token := &config.APITokenRecord{ID: "token-c1"}
	dir := t.TempDir()
	m := restartedMonitor(t, dir, token)
	reportCluster(t, m, token)
	start := time.Now()
	watch(m, start, start.Add(2*time.Minute))
	if cluster, _ := openOfflineAlerts(m); cluster != 0 {
		t.Fatal("alerted within the reporting window")
	}
	watch(m, start.Add(2*time.Minute), start.Add(3*time.Minute))
	if cluster, _ := openOfflineAlerts(m); cluster != 1 {
		t.Fatalf("%d alerts for a silent cluster, want 1", cluster)
	}

	// Pulse was down. Its own absence is no silence of the cluster's.
	restart := func(at time.Time) *Monitor {
		m := restartedMonitor(t, dir, token)
		m.startTime = at
		return m
	}
	later := start.Add(time.Hour)
	m = restart(later)
	watch(m, later, later.Add(2*time.Minute))
	if cluster, _ := openOfflineAlerts(m); cluster != 0 {
		t.Fatal("alerted before the cluster had a chance to report")
	}
	watch(m, later.Add(2*time.Minute), later.Add(3*time.Minute))
	if cluster, _ := openOfflineAlerts(m); cluster != 1 {
		t.Fatalf("%d alerts for a cluster that never reported, want 1", cluster)
	}

	// Nobody can remove a cluster that isn't listed, so it isn't awaited forever.
	later = start.Add(unreportedDockerHostRetention + time.Hour)
	m = restart(later)
	watch(m, later, later.Add(5*time.Minute))
	if cluster, _ := openOfflineAlerts(m); cluster != 0 {
		t.Fatal("still waiting for a cluster gone for over a month")
	}
}

func TestClusterThatIsGoneOnPurposeStaysQuiet(t *testing.T) {
	for name, leave := range map[string]func(*Monitor) error{
		"removed":           func(m *Monitor) error { _, err := m.RemoveKubernetesCluster("c1"); return err },
		"being uninstalled": func(m *Monitor) error { _, err := m.MarkKubernetesClusterPendingUninstall("c1"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			token := &config.APITokenRecord{ID: "token-c1"}
			dir := t.TempDir()
			m := restartedMonitor(t, dir, token)
			reportCluster(t, m, token)
			start := time.Now()
			watch(m, start, start.Add(3*time.Minute))
			if cluster, _ := openOfflineAlerts(m); cluster != 1 {
				t.Fatalf("%d alerts, want 1", cluster)
			}
			if err := leave(m); err != nil {
				t.Fatal(err)
			}
			if cluster, _ := openOfflineAlerts(m); cluster != 0 {
				t.Fatal("still open")
			}
			watch(m, start.Add(3*time.Minute), start.Add(6*time.Minute))
			after := restartedMonitor(t, dir, token)
			watch(after, start.Add(10*time.Minute), start.Add(15*time.Minute))
			for _, m := range []*Monitor{m, after} {
				if cluster, _ := openOfflineAlerts(m); cluster != 0 {
					t.Fatal("raised again")
				}
			}
		})
	}
}

func TestClusterSilentWithItsMachineAlertsOnce(t *testing.T) {
	for name, test := range map[string]struct {
		machineID string
		agentID   string
		quietFor  time.Duration // how long before the cluster the machine went quiet
		clusters  int
	}{
		"node's machine":                 {machineID: "m1"},
		"machine outside the cluster":    {machineID: "other", agentID: "agent-c1"},
		"unrelated machine":              {machineID: "other", clusters: 1},
		"node's machine was gone before": {machineID: "m1", quietFor: time.Hour, clusters: 1},
	} {
		t.Run(name, func(t *testing.T) {
			token := &config.APITokenRecord{ID: "token-c1"}
			dir := t.TempDir()
			m := restartedMonitor(t, dir, token)
			m.hostContinuityStore = config.NewHostContinuityStore(dir, nil)
			start := time.Now()
			host := models.Host{
				ID: "h1", Hostname: "box", MachineID: test.machineID, TokenID: "token-c1",
				Status: "online", IntervalSeconds: 30, LastSeen: start.Add(-test.quietFor),
			}
			m.state.UpsertHost(host)
			if err := m.hostContinuityStore.Upsert(config.HostContinuityEntry{
				HostID: "h1", Hostname: "box", MachineID: test.machineID, TokenID: "token-c1", AgentReportedID: test.agentID,
				LastSeen: host.LastSeen, IntervalSeconds: 30,
			}); err != nil {
				t.Fatal(err)
			}
			reportCluster(t, m, token)
			watch(m, start, start.Add(6*time.Minute))
			if cluster, machine := openOfflineAlerts(m); cluster != test.clusters || machine != 1 {
				t.Fatalf("%d cluster and %d machine alerts, want %d and 1", cluster, machine, test.clusters)
			}

			// The same outage seen only after a restart.
			later := start.Add(time.Hour)
			m = restartedMonitor(t, dir, token)
			m.hostContinuityStore = config.NewHostContinuityStore(dir, nil)
			m.startTime = later
			watch(m, later, later.Add(6*time.Minute))
			if cluster, machine := openOfflineAlerts(m); cluster != test.clusters || machine != 1 {
				t.Fatalf("after a restart: %d cluster and %d machine alerts, want %d and 1", cluster, machine, test.clusters)
			}
		})
	}
}
