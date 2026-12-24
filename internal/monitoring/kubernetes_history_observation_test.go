package monitoring

import (
	"testing"
	"time"

	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

// Pod history must average over idle time and must not turn a missed kubelet
// read into traffic: the agent then omits the pod's network counters, and the
// next complete report still covers only the bytes sent since the last one.
func TestKubernetesPodHistoryKeepsIdleAndMissingApart(t *testing.T) {
	store := newHistoryObservationStore(t)
	m := newKubernetesTestMonitor()
	m.metricsHistory = NewMetricsHistory(16, time.Hour)
	m.metricsStore = store
	m.rateTracker = NewRateTracker()

	const lifetime = int64(50_000_000_000)
	reports := []agentsk8s.PodUsage{
		{CPUMilliCores: 400, MemoryBytes: 1 << 30, NetworkRxBytes: lifetime, NetworkTxBytes: lifetime},
		{CPUMilliCores: 0, MemoryBytes: 1 << 30, NetworkRxBytes: lifetime, NetworkTxBytes: lifetime},
		{CPUMilliCores: 0, MemoryBytes: 1 << 30},
		{CPUMilliCores: 0, MemoryBytes: 1 << 30, NetworkRxBytes: lifetime + 1000, NetworkTxBytes: lifetime},
	}
	var metricID string
	for i := range reports {
		cluster, err := m.ApplyKubernetesReport(agentsk8s.Report{
			Agent:   agentsk8s.AgentInfo{ID: "agent-1", IntervalSeconds: 30},
			Cluster: agentsk8s.ClusterInfo{ID: "cluster-1", Name: "cluster"},
			Nodes: []agentsk8s.Node{{UID: "node-1", Name: "worker-1", Allocatable: agentsk8s.NodeResources{
				CPUCores: 4, MemoryBytes: 8 << 30,
			}}},
			Pods: []agentsk8s.Pod{{UID: "pod-1", Name: "api", Namespace: "default", NodeName: "worker-1", Phase: "Running", Usage: &reports[i]}},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		metricID = kubernetesPodMetricID(cluster, cluster.Pods[0])
		time.Sleep(5 * time.Millisecond)
	}

	values := func(metric string) []float64 {
		var out []float64
		for _, point := range m.metricsHistory.GetGuestMetrics(metricID, metric, time.Hour) {
			out = append(out, point.Value)
		}
		return out
	}
	if got := values("cpu"); len(got) != 4 || got[0] != 10 || got[1] != 0 || got[3] != 0 {
		t.Errorf("cpu history = %v, want 10%% then three idle samples", got)
	}
	// 1000 bytes over at least 10 ms cannot exceed 100 kB/s.
	if got := values("netin"); len(got) != 2 || got[0] != 0 || got[1] <= 0 || got[1] > 100_000 {
		t.Errorf("netin history = %v, want idle then 1000 bytes over the gap", got)
	}
	if got := values("netout"); len(got) != 2 || got[0] != 0 || got[1] != 0 {
		t.Errorf("netout history = %v, want two idle samples", got)
	}
}
