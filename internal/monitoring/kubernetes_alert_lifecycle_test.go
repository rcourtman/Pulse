package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestKubernetesPodAlertClosesAfterThePodLeavesItsCluster(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() { mustSetMockEnabled(t, previous) })

	for _, tc := range []struct {
		name      string
		truncated bool
		pods      int
		remove    bool
		wantOpen  bool
	}{
		{name: "pod deleted"},
		{name: "list cut off", truncated: true, wantOpen: true},
		{name: "older agent at its limit", pods: kubernetesDefaultPodLimit, wantOpen: true},
		{name: "cluster removed", truncated: true, remove: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestMonitor(t)
			m.kubernetesTokenBindings = map[string]string{}
			m.removedKubernetesClusters = map[string]time.Time{}
			config := m.alertManager.GetConfig()
			config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "memory": 0}}
			m.alertManager.UpdateConfig(config)

			publish := func() {
				registry := unifiedresources.NewRegistry(nil)
				registry.IngestSnapshot(models.StateSnapshot{KubernetesClusters: m.state.GetKubernetesClusters()})
				m.syncUnifiedResourceAlertsToState(registry.List(), m.mockModeFence.begin())
			}
			node := agentsk8s.Node{UID: "n", Name: "n1", Ready: true,
				Capacity:    agentsk8s.NodeResources{CPUCores: 4, MemoryBytes: 1 << 30},
				Allocatable: agentsk8s.NodeResources{CPUCores: 4, MemoryBytes: 1 << 30}}
			apply := func(truncated bool, pods ...agentsk8s.Pod) {
				if _, err := m.ApplyKubernetesReport(agentsk8s.Report{
					Agent: agentsk8s.AgentInfo{ID: "ka", IntervalSeconds: 30}, Cluster: agentsk8s.ClusterInfo{ID: "kc", Name: "prod"},
					Nodes: []agentsk8s.Node{node}, Pods: pods, PodsTruncated: truncated, Timestamp: time.Now(),
				}, nil); err != nil {
					t.Fatal(err)
				}
				publish()
			}
			podAlerts := func() (n int) {
				for _, alert := range m.alertManager.GetActiveAlerts() {
					if alert.ResourceName == "api-1" {
						n++
					}
				}
				return n
			}

			apply(false, agentsk8s.Pod{UID: "p1", Name: "api-1", Namespace: "default", NodeName: "n1", Phase: "Running",
				Usage: &agentsk8s.PodUsage{MemoryBytes: 1<<30 - 1<<20}})
			if podAlerts() == 0 {
				t.Fatalf("no pod alert, active %+v", m.alertManager.GetActiveAlerts())
			}
			others := make([]agentsk8s.Pod, tc.pods)
			for i := range others {
				id := "o" + time.Duration(i).String()
				others[i] = agentsk8s.Pod{UID: id, Name: id, Namespace: "default", NodeName: "n1", Phase: "Running"}
			}
			for range 4 {
				apply(tc.truncated, others...)
			}
			if tc.remove {
				if _, err := m.RemoveKubernetesCluster("kc"); err != nil {
					t.Fatal(err)
				}
				publish()
			}
			if open := podAlerts() > 0; open != tc.wantOpen {
				t.Fatalf("pod alert open = %v, want %v", open, tc.wantOpen)
			}
		})
	}
}
