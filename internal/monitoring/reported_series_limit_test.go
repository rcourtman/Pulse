package monitoring

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestReportedSeriesLimiterBoundsNewSeriesPerOwner(t *testing.T) {
	var limiter reportedSeriesLimiter
	const limit = 100
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	for i := range limit {
		if !limiter.admit("a", fmt.Sprintf("series-%d", i), limit, now) {
			t.Fatalf("series %d refused below the limit", i)
		}
	}
	if limiter.admit("a", "one-more", limit, now) {
		t.Fatal("admitted a series above the limit")
	}
	if !limiter.admit("a", "series-0", limit, now.Add(20*time.Hour)) {
		t.Fatal("refused a series that is already followed")
	}
	if !limiter.admit("b", "one-more", limit, now) {
		t.Fatal("one owner used up another's limit")
	}
	if limiter.admit("b", strings.Repeat("a", maxReportedSeriesIDLength+1), limit, now) {
		t.Fatal("admitted an oversized ID")
	}

	later := now.Add(reportedSeriesWindow + time.Hour)
	if !limiter.admit("a", "one-more", limit, later) {
		t.Fatal("still refused after the older series left the window")
	}
	if got := len(limiter.owners["a"].lastSeen); got != 2 {
		t.Fatalf("owner keeps %d series, want the two seen within the window", got)
	}
	limiter.prune(later.Add(2 * reportedSeriesWindow))
	if len(limiter.owners) != 0 {
		t.Fatalf("kept %d owners with nothing recent", len(limiter.owners))
	}
}

func trackedCounters(m *Monitor) int {
	m.rateTracker.mu.RLock()
	defer m.rateTracker.mu.RUnlock()
	return len(m.rateTracker.history)
}

func TestKubernetesReportsCannotGrowSeriesPastTheLimit(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	m := newTestMonitor(t)
	m.metricsHistory = NewMetricsHistory(100, time.Hour)
	m.kubernetesTokenBindings = make(map[string]string)
	owner := reportedSeriesOwnerKey("kubernetes", "k8s-token", "")
	for i := range maxKubernetesSeriesPerAgent - 1 {
		m.reportedSeries.admit(owner, fmt.Sprintf("earlier-%d", i), maxKubernetesSeriesPerAgent, time.Now())
	}
	pods := make([]agentsk8s.Pod, 3)
	for i := range pods {
		pods[i] = agentsk8s.Pod{
			UID: fmt.Sprintf("uid-%d", i), Name: fmt.Sprintf("pod-%d", i), Namespace: "default", NodeName: "node",
			Usage: &agentsk8s.PodUsage{CPUMilliCores: 10, MemoryBytes: 1 << 20, NetworkRxBytes: 1000, NetworkTxBytes: 1000},
		}
	}
	cluster, err := m.ApplyKubernetesReport(agentsk8s.Report{
		Agent:     agentsk8s.AgentInfo{ID: "agent", IntervalSeconds: 30},
		Cluster:   agentsk8s.ClusterInfo{ID: "cluster", Name: "cluster"},
		Timestamp: time.Now().UTC(),
		Nodes:     []agentsk8s.Node{{Name: "node", Allocatable: agentsk8s.NodeResources{CPUCores: 1, MemoryBytes: 1 << 24}}},
		Pods:      pods,
	}, &config.APITokenRecord{ID: "k8s-token", Name: "k8s"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cluster.Pods) != 3 {
		t.Fatalf("inventory lists %d pods, want 3", len(cluster.Pods))
	}
	if got := trackedCounters(m); got != 1 {
		t.Errorf("rate counters kept = %d, want 1", got)
	}
	m.metricsHistory.mu.RLock()
	defer m.metricsHistory.mu.RUnlock()
	charts := 0
	for id := range m.metricsHistory.guestMetrics {
		if strings.Contains(id, "uid-") {
			charts++
		}
	}
	if charts != 1 {
		t.Errorf("pod charts kept = %d, want 1", charts)
	}
}
