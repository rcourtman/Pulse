package unifiedresources

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestKubernetesNodeReadinessShowsOnTheMachineItRunsOn(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name          string
		agent, ready  bool
		clusterSilent time.Duration
		want          ResourceStatus
		incidents     int
	}{
		{name: "not ready, agent answers", agent: true, want: StatusWarning, incidents: 1},
		{name: "not ready, no agent", want: StatusOffline, incidents: 1},
		{name: "ready, agent answers", agent: true, ready: true, want: StatusOnline},
		// An old report no longer says anything about the machine.
		{name: "cluster silent, agent answers", agent: true, clusterSilent: time.Hour, want: StatusOnline, incidents: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{{
				ID: "c1", Name: "prod", Status: "online", LastSeen: now.Add(-tc.clusterSilent), IntervalSeconds: 30,
				Nodes: []models.KubernetesNode{{UID: "u1", Name: "worker-3", MachineID: "m1", Ready: tc.ready}},
				Pods:  []models.KubernetesPod{{UID: "p1", Name: "api", Namespace: "default", NodeName: "worker-3", Phase: "Running"}},
			}}}
			if tc.agent {
				snapshot.Hosts = []models.Host{{ID: "h1", Hostname: "worker-3", MachineID: "m1", Status: "online", LastSeen: now, IntervalSeconds: 30}}
			}
			registry := NewRegistry(nil)
			registry.IngestSnapshot(snapshot)
			registry.MarkStale(now, nil)

			// The resources API ingests a finished list again.
			again := NewRegistry(nil)
			again.IngestResources(registry.List())

			for pass, listed := range [][]Resource{registry.List(), again.List()} {
				nodes := 0
				for _, resource := range listed {
					if resource.Kubernetes == nil || resource.Kubernetes.NodeName == "" {
						continue
					}
					payload, err := json.Marshal(resource.Kubernetes)
					if err != nil {
						t.Fatal(err)
					}
					if resource.Type == ResourceTypePod {
						if strings.Contains(string(payload), `"ready"`) {
							t.Errorf("a pod has no node readiness: %s", payload)
						}
						continue
					}
					nodes++
					wantReady := `"ready":false`
					if tc.ready {
						wantReady = `"ready":true`
					}
					if !strings.Contains(string(payload), wantReady) {
						t.Errorf("pass %d: no %s in %s", pass, wantReady, payload)
					}
					if resource.Status != tc.want || len(resource.Incidents) != tc.incidents {
						t.Errorf("pass %d: status %s with %d incidents, want %s with %d", pass, resource.Status, len(resource.Incidents), tc.want, tc.incidents)
					}
				}
				if nodes != 1 {
					t.Fatalf("pass %d: %d nodes", pass, nodes)
				}
			}
		})
	}
}

// Once another source of the machine goes quiet, its status is worked out again.
func TestKubernetesNodeReadinessSurvivesAnotherSourceGoingQuiet(t *testing.T) {
	ready := false
	machine := Resource{Kubernetes: &K8sData{NodeName: "worker-3", Ready: &ready}, SourceStatus: map[DataSource]SourceStatus{
		SourceAgent:   {Status: "online", reported: StatusOnline},
		SourceK8s:     {Status: "online", reported: StatusOffline},
		SourceProxmox: {Status: "stale", reported: StatusOnline},
	}}
	if got := aggregateStatus(&machine, time.Now()); got != StatusWarning {
		t.Fatalf("status = %s, want %s", got, StatusWarning)
	}
}
