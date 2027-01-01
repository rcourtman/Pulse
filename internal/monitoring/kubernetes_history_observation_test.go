package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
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

// Pod network counters are read by the kubelet about every 10 seconds, whoever
// asks and however often. The rate has to follow those readings and not the
// moments at which reports reach Pulse.
func TestKubernetesPodNetworkRateFollowsTheReadingNotItsArrival(t *testing.T) {
	const perSecond = 1000
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	type arrival struct{ sampled, reported int } // seconds after start; sampled < 0 means an older agent
	for _, tc := range []struct {
		name       string
		arrivals   []arrival
		wantPoints int
	}{
		{"three agents of a DaemonSet pass on the same readings", []arrival{{0, 1}, {0, 1}, {0, 2}, {30, 31}, {30, 31}, {30, 32}, {60, 61}, {60, 61}, {60, 62}}, 2},
		{"agents that straddle a new reading", []arrival{{0, 9}, {10, 11}, {0, 9}, {10, 12}, {40, 41}, {30, 39}}, 2},
		{"held back reports arrive together", []arrival{{0, 1}, {30, 31}, {60, 61}, {90, 91}}, 3},
		{"held back reports of an older agent", []arrival{{-1, 0}, {-1, 30}, {-1, 60}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newKubernetesTestMonitor()
			m.metricsHistory = NewMetricsHistory(64, time.Hour)
			m.rateTracker = NewRateTracker()
			var cluster models.KubernetesCluster
			for _, arrived := range tc.arrivals {
				usage := &agentsk8s.PodUsage{MemoryBytes: 1 << 30}
				counterAt := arrived.reported
				if arrived.sampled >= 0 {
					counterAt = arrived.sampled
					at := start.Add(time.Duration(arrived.sampled) * time.Second)
					usage.NetworkSampledAt = &at
				}
				usage.NetworkRxBytes = 1_000_000 + int64(counterAt)*perSecond
				usage.NetworkTxBytes = usage.NetworkRxBytes
				var err error
				cluster, err = m.ApplyKubernetesReport(agentsk8s.Report{
					Agent:     agentsk8s.AgentInfo{ID: "agent-1", IntervalSeconds: 30},
					Cluster:   agentsk8s.ClusterInfo{ID: "cluster-1", Name: "cluster"},
					Pods:      []agentsk8s.Pod{{UID: "pod-1", Name: "api", Namespace: "default", Phase: "Running", Usage: usage}},
					Timestamp: start.Add(time.Duration(arrived.reported) * time.Second),
				}, nil)
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * time.Millisecond)
			}
			if got := cluster.Pods[0]; got.NetInRate != perSecond || got.NetOutRate != perSecond {
				t.Errorf("shown rate = %v in, %v out, want %d", got.NetInRate, got.NetOutRate, perSecond)
			}
			points := m.metricsHistory.GetGuestMetrics(kubernetesPodMetricID(cluster, cluster.Pods[0]), "netin", time.Hour)
			if len(points) != tc.wantPoints {
				t.Errorf("history has %d points, want %d: %v", len(points), tc.wantPoints, points)
			}
			for _, point := range points {
				if point.Value != perSecond {
					t.Errorf("history = %v, want every point at %d", points, perSecond)
					break
				}
			}
		})
	}
}
