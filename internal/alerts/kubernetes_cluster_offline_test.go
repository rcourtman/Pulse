package alerts

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

var silentProd = SilentKubernetesCluster{ID: "c1", Name: "prod"}

func clusterOfflineAlerts(m *Manager) []Alert {
	return kubernetesAlertsOf(m, KubernetesClusterResourceID("c1"))
}

func passes(n int, pass func()) {
	for range n {
		pass()
		time.Sleep(10 * time.Second)
	}
}

func TestClusterThatStopsReportingAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := kubernetesTestManager(t)
		defer m.Stop()
		silent := func() { m.HandleKubernetesClusterOffline(silentProd) }
		passes(2, silent)
		m.HandleKubernetesClusterOnline("c1")
		passes(2, silent)
		if got := clusterOfflineAlerts(m); len(got) != 0 {
			t.Fatalf("two short silences counted as one: %+v", got)
		}
		passes(1, silent)
		got := clusterOfflineAlerts(m)
		if len(got) != 1 || got[0].Level != AlertLevelCritical || got[0].Type != "offline" || got[0].ResourceName != "prod" ||
			got[0].Message != "Kubernetes cluster 'prod' stopped reporting" || quietHoursCategoryForAlert(&got[0]) != "offline" {
			t.Fatalf("alerts = %+v", got)
		}

		// The reference is the resource's ID, which links and overrides use.
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{{ID: "c1", Name: "prod"}}})
		if _, found := registry.Get(got[0].ResourceID); !found {
			t.Fatalf("no resource %s", got[0].ResourceID)
		}

		// A poll of Proxmox nodes doesn't know the cluster, and days of silence
		// are no reason to close its alert.
		m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
		for range 3 * 24 {
			silent()
			m.Cleanup(24 * time.Hour)
			time.Sleep(time.Hour)
		}
		if got := clusterOfflineAlerts(m); len(got) != 1 {
			t.Fatalf("closed while silent: %+v", got)
		}
		m.HandleKubernetesClusterOnline("c1")
		if got := clusterOfflineAlerts(m); len(got) != 0 {
			t.Fatalf("still open: %+v", got)
		}
		if resolved := m.GetRecentlyResolved(); len(resolved) != 1 || resolved[0].Resolution != nil {
			t.Fatalf("resolved = %+v, want one recovery", resolved)
		}
	})
}

func TestSilentClusterRaisesNoSecondAlertForItsMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := kubernetesTestManager(t)
		defer m.Stop()
		host := models.Host{ID: "h1", Hostname: "k3s", DisplayName: "k3s"}
		cluster := silentProd
		cluster.HostAgents = []string{"h1"}

		cluster.HostAgentsPending = true
		passes(5, func() { m.HandleKubernetesClusterOffline(cluster) })
		cluster.HostAgentsPending = false
		passes(20, func() {
			m.HandleHostOffline(host)
			m.HandleKubernetesClusterOffline(cluster)
		})
		if got := clusterOfflineAlerts(m); len(got) != 0 {
			t.Fatalf("second alert for one outage: %+v", got)
		}

		// The machine returned and the cluster didn't.
		m.HandleHostOnline(host)
		passes(3, func() { m.HandleKubernetesClusterOffline(cluster) })
		if got := clusterOfflineAlerts(m); len(got) != 1 {
			t.Fatalf("alerts = %+v, want the cluster's own", got)
		}
		// A later outage of the machine doesn't close it.
		passes(5, func() {
			m.HandleHostOffline(host)
			m.HandleKubernetesClusterOffline(cluster)
		})
		if got := clusterOfflineAlerts(m); len(got) != 1 {
			t.Fatalf("closed by the machine's alert: %+v", got)
		}
	})
}

func TestMachineWithOfflineAlertsOffDoesNotHideItsCluster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := kubernetesTestManager(t)
		defer m.Stop()
		config := m.GetConfig()
		config.DisableAllAgentsOffline = true
		m.UpdateConfig(config)
		cluster := silentProd
		cluster.HostAgents = []string{"h1"}
		passes(3, func() {
			m.HandleHostOffline(models.Host{ID: "h1", Hostname: "k3s"})
			m.HandleKubernetesClusterOffline(cluster)
		})
		if got := clusterOfflineAlerts(m); len(got) != 1 {
			t.Fatalf("alerts = %+v", got)
		}
	})
}

func TestClusterOfflineAlertFollowsSettings(t *testing.T) {
	override := func(threshold ThresholdConfig) func(*AlertConfig) {
		return func(config *AlertConfig) {
			config.Overrides = map[string]ThresholdConfig{KubernetesClusterResourceID("c1"): threshold}
		}
	}
	for name, test := range map[string]struct {
		change    func(*AlertConfig)
		closesPod bool
	}{
		"offline alerts off":             {change: func(c *AlertConfig) { c.DisableAllKubernetesOffline = true }},
		"Kubernetes alerts off":          {change: func(c *AlertConfig) { c.DisableAllKubernetes = true }, closesPod: true},
		"this cluster's offline off":     {change: override(ThresholdConfig{DisableConnectivity: true})},
		"this cluster's alerts disabled": {change: override(ThresholdConfig{Disabled: true})},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := kubernetesTestManager(t)
				defer m.Stop()
				openKubernetesAlert(t, m, "pod-1", "pod", "prod")
				silent := func() { m.HandleKubernetesClusterOffline(silentProd) }
				passes(3, silent)
				if got := clusterOfflineAlerts(m); len(got) != 1 {
					t.Fatalf("alerts = %+v", got)
				}
				config := m.GetConfig()
				test.change(&config)
				m.UpdateConfig(config)
				if got := clusterOfflineAlerts(m); len(got) != 0 {
					t.Fatalf("saving left it open: %+v", got)
				}
				passes(5, silent)
				if got := clusterOfflineAlerts(m); len(got) != 0 {
					t.Fatalf("raised while off: %+v", got)
				}
				if open := len(kubernetesAlertsOf(m, "pod-1")) > 0; open == test.closesPod {
					t.Fatalf("pod alert open = %v", open)
				}
			})
		})
	}
}

func TestSilentClusterKeepsAlertsOfItsObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := kubernetesTestManager(t)
		defer m.Stop()
		openKubernetesAlert(t, m, "pod-1", "pod", "prod")
		m.ReconcileKubernetesAlerts(KubernetesInventory{Resources: map[string]string{"pod-1": "c1"}})
		for range 3 * 24 {
			m.HandleKubernetesClusterOffline(silentProd)
			m.Cleanup(24 * time.Hour)
			time.Sleep(time.Hour)
		}
		if got := kubernetesAlertsOf(m, "pod-1"); len(got) == 0 {
			t.Fatal("the pod's alert closed while its cluster was silent")
		}
	})
}

func TestUnwatchedClusterClosesWithoutRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := kubernetesTestManager(t)
		defer m.Stop()
		passes(3, func() { m.HandleKubernetesClusterOffline(silentProd) })
		m.HandleKubernetesClusterUnwatched("c1", AlertResolutionKubernetesClusterRemoved)
		if got := clusterOfflineAlerts(m); len(got) != 0 {
			t.Fatalf("still open: %+v", got)
		}
		resolved := m.GetRecentlyResolved()
		if len(resolved) != 1 || resolved[0].Resolution == nil {
			t.Fatalf("resolved = %+v, want a close that is no recovery", resolved)
		}
	})
}
