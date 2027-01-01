package alerts

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type nodeReadyScenario struct {
	m       *Manager
	host    *models.Host
	cluster models.KubernetesCluster
	// silent keeps the cluster's last report instead of sending a new one.
	silent bool
}

func newNodeReadyScenario(t *testing.T, agent bool) *nodeReadyScenario {
	s := &nodeReadyScenario{m: kubernetesTestManager(t), cluster: models.KubernetesCluster{
		ID: "c1", Name: "prod", Status: "online", IntervalSeconds: 30,
		Nodes: []models.KubernetesNode{{UID: "u1", Name: "worker-3", MachineID: "m1", Ready: true}, {UID: "u2", Name: "worker-4", MachineID: "m2", Ready: true}},
	}}
	if agent {
		s.host = &models.Host{ID: "h1", Hostname: "worker-3", MachineID: "m1", Status: "online", IntervalSeconds: 30}
	}
	return s
}

// run publishes every 10 seconds, as the poll loop does.
func (s *nodeReadyScenario) run(d time.Duration) []Alert {
	for range int(d / (10 * time.Second)) {
		time.Sleep(10 * time.Second)
		now := time.Now()
		snapshot := models.StateSnapshot{}
		if s.host != nil {
			s.host.LastSeen = now
			snapshot.Hosts = []models.Host{*s.host}
		}
		inventory := KubernetesInventory{Resources: map[string]string{}, Clusters: map[string]KubernetesClusterReport{}}
		if s.cluster.ID != "" {
			if !s.silent {
				s.cluster.LastSeen = now
			}
			snapshot.KubernetesClusters = []models.KubernetesCluster{s.cluster}
			inventory.Clusters["c1"] = KubernetesClusterReport{Name: "prod", ObservedAt: s.cluster.LastSeen, NodesComplete: true, PodsComplete: true}
		}
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(snapshot)
		registry.MarkStale(now, nil)
		resources := registry.List()
		for _, resource := range resources {
			if resource.Kubernetes != nil {
				inventory.Resources[resource.ID] = resource.Kubernetes.ClusterID
			}
		}
		s.m.ReconcileKubernetesAlerts(inventory)
		s.m.SyncUnifiedResourceIncidents(resources)
	}
	var found []Alert
	for _, alert := range s.m.GetActiveAlerts() {
		if alertMetadataString(&alert, "incidentCode") == unifiedresources.KubernetesNodeNotReadyIncidentCode {
			found = append(found, alert)
		}
	}
	return found
}

func TestNodeThatStaysNotReadyAlerts(t *testing.T) {
	for name, agent := range map[string]bool{"agent still answers": true, "no agent": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newNodeReadyScenario(t, agent)
				defer s.m.Stop()
				node := &s.cluster.Nodes[0]
				s.run(time.Minute)

				// A reboot is over before anybody needs to hear of it.
				node.Ready = false
				if got := s.run(4 * time.Minute); len(got) != 0 {
					t.Fatalf("alerted during a short outage: %+v", got)
				}
				node.Ready = true
				s.run(time.Minute)
				node.Ready = false
				if got := s.run(4 * time.Minute); len(got) != 0 {
					t.Fatalf("two short outages counted as one: %+v", got)
				}

				got := s.run(2 * time.Minute)
				if len(got) != 1 || got[0].Level != AlertLevelWarning || got[0].Message != "Kubernetes says node worker-3 isn't ready" || got[0].Instance != "prod" {
					t.Fatalf("alerts = %+v", got)
				}
				if since := time.Since(got[0].StartTime); since < 5*time.Minute {
					t.Fatalf("started %s ago, want when the node stopped being ready", since)
				}

				// Cordoning a broken node doesn't repair it, and neither does silence.
				node.Unschedulable = true
				if got := s.run(time.Minute); len(got) != 1 {
					t.Fatalf("closed by a cordon: %+v", got)
				}
				s.silent = true
				if got := s.run(20 * time.Minute); len(got) != 1 {
					t.Fatalf("closed while the cluster was silent: %+v", got)
				}
				s.silent = false

				node.Ready = true
				if got := s.run(time.Minute); len(got) != 0 {
					t.Fatalf("still open once ready: %+v", got)
				}
			})
		})
	}
}

func TestNodeNotReadyStaysQuiet(t *testing.T) {
	for name, explain := range map[string]func(*nodeReadyScenario){
		"cordoned":       func(s *nodeReadyScenario) { s.cluster.Nodes[0].Unschedulable = true },
		"cluster silent": func(s *nodeReadyScenario) { s.cluster.LastSeen, s.silent = time.Now(), true },
		"agent quiet too": func(s *nodeReadyScenario) {
			for range 3 {
				s.m.HandleHostOffline(*s.host)
			}
		},
		"Kubernetes alerts off": func(s *nodeReadyScenario) {
			config := s.m.GetConfig()
			config.DisableAllKubernetes = true
			s.m.UpdateConfig(config)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newNodeReadyScenario(t, true)
				defer s.m.Stop()
				s.cluster.Nodes[0].Ready = false
				explain(s)
				if got := s.run(20 * time.Minute); len(got) != 0 {
					t.Fatalf("alerts = %+v", got)
				}
			})
		})
	}
}

func TestNodeNotReadyAlertWaitsForItsCluster(t *testing.T) {
	for name, agent := range map[string]bool{"agent": true, "no agent": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newNodeReadyScenario(t, agent)
				defer s.m.Stop()
				s.cluster.Nodes[0].Ready = false
				if got := s.run(6 * time.Minute); len(got) != 1 {
					t.Fatalf("alerts = %+v", got)
				}

				// After a restart the machine's agent can report before the cluster's.
				cluster := s.cluster
				s.cluster = models.KubernetesCluster{}
				if got := s.run(20 * time.Minute); len(got) != 1 {
					t.Fatalf("closed without word from the cluster: %+v", got)
				}

				// The node left the cluster and the machine stayed.
				s.cluster = cluster
				s.cluster.Nodes = cluster.Nodes[1:]
				if got := s.run(time.Minute); len(got) != 0 {
					t.Fatalf("still open for a node that is gone: %+v", got)
				}
			})
		})
	}
}

func TestNodeUnderPressureAlertsUntilItEnds(t *testing.T) {
	for name, agent := range map[string]bool{"with an agent": true, "no agent": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newNodeReadyScenario(t, agent)
				defer s.m.Stop()
				s.run(time.Minute)
				s.cluster.Nodes[0].Pressure = []string{"disk", "memory"}
				s.run(time.Minute)
				alerts := s.m.GetActiveAlerts()
				if len(alerts) != 1 || alerts[0].Level != AlertLevelWarning ||
					alerts[0].Message != "Kubernetes says node worker-3 is short of disk space and memory" {
					t.Fatalf("alerts = %+v", alerts)
				}
				s.cluster.Nodes[0].Pressure = nil
				s.run(time.Minute)
				if alerts := s.m.GetActiveAlerts(); len(alerts) != 0 {
					t.Fatalf("alerts after the pressure ended = %+v", alerts)
				}
			})
		})
	}
}
