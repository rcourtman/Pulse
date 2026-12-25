package alerts

import (
	"testing"
	"time"
)

func openKubernetesAlert(t *testing.T, m *Manager, id, typeKey, cluster string) {
	t.Helper()
	m.CheckUnifiedResource(&UnifiedResourceInput{
		ID: id, Type: typeKey, Name: id, Node: cluster, Instance: cluster, Status: "online",
		CPU: &UnifiedResourceMetric{Value: 99, Percent: 99}, Memory: &UnifiedResourceMetric{Value: 99, Percent: 99},
	})
	if len(kubernetesAlertsOf(m, id)) == 0 {
		t.Fatalf("no alert for %s, active %+v", id, m.GetActiveAlerts())
	}
}

func kubernetesAlertsOf(m *Manager, id string) []Alert {
	var found []Alert
	for _, alert := range m.GetActiveAlerts() {
		if alert.ResourceID == id {
			found = append(found, alert)
		}
	}
	return found
}

func kubernetesTestManager(t *testing.T) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.UpdateConfig(unifiedEvalBaseConfig())
	return m
}

func TestKubernetesAlertClosesWhenItsObjectIsGone(t *testing.T) {
	now := time.Now()
	report := func(n int) KubernetesClusterReport {
		return KubernetesClusterReport{Name: "prod", ObservedAt: now.Add(time.Duration(n) * time.Minute), PodsComplete: true, NodesComplete: true}
	}
	pass := func(m *Manager, r KubernetesClusterReport, resources map[string]string) {
		m.ReconcileKubernetesAlerts(KubernetesInventory{Resources: resources, Clusters: map[string]KubernetesClusterReport{"c1": r}})
	}
	const pod, node = "pod-1", "k8s-node-1"
	open := func(t *testing.T) *Manager {
		m := kubernetesTestManager(t)
		openKubernetesAlert(t, m, pod, "pod", "prod")
		openKubernetesAlert(t, m, node, "k8s-node", "prod")
		pass(m, report(0), map[string]string{pod: "c1", node: "c1"})
		return m
	}

	t.Run("three reports without it", func(t *testing.T) {
		m := open(t)
		pass(m, report(1), nil)
		// Publications without a new report are not evidence.
		for range 5 {
			pass(m, report(1), nil)
		}
		pass(m, report(2), nil)
		if len(kubernetesAlertsOf(m, pod)) == 0 || len(kubernetesAlertsOf(m, node)) == 0 {
			t.Fatal("closed after two reports")
		}
		pass(m, report(3), nil)
		if left := m.GetActiveAlerts(); len(left) != 0 {
			t.Fatalf("still open: %+v", left)
		}
		for _, resolved := range m.GetRecentlyResolved() {
			if resolved.Resolution == nil || resolved.Resolution.Reason != string(AlertResolutionKubernetesGone) {
				t.Fatalf("resolution = %+v, want %s", resolved.Resolution, AlertResolutionKubernetesGone)
			}
		}
	})

	t.Run("incomplete lists prove nothing", func(t *testing.T) {
		m := open(t)
		for i := 1; i <= 6; i++ {
			r := report(i)
			r.PodsComplete, r.NodesComplete = false, false
			pass(m, r, nil)
		}
		// Neither does a report nobody knows the completeness of.
		pass(m, report(7), nil)
		pass(m, report(8), nil)
		pass(m, KubernetesClusterReport{Name: "prod", PodsComplete: true, NodesComplete: true}, nil)
		if len(kubernetesAlertsOf(m, pod)) == 0 || len(kubernetesAlertsOf(m, node)) == 0 {
			t.Fatal("closed without evidence")
		}
		pass(m, report(9), nil)
		if left := m.GetActiveAlerts(); len(left) != 0 {
			t.Fatalf("still open: %+v", left)
		}
	})

	t.Run("a returning object starts over", func(t *testing.T) {
		m := open(t)
		pass(m, report(1), nil)
		pass(m, report(2), nil)
		pass(m, report(3), map[string]string{pod: "c1", node: "c1"})
		pass(m, report(4), nil)
		pass(m, report(5), nil)
		if len(kubernetesAlertsOf(m, pod)) == 0 {
			t.Fatal("closed although it came back")
		}
	})
}

func TestKubernetesAlertsCloseWithTheirCluster(t *testing.T) {
	m := kubernetesTestManager(t)
	openKubernetesAlert(t, m, "pod-1", "pod", "prod")
	openKubernetesAlert(t, m, "pod-2", "pod", "stage")
	both := map[string]KubernetesClusterReport{"c1": {Name: "prod"}, "c2": {Name: "stage"}}
	m.ReconcileKubernetesAlerts(KubernetesInventory{Resources: map[string]string{"pod-1": "c1", "pod-2": "c2"}, Clusters: both})

	// After a restart no cluster has reported yet.
	m.ReconcileKubernetesAlerts(KubernetesInventory{})
	if got := len(m.GetActiveAlerts()); got == 0 {
		t.Fatal("alerts closed because no cluster reported yet")
	}

	m.ReconcileKubernetesAlerts(KubernetesInventory{Removed: map[string]string{"c1": "prod"}})
	if len(kubernetesAlertsOf(m, "pod-1")) != 0 || len(kubernetesAlertsOf(m, "pod-2")) == 0 {
		t.Fatalf("after removing prod: %+v", m.GetActiveAlerts())
	}

	// An alert an older version saved knows only the name of its cluster.
	openKubernetesAlert(t, m, "pod-3", "pod", "twin")
	m.ReconcileKubernetesAlerts(KubernetesInventory{
		Clusters: map[string]KubernetesClusterReport{"c4": {Name: "twin"}},
		Removed:  map[string]string{"c3": "twin"},
	})
	if len(kubernetesAlertsOf(m, "pod-3")) == 0 {
		t.Fatal("closed although a reporting cluster has the same name")
	}
	m.ReconcileKubernetesAlerts(KubernetesInventory{Removed: map[string]string{"c3": "twin"}})
	if len(kubernetesAlertsOf(m, "pod-3")) != 0 {
		t.Fatal("alert of the removed cluster is still open")
	}
}
