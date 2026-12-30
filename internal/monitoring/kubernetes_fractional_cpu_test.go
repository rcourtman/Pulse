package monitoring

import (
	"testing"
	"time"

	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestKubernetesCPUPercentUsesFractionalCores(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		allocatable agentsk8s.NodeResources
		want        float64
	}{
		"1.9 cores":         {agentsk8s.NodeResources{CPUCores: 1, CPUMilliCores: 1900}, 50},
		"under one core":    {agentsk8s.NodeResources{CPUMilliCores: 950}, 100},
		"older agent":       {agentsk8s.NodeResources{CPUCores: 1}, 95},
		"only capacity set": {agentsk8s.NodeResources{}, 47.5},
	} {
		cluster, err := newKubernetesTestMonitor().ApplyKubernetesReport(agentsk8s.Report{
			Agent:   agentsk8s.AgentInfo{ID: "agent-1", IntervalSeconds: 10},
			Cluster: agentsk8s.ClusterInfo{ID: "cluster-1", Name: "cluster"},
			Nodes: []agentsk8s.Node{{
				Name: "node-a", Capacity: agentsk8s.NodeResources{CPUCores: 2, CPUMilliCores: 2000},
				Allocatable: tc.allocatable, Usage: &agentsk8s.NodeUsage{CPUMilliCores: 950},
			}},
			Timestamp: time.Now().UTC(),
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := cluster.Nodes[0].UsageCPUPercent; got != tc.want {
			t.Errorf("%s: CPU = %v%%, want %v%%", name, got, tc.want)
		}
	}
}
